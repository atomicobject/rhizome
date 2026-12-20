package web

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/atomicobject/rhizome/pkg/app/graphpresentation"
	"github.com/atomicobject/rhizome/pkg/paths"
	semdb "github.com/atomicobject/rhizome/pkg/store"
)

type publishedNoteFolders struct {
	store *semdb.Store
	paths []string
}

func (s *Server) handleGraphFolders(w http.ResponseWriter, r *http.Request) {
	if parseBool(r.URL.Query().Get("notesOnly"), false) {
		overview, err := s.notesOnlyFolderOverview(r.Context())
		if err != nil {
			if errors.Is(err, errIndexInitializing) {
				w.Header().Set("Retry-After", "5")
				writePublicError(w, http.StatusServiceUnavailable, PublicErrorIndexInitializing, errIndexInitializing)
				return
			}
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

func emptyNotesOnlyFolderOverview(needsIndex bool) graphpresentation.FolderOverview {
	return graphpresentation.FolderOverview{
		Files:       []graphpresentation.GraphNode{},
		Links:       []graphpresentation.FolderLink{},
		NestedTypes: []graphpresentation.NestedTypeCount{},
		NeedsIndex:  needsIndex,
	}
}

func (s *Server) notesOnlyFolderOverview(ctx context.Context) (graphpresentation.FolderOverview, error) {
	if s == nil || s.runtime == nil {
		return emptyNotesOnlyFolderOverview(true), nil
	}
	store := s.runtime.Intel()
	if store == nil {
		return emptyNotesOnlyFolderOverview(true), nil
	}

	var stateBefore semdb.NoteMetadataState
	for range 2 {
		var err error
		stateBefore, err = store.GetNoteMetadataState(ctx)
		if err != nil {
			return graphpresentation.FolderOverview{}, err
		}
		if !stateBefore.Ready || stateBefore.LoadedAt == 0 {
			break
		}
		notePaths, err := store.CurrentNoteMetadataPaths(ctx)
		if err != nil {
			return graphpresentation.FolderOverview{}, err
		}
		stateAfter, err := store.GetNoteMetadataState(ctx)
		if err != nil {
			return graphpresentation.FolderOverview{}, err
		}
		if stateAfter.Ready && stateAfter.LoadedAt > 0 && stateAfter == stateBefore {
			s.rememberPublishedNoteFolders(store, notePaths)
			return s.projectNotesOnlyFolderOverview(notePaths), nil
		}
		if !stateAfter.Ready || stateAfter.LoadedAt == 0 {
			stateBefore = stateAfter
			break
		}
	}

	// Metadata is not ready (ownership transition or interrupted/partial
	// publication). Never read AllNoteMetadataPaths as a live response: it
	// retains un-tombstoned rows left behind by interrupted derivations.
	// During a transient transition after a verified ready snapshot on this
	// store, keep serving that snapshot filtered by current ignore and live
	// ownership rules.
	if cached, ok := s.lastPublishedNoteFolders(store); ok {
		return s.projectNotesOnlyFolderOverview(cached), nil
	}

	// Distinguish an unready or partial metadata store (explicit ready=0,
	// pending ownership reconciliation, or un-tombstoned notes rows) from a
	// legacy synthetic store that never populated note metadata at all.
	if stateBefore.LoadedAt > 0 {
		return graphpresentation.FolderOverview{}, errIndexInitializing
	}
	_, pendingReconciliation, err := store.PendingOwnershipReconciliation(ctx)
	if err != nil {
		return graphpresentation.FolderOverview{}, err
	}
	if pendingReconciliation {
		return graphpresentation.FolderOverview{}, errIndexInitializing
	}
	unreadyNotes, err := store.AllNoteMetadataPaths(ctx)
	if err != nil {
		return graphpresentation.FolderOverview{}, err
	}
	if len(unreadyNotes) > 0 {
		return graphpresentation.FolderOverview{}, errIndexInitializing
	}

	// Legacy or synthetic stores with no note metadata rows and no pending
	// ownership reconciliation fall back to an uncached notes-only graph read
	// without loading code files or disturbing Explorer's cached global graph.
	graph, err := s.buildGlobalGraphUncached(ctx, 200000, defaultModuleDepth, true, false)
	if err != nil {
		return graphpresentation.FolderOverview{}, err
	}
	overview := graphpresentation.ProjectFolderOverview(graph)
	overview.Links = []graphpresentation.FolderLink{}
	overview.NestedTypes = []graphpresentation.NestedTypeCount{}
	links := paths.NewSymlinkCache()
	filtered := overview.Files[:0]
	for _, node := range overview.Files {
		if node.Kind != "note" {
			continue
		}
		notePath := firstGraphString(node.NotePath, node.Path)
		if notePath == "" || !s.noteFolderPathOwned(notePath, links) {
			continue
		}
		filtered = append(filtered, node)
	}
	overview.Files = filtered
	return overview, nil
}

func (s *Server) rememberPublishedNoteFolders(store *semdb.Store, notePaths []string) {
	snapshot := make([]string, len(notePaths))
	copy(snapshot, notePaths)
	s.noteFoldersMu.Lock()
	s.lastNoteFolders = &publishedNoteFolders{store: store, paths: snapshot}
	s.noteFoldersMu.Unlock()
}

func (s *Server) lastPublishedNoteFolders(store *semdb.Store) ([]string, bool) {
	s.noteFoldersMu.Lock()
	defer s.noteFoldersMu.Unlock()
	if s.lastNoteFolders == nil || s.lastNoteFolders.store != store {
		return nil, false
	}
	return s.lastNoteFolders.paths, true
}

func (s *Server) projectNotesOnlyFolderOverview(notePaths []string) graphpresentation.FolderOverview {
	ignoreMatcher := s.runtime.IgnoreMatcher()
	links := paths.NewSymlinkCache()
	files := make([]graphpresentation.GraphNode, 0, len(notePaths))
	for _, notePath := range notePaths {
		if notePath == "" {
			continue
		}
		if ignoreMatcher != nil && ignoreMatcher.IsIgnored(notePath, false) {
			continue
		}
		if !s.noteFolderPathOwned(notePath, links) {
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
	return graphpresentation.FolderOverview{
		Files:       files,
		Links:       []graphpresentation.FolderLink{},
		NestedTypes: []graphpresentation.NestedTypeCount{},
		Truncated:   false,
	}
}

func (s *Server) noteFolderPathOwned(path string, links *paths.SymlinkCache) bool {
	if s == nil {
		return false
	}
	if s.cfg.NotePathOwned != nil {
		return s.cfg.NotePathOwned(path, links)
	}
	if s.catalog != nil {
		return s.catalog.noteOwned(path, links)
	}
	return true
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
