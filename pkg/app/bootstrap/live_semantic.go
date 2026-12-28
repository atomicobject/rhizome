package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/atomicobject/rhizome/pkg/app/provideraccess"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	embsqlite "github.com/atomicobject/rhizome/pkg/embeddings/sqlite"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
)

// Phase 2: Semantic search capability (note embeddings)
func (rt *LiveRuntime) initPhase2Semantic() {
	defer rt.observeCapabilityPhase("semantic")()
	fail := func(err error) {
		rt.semanticErr.Store(&err)
		close(rt.semanticReady)
		rt.startWorker(rt.initPhase3Code)
	}
	defer func() {
		if r := recover(); r != nil {
			// Continue to next phases so WaitFor* methods don't hang forever
			fail(fmt.Errorf("semantic init panic: %v", r))
		}
	}()
	if rt.isClosed() {
		fail(context.Canceled)
		return
	}
	if !rt.requirements.Includes(RuntimeCapabilitySemantic) {
		fail(ErrCapabilityNotRequested{Capability: RuntimeCapabilitySemantic})
		return
	}

	// Validate embeddings provider is configured
	if err := rt.Configuration().ValidateEmbeddingsProvider(); err != nil {
		fail(fmt.Errorf("semantic search unavailable: %w\n\nTo fix: run 'rzm init' in your terminal to configure an embeddings provider", err))
		return
	}
	embCfg := rt.Configuration().NoteEmbeddings
	if !embCfg.Enabled {
		fail(ErrEmbeddingsDisabled)
		return
	}

	provider, providerCfg, err := provideraccess.Default().NewEmbeddings(vaultconfig.FromContext(rt.ctx), embCfg, "")
	if err != nil {
		fail(embeddings.ProviderUnavailableError(embCfg, err))
		return
	}
	if closer, ok := provider.(io.Closer); ok {
		rt.addCloser(func() { _ = closer.Close() })
	}
	if rt.queryProvidersOnly {
		meta := embeddings.MetadataForProvider(provider, providerCfg)
		rt.queryNoteProvider.Store(&provider)
		rt.queryNoteMeta.Store(&meta)
		rt.embCfg.Store(&embCfg)
		close(rt.semanticReady)
		rt.startWorker(rt.initPhase3Code)
		return
	}

	ctxReady, cancelReady := context.WithTimeout(rt.ctx, 5*time.Minute)
	defer cancelReady()

	storeCtx := indexingperf.WithPhase(ctxReady, indexingperf.AgentStartPhaseStoreWarmOpen)
	doneStore := indexingperf.StartSpan(storeCtx, indexingperf.AgentStartPhaseStoreWarmOpen)
	noteMetadata := embeddings.MetadataForProvider(provider, providerCfg)
	store, err := embsqlite.OpenNotes(storeCtx, embsqlite.File(embCfg.IndexPath), embsqlite.Options{Pool: liveSQLitePoolOptions(), Access: embsqlite.WriteIndex, Dimensions: provider.Dimensions(), Metadata: &noteMetadata})
	doneStore(err)
	if err != nil {
		var metaErr embeddings.MetadataError
		if errors.As(err, &metaErr) {
			err = fmt.Errorf("semantic index: %w", metaErr)
		} else {
			err = fmt.Errorf("semantic index unavailable at %s: %w", embCfg.IndexPath, err)
		}
		fail(err)
		return
	}
	if rt.isClosed() {
		_ = store.Close()
		fail(context.Canceled)
		return
	}

	store.SetWriteMu(&rt.sharedWriteMu)
	rt.noteIndex.Store(store)
	rt.publishNoteProvider(provider)
	rt.embCfg.Store(&embCfg)
	rt.addCloser(func() {
		if err := store.Close(); err != nil {
			rt.recordDiagnostic(slog.LevelWarn, "note_embeddings.close_failed", err)
		}
	})

	// Semantic capability is ready
	close(rt.semanticReady)

	// Continue to phase 3
	rt.startWorker(rt.initPhase3Code)
}
