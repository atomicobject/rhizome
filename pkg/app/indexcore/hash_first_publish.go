package indexcore

import (
	"context"
	"fmt"
	"sort"
	"time"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/codeintel"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/ontology"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

func publishHashFirstNoop(
	ctx context.Context,
	request Request,
	d Discovery,
	store *sqlite.Store,
	writer Writer,
	options PublishOptions,
	stamps fullDiscoveryStamps,
	scan hashFirstScan,
	currentOntologyResult *ontology.SyncResult,
	hasReadyDerivedDebt bool,
) (Result, error) {
	result := Result{FullDiscovery: d.FullDiscovery}
	if currentOntologyResult != nil && currentOntologyResult.Schema != nil {
		if err := ontology.SavePublishedSchema(ctx, store, writer, currentOntologyResult.Schema); err != nil {
			return result, fmt.Errorf("save published ontology schema: %w", err)
		}
		if err := writer.FlushAndWait(ctx); err != nil {
			return result, err
		}
	}
	if len(scan.sourceTouches) > 0 {
		if err := indexingperf.RunPhase(ctx, "sync_note_metadata", func(ctx context.Context) error {
			if err := writer.SubmitNoteMetadataDelta(ctx, sqlite.NoteMetadataDelta{
				State:         d.baseline.State(),
				SourceTouches: scan.sourceTouches,
			}); err != nil {
				return err
			}
			return writer.FlushAndWait(ctx)
		}); err != nil {
			return result, err
		}
		// Pure freshness touches preserve a valid ontology_readiness proof
		// inside ApplyNoteMetadataDelta while retaining the notes UPDATE
		// invalidation trigger. Re-verify readiness against the committed store
		// and fall back to SyncPublishedPaths whenever the proof was absent,
		// invalidated, or mismatched.
		if currentOntologyResult != nil && currentOntologyResult.Schema != nil {
			runtime, err := request.NoteMetadata.FormatRuntime()
			if err != nil {
				return result, fmt.Errorf("certify structural ontology readiness: %w", err)
			}
			current, _, checked, err := checkOntologyCurrent(ctx, request.VaultDefinition, store, runtime, d.baseline.State())
			if err != nil {
				return result, fmt.Errorf("certify structural ontology readiness: %w", err)
			}
			if current && checked != nil && checked.Schema != nil {
				currentOntologyResult = checked
			} else {
				if err := indexingperf.RunPhase(ctx, "sync_ontology", func(ctx context.Context) error {
					var err error
					currentOntologyResult, err = ontology.SyncPublishedPaths(ctx, request.NoteMetadata, request.VaultDefinition, &obsidian.Note{}, store, writer, nil, nil)
					if err != nil {
						return err
					}
					return writer.FlushAndWait(ctx)
				}); err != nil {
					return result, fmt.Errorf("certify structural ontology readiness: %w", err)
				}
			}
		}
	}
	if stamps.stampParserConfig || stamps.stampScopeConfig || stamps.stampCodeVersions {
		if err := writer.SubmitMaintenance(ctx, func(ctx context.Context) error {
			if stamps.stampParserConfig {
				if err := store.SetMetadata(ctx, sqlite.MetaKeyParserConfigHash, request.ParserConfigHash); err != nil {
					return err
				}
			}
			if stamps.stampScopeConfig {
				if err := store.SetScopeConfigHash(ctx, request.ScopeConfigHash); err != nil {
					return err
				}
			}
			if stamps.stampCodeVersions {
				if err := store.SetIndexerVersion(ctx, anchors.IndexerVersion); err != nil {
					return err
				}
				if err := store.SetReverseIndexVersion(ctx, anchors.ReverseIndexVersion); err != nil {
					return err
				}
				if err := store.SetReverseIndexBackfillComplete(ctx, true); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			return result, fmt.Errorf("stamp structural configuration hashes: %w", err)
		}
		if err := writer.FlushAndWait(ctx); err != nil {
			return result, err
		}
	}
	if options.AfterPreparedOwnershipCommit != nil {
		if err := options.AfterPreparedOwnershipCommit(ctx); err != nil {
			return result, err
		}
	}
	if options.BeforeIngest != nil {
		_ = options.BeforeIngest(0, 0)
	}
	nonAnchorWork, err := syncNonAnchorCodeRefsNoop(ctx, request, d, store, writer)
	if err != nil {
		return result, err
	}
	if len(nonAnchorWork) > 0 {
		result.DerivedWork = append(result.DerivedWork, nonAnchorWork...)
	}
	if hasReadyDerivedDebt {
		// Return pre-existing ready tickets read-only so batch callers
		// (RunUnifiedCore) can acknowledge them after completing derived work
		// without replacing path tickets or resetting attempt/retry_at.
		readyWork, err := mergeReadyDerivedWork(ctx, store, result.DerivedWork, request.DueDerivedWorkOnly, time.Now())
		if err != nil {
			return result, err
		}
		result.DerivedWork = readyWork
	}
	result.Snapshot = d.Snapshot
	result.Reconciliation = d.Reconciliation
	result.Code = codeintel.IndexResult{Unchanged: scan.unchangedCode}
	result.Notes = codeintel.NoteIngestResult{Unchanged: scan.unchangedMarkdown}
	result.Ontology = currentOntologyResult
	result.StructuralGeneration = d.Reconciliation.AcknowledgementGeneration()
	return result, nil
}

// retireDirectSavedFatalArtifacts cleans stale note-owned artifacts (doc
// sections, note anchors, chunks, embedding state, graph scores, doc links)
// left behind when a direct save transitioned a note to fatal outside
// indexcore.Publish, then restores its durable fatal source state.
func retireDirectSavedFatalArtifacts(
	ctx context.Context,
	d *Discovery,
	writer Writer,
	fatal map[string]struct{},
) (bool, error) {
	if len(fatal) == 0 {
		return false, nil
	}
	var retireTransitions []sqlite.OwnershipTransition
	var restoreTransitions []sqlite.OwnershipTransition
	for path := range fatal {
		row, ok := d.baseline.Row(path)
		if !ok || row.Projection.Status != sqlite.NoteProjectionStatusFatal || row.IndexerVersion == anchors.NoteIndexerVersion {
			continue
		}
		retireTransitions = append(retireTransitions, sqlite.OwnershipTransition{
			Path:   path,
			Target: sqlite.OwnershipTargetUnowned,
		})
		state := sqlite.NoteSourceState{
			Title:             row.Title,
			FormatID:          row.FormatID,
			ContentHash:       row.ContentHash,
			Mtime:             row.Mtime,
			Size:              row.Size,
			ProviderVersion:   row.Projection.ProviderVersion,
			ProjectionVersion: row.Projection.ProjectionVersion,
			Status:            row.Projection.Status,
			DiagnosticCode:    row.Projection.DiagnosticCode,
			DiagnosticDetail:  row.Projection.DiagnosticDetail,
			ObservedAt:        row.Projection.UpdatedAt,
		}
		restoreTransitions = append(restoreTransitions, sqlite.OwnershipTransition{
			Path:   path,
			Target: sqlite.OwnershipTargetNote,
			Note:   &state,
		})
	}
	if len(retireTransitions) == 0 {
		return false, nil
	}
	sort.Slice(retireTransitions, func(i, j int) bool { return retireTransitions[i].Path < retireTransitions[j].Path })
	sort.Slice(restoreTransitions, func(i, j int) bool { return restoreTransitions[i].Path < restoreTransitions[j].Path })
	committed, err := writer.SubmitOwnershipTransitions(ctx, retireTransitions)
	if err != nil {
		return false, err
	}
	if _, err := d.observe(committed); err != nil {
		return false, err
	}
	committed, err = writer.SubmitOwnershipTransitions(ctx, restoreTransitions)
	if err != nil {
		return false, err
	}
	if _, err := d.observe(committed); err != nil {
		return false, err
	}
	return true, nil
}

func publishedNoteStampPaths(d Discovery, fullMetadata bool) []string {
	candidates := d.Snapshot.PresentNoteCandidates()
	out := make([]string, 0, len(candidates))
	for _, c := range candidates {
		path := c.Path.String()
		if fullMetadata {
			out = append(out, path)
			continue
		}
		if _, ok := d.affected[path]; ok {
			out = append(out, path)
		}
	}
	sort.Strings(out)
	return out
}
