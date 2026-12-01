package claude

import (
	"context"
	"errors"

	"github.com/atomicobject/rhizome/pkg/harness"
)

func (s *session) Stop() error {
	s.stopOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), s.shutdownTimeout)
		defer cancel()
		s.stateMu.Lock()
		s.stopped = true
		pending := s.pending
		s.pending = make(map[string]pendingApproval)
		for _, request := range pending {
			s.emitRequestCancelled(request.event, "Claude session stopped")
		}
		s.stateMu.Unlock()
		s.denyPending(ctx, pending)
		s.cancel()
		s.closeErr = s.transport.Close(ctx)
		waitReader(ctx, &s.reader)
		s.stream.Close()
	})
	return s.closeErr
}

func (s *session) fail(err error) {
	s.stateMu.Lock()
	if !s.stopped {
		s.stopped, s.terminalErr = true, err
	}
	turn, turnID, sessionID := s.turn, s.turnID, s.sessionID
	pending := s.pending
	s.pending = make(map[string]pendingApproval)
	for _, request := range pending {
		s.emitRequestCancelled(request.event, "Claude transport closed")
	}
	s.stateMu.Unlock()
	// A process that exits between turns, as on shutdown, failed no turn;
	// the next message starts a new one.
	if turn != nil && !turn.finished() {
		turn.finish(harness.Phase(harness.ErrTransportClosed, err))
		s.stream.Emit(harness.Event{Kind: harness.EventError, Phase: harness.PhaseFailed, SessionID: sessionID, TurnID: turnID, Text: err.Error()})
	}
	s.cancel()
	ctx, cancel := context.WithTimeout(context.Background(), s.shutdownTimeout)
	s.denyPending(ctx, pending)
	_ = s.transport.Close(ctx)
	cancel()
	s.stream.Abort()
}

func (s *session) transportError() error {
	s.stateMu.Lock()
	err := s.terminalErr
	s.stateMu.Unlock()
	if err == nil {
		err = errors.New("session stopped")
	}
	return harness.Phase(harness.ErrTransportClosed, err)
}

func waitReader(ctx context.Context, reader interface{ Wait() }) {
	done := make(chan struct{})
	go func() {
		reader.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

func (s *session) denyPending(ctx context.Context, pending map[string]pendingApproval) {
	denialCtx, cancel := context.WithTimeout(ctx, s.shutdownTimeout/2)
	defer cancel()
	for id, approval := range pending {
		if denialCtx.Err() != nil {
			break
		}
		_ = s.sendApprovalDuringStop(denialCtx, id, approval.request)
	}
}
