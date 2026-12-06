package operations

import (
	"context"
	"time"

	vaultgraph "github.com/atomicobject/rhizome/pkg/graph"
	"github.com/atomicobject/rhizome/pkg/paths"
	semdb "github.com/atomicobject/rhizome/pkg/store"
)

func buildNoteMetaFromStore(ctx context.Context, store *semdb.Store, vaultPaths paths.VaultPaths, includeTags bool, excluded, included map[string]struct{}) (map[string]noteMeta, map[string]struct{}, bool) {
	if store == nil {
		return nil, nil, false
	}
	rows, err := store.CurrentNoteMetadataRows(ctx)
	if err != nil || len(rows) == 0 {
		return nil, nil, false
	}
	var tagsByPath map[string][]string
	if includeTags {
		tagRows, tagErr := store.CurrentNoteTags(ctx, nil)
		if tagErr != nil {
			return nil, nil, false
		}
		tagsByPath = make(map[string][]string, len(rows))
		for _, tr := range tagRows {
			norm := vaultPaths.NormalizeDocPath(tr.NotePath)
			if norm == "" {
				continue
			}
			tagsByPath[norm] = append(tagsByPath[norm], tr.TagNorm)
		}
	}
	dateProps := []string{"event_date", "meeting_date", "updated", "modified", "date", "created"}
	propRows, propErr := store.CurrentNotePropertyValues(ctx, nil, dateProps, semdb.NotePropertySourceFrontmatter)
	if propErr != nil {
		return nil, nil, false
	}
	fmByPath := make(map[string]map[string]interface{}, len(rows))
	for _, pr := range propRows {
		norm := vaultPaths.NormalizeDocPath(pr.NotePath)
		if norm == "" || pr.PropertyName == "" || pr.ValueText == "" {
			continue
		}
		fm := fmByPath[norm]
		if fm == nil {
			fm = make(map[string]interface{}, 2)
			fmByPath[norm] = fm
		}
		if _, exists := fm[pr.PropertyName]; !exists {
			fm[pr.PropertyName] = pr.ValueText
		}
	}
	meta := make(map[string]noteMeta, len(rows))
	pathsOut := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		path := vaultPaths.NormalizeDocPath(row.Path)
		if path == "" {
			continue
		}
		if _, skip := excluded[path]; skip {
			continue
		}
		if len(included) > 0 {
			if _, ok := included[path]; !ok {
				continue
			}
		}
		var contentTime time.Time
		if ct, ok := vaultgraph.ResolveContentTimeFromFrontmatter(row.Path, fmByPath[path]); ok {
			contentTime = ct
		} else if row.Mtime > 0 {
			contentTime = time.Unix(row.Mtime, 0)
		}
		meta[path] = noteMeta{
			tags:        tagsByPath[path],
			contentTime: contentTime,
		}
		pathsOut[path] = struct{}{}
	}
	return meta, pathsOut, true
}
