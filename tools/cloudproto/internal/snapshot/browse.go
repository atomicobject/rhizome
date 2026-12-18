package snapshot

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
)

// Resolve only paths from the verified projection, never unindexed link targets.
func (r *Reader) stableHandle(path string) string {
	_, stable, ok := strings.Cut(strings.TrimPrefix(r.pathToID[path], "n_"), "_")
	if !ok || len(stable) != 2*stableIDSize {
		return ""
	}
	return "s_" + stable
}

func (r *Reader) Browse(ctx context.Context, offset int) (readerwire.BrowsePage, error) {
	page := readerwire.BrowsePage{Results: []readerwire.BrowseNote{}}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.closed {
		return page, ErrReaderClosed
	}
	if offset < 0 {
		return page, ErrInvalidQuery
	}
	if offset >= len(r.pathToID) {
		return page, nil
	}
	// Leave room for paths and titles in the 4 MiB reply. A single note
	// can point at every note in the projection, so break pages between notes.
	const linkBudget = 65536
	remaining := linkBudget
	rows, err := r.store.DB().QueryContext(ctx, `
        SELECT n.path, substr(coalesce(n.title,''),1,256), substr(coalesce(t.type_name,''),1,128),
               (SELECT json_group_array(dst_path) FROM (
                    SELECT DISTINCT dst_path FROM graph_doc_edges
                    WHERE src_path=n.path AND (kind IN ('wikilink','mdlink') OR kind GLOB 'note_link:*')
                    ORDER BY dst_path LIMIT ?
               )),
               (SELECT json_group_array(val) FROM (
                    SELECT DISTINCT substr(v.value_text, 1, 128) AS val
                    FROM note_property_values v
                    JOIN property_keys k ON k.property_id = v.property_id
                    WHERE v.note_id = n.id AND v.source = 1
                      AND lower(k.property_name) IN ('id', 'alias', 'aliases')
                      AND v.value_text != ''
                    ORDER BY val LIMIT 16
               ))
        FROM notes n LEFT JOIN ontology_note_types t ON t.note_path=n.path
        ORDER BY n.path LIMIT ? OFFSET ?`, linkBudget, readerwire.BrowsePageSize+1, offset)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		if len(page.Results) == readerwire.BrowsePageSize {
			page.Next = offset + len(page.Results)
			break
		}
		note := readerwire.BrowseNote{Links: []string{}}
		var targets, aliases []byte
		if err := rows.Scan(&note.Path, &note.Title, &note.Collection, &targets, &aliases); err != nil {
			return page, err
		}
		note.Handle = r.stableHandle(note.Path)
		if note.Handle == "" {
			return page, ErrDatabaseMismatch
		}
		var paths []string
		if err := json.Unmarshal(targets, &paths); err != nil {
			return page, err
		}
		if len(aliases) > 0 {
			if err := json.Unmarshal(aliases, &note.Aliases); err != nil {
				return page, err
			}
		}
		for _, dst := range paths {
			if handle := r.stableHandle(dst); handle != "" {
				note.Links = append(note.Links, handle)
			}
		}
		if len(note.Links) > remaining {
			page.Next = offset + len(page.Results)
			break
		}
		remaining -= len(note.Links)
		note.Path = strings.TrimPrefix(note.Path, "notes/")
		if note.Collection == "" {
			if folder, _, ok := strings.Cut(note.Path, "/"); ok {
				note.Collection = folder
			} else {
				note.Collection = "Notes"
			}
		}
		page.Results = append(page.Results, note)
	}
	return page, rows.Err()
}
