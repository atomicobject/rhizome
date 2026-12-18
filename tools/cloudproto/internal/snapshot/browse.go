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
	if offset < 0 || offset > len(r.pathToID) {
		return page, ErrInvalidQuery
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
		var targets []byte
		if err := rows.Scan(&note.Path, &note.Title, &note.Collection, &targets); err != nil {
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
