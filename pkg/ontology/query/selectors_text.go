package query

import (
	"context"
	"fmt"
	"slices"

	"github.com/atomicobject/rhizome/pkg/noteformat"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	semdb "github.com/atomicobject/rhizome/pkg/store"
)

// noteTextStore is the indexed lexical read behind the typed-root text selector.
type noteTextStore interface {
	SearchNotePathsByText(ctx context.Context, text string, noteTypes []string, limit int) ([]semdb.NoteTextHit, error)
}

type noteTextPendingStore interface {
	SearchNotePathsByTextWithPending(ctx context.Context, text string, noteTypes []string, limit int) (semdb.NoteTextSearchResult, error)
}

// textTypedNotes returns the type's notes whose indexed text contains every
// word, ranked by BM25 relevance. The type filter runs inside the index query,
// so the candidate limit never drops a matching note of the requested type in
// favour of another type's notes.
func (e *executor) textTypedNotes(ctx context.Context, text, typeFilter string, first int) (rootPage[*noteRecord], error) {
	concreteTypes := e.possibleConcreteTypes(typeFilter)
	var hits []semdb.NoteTextHit
	var pending semdb.TextSearchPending
	if pendingStore, ok := e.deps.Store.(noteTextPendingStore); ok {
		res, err := pendingStore.SearchNotePathsByTextWithPending(ctx, text, concreteTypes, first)
		if err != nil {
			return rootPage[*noteRecord]{}, err
		}
		hits, pending = res.Hits, res.Pending
	} else if store, ok := e.deps.Store.(noteTextStore); ok {
		var err error
		hits, err = store.SearchNotePathsByText(ctx, text, concreteTypes, first)
		if err != nil {
			return rootPage[*noteRecord]{}, err
		}
	} else {
		return rootPage[*noteRecord]{}, fmt.Errorf("text search is unavailable")
	}
	pathsList := make([]string, 0, len(hits))
	scoresByPath := make(map[string]float64, len(hits))
	for _, hit := range hits {
		pathsList = append(pathsList, hit.Path)
		scoresByPath[hit.Path] = hit.Score
	}
	records, err := e.filterTypedRecords(ctx, pathsList, typeFilter, first)
	if err != nil {
		return rootPage[*noteRecord]{}, err
	}
	// A missing record can consume the lookahead hit without proving exhaustion.
	page := rootPage[*noteRecord]{
		records:            recordsWithSemanticScores(records, scoresByPath),
		candidateBound:     len(hits) >= first,
		publicationPending: pending.Unbounded,
	}
	returned := make(map[string]bool, len(records))
	for _, record := range records {
		returned[record.Path] = true
	}
	seenUnavailable := make(map[string]bool)
	if len(records) < len(hits) {
		// The index already matched the type. A save can withdraw the note's
		// metadata before its text disappears. Staged edits supersede the hit.
		for _, hit := range hits {
			if !returned[hit.Path] && !seenUnavailable[hit.Path] && !e.deps.ReadOverlay.TouchesPath(hit.Path) {
				seenUnavailable[hit.Path] = true
				page.unavailablePaths = append(page.unavailablePaths, hit.Path)
			}
		}
	}
	if extra := e.pendingTextUnavailablePaths(pending, typeFilter, concreteTypes, returned, seenUnavailable); len(extra) > 0 {
		page.unavailablePaths = append(page.unavailablePaths, extra...)
	}
	return page, ctx.Err()
}

func (e *executor) pendingTextUnavailablePaths(pending semdb.TextSearchPending, typeFilter string, concreteTypes []string, returned, seen map[string]bool) []string {
	if len(pending.Notes) == 0 {
		return nil
	}
	var out []string
	for _, note := range pending.Notes {
		if returned[note.Path] || seen[note.Path] || e.deps.ReadOverlay.TouchesPath(note.Path) {
			continue
		}
		if !e.pendingNoteMatchesTextTypes(note, typeFilter, concreteTypes) {
			continue
		}
		seen[note.Path] = true
		out = append(out, note.Path)
	}
	return out
}

func (e *executor) pendingNoteMatchesTextTypes(note semdb.TextSearchPendingNote, typeFilter string, concreteTypes []string) bool {
	hasMetadata, hasItems := true, true
	if note.FormatID != "" {
		format := noteformat.FormatID(note.FormatID)
		if provider, ok := e.deps.NoteFormats.Provider(format); ok {
			if !e.deps.NoteFormats.CanProject(format) {
				return false
			}
			capabilities := provider.Descriptor().Capabilities
			hasMetadata = capabilities.Has(noteformat.CapabilityRootMetadataReading)
			hasItems = hasMetadata && capabilities.Has(noteformat.CapabilityStructuralReading)
		}
	}
	if note.CurrentType != "" && e.typeMatchesOrImplements(note.CurrentType, typeFilter) {
		return true
	}
	source := ontoschema.MalformedSource{
		Path:        note.Path,
		Fatal:       true,
		HasMetadata: hasMetadata,
		HasItems:    hasItems,
	}
	return slices.ContainsFunc(concreteTypes, func(typeName string) bool {
		return e.schema.MembershipUnknown(typeName, source)
	})
}
