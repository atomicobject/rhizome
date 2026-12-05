package validationproduct

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/app/validationrun"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/validate"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

func setupFreshnessFixture(t *testing.T) (string, obsidian.VaultDefinition, *semdb.Store, func() obsidian.VaultDefinition) {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome", "ontology"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o755))
	require.NoError(t, repoconfig.SaveLocalConfig(root, repoconfig.LocalConfig{
		Notes: repoconfig.LocalVaultConfig{Includes: []string{"notes/*.md"}, Links: obsidian.LinkTypeBoth},
		Validation: repoconfig.LocalValidationConfig{
			BrokenLinks: repoconfig.LocalBrokenLinksConfig{Placeholders: repoconfig.PlaceholderLinksStrict},
		},
	}))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "ontology", "schema.graphql"), []byte("type Doc @node(paths: [\"notes/*.md\"]) { title: String }\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "one.md"), []byte("---\ntitle: One\n---\n# One\n\nBody.\n"), 0o644))

	loadDef := func() obsidian.VaultDefinition {
		def, err := repoconfig.LoadDefinitionFromPath(root)
		require.NoError(t, err)
		return def
	}
	vaultDef := loadDef()
	store, err := semdb.Open(repoconfig.UnifiedIndexPath(root, ""))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	return root, vaultDef, store, loadDef
}

func TestRefreshIfStaleRerunsOnEveryInputClassAndSkipsUnchanged(t *testing.T) {
	ctx := t.Context()

	t.Run("build version change forces rerun", func(t *testing.T) {
		_, vaultDef, store, _ := setupFreshnessFixture(t)
		metadata := testProjectionNoteMetadata(t)
		var runs atomic.Int32
		newCoord := func(buildVersion string) *RefreshCoordinator {
			return NewRefreshCoordinator(RefreshCoordinatorOptions{
				Store:        store,
				VaultDef:     vaultDef,
				NoteMetadata: metadata,
				MaxIssues:    100,
				BuildVersion: buildVersion,
				Run: func(ctx context.Context) (AuthoritativeRun, error) {
					runs.Add(1)
					return RunLive(ctx, metadata, vaultDef, 100, nil)
				},
			})
		}

		c1 := newCoord("build-v1")
		ran, err := c1.RefreshIfStale(ctx)
		require.NoError(t, err)
		require.True(t, ran)
		require.Equal(t, int32(1), runs.Load())

		// Same build version reuses the snapshot.
		ran, err = c1.RefreshIfStale(ctx)
		require.NoError(t, err)
		require.False(t, ran)
		require.Equal(t, int32(1), runs.Load())

		// New build version forces a rerun.
		c2 := newCoord("build-v2")
		ran, err = c2.RefreshIfStale(ctx)
		require.NoError(t, err)
		require.True(t, ran)
		require.Equal(t, int32(2), runs.Load())
	})

	t.Run("effective checks and validation config change forces rerun", func(t *testing.T) {
		root, _, store, loadDef := setupFreshnessFixture(t)
		metadata := testProjectionNoteMetadata(t)
		var runs atomic.Int32
		coord := NewRefreshCoordinator(RefreshCoordinatorOptions{
			Store:        store,
			VaultDefFunc: loadDef,
			NoteMetadata: metadata,
			MaxIssues:    100,
			Run: func(ctx context.Context) (AuthoritativeRun, error) {
				runs.Add(1)
				return RunLive(ctx, metadata, loadDef(), 100, nil)
			},
		})

		ran, err := coord.RefreshIfStale(ctx)
		require.NoError(t, err)
		require.True(t, ran)
		require.Equal(t, int32(1), runs.Load())

		ran, err = coord.RefreshIfStale(ctx)
		require.NoError(t, err)
		require.False(t, ran)
		require.Equal(t, int32(1), runs.Load())

		// Change validation config to add link-hygiene.
		require.NoError(t, repoconfig.SaveLocalConfig(root, repoconfig.LocalConfig{
			Notes: repoconfig.LocalVaultConfig{Includes: []string{"notes/*.md"}, Links: obsidian.LinkTypeBoth},
			Validation: repoconfig.LocalValidationConfig{
				Default:     repoconfig.LocalValidationSuiteConfig{Add: []string{"link-hygiene"}},
				BrokenLinks: repoconfig.LocalBrokenLinksConfig{Placeholders: repoconfig.PlaceholderLinksStrict},
			},
		}))
		ran, err = coord.RefreshIfStale(ctx)
		require.NoError(t, err)
		require.True(t, ran)
		require.Equal(t, int32(2), runs.Load())
	})

	t.Run("schema identity change forces rerun", func(t *testing.T) {
		root, vaultDef, store, _ := setupFreshnessFixture(t)
		metadata := testProjectionNoteMetadata(t)
		var runs atomic.Int32
		coord := NewRefreshCoordinator(RefreshCoordinatorOptions{
			Store:        store,
			VaultDef:     vaultDef,
			NoteMetadata: metadata,
			MaxIssues:    100,
			Run: func(ctx context.Context) (AuthoritativeRun, error) {
				runs.Add(1)
				return RunLive(ctx, metadata, vaultDef, 100, nil)
			},
		})

		ran, err := coord.RefreshIfStale(ctx)
		require.NoError(t, err)
		require.True(t, ran)
		require.Equal(t, int32(1), runs.Load())

		// Modify ontology schema on disk.
		require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "ontology", "schema.graphql"), []byte("type Doc @node(paths: [\"notes/*.md\"]) { title: String\n  summary: String }\n"), 0o644))
		ran, err = coord.RefreshIfStale(ctx)
		require.NoError(t, err)
		require.True(t, ran)
		require.Equal(t, int32(2), runs.Load())
	})

	t.Run("note content state change forces rerun", func(t *testing.T) {
		root, vaultDef, store, _ := setupFreshnessFixture(t)
		metadata := testProjectionNoteMetadata(t)
		var runs atomic.Int32
		coord := NewRefreshCoordinator(RefreshCoordinatorOptions{
			Store:        store,
			VaultDef:     vaultDef,
			NoteMetadata: metadata,
			MaxIssues:    100,
			Run: func(ctx context.Context) (AuthoritativeRun, error) {
				runs.Add(1)
				return RunLive(ctx, metadata, vaultDef, 100, nil)
			},
		})

		ran, err := coord.RefreshIfStale(ctx)
		require.NoError(t, err)
		require.True(t, ran)
		require.Equal(t, int32(1), runs.Load())

		// Edit note and update note metadata index (as boot catch-up / watcher reconcile does).
		require.NoError(t, os.WriteFile(filepath.Join(root, "notes", "one.md"), []byte("---\ntitle: One\n---\n# One\n\nChanged body.\n"), 0o644))
		_, err = metadata.EnsureIndexed(ctx, vaultDef, &obsidian.Note{}, store)
		require.NoError(t, err)

		ran, err = coord.RefreshIfStale(ctx)
		require.NoError(t, err)
		require.True(t, ran)
		require.Equal(t, int32(2), runs.Load())
	})

	t.Run("code index revision change forces rerun", func(t *testing.T) {
		_, vaultDef, store, _ := setupFreshnessFixture(t)
		metadata := testProjectionNoteMetadata(t)
		var runs atomic.Int32
		coord := NewRefreshCoordinator(RefreshCoordinatorOptions{
			Store:        store,
			VaultDef:     vaultDef,
			NoteMetadata: metadata,
			MaxIssues:    100,
			Run: func(ctx context.Context) (AuthoritativeRun, error) {
				runs.Add(1)
				return RunLive(ctx, metadata, vaultDef, 100, nil)
			},
		})

		ran, err := coord.RefreshIfStale(ctx)
		require.NoError(t, err)
		require.True(t, ran)
		require.Equal(t, int32(1), runs.Load())

		// Update persisted code index state.
		_, err = store.DB().ExecContext(ctx, `
			INSERT INTO files(path, lang, hash, indexer_version, parse_status, mtime)
			VALUES ('pkg/example.go', 'go', 'code-hash-1', 'v1', 'ok', 100)
		`)
		require.NoError(t, err)

		ran, err = coord.RefreshIfStale(ctx)
		require.NoError(t, err)
		require.True(t, ran)
		require.Equal(t, int32(2), runs.Load())
	})

	t.Run("internal files validation reads change forces rerun", func(t *testing.T) {
		root, vaultDef, store, _ := setupFreshnessFixture(t)
		metadata := testProjectionNoteMetadata(t)
		var runs atomic.Int32
		coord := NewRefreshCoordinator(RefreshCoordinatorOptions{
			Store:        store,
			VaultDef:     vaultDef,
			NoteMetadata: metadata,
			MaxIssues:    100,
			Run: func(ctx context.Context) (AuthoritativeRun, error) {
				runs.Add(1)
				return RunLive(ctx, metadata, vaultDef, 100, nil)
			},
		})

		ran, err := coord.RefreshIfStale(ctx)
		require.NoError(t, err)
		require.True(t, ran)
		require.Equal(t, int32(1), runs.Load())

		// Modify .rhizome/ignore (classified internal file).
		require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "ignore"), []byte("scratch/\n"), 0o644))
		ran, err = coord.RefreshIfStale(ctx)
		require.NoError(t, err)
		require.True(t, ran)
		require.Equal(t, int32(2), runs.Load())

		// Add a query recipe under .rhizome/query-recipes (classified internal file).
		require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome", "query-recipes"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "query-recipes", "list.yaml"), []byte("apiVersion: rhizome.query-recipe.v1\nid: list\n"), 0o644))
		ran, err = coord.RefreshIfStale(ctx)
		require.NoError(t, err)
		require.True(t, ran)
		require.Equal(t, int32(3), runs.Load())
	})
}

func TestIndexedSnapshotReusedByLiveRefreshCoordinator(t *testing.T) {
	ctx := t.Context()
	root, vaultDef, store, _ := setupFreshnessFixture(t)
	metadata := testProjectionNoteMetadata(t)

	// Simulate boot catch-up publishing via validationrun.IndexValidationSnapshot.
	proj, err := RefreshValidationProjection(ctx, ValidationProjectionRequest{
		VaultPath: root, VaultDef: vaultDef, NoteMetadata: metadata,
	})
	require.NoError(t, err)
	snapshot, _, err := validationrun.IndexValidationSnapshot(ctx, metadata, vaultDef, proj.Runtime, nil, 500, nil)
	require.NoError(t, err)
	require.NoError(t, proj.Close())

	gen, err := store.SetValidationRunning(ctx)
	require.NoError(t, err)
	snapshot.Generation = gen
	published, err := store.PublishValidationSnapshot(ctx, snapshot)
	require.NoError(t, err)
	require.True(t, published)

	// Live RefreshCoordinator must compute the exact same ConfigIdentity and skip.
	var runs atomic.Int32
	coord := NewRefreshCoordinator(RefreshCoordinatorOptions{
		Store:        store,
		VaultDef:     vaultDef,
		NoteMetadata: metadata,
		MaxIssues:    500,
		Run: func(ctx context.Context) (AuthoritativeRun, error) {
			runs.Add(1)
			return RunLive(ctx, metadata, vaultDef, 500, nil)
		},
	})
	ran, err := coord.RefreshIfStale(ctx)
	require.NoError(t, err)
	require.False(t, ran, "live refresh must reuse snapshot published by IndexValidationSnapshot")
	require.Zero(t, runs.Load())

	// Manual Refresh must ALWAYS run even when the snapshot is current.
	require.NoError(t, coord.Refresh(ctx))
	require.Equal(t, int32(1), runs.Load(), "manual Refresh must always run the suite")
}

func TestRefreshIfStaleCoalescesConcurrentStaleCalls(t *testing.T) {
	ctx := t.Context()
	_, vaultDef, store, _ := setupFreshnessFixture(t)
	metadata := testProjectionNoteMetadata(t)

	started := make(chan struct{})
	release := make(chan struct{})
	var runs atomic.Int32
	coord := NewRefreshCoordinator(RefreshCoordinatorOptions{
		Store:        store,
		VaultDef:     vaultDef,
		NoteMetadata: metadata,
		MaxIssues:    100,
		Run: func(ctx context.Context) (AuthoritativeRun, error) {
			if runs.Add(1) == 1 {
				close(started)
				<-release
			}
			return RunLive(ctx, metadata, vaultDef, 100, nil)
		},
	})

	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, errs[0] = coord.RefreshIfStale(ctx)
	}()
	<-started
	go func() {
		defer wg.Done()
		_, errs[1] = coord.RefreshIfStale(ctx)
	}()
	// Give the second caller time to join the in-flight run before releasing.
	time.Sleep(40 * time.Millisecond)
	close(release)
	wg.Wait()

	require.NoError(t, errs[0])
	require.NoError(t, errs[1])
	require.Equal(t, int32(1), runs.Load(), "two concurrent stale startup signals must coalesce into one suite run")

	// Two more signals while current execute zero suite runs.
	ranA, errA := coord.RefreshIfStale(ctx)
	ranB, errB := coord.RefreshIfStale(ctx)
	require.NoError(t, errA)
	require.NoError(t, errB)
	require.False(t, ranA)
	require.False(t, ranB)
	require.Equal(t, int32(1), runs.Load())
}

func TestRepairReviewWorksAfterRestartThatSkippedSuite(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome"), 0o755))
	require.NoError(t, repoconfig.SaveLocalConfig(root, repoconfig.LocalConfig{
		Notes: repoconfig.LocalVaultConfig{Includes: []string{"*.md"}, Links: obsidian.LinkTypeBoth},
		Validation: repoconfig.LocalValidationConfig{
			Default:     repoconfig.LocalValidationSuiteConfig{Add: []string{"link-hygiene"}},
			BrokenLinks: repoconfig.LocalBrokenLinksConfig{Placeholders: repoconfig.PlaceholderLinksStrict},
		},
	}))
	require.NoError(t, os.WriteFile(filepath.Join(root, "source.md"), []byte("See [[target.md]].\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "target.md"), []byte("# Target\n"), 0o644))

	vaultDef, err := repoconfig.LoadDefinitionFromPath(root)
	require.NoError(t, err)
	metadata := testProjectionNoteMetadata(t)
	store, err := semdb.Open(repoconfig.UnifiedIndexPath(root, ""))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })

	// Process 1 runs validation and publishes generation 1 with a safe repair action.
	first := NewRefreshCoordinator(RefreshCoordinatorOptions{
		Store:        store,
		VaultDef:     vaultDef,
		NoteMetadata: metadata,
		MaxIssues:    100,
	})
	require.NoError(t, first.Refresh(ctx))

	read, err := store.GetValidationStateSnapshot(ctx)
	require.NoError(t, err)
	require.True(t, read.HasSnapshot)
	require.NotEmpty(t, read.Snapshot.RepairPlanFingerprint)
	require.NotEmpty(t, read.Snapshot.Actions)
	actionID := read.Snapshot.Actions[0].ID

	// Process 2 starts fresh (no in-memory authority) over the persisted snapshot.
	var secondRuns atomic.Int32
	second := NewRefreshCoordinator(RefreshCoordinatorOptions{
		Store:        store,
		VaultDef:     vaultDef,
		NoteMetadata: metadata,
		MaxIssues:    100,
		Run: func(ctx context.Context) (AuthoritativeRun, error) {
			secondRuns.Add(1)
			return RunLive(ctx, metadata, vaultDef, 100, nil)
		},
		ApplyOptions: validate.ApplyOptions{
			PostApplyRefresher: ValidationProjectionPostApplyRefresher{
				VaultPath: root, VaultDef: vaultDef, NoteMetadata: metadata, NoteReader: &obsidian.Note{},
			},
		},
	})
	// Startup auto-refresh skips the suite because the snapshot is current.
	ran, err := second.RefreshIfStale(ctx)
	require.NoError(t, err)
	require.False(t, ran)
	require.Zero(t, secondRuns.Load())

	// Requesting a repair review without running startup validation must hydrate
	// authority on demand under current-generation and source checks.
	review, err := second.CreateRepairReview(ctx, read.State.PublishedGeneration, read.Snapshot.RepairPlanFingerprint, []string{actionID})
	require.NoError(t, err)
	require.Equal(t, int32(1), secondRuns.Load(), "CreateRepairReview should hydrate authority on demand once")
	require.Equal(t, validate.RepairReviewPending, review.State)
	require.Equal(t, []string{"source.md"}, review.AffectedPaths)

	// Applying the hydrated review repairs the note cleanly.
	_, execution, err := second.ApplyRepairReview(ctx, review.ID, validate.RepairReviewApplyRequest{
		Generation:           review.Generation,
		PlanFingerprint:      review.PlanFingerprint,
		SelectionFingerprint: review.SelectionFingerprint,
	})
	require.NoError(t, err)
	require.NotNil(t, execution)
	updated, err := os.ReadFile(filepath.Join(root, "source.md"))
	require.NoError(t, err)
	require.Equal(t, "See [[target]].\n", string(updated))
}

func TestRepairReviewAfterRestartRejectsExternallyModifiedSource(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome"), 0o755))
	require.NoError(t, repoconfig.SaveLocalConfig(root, repoconfig.LocalConfig{
		Notes: repoconfig.LocalVaultConfig{Includes: []string{"*.md"}, Links: obsidian.LinkTypeBoth},
		Validation: repoconfig.LocalValidationConfig{
			Default:     repoconfig.LocalValidationSuiteConfig{Add: []string{"link-hygiene"}},
			BrokenLinks: repoconfig.LocalBrokenLinksConfig{Placeholders: repoconfig.PlaceholderLinksStrict},
		},
	}))
	require.NoError(t, os.WriteFile(filepath.Join(root, "source.md"), []byte("See [[target.md]].\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "target.md"), []byte("# Target\n"), 0o644))

	vaultDef, err := repoconfig.LoadDefinitionFromPath(root)
	require.NoError(t, err)
	metadata := testProjectionNoteMetadata(t)
	store, err := semdb.Open(repoconfig.UnifiedIndexPath(root, ""))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })

	first := NewRefreshCoordinator(RefreshCoordinatorOptions{
		Store: store, VaultDef: vaultDef, NoteMetadata: metadata, MaxIssues: 100,
	})
	require.NoError(t, first.Refresh(ctx))
	read, err := store.GetValidationStateSnapshot(ctx)
	require.NoError(t, err)

	// Mutate source on disk after restart before repair review is requested.
	require.NoError(t, os.WriteFile(filepath.Join(root, "source.md"), []byte("Changed [[target.md]].\n"), 0o644))
	second := NewRefreshCoordinator(RefreshCoordinatorOptions{
		Store: store, VaultDef: vaultDef, NoteMetadata: metadata, MaxIssues: 100,
	})
	_, err = second.CreateRepairReview(ctx, read.State.PublishedGeneration, read.Snapshot.RepairPlanFingerprint, []string{read.Snapshot.Actions[0].ID})
	var reviewErr *validate.RepairReviewError
	require.ErrorAs(t, err, &reviewErr)
	require.Equal(t, validate.RepairReviewErrorRevalidationRequired, reviewErr.Code)
}

func TestExternalNoteWriteDuringRunPreventsCertifyingStaleResult(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome"), 0o755))
	require.NoError(t, repoconfig.SaveLocalConfig(root, repoconfig.LocalConfig{
		Notes: repoconfig.LocalVaultConfig{Includes: []string{"*.md"}, Links: obsidian.LinkTypeBoth},
		Validation: repoconfig.LocalValidationConfig{
			BrokenLinks: repoconfig.LocalBrokenLinksConfig{Placeholders: repoconfig.PlaceholderLinksStrict},
		},
	}))
	require.NoError(t, os.WriteFile(filepath.Join(root, "note.md"), []byte("# Clean\n"), 0o644))

	vaultDef, err := repoconfig.LoadDefinitionFromPath(root)
	require.NoError(t, err)
	metadata := testProjectionNoteMetadata(t)
	store, err := semdb.Open(repoconfig.UnifiedIndexPath(root, ""))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })

	// Publish an initial clean generation so we can verify it becomes marked stale
	// rather than overwritten with a stale-certified run.
	coordinator := NewRefreshCoordinator(RefreshCoordinatorOptions{
		Store:        store,
		VaultDef:     vaultDef,
		NoteMetadata: metadata,
		MaxIssues:    100,
	})
	require.NoError(t, coordinator.Refresh(ctx))
	initial, err := store.GetValidationStateSnapshot(ctx)
	require.NoError(t, err)
	require.Equal(t, int64(1), initial.State.PublishedGeneration)

	// Next run simulates an external write occurring while the suite executes.
	raced := NewRefreshCoordinator(RefreshCoordinatorOptions{
		Store:        store,
		VaultDef:     vaultDef,
		NoteMetadata: metadata,
		MaxIssues:    100,
		Run: func(ctx context.Context) (AuthoritativeRun, error) {
			run, err := RunLive(ctx, metadata, vaultDef, 100, nil)
			if err != nil {
				return AuthoritativeRun{}, err
			}
			// External write breaks a link after the suite scanned the clean note.
			if writeErr := os.WriteFile(filepath.Join(root, "note.md"), []byte("# Broken\n\nSee [[Missing]].\n"), 0o644); writeErr != nil {
				return AuthoritativeRun{}, writeErr
			}
			return run, nil
		},
	})
	err = raced.Refresh(ctx)
	require.ErrorIs(t, err, ErrRefreshSuperseded)
	require.ErrorIs(t, err, ErrValidationInputsChanged)

	after, err := store.GetValidationStateSnapshot(ctx)
	require.NoError(t, err)
	require.Equal(t, int64(1), after.State.PublishedGeneration, "drifted run must not publish a new current generation")
	require.NotEqual(t, after.State.Generation, after.State.PublishedGeneration, "generation must advance past the drifted run")
	require.NotEmpty(t, after.Snapshot.StaleReason, "retained snapshot must be labeled stale after external write during run")
	require.Equal(t, semdb.ValidationStatusOK, after.State.Status)
	require.Nil(t, raced.authority, "drifted run must not install live repair authority")
}
