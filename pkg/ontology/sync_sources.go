package ontology

import (
	"context"

	"github.com/atomicobject/rhizome/pkg/fileio"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

func loadNoteDocsFromStoreByPaths(ctx context.Context, noteMetadata notemeta.Indexer, vaultDef obsidian.VaultDefinition, noteMgr obsidian.NoteReader, store notemeta.Store, notePaths []string) (map[string]*noteDoc, map[string]semdb.NoteMetadataRow, error) {
	if len(notePaths) == 0 {
		return map[string]*noteDoc{}, map[string]semdb.NoteMetadataRow{}, nil
	}
	rowsByPath, err := store.CurrentNoteMetadataRowsByPaths(ctx, notePaths)
	if err != nil {
		return nil, nil, err
	}
	sources, err := noteMetadata.LoadNoteSourceSnapshots(ctx, vaultDef, noteMgr, store, notePaths)
	if err != nil {
		return nil, nil, err
	}
	docs, failures := make([]*noteDoc, len(sources)), make([]error, len(sources))
	if err := fileio.Each(len(sources), func(i int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		docs[i], failures[i] = projectNoteSource(sources[i])
		return nil
	}); err != nil {
		return nil, nil, err
	}
	docsByPath := make(map[string]*noteDoc, len(docs))
	for i, doc := range docs {
		if failures[i] != nil {
			return nil, nil, failures[i]
		}
		docsByPath[doc.Path] = doc
	}
	return docsByPath, rowsByPath, nil
}
