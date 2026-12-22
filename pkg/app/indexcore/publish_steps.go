package indexcore

import (
	"context"
	"fmt"
	"slices"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/ontology"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

// syncPublishedOntology updates the ontology from published note metadata,
// reusing neighbor assessments when the batch only edited notes in place.
func syncPublishedOntology(ctx context.Context, request Request, d Discovery, store *sqlite.Store, queue *ontologyDeltaDirtyMarker, changed, deleted []string, inPlace inPlaceRefresh) (*ontology.SyncResult, error) {
	var result *ontology.SyncResult
	err := indexingperf.RunPhase(ctx, "sync_ontology", func(ctx context.Context) error {
		var err error
		if len(inPlace.paths) > 0 && slices.Equal(changed, inPlace.paths) && len(deleted) == 0 {
			result, err = ontology.SyncPublishedNoteEdits(ctx, request.NoteMetadata, request.VaultDefinition, &obsidian.Note{}, store, queue, inPlace.paths, inPlace.relinked)
			return err
		}
		result, err = ontology.SyncPublishedPathsWithOptions(ctx, request.NoteMetadata, request.VaultDefinition, &obsidian.Note{}, store, queue, changed, deleted, ontology.SyncOptions{
			RetiredRoots: d.retiredOntologyRoots(),
			ForceRebind:  d.Recovery,
		})
		return err
	})
	return result, err
}

// publishedDerivedWork lists the tickets to activate, leaving out path tickets
// that a global one of their kind covers.
func publishedDerivedWork(tickets map[anchors.DerivedScope]anchors.DerivedWork) []anchors.DerivedWork {
	var out []anchors.DerivedWork
	for _, w := range tickets {
		if w.Path != "" {
			if _, global := tickets[anchors.DerivedScope{Kind: w.Kind}]; global {
				continue
			}
		}
		out = append(out, w)
	}
	sortDerived(out)
	return out
}

// stampConfigHashes records the configuration a complete publication applied.
func stampConfigHashes(ctx context.Context, store *sqlite.Store, writer Writer, request Request) error {
	if request.ParserConfigHash == "" && request.ScopeConfigHash == "" {
		return nil
	}
	if err := writer.SubmitMaintenance(ctx, func(ctx context.Context) error {
		if request.ParserConfigHash != "" {
			if err := store.SetMetadata(ctx, sqlite.MetaKeyParserConfigHash, request.ParserConfigHash); err != nil {
				return err
			}
		}
		if request.ScopeConfigHash != "" {
			return store.SetScopeConfigHash(ctx, request.ScopeConfigHash)
		}
		return nil
	}); err != nil {
		return fmt.Errorf("stamp structural configuration hashes: %w", err)
	}
	return nil
}
