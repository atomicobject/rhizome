package bootstrap

import appruntime "github.com/atomicobject/rhizome/pkg/app/runtime"

// freshnessEvent is one processed freshness notification published to
// in-process subscribers. SPEC-0104 deletes follower mode, so these events no
// longer travel through a hint log: the vault runtime is the only process
// applying changes, and its web clients subscribe directly.
type freshnessEvent struct {
	Kind   string
	Paths  []string
	Reason string
}

func (w *unifiedSemanticWatcher) publishFreshnessEvents(events []freshnessEvent) {
	if w == nil || w.publishEvent == nil {
		return
	}
	for _, event := range events {
		w.publishEvent(event.Kind, freshnessEventData(event))
	}
}

func freshnessEventData(event freshnessEvent) any {
	data := map[string]any{}
	if len(event.Paths) > 0 {
		data["paths"] = event.Paths
	}
	if event.Reason != "" {
		data["reason"] = event.Reason
	}
	if len(data) == 0 {
		return nil
	}
	data["source"] = "vault-runtime"
	if event.Kind == appruntime.GlobalEventNodeChanged {
		data["domains"] = []string{"metadata", "ontology", "code"}
	}
	return data
}

// publishProcessedEvents announces what this reconciliation absorbed.
// A non-resync no-op emits nothing. A pathless/overflow resync always emits
// ValidationInvalidated (because untracked validation inputs may have changed
// while events were dropped) and emits IndexInvalidated only when index state
// actually changed.
func (w *unifiedSemanticWatcher) publishProcessedEvents(cacheResynced bool, noteChanges, noteDeletes, codeChanges, codeDeletes, internalChanges, validationOnlyPaths []string, forceMetadataRefresh, forceOntologyRefresh bool) {
	if w == nil {
		return
	}
	hasIndexChanges := len(noteChanges) > 0 || len(noteDeletes) > 0 || len(codeChanges) > 0 || len(codeDeletes) > 0 || len(internalChanges) > 0 || forceMetadataRefresh || forceOntologyRefresh
	events := processedFreshnessEvents(noteChanges, noteDeletes, codeChanges, codeDeletes, internalChanges, validationOnlyPaths, forceMetadataRefresh, forceOntologyRefresh)
	if cacheResynced {
		resyncEvents := make([]freshnessEvent, 0, 2+len(events))
		if hasIndexChanges {
			resyncEvents = append(resyncEvents, freshnessEvent{Kind: appruntime.GlobalEventIndexInvalidated, Reason: "resync"})
		}
		resyncEvents = append(resyncEvents, freshnessEvent{Kind: appruntime.GlobalEventValidationInvalidated, Reason: "resync"})
		for _, event := range events {
			if event.Kind == appruntime.GlobalEventValidationInvalidated {
				continue
			}
			resyncEvents = append(resyncEvents, event)
		}
		w.publishFreshnessEvents(resyncEvents)
		return
	}
	w.publishFreshnessEvents(events)
}

// publishInvalidation reports a failed reconciliation. Validation consumers use
// the reason to keep the published snapshot stale rather than refreshing
// against an index that never absorbed the change.
func (w *unifiedSemanticWatcher) publishInvalidation(reason string) {
	if w == nil {
		return
	}
	w.publishFreshnessEvents([]freshnessEvent{
		{Kind: appruntime.GlobalEventIndexInvalidated, Reason: reason},
		{Kind: appruntime.GlobalEventValidationInvalidated, Reason: appruntime.GlobalEventReasonReconcileFailed},
	})
}

func processedFreshnessEvents(noteChanges, noteDeletes, codeChanges, codeDeletes, internalChanges, validationOnlyPaths []string, forceMetadataRefresh, forceOntologyRefresh bool) []freshnessEvent {
	var events []freshnessEvent
	indexPaths := make([]string, 0, len(noteChanges)+len(noteDeletes)+len(codeChanges)+len(codeDeletes))
	indexPaths = append(indexPaths, noteChanges...)
	indexPaths = append(indexPaths, noteDeletes...)
	indexPaths = append(indexPaths, codeChanges...)
	indexPaths = append(indexPaths, codeDeletes...)

	if len(indexPaths) > 0 {
		events = append(events, freshnessEvent{Kind: appruntime.GlobalEventNodeChanged, Paths: indexPaths})
	}
	if len(indexPaths) > 0 || len(internalChanges) > 0 || len(validationOnlyPaths) > 0 || forceMetadataRefresh || forceOntologyRefresh {
		validationPaths := make([]string, 0, len(indexPaths)+len(validationOnlyPaths))
		validationPaths = append(validationPaths, indexPaths...)
		validationPaths = append(validationPaths, validationOnlyPaths...)
		events = append(events, freshnessEvent{Kind: appruntime.GlobalEventValidationInvalidated, Paths: validationPaths})
	}
	if forceOntologyRefresh {
		events = append(events, freshnessEvent{Kind: appruntime.GlobalEventSchemaInvalidated, Paths: append([]string{}, internalChanges...)})
		events = append(events, freshnessEvent{Kind: appruntime.GlobalEventCapabilitiesInvalidated, Paths: append([]string{}, internalChanges...)})
	}
	for _, rel := range internalChanges {
		effect := classifyInternalChange(rel)
		if effect.invalidateCapabilities {
			events = append(events, freshnessEvent{Kind: appruntime.GlobalEventCapabilitiesInvalidated, Paths: []string{rel}})
		}
		if effect.invalidateQueryRecipes {
			events = append(events, freshnessEvent{Kind: appruntime.GlobalEventQueryRecipeInvalidated, Paths: []string{rel}})
		}
	}
	return events
}
