package indexing

import (
	"context"
	"maps"
	"slices"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/indexcore"
	"github.com/atomicobject/rhizome/pkg/app/indexwriter"
	"github.com/atomicobject/rhizome/pkg/paths"
	semdb "github.com/atomicobject/rhizome/pkg/store"
)

const maxGraphScoreReusePaths = 512

// Ownership retirement deletes scores even for a prose edit. Save only the
// affected rows, and restore them only if the published inputs still match.
// The web revision detects changes to either score table between batches.
type graphScoreReuse struct {
	store          *semdb.Store
	digestOpts     semdb.NoteOnlyGraphScoreDigestOptions
	hadCachedState bool
	armed          bool
	priorDigest    string
	seenPaths      map[string]struct{}
	savedScores    map[string]semdb.GraphDocScore
}

func newGraphScoreReuse(ctx context.Context, intelStore *semdb.Store, d indexcore.Discovery, opts UnifiedOptions, codeCfg codeanchor.Config, scopeHash string) (*graphScoreReuse, error) {
	if opts.AutomaticBootCatchUp {
		return nil, nil
	}
	cached, hasCached, err := intelStore.GetGraphScoreReuseState(ctx)
	if err != nil {
		return nil, err
	}
	r := &graphScoreReuse{
		store:          intelStore,
		hadCachedState: hasCached,
		digestOpts: semdb.NoteOnlyGraphScoreDigestOptions{
			ScopeConfigHash:    scopeHash,
			ParserConfigHash:   codeCfg.ParserConfigHash(),
			IndexerVersion:     codeanchor.IndexerVersion,
			NoteIndexerVersion: codeanchor.NoteIndexerVersion,
		},
	}
	if !hasCached || d.Recovery || d.GraphRecovery || d.CodeRecovery || d.OntologyRecovery || d.NotesRecovery ||
		codeanchor.IsForceReindex(ctx) || opts.afterPreparedOwnershipCommit != nil {
		return r, nil
	}
	preWebFP, err := intelStore.GraphWebFingerprint(ctx)
	if err != nil || preWebFP == "" || preWebFP != cached.PostWebFP {
		return r, err
	}
	r.armed = true
	r.priorDigest = cached.Digest
	r.seenPaths = make(map[string]struct{})
	r.savedScores = make(map[string]semdb.GraphDocScore)
	return r, nil
}

func (r *graphScoreReuse) disarm() {
	if r != nil {
		r.armed, r.seenPaths, r.savedScores = false, nil, nil
	}
}

func (r *graphScoreReuse) wrapWriter(base indexcore.Writer) indexcore.Writer {
	if r == nil || !r.armed {
		return base
	}
	return &graphScoreCaptureWriter{Writer: base, reuse: r}
}

type graphScoreCaptureWriter struct {
	indexcore.Writer
	reuse *graphScoreReuse
}

func (w *graphScoreCaptureWriter) SubmitOwnershipTransitions(ctx context.Context, transitions []semdb.OwnershipTransition) (semdb.OwnershipTransitionResult, error) {
	if w.reuse.armed && len(transitions) > 0 {
		w.reuse.captureBeforeTransitions(ctx, transitions)
	}
	res, err := w.Writer.SubmitOwnershipTransitions(ctx, transitions)
	if err != nil {
		w.reuse.disarm()
	}
	return res, err
}

func (r *graphScoreReuse) captureBeforeTransitions(ctx context.Context, transitions []semdb.OwnershipTransition) {
	// The hash-first no-op never retires an owner. Defer the readiness check
	// until the first real transition, before it invalidates the metadata.
	if len(r.seenPaths) == 0 {
		eligible, err := r.store.NoteOnlyGraphScoreEligible(ctx)
		if err != nil || !eligible {
			r.disarm()
			return
		}
	}
	var fetch []string
	for _, t := range transitions {
		rel, err := paths.CleanRelPath(t.Path)
		if t.Target != semdb.OwnershipTargetNote || err != nil || rel == "" || rel.String() != t.Path {
			r.disarm()
			return
		}
		p := rel.String()
		if _, seen := r.seenPaths[p]; seen {
			continue
		}
		r.seenPaths[p] = struct{}{}
		if len(r.seenPaths) > maxGraphScoreReusePaths {
			r.disarm()
			return
		}
		fetch = append(fetch, p)
	}
	if len(fetch) == 0 {
		return
	}
	scores, err := r.store.GraphDocScoresByPaths(ctx, fetch)
	if err != nil {
		r.disarm()
		return
	}
	for _, sc := range scores {
		if sc.DocType != "note" || sc.DocPath == "" {
			r.disarm()
			return
		}
		r.savedScores[sc.DocPath] = sc
	}
}

// The batch lease spans capture, the final writer drain, and publication.
// Only the original graph ticket acknowledgement may clear recovery debt.
func (r *graphScoreReuse) publish(ctx context.Context, w *indexwriter.Writer, compute func() error) error {
	if r == nil {
		return compute()
	}
	var digest string
	var eligible bool
	if err := runPhase(ctx, "check_graph_inputs", func(ctx context.Context) error {
		var err error
		digest, eligible, err = r.store.NoteOnlyGraphScoreDigest(ctx, r.digestOpts)
		return err
	}); err != nil {
		return err
	}
	var restore []semdb.GraphDocScore
	if r.armed && len(r.savedScores) > 0 && eligible && digest == r.priorDigest {
		restore = slices.Collect(maps.Values(r.savedScores))
	} else if err := compute(); err != nil {
		return err
	}
	if !eligible && !r.hadCachedState {
		return nil
	}
	return w.SubmitMaintenance(ctx, func(ctx context.Context) error {
		if !eligible {
			return r.store.ClearGraphScoreReuseState(ctx)
		}
		return r.store.RecordGraphScoreReuseState(ctx, digest, restore)
	})
}
