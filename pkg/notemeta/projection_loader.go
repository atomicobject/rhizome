package notemeta

import (
	"context"
	"fmt"
	"sort"

	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

// loadProjectedEntries is a normal source-to-provider path that projects every
// selected authored source through the configured provider runtime.
func (i Indexer) loadProjectedEntries(ctx context.Context, vaultDef obsidian.VaultDefinition, noteMgr obsidian.NoteReader) ([]projectedNoteEntry, error) {
	if noteMgr == nil {
		return nil, fmt.Errorf("note reader is required")
	}
	pathsList, err := noteMgr.GetNotesList(vaultDef)
	if err != nil {
		return nil, err
	}
	return i.loadProjectedEntriesForPaths(ctx, vaultDef, noteMgr, pathsList)
}

func (i Indexer) loadProjectedEntriesForPaths(ctx context.Context, vaultDef obsidian.VaultDefinition, noteMgr obsidian.NoteReader, pathsList []string) ([]projectedNoteEntry, error) {
	pathsList = dedupeStrings(pathsList)
	entries, err := loadBounded(ctx, len(pathsList), func(index int) (projectedNoteEntry, error) {
		return i.readProjectedEntry(vaultDef, noteMgr, pathsList[index])
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(entries, func(left, right int) bool {
		return entries[left].Source.Path().String() < entries[right].Source.Path().String()
	})
	return entries, nil
}

func (i Indexer) readProjectedEntry(vaultDef obsidian.VaultDefinition, noteMgr obsidian.NoteReader, notePath string) (projectedNoteEntry, error) {
	content, err := noteMgr.GetContents(vaultDef, notePath)
	if err != nil {
		return projectedNoteEntry{}, fmt.Errorf("read note %s: %w", notePath, err)
	}
	modTime, err := noteMgr.GetModTime(vaultDef, notePath)
	if err != nil {
		return projectedNoteEntry{}, fmt.Errorf("stat note %s: %w", notePath, err)
	}
	return i.projectEntry(notePath, content, modTime.Unix())
}

func (i Indexer) projectEntry(path, content string, mtime int64) (projectedNoteEntry, error) {
	if _, err := i.runtime(); err != nil {
		return projectedNoteEntry{}, err
	}
	source, err := i.authoredSource(path, content, mtime)
	if err != nil {
		return projectedNoteEntry{}, err
	}
	entry, err := i.projectSource(source)
	if err != nil {
		return projectedNoteEntry{}, fmt.Errorf("project note %q: %w", source.Path().String(), err)
	}
	return entry, nil
}
