package graphindex

import (
	"context"
	"errors"
	"sync"

	semdb "github.com/atomicobject/rhizome/pkg/store"
)

// ComputeDerivedScores separates graph computation from durable publication.
// Runtime callers compute outside the vault lease; batch callers choose their
// throughput policy while using the same graph processing.

func ComputeDerivedScores(ctx context.Context, store *semdb.Store, opts DocScoresOptions) (semdb.DerivedGraphScores, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		docs       []semdb.GraphDocScore
		docsErr    error
		anchors    []semdb.AnchorScore
		anchorsErr error
		wg         sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		docs, docsErr = ComputeDocScores(runCtx, store, opts)
		if docsErr != nil {
			cancel()
		}
	}()
	go func() {
		defer wg.Done()
		anchors, anchorsErr = ComputeAnchorPageRank(runCtx, store)
		if anchorsErr != nil {
			cancel()
		}
	}()
	wg.Wait()
	if ctx.Err() == nil {
		if docsErr != nil && !errors.Is(docsErr, context.Canceled) {
			return semdb.DerivedGraphScores{}, docsErr
		}
		if anchorsErr != nil && !errors.Is(anchorsErr, context.Canceled) {
			return semdb.DerivedGraphScores{}, anchorsErr
		}
	}
	if docsErr != nil {
		return semdb.DerivedGraphScores{}, docsErr
	}
	if anchorsErr != nil {
		return semdb.DerivedGraphScores{}, anchorsErr
	}
	return semdb.DerivedGraphScores{Documents: docs, Anchors: anchors}, nil
}

type DerivedScoreWriter interface {
	ReplaceGraphDocScores(context.Context, []semdb.GraphDocScore) error
	ReplaceAnchorScores(context.Context, []semdb.AnchorScore) error
}

func PublishDerivedScores(ctx context.Context, writer DerivedScoreWriter, scores semdb.DerivedGraphScores) error {
	if err := writer.ReplaceGraphDocScores(ctx, scores.Documents); err != nil {
		return err
	}
	return writer.ReplaceAnchorScores(ctx, scores.Anchors)
}
