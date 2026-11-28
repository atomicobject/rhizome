package antigravity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"github.com/atomicobject/rhizome/pkg/harness"
)

func (s *session) Stop() error {
	s.stopOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), s.shutdownTimeout)
		defer cancel()
		s.mu.Lock()
		s.stopped = true
		pending := s.takePending()
		s.mu.Unlock()
		// Answers get at most half the deadline, leaving time to reap the child.
		answers, stopAnswers := context.WithTimeout(ctx, s.shutdownTimeout/2)
		for _, permission := range pending {
			if answers.Err() != nil {
				break
			}
			writeCtx, cancelWrite := context.WithTimeout(answers, stopWriteTimeout)
			_ = s.answer(writeCtx, permission, "")
			cancelWrite()
		}
		stopAnswers()
		s.cancel()
		s.closeErr = s.transport.Close(ctx)
		waitReader(ctx, &s.reader)
		s.stream.Close()
	})
	return s.closeErr
}

// fail ends the session after the transport failed. An exit between turns is
// not an error the person needs to see: the next message starts a new
// process and resumes the conversation.
func (s *session) fail(err error) {
	s.mu.Lock()
	if !s.stopped {
		s.stopped = true
		s.terminalErr = err
	}
	sessionID, turnID, running, done := s.sessionID, s.turnID, s.running, s.turnDone
	s.pending = make(map[string]pendingPermission)
	s.mu.Unlock()
	if running {
		s.emit(harness.Event{Kind: harness.EventError, Phase: harness.PhaseFailed, SessionID: sessionID, TurnID: turnID, Text: err.Error()})
	}
	if done != nil {
		s.endTurn(done)
		done <- harness.Phase(harness.ErrTransportClosed, err)
	}
	s.cancel()
	ctx, cancel := context.WithTimeout(context.Background(), s.shutdownTimeout)
	_ = s.transport.Close(ctx)
	cancel()
	s.stream.Abort()
}

func (s *session) preferTerminal(err error) error {
	if !errors.Is(err, harness.ErrTransportClosed) {
		return err
	}
	s.mu.Lock()
	terminal := s.terminalErr
	s.mu.Unlock()
	if terminal == nil {
		return err
	}
	return harness.Phase(harness.ErrTransportClosed, terminal)
}

func (s *session) transportError() error {
	s.mu.Lock()
	err := s.terminalErr
	s.mu.Unlock()
	if err == nil {
		err = errors.New("session stopped")
	}
	return harness.Phase(harness.ErrTransportClosed, err)
}

func (s *session) request(ctx context.Context, phase error, method string, params, result any) error {
	encoded, err := json.Marshal(params)
	if err != nil {
		return harness.Phase(harness.ErrDecode, err)
	}
	id := json.RawMessage(fmt.Sprintf("%d", s.nextID.Add(1)))
	response := make(chan rpcMessage, 1)
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return s.transportError()
	}
	s.responses[string(id)] = response
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.responses, string(id))
		s.mu.Unlock()
	}()
	if err := s.transport.Send(ctx, rpcMessage{JSONRPC: "2.0", ID: id, Method: method, Params: encoded}); err != nil {
		return classifyError(ctx, phase, err)
	}
	var message rpcMessage
	select {
	case message = <-response:
	case <-ctx.Done():
		return classifyError(ctx, phase, ctx.Err())
	case <-s.lifetime.Done():
		// The reader delivers a response before it ends the lifetime.
		select {
		case message = <-response:
		default:
			return s.transportError()
		}
	}
	if message.Error != nil {
		return harness.Phase(phase, fmt.Errorf("%s: %w", method, message.Error))
	}
	if result != nil && len(message.Result) > 0 && string(message.Result) != "null" {
		if err := json.Unmarshal(message.Result, result); err != nil {
			return harness.Phase(harness.ErrDecode, err)
		}
	}
	return nil
}

func (s *session) notify(ctx context.Context, method string, params any) error {
	encoded, err := json.Marshal(params)
	if err != nil {
		return harness.Phase(harness.ErrDecode, err)
	}
	return s.transport.Send(ctx, rpcMessage{JSONRPC: "2.0", Method: method, Params: encoded})
}

func classifyError(ctx context.Context, phase, err error) error {
	if ctx.Err() != nil {
		return harness.Phase(harness.ErrTimeout, ctx.Err())
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrClosedPipe) {
		return harness.Phase(harness.ErrTransportClosed, err)
	}
	return harness.Phase(phase, err)
}

func (s *session) readLoop() {
	defer s.reader.Done()
	for {
		message, err := s.transport.Recv(s.lifetime)
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				s.fail(err)
			}
			return
		}
		switch {
		case message.Method != "" && len(message.ID) > 0:
			s.handleRequest(message)
		case message.Method == "session/update":
			s.handleUpdate(message.Params)
		case message.Method != "":
			s.emitDiagnostic("unknown Antigravity notification: " + message.Method)
		default:
			s.mu.Lock()
			prompt := s.promptID != "" && s.promptID == string(message.ID)
			waiter := s.responses[string(message.ID)]
			s.mu.Unlock()
			if prompt {
				s.completeTurn(message)
			} else if waiter != nil {
				waiter <- message
			}
		}
	}
}

func (s *session) emit(event harness.Event) { s.stream.Emit(event) }

func (s *session) emitDiagnostic(text string) {
	s.emit(harness.Event{Kind: harness.EventDiagnostic, Phase: harness.PhaseFailed, Text: text})
}

func displayID(id json.RawMessage) string {
	var text string
	if json.Unmarshal(id, &text) == nil {
		return text
	}
	return string(id)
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
