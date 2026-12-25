package cmd

// Docs:
// - [Indexing pipeline (Hub)](docs/hubs/Indexing pipeline (Hub).md)
// - [Indexing pipeline - rzm index orchestration](docs/reference/analysis/Indexing pipeline - rzm index orchestration.md)
// - [Code Index (Hub)](docs/hubs/Code Index (Hub).md)
// - [Code Index - Unified SQLite DB](docs/reference/analysis/Code Index - Unified SQLite DB.md)

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/atomicobject/rhizome/pkg/app/indexing"
	embsqlite "github.com/atomicobject/rhizome/pkg/embeddings/sqlite"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/spf13/cobra"
)

func (commandOptions *indexInvocationOptions) makeIndexCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "index",
		Short: "Manage indexes (semantic + code)",
		Long: `Manage indexes for the vault.

Indexes configured notes and code, refreshing changed content and enabled
embeddings as needed. Use --status to print current index status. An explicit
--rebuild clobbers the unified SQLite database and its WAL/SHM sidecars, then
recreates every index from scratch. It keeps the embeddings already paid for;
add --discard-embeddings to drop those too.

Examples:
  rzm index
  rzm index --status
  rzm index --rebuild`,
		RunE: func(cmd *cobra.Command, args []string) (err error) {
			vaultDef, err := commandOptions.vaultDefOrDefaultContext(cmd.Context())
			if err != nil {
				return err
			}
			return commandOptions.runResolvedIndexCommand(cmd, vaultDef, newNoteMetadataIndexer)
		},
	}
}

func (commandOptions *indexInvocationOptions) runResolvedIndexCommand(
	cmd *cobra.Command,
	vaultDef obsidian.VaultDefinition,
	buildNoteMetadataIndexer func() (notemeta.Indexer, error),
) (err error) {
	vaultPath := vaultDef.BasePath()

	if commandOptions.indexDiscardEmbeddings && !commandOptions.indexRebuild {
		return errors.New("--discard-embeddings requires --rebuild")
	}
	if commandOptions.indexExplainPath != "" {
		return runIndexExplain(cmd.OutOrStdout(), vaultDef, commandOptions.indexExplainPath)
	}

	if commandOptions.indexStatus {
		return printIndexStatus(cmd, vaultPath)
	}
	ctx := cmd.Context()
	var finishTimings func(error)
	startAttempt := func(trigger string) {
		ctx, finishTimings = withIndexTimings(ctx, cmd.ErrOrStderr(), commandOptions.indexTimings, indexDiagnosticOptions{Trigger: trigger, Rebuild: commandOptions.indexRebuild, Vacuum: commandOptions.indexVacuum})
		cmd.SetContext(ctx)
	}
	finishAttempt := func() {
		if finishTimings != nil {
			finishTimings(err)
			finishTimings = nil
		}
	}
	defer finishAttempt()

	var spawnLeaseRelease func()
	switch {
	case commandOptions.indexRebuild:
		startAttempt("rebuild")
		// The rebuild clobbers the database, so no runtime may hold it open.
		restart, releaseSpawnLease, err := stopRuntimeForRebuild(cmd.Context(), vaultPath, cmd.ErrOrStderr())
		if err != nil {
			return err
		}
		// Keep both leases through the full in-process rebuild so no runtime
		// opens the database while it is only partly rebuilt.
		spawnLeaseRelease = releaseSpawnLease
		defer func() {
			finishAttempt()
			if spawnLeaseRelease != nil {
				spawnLeaseRelease()
			}
			if restart {
				restartRuntimeAfterRebuild(cmd.Context(), vaultDef, cmd.ErrOrStderr())
			}
		}()
	case commandOptions.indexInProcess:
		startAttempt("in-process")
		fmt.Fprintln(cmd.ErrOrStderr(), "Indexing in this process: --in-process was requested.")
	case commandOptions.indexVacuum:
		startAttempt("vacuum")
		// Runtime index jobs take no per-request options because requests
		// coalesce, so --vacuum has to run here.
		fmt.Fprintln(cmd.ErrOrStderr(), "Indexing in this process: --vacuum is not a runtime job option.")
	default:
		handled, restart, err := commandOptions.runIndexThroughRuntime(cmd, vaultDef)
		if handled {
			return err
		}
		if restart {
			defer func() {
				finishAttempt()
				restartRuntimeAfterRebuild(cmd.Context(), vaultDef, cmd.ErrOrStderr())
			}()
		}
	}
	if finishTimings == nil {
		startAttempt("runtime-fallback")
	}

	origErr := cmd.ErrOrStderr()
	bar := newCLIProgressBar(origErr)
	defer bar.Close()
	defer bar.WrapDiagnostics(ctx)()
	cmd.SetErr(bar.WrapWriter(origErr))
	defer cmd.SetErr(origErr)
	restoreLogs := withProgressLogOutput(bar, origErr, commandOptions.indexTimings)
	defer restoreLogs()

	noteMetadata, err := buildNoteMetadataIndexer()
	if err != nil {
		return err
	}

	lockStarted := time.Now()
	lease, err := indexing.TryAcquireIndexLock(ctx, vaultPath, indexing.LockWaitOptions{RequestPriority: true, Debug: commandOptions.debug, Out: cmd.ErrOrStderr()})
	indexingperf.ObserveLatency(ctx, indexingperf.IndexLockWait, time.Since(lockStarted))
	if err != nil {
		return err
	}
	defer func() {
		if releaseErr := lease.Release(); releaseErr != nil && commandOptions.debug {
			fmt.Fprintf(os.Stderr, "Warning: failed to release index lock: %v\n", releaseErr)
		}
	}()

	resolved, err := repoconfig.Load(vaultPath)
	if err != nil {
		return err
	}
	if err := resolved.ValidateEmbeddingsProvider(); err != nil {
		return err
	}
	if err := ensureEmbeddingCredentials(cmd.Context(), resolved.Local, os.Stdin, cmd.ErrOrStderr()); err != nil {
		return err
	}
	if commandOptions.indexRebuild {
		if err := indexing.PrepareFreshRebuild(ctx, vaultPath, commandOptions.indexDiscardEmbeddings); err != nil {
			return err
		}
	}
	run := func() error {
		return commandOptions.runIndexCommandWithRebuildGuidance(cmd, lease, noteMetadata, vaultPath, vaultDef, bar, &resolved)
	}
	err = run()
	if code, _ := resolved.CodeEmbeddingsFor(resolved.NoteEmbeddings); commandOptions.indexRebuild && code.Dimensions == 0 && errors.Is(err, embsqlite.ErrDimensionMismatch) {
		// Without a configured size, only a response shows that the kept vectors
		// are of a former one. Keeping them must not fail the rebuild.
		fmt.Fprintf(cmd.ErrOrStderr(), "Indexes: the provider's embedding size changed, so the kept embeddings are of no use: %v\n", err)
		if err = indexing.PrepareFreshRebuild(ctx, vaultPath, true); err == nil {
			err = run()
		}
	}
	if err != nil {
		return err
	}

	cleanupMCPSessions(ctx, vaultPath, commandOptions.debug)
	return nil
}

func cleanupMCPSessions(ctx context.Context, vaultPath string, verbose bool) {
	indexing.CleanupSessions(ctx, vaultPath, verbose, os.Stderr)
}

func printIndexStatus(cmd *cobra.Command, vaultPath string) error {
	status, err := indexing.PrintStatus(cmd.Context(), vaultPath)
	if err != nil {
		return err
	}
	fmt.Fprint(cmd.ErrOrStderr(), status)
	return nil
}

func (commandOptions *indexInvocationOptions) registerIndexCommands(indexCmd, rootCmd *cobra.Command) {
	indexCmd.SilenceUsage = true
	indexCmd.Flags().BoolVar(&commandOptions.indexRebuild, "rebuild", false, "Clobber and recreate indexes from scratch, keeping paid embeddings")
	indexCmd.Flags().BoolVar(&commandOptions.indexDiscardEmbeddings, "discard-embeddings", false, "With --rebuild, also drop the embeddings and pay to embed every text again")
	indexCmd.Flags().BoolVar(&commandOptions.indexStatus, "status", false, "Print index status and exit")
	indexCmd.Flags().BoolVar(&commandOptions.indexVacuum, "vacuum", false, "Run VACUUM after indexing (reclaims space; can be slow)")
	indexCmd.Flags().StringVar(&commandOptions.indexExplainPath, "explain", "", "Explain whether a path would be indexed under the ignore rules (no indexing is performed)")
	indexCmd.Flags().BoolVar(&commandOptions.indexTimings, "timings", false, "Print rolling indexing performance snapshots and a final timing summary")
	indexCmd.Flags().BoolVar(&commandOptions.indexInProcess, "in-process", false, "Index in this process under the index lock instead of delegating to the vault runtime")
	indexCmd.PersistentFlags().StringVarP(&commandOptions.vaultName, "vault", "v", "", "vault name (uses default if unset)")

	rootCmd.AddCommand(indexCmd)
}
