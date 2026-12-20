package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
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
	srv.graphCache.mu.Lock()
	require.Nil(t, srv.graphCache.global)
	srv.graphCache.mu.Unlock()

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

	srv.graphCache.mu.Lock()
	cachedGlobal := srv.graphCache.global
	srv.graphCache.mu.Unlock()
	require.NotNil(t, cachedGlobal)

	// Explicit notesOnly=false preserves the full Explorer response as well.
	fullExplicit := getFolderOverviewHTTP(t, srv, "/api/v1/graphs/folders?notesOnly=false")
	require.Equal(t, full, fullExplicit)

	// A subsequent notesOnly request must not evict Explorer's cached global graph.
	_ = getFolderOverviewHTTP(t, srv, "/api/v1/graphs/folders?notesOnly=true")
	srv.graphCache.mu.Lock()
	require.Same(t, cachedGlobal, srv.graphCache.global)
	srv.graphCache.mu.Unlock()
}

func TestGraphFoldersNotesOnlyHonorsIgnoreRulesAndTransientMetadataState(t *testing.T) {
	fixture := prepareWebFixtureVault(t)
	srv := newFixtureServer(t, fixture, nil)

	baseline := getFolderOverviewHTTP(t, srv, "/api/v1/graphs/folders?notesOnly=true")
	require.Contains(t, folderNotePaths(baseline.Files), "notes/task-flow.md")

	// Runtime ignore changes filter out ignored notes immediately.
	srv.runtime.SetIgnoreMatcher(vaultignore.NewMatcher([]string{"notes/task-flow.md"}))
	ignored := getFolderOverviewHTTP(t, srv, "/api/v1/graphs/folders?notesOnly=true")
	require.NotContains(t, folderNotePaths(ignored.Files), "notes/task-flow.md")

	// Restoring ignore rules brings the note back.
	srv.runtime.SetIgnoreMatcher(nil)
	restored := getFolderOverviewHTTP(t, srv, "/api/v1/graphs/folders?notesOnly=true")
	require.Contains(t, folderNotePaths(restored.Files), "notes/task-flow.md")

	// Transient metadata state resets (ready=0 or missing row during ownership
	// refresh) keep serving materialized indexed notes without falling back to
	// the full global graph build.
	_, err := fixture.intelStore.DB().ExecContext(t.Context(), `UPDATE note_metadata_state SET ready = 0`)
	require.NoError(t, err)
	unready := getFolderOverviewHTTP(t, srv, "/api/v1/graphs/folders?notesOnly=true")
	require.Equal(t, folderNotePaths(baseline.Files), folderNotePaths(unready.Files))

	_, err = fixture.intelStore.DB().ExecContext(t.Context(), `DELETE FROM note_metadata_state`)
	require.NoError(t, err)
	cleared := getFolderOverviewHTTP(t, srv, "/api/v1/graphs/folders?notesOnly=true")
	require.Equal(t, folderNotePaths(baseline.Files), folderNotePaths(cleared.Files))

	srv.graphCache.mu.Lock()
	require.Nil(t, srv.graphCache.global)
	srv.graphCache.mu.Unlock()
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

	// Deleting every indexed note after metadata has loaded returns an empty
	// notes list without falling back to the global code graph.
	_, err = fixture.intelStore.DB().ExecContext(t.Context(), `DELETE FROM notes`)
	require.NoError(t, err)
	empty := getFolderOverviewHTTP(t, srv, "/api/v1/graphs/folders?notesOnly=true")
	require.False(t, empty.NeedsIndex)
	require.Empty(t, empty.Files)
	require.Empty(t, empty.Links)

	srv.graphCache.mu.Lock()
	require.Nil(t, srv.graphCache.global)
	srv.graphCache.mu.Unlock()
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

		srv.graphCache.mu.Lock()
		require.Nil(t, srv.graphCache.global)
		srv.graphCache.mu.Unlock()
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
