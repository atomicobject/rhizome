package notemeta

import (
	"context"
	"fmt"
	"os"
	"sort"

	"github.com/atomicobject/rhizome/pkg/paths"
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
	resolveDisk := diskNoteResolver(vaultDef, noteMgr)
	entries, err := loadBounded(ctx, len(pathsList), func(index int) (projectedNoteEntry, error) {
		return i.readProjectedEntry(vaultDef, noteMgr, resolveDisk, pathsList[index])
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(entries, func(left, right int) bool {
		return entries[left].Source.Path().String() < entries[right].Source.Path().String()
	})
	return entries, nil
}

func (i Indexer) readProjectedEntry(vaultDef obsidian.VaultDefinition, noteMgr obsidian.NoteReader, resolveDisk func(string) (paths.AbsPath, bool), notePath string) (projectedNoteEntry, error) {
	content, mtime, err := readNoteFile(vaultDef, noteMgr, resolveDisk, notePath)
	if err != nil {
		return projectedNoteEntry{}, err
	}
	return i.projectEntry(notePath, content, mtime)
}

// readNoteFile returns a note's content and modification time.
func readNoteFile(vaultDef obsidian.VaultDefinition, noteMgr obsidian.NoteReader, resolveDisk func(string) (paths.AbsPath, bool), notePath string) (string, int64, error) {
	if abs, ok := resolveDisk(notePath); ok {
		// A failed read falls through, so the reader words the error.
		if content, err := os.ReadFile(abs.String()); err == nil {
			if info, err := os.Stat(abs.String()); err == nil {
				return string(content), info.ModTime().Unix(), nil
			}
		}
	}
	content, err := noteMgr.GetContents(vaultDef, notePath)
	if err != nil {
		return "", 0, fmt.Errorf("read note %s: %w", notePath, err)
	}
	modTime, err := noteMgr.GetModTime(vaultDef, notePath)
	if err != nil {
		return "", 0, fmt.Errorf("stat note %s: %w", notePath, err)
	}
	return content, modTime.Unix(), nil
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
