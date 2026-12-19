package indexing

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/stretchr/testify/require"
)

func TestRunUnifiedCore_TouchOnlyPreservesReadinessWithoutOntologySyncAndDetectsSameSizeEdit(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root, def := touchParityVault(t)
	writeTouchParityNote(t, root, ".rhizome/ontology/schema.graphql", `
type Decision @node(paths: ["notes/*.md"]) {
  title: String
  stories: Stories @contains(level: H2, heading: "Stories")
}
type Stories implements Section {
  stories: [Story!] @contains(level: H3)
}
type Story implements Section @node(locator: EMBEDDED, keyField: "summary") {
  summary: String @field
  status: String @field
}
`)
	for i := 0; i < 12; i++ {
		body := fmt.Sprintf("---\ntitle: Decision %d\n---\nSee [[Target]].\n\n## Stories\n\n### Story %d\n^story-%d\nsummary:: Story %d\nstatus:: ready\n", i, i, i, i)
		writeTouchParityNote(t, root, fmt.Sprintf("notes/decision-%02d.md", i), body)
	}

	idx := testkit.NoteMetadataIndexer(t)
	opts := UnifiedOptions{VaultPath: root, VaultDef: def, NoteMetadata: idx}
	require.NoError(t, runUnifiedCoreForTest(t, ctx, opts))

	store := openTouchParityStore(t, root)
	refSnapshot := noteParitySnapshot(t, ctx, store)
	rt, err := idx.FormatRuntime()
	require.NoError(t, err)
	providerHash := ontology.OntologyProviderHash(rt)
	refProof, err := store.GetOntologyReadiness(ctx, providerHash)
	require.NoError(t, err)
	require.True(t, refProof.Ready)
	refFingerprint, err := store.GraphWebFingerprint(ctx)
	require.NoError(t, err)

	// 1. Pure mtime touch on manual RunUnifiedCore must preserve readiness without sync_ontology.
	sourcePath := filepath.Join(root, "notes", "Source.md")
	newMtime := time.Now().Add(time.Hour).Truncate(time.Second)
	require.NoError(t, os.Chtimes(sourcePath, newMtime, newMtime))

	collector := indexingperf.New()
	require.NoError(t, runUnifiedCoreForTest(t, indexingperf.WithCollector(ctx, collector), opts))

	for _, span := range collector.Snapshot().Spans {
		require.NotEqual(t, "sync_ontology", span.Name, "pure mtime touch must preserve readiness without running sync_ontology")
		require.NotEqual(t, "load_ontology_inputs", span.Name, "pure mtime touch must not load ontology snapshots")
	}
	proofAfter, err := store.GetOntologyReadiness(ctx, providerHash)
	require.NoError(t, err)
	require.Equal(t, refProof, proofAfter)
	fpAfter, err := store.GraphWebFingerprint(ctx)
	require.NoError(t, err)
	require.Equal(t, refFingerprint, fpAfter)
	require.Equal(t, refSnapshot, noteParitySnapshot(t, ctx, store))
	rows, err := store.CurrentNoteMetadataRowsByPaths(ctx, []string{"notes/Source.md"})
	require.NoError(t, err)
	require.Equal(t, newMtime.Unix(), rows["notes/Source.md"].Mtime)

	// 2. AutomaticBootCatchUp touch-only run also skips sync_ontology and SQLite maintenance.
	bootMtime := newMtime.Add(time.Second)
	require.NoError(t, os.Chtimes(sourcePath, bootMtime, bootMtime))
	bootOpts := opts
	bootOpts.AutomaticBootCatchUp = true
	bootOpts.SkipConfigPersistence = true
	bootCollector := indexingperf.New()
	require.NoError(t, runUnifiedCoreForTest(t, indexingperf.WithCollector(ctx, bootCollector), bootOpts))
	for _, span := range bootCollector.Snapshot().Spans {
		require.NotEqual(t, "sync_ontology", span.Name)
		require.NotEqual(t, "load_ontology_inputs", span.Name)
		require.NotEqual(t, "analyze_optimize_checkpoint", span.Name)
	}
	proofAfterBoot, err := store.GetOntologyReadiness(ctx, providerHash)
	require.NoError(t, err)
	require.Equal(t, refProof, proofAfterBoot)
	rows, err = store.CurrentNoteMetadataRowsByPaths(ctx, []string{"notes/Source.md"})
	require.NoError(t, err)
	require.Equal(t, bootMtime.Unix(), rows["notes/Source.md"].Mtime)

	// 3. Direct SQL mutation still invalidates readiness, and RunUnifiedCore repairs and recertifies it.
	_, err = store.DB().ExecContext(ctx, `UPDATE notes SET mtime = mtime - 5 WHERE path = 'notes/Source.md'`)
	require.NoError(t, err)
	cleared, err := store.GetOntologyReadiness(ctx, providerHash)
	require.NoError(t, err)
	require.False(t, cleared.Ready, "direct SQL mtime update must still fire trigger and clear proof")

	require.NoError(t, runUnifiedCoreForTest(t, ctx, opts))
	repaired, err := store.GetOntologyReadiness(ctx, providerHash)
	require.NoError(t, err)
	require.True(t, repaired.Ready, "RunUnifiedCore must repair and recertify after direct SQL invalidation")
	rows, err = store.CurrentNoteMetadataRowsByPaths(ctx, []string{"notes/Source.md"})
	require.NoError(t, err)
	require.Equal(t, bootMtime.Unix(), rows["notes/Source.md"].Mtime)

	// 4. Same-size content edit with restored mtime (B09) is still detected and recertified.
	beforeBody := "---\ntitle: Source\n---\nSee [[Target]].\n"
	afterBody := "---\ntitle: Source\n---\nSaw [[Target]].\n"
	require.Len(t, afterBody, len(beforeBody))
	writeTouchParityNote(t, root, "notes/Source.md", afterBody)
	require.NoError(t, os.Chtimes(sourcePath, bootMtime, bootMtime))

	require.NoError(t, runUnifiedCoreForTest(t, ctx, opts))
	editedProof, err := store.GetOntologyReadiness(ctx, providerHash)
	require.NoError(t, err)
	require.True(t, editedProof.Ready)
	require.NotEqual(t, refProof.MetadataState.NotesHash, editedProof.MetadataState.NotesHash)
}
