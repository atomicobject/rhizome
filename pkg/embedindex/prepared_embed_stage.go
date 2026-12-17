package embedindex

import (
	"context"

	"github.com/atomicobject/rhizome/pkg/embeddings"
)

type preparedEmbedStage[K comparable, Prepared any, Owner embedPipelineOwnerState, Job embedPipelineJobState[K]] struct {
	preparedCh chan Prepared
	core       *embedPipelineCore[K, Prepared, Owner, Job]
}

func newPreparedEmbedStage[K comparable, Prepared any, Owner embedPipelineOwnerState, Job embedPipelineJobState[K]](
	ctx context.Context,
	provider embeddings.Provider,
	sharedNode *SharedEmbeddingNode,
	maxConcurrent int,
	globalSem chan struct{},
	opts EmbedPackerOptions,
	acceptPrepared func(Prepared) (K, Owner, []Job),
	applyResult func(Owner, Job, embeddings.Embedding) error,
) *preparedEmbedStage[K, Prepared, Owner, Job] {
	// The core counts texts and bytes. Buffering owners here bypasses both limits.
	preparedCh := make(chan Prepared)
	stage := &preparedEmbedStage[K, Prepared, Owner, Job]{preparedCh: preparedCh}
	stage.core = newEmbedPipelineCoreWithNode(
		ctx,
		provider,
		sharedNode,
		maxConcurrent,
		globalSem,
		opts,
		preparedCh,
		acceptPrepared,
		applyResult,
		func(Owner) error { return nil },
	)
	return stage
}

func (s *preparedEmbedStage[K, Prepared, Owner, Job]) run(finalize func(Owner) error) error {
	if s == nil || s.core == nil {
		return nil
	}
	s.core.finalize = finalize
	return s.core.run()
}
