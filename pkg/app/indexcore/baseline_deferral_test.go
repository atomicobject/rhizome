package indexcore_test

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/indexcore"
	"github.com/atomicobject/rhizome/pkg/paths"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
	sqlite3 "github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/require"
)

func withSQLiteAuthorizer(t *testing.T, store *sqlite.Store, fn func(op int, table, column, database string) int) func() {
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

func isIncidentEdgeRead(op int, table, column, database string) bool {
	if op != sqlite3.SQLITE_READ || table != "graph_doc_edges" || database != "main" {
		return false
	}
	return column == "confidence" || column == "confidence_score" || column == "link_text" || column == "source_location"
}

func TestScopedDiscoveryDefersBaselineCaptureUntilPublish(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()
	initial := f.publish(t, f.request)
	for _, ticket := range initial.DerivedWork {
		require.NoError(t, f.store.AckDerivedWork(ctx, []anchors.DerivedWork{ticket}))
	}
	writeFixtureNote(t, f, "map.png", "png-v1")

	var denied atomic.Int64
	clear := withSQLiteAuthorizer(t, f.store, func(op int, table, _, database string) int {
		if op == sqlite3.SQLITE_READ && database == "main" &&
			(table == "note_metadata_state" || table == "note_property_values" || table == "graph_doc_edges") {
			denied.Add(1)
			return sqlite3.SQLITE_DENY
		}
		return sqlite3.SQLITE_OK
	})
	defer clear()

	for _, rel := range []paths.RelPath{"map.png", "notes/target.md"} {
		scoped := f.request
		scoped.Paths = []paths.RelPath{rel}
		discovery, err := indexcore.Discover(ctx, scoped, f.store)
		require.NoError(t, err, "scoped Discover for %s must defer baseline capture", rel)
		require.False(t, discovery.FullDiscovery)
	}
	require.Zero(t, denied.Load())
}

func TestUnchangedFullDiscoverySkipsAllGraphDocEdgeReads(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()
	initial := f.publish(t, f.request)
	for _, ticket := range initial.DerivedWork {
		require.NoError(t, f.store.AckDerivedWork(ctx, []anchors.DerivedWork{ticket}))
	}

	var edgeReads atomic.Int64
	clear := withSQLiteAuthorizer(t, f.store, func(op int, table, _, database string) int {
		if op == sqlite3.SQLITE_READ && table == "graph_doc_edges" && database == "main" {
			edgeReads.Add(1)
			return sqlite3.SQLITE_DENY
		}
		return sqlite3.SQLITE_OK
	})

	result := f.publish(t, f.request)
	clear()

	require.True(t, result.FullDiscovery)
	require.Empty(t, result.DerivedWork)
	require.Empty(t, result.Notes.ChangedPaths)
	require.Equal(t, 3, result.Notes.Unchanged)
	require.Zero(t, edgeReads.Load(), "unchanged full discovery must perform zero graph_doc_edges reads")
}

func TestInPlaceNoteEditSkipsIncidentGraphEdgeReadsAndMatchesFresh(t *testing.T) {
	t.Parallel()
	f, fresh := newFixture(t), newFixture(t)
	ctx := t.Context()
	for _, fx := range []*fixture{f, fresh} {
		writeFixtureNote(t, fx, "notes/source.md", "# Source\nSee [[target|Primary Label]].\n")
		writeFixtureNote(t, fx, "notes/untouched.md", "# Untouched\nSee [[target|Secondary Label]].\n")
	}
	initial := f.publish(t, f.request)
	for _, ticket := range initial.DerivedWork {
		require.NoError(t, f.store.AckDerivedWork(ctx, []anchors.DerivedWork{ticket}))
	}
	for _, fx := range []*fixture{f, fresh} {
		writeFixtureNote(t, fx, "notes/target.md", "# Target\nIn-place body edit. See [[source]].\n")
	}

	var incidentReads atomic.Int64
	clear := withSQLiteAuthorizer(t, f.store, func(op int, table, column, database string) int {
		if isIncidentEdgeRead(op, table, column, database) {
			incidentReads.Add(1)
			return sqlite3.SQLITE_DENY
		}
		return sqlite3.SQLITE_OK
	})

	scoped := f.request
	scoped.Paths = []paths.RelPath{"notes/target.md"}
	result := f.publish(t, scoped)
	clear()

	require.False(t, result.FullDiscovery)
	require.Equal(t, []string{"notes/target.md"}, result.Notes.ChangedPaths)
	require.Equal(t, 1, result.Ontology.Assessed)
	require.Zero(t, incidentReads.Load(), "in-place note edit must not read incident graph_doc_edges")

	fresh.publish(t, fresh.request)
	requireSamePublishedStructure(t, f, fresh)
	matches, err := f.store.NoteLinkTextMatches(ctx, []string{"Primary Label"}, 0)
	require.NoError(t, err)
	require.Len(t, matches, 1)
	require.Equal(t, "notes/source.md", matches[0].SrcPath)
}

func TestInPlaceNoteBatchEditSkipsIncidentGraphEdgeReadsAndMatchesFresh(t *testing.T) {
	f, fresh := newFixture(t), newFixture(t)
	ctx := t.Context()
	for _, fx := range []*fixture{f, fresh} {
		writeFixtureNote(t, fx, "notes/source.md", "# Source\nSee [[target|Primary Label]].\n")
		writeFixtureNote(t, fx, "notes/untouched.md", "# Untouched\nSee [[target|Secondary Label]].\n")
	}
	initial := f.publish(t, f.request)
	for _, ticket := range initial.DerivedWork {
		require.NoError(t, f.store.AckDerivedWork(ctx, []anchors.DerivedWork{ticket}))
	}
	for _, fx := range []*fixture{f, fresh} {
		writeFixtureNote(t, fx, "notes/target.md", "# Target\nIn-place batch edit. See [[source]].\n")
		writeFixtureNote(t, fx, "notes/source.md", "# Source\nIn-place batch edit. See [[target|Primary Label]].\n")
	}

	var incidentReads atomic.Int64
	clear := withSQLiteAuthorizer(t, f.store, func(op int, table, column, database string) int {
		if isIncidentEdgeRead(op, table, column, database) {
			incidentReads.Add(1)
			return sqlite3.SQLITE_DENY
		}
		return sqlite3.SQLITE_OK
	})

	scoped := f.request
	scoped.Paths = []paths.RelPath{"notes/source.md", "notes/target.md"}
	result := f.publish(t, scoped)
	clear()

	require.False(t, result.FullDiscovery)
	require.Equal(t, []string{"notes/source.md", "notes/target.md"}, result.Notes.ChangedPaths)
	require.Equal(t, 2, result.Ontology.Assessed)
	require.Zero(t, incidentReads.Load(), "in-place small batch edit must not read incident graph_doc_edges")

	fresh.publish(t, fresh.request)
	requireSamePublishedStructure(t, f, fresh)
	matches, err := f.store.NoteLinkTextMatches(ctx, []string{"Secondary Label"}, 0)
	require.NoError(t, err)
	require.Len(t, matches, 1)
	require.Equal(t, "notes/untouched.md", matches[0].SrcPath)
}

func TestNonInPlaceEdgeCaptureFailurePrecedesDirtyMarkAndOwnershipMutation(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		edit     func(t *testing.T, fx *fixture)
		paths    []paths.RelPath
		fullMode bool
	}{
		{
			name: "single_note_heading_fallback",
			edit: func(t *testing.T, fx *fixture) {
				writeFixtureNote(t, fx, "notes/target.md", "# Target\n\n## New Heading\nSee [[source]].\n")
			},
			paths: []paths.RelPath{"notes/target.md"},
		},
		{
			name: "multi_note_scoped_batch_heading_fallback",
			edit: func(t *testing.T, fx *fixture) {
				writeFixtureNote(t, fx, "notes/target.md", "# Target\n\n## New Batch Heading\nBatch edit. See [[source]].\n")
				writeFixtureNote(t, fx, "notes/source.md", "# Source\nBatch edit. See [[target|Primary Label]].\n")
			},
			paths: []paths.RelPath{"notes/source.md", "notes/target.md"},
		},
		{
			name: "multi_note_scoped_batch_wikilink_fallback",
			edit: func(t *testing.T, fx *fixture) {
				writeFixtureNote(t, fx, "notes/target.md", "# Target\nBatch edit. See [[source]] and [[untouched]].\n")
				writeFixtureNote(t, fx, "notes/source.md", "# Source\nBatch edit. See [[target|Primary Label]].\n")
			},
			paths: []paths.RelPath{"notes/source.md", "notes/target.md"},
		},
		{
			name: "full_discovery_single_offline_edit",
			edit: func(t *testing.T, fx *fixture) {
				writeFixtureNote(t, fx, "notes/target.md", "# Target\nOffline edit. See [[source]].\n")
			},
			paths:    nil,
			fullMode: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, fresh := newFixture(t), newFixture(t)
			ctx := t.Context()
			for _, fx := range []*fixture{f, fresh} {
				writeFixtureNote(t, fx, "notes/source.md", "# Source\nSee [[target|Primary Label]].\n")
				writeFixtureNote(t, fx, "notes/untouched.md", "# Untouched\nSee [[target|Keeper Label]].\n")
				writeFixtureNote(t, fx, "notes/unrelated.md", "# Unrelated\n")
			}
			initial := f.publish(t, f.request)
			for _, ticket := range initial.DerivedWork {
				require.NoError(t, f.store.AckDerivedWork(ctx, []anchors.DerivedWork{ticket}))
			}
			priorEdges, err := f.store.AllGraphDocEdgesWithConfidence(ctx)
			require.NoError(t, err)
			priorState, err := f.store.GetNoteMetadataState(ctx)
			require.NoError(t, err)
			require.True(t, priorState.Ready)

			for _, fx := range []*fixture{f, fresh} {
				tc.edit(t, fx)
			}
			req := f.request
			req.Paths = tc.paths

			discovery, err := indexcore.Discover(ctx, req, f.store)
			require.NoError(t, err)
			require.Equal(t, tc.fullMode, discovery.FullDiscovery)

			var faulted atomic.Bool
			clear := withSQLiteAuthorizer(t, f.store, func(op int, table, column, database string) int {
				if isIncidentEdgeRead(op, table, column, database) {
					faulted.Store(true)
					return sqlite3.SQLITE_DENY
				}
				return sqlite3.SQLITE_OK
			})

			_, err = indexcore.Publish(ctx, f.lease, req, discovery, f.service, f.store, f.writer, indexcore.PublishOptions{})
			clear()

			require.Error(t, err)
			require.ErrorContains(t, err, "capture pre-transition note links")
			require.True(t, faulted.Load(), "injected edge read fault must trigger")

			unready, err := f.store.HasUnreadyDerivedWork(ctx)
			require.NoError(t, err)
			require.False(t, unready, "failed pre-transition edge read must precede mark() and leave no unready derived work")

			_, pending, err := f.store.PendingOwnershipReconciliation(ctx)
			require.NoError(t, err)
			require.False(t, pending, "failed pre-transition edge read must precede ownership transitions")

			stateAfterFail, err := f.store.GetNoteMetadataState(ctx)
			require.NoError(t, err)
			require.True(t, stateAfterFail.Ready, "failed pre-transition edge read must leave metadata readiness intact")

			edgesAfterFail, err := f.store.AllGraphDocEdgesWithConfidence(ctx)
			require.NoError(t, err)
			require.Equal(t, priorEdges, edgesAfterFail, "failed pre-transition edge read must leave graph_doc_edges intact")

			// Hide unrelated.md on scoped retry to prove unexpanded notes are never read.
			hidden := filepath.Join(f.root, "notes", "unrelated.hidden")
			if !tc.fullMode {
				require.NoError(t, os.Rename(filepath.Join(f.root, "notes", "unrelated.md"), hidden))
			}
			result := f.publish(t, req)
			if !tc.fullMode {
				require.NoError(t, os.Rename(hidden, filepath.Join(f.root, "notes", "unrelated.md")))
				require.False(t, result.FullDiscovery)
			}
			fresh.publish(t, fresh.request)
			requireSamePublishedStructure(t, f, fresh)

			matches, err := f.store.NoteLinkTextMatches(ctx, []string{"Keeper Label"}, 0)
			require.NoError(t, err)
			require.Len(t, matches, 1)
			require.Equal(t, "notes/untouched.md", matches[0].SrcPath)
		})
	}
}

func TestDeferredScopedBaselineFailureInPublishLeavesNoDebt(t *testing.T) {
	t.Parallel()
	f, fresh := newFixture(t), newFixture(t)
	ctx := t.Context()
	initial := f.publish(t, f.request)
	for _, ticket := range initial.DerivedWork {
		require.NoError(t, f.store.AckDerivedWork(ctx, []anchors.DerivedWork{ticket}))
	}
	for _, fx := range []*fixture{f, fresh} {
		writeFixtureNote(t, fx, "notes/target.md", "# Target\nEdited. See [[source]].\n")
	}

	scoped := f.request
	scoped.Paths = []paths.RelPath{"notes/target.md"}
	discovery, err := indexcore.Discover(ctx, scoped, f.store)
	require.NoError(t, err)
	require.False(t, discovery.FullDiscovery)

	var faulted atomic.Bool
	clear := withSQLiteAuthorizer(t, f.store, func(op int, table, _, database string) int {
		if op == sqlite3.SQLITE_READ && table == "note_metadata_state" && database == "main" {
			faulted.Store(true)
			return sqlite3.SQLITE_DENY
		}
		return sqlite3.SQLITE_OK
	})
	_, err = indexcore.Publish(ctx, f.lease, scoped, discovery, f.service, f.store, f.writer, indexcore.PublishOptions{})
	clear()

	require.Error(t, err)
	require.True(t, faulted.Load())

	unready, err := f.store.HasUnreadyDerivedWork(ctx)
	require.NoError(t, err)
	require.False(t, unready)
	_, pending, err := f.store.PendingOwnershipReconciliation(ctx)
	require.NoError(t, err)
	require.False(t, pending)
	state, err := f.store.GetNoteMetadataState(ctx)
	require.NoError(t, err)
	require.True(t, state.Ready)

	recovered := f.publish(t, scoped)
	require.False(t, recovered.FullDiscovery)
	fresh.publish(t, fresh.request)
	requireSamePublishedStructure(t, f, fresh)
}

func TestMultiPassOwnershipExpansionCapturesAndRestoresUpstreamIncomingLinks(t *testing.T) {
	t.Parallel()
	f, fresh := newFixture(t), newFixture(t)
	ctx := t.Context()
	for _, fx := range []*fixture{f, fresh} {
		writeFixtureNote(t, fx, "notes/source.md", "# Source\nSee [[target|Primary Label]].\n")
		writeFixtureNote(t, fx, "notes/watcher.md", "# Watcher\nSee [[source|Upstream Label]].\n")
		writeFixtureNote(t, fx, "notes/untouched.md", "# Untouched\nSee [[target|Keeper Label]].\n")
	}
	initial := f.publish(t, f.request)
	for _, ticket := range initial.DerivedWork {
		require.NoError(t, f.store.AckDerivedWork(ctx, []anchors.DerivedWork{ticket}))
	}
	for _, fx := range []*fixture{f, fresh} {
		writeFixtureNote(t, fx, "notes/target.md", "# Target\n\n## New Section\nSee [[source]].\n")
	}
	scoped := f.request
	scoped.Paths = []paths.RelPath{"notes/target.md"}
	result := f.publish(t, scoped)
	require.False(t, result.FullDiscovery)

	fresh.publish(t, fresh.request)
	requireSamePublishedStructure(t, f, fresh)

	for _, tc := range []struct {
		query, wantSrc string
	}{
		{"Primary Label", "notes/source.md"},
		{"Upstream Label", "notes/watcher.md"},
		{"Keeper Label", "notes/untouched.md"},
	} {
		matches, err := f.store.NoteLinkTextMatches(ctx, []string{tc.query}, 0)
		require.NoError(t, err)
		require.Len(t, matches, 1, "expected link_text match for %q", tc.query)
		require.Equal(t, tc.wantSrc, matches[0].SrcPath)
	}
}
