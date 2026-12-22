package indexcore

import (
	"context"
	"fmt"
	"slices"

	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/ontology"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

// syncPublishedOntology updates the ontology from published note metadata,
// reusing neighbor assessments when the batch only edited notes in place.
func syncPublishedOntology(ctx context.Context, request Request, d Discovery, store *sqlite.Store, queue *ontologyDeltaDirtyMarker, changed, deleted, inPlace []string) (*ontology.SyncResult, error) {
	var result *ontology.SyncResult
	err := indexingperf.RunPhase(ctx, "sync_ontology", func(ctx context.Context) error {
		var err error
		if len(inPlace) > 0 && slices.Equal(changed, inPlace) && len(deleted) == 0 {
			result, err = ontology.SyncPublishedNoteEdits(ctx, request.NoteMetadata, request.VaultDefinition, &obsidian.Note{}, store, queue, inPlace)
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
