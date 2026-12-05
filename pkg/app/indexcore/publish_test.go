package indexcore_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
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
	"github.com/atomicobject/rhizome/pkg/noteformat/structured"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/ontology"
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
	inner       noteformat.Projector
	calls       *atomic.Int64
	fatalMarker string
}

func (p countingIndexCoreProjector) Descriptor() noteformat.Descriptor {
	return p.inner.Descriptor()
}

func (p countingIndexCoreProjector) Project(source noteformat.AuthoredSource) (noteformat.Projection, error) {
	p.calls.Add(1)
	if p.fatalMarker != "" && strings.Contains(string(source.Bytes()), p.fatalMarker) {
		desc := p.inner.Descriptor()
		return noteformat.NewProjectionWithFacts(
			desc.ProviderVersion,
			desc.ProjectionVersion,
			noteformat.ProjectionStatusFatal,
			[]noteformat.Diagnostic{{
				Code:              "test_fatal",
				Category:          noteformat.DiagnosticCategorySource,
				Message:           "simulated fatal projection",
				Blocking:          true,
				AffectedOperation: noteformat.DiagnosticOperationProjection,
			}},
			desc.Capabilities,
			noteformat.ProjectionFacts{},
		)
	}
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

func TestFullDiscoveryWithReadyDerivedWorkDoesZeroReprojectionAndPreservesBackoff(t *testing.T) {
	f, projections := newCountingFixture(t)
	ctx := context.Background()

	initial := f.publish(t, f.request)
	for _, ticket := range initial.DerivedWork {
		require.NoError(t, f.store.AckDerivedWork(ctx, []anchors.DerivedWork{ticket}))
	}

	// Simulate an active ready=1 path ticket with retry backoff from a failed
	// embedding provider. Structural reconciliation is already complete.
	marked, err := f.store.MarkDerivedDirty(ctx, []anchors.DerivedScope{{Kind: anchors.DerivedNotes, Path: "notes/source.md"}})
	require.NoError(t, err)
	require.Len(t, marked, 1)
	require.NoError(t, f.store.ActivateDerivedWork(ctx, marked))
	retryAt := time.Now().Add(time.Hour).Truncate(time.Millisecond)
	require.NoError(t, f.store.RetryDerivedWork(ctx, marked[0], retryAt, true))
	require.NoError(t, f.store.RetryDerivedWork(ctx, marked[0], retryAt, true))

	var seqBefore int64
	require.NoError(t, f.store.DB().QueryRowContext(ctx, `SELECT COALESCE(SUM(generation), 0) FROM derived_work_sequence`).Scan(&seqBefore))

	projections.Store(0)
	_ = f.publish(t, f.request)
	require.Zero(t, projections.Load(), "ready=1 derived ticket must not force full-scope note re-projection")

	var seqAfter int64
	require.NoError(t, f.store.DB().QueryRowContext(ctx, `SELECT COALESCE(SUM(generation), 0) FROM derived_work_sequence`).Scan(&seqAfter))
	require.Equal(t, seqBefore, seqAfter, "ready=1 derived ticket must not be replaced by a new global ticket")

	var gotPath string
	var gotGen, gotAttempt, gotRetryAt, gotReady int64
	require.NoError(t, f.store.DB().QueryRowContext(ctx,
		`SELECT path, generation, attempt, retry_at, ready FROM derived_work WHERE kind = ?`,
		anchors.DerivedNotes,
	).Scan(&gotPath, &gotGen, &gotAttempt, &gotRetryAt, &gotReady))
	require.Equal(t, "notes/source.md", gotPath, "path-scoped ready ticket must not be replaced with global scope")
	require.Equal(t, marked[0].Generation, gotGen)
	require.Equal(t, int64(2), gotAttempt, "ticket attempt count must be preserved")
	require.Equal(t, retryAt.UnixMilli(), gotRetryAt, "ticket retry_at deadline must be preserved")
	require.Equal(t, int64(1), gotReady)
}

func TestDirectSaveNonMarkdownFatalAndDeletionConvergeOnHashFirstDiscovery(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	lease, acquired, err := indexlock.TryAcquireLease(root, indexlock.AcquireOptions{Role: "test/direct-save-multi"})
	require.NoError(t, err)
	require.True(t, acquired)
	t.Cleanup(func() { require.NoError(t, lease.Release()) })

	writeFile := func(rel, content string) {
		t.Helper()
		abs := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(abs), 0o755))
		require.NoError(t, os.WriteFile(abs, []byte(content), 0o600))
	}
	writeFile(".rhizome/ontology/schema.graphql", `
type Service @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["model/services.yaml"], select: "services", key: {field: "id"}, title: ["name", "$key"], space: "selected", logicalKind: "service") {
  id: ID @field(path: "id")
  name: String @field(path: "name")
}
type Page @node(paths: ["docs/*.html"]) {
  title: String
}
type NoteDoc @node(paths: ["notes/*.md"]) {
  title: String
}
`)
	writeFile("notes/to-break.md", "---\ntitle: Valid\n---\n# Valid\n\n## Section\nBody text.\n")
	writeFile("notes/to-delete.md", "# To Delete\n\n## Section\nWill be deleted directly.\n")
	writeFile("docs/existing.html", "<!doctype html><title>Existing</title><p>Initial HTML</p>")
	writeFile("model/services.yaml", "services:\n  - id: A\n    name: Alpha\n")

	calls := &atomic.Int64{}
	registry, err := noteformat.NewRegistry(markdown.New(), html.New(), structured.NewYAML(), structured.NewJSON())
	require.NoError(t, err)
	rt, err := noteformat.NewRuntime(
		registry,
		countingIndexCoreProjector{inner: markdown.New(), calls: calls, fatalMarker: "FATAL_PROJECTION"},
		countingIndexCoreProjector{inner: html.New(), calls: calls},
		countingIndexCoreProjector{inner: structured.NewYAML(), calls: calls},
		countingIndexCoreProjector{inner: structured.NewJSON(), calls: calls},
	)
	require.NoError(t, err)
	indexer, err := notemeta.NewIndexer(rt)
	require.NoError(t, err)

	cfg := anchors.DefaultConfig(root)
	store, cleanup, err := indexstore.Open(root, indexstore.Options{Access: indexstore.ReadWrite, Config: &cfg, Create: true})
	require.NoError(t, err)
	t.Cleanup(cleanup)
	service, _ := codeintel.NewCodeAnchorService(codeintel.CodeAnchorServiceConfig{
		VaultPath: root, CodeCfg: cfg, Store: store, IncludeIndexers: true, WriteAccess: true,
	})
	writer := indexwriter.New(ctx, indexcore.BindWriterHandlers(indexwriter.Handlers{}, service, store))
	t.Cleanup(func() { _ = writer.Close() })

	req := indexcore.Request{
		VaultDefinition: obsidian.VaultDefinition{
			Root:     root,
			Includes: []string{"notes/*.md", "docs/*.html", "model/*.yaml"},
			Links:    obsidian.LinkTypeBoth,
		},
		CodeConfig:   cfg,
		NoteMetadata: indexer,
	}
	publishAndAck := func() indexcore.Result {
		t.Helper()
		discovery, err := indexcore.Discover(ctx, req, store)
		require.NoError(t, err)
		res, err := indexcore.Publish(ctx, lease, req, discovery, service, store, writer, indexcore.PublishOptions{})
		require.NoError(t, err)
		require.NoError(t, writer.FlushAndWait(ctx))
		for _, w := range res.DerivedWork {
			require.NoError(t, store.AckDerivedWork(ctx, []anchors.DerivedWork{w}))
		}
		return res
	}
	directSave := func(changed, deleted []string) {
		t.Helper()
		delta, err := indexer.BuildPathDelta(ctx, req.VaultDefinition, &obsidian.Note{}, store, changed, deleted)
		require.NoError(t, err)
		require.NotNil(t, delta)
		require.NoError(t, store.ApplyNoteMetadataDelta(ctx, *delta))
		_, err = ontology.SyncPublishedPaths(ctx, indexer, req.VaultDefinition, &obsidian.Note{}, store, writer, changed, deleted)
		require.NoError(t, err)
		require.NoError(t, writer.FlushAndWait(ctx))
	}

	publishAndAck()
	// Seed graph scores for to-break.md and to-delete.md so retirement is observable.
	_, err = store.DB().ExecContext(ctx, `INSERT OR REPLACE INTO graph_doc_scores(doc_path, doc_type, hub, authority, community, inbound, outbound, updated_at) VALUES ('notes/to-break.md', 'note', 1, 1, 'c', 0, 0, 1), ('notes/to-delete.md', 'note', 1, 1, 'c', 0, 0, 1)`)
	require.NoError(t, err)

	// 1. Direct save adds a new HTML note before watcher processes it.
	writeFile("docs/added.html", "<!doctype html><title>Added</title><p>Brand new HTML</p>")
	directSave([]string{"docs/added.html"}, nil)
	calls.Store(0)
	htmlRes := publishAndAck()
	require.Contains(t, htmlRes.Notes.ChangedPaths, "docs/added.html")
	require.NotEmpty(t, htmlRes.DerivedWork, "newly direct-saved HTML note must schedule derived work")
	var sawHTMLOntology, sawGraph bool
	for _, w := range htmlRes.DerivedWork {
		if w.Kind == anchors.DerivedOntology && w.Path == "docs/added.html" {
			sawHTMLOntology = true
		}
		if w.Kind == anchors.DerivedGraph && w.Path == "" {
			sawGraph = true
		}
	}
	require.True(t, sawHTMLOntology, "new HTML note must schedule ontology derived ticket")
	require.True(t, sawGraph, "new HTML note must schedule graph derived ticket")

	// 2. Direct save edits a keyed YAML record field (same key id: A, unchanged structural_fingerprint).
	writeFile("model/services.yaml", "services:\n  - id: A\n    name: Alpha Updated\n")
	directSave([]string{"model/services.yaml"}, nil)
	calls.Store(0)
	yamlRes := publishAndAck()
	require.Contains(t, yamlRes.Notes.ChangedPaths, "model/services.yaml")
	var sawYAMLOntology, sawYAMLGraph bool
	for _, w := range yamlRes.DerivedWork {
		if w.Kind == anchors.DerivedOntology && w.Path == "model/services.yaml" {
			sawYAMLOntology = true
		}
		if w.Kind == anchors.DerivedGraph && w.Path == "" {
			sawYAMLGraph = true
		}
	}
	require.True(t, sawYAMLOntology, "edited YAML record host must schedule ontology derived ticket")
	require.True(t, sawYAMLGraph, "edited YAML record host must schedule graph derived ticket")

	// 3. Direct save transitions Markdown current -> fatal; stale doc_sections and graph scores must retire.
	writeFile("notes/to-break.md", "# Broken\n\nFATAL_PROJECTION\n")
	directSave([]string{"notes/to-break.md"}, nil)
	rowsAfterDirectFatal, err := store.CurrentNoteMetadataRowsByPaths(ctx, []string{"notes/to-break.md"})
	require.NoError(t, err)
	require.Equal(t, sqlite.NoteProjectionStatusFatal, rowsAfterDirectFatal["notes/to-break.md"].Projection.Status)
	require.Empty(t, rowsAfterDirectFatal["notes/to-break.md"].IndexerVersion)
	var sectionsBefore int
	require.NoError(t, store.DB().QueryRowContext(ctx, `SELECT count(*) FROM intel_doc_sections WHERE path = 'notes/to-break.md'`).Scan(&sectionsBefore))
	require.Positive(t, sectionsBefore)
	fatalRes := publishAndAck()
	require.Contains(t, fatalRes.Notes.DeletedPaths, "notes/to-break.md")
	require.NotEmpty(t, fatalRes.DerivedWork)
	var sectionsAfterFatal, graphAfterFatal int
	require.NoError(t, store.DB().QueryRowContext(ctx, `SELECT count(*) FROM intel_doc_sections WHERE path = 'notes/to-break.md'`).Scan(&sectionsAfterFatal))
	require.NoError(t, store.DB().QueryRowContext(ctx, `SELECT count(*) FROM graph_doc_scores WHERE doc_path = 'notes/to-break.md'`).Scan(&graphAfterFatal))
	require.Zero(t, sectionsAfterFatal, "current->fatal direct save must retire stale doc_sections")
	require.Zero(t, graphAfterFatal, "current->fatal direct save must retire stale graph_doc_scores")
	rowsAfterReconciledFatal, err := store.CurrentNoteMetadataRowsByPaths(ctx, []string{"notes/to-break.md"})
	require.NoError(t, err)
	require.Equal(t, sqlite.NoteProjectionStatusFatal, rowsAfterReconciledFatal["notes/to-break.md"].Projection.Status)
	require.Equal(t, anchors.NoteIndexerVersion, rowsAfterReconciledFatal["notes/to-break.md"].IndexerVersion)

	// 4. Direct save deletes a note; orphaned doc_sections and graph scores must retire.
	require.NoError(t, os.Remove(filepath.Join(root, "notes", "to-delete.md")))
	directSave(nil, []string{"notes/to-delete.md"})
	var orphanSections int
	require.NoError(t, store.DB().QueryRowContext(ctx, `SELECT count(*) FROM intel_doc_sections WHERE path = 'notes/to-delete.md'`).Scan(&orphanSections))
	require.Positive(t, orphanSections)
	delRes := publishAndAck()
	require.Contains(t, delRes.Notes.DeletedPaths, "notes/to-delete.md")
	require.NotEmpty(t, delRes.DerivedWork)
	var sectionsAfterDelete, graphAfterDelete int
	require.NoError(t, store.DB().QueryRowContext(ctx, `SELECT count(*) FROM intel_doc_sections WHERE path = 'notes/to-delete.md'`).Scan(&sectionsAfterDelete))
	require.NoError(t, store.DB().QueryRowContext(ctx, `SELECT count(*) FROM graph_doc_scores WHERE doc_path = 'notes/to-delete.md'`).Scan(&graphAfterDelete))
	require.Zero(t, sectionsAfterDelete, "direct-save deletion must retire orphaned doc_sections")
	require.Zero(t, graphAfterDelete, "direct-save deletion must retire orphaned graph_doc_scores")

	// 5. Subsequent unchanged full discovery does zero projections and zero tickets.
	calls.Store(0)
	quiet := publishAndAck()
	require.Zero(t, calls.Load(), "settled vault after direct-save reconciliation must do zero projections")
	require.Empty(t, quiet.DerivedWork, "settled vault must schedule zero derived tickets")
}

func TestRecordDirectSaveDerivedDebtMarksAndActivatesPathScopedTickets(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	work, err := indexcore.RecordDirectSaveDerivedDebt(ctx, f.lease, f.root, f.store, []string{"notes/source.md"}, []string{"notes/removed.md"})
	require.NoError(t, err)
	require.NotEmpty(t, work)

	unready, err := f.store.HasUnreadyDerivedWork(ctx)
	require.NoError(t, err)
	require.False(t, unready, "recorded direct-save debt must be activated ready=1")

	pending, err := f.store.PendingDerivedWork(ctx, time.Now().Add(time.Minute), 32)
	require.NoError(t, err)
	scopes := make([]anchors.DerivedScope, 0, len(pending))
	for _, w := range pending {
		scopes = append(scopes, w.DerivedScope)
	}
	require.ElementsMatch(t, []anchors.DerivedScope{
		{Kind: anchors.DerivedGraph},
		{Kind: anchors.DerivedCode},
		{Kind: anchors.DerivedNotes, Path: "notes/source.md"},
		{Kind: anchors.DerivedNotes, Path: "notes/removed.md"},
		{Kind: anchors.DerivedOntology, Path: "notes/source.md"},
		{Kind: anchors.DerivedOntology, Path: "notes/removed.md"},
	}, scopes)

	empty, err := indexcore.RecordDirectSaveDerivedDebt(ctx, f.lease, f.root, f.store, nil, nil)
	require.NoError(t, err)
	require.Empty(t, empty)
}
