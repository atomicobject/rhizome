package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
)

// turnState is one turn's terminal result. finish records the first result
// and closes done, so SendTurn and every concurrent Interrupt observe it.
type turnState struct {
	done chan struct{}
	once sync.Once
	err  error
}

func (t *turnState) finish(err error) {
	t.once.Do(func() {
		t.err = err
		close(t.done)
	})
}

// finished reports whether the turn already has its result. The reader
// finishes a turn on its result frame, so an exit read after it finds it done.
func (t *turnState) finished() bool {
	select {
	case <-t.done:
		return true
	default:
		return false
	}
}

func (s *session) clearTurn(turn *turnState) {
	s.stateMu.Lock()
	if s.turn == turn {
		s.running, s.started, s.turnID, s.turn = false, false, "", nil
		s.steers, s.held = nil, nil
	}
	s.stateMu.Unlock()
	// A turn that ended without a result (a failed send) still releases its
	// interrupt waiters, so none of them times out and stops a later turn.
	turn.finish(nil)
}

func (s *session) cancelTurn(ctxErr error, turn *turnState) error {
	interruptCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	_ = s.sendInterrupt(interruptCtx, turn)
	cancel()
	timer := time.NewTimer(s.cancelTimeout)
	defer timer.Stop()
	select {
	case <-turn.done:
		// EOF fills done before it ends the lifetime; closure must win either way.
		if errors.Is(turn.err, harness.ErrTransportClosed) || s.lifetime.Err() != nil {
			return harness.Phase(harness.ErrTransportClosed, ctxErr)
		}
		return harness.Phase(harness.ErrTimeout, ctxErr)
	case <-s.lifetime.Done():
		return harness.Phase(harness.ErrTransportClosed, ctxErr)
	case <-timer.C:
		_ = s.Stop()
		return harness.Phase(harness.ErrTransportClosed, ctxErr)
	}
}

func (s *session) Interrupt(ctx context.Context) error {
	s.stateMu.Lock()
	turn := s.turn
	s.stateMu.Unlock()
	if turn == nil {
		return errors.New("no running turn")
	}
	if err := s.sendInterrupt(ctx, turn); err != nil {
		return err
	}
	timer := time.NewTimer(s.interruptTimeout)
	defer timer.Stop()
	select {
	case <-turn.done:
		return nil
	case <-ctx.Done():
		return harness.Phase(harness.ErrTimeout, ctx.Err())
	case <-s.lifetime.Done():
		return s.transportError()
	case <-timer.C:
		// ponytail: the turn can still finish, and a new one start, between
		// this check and Stop; that window is microseconds wide.
		select {
		case <-turn.done:
			return nil
		default:
		}
		_ = s.Stop()
		return harness.Phase(harness.ErrTimeout, errors.New("Claude did not end the turn after interrupt"))
	}
}

func (s *session) sendInterrupt(ctx context.Context, turn *turnState) error {
	s.stateMu.Lock()
	current := s.turn == turn
	seq := s.turnSeq.Load()
	s.stateMu.Unlock()
	if !current {
		return errors.New("no running turn")
	}
	// cancel_queued drops steers Claude has not read, which would otherwise
	// run as a turn of their own after the interrupted one.
	request, _ := json.Marshal(struct {
		Subtype      string `json:"subtype"`
		CancelQueued bool   `json:"cancel_queued"`
	}{Subtype: "interrupt", CancelQueued: true})
	if err := s.transport.Send(ctx, message{Type: "control_request", RequestID: fmt.Sprintf("interrupt-%d", seq), Request: request}); err != nil {
		return classifyError(ctx, harness.ErrTransportClosed, err)
	}
	return nil
}
