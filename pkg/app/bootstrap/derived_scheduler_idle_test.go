package bootstrap

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/bootstrap/lane"
	"github.com/atomicobject/rhizome/pkg/diagnostics"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/embedindex"
	"github.com/atomicobject/rhizome/pkg/vault/cache"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestDerivedSchedulerParksUnavailableProviderWithoutWritesOrDiagnosticsAndWakesWhenAvailable(t *testing.T) {
	root := t.TempDir()
	writeWatcherSchema(t, root, "type Project @node(paths: [\"notes/*.md\"]) {\n name: String!\n}\n")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "a.md"), []byte("---\ntype: Project\nname: Alpha\n---\n# Alpha\nBody.\n"), 0o600))

	w, cacheSvc, store := newLiveOwnershipTestWatcher(t, root, obsidian.VaultDefinition{Path: root})
	t.Cleanup(func() { _ = cacheSvc.Close(); _ = store.Close() })

	var stderr bytes.Buffer
	recorder, err := diagnostics.Open(root, diagnostics.Options{Stderr: &stderr})
	require.NoError(t, err)
	t.Cleanup(func() { _ = recorder.Close() })
	parent := diagnostics.NewOperation("runtime", "serve")
	w.runCtx = diagnostics.WithOperation(diagnostics.WithRecorder(t.Context(), recorder), parent)

	// Configure embeddings enabled with NO available provider (syncers nil).
	w.noteSemanticStore = true
	w.nodeSyncer = nil
	w.noteSyncer = nil

	cacheSvc.MarkDirty("notes/a.md", cache.DirtyModified)
	batch := w.processOwnershipBatch()
	watcherJobTerminal(t, batch)
	require.NoError(t, batch.Err())

	// Ack graph/code tickets so only the unavailable ontology/notes tickets remain.
	pending, err := store.PendingDerivedWork(t.Context(), time.Now().Add(time.Hour), 32)
	require.NoError(t, err)
	for _, ticket := range pending {
		if ticket.Kind == codeanchor.DerivedGraph || ticket.Kind == codeanchor.DerivedCode || ticket.Kind == codeanchor.DerivedNotes {
			require.NoError(t, store.AckDerivedWork(t.Context(), []codeanchor.DerivedWork{ticket}))
		}
	}

	counted := &publicationLane{Lane: w.lane}
	w.lane = counted
	d := newDerivedScheduler(w)
	t.Cleanup(d.close)
	d.notify()

	// Give the scheduler plenty of time; an unavailable provider must stay parked
	// with zero lane submits, zero SQLite retry updates, and zero diagnostics reports.
	time.Sleep(450 * time.Millisecond)

	require.Zero(t, counted.submits.Load(), "unavailable provider must not submit retry jobs on the lane")
	var attempt int
	var retryAt int64
	require.NoError(t, store.DB().QueryRowContext(t.Context(), `SELECT attempt, retry_at FROM derived_work WHERE kind='ontology'`).Scan(&attempt, &retryAt))
	require.Zero(t, attempt, "parked ticket must keep attempt=0")
	require.Zero(t, retryAt, "parked ticket must keep retry_at=0")

	reports, err := diagnostics.ReadReports(root, diagnostics.Filter{Kind: "derived-work"})
	require.NoError(t, err)
	require.Empty(t, reports.Reports, "parked unavailable provider must write zero derived-work diagnostics reports")

	// When the provider becomes available and we notify the scheduler, the parked ticket drains.
	provider := embeddings.NewDeterministicProvider(embeddings.ProviderConfig{Provider: "test", Model: "test", Dimensions: 8})
	w.setDerivedSyncers(nil, &embedindex.OntologyNodeSyncer{
		Store:        store,
		Provider:     provider,
		ProviderInfo: embeddings.ProviderConfig{Provider: "test", Model: "test", Dimensions: 8},
	}, nil)
	d.notify()

	require.Eventually(t, func() bool {
		has, err := store.HasDerivedWork(t.Context(), codeanchor.DerivedOntology)
		return err == nil && !has
	}, 5*time.Second, 10*time.Millisecond, "parked ontology ticket must drain once provider becomes available")
}

func TestDerivedSchedulerIdleServerDoesNotPollEvery250ms(t *testing.T) {
	root := t.TempDir()
	w, cacheSvc, store := newLiveOwnershipTestWatcher(t, root, obsidian.VaultDefinition{Path: root})
	t.Cleanup(func() { _ = cacheSvc.Close(); _ = store.Close() })

	d := newDerivedScheduler(w)
	t.Cleanup(d.close)

	// Wait 750ms while completely idle: previously 250ms ticker ran 3-4 sweeps (12-16 SQL queries).
	// Event-driven wake must do at most the initial startup sweep (1) while idle.
	time.Sleep(750 * time.Millisecond)
	require.LessOrEqual(t, d.sweeps.Load(), int64(1), "idle scheduler must not poll continuously")

	// Explicit notify still wakes immediately.
	d.notify()
	require.Eventually(t, func() bool {
		return d.sweeps.Load() >= 2
	}, 2*time.Second, 10*time.Millisecond, "notify must wake idle scheduler immediately")

	// A completed validation refresh job on the lane also wakes the scheduler.
	before := d.sweeps.Load()
	h, _, err := w.lane.Submit(t.Context(), lane.Request{Kind: lane.KindValidationRefresh})
	require.NoError(t, err)
	watcherJobTerminal(t, h)
	require.Eventually(t, func() bool {
		return d.sweeps.Load() > before
	}, 2*time.Second, 10*time.Millisecond, "lane validation refresh completion must wake derived scheduler")
}
