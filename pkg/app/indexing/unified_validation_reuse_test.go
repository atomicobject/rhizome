package indexing

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/app/validationrun"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/indexstore"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

func TestRunUnifiedCoreReusesMatchingValidationSnapshot(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		abs := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(abs), 0o755))
		require.NoError(t, os.WriteFile(abs, []byte(content), 0o600))
	}
	write(".rhizome/config.yml", "notes:\n  includes: ['notes/*.md']\nnoteEmbeddings: {enabled: false}\ncodeEmbeddings: {enabled: false}\nvalidation:\n  brokenLinks:\n    placeholders: strict\n")
	write(".rhizome/ontology/schema.graphql", "type Doc @node(paths: [\"notes/*.md\"]) { title: String }\n")
	write("notes/one.md", "---\ntitle: One\n---\n# One\n\nBody.\n")

	run := func() int64 {
		t.Helper()
		def, err := repoconfig.LoadDefinitionFromPath(root)
		require.NoError(t, err)
		collector := indexingperf.New()
		require.NoError(t, runUnifiedCoreForTest(t, indexingperf.WithCollector(ctx, collector), UnifiedOptions{
			VaultPath: root, VaultDef: def, NoteMetadata: testkit.NoteMetadataIndexer(t), SkipConfigPersistence: true,
		}))
		var spans int64
		for _, span := range collector.Snapshot().Spans {
			if span.Name == "validation_snapshot" {
				spans += span.Count
			}
		}
		return spans
	}
	readState := func() semdb.ValidationStateSnapshot {
		t.Helper()
		store, closeStore, err := indexstore.Open(root, indexstore.Options{Access: indexstore.ReadOnly, RequireEnabled: false})
		require.NoError(t, err)
		defer closeStore()
		read, err := store.GetValidationStateSnapshot(ctx)
		require.NoError(t, err)
		return read
	}

	// First run publishes generation 1.
	require.Equal(t, int64(1), run())
	first := readState()
	require.True(t, first.HasSnapshot)
	require.Equal(t, int64(1), first.State.Generation)
	require.Equal(t, int64(1), first.State.PublishedGeneration)
	require.Equal(t, semdb.ValidationStatusOK, first.State.Status)

	// Unchanged restart reuses the published snapshot without running the suite.
	require.Zero(t, run(), "unchanged catch-up must reuse the matching complete snapshot")
	reused := readState()
	require.Equal(t, int64(1), reused.State.Generation)
	require.Equal(t, int64(1), reused.State.PublishedGeneration)
	require.Equal(t, semdb.ValidationStatusOK, reused.State.Status)
	require.Empty(t, reused.Snapshot.StaleReason)

	// Note content change forces validation rerun and publishes generation 2.
	write("notes/one.md", "---\ntitle: One\n---\n# One\n\nUpdated body.\n")
	require.Equal(t, int64(1), run())
	afterNote := readState()
	require.Equal(t, int64(2), afterNote.State.PublishedGeneration)

	// Validation config change forces validation rerun and publishes generation 3.
	write(".rhizome/config.yml", "notes:\n  includes: ['notes/*.md']\nnoteEmbeddings: {enabled: false}\ncodeEmbeddings: {enabled: false}\nvalidation:\n  default:\n    add: [link-hygiene]\n  brokenLinks:\n    placeholders: strict\n")
	require.Equal(t, int64(1), run())
	afterConfig := readState()
	require.Equal(t, int64(3), afterConfig.State.PublishedGeneration)
}

func TestRunUnifiedCoreInvalidSchemaAgreesWithLiveFingerprint(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		abs := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(abs), 0o755))
		require.NoError(t, os.WriteFile(abs, []byte(content), 0o600))
	}
	write(".rhizome/config.yml", "notes:\n  includes: ['notes/*.md']\ncode: {enabled: true}\nnoteEmbeddings: {enabled: false}\ncodeEmbeddings: {enabled: false}\nvalidation:\n  brokenLinks:\n    placeholders: strict\n")
	write(".rhizome/ontology/schema.graphql", "type Broken { missing_brace\n")
	write("notes/one.md", "# One\n")

	def, err := repoconfig.LoadDefinitionFromPath(root)
	require.NoError(t, err)
	meta := testkit.NoteMetadataIndexer(t)

	run := func() int64 {
		t.Helper()
		collector := indexingperf.New()
		require.NoError(t, runUnifiedCoreForTest(t, indexingperf.WithCollector(ctx, collector), UnifiedOptions{
			VaultPath: root, VaultDef: def, NoteMetadata: meta, SkipConfigPersistence: true,
		}))
		var spans int64
		for _, span := range collector.Snapshot().Spans {
			if span.Name == "validation_snapshot" {
				spans += span.Count
			}
		}
		return spans
	}

	require.Equal(t, int64(1), run())

	// Store-only fingerprint (RefreshCoordinator path) must compute the exact same
	// ConfigIdentity, SchemaIdentity, and InputRevision as RunUnifiedCore even with
	// an invalid ontology schema (ErrorCount > 0 still prevents reuse as expected).
	store, closeStore, err := indexstore.Open(root, indexstore.Options{Access: indexstore.ReadOnly, RequireEnabled: false})
	require.NoError(t, err)
	defer closeStore()
	read, err := store.GetValidationStateSnapshot(ctx)
	require.NoError(t, err)
	require.True(t, read.HasSnapshot)
	liveFP, err := validationrun.ComputeInputFingerprint(ctx, validationrun.InputFingerprintOptions{
		VaultDef:     def,
		Store:        store,
		NoteMetadata: meta,
	})
	require.NoError(t, err)
	require.Equal(t, read.Snapshot.ConfigIdentity, liveFP.Digest,
		"RunUnifiedCore and RefreshCoordinator must compute the same digest even with an invalid ontology schema")
	require.Equal(t, read.Snapshot.SchemaIdentity, liveFP.SchemaIdentity)
	require.Equal(t, read.Snapshot.InputRevision, liveFP.InputRevision)
}

func TestAutomaticBootCatchUpLeavesValidationToServe(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	write := func(rel, content string) {
		t.Helper()
		abs := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(abs), 0o755))
		require.NoError(t, os.WriteFile(abs, []byte(content), 0o600))
	}
	write(".rhizome/config.yml", "notes:\n  includes: ['notes/*.md']\nnoteEmbeddings: {enabled: false}\ncodeEmbeddings: {enabled: false}\n")
	write("notes/one.md", "# One\n\nBody.\n")
	def, err := repoconfig.LoadDefinitionFromPath(root)
	require.NoError(t, err)

	collector := indexingperf.New()
	require.NoError(t, runUnifiedCoreForTest(t, indexingperf.WithCollector(ctx, collector), UnifiedOptions{
		VaultPath: root, VaultDef: def, NoteMetadata: testkit.NoteMetadataIndexer(t),
		SkipConfigPersistence: true, AutomaticBootCatchUp: true,
	}))
	for _, span := range collector.Snapshot().Spans {
		require.NotEqual(t, "validation_snapshot", span.Name, "automatic boot catch-up must leave validation to serve readiness")
	}
	store, closeStore, err := indexstore.Open(root, indexstore.Options{Access: indexstore.ReadOnly, RequireEnabled: false})
	require.NoError(t, err)
	defer closeStore()
	read, err := store.GetValidationStateSnapshot(ctx)
	require.NoError(t, err)
	require.False(t, read.HasSnapshot)
}
