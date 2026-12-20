package bootstrap

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	appruntime "github.com/atomicobject/rhizome/pkg/app/runtime"
	anchorsqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/atomicobject/rhizome/pkg/vault/watchhub"
	sqlite3 "github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/require"
)

func withWatcherSQLiteAuthorizer(t *testing.T, store *anchorsqlite.Store, fn func(op int, table, column, database string) int) func() {
	t.Helper()
	db := store.DB()
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	conn, err := db.Conn(context.Background())
	require.NoError(t, err)
	require.NoError(t, conn.Raw(func(raw any) error {
		raw.(*sqlite3.SQLiteConn).RegisterAuthorizer(fn)
		return nil
	}))
	require.NoError(t, conn.Close())
	cleared := false
	clear := func() {
		if cleared {
			return
		}
		cleared = true
		c, err := db.Conn(context.Background())
		if err != nil {
			return
		}
		_ = c.Raw(func(raw any) error {
			raw.(*sqlite3.SQLiteConn).RegisterAuthorizer(nil)
			return nil
		})
		_ = c.Close()
	}
	t.Cleanup(clear)
	return clear
}

func isWatcherIncidentEdgeRead(op int, table, column, database string) bool {
	if op != sqlite3.SQLITE_READ || table != "graph_doc_edges" || database != "main" {
		return false
	}
	return column == "confidence" || column == "confidence_score" || column == "link_text" || column == "source_location"
}

func newDeferralWatcherFixture(t *testing.T) (string, *unifiedSemanticWatcher, *anchorsqlite.Store, *[]publishedEvent) {
	t.Helper()
	root := t.TempDir()
	write := func(rel, body string) {
		t.Helper()
		abs := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(abs), 0o755))
		require.NoError(t, os.WriteFile(abs, []byte(body), 0o600))
	}
	write(".rhizome/config.yml", `notes:
  includes: ["notes/*.md"]
  links: both
code:
  enabled: false
noteEmbeddings:
  enabled: false
codeEmbeddings:
  enabled: false
`)
	write(".rhizome/ignore", "notes/ignored.md\n")
	write(".rhizome/ontology/schema.graphql", `type Record @node(paths: ["notes/*.md"]) { summary: String }`)
	write("notes/source.md", "---\nsummary: source\n---\n# Source\nSee [[target|Primary Label]] and [[NEW_ALIAS]].\n")
	write("notes/target.md", "---\nsummary: target\n---\n# Target\nSee [[source]].\n")
	write("notes/untouched.md", "---\nsummary: untouched\n---\n# Untouched\nSee [[target|Keeper Label]].\n")
	write("notes/ignored.md", "# Ignored\n")
	write("map.png", "png-v1")

	cfg, err := repoconfig.Load(root)
	require.NoError(t, err)
	def := repoconfig.LocalConfigToDefinition(root, cfg.Local)
	w, store := newLiveOwnershipTestWatcher(t, root, def)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	w.codeCfg = cfg.Code
	w.configuration = &cfg
	var events []publishedEvent
	w.publishEvent = func(kind string, data any) {
		events = append(events, publishedEvent{Kind: kind, Data: data})
	}
	w.retainWatchEvents(nil, true)
	runOwnershipBatch(t, w)
	requireLiveOwnershipCompleted(t, w)
	work, err := store.PendingDerivedWork(t.Context(), w.opts.Now(), 64)
	require.NoError(t, err)
	if len(work) > 0 {
		require.NoError(t, store.AckDerivedWork(t.Context(), work))
	}
	events = nil
	return root, w, store, &events
}

func TestLiveWatcherUnownedAttachmentSkipsBaselineAndGraphReads(t *testing.T) {
	t.Parallel()
	root, w, store, events := newDeferralWatcherFixture(t)
	graphBefore := queryGraphGeneration(t, store)
	fullBefore := w.fullDiscoveries.Load()

	mapAbs := filepath.Join(root, "map.png")
	ignoredAbs := filepath.Join(root, "notes", "ignored.md")
	require.NoError(t, os.WriteFile(mapAbs, []byte("png-v2"), 0o600))
	require.NoError(t, os.WriteFile(ignoredAbs, []byte("# Ignored updated\n"), 0o600))

	var blockedReads atomic.Int64
	clear := withWatcherSQLiteAuthorizer(t, store, func(op int, table, _, database string) int {
		if op == sqlite3.SQLITE_READ && database == "main" &&
			(table == "note_metadata_state" || table == "note_property_values" || table == "graph_doc_edges") {
			blockedReads.Add(1)
			return sqlite3.SQLITE_DENY
		}
		return sqlite3.SQLITE_OK
	})

	w.retainHubEvents(t.Context(), []watchhub.WatchEvent{
		{RelPath: "map.png", AbsPath: mapAbs, Op: watchhub.OpWrite},
		{RelPath: "notes/ignored.md", AbsPath: ignoredAbs, Op: watchhub.OpWrite, Ignored: true},
	})
	runOwnershipBatch(t, w)
	clear()

	requireLiveOwnershipCompleted(t, w)
	require.Zero(t, blockedReads.Load(), "validation-only watcher batch must not read baseline metadata or graph_doc_edges")
	require.Equal(t, fullBefore, w.fullDiscoveries.Load())
	require.Equal(t, graphBefore, queryGraphGeneration(t, store))
	require.Zero(t, queryDerivedWorkCount(t, store))
	require.Equal(t, []publishedEvent{{
		Kind: appruntime.GlobalEventValidationInvalidated,
		Data: map[string]any{"source": "vault-runtime", "paths": []string{"map.png", "notes/ignored.md"}},
	}}, *events)
}

func TestLiveWatcherMixedBatchAndInPlaceEditSkipIncidentGraphReads(t *testing.T) {
	t.Parallel()
	root, w, store, events := newDeferralWatcherFixture(t)
	fullBefore := w.fullDiscoveries.Load()

	mapAbs := filepath.Join(root, "map.png")
	targetAbs := filepath.Join(root, "notes", "target.md")
	require.NoError(t, os.WriteFile(mapAbs, []byte("png-v3"), 0o600))
	require.NoError(t, os.WriteFile(targetAbs, []byte("---\nsummary: target-updated\n---\n# Target\nIn-place body edit. See [[source]].\n"), 0o600))

	var incidentReads atomic.Int64
	clear := withWatcherSQLiteAuthorizer(t, store, func(op int, table, column, database string) int {
		if isWatcherIncidentEdgeRead(op, table, column, database) {
			incidentReads.Add(1)
			return sqlite3.SQLITE_DENY
		}
		return sqlite3.SQLITE_OK
	})

	w.retainHubEvents(t.Context(), []watchhub.WatchEvent{
		{RelPath: "map.png", AbsPath: mapAbs, Op: watchhub.OpWrite},
		{RelPath: "notes/target.md", AbsPath: targetAbs, Op: watchhub.OpWrite},
	})
	runOwnershipBatch(t, w)
	clear()

	requireLiveOwnershipCompleted(t, w)
	require.Zero(t, incidentReads.Load(), "mixed batch with in-place note edit must not read incident graph_doc_edges")
	require.Equal(t, fullBefore, w.fullDiscoveries.Load())
	require.Equal(t, []string{appruntime.GlobalEventNodeChanged, appruntime.GlobalEventValidationInvalidated}, eventKinds(*events))
	require.Equal(t, []string{"notes/target.md"}, (*events)[0].Data.(map[string]any)["paths"])
	require.Equal(t, []string{"notes/target.md", "map.png"}, (*events)[1].Data.(map[string]any)["paths"])
	require.Zero(t, queryDerivedSequencePathCount(t, store, "map.png"))

	matches, err := store.NoteLinkTextMatches(t.Context(), []string{"Primary Label"}, 0)
	require.NoError(t, err)
	require.Len(t, matches, 1)
	require.Equal(t, "notes/source.md", matches[0].SrcPath)
}

func TestLiveWatcherNonInPlaceAliasDeletionAndRecovery(t *testing.T) {
	t.Parallel()
	root, w, store, events := newDeferralWatcherFixture(t)
	ctx := t.Context()
	targetAbs := filepath.Join(root, "notes", "target.md")
	mapAbs := filepath.Join(root, "map.png")

	t.Run("non_in_place_heading_edit_restores_incoming_link_text", func(t *testing.T) {
		*events = nil
		require.NoError(t, os.WriteFile(targetAbs, []byte("---\nsummary: target-heading\n---\n# Target\n\n## Added Heading\nSee [[source]].\n"), 0o600))
		w.retainHubEvents(ctx, []watchhub.WatchEvent{{RelPath: "notes/target.md", AbsPath: targetAbs, Op: watchhub.OpWrite}})
		runOwnershipBatch(t, w)
		requireLiveOwnershipCompleted(t, w)

		matches, err := store.NoteLinkTextMatches(ctx, []string{"Keeper Label"}, 0)
		require.NoError(t, err)
		require.Len(t, matches, 1)
		require.Equal(t, "notes/untouched.md", matches[0].SrcPath)
	})

	t.Run("alias_change_resolves_incoming_link_from_untouched_source", func(t *testing.T) {
		*events = nil
		require.NoError(t, os.WriteFile(targetAbs, []byte("---\nsummary: target-alias\naliases: [NEW_ALIAS]\n---\n# Target\nSee [[source]].\n"), 0o600))
		w.retainHubEvents(ctx, []watchhub.WatchEvent{{RelPath: "notes/target.md", AbsPath: targetAbs, Op: watchhub.OpWrite}})
		runOwnershipBatch(t, w)
		requireLiveOwnershipCompleted(t, w)

		edges, err := store.GraphDocEdgesWithConfidenceForPaths(ctx, []string{"notes/target.md"})
		require.NoError(t, err)
		foundAlias := false
		for _, edge := range edges {
			if edge.SrcPath == "notes/source.md" && edge.DstPath == "notes/target.md" && edge.Kind == "note_link:wikilink:alias" {
				foundAlias = true
			}
		}
		require.True(t, foundAlias, "adding an alias must resolve previously unresolved incoming alias links")
	})

	t.Run("pending_recovery_runs_full_discovery_even_on_attachment_event", func(t *testing.T) {
		*events = nil
		_, err := store.ApplyOwnershipTransitions(ctx, []anchorsqlite.OwnershipTransition{{
			Path: "notes/orphaned.md", Target: anchorsqlite.OwnershipTargetNote,
			Note: &anchorsqlite.NoteSourceState{
				Title: "Orphaned", FormatID: "markdown", ContentHash: "orphaned", Mtime: 1, Size: 1,
				ProviderVersion: "builtin-markdown-v1", ProjectionVersion: "builtin-markdown-v1",
				Status: anchorsqlite.NoteProjectionStatusCurrent, ObservedAt: 1,
			},
		}})
		require.NoError(t, err)
		_, pending, err := store.PendingOwnershipReconciliation(ctx)
		require.NoError(t, err)
		require.True(t, pending)

		fullBefore := w.fullDiscoveries.Load()
		require.NoError(t, os.WriteFile(mapAbs, []byte("png-v4"), 0o600))
		w.retainHubEvents(ctx, []watchhub.WatchEvent{{RelPath: "map.png", AbsPath: mapAbs, Op: watchhub.OpWrite}})
		runOwnershipBatch(t, w)
		requireLiveOwnershipCompleted(t, w)

		require.Equal(t, fullBefore+1, w.fullDiscoveries.Load(), "pending ownership reconciliation must still force full recovery")
		_, pending, err = store.PendingOwnershipReconciliation(ctx)
		require.NoError(t, err)
		require.False(t, pending)
		notes, err := store.NotePaths(ctx)
		require.NoError(t, err)
		require.NotContains(t, notes, "notes/orphaned.md")
	})

	t.Run("deletion_clears_incident_edges", func(t *testing.T) {
		*events = nil
		require.NoError(t, os.Remove(targetAbs))
		w.retainHubEvents(ctx, []watchhub.WatchEvent{{RelPath: "notes/target.md", AbsPath: targetAbs, Op: watchhub.OpRemove}})
		runOwnershipBatch(t, w)
		requireLiveOwnershipCompleted(t, w)

		edges, err := store.GraphDocEdgesWithConfidenceForPaths(ctx, []string{"notes/target.md"})
		require.NoError(t, err)
		require.Empty(t, edges, "deleting a note must clear all incident graph edges")
		notes, err := store.NotePaths(ctx)
		require.NoError(t, err)
		require.NotContains(t, notes, "notes/target.md")
	})
}
