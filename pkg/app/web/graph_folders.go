package web

import (
	"context"
	"net/http"
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/app/graphpresentation"
	"github.com/atomicobject/rhizome/pkg/paths"
)

func (s *Server) handleGraphFolders(w http.ResponseWriter, r *http.Request) {
	if parseBool(r.URL.Query().Get("notesOnly"), false) {
		overview, err := s.notesOnlyFolderOverview(r.Context())
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, overview)
		return
	}
	graph, err := s.buildGlobalGraphMode(r.Context(), 200000, defaultModuleDepth, false, false)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	overview := graphpresentation.ProjectFolderOverview(graph)
	overview.Titles = s.folderNoteTitles(r.Context(), overview.Files)
	writeJSON(w, http.StatusOK, overview)
}

func (s *Server) notesOnlyFolderOverview(ctx context.Context) (graphpresentation.FolderOverview, error) {
	if s == nil || s.runtime == nil {
		return graphpresentation.FolderOverview{
			Files:       []graphpresentation.GraphNode{},
			Links:       []graphpresentation.FolderLink{},
			NestedTypes: []graphpresentation.NestedTypeCount{},
			NeedsIndex:  true,
		}, nil
	}
	store := s.runtime.Intel()
	if store == nil {
		return graphpresentation.FolderOverview{
			Files:       []graphpresentation.GraphNode{},
			Links:       []graphpresentation.FolderLink{},
			NestedTypes: []graphpresentation.NestedTypeCount{},
			NeedsIndex:  true,
		}, nil
	}
	// AllNoteMetadataPaths returns materialized indexed notes without blocking on
	// note_metadata_state.ready, so transient single-file or ownership refreshes
	// keep serving the sidebar without falling back to a full graph rebuild.
	notePaths, err := store.AllNoteMetadataPaths(ctx)
	if err != nil {
		return graphpresentation.FolderOverview{}, err
	}
	if len(notePaths) == 0 {
		state, stateErr := store.GetNoteMetadataState(ctx)
		if stateErr != nil {
			return graphpresentation.FolderOverview{}, stateErr
		}
		if state.LoadedAt == 0 {
			// Legacy or synthetic stores without populated note metadata rows fall
			// back to a notes-only graph read without loading code files or
			// disturbing the cached global Explorer graph.
			graph, graphErr := s.buildGlobalGraphUncached(ctx, 200000, defaultModuleDepth, true, false)
			if graphErr != nil {
				return graphpresentation.FolderOverview{}, graphErr
			}
			overview := graphpresentation.ProjectFolderOverview(graph)
			overview.Links = []graphpresentation.FolderLink{}
			overview.NestedTypes = []graphpresentation.NestedTypeCount{}
			return overview, nil
		}
	}
	ignoreMatcher := s.runtime.IgnoreMatcher()
	seen := make(map[string]struct{}, len(notePaths))
	files := make([]graphpresentation.GraphNode, 0, len(notePaths))
	for _, notePath := range notePaths {
		notePath = strings.TrimLeft(strings.TrimSpace(notePath), "/")
		if notePath == "" {
			continue
		}
		if _, dup := seen[notePath]; dup {
			continue
		}
		seen[notePath] = struct{}{}
		if ignoreMatcher != nil && ignoreMatcher.IsIgnored(notePath, false) {
			continue
		}
		files = append(files, graphpresentation.GraphNode{
			ID:       nodeID("note", notePath),
			Kind:     "note",
			Label:    paths.NoteTitle(notePath),
			Path:     notePath,
			NotePath: notePath,
		})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	return graphpresentation.FolderOverview{
		Files:       files,
		Links:       []graphpresentation.FolderLink{},
		NestedTypes: []graphpresentation.NestedTypeCount{},
		Truncated:   false,
	}, nil
}

// folderNoteTitles reads the indexed titles of the overview's notes, so the
// Notes sidebar's Folder panel can label notes by title (SPEC-0136 R6). The
// graph's own labels stay file names, which Explorer shows.
func (s *Server) folderNoteTitles(ctx context.Context, files []graphpresentation.GraphNode) map[string]string {
	store := s.runtime.Intel()
	if store == nil {
		return nil
	}
	notePaths := make([]string, 0, len(files))
	for _, file := range files {
		if file.Kind == "note" && file.NotePath != "" {
			notePaths = append(notePaths, file.NotePath)
		}
	}
	if len(notePaths) == 0 {
		return nil
	}
	rows, err := store.CurrentNoteMetadataRowsByPaths(ctx, notePaths)
	if err != nil {
		return nil
	}
	titles := make(map[string]string, len(rows))
	for path, row := range rows {
		if title := strings.TrimSpace(row.Title); title != "" {
			titles[path] = title
		}
	}
	return titles
}
