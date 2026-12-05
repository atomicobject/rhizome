package indexing

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/bootstrap/lane"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

func TestBatchDrainsPathScopedOntologyAndCodeTicketsWithoutFullRebuild(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "src"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome", "ontology"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "ontology", "schema.graphql"), []byte("type Guide @node(paths: [\"notes/*.md\"]) { title: String }\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "a.md"), []byte("# Guide A\n\nBody A.\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "b.md"), []byte("# Guide B\n\nBody B.\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "src", "a.go"), []byte("package fixture\n\nfunc Alpha() int { return 1 }\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "src", "b.go"), []byte("package fixture\n\nfunc Beta() int { return 2 }\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "config.yml"), []byte(`notes:
  includes: ["notes/*.md"]
code:
  enabled: true
  goRoots: [src]
noteEmbeddings:
  enabled: true
  provider: test
  model: test
  dimensions: 8
codeEmbeddings:
  enabled: true
  provider: test
  model: test
  dimensions: 8
`), 0o600))

	definition, err := repoconfig.LoadDefinitionFromPath(root)
	require.NoError(t, err)
	opts := UnifiedOptions{VaultPath: root, VaultDef: definition, NoteMetadata: testkit.NoteMetadataIndexer(t), SkipConfigPersistence: true}
	require.NoError(t, runUnifiedCoreForTest(t, ctx, opts))

	store := openTouchParityStore(t, root)
	// Remove embedding state/vectors for BOTH a and b, then seed path-scoped
	// tickets ONLY for notes/a.md and src/a.go. Path-scoped recovery must
	// repair only a.md and a.go without triggering a full rebuild of b.md/b.go.
	_, err = store.DB().ExecContext(ctx, `DELETE FROM ontology_node_embedding_state WHERE note_path IN ('notes/a.md', 'notes/b.md')`)
	require.NoError(t, err)
	var anchorA, anchorB string
	require.NoError(t, store.DB().QueryRowContext(ctx, `SELECT anchor_id FROM intel_code_anchors WHERE path='src/a.go' AND symbol='Alpha'`).Scan(&anchorA))
	require.NoError(t, store.DB().QueryRowContext(ctx, `SELECT anchor_id FROM intel_code_anchors WHERE path='src/b.go' AND symbol='Beta'`).Scan(&anchorB))
	_, err = store.DB().ExecContext(ctx, `DELETE FROM intel_chunks WHERE owner_id IN (?, ?)`, anchorA, anchorB)
	require.NoError(t, err)

	work, err := store.MarkDerivedDirty(ctx, []anchors.DerivedScope{
		{Kind: anchors.DerivedOntology, Path: "notes/a.md"},
		{Kind: anchors.DerivedCode, Path: "src/a.go"},
	})
	require.NoError(t, err)
	require.NoError(t, store.ActivateDerivedWork(ctx, work))
	for _, w := range work {
		require.NoError(t, store.RetryDerivedWork(ctx, w, time.Now().Add(time.Hour), true))
	}

	require.NoError(t, runUnifiedCoreForTest(t, ctx, opts))

	// Path-scoped tickets must be drained and acknowledged.
	hasOnto, err := store.HasDerivedWork(ctx, anchors.DerivedOntology)
	require.NoError(t, err)
	require.False(t, hasOnto)
	hasCode, err := store.HasDerivedWork(ctx, anchors.DerivedCode)
	require.NoError(t, err)
	require.False(t, hasCode)

	var aNoteVecs, bNoteVecs int
	require.NoError(t, store.DB().QueryRowContext(ctx, `SELECT count(*) FROM ontology_node_embedding_state WHERE note_path='notes/a.md'`).Scan(&aNoteVecs))
	require.NoError(t, store.DB().QueryRowContext(ctx, `SELECT count(*) FROM ontology_node_embedding_state WHERE note_path='notes/b.md'`).Scan(&bNoteVecs))
	require.Positive(t, aNoteVecs, "path-scoped ontology ticket must embed notes/a.md")
	require.Zero(t, bNoteVecs, "path-scoped ontology ticket must not trigger a full rebuild covering notes/b.md")

	chunksA, err := store.IntelChunksByOwners(ctx, []string{anchorA})
	require.NoError(t, err)
	chunksB, err := store.IntelChunksByOwners(ctx, []string{anchorB})
	require.NoError(t, err)
	require.NotEmpty(t, chunksA, "path-scoped code ticket must plan and embed src/a.go")
	require.Empty(t, chunksB, "path-scoped code ticket must not plan unrelated src/b.go")

	// Global tickets still repair all paths (including b.md and b.go).
	globalWork, err := store.MarkDerivedDirty(ctx, []anchors.DerivedScope{
		{Kind: anchors.DerivedOntology},
		{Kind: anchors.DerivedCode},
	})
	require.NoError(t, err)
	require.NoError(t, store.ActivateDerivedWork(ctx, globalWork))
	require.NoError(t, runUnifiedCoreForTest(t, ctx, opts))

	require.NoError(t, store.DB().QueryRowContext(ctx, `SELECT count(*) FROM ontology_node_embedding_state WHERE note_path='notes/b.md'`).Scan(&bNoteVecs))
	require.Positive(t, bNoteVecs, "global ontology ticket must rebuild notes/b.md")
	chunksB, err = store.IntelChunksByOwners(ctx, []string{anchorB})
	require.NoError(t, err)
	require.NotEmpty(t, chunksB, "global code ticket must plan and embed src/b.go")
}

func TestAutomaticBootCatchUpNoopSkipsMaintenanceWhileExplicitIndexRunsIt(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root, definition := indexedTouchParityVault(t)
	opts := UnifiedOptions{
		VaultPath:             root,
		VaultDef:              definition,
		NoteMetadata:          testkit.NoteMetadataIndexer(t),
		SkipConfigPersistence: true,
	}

	hasSpan := func(snap indexingperf.Snapshot, name string) bool {
		for _, span := range snap.Spans {
			if span.Name == name && span.Count > 0 {
				return true
			}
		}
		return false
	}

	// 1. Proven no-change automatic boot catch-up skips ANALYZE/optimize/integrity/checkpoint.
	bootCollector := indexingperf.New()
	bootCtx := indexingperf.WithCollector(lane.WithJobKind(ctx, lane.KindBootCatchUp), bootCollector)
	require.NoError(t, runUnifiedCoreForTest(t, bootCtx, opts))
	require.False(t, hasSpan(bootCollector.Snapshot(), "analyze_optimize_checkpoint"), "unchanged automatic boot catch-up must skip SQLite maintenance")

	// 2. Explicit indexing still runs full maintenance even with zero changes.
	explicitCollector := indexingperf.New()
	explicitCtx := indexingperf.WithCollector(lane.WithJobKind(ctx, lane.KindExplicitIndex), explicitCollector)
	require.NoError(t, runUnifiedCoreForTest(t, explicitCtx, opts))
	require.True(t, hasSpan(explicitCollector.Snapshot(), "analyze_optimize_checkpoint"), "explicit index must still run SQLite maintenance")

	// 3. Automatic boot catch-up WITH a qualifying note write still runs maintenance.
	notePath := filepath.Join(root, "notes", "guide.md")
	require.NoError(t, os.WriteFile(notePath, []byte("# Guide\n\nUpdated body for boot catch-up maintenance.\n"), 0o600))
	changedCollector := indexingperf.New()
	changedCtx := indexingperf.WithCollector(lane.WithJobKind(ctx, lane.KindBootCatchUp), changedCollector)
	require.NoError(t, runUnifiedCoreForTest(t, changedCtx, opts))
	require.True(t, hasSpan(changedCollector.Snapshot(), "analyze_optimize_checkpoint"), "boot catch-up with qualifying writes must run SQLite maintenance")
}
