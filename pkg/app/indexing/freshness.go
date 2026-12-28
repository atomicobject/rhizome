package indexing

import (
	"context"
	"os"

	"github.com/atomicobject/rhizome/pkg/app/codeintel"
	"github.com/atomicobject/rhizome/pkg/app/indexcore"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/notediscovery"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
)

// Freshness counts what the index holds and what changed since it was written.
type Freshness struct {
	Notes, Code, Changed int
	// Unfinished says a run stopped early or left work for the next one, or that
	// the schema, settings or indexer changed, so the next one redoes unchanged files.
	Unfinished bool
	// EmbeddingsPending says some text still waits for an embedding provider.
	EmbeddingsPending bool
}

// CheckFreshness compares the vault with an index that may be read-only. It
// reads every file, as an index run does: the index stores times in whole
// seconds, so an edit in the second it was written would look unchanged.
func CheckFreshness(ctx context.Context, def obsidian.VaultDefinition, resolved repoconfig.Resolved, metadata notemeta.Indexer, store *semdb.Store) (Freshness, error) {
	request := indexcore.Request{VaultDefinition: def, CodeConfig: resolved.Code, ParserConfigHash: resolved.Code.ParserConfigHash(), ScopeConfigHash: resolved.Local.ScopeConfigHash(), NoteMetadata: metadata}
	discovered, err := indexcore.Discover(ctx, request, store)
	if err != nil {
		return Freshness{}, err
	}
	outdated, err := discovered.Outdated(ctx, request, store)
	if err != nil {
		return Freshness{}, err
	}
	rows, err := store.CurrentNoteMetadataRows(ctx)
	if err != nil {
		return Freshness{}, err
	}
	notes := make(map[string]semdb.NoteMetadataRow, len(rows))
	for _, row := range rows {
		notes[row.Path] = row
	}
	candidates := discovered.Snapshot.Candidates()
	codePaths := make([]string, 0, len(candidates))
	for _, c := range candidates {
		if c.Owner == notediscovery.Code {
			codePaths = append(codePaths, c.Path.String())
		}
	}
	code, err := store.CodeFileStatsByPaths(ctx, codePaths)
	if err != nil {
		return Freshness{}, err
	}

	result := Freshness{
		Notes:             len(notes),
		Unfinished:        discovered.Recovery || discovered.GraphRecovery || outdated,
		EmbeddingsPending: discovered.NotesRecovery || discovered.OntologyRecovery || discovered.CodeRecovery,
	}
	for _, c := range candidates {
		if c.PreviousOwner == notediscovery.Code {
			result.Code++
		}
		indexed, hash := false, ""
		switch {
		case c.Present && c.Owner == notediscovery.Note:
			row, ok := notes[c.Path.String()]
			indexed, hash = ok, row.ContentHash
		case c.Present && c.Owner == notediscovery.Code:
			stat, ok := code[c.Path.String()]
			indexed, hash = ok, stat.Hash
		case c.PreviousOwner != notediscovery.Note && c.PreviousOwner != notediscovery.Code:
			continue // ignored now and never indexed
		}
		if indexed {
			content, err := os.ReadFile(c.AbsPath.String())
			indexed = err == nil && codeintel.HashContentBytes(content) == hash
		}
		if !indexed {
			result.Changed++
		}
	}
	return result, nil
}
