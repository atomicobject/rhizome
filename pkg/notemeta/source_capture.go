package notemeta

import (
	"context"
	"fmt"
	"sort"

	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

type capturedNoteContent struct {
	path    string
	content string
}

func captureNoteContents(ctx context.Context, vaultDef obsidian.VaultDefinition, reader obsidian.NoteReader) ([]capturedNoteContent, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	selected, err := reader.GetNotesList(vaultDef)
	if err != nil {
		return nil, err
	}
	selected = dedupeStrings(selected)
	contents := make([]capturedNoteContent, 0, len(selected))
	for _, path := range selected {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		canonical, err := paths.CleanNotePath(path)
		if err != nil {
			return nil, fmt.Errorf("canonical note path %q: %w", path, err)
		}
		content, err := reader.GetContents(vaultDef, path)
		if err != nil {
			return nil, fmt.Errorf("read note %s: %w", path, err)
		}
		contents = append(contents, capturedNoteContent{path: canonical.String(), content: content})
	}
	sortCapturedContents(contents)
	return contents, nil
}

func sortCapturedContents(contents []capturedNoteContent) {
	sort.SliceStable(contents, func(left, right int) bool { return contents[left].path < contents[right].path })
}

func capturedNotesHash(contents []capturedNoteContent) (string, []string) {
	var aggregate noteSetDigest
	selected := make([]string, 0, len(contents))
	for _, content := range contents {
		selected = append(selected, content.path)
		aggregate.Add(content.path, contentHash(content.content))
	}
	return aggregate.String(), selected
}

func (i Indexer) projectCapturedContents(ctx context.Context, vaultDef obsidian.VaultDefinition, reader obsidian.NoteReader, contents []capturedNoteContent) ([]projectedNoteEntry, error) {
	return loadBounded(ctx, len(contents), func(index int) (projectedNoteEntry, error) {
		content := contents[index]
		observed, err := reader.GetModTime(vaultDef, content.path)
		if err != nil {
			return projectedNoteEntry{}, fmt.Errorf("stat note %s: %w", content.path, err)
		}
		return i.projectEntry(content.path, content.content, observed.Unix())
	})
}
