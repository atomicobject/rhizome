package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/codeintel"
	embsqlite "github.com/atomicobject/rhizome/pkg/embeddings/sqlite"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/indexstore"
	semdb "github.com/atomicobject/rhizome/pkg/store"
)

const codeIndexOpenRecoveryWindow = 30 * time.Second

// Phase 3: Code index capability (code anchor service + intel store)
func (rt *LiveRuntime) initPhase3Code() {
	defer rt.observeCapabilityPhase("code")()
	fail := func(err error) {
		rt.codeErr.Store(&err)
		close(rt.codeReady)
		rt.initPhase4Leader()
	}
	defer func() {
		if r := recover(); r != nil {
			// Continue to leader phase so leader work can still proceed
			fail(fmt.Errorf("code index init panic: %v", r))
		}
	}()
	if rt.isClosed() {
		fail(context.Canceled)
		return
	}
	if !rt.requirements.Includes(RuntimeCapabilityCodeIndex) {
		fail(ErrCapabilityNotRequested{Capability: RuntimeCapabilityCodeIndex})
		return
	}

	codeCfg, err := rt.publishPhase3OwnershipConfiguration()
	if err != nil {
		fail(fmt.Errorf("compile ownership selection: %w", err))
		return
	}

	recoveryWindow := codeIndexOpenRecoveryWindow
	if rt.readOnlyCodeIndex {
		// One-shot indexed reads report unavailable evidence promptly; they do
		// not own the long-lived runtime's startup recovery window.
		recoveryWindow = 0
	}
	store, cleanup, err := indexstore.OpenWithRetry(rt.ctx, recoveryWindow, func() (*semdb.Store, func(), error) {
		return rt.openIntelStoreForServe(codeCfg)
	})
	if err != nil {
		fail(fmt.Errorf("code index unavailable at %s: %w", codeCfg.IndexPath, err))
		return
	}
	if rt.isClosed() {
		cleanup()
		fail(context.Canceled)
		return
	}

	store.SetWriteMu(&rt.sharedWriteMu)
	if rt.queryProvidersOnly {
		provider := rt.queryNoteProvider.Load()
		meta := rt.queryNoteMeta.Load()
		if provider != nil && meta != nil {
			err = embsqlite.ValidateExisting(rt.ctx, embsqlite.Borrowed(store.DB()), embsqlite.Notes, *meta)
		}
		if err != nil {
			cleanup()
			fail(fmt.Errorf("note embedding index incompatible: %w", err))
			return
		}
		if provider != nil {
			rt.publishNoteProvider(*provider)
		}
	}
	rt.intelStore.Store(store)
	rt.addCloser(func() {
		rt.recordDiagnostic(slog.LevelInfo, "intel_store.closed", nil)
		cleanup()
	})

	var sessionStore semdb.SessionDedupeHandle
	if !rt.disableSessionStore && !rt.readOnlyCodeIndex {
		sessionStore = store
	}
	if !rt.disableSessionStore && rt.readOnlyCodeIndex && !rt.sessionOnlyExisting {
		// Indexed retrieval remains query-only. Session dedupe gets a separate,
		// existing-only validated handle so repeated one-shot commands can
		// persist reservations without enabling index mutation or migrations.
		doneSessionStore := indexingperf.StartSpan(
			indexingperf.WithPhase(rt.ctx, indexingperf.AgentStartPhaseStoreWarmOpen),
			indexingperf.AgentStartPhaseStoreWarmOpen,
		)
		sessionStore, err = semdb.OpenSessionStoreExisting(codeCfg.IndexPath, rt.ctx, sessionSQLitePoolOptions())
		doneSessionStore(err)
		if err != nil {
			sessionStore = nil
			rt.recordDiagnostic(slog.LevelInfo, "session_store.unavailable", err)
		} else {
			rt.addCloser(func() {
				if err := sessionStore.Close(); err != nil {
					rt.recordDiagnostic(slog.LevelWarn, "session_store.close_failed", err)
				}
			})
		}
	}
	if sessionStore != nil {
		rt.sessionStore.Store(&sessionStoreHolder{store: sessionStore})
	}
	if rt.ownsSessionCleanup() {
		// Only write-capable runtimes with session persistence own cleanup.
		rt.startSessionCleanup(store)
	}

	// Create code anchor service
	includeIndexers := codeCfg.Enabled && rt.requirements.Includes(RuntimeCapabilityCodeAnchorWarmup)
	svc, _ := codeintel.NewCodeAnchorService(codeintel.CodeAnchorServiceConfig{
		VaultPath:       rt.VaultPath,
		CodeCfg:         codeCfg,
		Store:           store,
		IncludeIndexers: includeIndexers,
		WriteAccess:     includeIndexers,
	})
	if svc != nil {
		rt.codeAnchorSvc.Store(svc)
	}

	// Initialize code embeddings (optional, failures don't block code capability)
	if rt.requirements.Includes(RuntimeCapabilityCodeEmbeddings) {
		rt.initCodeEmbeddings(store)
	}

	// Create syncers for leader work
	if rt.requirements.Includes(RuntimeCapabilityLeaderSyncers) {
		rt.createSyncers(store)
	}

	// Code capability is ready
	close(rt.codeReady)

	// Continue to phase 4
	rt.initPhase4Leader()
}

func (rt *LiveRuntime) openIntelStoreForServe(codeCfg codeanchor.Config) (*semdb.Store, func(), error) {
	doneStore := indexingperf.StartSpan(indexingperf.WithPhase(rt.ctx, indexingperf.AgentStartPhaseStoreWarmOpen), indexingperf.AgentStartPhaseStoreWarmOpen)
	if rt.readOnlyCodeIndex {
		store, err := semdb.OpenReadOnlyExisting(codeCfg.IndexPath, rt.ctx, liveSQLitePoolOptions())
		doneStore(err)
		if err != nil {
			return nil, nil, err
		}
		return store, func() { _ = store.Close() }, nil
	}
	store, cleanup, err := indexstore.Open(rt.VaultPath, indexstore.Options{Access: indexstore.ReadWrite, Config: &codeCfg, Create: true, Context: rt.ctx,
		Pool: liveSQLitePoolOptions()},
	)
	doneStore(err)
	return store, cleanup, err
}

func (rt *LiveRuntime) publishWarmIntelStoreForRead(codeCfg codeanchor.Config) {
	if rt == nil || rt.intelStore.Load() != nil || strings.TrimSpace(codeCfg.IndexPath) == "" {
		return
	}
	store, err := semdb.OpenReadOnlyExisting(codeCfg.IndexPath, rt.ctx, liveSQLitePoolOptions())
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			rt.recordDiagnostic(slog.LevelInfo, "intel_store.warm_open_failed", err)
		}
		return
	}
	if !rt.intelStore.CompareAndSwap(nil, store) {
		_ = store.Close()
		return
	}
	rt.addCloser(func() {
		if err := store.Close(); err != nil {
			rt.recordDiagnostic(slog.LevelWarn, "intel_store.warm_close_failed", err)
		}
	})
}
