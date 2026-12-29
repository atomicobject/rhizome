package validationrun

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	"github.com/atomicobject/rhizome/pkg/diagnostics"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/testutil/sqlitefixture"
	"github.com/atomicobject/rhizome/pkg/validate"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// indexedValidationSnapshot prepares the shared runtime the way the indexing
// pipeline does and returns the snapshot it would publish.
func indexedValidationSnapshot(t *testing.T, files map[string]string) (semdb.ValidationSnapshot, error) {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, writeFixtureFiles(root, files))
	store := openTestStore(t, root)
	vaultDef := obsidian.VaultDefinition{Path: root, Links: obsidian.LinkTypeBoth}
	_, err := testkit.NoteMetadataIndexer(t).EnsureIndexed(context.Background(), vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)
	runtime, err := ontologytest.Publish(context.Background(), testkit.NoteMetadataIndexer(t), vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)
	snapshot, durationMs, err := IndexValidationSnapshot(context.Background(), testkit.NoteMetadataIndexer(t), vaultDef, runtime, nil, 500, nil)
	require.GreaterOrEqual(t, durationMs, int64(0))
	return snapshot, err
}

func snapshotOutcomes(snapshot semdb.ValidationSnapshot) []string {
	outcomes := make([]string, 0, len(snapshot.Checks))
	for _, check := range snapshot.Checks {
		outcomes = append(outcomes, check.Check+":"+check.Outcome)
	}
	return outcomes
}

func TestIndexValidationSnapshotReportsBrokenLinksWithoutOntologySchema(t *testing.T) {
	snapshot, err := indexedValidationSnapshot(t, map[string]string{
		"hello.md": "# Hello\n\nSee [[Does Not Exist]].\n",
	})
	require.NoError(t, err)

	require.Equal(t, []string{validate.CheckOntology, validate.CheckIdentifiers, validate.CheckBrokenLinks}, snapshot.SelectedChecks)
	require.Equal(t, semdb.ValidationCompletionComplete, snapshot.Completion)
	require.Equal(t, []string{
		validate.CheckOntology + ":" + semdb.ValidationCheckOutcomeNotApplicable,
		validate.CheckIdentifiers + ":" + semdb.ValidationCheckOutcomeNotApplicable,
		validate.CheckBrokenLinks + ":" + semdb.ValidationCheckOutcomeCompleted,
	}, snapshotOutcomes(snapshot))
	require.Equal(t, 1, snapshot.AffectedNoteCount)
	require.Len(t, snapshot.Diagnostics, 1)
	assert.Contains(t, snapshot.Diagnostics[0].Target, "Does Not Exist")
	assert.Equal(t, []string{"hello.md"}, snapshot.Diagnostics[0].AffectedNotePaths)
}

func TestIndexValidationSnapshotRunsConfiguredDefaultSuite(t *testing.T) {
	snapshot, err := indexedValidationSnapshot(t, map[string]string{
		".rhizome/config.yml": "validation:\n  default:\n    add: [link-hygiene]\n    skip: [broken-links]\n",
		"hello.md":            "# Hello\n\n[[target.md]] and [[Does Not Exist]]\n",
		"target.md":           "# Target\n",
	})
	require.NoError(t, err)

	assert.Equal(t, []string{validate.CheckOntology, validate.CheckIdentifiers, validate.CheckLinkHygiene}, snapshot.SelectedChecks)
	require.Len(t, snapshot.Diagnostics, 1, "the skipped broken-links check must not report")
	assert.Equal(t, validate.CheckLinkHygiene, snapshot.Diagnostics[0].Check)
	assert.Equal(t, "wikilink_target_has_md_extension", snapshot.Diagnostics[0].Code)
}

func TestIndexValidationSnapshotUnknownLocalConfigFieldDoesNotBlockIndexing(t *testing.T) {
	snapshot, err := indexedValidationSnapshot(t, map[string]string{
		".rhizome/config.yml": "validation:\n  unknown: true\n",
		"hello.md":            "# Hello\n\nSee [[Does Not Exist]].\n",
	})
	require.NoError(t, err)

	assert.Equal(t, []string{validate.CheckOntology, validate.CheckIdentifiers, validate.CheckBrokenLinks}, snapshot.SelectedChecks)
	assert.Equal(t, semdb.ValidationCompletionComplete, snapshot.Completion)
	require.Len(t, snapshot.Diagnostics, 1)
	assert.Contains(t, snapshot.Diagnostics[0].Target, "Does Not Exist")
}

// A bad configured suite is an error, never a silent fallback to the built-in
// default. Durable error retention belongs to the refresh coordinator.
func TestIndexValidationSnapshotRejectsInvalidConfigWithoutDefaultFallback(t *testing.T) {
	for _, tt := range []struct{ name, config, err string }{
		{"malformed local config", "validation: invalid\n", "cannot unmarshal"},
		{"invalid suite composition", "validation:\n  all:\n    add: [unknown-check]\n", "unknown check"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			snapshot, err := indexedValidationSnapshot(t, map[string]string{
				".rhizome/config.yml": tt.config,
				"hello.md":            "# Hello\n\nSee [[Does Not Exist]].\n",
			})
			require.ErrorContains(t, err, tt.err)
			require.Empty(t, snapshot.SelectedChecks)
			require.Empty(t, snapshot.Checks)
			require.Empty(t, snapshot.Diagnostics)
		})
	}
}

func TestIndexValidationSnapshotUsesPreparedRuntimeError(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, writeFixtureFiles(root, map[string]string{
		".rhizome/config.yml": "validation:\n  default:\n    skip: [broken-links]\n",
		"hello.md":            "# Hello\n",
	}))
	vaultDef := obsidian.VaultDefinition{Path: root, Links: obsidian.LinkTypeBoth}

	require.NoError(t, writeFixtureFiles(root, map[string]string{".rhizome/ontology/schema.graphql": "type Note @node { title: String }"}))
	snapshot, durationMs, err := IndexValidationSnapshot(context.Background(), testkit.NoteMetadataIndexer(t), vaultDef, nil, errors.New("prepared runtime failed"), 500, nil)
	require.NoError(t, err)
	require.GreaterOrEqual(t, durationMs, int64(0))

	assert.Equal(t, []string{validate.CheckOntology, validate.CheckIdentifiers}, snapshot.SelectedChecks)
	require.Zero(t, snapshot.ErrorCount)
	require.Equal(t, semdb.ValidationCompletionIncomplete, snapshot.Completion)
	require.Len(t, snapshot.Checks, 2)
	for _, check := range snapshot.Checks {
		assert.Equal(t, semdb.ValidationCheckOutcomeBlocked, check.Outcome, check.Check)
		assert.Empty(t, check.Error)
	}
}

func TestConfiguredDefaultValidationChecksLoadsOnlySelectedVaultRoot(t *testing.T) {
	vaultRoot := t.TempDir()
	require.NoError(t, writeFixtureFiles(vaultRoot, map[string]string{
		".rhizome/config.yml": "validation:\n  default:\n    skip: [broken-links]\n",
	}))
	unrelatedRoot := t.TempDir()
	require.NoError(t, writeFixtureFiles(unrelatedRoot, map[string]string{
		".rhizome/config.yml": "validation:\n  unknown: true\n",
	}))
	t.Chdir(unrelatedRoot)

	prepared, err := Prepare(obsidian.VaultDefinition{Path: vaultRoot}, testkit.NoteMetadataIndexer(t), nil, 500, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{validate.CheckOntology, validate.CheckIdentifiers}, prepared.Request.selection.Checks)
}

func TestValidationSuiteConfigFromLocalPreservesSelectionSemantics(t *testing.T) {
	local := repoconfig.LocalValidationConfig{
		Default: repoconfig.LocalValidationSuiteConfig{
			Add:  []string{"link-hygiene"},
			Skip: []string{"broken-links"},
		},
		All: repoconfig.LocalValidationSuiteConfig{
			Skip: []string{"aliases"},
		},
	}

	selection, err := validate.ResolveSelection(nil, SuiteConfigFromLocal(local))
	require.NoError(t, err)
	assert.Equal(t, []string{validate.CheckOntology, validate.CheckIdentifiers, validate.CheckLinkHygiene}, selection.Checks)
}

func writeFixtureFiles(root string, files map[string]string) error {
	for rel, content := range files {
		abs := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(abs, []byte(content), 0o644); err != nil {
			return err
		}
	}
	return nil
}
func openTestStore(t testing.TB, root string) *semdb.Store {
	t.Helper()
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	return store
}

func TestIndexValidationSnapshotWithFingerprintReusesPreparedAndPreFingerprint(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	require.NoError(t, writeFixtureFiles(root, map[string]string{
		"hello.md": "# Hello\n\nSee [[Does Not Exist]].\n",
	}))
	store := openTestStore(t, root)
	vaultDef := obsidian.VaultDefinition{Path: root, Links: obsidian.LinkTypeBoth}
	meta := testkit.NoteMetadataIndexer(t)
	_, err := meta.EnsureIndexed(ctx, vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)
	runtime, err := ontologytest.Publish(ctx, meta, vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)

	prepared, err := Prepare(vaultDef, meta, nil, 500, nil)
	require.NoError(t, err)
	preFP, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{
		VaultDef:     prepared.RunContext.VaultDef,
		Store:        store,
		Runtime:      runtime,
		NoteMetadata: meta,
		Prepared:     &prepared,
	})
	require.NoError(t, err)

	collector := indexingperf.New()
	perfCtx := indexingperf.WithCollector(ctx, collector)
	reusedSnapshot, _, err := IndexValidationSnapshotWithFingerprint(perfCtx, meta, vaultDef, runtime, nil, 500, nil, &prepared, &preFP)
	require.NoError(t, err)

	directSnapshot, _, err := IndexValidationSnapshot(ctx, meta, vaultDef, runtime, nil, 500, nil)
	require.NoError(t, err)

	require.Equal(t, directSnapshot.ConfigIdentity, reusedSnapshot.ConfigIdentity)
	require.Equal(t, directSnapshot.SchemaIdentity, reusedSnapshot.SchemaIdentity)
	require.Equal(t, directSnapshot.InputRevision, reusedSnapshot.InputRevision)
	require.Equal(t, directSnapshot.SelectedChecks, reusedSnapshot.SelectedChecks)
	require.Equal(t, directSnapshot.Diagnostics, reusedSnapshot.Diagnostics)

	// Reusing preFP skips the pre-run ComputeInputFingerprint call, so only the post-run
	// fingerprint latency is observed inside IndexValidationSnapshotWithFingerprint.
	var fpCount int64
	for _, lat := range collector.Snapshot().Latencies {
		if lat.Name == string(indexingperf.ValidationSnapshotFingerprint) {
			fpCount = lat.Count
		}
	}
	require.Equal(t, int64(1), fpCount)
}

func TestIndexValidationSnapshotEmitsDiagnosticsOnDriftAndError(t *testing.T) {
	t.Run("fingerprint drift records sanitized stage, drift fields, and check durations", func(t *testing.T) {
		root := t.TempDir()
		require.NoError(t, writeFixtureFiles(root, map[string]string{
			"hello.md": "# Hello\n\nSee [[Does Not Exist]].\n",
		}))
		recorder, err := diagnostics.Open(root, diagnostics.Options{Stderr: io.Discard})
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, recorder.Close()) })
		ctx := diagnostics.WithRecorder(t.Context(), recorder)

		store := openTestStore(t, root)
		vaultDef := obsidian.VaultDefinition{Path: root, Links: obsidian.LinkTypeBoth}
		meta := testkit.NoteMetadataIndexer(t)
		_, err = meta.EnsureIndexed(ctx, vaultDef, &obsidian.Note{}, store)
		require.NoError(t, err)
		runtime, err := ontologytest.Publish(ctx, meta, vaultDef, &obsidian.Note{}, store)
		require.NoError(t, err)

		prepared, err := Prepare(vaultDef, meta, nil, 500, nil)
		require.NoError(t, err)
		stalePreFP, err := ComputeInputFingerprint(ctx, InputFingerprintOptions{
			VaultDef:     prepared.RunContext.VaultDef,
			Store:        store,
			Runtime:      runtime,
			NoteMetadata: meta,
			Prepared:     &prepared,
		})
		require.NoError(t, err)
		stalePreFP.InternalFilesDigest = "sha256:stale"
		stalePreFP.Digest = "sha256:stale-combined"

		_, _, err = IndexValidationSnapshotWithFingerprint(ctx, meta, vaultDef, runtime, nil, 500, nil, &prepared, &stalePreFP)
		require.ErrorIs(t, err, ErrValidationInputsChanged)

		events, readErr := diagnostics.ReadEvents(root, diagnostics.Filter{Subsystem: "validation", Limit: 20})
		require.NoError(t, readErr)
		require.Len(t, events.Events, 1)
		ev := events.Events[0]
		require.Equal(t, "validation_snapshot.failed", ev.Name)
		require.Equal(t, "fingerprint_drift", ev.Attributes["stage"])
		require.Equal(t, "inputs_changed", ev.Attributes["reason_code"])
		require.Equal(t, "internal", ev.Attributes["drift_fields"])
		require.Contains(t, ev.Attributes["check_durations_ms"], validate.CheckBrokenLinks+":")
	})

	t.Run("prepare error emits diagnostic event", func(t *testing.T) {
		root := t.TempDir()
		require.NoError(t, writeFixtureFiles(root, map[string]string{
			".rhizome/config.yml": "validation: invalid\n",
			"hello.md":            "# Hello\n",
		}))
		recorder, err := diagnostics.Open(root, diagnostics.Options{Stderr: io.Discard})
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, recorder.Close()) })
		ctx := diagnostics.WithRecorder(t.Context(), recorder)

		vaultDef := obsidian.VaultDefinition{Path: root, Links: obsidian.LinkTypeBoth}
		_, _, err = IndexValidationSnapshot(ctx, testkit.NoteMetadataIndexer(t), vaultDef, nil, nil, 500, nil)
		require.Error(t, err)

		events, readErr := diagnostics.ReadEvents(root, diagnostics.Filter{Subsystem: "validation", Limit: 20})
		require.NoError(t, readErr)
		require.Len(t, events.Events, 1)
		ev := events.Events[0]
		require.Equal(t, "validation_snapshot.failed", ev.Name)
		require.Equal(t, "prepare", ev.Attributes["stage"])
		require.NotEmpty(t, ev.Attributes["reason_code"])
	})
}
