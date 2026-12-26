package indexing

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	noteemb "github.com/atomicobject/rhizome/pkg/embeddings/sqlite"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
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

	// The vault is a copy, so its first explicit index runs full maintenance.
	require.NoError(t, runUnifiedCoreForTest(t, ctx, opts))
	hasSpan := func(snap indexingperf.Snapshot, name string) bool {
		for _, span := range snap.Spans {
			if span.Name == name && span.Count > 0 {
				return true
			}
		}
		return false
	}

	// 1. Proven no-change automatic boot catch-up skips ANALYZE/optimize/integrity/checkpoint.
	bootOpts := opts
	bootOpts.AutomaticBootCatchUp = true
	bootCollector := indexingperf.New()
	bootCtx := indexingperf.WithCollector(ctx, bootCollector)
	require.NoError(t, runUnifiedCoreForTest(t, bootCtx, bootOpts))
	require.False(t, hasSpan(bootCollector.Snapshot(), "analyze_optimize_checkpoint"), "unchanged automatic boot catch-up must skip SQLite maintenance")

	// 2. Explicit indexing still runs maintenance even with zero changes. A recent
	// full maintenance covers the parts that read the whole database.
	explicitCollector := indexingperf.New()
	explicitCtx := indexingperf.WithCollector(ctx, explicitCollector)
	require.NoError(t, runUnifiedCoreForTest(t, explicitCtx, opts))
	explicitSnap := explicitCollector.Snapshot()
	require.True(t, hasSpan(explicitSnap, "analyze_optimize_checkpoint"), "explicit index must still run SQLite maintenance")
	require.False(t, hasSpan(explicitSnap, "sqlite_analyze"), "zero-change explicit index must skip full ANALYZE")
	require.True(t, hasSpan(explicitSnap, "sqlite_optimize"), "explicit index must emit sqlite_optimize sub-span")
	require.False(t, hasSpan(explicitSnap, "sqlite_quick_check"), "a recent check covers a zero-change explicit index")
	require.True(t, hasSpan(explicitSnap, "sqlite_checkpoint"), "explicit index must emit sqlite_checkpoint sub-span")

	// 3. Automatic boot catch-up that rewrites much of a small vault runs full maintenance.
	notePath := filepath.Join(root, "notes", "guide.md")
	require.NoError(t, os.WriteFile(notePath, []byte("# Guide\n\nUpdated body for boot catch-up maintenance.\n"), 0o600))
	changedCollector := indexingperf.New()
	changedCtx := indexingperf.WithCollector(ctx, changedCollector)
	require.NoError(t, runUnifiedCoreForTest(t, changedCtx, bootOpts))
	changedSnap := changedCollector.Snapshot()
	require.True(t, hasSpan(changedSnap, "analyze_optimize_checkpoint"), "boot catch-up with qualifying writes must run SQLite maintenance")
	require.True(t, hasSpan(changedSnap, "sqlite_analyze"), "structural write must run sqlite_analyze")
	require.True(t, hasSpan(changedSnap, "sqlite_optimize"), "structural write must run sqlite_optimize")
	require.True(t, hasSpan(changedSnap, "sqlite_quick_check"), "structural write must run sqlite_quick_check")
	require.True(t, hasSpan(changedSnap, "sqlite_checkpoint"), "structural write must run sqlite_checkpoint")
}

func TestAutomaticBootCatchUpRespectsDerivedRetryBackoffWhileExplicitIndexDrains(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome", "ontology"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "ontology", "schema.graphql"), []byte("type Guide @node(paths: [\"notes/*.md\"]) { title: String }\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "a.md"), []byte("# Guide A\n\nBody A.\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "config.yml"), []byte(`notes:
  includes: ["notes/*.md"]
code:
  enabled: false
noteEmbeddings:
  enabled: true
  provider: test
  model: test
  dimensions: 8
codeEmbeddings:
  enabled: false
`), 0o600))

	definition, err := repoconfig.LoadDefinitionFromPath(root)
	require.NoError(t, err)
	explicitOpts := UnifiedOptions{VaultPath: root, VaultDef: definition, NoteMetadata: testkit.NoteMetadataIndexer(t), SkipConfigPersistence: true}
	require.NoError(t, runUnifiedCoreForTest(t, ctx, explicitOpts))

	store := openTouchParityStore(t, root)
	_, err = store.DB().ExecContext(ctx, `DELETE FROM ontology_node_embedding_state WHERE note_path = 'notes/a.md'`)
	require.NoError(t, err)

	work, err := store.MarkDerivedDirty(ctx, []anchors.DerivedScope{{Kind: anchors.DerivedOntology, Path: "notes/a.md"}})
	require.NoError(t, err)
	require.NoError(t, store.ActivateDerivedWork(ctx, work))
	retryAt := time.Now().Add(time.Hour).Truncate(time.Millisecond)
	require.NoError(t, store.RetryDerivedWork(ctx, work[0], retryAt, true))
	require.NoError(t, store.RetryDerivedWork(ctx, work[0], retryAt, true))

	// Automatic boot catch-up must NOT retry or acknowledge a ticket whose retry_at is in the future.
	bootOpts := explicitOpts
	bootOpts.AutomaticBootCatchUp = true
	require.NoError(t, runUnifiedCoreForTest(t, ctx, bootOpts))

	var gotAttempt int
	var gotRetryAt int64
	var gotReady int
	require.NoError(t, store.DB().QueryRowContext(ctx,
		`SELECT attempt, retry_at, ready FROM derived_work WHERE kind = ? AND path = 'notes/a.md'`,
		anchors.DerivedOntology,
	).Scan(&gotAttempt, &gotRetryAt, &gotReady))
	require.Equal(t, 2, gotAttempt, "boot catch-up must preserve delayed ticket attempt count")
	require.Equal(t, retryAt.UnixMilli(), gotRetryAt, "boot catch-up must preserve delayed ticket retry_at")
	require.Equal(t, 1, gotReady)

	var embeddedCount int
	require.NoError(t, store.DB().QueryRowContext(ctx, `SELECT count(*) FROM ontology_node_embedding_state WHERE note_path = 'notes/a.md'`).Scan(&embeddedCount))
	require.Zero(t, embeddedCount, "boot catch-up must not re-embed a ticket before its retry deadline")

	// Once retry_at has elapsed, automatic boot catch-up retries and acknowledges it.
	pastRetry := time.Now().Add(-time.Second).Truncate(time.Millisecond)
	require.NoError(t, store.RetryDerivedWork(ctx, work[0], pastRetry, false))
	require.NoError(t, runUnifiedCoreForTest(t, ctx, bootOpts))

	hasOnto, err := store.HasDerivedWork(ctx, anchors.DerivedOntology)
	require.NoError(t, err)
	require.False(t, hasOnto, "due ticket must be drained by automatic boot catch-up")
	require.NoError(t, store.DB().QueryRowContext(ctx, `SELECT count(*) FROM ontology_node_embedding_state WHERE note_path = 'notes/a.md'`).Scan(&embeddedCount))
	require.Positive(t, embeddedCount)
}

func TestAutomaticBootCatchUpTreatsUnavailableEmbeddingProviderAsNonFatal(t *testing.T) {
	t.Parallel()

	isolatedEnv := vaultconfig.Env{
		HomeDir:   t.TempDir(),
		ConfigDir: t.TempDir(),
		LookupEnv: func(string) (string, bool) { return "", false },
	}
	ctx := vaultconfig.WithEnv(context.Background(), isolatedEnv)
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "src"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome", "ontology"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "ontology", "schema.graphql"), []byte("type Guide @node(paths: [\"notes/*.md\"]) { title: String }\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "a.md"), []byte("# Guide A\n\nBody A.\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "src", "a.go"), []byte("package fixture\n\nfunc Alpha() int { return 1 }\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "config.yml"), []byte(`notes:
  includes: ["notes/*.md"]
code:
  enabled: true
  goRoots: [src]
noteEmbeddings:
  enabled: true
  provider: openai
  model: text-embedding-3-small
  dimensions: 8
codeEmbeddings:
  enabled: true
  provider: openai
  model: text-embedding-3-small
  dimensions: 8
`), 0o600))

	definition, err := repoconfig.LoadDefinitionFromPath(root)
	require.NoError(t, err)
	bootOpts := UnifiedOptions{
		VaultPath:             root,
		VaultDef:              definition,
		NoteMetadata:          testkit.NoteMetadataIndexer(t),
		SkipConfigPersistence: true,
		AutomaticBootCatchUp:  true,
	}

	// Automatic boot catch-up with missing API key succeeds structurally and
	// leaves derived embedding tickets pending and parked (ready=1, attempt=0, retry_at=0).
	require.NoError(t, runUnifiedCoreForTest(t, ctx, bootOpts))

	store := openTouchParityStore(t, root)
	notePaths, err := store.CurrentNoteMetadataPaths(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{"notes/a.md"}, notePaths, "structural note metadata must publish despite unavailable provider")
	nodeCount, err := store.OntologyNodeCount(ctx)
	require.NoError(t, err)
	require.Positive(t, nodeCount, "structural ontology must publish despite unavailable provider")

	hasGraph, err := store.HasDerivedWork(ctx, anchors.DerivedGraph)
	require.NoError(t, err)
	require.False(t, hasGraph, "graph derived work must still complete and acknowledge")
	for _, kind := range []anchors.DerivedKind{anchors.DerivedNotes, anchors.DerivedOntology, anchors.DerivedCode} {
		has, err := store.HasDerivedWork(ctx, kind)
		require.NoError(t, err)
		require.True(t, has, "%s derived ticket must remain pending while provider is unavailable", kind)
	}
	unready, err := store.HasUnreadyDerivedWork(ctx)
	require.NoError(t, err)
	require.False(t, unready, "pending embedding tickets must stay activated ready=1")

	// A subsequent unchanged automatic boot catch-up with unavailable provider
	// still returns success, skips maintenance, and leaves tickets parked with
	// attempt=0 and retry_at=0.
	noopCollector := indexingperf.New()
	noopCtx := indexingperf.WithCollector(ctx, noopCollector)
	require.NoError(t, runUnifiedCoreForTest(t, noopCtx, bootOpts))
	var ranMaintenance bool
	for _, span := range noopCollector.Snapshot().Spans {
		if span.Name == "analyze_optimize_checkpoint" && span.Count > 0 {
			ranMaintenance = true
		}
	}
	require.False(t, ranMaintenance, "unchanged boot catch-up with parked unavailable-provider tickets must skip SQLite maintenance")
	for _, kind := range []anchors.DerivedKind{anchors.DerivedNotes, anchors.DerivedOntology, anchors.DerivedCode} {
		var attempt int
		var retryAt int64
		require.NoError(t, store.DB().QueryRowContext(ctx,
			`SELECT attempt, retry_at FROM derived_work WHERE kind = ? LIMIT 1`, kind,
		).Scan(&attempt, &retryAt))
		require.Zero(t, attempt, "%s ticket must remain parked with attempt=0", kind)
		require.Zero(t, retryAt, "%s ticket must remain parked with retry_at=0", kind)
	}

	// An explicit rzm index with a missing API key does the same work, says once
	// why the embeddings are pending, and picks up edits.
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "b.md"), []byte("# Guide B\n"), 0o600))
	progress := &progressRecorder{}
	explicitOpts := bootOpts
	explicitOpts.AutomaticBootCatchUp = false
	explicitOpts.ProgressBar = progress
	require.NoError(t, runUnifiedCoreForTest(t, ctx, explicitOpts))
	output := strings.Join(progress.lines, "\n")
	require.Equal(t, 1, strings.Count(output, "code and note embeddings are pending"), output)
	notePaths, err = store.CurrentNoteMetadataPaths(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{"notes/a.md", "notes/b.md"}, notePaths)
	hasNotes, err := store.HasDerivedWork(ctx, anchors.DerivedNotes)
	require.NoError(t, err)
	require.True(t, hasNotes, "the embeddings stay owed")
}

func TestAutomaticBootCatchUpKeepsNotesAndOntologyRetryPathsSeparate(t *testing.T) {
	t.Parallel()

	t.Run("ontology_vault_due_notes_leaves_backed_off_ontology_untouched_and_converse", func(t *testing.T) {
		t.Parallel()

		ctx := context.Background()
		root := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o755))
		require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome", "ontology"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "ontology", "schema.graphql"), []byte("type Guide @node(paths: [\"notes/*.md\"]) { title: String }\n"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "alpha.md"), []byte("# Guide Alpha\n\nBody Alpha.\n"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "config.yml"), []byte(`notes:
  includes: ["notes/*.md"]
code:
  enabled: false
noteEmbeddings:
  enabled: true
  provider: test
  model: test
  dimensions: 8
codeEmbeddings:
  enabled: false
`), 0o600))

		definition, err := repoconfig.LoadDefinitionFromPath(root)
		require.NoError(t, err)
		explicitOpts := UnifiedOptions{VaultPath: root, VaultDef: definition, NoteMetadata: testkit.NoteMetadataIndexer(t), SkipConfigPersistence: true}
		require.NoError(t, runUnifiedCoreForTest(t, ctx, explicitOpts))

		store := openTouchParityStore(t, root)
		bootOpts := explicitOpts
		bootOpts.AutomaticBootCatchUp = true

		seedStaleRawNote := func() {
			t.Helper()
			ns, err := noteemb.OpenNotes(ctx, noteemb.File(repoconfig.UnifiedIndexPath(root, "")), noteemb.Options{Access: noteemb.WriteIndex, Dimensions: 8})
			require.NoError(t, err)
			defer func() { require.NoError(t, ns.Close()) }()
			require.NoError(t, ns.UpsertNoteMeta(ctx, embeddings.NoteFileInfo{
				ID:    "notes/alpha.md",
				Path:  "notes/alpha.md",
				Title: "Guide Alpha",
				Mtime: time.Now(),
				Size:  32,
			}))
		}
		hasRawNoteRow := func() bool {
			t.Helper()
			ns, err := noteemb.OpenNotes(ctx, noteemb.File(repoconfig.UnifiedIndexPath(root, "")), noteemb.Options{Access: noteemb.WriteIndex, Dimensions: 8})
			require.NoError(t, err)
			defer func() { require.NoError(t, ns.Close()) }()
			notes, err := ns.ListNotes(ctx)
			require.NoError(t, err)
			for _, n := range notes {
				if n.Path == "notes/alpha.md" {
					return true
				}
			}
			return false
		}
		ontologyEmbedCount := func() int {
			t.Helper()
			var count int
			require.NoError(t, store.DB().QueryRowContext(ctx, `SELECT count(*) FROM ontology_node_embedding_state WHERE note_path = 'notes/alpha.md'`).Scan(&count))
			return count
		}

		// Case 1: due notes ticket + backed-off ontology ticket for notes/alpha.md.
		_, err = store.DB().ExecContext(ctx, `DELETE FROM ontology_node_embedding_state WHERE note_path = 'notes/alpha.md'`)
		require.NoError(t, err)
		seedStaleRawNote()
		require.True(t, hasRawNoteRow())

		work, err := store.MarkDerivedDirty(ctx, []anchors.DerivedScope{
			{Kind: anchors.DerivedNotes, Path: "notes/alpha.md"},
			{Kind: anchors.DerivedOntology, Path: "notes/alpha.md"},
		})
		require.NoError(t, err)
		require.NoError(t, store.ActivateDerivedWork(ctx, work))
		dueAt := time.Now().Add(-time.Second).Truncate(time.Millisecond)
		backedOffAt := time.Now().Add(time.Hour).Truncate(time.Millisecond)
		var notesTicket, ontoTicket anchors.DerivedWork
		for _, w := range work {
			if w.Kind == anchors.DerivedNotes {
				notesTicket = w
			} else if w.Kind == anchors.DerivedOntology {
				ontoTicket = w
			}
		}
		require.NoError(t, store.RetryDerivedWork(ctx, notesTicket, dueAt, false))
		require.NoError(t, store.RetryDerivedWork(ctx, ontoTicket, backedOffAt, true))
		require.NoError(t, store.RetryDerivedWork(ctx, ontoTicket, backedOffAt, true))

		require.NoError(t, runUnifiedCoreForTest(t, ctx, bootOpts))

		hasNotes, err := store.HasDerivedWork(ctx, anchors.DerivedNotes)
		require.NoError(t, err)
		require.False(t, hasNotes, "due notes ticket must be drained by boot catch-up")
		require.False(t, hasRawNoteRow(), "due notes ticket must prune stale raw note state for notes/alpha.md")
		require.Zero(t, ontologyEmbedCount(), "due notes ticket must not rebuild backed-off ontology embedding for notes/alpha.md")

		var gotAttempt int
		var gotRetryAt int64
		require.NoError(t, store.DB().QueryRowContext(ctx,
			`SELECT attempt, retry_at FROM derived_work WHERE kind = ? AND path = 'notes/alpha.md'`,
			anchors.DerivedOntology,
		).Scan(&gotAttempt, &gotRetryAt))
		require.Equal(t, 2, gotAttempt, "backed-off ontology ticket attempt count must remain intact")
		require.Equal(t, backedOffAt.UnixMilli(), gotRetryAt, "backed-off ontology ticket retry_at must remain intact")

		// Once the ontology ticket becomes due, boot catch-up drains and rebuilds it.
		require.NoError(t, store.RetryDerivedWork(ctx, ontoTicket, dueAt, false))
		require.NoError(t, runUnifiedCoreForTest(t, ctx, bootOpts))
		hasOnto, err := store.HasDerivedWork(ctx, anchors.DerivedOntology)
		require.NoError(t, err)
		require.False(t, hasOnto)
		require.Positive(t, ontologyEmbedCount())

		// Case 2 (converse in ontology vault): due ontology ticket + backed-off notes ticket.
		_, err = store.DB().ExecContext(ctx, `DELETE FROM ontology_node_embedding_state WHERE note_path = 'notes/alpha.md'`)
		require.NoError(t, err)
		seedStaleRawNote()
		require.True(t, hasRawNoteRow())

		work2, err := store.MarkDerivedDirty(ctx, []anchors.DerivedScope{
			{Kind: anchors.DerivedNotes, Path: "notes/alpha.md"},
			{Kind: anchors.DerivedOntology, Path: "notes/alpha.md"},
		})
		require.NoError(t, err)
		require.NoError(t, store.ActivateDerivedWork(ctx, work2))
		for _, w := range work2 {
			if w.Kind == anchors.DerivedNotes {
				notesTicket = w
			} else if w.Kind == anchors.DerivedOntology {
				ontoTicket = w
			}
		}
		require.NoError(t, store.RetryDerivedWork(ctx, ontoTicket, dueAt, false))
		require.NoError(t, store.RetryDerivedWork(ctx, notesTicket, backedOffAt, true))
		require.NoError(t, store.RetryDerivedWork(ctx, notesTicket, backedOffAt, true))

		require.NoError(t, runUnifiedCoreForTest(t, ctx, bootOpts))

		hasOnto, err = store.HasDerivedWork(ctx, anchors.DerivedOntology)
		require.NoError(t, err)
		require.False(t, hasOnto, "due ontology ticket must be drained by boot catch-up")
		require.Positive(t, ontologyEmbedCount(), "due ontology ticket must rebuild ontology embedding for notes/alpha.md")
		require.True(t, hasRawNoteRow(), "due ontology ticket must leave backed-off notes surface untouched")

		require.NoError(t, store.DB().QueryRowContext(ctx,
			`SELECT attempt, retry_at FROM derived_work WHERE kind = ? AND path = 'notes/alpha.md'`,
			anchors.DerivedNotes,
		).Scan(&gotAttempt, &gotRetryAt))
		require.Equal(t, 2, gotAttempt, "backed-off notes ticket attempt count must remain intact")
		require.Equal(t, backedOffAt.UnixMilli(), gotRetryAt, "backed-off notes ticket retry_at must remain intact")

		// Once notes ticket becomes due, boot catch-up drains it too.
		require.NoError(t, store.RetryDerivedWork(ctx, notesTicket, dueAt, false))
		require.NoError(t, runUnifiedCoreForTest(t, ctx, bootOpts))
		hasNotes, err = store.HasDerivedWork(ctx, anchors.DerivedNotes)
		require.NoError(t, err)
		require.False(t, hasNotes)
		require.False(t, hasRawNoteRow())
	})

	t.Run("raw_note_vault_due_ontology_leaves_backed_off_notes_untouched", func(t *testing.T) {
		t.Parallel()

		ctx := context.Background()
		root := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o755))
		require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "alpha.md"), []byte("# Guide Alpha\n\nBody Alpha.\n"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "config.yml"), []byte(`notes:
  includes: ["notes/*.md"]
code:
  enabled: false
noteEmbeddings:
  enabled: true
  provider: test
  model: test
  dimensions: 8
codeEmbeddings:
  enabled: false
`), 0o600))

		definition, err := repoconfig.LoadDefinitionFromPath(root)
		require.NoError(t, err)
		explicitOpts := UnifiedOptions{VaultPath: root, VaultDef: definition, NoteMetadata: testkit.NoteMetadataIndexer(t), SkipConfigPersistence: true}
		require.NoError(t, runUnifiedCoreForTest(t, ctx, explicitOpts))

		store := openTouchParityStore(t, root)
		_, err = store.DB().ExecContext(ctx, `DELETE FROM intel_embeddings`)
		require.NoError(t, err)
		_, err = store.DB().ExecContext(ctx, `DELETE FROM emb_chunk_embeddings`)
		require.NoError(t, err)

		work, err := store.MarkDerivedDirty(ctx, []anchors.DerivedScope{
			{Kind: anchors.DerivedNotes, Path: "notes/alpha.md"},
			{Kind: anchors.DerivedOntology, Path: "notes/alpha.md"},
		})
		require.NoError(t, err)
		require.NoError(t, store.ActivateDerivedWork(ctx, work))
		dueAt := time.Now().Add(-time.Second).Truncate(time.Millisecond)
		backedOffAt := time.Now().Add(time.Hour).Truncate(time.Millisecond)
		var notesTicket, ontoTicket anchors.DerivedWork
		for _, w := range work {
			if w.Kind == anchors.DerivedNotes {
				notesTicket = w
			} else if w.Kind == anchors.DerivedOntology {
				ontoTicket = w
			}
		}
		require.NoError(t, store.RetryDerivedWork(ctx, ontoTicket, dueAt, false))
		require.NoError(t, store.RetryDerivedWork(ctx, notesTicket, backedOffAt, true))
		require.NoError(t, store.RetryDerivedWork(ctx, notesTicket, backedOffAt, true))

		bootOpts := explicitOpts
		bootOpts.AutomaticBootCatchUp = true
		require.NoError(t, runUnifiedCoreForTest(t, ctx, bootOpts))

		hasOnto, err := store.HasDerivedWork(ctx, anchors.DerivedOntology)
		require.NoError(t, err)
		require.False(t, hasOnto, "due ontology ticket without schema must acknowledge")

		var rawCount int
		require.NoError(t, store.DB().QueryRowContext(ctx, `SELECT count(*) FROM intel_embeddings`).Scan(&rawCount))
		require.Zero(t, rawCount, "due ontology ticket must not rebuild backed-off raw note embeddings")

		var gotAttempt int
		var gotRetryAt int64
		require.NoError(t, store.DB().QueryRowContext(ctx,
			`SELECT attempt, retry_at FROM derived_work WHERE kind = ? AND path = 'notes/alpha.md'`,
			anchors.DerivedNotes,
		).Scan(&gotAttempt, &gotRetryAt))
		require.Equal(t, 2, gotAttempt)
		require.Equal(t, backedOffAt.UnixMilli(), gotRetryAt)

		// Once notes ticket becomes due, raw note embeddings are rebuilt and ticket drains.
		require.NoError(t, store.RetryDerivedWork(ctx, notesTicket, dueAt, false))
		require.NoError(t, runUnifiedCoreForTest(t, ctx, bootOpts))
		hasNotes, err := store.HasDerivedWork(ctx, anchors.DerivedNotes)
		require.NoError(t, err)
		require.False(t, hasNotes)
		require.NoError(t, store.DB().QueryRowContext(ctx, `SELECT count(*) FROM intel_embeddings`).Scan(&rawCount))
		require.Positive(t, rawCount)
	})
}

func TestBodyOnlyNoteEditSkipsFinalCodeContextRefresh(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "src"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome", "ontology"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "ontology", "schema.graphql"), []byte("type Guide @node(paths: [\"notes/*.md\"]) { title: String }\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "a.md"), []byte("# Guide A\n\nBody A.\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "src", "a.go"), []byte("package fixture\n\nfunc Alpha() int { return 1 }\n"), 0o600))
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

	// Body-only note edit must not trigger sync_code_context_final.
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "a.md"), []byte("# Guide A\n\nBody A edited.\n"), 0o600))
	collector := indexingperf.New()
	require.NoError(t, runUnifiedCoreForTest(t, indexingperf.WithCollector(ctx, collector), opts))
	for _, span := range collector.Snapshot().Spans {
		if span.Name == "sync_code_context_final" {
			require.Zero(t, span.Count, "body-only note edit must not trigger code context refresh")
		}
	}
}

func TestCodeDefDeltaScopesFinalCodeContextRefreshToImpactedCallers(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "src"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "a.md"), []byte("# Guide A\n\nBody A.\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "src", "callee.go"), []byte("package fixture\n\nfunc Target() int { return 1 }\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "src", "caller.go"), []byte("package fixture\n\nfunc UseTarget() int { return Target() }\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "src", "unrelated.go"), []byte("package fixture\n\nfunc Unrelated() int { return 2 }\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "config.yml"), []byte(`notes:
  includes: ["notes/*.md"]
code:
  enabled: true
  goRoots: [src]
noteEmbeddings:
  enabled: false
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
	var callerAnchor, unrelatedAnchor string
	require.NoError(t, store.DB().QueryRowContext(ctx, `SELECT anchor_id FROM intel_code_anchors WHERE path='src/caller.go' AND symbol='UseTarget'`).Scan(&callerAnchor))
	require.NoError(t, store.DB().QueryRowContext(ctx, `SELECT anchor_id FROM intel_code_anchors WHERE path='src/unrelated.go' AND symbol='Unrelated'`).Scan(&unrelatedAnchor))

	// Delete chunks for BOTH caller.go and unrelated.go without touching either file.
	// Editing callee.go with a DefDelta affecting Target() must refresh callee.go + caller.go
	// in sync_code_context_final, and must NOT rescan unrelated.go.
	_, err = store.DB().ExecContext(ctx, `DELETE FROM intel_chunks WHERE owner_id IN (?, ?)`, callerAnchor, unrelatedAnchor)
	require.NoError(t, err)

	require.NoError(t, os.WriteFile(filepath.Join(root, "src", "callee.go"), []byte("package fixture\n\nfunc TargetRenamed() int { return 1 }\n"), 0o600))
	require.NoError(t, runUnifiedCoreForTest(t, ctx, opts))

	callerChunks, err := store.IntelChunksByOwners(ctx, []string{callerAnchor})
	require.NoError(t, err)
	unrelatedChunks, err := store.IntelChunksByOwners(ctx, []string{unrelatedAnchor})
	require.NoError(t, err)
	require.NotEmpty(t, callerChunks, "impacted caller must be refreshed in sync_code_context_final")
	require.Empty(t, unrelatedChunks, "unrelated code file must not be rescanned on scoped DefDelta")
}

func TestOfflineOntologySchemaRemovalConvergesRawNoteEmbeddingsAfterProviderRecovery(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome", "ontology"), 0o755))
	schemaPath := filepath.Join(root, ".rhizome", "ontology", "schema.graphql")
	require.NoError(t, os.WriteFile(schemaPath, []byte("type Guide @node(paths: [\"notes/*.md\"]) { title: String }\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "a.md"), []byte("# Guide A\n\nBody A.\n"), 0o600))

	writeConfig := func(provider, model string) {
		t.Helper()
		require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "config.yml"), []byte(fmt.Sprintf(`notes:
  includes: ["notes/*.md"]
noteEmbeddings:
  enabled: true
  provider: %s
  model: %s
  dimensions: 8
`, provider, model)), 0o600))
	}
	writeConfig("test", "test")

	definition, err := repoconfig.LoadDefinitionFromPath(root)
	require.NoError(t, err)
	opts := UnifiedOptions{
		VaultPath:             root,
		VaultDef:              definition,
		NoteMetadata:          testkit.NoteMetadataIndexer(t),
		SkipConfigPersistence: true,
	}
	require.NoError(t, runUnifiedCoreForTest(t, ctx, opts))

	// While ontology schema is active, raw note embeddings (doc_section) are kept empty.
	store := openTouchParityStore(t, root)
	var rawCount int
	require.NoError(t, store.DB().QueryRowContext(ctx, `SELECT count(*) FROM intel_embeddings e JOIN intel_chunks c ON c.chunk_id = e.chunk_id WHERE c.owner_type = 'doc_section'`).Scan(&rawCount))
	require.Zero(t, rawCount)

	// Remove the ontology schema offline and run automatic boot catch-up while
	// the embedding provider is unavailable. Both DerivedOntology and DerivedNotes
	// must be marked global so raw note embeddings converge once the provider returns.
	require.NoError(t, os.Remove(schemaPath))
	writeConfig("openai", "text-embedding-3-small")
	isolatedEnv := vaultconfig.Env{
		HomeDir:   t.TempDir(),
		ConfigDir: t.TempDir(),
		LookupEnv: func(string) (string, bool) { return "", false },
	}
	unavailCtx := vaultconfig.WithEnv(ctx, isolatedEnv)
	bootOpts := opts
	bootOpts.AutomaticBootCatchUp = true
	require.NoError(t, runUnifiedCoreForTest(t, unavailCtx, bootOpts))

	hasNotes, err := store.HasDerivedWork(ctx, anchors.DerivedNotes)
	require.NoError(t, err)
	require.True(t, hasNotes, "offline schema removal must leave a pending DerivedNotes ticket when provider is unavailable")

	// Provider returns: an unchanged boot catch-up must converge raw note embeddings.
	writeConfig("test", "test")
	require.NoError(t, runUnifiedCoreForTest(t, ctx, bootOpts))

	hasNotes, err = store.HasDerivedWork(ctx, anchors.DerivedNotes)
	require.NoError(t, err)
	require.False(t, hasNotes)
	hasOnto, err := store.HasDerivedWork(ctx, anchors.DerivedOntology)
	require.NoError(t, err)
	require.False(t, hasOnto)
	require.NoError(t, store.DB().QueryRowContext(ctx, `SELECT count(*) FROM intel_embeddings e JOIN intel_chunks c ON c.chunk_id = e.chunk_id WHERE c.owner_type = 'doc_section'`).Scan(&rawCount))
	require.Positive(t, rawCount, "raw note embeddings must converge after offline ontology schema removal")
}
