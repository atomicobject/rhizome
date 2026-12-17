package bootstrap

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/bootstrap/lane"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
)

var errDerivedSuperseded = fmt.Errorf("derived work superseded: %w", lane.ErrSkipped)

// A bounded group keeps preparation below the lane's one-second priority poll.
const (
	derivedGroupSize       = 64
	derivedReadBackoffInit = 100 * time.Millisecond
	derivedReadBackoffMax  = 5 * time.Second
)

type laneDoneHookRegistrar interface {
	AddJobDoneHook(fn func(lane.Kind, error)) func()
}

type derivedScheduler struct {
	watcher         *unifiedSemanticWatcher
	ctx             context.Context
	cancel          context.CancelFunc
	wake            chan struct{}
	done            chan struct{}
	removeLaneHook  func()
	sweeps          atomic.Int64
	mu              sync.Mutex
	running         codeanchor.DerivedKind
	witness         *derivedWitness
	single          map[codeanchor.DerivedScope]int64
	members         []codeanchor.DerivedWork
	pendingForKind  func(context.Context, codeanchor.DerivedKind, time.Time, int) ([]codeanchor.DerivedWork, error)
	retryDelayQuery func([]codeanchor.DerivedKind) (time.Duration, bool, error)
	readBackoffInit time.Duration
	readBackoffMax  time.Duration
}

func makeDerivedScheduler(w *unifiedSemanticWatcher) *derivedScheduler {
	ctx, cancel := context.WithCancel(w.runCtx)
	return &derivedScheduler{
		watcher:        w,
		ctx:            ctx,
		cancel:         cancel,
		wake:           make(chan struct{}, 1),
		done:           make(chan struct{}),
		removeLaneHook: func() {},
		single:         map[codeanchor.DerivedScope]int64{},
	}
}

func (s *derivedScheduler) start() {
	if reg, ok := s.watcher.lane.(laneDoneHookRegistrar); ok {
		s.removeLaneHook = reg.AddJobDoneHook(func(kind lane.Kind, _ error) {
			switch kind {
			case lane.KindValidationRefresh, lane.KindBootCatchUp, lane.KindExplicitIndex, lane.KindWatcherBatch:
				s.notify()
			}
		})
	}
	// Run one immediate sweep at startup to pick up persisted ready tickets.
	s.notify()
	go s.run()
}

func newDerivedScheduler(w *unifiedSemanticWatcher) *derivedScheduler {
	s := makeDerivedScheduler(w)
	s.start()
	return s
}

func (s *derivedScheduler) close() {
	if s.removeLaneHook != nil {
		s.removeLaneHook()
	}
	s.cancel()
	<-s.done
}

func (s *derivedScheduler) notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *derivedScheduler) providerUnavailable(kind codeanchor.DerivedKind) bool {
	noteSyncer, nodeSyncer, codeSyncer, noteStore, codeStore := s.watcher.derivedSyncers()
	switch kind {
	case codeanchor.DerivedNotes:
		return noteSyncer == nil && noteStore
	case codeanchor.DerivedOntology:
		return nodeSyncer == nil && noteStore
	case codeanchor.DerivedCode:
		return codeSyncer == nil && codeStore
	default:
		return false
	}
}

func (s *derivedScheduler) availableKinds(paused map[codeanchor.DerivedKind]bool) []codeanchor.DerivedKind {
	all := []codeanchor.DerivedKind{
		codeanchor.DerivedNotes,
		codeanchor.DerivedOntology,
		codeanchor.DerivedCode,
		codeanchor.DerivedGraph,
	}
	out := make([]codeanchor.DerivedKind, 0, len(all))
	for _, kind := range all {
		if !paused[kind] && !s.providerUnavailable(kind) {
			out = append(out, kind)
		}
	}
	return out
}

func (s *derivedScheduler) pendingDerivedWorkForKind(ctx context.Context, kind codeanchor.DerivedKind, now time.Time, limit int) ([]codeanchor.DerivedWork, error) {
	if s.pendingForKind != nil {
		return s.pendingForKind(ctx, kind, now, limit)
	}
	return s.watcher.intelStore.PendingDerivedWorkForKind(ctx, kind, now, limit)
}

func (s *derivedScheduler) nextReadErrorBackoff(current time.Duration) time.Duration {
	initDelay := s.readBackoffInit
	if initDelay <= 0 {
		initDelay = derivedReadBackoffInit
	}
	maxDelay := s.readBackoffMax
	if maxDelay <= 0 {
		maxDelay = derivedReadBackoffMax
	}
	if current <= 0 {
		return min(initDelay, maxDelay)
	}
	return min(current*2, maxDelay)
}

func (s *derivedScheduler) nextRetryDelay(kinds []codeanchor.DerivedKind) (time.Duration, bool, error) {
	if s.retryDelayQuery != nil {
		return s.retryDelayQuery(kinds)
	}
	if len(kinds) == 0 || s.watcher == nil || s.watcher.intelStore == nil {
		return 0, false, nil
	}
	holders := strings.TrimSuffix(strings.Repeat("?,", len(kinds)), ",")
	args := make([]any, 0, len(kinds))
	for _, kind := range kinds {
		args = append(args, string(kind))
	}
	var retryAt sql.NullInt64
	err := s.watcher.intelStore.DB().QueryRowContext(s.ctx, fmt.Sprintf(`
		SELECT MIN(w.retry_at)
		FROM derived_work w
		WHERE w.ready = 1
		  AND w.kind IN (%s)
		  AND NOT EXISTS(SELECT 1 FROM derived_work p WHERE p.kind = w.kind AND p.ready = 0)
	`, holders), args...).Scan(&retryAt)
	if err != nil {
		return 0, false, err
	}
	if !retryAt.Valid {
		return 0, false, nil
	}
	wait := time.Until(time.UnixMilli(retryAt.Int64))
	if wait < 10*time.Millisecond {
		wait = 10 * time.Millisecond
	}
	return wait, true, nil
}

func (s *derivedScheduler) run() {
	defer close(s.done)
	// Only this loop owns the pauses. A new runtime retries the durable tickets
	// after the store has had a chance to migrate or repair its schema.
	paused := make(map[codeanchor.DerivedKind]bool)
	var errBackoff time.Duration
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-s.wake:
		}
		for {
			if s.ctx.Err() != nil {
				return
			}
			s.sweeps.Add(1)
			kinds := s.availableKinds(paused)
			ranWork := false
			readErr := false
			for _, kind := range kinds {
				work, err := s.pendingDerivedWorkForKind(s.ctx, kind, time.Now(), derivedGroupSize)
				if err != nil {
					if s.ctx.Err() != nil {
						return
					}
					readErr = true
					continue
				}
				var groups [][]codeanchor.DerivedWork
				var paths []codeanchor.DerivedWork
				for _, ticket := range work {
					if ticket.Path == "" {
						for scope := range s.single {
							if scope.Kind == kind {
								delete(s.single, scope)
							}
						}
					}
					if ticket.Path == "" || s.single[ticket.DerivedScope] == ticket.Generation {
						groups = append(groups, []codeanchor.DerivedWork{ticket})
						delete(s.single, ticket.DerivedScope)
					} else {
						delete(s.single, ticket.DerivedScope)
						paths = append(paths, ticket)
					}
				}
				if len(paths) > 0 {
					groups = append(groups, paths)
				}
				for _, group := range groups {
					if s.ctx.Err() != nil {
						return
					}
					ranWork = true
					s.mu.Lock()
					s.running = kind
					s.mu.Unlock()
					watcherEvent(s.ctx, slog.LevelInfo, "derived.pending", slog.Int("ready_tickets", len(group)))
					s.members = group
					err = s.execute(group...)
					s.mu.Lock()
					s.running = ""
					s.mu.Unlock()
					if isSchemaDriftError(err) {
						paused[kind] = true
						watcherEvent(s.ctx, slog.LevelError, "derived.paused", slog.String("domain", string(kind)), slog.String("reason_code", "schema_drift"))
						break
					}
					if err != nil && s.ctx.Err() == nil && len(s.members) > 0 {
						group = s.members
						failed := !errors.Is(err, errDerivedSuperseded) && !errors.Is(err, context.Canceled) && !errors.Is(err, lane.ErrPreempted)
						delay := time.Second
						if failed {
							attempt := 0
							for _, ticket := range group {
								attempt = max(attempt, ticket.Attempt)
							}
							delay = 250 * time.Millisecond << min(attempt, 10)
							if len(group) > 1 && errors.Is(err, embeddings.ErrInvalidInput) {
								for _, ticket := range group {
									s.single[ticket.DerivedScope] = ticket.Generation
								}
							}
						}
						_ = s.inLane(s.ctx, "derived_retry", func(ctx context.Context) error {
							return s.watcher.intelStore.RetryDerivedWorkBatch(ctx, group, time.Now().Add(delay), failed)
						})
					}
				}
			}
			if ranWork {
				if !readErr {
					errBackoff = 0
				}
				continue
			}
			// No immediately runnable tickets for available kinds. If any
			// delayed ticket exists or a transient DB read failed, wait on a
			// bounded timer; otherwise park purely event-driven with zero idle polling.
			wait, hasDelayed, err := s.nextRetryDelay(kinds)
			if err != nil {
				if s.ctx.Err() != nil {
					return
				}
				readErr = true
			}
			if readErr {
				errBackoff = s.nextReadErrorBackoff(errBackoff)
				if !hasDelayed || errBackoff < wait {
					wait = errBackoff
					hasDelayed = true
				}
			} else {
				errBackoff = 0
			}
			if hasDelayed {
				timer := time.NewTimer(wait)
				select {
				case <-s.ctx.Done():
					timer.Stop()
					return
				case <-s.wake:
					timer.Stop()
					errBackoff = 0
					continue
				case <-timer.C:
					continue
				}
			}
			break
		}
	}
}

func (s *derivedScheduler) inLane(parent context.Context, phase string, run func(context.Context) error) error {
	handle, _, err := s.watcher.lane.Submit(parent, lane.Request{Kind: lane.KindEmbedCycle, Run: func(ctx context.Context, _ *indexlock.Lease, _ lane.Reporter) (jobErr error) {
		ctx, finish := watchPhase(ctx, phase)
		defer func() {
			if panicked := recover(); panicked != nil {
				finish(errors.New("diagnostic boundary panicked"))
				panic(panicked)
			}
			finish(jobErr)
		}()
		defer watchDuration(parent, phase)()
		return run(ctx)
	}})
	if err != nil {
		return err
	}
	select {
	case <-parent.Done():
		handle.Cancel()
		<-handle.Done()
		return parent.Err()
	case <-handle.Done():
		return handle.Err()
	}
}

func (s *derivedScheduler) computeContext(parent context.Context) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				status := s.watcher.lane.Status()
				if status.JobKind == lane.KindExplicitIndex {
					cancel(lane.ErrPreempted)
					return
				}
			}
		}
	}()
	return ctx, func() { cancel(context.Canceled); <-done }
}

func (w *unifiedSemanticWatcher) closeDerived() {
	if w.derived != nil {
		w.derived.close()
	}
	if w.watcherDone != nil {
		<-w.watcherDone
	}
}
