package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	"github.com/atomicobject/rhizome/pkg/app/graphpresentation"
	"github.com/atomicobject/rhizome/pkg/paths"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	vaultignore "github.com/atomicobject/rhizome/pkg/vault/ignore"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func getFolderOverviewHTTP(t *testing.T, srv *Server, target string) graphpresentation.FolderOverview {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, newApplicationRequest(http.MethodGet, target, nil))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var overview graphpresentation.FolderOverview
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &overview))
	return overview
}

func cachedGlobalGraphEntry(srv *Server) *graphCacheEntry {
	srv.graphCache.mu.Lock()
	defer srv.graphCache.mu.Unlock()
	return srv.graphCache.global
}

func folderNotePaths(files []graphpresentation.GraphNode) []string {
	out := make([]string, 0, len(files))
	for _, file := range files {
		if file.Kind == "note" {
			out = append(out, firstGraphString(file.NotePath, file.Path))
		}
	}
	return out
}

func TestGraphFoldersNotesOnlySkipsGlobalGraphAndPreservesExplorerOverview(t *testing.T) {
	fixture := prepareWebFixtureVault(t)
	srv := newFixtureServer(t, fixture, nil)

	notesOnly := getFolderOverviewHTTP(t, srv, "/api/v1/graphs/folders?notesOnly=true")
	require.False(t, notesOnly.NeedsIndex)
	require.False(t, notesOnly.Truncated)
	require.NotEmpty(t, notesOnly.Files)
	require.Empty(t, notesOnly.Links)
	require.Empty(t, notesOnly.NestedTypes)
	require.Nil(t, notesOnly.Titles)
	for _, node := range notesOnly.Files {
		require.Equal(t, "note", node.Kind)
		require.NotEmpty(t, node.Path)
		require.Equal(t, node.Path, node.NotePath)
		require.Equal(t, "note:"+node.Path, node.ID)
		require.Equal(t, paths.NoteTitle(node.Path), node.Label)
	}

	// notesOnly=true must not populate or touch the global graph cache used by Explorer.
	require.Nil(t, cachedGlobalGraphEntry(srv))

	// Full /api/v1/graphs/folders keeps code files, links, titles, and populates the Explorer cache.
	full := getFolderOverviewHTTP(t, srv, "/api/v1/graphs/folders")
	require.False(t, full.NeedsIndex)
	require.NotEmpty(t, full.Links)
	require.NotEmpty(t, full.Titles)
	hasCode := false
	for _, node := range full.Files {
		if node.Kind == "code" {
			hasCode = true
			break
		}
	}
	require.True(t, hasCode, "Explorer folder overview must retain code files")
	require.ElementsMatch(t, folderNotePaths(full.Files), folderNotePaths(notesOnly.Files))

	cachedGlobal := cachedGlobalGraphEntry(srv)
	require.NotNil(t, cachedGlobal)

	// Explicit notesOnly=false preserves the full Explorer response as well.
	fullExplicit := getFolderOverviewHTTP(t, srv, "/api/v1/graphs/folders?notesOnly=false")
	require.Equal(t, full, fullExplicit)

	// A subsequent notesOnly request must not evict Explorer's cached global graph.
	_ = getFolderOverviewHTTP(t, srv, "/api/v1/graphs/folders?notesOnly=true")
	require.Same(t, cachedGlobal, cachedGlobalGraphEntry(srv))
}

func TestGraphFoldersNotesOnlyRejectsColdUnreadyAndPartialIndexes(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, store *semdb.Store)
	}{
		{
			name: "note_metadata_state ready=0 with stale deleted/renamed rows",
			setup: func(t *testing.T, store *semdb.Store) {
				_, err := store.DB().ExecContext(t.Context(), `
					INSERT INTO notes(path, title, indexed_at) VALUES ('notes/stale-deleted.md', 'Stale', 1);
					UPDATE note_metadata_state SET ready = 0;
				`)
				require.NoError(t, err)
			},
		},
		{
			name: "note_metadata_state deleted during interrupted publication with stale rows",
			setup: func(t *testing.T, store *semdb.Store) {
				_, err := store.DB().ExecContext(t.Context(), `
					INSERT INTO notes(path, title, indexed_at) VALUES ('notes/stale-renamed.md', 'Stale', 1);
					DELETE FROM note_metadata_state;
				`)
				require.NoError(t, err)
			},
		},
		{
			name: "pending ownership reconciliation with cleared metadata state",
			setup: func(t *testing.T, store *semdb.Store) {
				_, err := store.DB().ExecContext(t.Context(), `
					DELETE FROM notes;
					DELETE FROM note_metadata_state;
					INSERT INTO index_metadata(key, value) VALUES ('ownership_reconciliation_generation', '2')
					ON CONFLICT(key) DO UPDATE SET value = excluded.value;
					INSERT INTO index_metadata(key, value) VALUES ('ownership_reconciliation_acknowledged_generation', '1')
					ON CONFLICT(key) DO UPDATE SET value = excluded.value;
				`)
				require.NoError(t, err)
			},
		},
		{
			name: "ready metadata with unacknowledged ownership reconciliation generation",
			setup: func(t *testing.T, store *semdb.Store) {
				_, err := store.DB().ExecContext(t.Context(), `
					INSERT INTO notes(path, title, indexed_at) VALUES ('notes/stale-deleted.md', 'Stale', 1);
					INSERT INTO index_metadata(key, value) VALUES ('ownership_reconciliation_generation', '3')
					ON CONFLICT(key) DO UPDATE SET value = excluded.value;
					INSERT INTO index_metadata(key, value) VALUES ('ownership_reconciliation_acknowledged_generation', '2')
					ON CONFLICT(key) DO UPDATE SET value = excluded.value;
				`)
				require.NoError(t, err)
			},
		},
		{
			name: "placeholder indexed_at=0 note row with stale intel_doc_sections",
			setup: func(t *testing.T, store *semdb.Store) {
				_, err := store.DB().ExecContext(t.Context(), `
					DELETE FROM notes;
					DELETE FROM note_metadata_state;
					INSERT INTO notes(path, title, indexed_at) VALUES ('notes/stale-deleted.md', 'Placeholder', 0);
					INSERT OR REPLACE INTO intel_doc_sections(section_id, path, title, level, start_byte, end_byte, content, fingerprint, updated_at)
					VALUES ('stale-sec', 'notes/stale-renamed.md', 'Stale', 1, 0, 7, '# Stale', 'fp-stale', 1);
				`)
				require.NoError(t, err)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fixture := prepareWebFixtureVault(t)
			tc.setup(t, fixture.intelStore)
			srv := newFixtureServer(t, fixture, nil)

			rec := httptest.NewRecorder()
			srv.Handler().ServeHTTP(rec, newApplicationRequest(http.MethodGet, "/api/v1/graphs/folders?notesOnly=true", nil))
			require.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
			require.Equal(t, "5", rec.Header().Get("Retry-After"))
			require.Contains(t, rec.Body.String(), PublicErrorIndexInitializing)
			require.NotContains(t, rec.Body.String(), "stale-deleted.md")
			require.NotContains(t, rec.Body.String(), "stale-renamed.md")
			require.Nil(t, cachedGlobalGraphEntry(srv))
		})
	}
}

func TestGraphFoldersNotesOnlyHonorsIgnoreLiveOwnershipAndTransientTransitions(t *testing.T) {
	fixture := prepareWebFixtureVault(t)
	srv := newFixtureServer(t, fixture, nil)

	baseline := getFolderOverviewHTTP(t, srv, "/api/v1/graphs/folders?notesOnly=true")
	require.Contains(t, folderNotePaths(baseline.Files), "notes/task-flow.md")

	// Runtime ignore changes filter out ignored notes immediately.
	srv.runtime.SetIgnoreMatcher(vaultignore.NewMatcher([]string{"notes/task-flow.md"}))
	ignored := getFolderOverviewHTTP(t, srv, "/api/v1/graphs/folders?notesOnly=true")
	require.NotContains(t, folderNotePaths(ignored.Files), "notes/task-flow.md")
	srv.runtime.SetIgnoreMatcher(nil)

	// Stale ownership is filtered out immediately via live NotePathOwned,
	// sharing one request-scoped SymlinkCache across all checked paths.
	var mu sync.Mutex
	var caches []*paths.SymlinkCache
	owned := map[string]bool{"notes/task-flow.md": false}
	srv.cfg.NotePathOwned = func(path string, links *paths.SymlinkCache) bool {
		mu.Lock()
		caches = append(caches, links)
		allowed, override := owned[path]
		mu.Unlock()
		if override {
			return allowed
		}
		return true
	}
	unowned := getFolderOverviewHTTP(t, srv, "/api/v1/graphs/folders?notesOnly=true")
	require.NotContains(t, folderNotePaths(unowned.Files), "notes/task-flow.md")
	require.NotEmpty(t, caches)
	require.NotNil(t, caches[0])
	for _, cache := range caches {
		require.Same(t, caches[0], cache, "one request must share one SymlinkCache")
	}

	// Re-admit notes/task-flow.md, capture a verified ready snapshot, then clear
	// note_metadata_state and inject an unready stale row into notes.
	mu.Lock()
	owned["notes/task-flow.md"] = true
	mu.Unlock()
	ready := getFolderOverviewHTTP(t, srv, "/api/v1/graphs/folders?notesOnly=true")
	require.Contains(t, folderNotePaths(ready.Files), "notes/task-flow.md")

	_, err := fixture.intelStore.DB().ExecContext(t.Context(), `
		INSERT INTO notes(path, title, indexed_at) VALUES ('notes/unready-ghost.md', 'Ghost', 1);
		DELETE FROM note_metadata_state;
	`)
	require.NoError(t, err)

	// During the transient unready window, FilesPanel keeps the last verified
	// ready snapshot, never newly advertises unready rows from SQLite, and still
	// applies live ownership changes immediately.
	transition := getFolderOverviewHTTP(t, srv, "/api/v1/graphs/folders?notesOnly=true")
	require.Equal(t, folderNotePaths(ready.Files), folderNotePaths(transition.Files))
	require.NotContains(t, folderNotePaths(transition.Files), "notes/unready-ghost.md")

	mu.Lock()
	owned["notes/task-flow.md"] = false
	mu.Unlock()
	transitionRevoked := getFolderOverviewHTTP(t, srv, "/api/v1/graphs/folders?notesOnly=true")
	require.NotContains(t, folderNotePaths(transitionRevoked.Files), "notes/task-flow.md")
	require.NotContains(t, folderNotePaths(transitionRevoked.Files), "notes/unready-ghost.md")

	// Even if note_metadata_state is republished as ready while ownership
	// reconciliation is still unacknowledged, keep the last verified snapshot
	// and never advertise unreconciled rows.
	_, err = fixture.intelStore.DB().ExecContext(t.Context(), `
		INSERT INTO note_metadata_state(notes_hash, raw_notes_hash, loaded_at, ready)
		VALUES ('republished-before-ack', '', 999, 1);
		INSERT INTO index_metadata(key, value) VALUES ('ownership_reconciliation_generation', '4')
		ON CONFLICT(key) DO UPDATE SET value = excluded.value;
		INSERT INTO index_metadata(key, value) VALUES ('ownership_reconciliation_acknowledged_generation', '3')
		ON CONFLICT(key) DO UPDATE SET value = excluded.value;
	`)
	require.NoError(t, err)
	unacked := getFolderOverviewHTTP(t, srv, "/api/v1/graphs/folders?notesOnly=true")
	require.NotContains(t, folderNotePaths(unacked.Files), "notes/unready-ghost.md")
	require.NotContains(t, folderNotePaths(unacked.Files), "notes/task-flow.md")

	// Once ownership reconciliation is acknowledged, the atomic snapshot reports
	// Ready=true with paths from the same SQLite read transaction.
	_, err = fixture.intelStore.DB().ExecContext(t.Context(), `
		DELETE FROM notes WHERE path = 'notes/unready-ghost.md';
		INSERT INTO index_metadata(key, value) VALUES ('ownership_reconciliation_acknowledged_generation', '4')
		ON CONFLICT(key) DO UPDATE SET value = excluded.value;
	`)
	require.NoError(t, err)
	mu.Lock()
	owned["notes/task-flow.md"] = true
	mu.Unlock()
	snap, err := fixture.intelStore.NoteFolderPathsSnapshot(t.Context())
	require.NoError(t, err)
	require.True(t, snap.Ready)
	require.False(t, snap.PendingReconciliation)
	require.Contains(t, snap.Paths, "notes/task-flow.md")
	reconciled := getFolderOverviewHTTP(t, srv, "/api/v1/graphs/folders?notesOnly=true")
	require.Equal(t, folderNotePaths(ready.Files), folderNotePaths(reconciled.Files))

	// Overlapping older snapshots must not overwrite a newer saved snapshot.
	newerSnap := semdb.NoteFolderSnapshot{
		Ready:           true,
		WriteGeneration: snap.WriteGeneration + 10,
		LoadedAt:        snap.LoadedAt + 10,
		Paths:           []string{"notes/renamed.md"},
	}
	olderByGen := semdb.NoteFolderSnapshot{
		Ready:           true,
		WriteGeneration: snap.WriteGeneration + 9,
		LoadedAt:        snap.LoadedAt + 20,
		Paths:           []string{"notes/stale-before-rename.md"},
	}
	olderByLoadedAt := semdb.NoteFolderSnapshot{
		Ready:           true,
		WriteGeneration: snap.WriteGeneration + 10,
		LoadedAt:        snap.LoadedAt + 5,
		Paths:           []string{"notes/stale-same-gen.md"},
	}
	srv.rememberPublishedNoteFolders(fixture.intelStore, newerSnap)
	srv.rememberPublishedNoteFolders(fixture.intelStore, olderByGen)
	srv.rememberPublishedNoteFolders(fixture.intelStore, olderByLoadedAt)
	saved, ok := srv.lastPublishedNoteFolders(fixture.intelStore)
	require.True(t, ok)
	require.Equal(t, []string{"notes/renamed.md"}, saved)

	require.Nil(t, cachedGlobalGraphEntry(srv))
}

func TestGraphFoldersNotesOnlyReflectsAddedRenamedDeletedNotesAndEmptyVault(t *testing.T) {
	fixture := prepareOntologyFixtureVault(t)
	srv := newFixtureServer(t, fixture, &Runtime{IntelStore: fixture.intelStore})

	initial := getFolderOverviewHTTP(t, srv, "/api/v1/graphs/folders?notesOnly=true")
	require.NotEmpty(t, initial.Files)

	// Add a new note and republish.
	addedPath := "notes/added-note.md"
	require.NoError(t, os.MkdirAll(filepath.Join(fixture.root, "notes"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(fixture.root, addedPath), []byte("# Added\n"), 0o644))
	_, err := ontologytest.Publish(t.Context(), testkit.NoteMetadataIndexer(t), fixture.vaultDef, &obsidian.Note{}, fixture.intelStore)
	require.NoError(t, err)

	afterAdd := getFolderOverviewHTTP(t, srv, "/api/v1/graphs/folders?notesOnly=true")
	require.Contains(t, folderNotePaths(afterAdd.Files), addedPath)

	// Rename the note and republish.
	renamedPath := "notes/renamed-note.md"
	require.NoError(t, os.Rename(filepath.Join(fixture.root, addedPath), filepath.Join(fixture.root, renamedPath)))
	_, err = ontologytest.Publish(t.Context(), testkit.NoteMetadataIndexer(t), fixture.vaultDef, &obsidian.Note{}, fixture.intelStore)
	require.NoError(t, err)

	afterRename := getFolderOverviewHTTP(t, srv, "/api/v1/graphs/folders?notesOnly=true")
	require.NotContains(t, folderNotePaths(afterRename.Files), addedPath)
	require.Contains(t, folderNotePaths(afterRename.Files), renamedPath)

	// Delete the note and republish.
	require.NoError(t, os.Remove(filepath.Join(fixture.root, renamedPath)))
	_, err = ontologytest.Publish(t.Context(), testkit.NoteMetadataIndexer(t), fixture.vaultDef, &obsidian.Note{}, fixture.intelStore)
	require.NoError(t, err)

	afterDelete := getFolderOverviewHTTP(t, srv, "/api/v1/graphs/folders?notesOnly=true")
	require.NotContains(t, folderNotePaths(afterDelete.Files), renamedPath)
	require.Equal(t, folderNotePaths(initial.Files), folderNotePaths(afterDelete.Files))

	// Deleting every indexed note while metadata state stays ready returns an
	// empty notes list without falling back to the global code graph.
	_, err = fixture.intelStore.DB().ExecContext(t.Context(), `DELETE FROM notes`)
	require.NoError(t, err)
	empty := getFolderOverviewHTTP(t, srv, "/api/v1/graphs/folders?notesOnly=true")
	require.False(t, empty.NeedsIndex)
	require.Empty(t, empty.Files)
	require.Empty(t, empty.Links)

	require.Nil(t, cachedGlobalGraphEntry(srv))
}

func TestGraphFoldersNotesOnlyLegacyFallbackNeedsIndexAndBoundaries(t *testing.T) {
	t.Run("missing intel store returns needsIndex", func(t *testing.T) {
		srv := newGraphCacheServer(t)
		srv.runtime.SetIntelStore(nil)
		overview, err := srv.notesOnlyFolderOverview(t.Context())
		require.NoError(t, err)
		require.True(t, overview.NeedsIndex)
		require.Empty(t, overview.Files)
		require.Empty(t, overview.Links)
		require.Empty(t, overview.NestedTypes)
	})

	t.Run("legacy store without note metadata falls back to notes-only graph without code files", func(t *testing.T) {
		store, err := semdb.Open(filepath.Join(t.TempDir(), "legacy.sqlite"))
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })

		_, err = store.DB().ExecContext(t.Context(), `
			INSERT INTO intel_doc_sections(section_id, path, title, level, start_byte, end_byte, content, fingerprint, updated_at)
			VALUES ('s1', 'docs/legacy.md', 'Legacy', 1, 0, 8, '# Legacy', 'fp1', 1);
			INSERT INTO files(path, lang, hash, mtime)
			VALUES ('pkg/main.go', 'go', 'h1', 1);
		`)
		require.NoError(t, err)

		srv := newGraphCacheServer(t)
		srv.runtime.SetIntelStore(store)
		overview, err := srv.notesOnlyFolderOverview(t.Context())
		require.NoError(t, err)
		require.Equal(t, []string{"docs/legacy.md"}, folderNotePaths(overview.Files))
		require.Len(t, overview.Files, 1)
		require.Empty(t, overview.Links)
		require.Empty(t, overview.NestedTypes)
		require.Nil(t, cachedGlobalGraphEntry(srv))
	})

	t.Run("descriptor-only html notes excluded by catalog ownership", func(t *testing.T) {
		root := t.TempDir()
		rel := "notes/decision.html"
		require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, filepath.FromSlash(rel)), []byte("<h1>Decision</h1>"), 0o644))
		catalog, err := NewFileCatalog(obsidian.VaultDefinition{Root: root, Includes: []string{"notes/*.html"}}, nil, testkit.DescriptorOnlyHTMLNoteMetadataIndexer(t))
		require.NoError(t, err)

		store, err := semdb.Open(filepath.Join(t.TempDir(), "descriptor.sqlite"))
		require.NoError(t, err)
		t.Cleanup(func() { _ = store.Close() })
		require.NoError(t, store.ReplaceNoteMetadataSnapshot(t.Context(), semdb.NoteMetadataSnapshot{
			State: semdb.NoteMetadataState{NotesHash: "h1", LoadedAt: 1, Ready: true},
			Notes: []semdb.NoteMetadataRow{{Path: rel, Title: "Decision", FormatID: "html", IndexedAt: 1}},
		}))

		srv := newGraphCacheServer(t)
		srv.catalog = catalog
		srv.runtime.SetIntelStore(store)
		overview, err := srv.notesOnlyFolderOverview(t.Context())
		require.NoError(t, err)
		require.Empty(t, overview.Files)
	})

	t.Run("enforces method, host, and index-readiness boundaries", func(t *testing.T) {
		fixture := prepareWebFixtureVault(t)
		rt := &Runtime{IntelStore: fixture.intelStore}
		rt.EnableIndexGate()
		srv := newFixtureServer(t, fixture, rt)

		// Rejects non-GET with 405.
		postRec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(postRec, newApplicationRequest(http.MethodPost, "/api/v1/graphs/folders?notesOnly=true", nil))
		require.Equal(t, http.StatusMethodNotAllowed, postRec.Code)

		// Rejects untrusted Host header with 403.
		hostReq := newApplicationRequest(http.MethodGet, "/api/v1/graphs/folders?notesOnly=true", nil)
		hostReq.Host = "evil.example.test"
		hostRec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(hostRec, hostReq)
		require.Equal(t, http.StatusForbidden, hostRec.Code)

		// Respects closed index readiness gate.
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		gateReq := newApplicationRequest(http.MethodGet, "/api/v1/graphs/folders?notesOnly=true", nil).WithContext(ctx)
		gateRec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(gateRec, gateReq)
		require.Equal(t, http.StatusServiceUnavailable, gateRec.Code)
	})
}
