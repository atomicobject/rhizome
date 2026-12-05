package indexcore_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/codeintel"
	"github.com/atomicobject/rhizome/pkg/app/indexcore"
	"github.com/atomicobject/rhizome/pkg/app/indexwriter"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/indexstore"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/noteformat/html"
	"github.com/atomicobject/rhizome/pkg/noteformat/markdown"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/paths"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

type fixture struct {
	lease   *indexlock.Lease
	root    string
	request indexcore.Request
	store   *sqlite.Store
	service *anchors.Service
	writer  *indexwriter.Writer
}

func newFixture(t testing.TB) *fixture {
	return newFixtureWithContext(t, context.Background())
}

func newFixtureWithContext(t testing.TB, ctx context.Context) *fixture {
	t.Helper()
	root := t.TempDir()
	lease, acquired, err := indexlock.TryAcquireLease(root, indexlock.AcquireOptions{Role: "test/structural"})
	require.NoError(t, err)
	require.True(t, acquired)
	t.Cleanup(func() { require.NoError(t, lease.Release()) })
	require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "source.md"), []byte("# Source\nSee [[target]].\n"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "target.md"), []byte("# Target\nSee [[source]].\n"), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "untouched.md"), []byte("# Untouched\n"), 0600))
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome", "ontology"), 0755))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "ontology", "schema.graphql"), []byte("type Record @node(paths: [\"notes/*.md\"]) { title: String }\n"), 0600))
	registry, err := noteformat.NewRegistry(markdown.New(), html.New())
	require.NoError(t, err)
	runtime, err := noteformat.NewRuntime(registry, markdown.New())
	require.NoError(t, err)
	indexer, err := notemeta.NewIndexer(runtime)
	require.NoError(t, err)
	cfg := anchors.DefaultConfig(root)
	store, cleanup, err := indexstore.Open(root, indexstore.Options{Access: indexstore.ReadWrite, Config: &cfg, Create: true})
	require.NoError(t, err)
	require.NotNil(t, store)
	t.Cleanup(cleanup)
	service, _ := codeintel.NewCodeAnchorService(codeintel.CodeAnchorServiceConfig{VaultPath: root, CodeCfg: cfg, Store: store, IncludeIndexers: true, WriteAccess: true})
	require.NotNil(t, service)
	writer := indexwriter.New(ctx, indexcore.BindWriterHandlers(indexwriter.Handlers{}, service, store))
	t.Cleanup(func() { _ = writer.Close() })
	return &fixture{lease: lease, root: root, request: indexcore.Request{VaultDefinition: obsidian.VaultDefinition{Root: root, Includes: []string{"notes/*.md"}, Links: obsidian.LinkTypeBoth}, CodeConfig: cfg, NoteMetadata: indexer}, store: store, service: service, writer: writer}
}
func (f *fixture) publish(t *testing.T, request indexcore.Request) indexcore.Result {
	t.Helper()
	ctx := context.Background()
	discovery, err := indexcore.Discover(ctx, request, f.store)
	require.NoError(t, err)
	result, err := indexcore.Publish(ctx, f.lease, request, discovery, f.service, f.store, f.writer, indexcore.PublishOptions{})
	require.NoError(t, err)

	return result
}

func TestCompleteAndScopedPublicationConvergeWithoutUntouchedSourceReads(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	initial := f.publish(t, f.request)
	require.True(t, initial.FullDiscovery)
	for _, ticket := range initial.DerivedWork {
		require.NoError(t, f.store.AckDerivedWork(ctx, []anchors.DerivedWork{ticket}))
	}
	original, err := f.store.CurrentNoteMetadataRowsByPaths(ctx, []string{"notes/target.md"})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(f.root, "notes", "source.md"), []byte("# Source\nUpdated. See [[target]].\n"), 0600))
	// Hide a backlink source to detect any attempt to read or reingest it.
	hidden := filepath.Join(f.root, "notes", "target.hidden")
	require.NoError(t, os.Rename(filepath.Join(f.root, "notes", "target.md"), hidden))
	scoped := f.request
	scoped.Paths = []paths.RelPath{"notes/source.md"}
	result := f.publish(t, scoped)
	require.False(t, result.FullDiscovery)
	require.Equal(t, []string{"notes/source.md"}, result.Notes.ChangedPaths)
	require.Equal(t, 1, result.Ontology.Assessed)
	rows, err := f.store.CurrentNoteMetadataRowsByPaths(ctx, []string{"notes/target.md"})
	require.NoError(t, err)
	require.Equal(t, original, rows)
	require.NoError(t, os.Rename(hidden, filepath.Join(f.root, "notes", "target.md")))
	scopedEdges, err := f.store.AllGraphDocEdgesWithConfidence(ctx)
	require.NoError(t, err)
	require.Len(t, scopedEdges, 4)
	metadata, err := f.store.GetNoteMetadataState(ctx)
	require.NoError(t, err)
	f.publish(t, f.request)
	complete, err := f.store.GetNoteMetadataState(ctx)
	require.NoError(t, err)
	require.Equal(t, metadata.NotesHash, complete.NotesHash)
	completeEdges, err := f.store.AllGraphDocEdgesWithConfidence(ctx)
	require.NoError(t, err)
	require.Equal(t, scopedEdges, completeEdges)
}

func TestFailedStructuralPublicationRetainsInactiveDebtAndForcesQuietRecovery(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	discovery, err := indexcore.Discover(ctx, f.request, f.store)
	require.NoError(t, err)
	failed := errors.New("stop after prepared commit")
	_, err = indexcore.Publish(ctx, f.lease, f.request, discovery, f.service, f.store, f.writer, indexcore.PublishOptions{AfterPreparedOwnershipCommit: func(context.Context) error { return failed }})
	require.ErrorIs(t, err, failed)
	debt, err := f.store.HasUnreadyDerivedWork(ctx)
	require.NoError(t, err)
	require.True(t, debt)
	pending, err := f.store.PendingDerivedWork(ctx, time.Now(), 32)
	require.NoError(t, err)
	require.Empty(t, pending)
	scoped := f.request
	scoped.Paths = []paths.RelPath{"notes/source.md"}
	recovered := f.publish(t, scoped)
	require.True(t, recovered.FullDiscovery)
	debt, err = f.store.HasUnreadyDerivedWork(ctx)
	require.NoError(t, err)
	require.False(t, debt)
	pending, err = f.store.PendingDerivedWork(ctx, time.Now(), 32)
	require.NoError(t, err)
	require.NotEmpty(t, pending)
}

func TestExplicitEmptyScopeDoesNotMarkDebtOrPublishStructure(t *testing.T) {
	f := newFixture(t)
	request := f.request
	request.Paths = []paths.RelPath{}
	result := f.publish(t, request)
	require.Empty(t, result.DerivedWork)
	require.Zero(t, result.StructuralGeneration)
	state, err := f.store.GetNoteMetadataState(context.Background())
	require.NoError(t, err)
	require.False(t, state.Ready)
}

func TestPublicationExpandsRetiredTargetDependenciesBeforeAcknowledgement(t *testing.T) {
	t.Parallel()
	f, fresh := newFixture(t), newFixture(t)
	ctx := context.Background()
	initial := f.publish(t, f.request)
	for _, ticket := range initial.DerivedWork {
		require.NoError(t, f.store.AckDerivedWork(ctx, []anchors.DerivedWork{ticket}))
	}
	for _, fixture := range []*fixture{f, fresh} {
		require.NoError(t, os.WriteFile(filepath.Join(fixture.root, ".rhizome", "ignore"), []byte("notes/target.md\n"), 0600))
	}
	scoped := f.request
	scoped.Paths = []paths.RelPath{"notes/target.md"}
	collector := indexingperf.New()
	traced := indexingperf.WithCollector(ctx, collector)
	discovery, err := indexcore.Discover(traced, scoped, f.store)
	require.NoError(t, err)
	require.False(t, discovery.FullDiscovery)
	result, err := indexcore.Publish(traced, f.lease, scoped, discovery, f.service, f.store, f.writer, indexcore.PublishOptions{})
	require.NoError(t, err)
	var passes int64
	for _, counter := range collector.Snapshot().Counters {
		if counter.Name == "ownership.transition_passes" {
			passes += counter.Total
		}
	}
	require.GreaterOrEqual(t, passes, int64(2), "retiring the target must rediscover its referring source")
	require.Contains(t, result.Notes.ChangedPaths, "notes/source.md")
	fresh.publish(t, fresh.request)
	actual, err := f.store.CurrentNoteMetadataPaths(ctx)
	require.NoError(t, err)
	expected, err := fresh.store.CurrentNoteMetadataPaths(ctx)
	require.NoError(t, err)
	require.Equal(t, expected, actual)
	actualEdges, err := f.store.AllGraphDocEdgesWithConfidence(ctx)
	require.NoError(t, err)
	expectedEdges, err := fresh.store.AllGraphDocEdgesWithConfidence(ctx)
	require.NoError(t, err)
	require.Equal(t, expectedEdges, actualEdges)
	_, pending, err := f.store.PendingOwnershipReconciliation(ctx)
	require.NoError(t, err)
	require.False(t, pending)
}

type countingIndexCoreProjector struct {
	inner noteformat.Projector
	calls *atomic.Int64
}

func (p countingIndexCoreProjector) Descriptor() noteformat.Descriptor {
	return p.inner.Descriptor()
}

func (p countingIndexCoreProjector) Project(source noteformat.AuthoredSource) (noteformat.Projection, error) {
	p.calls.Add(1)
	return p.inner.Project(source)
}

func newCountingFixture(t *testing.T) (*fixture, *atomic.Int64) {
	t.Helper()
	f := newFixture(t)
	calls := &atomic.Int64{}
	registry, err := noteformat.NewRegistry(markdown.New(), html.New())
	require.NoError(t, err)
	rt, err := noteformat.NewRuntime(registry, countingIndexCoreProjector{inner: markdown.New(), calls: calls})
	require.NoError(t, err)
	indexer, err := notemeta.NewIndexer(rt)
	require.NoError(t, err)
	f.request.NoteMetadata = indexer
	return f, calls
}

func TestFullDiscoveryHashFirstSkipsUnchangedAndProjectsOnlyChanged(t *testing.T) {
	f, projections := newCountingFixture(t)
	ctx := context.Background()

	initial := f.publish(t, f.request)
	require.Equal(t, int64(3), projections.Load())
	require.NotEmpty(t, initial.DerivedWork)
	for _, ticket := range initial.DerivedWork {
		require.NoError(t, f.store.AckDerivedWork(ctx, []anchors.DerivedWork{ticket}))
	}

	var seqBefore int64
	require.NoError(t, f.store.DB().QueryRowContext(ctx, `SELECT COALESCE(SUM(generation), 0) FROM derived_work_sequence`).Scan(&seqBefore))
	stateBefore, err := f.store.GetNoteMetadataState(ctx)
	require.NoError(t, err)

	// 1. Unchanged full discovery: zero projections, zero derived tickets.
	projections.Store(0)
	noop := f.publish(t, f.request)
	require.Zero(t, projections.Load(), "unchanged full discovery must project zero notes")
	require.Empty(t, noop.DerivedWork, "unchanged full discovery must activate zero derived tickets")
	require.Equal(t, 3, noop.Notes.Unchanged)
	var seqAfterNoop int64
	require.NoError(t, f.store.DB().QueryRowContext(ctx, `SELECT COALESCE(SUM(generation), 0) FROM derived_work_sequence`).Scan(&seqAfterNoop))
	require.Equal(t, seqBefore, seqAfterNoop)

	// 2. Mtime-only change: zero projections, zero derived tickets, mtime refreshed, LoadedAt preserved.
	untouchedPath := filepath.Join(f.root, "notes", "untouched.md")
	newMtime := time.Now().Add(2 * time.Minute).Truncate(time.Second)
	require.NoError(t, os.Chtimes(untouchedPath, newMtime, newMtime))
	touched := f.publish(t, f.request)
	require.Zero(t, projections.Load(), "mtime-only change must not re-project note")
	require.Empty(t, touched.DerivedWork, "mtime-only change must not activate derived tickets")
	rows, err := f.store.CurrentNoteMetadataRowsByPaths(ctx, []string{"notes/untouched.md"})
	require.NoError(t, err)
	require.Equal(t, newMtime.Unix(), rows["notes/untouched.md"].Mtime)
	stateAfterTouch, err := f.store.GetNoteMetadataState(ctx)
	require.NoError(t, err)
	require.Equal(t, stateBefore.LoadedAt, stateAfterTouch.LoadedAt, "mtime-only refresh must preserve metadata LoadedAt")

	// 3. Same-size rewrite with preserved mtime (B09): detected by hash, projects ONLY that 1 note, path-scoped derived tickets.
	sameSizeContent := []byte("# Untouchez\n")
	require.Len(t, sameSizeContent, len("# Untouched\n"))
	require.NoError(t, os.WriteFile(untouchedPath, sameSizeContent, 0o600))
	require.NoError(t, os.Chtimes(untouchedPath, newMtime, newMtime))
	edited := f.publish(t, f.request)
	require.Equal(t, int64(1), projections.Load(), "same-size preserved-mtime edit must project only the changed note")
	require.Equal(t, []string{"notes/untouched.md"}, edited.Notes.ChangedPaths)
	require.NotEmpty(t, edited.DerivedWork)
	for _, w := range edited.DerivedWork {
		if w.Kind == anchors.DerivedNotes || w.Kind == anchors.DerivedOntology {
			require.Equal(t, "notes/untouched.md", w.Path, "1-note edit must mark path-scoped derived work, not global")
		}
		require.NoError(t, f.store.AckDerivedWork(ctx, []anchors.DerivedWork{w}))
	}

	// 4. ForceFullScope and ForceOntology keep global scope even when bytes are unchanged.
	projections.Store(0)
	forcedReq := f.request
	forcedReq.ForceFullScope = true
	forced := f.publish(t, forcedReq)
	require.Equal(t, int64(3), projections.Load())
	var sawGlobalNotes bool
	for _, w := range forced.DerivedWork {
		if w.Kind == anchors.DerivedNotes && w.Path == "" {
			sawGlobalNotes = true
		}
		require.NoError(t, f.store.AckDerivedWork(ctx, []anchors.DerivedWork{w}))
	}
	require.True(t, sawGlobalNotes, "ForceFullScope must activate global derived tickets")

	// 5. Offline ontology schema edit forces full ontology sync and global derived tickets.
	projections.Store(0)
	require.NoError(t, os.WriteFile(filepath.Join(f.root, ".rhizome", "ontology", "schema.graphql"), []byte("type Record @node(paths: [\"notes/*.md\"]) { title: String\n status: String }\n"), 0o600))
	schemaUpdated := f.publish(t, f.request)
	require.NotNil(t, schemaUpdated.Ontology)
	require.True(t, schemaUpdated.Ontology.Rebuilt)
	var sawGlobalOntology bool
	for _, w := range schemaUpdated.DerivedWork {
		if w.Kind == anchors.DerivedOntology && w.Path == "" {
			sawGlobalOntology = true
		}
	}
	require.True(t, sawGlobalOntology, "offline ontology schema edit must activate global ontology derived ticket")
}

func TestDirectMetadataUpdateInvalidatesMarkdownIndexerVersionForHashFirstDiscovery(t *testing.T) {
	f, projections := newCountingFixture(t)
	ctx := context.Background()

	initial := f.publish(t, f.request)
	for _, ticket := range initial.DerivedWork {
		require.NoError(t, f.store.AckDerivedWork(ctx, []anchors.DerivedWork{ticket}))
	}

	// Simulate a direct metadata save (e.g. validation projection) updating
	// notes/untouched.md on disk and in note metadata without running note ingestion.
	untouchedPath := filepath.Join(f.root, "notes", "untouched.md")
	require.NoError(t, os.WriteFile(untouchedPath, []byte("# Untouched\n\nSaved directly.\n"), 0o600))
	delta, err := f.request.NoteMetadata.BuildPathDelta(ctx, f.request.VaultDefinition, &obsidian.Note{}, f.store, []string{"notes/untouched.md"}, nil)
	require.NoError(t, err)
	require.NotNil(t, delta)
	require.NoError(t, f.store.ApplyNoteMetadataDelta(ctx, *delta))

	rows, err := f.store.CurrentNoteMetadataRowsByPaths(ctx, []string{"notes/untouched.md", "notes/source.md"})
	require.NoError(t, err)
	require.Empty(t, rows["notes/untouched.md"].IndexerVersion, "content_hash change via ApplyNoteMetadataDelta must clear stale indexer_version")
	require.Equal(t, anchors.NoteIndexerVersion, rows["notes/source.md"].IndexerVersion, "untouched note must retain indexer_version")

	projections.Store(0)
	reconciled := f.publish(t, f.request)
	require.Equal(t, int64(1), projections.Load(), "hash-first full discovery must catch only the direct-saved note")
	require.Equal(t, []string{"notes/untouched.md"}, reconciled.Notes.ChangedPaths)
	require.NotEmpty(t, reconciled.DerivedWork)

	rowsAfter, err := f.store.CurrentNoteMetadataRowsByPaths(ctx, []string{"notes/untouched.md"})
	require.NoError(t, err)
	require.Equal(t, anchors.NoteIndexerVersion, rowsAfter["notes/untouched.md"].IndexerVersion)
}
