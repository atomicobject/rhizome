package indexcore_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/indexcore"
	"github.com/atomicobject/rhizome/pkg/app/indexwriter"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/stretchr/testify/require"
)

var errInterrupted = errors.New("interrupted")

// interruptedWriter stops a publication before its nth submission, once every
// earlier submission is durable.
type interruptedWriter struct {
	indexcore.Writer
	mu        sync.Mutex
	remaining int
}

// step holds the lock through the submission, so no concurrent worker can write
// after the interruption.
func (w *interruptedWriter) step(ctx context.Context, submit func() error) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.remaining--; w.remaining >= 0 {
		return submit()
	}
	return errors.Join(errInterrupted, w.Writer.FlushAndWait(ctx))
}

func (w *interruptedWriter) SubmitCodeIndexWork(ctx context.Context, work anchors.CodeIndexWork) error {
	return w.step(ctx, func() error { return w.Writer.SubmitCodeIndexWork(ctx, work) })
}

func (w *interruptedWriter) SubmitNoteIndexWork(ctx context.Context, work anchors.NoteIndexWork) error {
	return w.step(ctx, func() error { return w.Writer.SubmitNoteIndexWork(ctx, work) })
}

func (w *interruptedWriter) SubmitOwnershipTransitions(ctx context.Context, transitions []sqlite.OwnershipTransition) (result sqlite.OwnershipTransitionResult, err error) {
	err = w.step(ctx, func() error {
		result, err = w.Writer.SubmitOwnershipTransitions(ctx, transitions)
		return err
	})
	return result, err
}

func (w *interruptedWriter) SubmitNoteMetadataDelta(ctx context.Context, delta sqlite.NoteMetadataDelta) error {
	return w.step(ctx, func() error { return w.Writer.SubmitNoteMetadataDelta(ctx, delta) })
}

func (w *interruptedWriter) SubmitOntologyDelta(ctx context.Context, delta sqlite.OntologyDelta) error {
	return w.step(ctx, func() error { return w.Writer.SubmitOntologyDelta(ctx, delta) })
}

func (w *interruptedWriter) SubmitOntologyNodeReadModel(ctx context.Context, model readmodel.NodeReadModel) error {
	return w.step(ctx, func() error { return w.Writer.SubmitOntologyNodeReadModel(ctx, model) })
}

func (w *interruptedWriter) SubmitStructuralFinalize(ctx context.Context, work indexwriter.StructuralFinalize) error {
	return w.step(ctx, func() error { return w.Writer.SubmitStructuralFinalize(ctx, work) })
}

func (w *interruptedWriter) SubmitDerivedDirty(ctx context.Context, scopes []anchors.DerivedScope) (result []anchors.DerivedWork, err error) {
	err = w.step(ctx, func() error {
		result, err = w.Writer.SubmitDerivedDirty(ctx, scopes)
		return err
	})
	return result, err
}

func (w *interruptedWriter) SubmitActivateDerived(ctx context.Context, work []anchors.DerivedWork) error {
	return w.step(ctx, func() error { return w.Writer.SubmitActivateDerived(ctx, work) })
}

func (w *interruptedWriter) AcknowledgeOwnershipReconciliation(ctx context.Context, generation int64) error {
	return w.step(ctx, func() error { return w.Writer.AcknowledgeOwnershipReconciliation(ctx, generation) })
}

func (w *interruptedWriter) SubmitMaintenance(ctx context.Context, run func(context.Context) error) error {
	return w.step(ctx, func() error { return w.Writer.SubmitMaintenance(ctx, run) })
}

func (f *fixture) publishVia(writer indexcore.Writer) (indexcore.Result, error) {
	ctx := context.Background()
	discovery, err := indexcore.Discover(ctx, f.request, f.store)
	if err != nil {
		return indexcore.Result{}, err
	}
	return indexcore.Publish(ctx, f.lease, f.request, discovery, f.service, f.store, writer, indexcore.PublishOptions{})
}

// newInterruptibleFixture publishes and settles a small vault, then applies the
// kind of diff a pull brings: changed, added and removed code and notes.
func newInterruptibleFixture(t *testing.T) *fixture {
	t.Helper()
	files := map[string]string{
		"pkg/alpha/alpha.go":       "package alpha\n\ntype Runner interface{ Run() }\n\nfunc Old() {}\n\nfunc Kept() {}\n",
		"pkg/alpha/gone.go":        "package alpha\n\ntype Gone struct{}\n\nfunc (Gone) Run() {}\n",
		"pkg/beta/caller.go":       "package beta\n\nimport \"example.com/tiny/pkg/alpha\"\n\ntype Job struct{}\n\nfunc (Job) Run() {}\n\nfunc CallOld() { alpha.Old() }\n\nfunc CallNew() { alpha.New() }\n",
		"pkg/beta/keeps.go":        "package beta\n\nimport \"example.com/tiny/pkg/alpha\"\n\nfunc CallKept() { alpha.Kept() }\n",
		"pkg/beta/drops.go":        "package beta\n\nimport \"example.com/tiny/pkg/alpha\"\n\nfunc Drops() { alpha.Old() }\n",
		"pkg/beta/child.go":        "package beta\n\n// Child replaces [[gone]].\ntype Child struct{ Job }\n",
		"pkg/delta/stay.go":        "package delta\n\ntype Inner struct{}\n\ntype Stay struct{ Inner }\n\nfunc Keep() { keep() }\n\nfunc keep() {}\n",
		"pkg/delta/split_linux.go": "package delta\n\ntype Split struct{ Inner }\n",
		"pkg/delta/gone.go":        "package delta\n\nfunc (Inner) Run() {}\n",
		"pkg/gamma/unrelated.go":   "package gamma\n\n// See [[target]].\nfunc Alone() { helper() }\n\nfunc helper() {}\n",
		"notes/gone.md":            "# Gone\nSee [[target]].\n",
		"notes/refers.md":          "# Refers\nSee [[gone]] and [New](../pkg/alpha/alpha.go#New).\n",
	}
	f := newCrossPackageGoFixture(t, files)
	result := f.publish(t, f.request)
	require.NoError(t, f.store.AckDerivedWork(t.Context(), result.DerivedWork))
	for rel, content := range map[string]string{
		"pkg/alpha/alpha.go":        "package alpha\n\ntype Runner interface{ Run() }\n\nfunc New() {}\n\nfunc Kept() {}\n",
		"pkg/alpha/added.go":        "package alpha\n\ntype Added struct{}\n\nfunc (Added) Run() { Kept() }\n",
		"pkg/delta/split_darwin.go": "package delta\n\ntype Split struct{}\n",
		"pkg/beta/drops.go":         "package beta\n\nfunc Drops() {}\n",
		"notes/source.md":           "# Source\nNow about [[added]].\n",
		"notes/added.md":            "---\naliases: [fresh]\n---\n# Added\nSee [[source]].\n",
	} {
		require.NoError(t, os.WriteFile(filepath.Join(f.root, filepath.FromSlash(rel)), []byte(content), 0o600))
	}
	for _, rel := range []string{"pkg/alpha/gone.go", "pkg/delta/gone.go", "notes/gone.md"} {
		require.NoError(t, os.Remove(filepath.Join(f.root, filepath.FromSlash(rel))))
	}
	return f
}

func structuralRows(t *testing.T, f *fixture) map[string][]string {
	t.Helper()
	code := capturePersistedCodeSnapshot(t, f)
	out := map[string][]string{
		"anchors": code.anchors, "edges": code.edges, "goDerived": code.goDerived, "symbolRefs": code.symbolRefs, "moduleDefs": code.moduleDefs,
	}
	for name, query := range map[string]string{
		"files":      `SELECT path||'|'||hash||'|'||call_edges_stale FROM files ORDER BY 1`,
		"notes":      `SELECT path||'|'||title||'|'||content_hash||'|'||indexer_version FROM notes ORDER BY 1`,
		"note-links": `SELECT src_path||'|'||dst_path||'|'||kind FROM graph_doc_edges ORDER BY 1`,
		"doc-links":  `SELECT src_type||'|'||src_path||'|'||dst_kind||'|'||COALESCE(dst_id,'')||'|'||dst_path||'|'||COALESCE(label,'') FROM doc_links ORDER BY 1`,
		"sections":   `SELECT path||'|'||title||'|'||content FROM intel_doc_sections ORDER BY 1`,
		"mentions": `SELECT sec.path||'|'||a.fqn||'|'||e.kind FROM intel_edges e
			JOIN intel_doc_sections sec ON sec.id=e.src_row_id AND e.src_type='doc_section'
			JOIN intel_code_anchors a ON a.id=e.dst_row_id AND e.dst_type='anchor' ORDER BY 1`,
		"supers":       `SELECT child_fqn||'|'||parent_fqn||'|'||kind FROM super_edges ORDER BY 1`,
		"assessments":  `SELECT note_path||'|'||assessment_json FROM ontology_note_assessments ORDER BY 1`,
		"nodes":        `SELECT note_path||'|'||type_name||'|'||title FROM ontology_nodes ORDER BY 1`,
		"derived-debt": `SELECT kind||'|'||path FROM derived_work WHERE ready=0 ORDER BY 1`,
	} {
		rows, err := f.store.DB().QueryContext(t.Context(), query)
		require.NoError(t, err, name)
		out[name] = []string{}
		for rows.Next() {
			var row string
			require.NoError(t, rows.Scan(&row))
			out[name] = append(out[name], row)
		}
		require.NoError(t, rows.Err())
		require.NoError(t, rows.Close())
	}
	return out
}

// An interruption before any step, once or (at odd steps) twice, must recover to the rows an
// uninterrupted run writes, without reindexing code the diff cannot reach.
func TestInterruptedPublicationRecoversItsOwnScope(t *testing.T) {
	t.Parallel()
	control := newInterruptibleFixture(t)
	control.publish(t, control.request)
	want := structuralRows(t, control)
	require.Empty(t, want["derived-debt"])
	require.NotEmpty(t, want["mentions"])

	recoverAndCheck := func(t *testing.T, f *fixture) {
		t.Helper()
		recovered, err := f.publishVia(f.writer)
		require.NoError(t, err)
		require.Equal(t, want, structuralRows(t, f))
		require.NotContains(t, recovered.Code.IndexedPaths, "pkg/gamma/unrelated.go")
		_, pending, err := f.store.PendingOwnershipReconciliation(t.Context())
		require.NoError(t, err)
		require.False(t, pending)
		settled, err := f.publishVia(f.writer)
		require.NoError(t, err)
		require.Empty(t, settled.Code.IndexedPaths, "a mark left behind would repeat work on every start")
		require.Empty(t, settled.Notes.ChangedPaths)
	}

	steps := 0
	for ; ; steps++ {
		f := newInterruptibleFixture(t)
		_, err := f.publishVia(&interruptedWriter{Writer: f.writer, remaining: steps})
		if err == nil {
			break
		}
		require.ErrorIs(t, err, errInterrupted)
		if steps%2 == 1 {
			_, err = f.publishVia(&interruptedWriter{Writer: f.writer, remaining: steps})
			require.True(t, err == nil || errors.Is(err, errInterrupted), err)
		}
		t.Run(fmt.Sprintf("before step %d", steps), func(t *testing.T) { recoverAndCheck(t, f) })
	}
	require.Greater(t, steps, 10)

	t.Run("with an edit before the restart", func(t *testing.T) {
		f := newInterruptibleFixture(t)
		_, err := f.publishVia(&interruptedWriter{Writer: f.writer, remaining: steps / 2})
		require.ErrorIs(t, err, errInterrupted)
		edited := filepath.Join(f.root, "pkg", "gamma", "unrelated.go")
		require.NoError(t, os.WriteFile(edited, []byte("package gamma\n\nfunc Edited() {}\n"), 0o600))
		recovered, err := f.publishVia(f.writer)
		require.NoError(t, err)
		require.Contains(t, recovered.Code.IndexedPaths, "pkg/gamma/unrelated.go")
		require.Contains(t, strings.Join(structuralRows(t, f)["anchors"], "\n"), "gamma.Edited")
	})

	t.Run("then restored", func(t *testing.T) {
		// The interrupted run moves one file's functions and retires a base type.
		for step := 0; step < steps; step++ {
			f := newInterruptibleFixture(t)
			moved, base := filepath.Join(f.root, "pkg", "gamma"), filepath.Join(f.root, "pkg", "beta", "caller.go")
			unrelated, err := os.ReadFile(filepath.Join(moved, "unrelated.go"))
			require.NoError(t, err)
			caller, err := os.ReadFile(base)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(filepath.Join(moved, "unrelated.go"), []byte("package gamma\n"), 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(moved, "aaa.go"), unrelated, 0o600))
			require.NoError(t, os.Remove(base))
			_, err = f.publishVia(&interruptedWriter{Writer: f.writer, remaining: step})
			require.ErrorIs(t, err, errInterrupted)
			require.NoError(t, os.WriteFile(filepath.Join(moved, "unrelated.go"), unrelated, 0o600))
			require.NoError(t, os.Remove(filepath.Join(moved, "aaa.go")))
			require.NoError(t, os.WriteFile(base, caller, 0o600))
			_, err = f.publishVia(f.writer)
			require.NoError(t, err)
			require.Equal(t, want, structuralRows(t, f), "before step %d", step)
		}
	})

	t.Run("between a file's note links and its hash, then restored", func(t *testing.T) {
		f := newInterruptibleFixture(t)
		file := filepath.Join(f.root, "pkg", "gamma", "unrelated.go")
		original, err := os.ReadFile(file)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(file, []byte("package gamma\n\nfunc Alone() { helper() }\n\nfunc helper() {}\n"), 0o600))
		_, err = f.store.DB().ExecContext(t.Context(), `CREATE TRIGGER stop_code BEFORE INSERT ON files BEGIN SELECT RAISE(ABORT, 'interrupted'); END`)
		require.NoError(t, err)
		_, err = f.publishVia(f.writer)
		require.ErrorContains(t, err, "interrupted")
		_, err = f.store.DB().ExecContext(t.Context(), `DROP TRIGGER stop_code`)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(file, original, 0o600))
		replaceWriter(t, f)
		_, err = f.publishVia(f.writer)
		require.NoError(t, err)
		require.Equal(t, want, structuralRows(t, f))
	})

	t.Run("between call edges and Go relationships", func(t *testing.T) {
		f := newInterruptibleFixture(t)
		_, err := f.store.DB().ExecContext(t.Context(), `CREATE TRIGGER stop_relationships BEFORE INSERT ON intel_go_package_relationship_state BEGIN SELECT RAISE(ABORT, 'interrupted'); END`)
		require.NoError(t, err)
		_, err = f.publishVia(f.writer)
		require.ErrorContains(t, err, "interrupted")
		_, err = f.store.DB().ExecContext(t.Context(), `DROP TRIGGER stop_relationships`)
		require.NoError(t, err)
		replaceWriter(t, f)
		recoverAndCheck(t, f)
	})
}

// replaceWriter stands in for a restart: a writer that failed stays failed.
func replaceWriter(t *testing.T, f *fixture) {
	t.Helper()
	_ = f.writer.Close()
	f.writer = indexwriter.New(context.Background(), indexcore.BindWriterHandlers(indexwriter.Handlers{}, f.service, f.store))
	t.Cleanup(func() { _ = f.writer.Close() })
}

// A version that does not record its scope leaves callers unnamed, so its debt
// must still reindex every file.
func TestInterruptedPublicationWithoutRecordedScopeReindexesEverything(t *testing.T) {
	t.Parallel()
	f := newInterruptibleFixture(t)
	_, err := f.publishVia(&interruptedWriter{Writer: f.writer, remaining: 3})
	require.ErrorIs(t, err, errInterrupted)
	_, err = f.store.DB().ExecContext(t.Context(), `UPDATE derived_work_epoch SET revision=revision+1`)
	require.NoError(t, err)
	recovered, err := f.publishVia(f.writer)
	require.NoError(t, err)
	var code []string
	for _, path := range recovered.Snapshot.CodeKeepPaths() {
		code = append(code, path.String())
	}
	require.Contains(t, code, "pkg/gamma/unrelated.go")
	require.ElementsMatch(t, code, recovered.Code.IndexedPaths)
}
