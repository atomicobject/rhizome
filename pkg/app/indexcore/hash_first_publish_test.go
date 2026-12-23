package indexcore_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/indexcore"
	"github.com/atomicobject/rhizome/pkg/app/indexwriter"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/ontology"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/stretchr/testify/require"
)

func TestPublishHashFirstNoopPureMtimeTouchSkipsOntologySnapshotAndPreservesState(t *testing.T) {
	t.Parallel()
	f, projections := newCountingFixture(t)
	ctx := context.Background()

	require.NoError(t, os.WriteFile(filepath.Join(f.root, ".rhizome", "ontology", "schema.graphql"), []byte(`
type Record @node(paths: ["notes/*.md"]) {
  summary: String
  stories: Stories @contains(level: H2, heading: "Stories")
}
type Stories implements Section {
  stories: [Story!] @contains(level: H3)
}
type Story implements Section @node(locator: EMBEDDED, keyField: "summary") {
  summary: String @field
  status: String @field
}
`), 0o600))
	for i := 0; i < 8; i++ {
		body := fmt.Sprintf("# Entry %d\nSee [[source]].\n\n## Stories\n\n### Story %d\n^story-%d\nsummary:: Story %d\nstatus:: ready\n", i, i, i, i)
		require.NoError(t, os.WriteFile(filepath.Join(f.root, fmt.Sprintf("notes/entry-%02d.md", i)), []byte(body), 0o600))
	}

	initial := f.publish(t, f.request)
	require.NoError(t, f.store.AckDerivedWork(ctx, initial.DerivedWork))
	originalRows := dumpPersistedNoteAndOntologyRows(t, ctx, f.store.DB())
	require.NotEmpty(t, originalRows["ontology_nodes"])
	require.NotEmpty(t, originalRows["ontology_node_field_values"])

	rt, err := f.request.NoteMetadata.FormatRuntime()
	require.NoError(t, err)
	providerHash := ontology.OntologyProviderHash(rt)
	proofBefore, err := f.store.GetOntologyReadiness(ctx, providerHash)
	require.NoError(t, err)
	require.True(t, proofBefore.Ready)
	fingerprintBefore, err := f.store.GraphWebFingerprint(ctx)
	require.NoError(t, err)

	// Touch one note's mtime without changing bytes.
	untouchedPath := filepath.Join(f.root, "notes", "untouched.md")
	newMtime := time.Now().Add(time.Hour).Truncate(time.Second)
	require.NoError(t, os.Chtimes(untouchedPath, newMtime, newMtime))

	projections.Store(0)
	collector := indexingperf.New()
	traced := indexingperf.WithCollector(ctx, collector)
	discovery, err := indexcore.Discover(traced, f.request, f.store)
	require.NoError(t, err)
	result, err := indexcore.Publish(traced, f.lease, f.request, discovery, f.service, f.store, f.writer, indexcore.PublishOptions{})
	require.NoError(t, err)

	require.Zero(t, projections.Load(), "pure mtime touch must project zero notes")
	require.Empty(t, result.DerivedWork, "pure mtime touch must activate zero derived tickets")
	require.Equal(t, len(originalRows["notes"]), result.Notes.Unchanged)
	require.NotNil(t, result.Ontology)
	require.Equal(t, 0, result.Ontology.Assessed)
	require.False(t, result.Ontology.Dirty)
	require.False(t, result.Ontology.Rebuilt)
	require.Equal(t, initial.Ontology.Issues, result.Ontology.Issues)

	snap := collector.Snapshot()
	for _, span := range snap.Spans {
		require.NotEqual(t, "sync_ontology", span.Name, "preserved proof must avoid sync_ontology fallback")
		require.NotEqual(t, "load_ontology_inputs", span.Name, "preserved proof must not load ontology snapshots")
	}

	proofAfter, err := f.store.GetOntologyReadiness(ctx, providerHash)
	require.NoError(t, err)
	require.Equal(t, proofBefore, proofAfter)
	fingerprintAfter, err := f.store.GraphWebFingerprint(ctx)
	require.NoError(t, err)
	require.Equal(t, fingerprintBefore, fingerprintAfter)

	rows, err := f.store.CurrentNoteMetadataRowsByPaths(ctx, []string{"notes/untouched.md"})
	require.NoError(t, err)
	require.Equal(t, newMtime.Unix(), rows["notes/untouched.md"].Mtime)

	actualRows := dumpPersistedNoteAndOntologyRows(t, ctx, f.store.DB())
	for table, want := range originalRows {
		if table == "notes" {
			require.Len(t, actualRows[table], len(want))
			for i, line := range want {
				if strings.Contains(line, `"notes/untouched.md"`) {
					wantCols := strings.Split(line, ",")
					gotCols := strings.Split(actualRows[table][i], ",")
					require.Equal(t, wantCols[:4], gotCols[:4])
					require.Equal(t, wantCols[5:], gotCols[5:])
					continue
				}
				require.Equal(t, line, actualRows[table][i])
			}
			continue
		}
		require.Equal(t, want, actualRows[table], "table %s must remain unchanged on pure mtime touch", table)
	}

	// B09: same-size content rewrite with preserved mtime must still be detected by SHA-256.
	sameSize := []byte("# Untouchez\n")
	require.Len(t, sameSize, len("# Untouched\n"))
	require.NoError(t, os.WriteFile(untouchedPath, sameSize, 0o600))
	require.NoError(t, os.Chtimes(untouchedPath, newMtime, newMtime))

	edited := f.publish(t, f.request)
	require.Equal(t, int64(1), projections.Load())
	require.Equal(t, []string{"notes/untouched.md"}, edited.Notes.ChangedPaths)
	require.NotEmpty(t, edited.DerivedWork)
	proofEdited, err := f.store.GetOntologyReadiness(ctx, providerHash)
	require.NoError(t, err)
	require.True(t, proofEdited.Ready)
	require.NotEqual(t, proofBefore.MetadataState.NotesHash, proofEdited.MetadataState.NotesHash)
}

func TestPublishHashFirstNoopPureMtimeTouchFallbacksAndRecovery(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("proof_invalidated_before_post_touch_check_falls_back_to_sync_ontology", func(t *testing.T) {
		f, projections := newCountingFixture(t)
		initial := f.publish(t, f.request)
		require.NoError(t, f.store.AckDerivedWork(ctx, initial.DerivedWork))

		rt, err := f.request.NoteMetadata.FormatRuntime()
		require.NoError(t, err)
		providerHash := ontology.OntologyProviderHash(rt)

		// Replace the writer with one that simulates an external invalidation right after the touch commits.
		require.NoError(t, f.writer.Close())
		handlers := indexcore.BindWriterHandlers(indexwriter.Handlers{}, f.service, f.store)
		origApply := handlers.ApplyNoteMetadataDelta
		handlers.ApplyNoteMetadataDelta = func(callCtx context.Context, delta sqlite.NoteMetadataDelta) error {
			if err := origApply(callCtx, delta); err != nil {
				return err
			}
			_, err := f.store.DB().ExecContext(callCtx, `DELETE FROM ontology_readiness`)
			return err
		}
		f.writer = indexwriter.New(ctx, handlers)
		t.Cleanup(func() { _ = f.writer.Close() })

		untouchedPath := filepath.Join(f.root, "notes", "untouched.md")
		newMtime := time.Now().Add(time.Hour).Truncate(time.Second)
		require.NoError(t, os.Chtimes(untouchedPath, newMtime, newMtime))

		projections.Store(0)
		collector := indexingperf.New()
		traced := indexingperf.WithCollector(ctx, collector)
		discovery, err := indexcore.Discover(traced, f.request, f.store)
		require.NoError(t, err)
		result, err := indexcore.Publish(traced, f.lease, f.request, discovery, f.service, f.store, f.writer, indexcore.PublishOptions{})
		require.NoError(t, err)

		require.Zero(t, projections.Load())
		require.NotNil(t, result.Ontology)
		var sawSyncOntology bool
		for _, span := range collector.Snapshot().Spans {
			if span.Name == "sync_ontology" {
				sawSyncOntology = true
			}
		}
		require.True(t, sawSyncOntology, "missing proof after touch must trigger sync_ontology fallback")

		proof, err := f.store.GetOntologyReadiness(ctx, providerHash)
		require.NoError(t, err)
		require.True(t, proof.Ready, "fallback must re-certify ontology readiness")
	})

	t.Run("schema_edit_during_touch_triggers_fallback_rebuild", func(t *testing.T) {
		f, _ := newCountingFixture(t)
		initial := f.publish(t, f.request)
		require.NoError(t, f.store.AckDerivedWork(ctx, initial.DerivedWork))

		rt, err := f.request.NoteMetadata.FormatRuntime()
		require.NoError(t, err)
		providerHash := ontology.OntologyProviderHash(rt)
		proofBefore, err := f.store.GetOntologyReadiness(ctx, providerHash)
		require.NoError(t, err)

		require.NoError(t, f.writer.Close())
		handlers := indexcore.BindWriterHandlers(indexwriter.Handlers{}, f.service, f.store)
		origApply := handlers.ApplyNoteMetadataDelta
		handlers.ApplyNoteMetadataDelta = func(callCtx context.Context, delta sqlite.NoteMetadataDelta) error {
			if err := origApply(callCtx, delta); err != nil {
				return err
			}
			return os.WriteFile(
				filepath.Join(f.root, ".rhizome", "ontology", "schema.graphql"),
				[]byte("type Record @node(paths: [\"notes/*.md\"]) { title: String\n summary: String }\n"),
				0o600,
			)
		}
		f.writer = indexwriter.New(ctx, handlers)
		t.Cleanup(func() { _ = f.writer.Close() })

		untouchedPath := filepath.Join(f.root, "notes", "untouched.md")
		newMtime := time.Now().Add(time.Hour).Truncate(time.Second)
		require.NoError(t, os.Chtimes(untouchedPath, newMtime, newMtime))

		result := f.publish(t, f.request)
		require.NotNil(t, result.Ontology)
		require.True(t, result.Ontology.Rebuilt, "schema change during touch must trigger fallback ontology rebuild")
		proofAfter, err := f.store.GetOntologyReadiness(ctx, providerHash)
		require.NoError(t, err)
		require.True(t, proofAfter.Ready)
		require.NotEqual(t, proofBefore.SchemaState.SchemaHash, proofAfter.SchemaState.SchemaHash)
	})

	t.Run("ready_derived_debt_survives_mtime_touch_without_sync_ontology", func(t *testing.T) {
		f, projections := newCountingFixture(t)
		initial := f.publish(t, f.request)
		require.NoError(t, f.store.AckDerivedWork(ctx, initial.DerivedWork))

		marked, err := f.store.MarkDerivedDirty(ctx, []anchors.DerivedScope{{Kind: anchors.DerivedNotes, Path: "notes/source.md"}})
		require.NoError(t, err)
		require.NoError(t, f.store.ActivateDerivedWork(ctx, marked))
		retryAt := time.Now().Add(time.Hour).Truncate(time.Millisecond)
		require.NoError(t, f.store.RetryDerivedWork(ctx, marked[0], retryAt, true))

		untouchedPath := filepath.Join(f.root, "notes", "untouched.md")
		newMtime := time.Now().Add(time.Hour).Truncate(time.Second)
		require.NoError(t, os.Chtimes(untouchedPath, newMtime, newMtime))

		projections.Store(0)
		collector := indexingperf.New()
		traced := indexingperf.WithCollector(ctx, collector)
		discovery, err := indexcore.Discover(traced, f.request, f.store)
		require.NoError(t, err)
		_, err = indexcore.Publish(traced, f.lease, f.request, discovery, f.service, f.store, f.writer, indexcore.PublishOptions{})
		require.NoError(t, err)

		require.Zero(t, projections.Load())
		for _, span := range collector.Snapshot().Spans {
			require.NotEqual(t, "sync_ontology", span.Name)
		}
		rt, err := f.request.NoteMetadata.FormatRuntime()
		require.NoError(t, err)
		proof, err := f.store.GetOntologyReadiness(ctx, ontology.OntologyProviderHash(rt))
		require.NoError(t, err)
		require.True(t, proof.Ready)

		var attempt int64
		var gotRetry int64
		require.NoError(t, f.store.DB().QueryRowContext(ctx, `SELECT attempt, retry_at FROM derived_work WHERE kind = ? AND path = ?`, anchors.DerivedNotes, "notes/source.md").Scan(&attempt, &gotRetry))
		require.Equal(t, int64(1), attempt)
		require.Equal(t, retryAt.UnixMilli(), gotRetry)
	})

	t.Run("unready_derived_debt_forces_full_recovery_even_on_mtime_touch", func(t *testing.T) {
		f, projections := newCountingFixture(t)
		initial := f.publish(t, f.request)
		require.NoError(t, f.store.AckDerivedWork(ctx, initial.DerivedWork))

		_, err := f.store.MarkDerivedDirty(ctx, []anchors.DerivedScope{{Kind: anchors.DerivedOntology, Path: "notes/source.md"}})
		require.NoError(t, err)

		untouchedPath := filepath.Join(f.root, "notes", "untouched.md")
		newMtime := time.Now().Add(time.Hour).Truncate(time.Second)
		require.NoError(t, os.Chtimes(untouchedPath, newMtime, newMtime))

		projections.Store(0)
		recovered := f.publish(t, f.request)
		require.Equal(t, int64(3), projections.Load(), "unready derived debt must force full recovery")
		require.NotEmpty(t, recovered.DerivedWork)
		unready, err := f.store.HasUnreadyDerivedWork(ctx)
		require.NoError(t, err)
		require.False(t, unready)
		rt, err := f.request.NoteMetadata.FormatRuntime()
		require.NoError(t, err)
		proof, err := f.store.GetOntologyReadiness(ctx, ontology.OntologyProviderHash(rt))
		require.NoError(t, err)
		require.True(t, proof.Ready)
	})

	t.Run("pending_ownership_reconciliation_forces_full_recovery_even_on_mtime_touch", func(t *testing.T) {
		f, projections := newCountingFixture(t)
		initial := f.publish(t, f.request)
		require.NoError(t, f.store.AckDerivedWork(ctx, initial.DerivedWork))

		require.NoError(t, f.store.SetMetadata(ctx, "ownership_reconciliation_generation", "9"))
		require.NoError(t, f.store.SetMetadata(ctx, "ownership_reconciliation_acknowledged_generation", "8"))

		untouchedPath := filepath.Join(f.root, "notes", "untouched.md")
		newMtime := time.Now().Add(time.Hour).Truncate(time.Second)
		require.NoError(t, os.Chtimes(untouchedPath, newMtime, newMtime))

		projections.Store(0)
		recovered := f.publish(t, f.request)
		require.Equal(t, int64(3), projections.Load(), "pending ownership reconciliation must force full recovery")
		require.NotEmpty(t, recovered.DerivedWork)
		_, pending, err := f.store.PendingOwnershipReconciliation(ctx)
		require.NoError(t, err)
		require.False(t, pending)
		rt, err := f.request.NoteMetadata.FormatRuntime()
		require.NoError(t, err)
		proof, err := f.store.GetOntologyReadiness(ctx, ontology.OntologyProviderHash(rt))
		require.NoError(t, err)
		require.True(t, proof.Ready)
	})

	t.Run("released_lease_blocks_mtime_touch_publish", func(t *testing.T) {
		f, _ := newCountingFixture(t)
		initial := f.publish(t, f.request)
		require.NoError(t, f.store.AckDerivedWork(ctx, initial.DerivedWork))

		untouchedPath := filepath.Join(f.root, "notes", "untouched.md")
		newMtime := time.Now().Add(time.Hour).Truncate(time.Second)
		require.NoError(t, os.Chtimes(untouchedPath, newMtime, newMtime))

		discovery, err := indexcore.Discover(ctx, f.request, f.store)
		require.NoError(t, err)
		require.NoError(t, f.lease.Release())
		_, err = indexcore.Publish(ctx, f.lease, f.request, discovery, f.service, f.store, f.writer, indexcore.PublishOptions{})
		require.ErrorContains(t, err, "lease")

		rows, err := f.store.CurrentNoteMetadataRowsByPaths(ctx, []string{"notes/untouched.md"})
		require.NoError(t, err)
		require.NotEqual(t, newMtime.Unix(), rows["notes/untouched.md"].Mtime)
	})
}

// An index that is already current gains its saved schema from the next no-op
// publication, without rewriting a row.
func TestPublishHashFirstNoopSavesMissingOntologySchema(t *testing.T) {
	t.Parallel()
	f, projections := newCountingFixture(t)
	ctx := context.Background()
	initial := f.publish(t, f.request)
	require.NoError(t, f.store.AckDerivedWork(ctx, initial.DerivedWork))
	saved, err := f.store.GetOntologyPublication(ctx)
	require.NoError(t, err)
	require.Equal(t, saved.State.SchemaHash, saved.Saved.SchemaHash)
	_, err = f.store.DB().Exec(`DELETE FROM ontology_published_schema`)
	require.NoError(t, err)
	rows := dumpPersistedNoteAndOntologyRows(t, ctx, f.store.DB())

	projections.Store(0)
	result := f.publish(t, f.request)

	require.False(t, result.Ontology.Rebuilt)
	require.Zero(t, projections.Load())
	require.Equal(t, rows, dumpPersistedNoteAndOntologyRows(t, ctx, f.store.DB()))
	after, err := f.store.GetOntologyPublication(ctx)
	require.NoError(t, err)
	require.Equal(t, saved.Saved, after.Saved)
}
