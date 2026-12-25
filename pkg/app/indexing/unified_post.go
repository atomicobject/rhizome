package indexing

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"time"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/codeintel"
	"github.com/atomicobject/rhizome/pkg/app/indexwriter"
	"github.com/atomicobject/rhizome/pkg/diagnostics"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	codeemb "github.com/atomicobject/rhizome/pkg/embeddings/sqlite"
	"github.com/atomicobject/rhizome/pkg/embedindex"
	graphindex "github.com/atomicobject/rhizome/pkg/graph/index"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
)

type unifiedPostIndexOptions struct {
	Lease            *indexlock.Lease
	ForceGraph       bool
	VaultPath        string
	Vacuum           bool
	CurrentScopeHash string
	CodeEmbExplicit  bool
	// SkipConfigPersistence mirrors UnifiedOptions.SkipConfigPersistence.
	SkipConfigPersistence bool
	// SkipMaintenance skips VACUUM/ANALYZE/PRAGMA optimize/integrity/checkpoint
	// on a proven no-change automatic boot catch-up.
	SkipMaintenance bool
	// RewroteMuch marks a run that replaced a whole projection or a large share
	// of the notes or code files.
	RewroteMuch bool
	GraphReuse  *graphScoreReuse
}

func runUnifiedPostIndex(
	ctx context.Context,
	opts unifiedPostIndexOptions,
	progress *integratedProgress,
	intelStore *semdb.Store,
	writeQueue *indexwriter.Writer,
	semanticResources *unifiedSemanticResources,
	codeCfg codeanchor.Config,
	embCfg embeddings.Config,
	codeEmbCfg embeddings.Config,
	total codeintel.IndexResult,
	noteResult codeintel.NoteIngestResult,
) error {

	// Graph scores (HITS + label propagation) derived from intel tables.
	// Structural changes and recovery require new scores; no-op runs keep them.
	noteChanged := len(noteResult.ChangedPaths) > 0 || noteResult.Deleted > 0
	progress.AdvanceTo("Computing graph", ontologyEnd)
	if noteChanged || total.Indexed > 0 || opts.ForceGraph {
		if err := opts.GraphReuse.publish(ctx, writeQueue, func() error {
			return runPhase(ctx, "compute_graph", func(phaseCtx context.Context) error {
				progress.SetStage("Computing doc scores")
				scores, err := graphindex.ComputeDerivedScores(phaseCtx, intelStore, graphindex.DocScoresOptions{WikilinkOptions: markdownsyntax.DefaultWikilinkOptions, VaultRoot: opts.VaultPath})
				if err != nil {
					return fmt.Errorf("graph scores: %w", err)
				}
				if err := writeQueue.SubmitGraphScores(phaseCtx, scores); err != nil {
					return fmt.Errorf("publish graph scores: %w", err)
				}

				return nil
			})
		}); err != nil {
			return fmt.Errorf("publish derived graph: %w", err)
		}
	}
	progress.AdvanceTo("Computing graph", graphEnd)

	// Persist configs and gitignore entries.
	progress.AdvanceTo("Saving index state", graphEnd)
	if !opts.SkipConfigPersistence {
		if codeEmbCfg.Enabled {
			if err := persistCodeEmbeddingsConfig(opts.VaultPath, codeEmbCfg, opts.CodeEmbExplicit); err != nil {
				return err
			}
		}
		if err := repoconfig.SaveCodeConfig(opts.VaultPath, codeCfg); err != nil {
			return err
		}
		if err := repoconfig.SaveEmbeddingsConfig(opts.VaultPath, embCfg); err != nil {
			return err
		}
	}
	progress.AdvanceTo("Saving index state", graphEnd)

	if opts.SkipMaintenance {
		if opts.CurrentScopeHash != "" {
			if stored, present, err := intelStore.GetScopeConfigHash(ctx); err != nil || !present || stored != opts.CurrentScopeHash {
				return writeQueue.SubmitMaintenance(ctx, func(ctx context.Context) error {
					if err := intelStore.SetScopeConfigHash(ctx, opts.CurrentScopeHash); err != nil {
						fmt.Fprintf(os.Stderr, "Warning: failed to store scope config hash: %v\n", err)
					}
					return ctx.Err()
				})
			}
		}
		return ctx.Err()
	}

	return writeQueue.SubmitMaintenance(ctx, func(ctx context.Context) error {
		// Docs:
		// - [[indexing-observability-maintenance-policy#^spec-0047-us3]]
		// - [[indexing-workflow#^spec-0036-us1-ac1]]
		vecCompacted := false
		if needsCompact, err := intelStore.NeedsIntelVecCompaction(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: vector compaction check failed: %v\n", err)
		} else if needsCompact {
			progress.SetStage("Compacting vectors")
			if err := runPhase(ctx, "compact_vec_tables", func(phaseCtx context.Context) error {
				stats, compactErr := intelStore.CompactIntelVecTables(phaseCtx)
				if compactErr == nil && (stats.TablesCompacted > 0 || stats.TablesDropped > 0) {
					vecCompacted = true
				}
				return compactErr
			}); err != nil {
				fmt.Fprintf(os.Stderr, "Warning: vector table compaction failed: %v\n", err)
			}
		}
		var autoVac bool
		if !opts.Vacuum {
			var err error
			autoVac, err = shouldAutoVacuum(ctx, intelStore)
			if err != nil {
				fmt.Fprintf(os.Stderr, "Warning: auto VACUUM check failed: %v\n", err)
			}
		}
		if opts.Vacuum || autoVac {
			progress.AdvanceTo("Vacuuming index", graphEnd)
			if err := runPhase(indexingperf.WithPhase(ctx, "vacuum"), "vacuum", func(phaseCtx context.Context) error {
				return intelStore.Vacuum(phaseCtx)
			}); err != nil {
				fmt.Fprintf(os.Stderr, "Warning: VACUUM failed: %v\n", err)
			} else if autoVac {
				_ = recordAutoVacuum(codeCfg.IndexPath)
			}
		}
		progress.AdvanceTo("Optimizing index", graphEnd)
		full := opts.Vacuum || autoVac || vecCompacted || opts.RewroteMuch ||
			fullMaintenanceDue(ctx, intelStore, opts.Lease, opts.VaultPath, time.Now())
		if err := runPhase(ctx, "analyze_optimize_checkpoint", func(phaseCtx context.Context) error {
			if full {
				if err := startFullMaintenance(phaseCtx, intelStore); err != nil {
					fmt.Fprintf(os.Stderr, "Warning: failed to record database maintenance: %v\n", err)
				}
				endAnalyze := indexingperf.StartSpan(phaseCtx, "sqlite_analyze")
				err := intelStore.Analyze(phaseCtx)
				endAnalyze(err)
				if err != nil {
					fmt.Fprintf(os.Stderr, "Warning: ANALYZE failed: %v\n", err)
				}
			}
			endOptimize := indexingperf.StartSpan(phaseCtx, "sqlite_optimize")
			if err := intelStore.Optimize(phaseCtx); err != nil {
				endOptimize(err)
				fmt.Fprintf(os.Stderr, "Warning: PRAGMA optimize failed: %v\n", err)
			} else {
				endOptimize(nil)
			}
			if full {
				endIntegrity := indexingperf.StartSpan(phaseCtx, "sqlite_quick_check")
				checkErr := intelStore.CheckIntegrity(phaseCtx)
				endIntegrity(checkErr)
				if checkErr != nil {
					reportIntegrityFailure(phaseCtx, checkErr)
				} else if err := recordFullMaintenance(phaseCtx, intelStore, opts.Lease, opts.VaultPath, time.Now()); err != nil {
					fmt.Fprintf(os.Stderr, "Warning: failed to record database maintenance: %v\n", err)
				}
			}
			endCheckpoint := indexingperf.StartSpan(phaseCtx, "sqlite_checkpoint")
			if err := intelStore.Checkpoint(phaseCtx, true); err != nil {
				endCheckpoint(err)
				fmt.Fprintf(os.Stderr, "Warning: WAL checkpoint failed: %v\n", err)
			} else {
				endCheckpoint(nil)
			}
			return nil
		}); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: post-index maintenance failed: %v\n", err)
		}

		// Store scope config hash after successful indexing.
		if opts.CurrentScopeHash != "" {
			if err := intelStore.SetScopeConfigHash(ctx, opts.CurrentScopeHash); err != nil {
				fmt.Fprintf(os.Stderr, "Warning: failed to store scope config hash: %v\n", err)
			}
		}

		return ctx.Err()
	})
}

// integrityTablePattern finds the table SQLite names in a check result, such as
// "malformed inverted index for FTS5 table main.intel_fts" or
// `corruption found reading blob ... from table "intel_fts"`.
var integrityTablePattern = regexp.MustCompile(`\btable "?(?:[A-Za-z_]\w*\.)?([A-Za-z_]\w*)`)

// reportIntegrityFailure retains the failure as a WARN event on the index
// operation, which the recorder also mirrors to stderr, so `rzm diagnostics`
// shows it after the console output is gone.
func reportIntegrityFailure(ctx context.Context, err error) {
	reason := "check_failed"
	if sqliteutil.IsCorruptError(err) {
		reason = "corrupt"
	}
	recorder := diagnostics.FromContext(ctx)
	if recorder == nil {
		fmt.Fprintf(os.Stderr, "Warning: integrity check failed: %v\n", err)
		return
	}
	attrs := []slog.Attr{slog.String("reason_code", reason)}
	if match := integrityTablePattern.FindStringSubmatch(err.Error()); match != nil {
		attrs = append(attrs, slog.String("table", match[1]))
	}
	recorder.Event(ctx, slog.LevelWarn, "indexing", "integrity.failed", err.Error(), attrs...)
}

// pruneObsoleteEmbeddings drops cached Intel (ontology and plain-note), legacy
// note, and code vectors that an earlier text format produced and no current
// chunk uses. It runs after the
// index acknowledged its derived work, and only when none remains pending,
// because vectors awaiting republication look unreferenced until then. A nil
// note or code store (embeddings disabled or unavailable) is skipped.
// The deletes run through submit, the writer's ordered maintenance control. A
// prune failure is reported and swallowed inside the callback, because an
// error returned there stops the writer; only a failure to submit is returned.
func pruneObsoleteEmbeddings(ctx context.Context, intelStore *semdb.Store, noteStore *codeemb.NoteStore, codeStore *codeemb.CodeStore, submit func(context.Context, func(context.Context) error) error) error {
	if intelStore == nil {
		return nil
	}
	for _, kind := range []codeanchor.DerivedKind{codeanchor.DerivedNotes, codeanchor.DerivedCode, codeanchor.DerivedOntology} {
		pending, err := intelStore.HasDerivedWork(ctx, kind)
		if err != nil || pending {
			return nil
		}
	}
	type cachePrune struct {
		cache string
		prune func(context.Context) (int64, error)
	}
	prunes := []cachePrune{{"intel", func(ctx context.Context) (int64, error) {
		return intelStore.PruneEmbeddingCache(ctx, embedindex.OntologyEmbeddingTextFormat, embeddings.NoteEmbeddingTextFormat)
	}}}
	if noteStore != nil {
		prunes = append(prunes, cachePrune{"notes", noteStore.PruneEmbeddingCache})
	}
	if codeStore != nil {
		prunes = append(prunes, cachePrune{"code", codeStore.PruneEmbeddingCache})
	}
	return submit(ctx, func(runCtx context.Context) error {
		for _, p := range prunes {
			if _, err := p.prune(runCtx); err != nil {
				if recorder := diagnostics.FromContext(ctx); recorder != nil {
					recorder.Event(ctx, slog.LevelWarn, "indexing", "embedding_cache.prune_failed", err.Error(), slog.String("cache", p.cache))
				}
			}
		}
		return nil
	})
}
