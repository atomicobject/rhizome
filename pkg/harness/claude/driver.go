package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/harness/internal/command"
	"github.com/atomicobject/rhizome/pkg/harness/internal/eventstream"
	"github.com/atomicobject/rhizome/pkg/harness/internal/versioncache"
)

const (
	turnCancelTimeout            = 5 * time.Second
	defaultShutdownTimeout       = 3 * time.Second
	shutdownApprovalWriteTimeout = 50 * time.Millisecond
)

type commandRunner interface {
	LookPath(string) (string, error)
	Run(context.Context, command.Spec) (command.Result, error)
}

type Driver struct {
	binary           string
	start            transportStarter
	runner           commandRunner
	interruptTimeout time.Duration
	cancelTimeout    time.Duration
	shutdownTimeout  time.Duration
	versions         versioncache.Cache
}

func New() *Driver {
	return &Driver{binary: "claude", start: startStdio, runner: command.OSRunner{Label: "claude command"}, interruptTimeout: turnCancelTimeout, cancelTimeout: turnCancelTimeout, shutdownTimeout: defaultShutdownTimeout}
}

func (d *Driver) StartSession(ctx context.Context, options harness.SessionOptions) (harness.Session, error) {
	if !supportedPermissionMode(options.PermissionMode) {
		return nil, harness.Phase(harness.ErrSpawn, fmt.Errorf("unsupported Claude permission mode %q", options.PermissionMode))
	}
	path, err := d.runner.LookPath(d.binary)
	if err != nil {
		return nil, harness.Phase(harness.ErrNotInstalled, err)
	}
	cwd := strings.TrimSpace(options.Cwd)
	if cwd == "" {
		cwd, err = os.Getwd()
		if err != nil {
			return nil, harness.Phase(harness.ErrSpawn, err)
		}
	}
	args, err := sessionArgs(options, cwd)
	if err != nil {
		return nil, harness.Phase(harness.ErrSpawn, err)
	}
	connection, err := d.start(ctx, path, args, cwd, sessionEnv(options))
	if err != nil {
		if isNotFound(err) {
			return nil, harness.Phase(harness.ErrNotInstalled, err)
		}
		return nil, harness.Phase(harness.ErrSpawn, err)
	}
	s := d.newSession(connection, true)
	s.model, s.effort = options.Model, options.Effort
	if _, err := s.initialize(ctx, "init-1"); err != nil {
		_ = s.Stop()
		return nil, err
	}
	return s, nil
}

func (d *Driver) newSession(connection transport, interactive bool) *session {
	lifetime, cancel := context.WithCancel(context.Background())
	s := &session{
		transport: connection, stream: eventstream.New(), lifetime: lifetime, cancel: cancel,
		interruptTimeout: d.interruptTimeout, cancelTimeout: d.cancelTimeout, shutdownTimeout: d.shutdownTimeout, responses: make(map[string]chan message),
		responseBacklog: make(map[string]message),
		pending:         make(map[string]pendingApproval), items: make(map[string]harness.EventKind),
		interactive: interactive, agents: make(map[string]*nativeAgent), taskItems: make(map[string]string), itemParents: make(map[string]string),
	}
	if s.interruptTimeout <= 0 {
		s.interruptTimeout = turnCancelTimeout
	}
	if s.cancelTimeout <= 0 {
		s.cancelTimeout = turnCancelTimeout
	}
	if s.shutdownTimeout <= 0 {
		s.shutdownTimeout = defaultShutdownTimeout
	}
	s.reader.Add(1)
	go s.readLoop()
	return s
}

type pendingApproval struct {
	request controlRequest
	event   harness.Event
}

type session struct {
	transport        transport
	stream           *eventstream.Stream
	lifetime         context.Context
	cancel           context.CancelFunc
	interruptTimeout time.Duration
	cancelTimeout    time.Duration
	shutdownTimeout  time.Duration
	interactive      bool

	stateMu         sync.Mutex
	dispatchMu      sync.Mutex // serializes backlog replay in SendTurn with readLoop dispatch
	stopped         bool
	terminalErr     error
	running         bool
	changingModel   bool // SetModel is waiting on Claude; no turn starts meanwhile
	started         bool
	sessionID       string
	turnID          string
	turn            *turnState
	responses       map[string]chan message
	responseBacklog map[string]message
	pending         map[string]pendingApproval
	items           map[string]harness.EventKind
	itemParents     map[string]string
	agents          map[string]*nativeAgent
	taskItems       map[string]string
	model           string
	effort          string
	// settingsUnknown: a stopped change may still land, so the next one resends both.
	settingsUnknown bool
	// canSteer: init advertised prompt lifecycles and an interrupt that
	// cancels queued prompts, so a steer is either read or provably dropped.
	canSteer bool
	// steers maps the uuid of each steer Claude holds unread to its caller's id.
	steers map[string]string
	// held is a result's turn completion, kept while a steer is still
	// queued: Claude answers that steer next, and that answer ends the turn.
	held       []harness.Event
	turnSeq    atomic.Int64
	controlSeq atomic.Int64
	reader     sync.WaitGroup
	stopOnce   sync.Once
	closeErr   error
}

func (s *session) ID() string {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	return s.sessionID
}

func (s *session) initialize(ctx context.Context, id string) (initializeResponse, error) {
	msg, err := s.roundTrip(ctx, id, initializeMessage(id), harness.ErrInitialize)
	if err != nil {
		return initializeResponse{}, err
	}
	var response initializeResponse
	if err := json.Unmarshal(msg.Response, &response); err != nil {
		return response, harness.Phase(harness.ErrDecode, err)
	}
	return response, nil
}

func (s *session) SendTurn(ctx context.Context, prompt string) error {
	if err := ctx.Err(); err != nil {
		return harness.Phase(harness.ErrTimeout, err)
	}
	s.dispatchMu.Lock()
	s.stateMu.Lock()
	if err := s.admission(); err != nil {
		s.stateMu.Unlock()
		s.dispatchMu.Unlock()
		return err
	}
	for id, kind := range s.items {
		if kind != harness.EventSubagent && s.itemParents[id] == "" {
			delete(s.items, id)
		}
	}
	s.running, s.started = true, false
	s.turnID = fmt.Sprintf("turn-%d", s.turnSeq.Add(1))
	turn := &turnState{done: make(chan struct{})}
	s.turn = turn
	s.stateMu.Unlock()
	defer s.clearTurn(turn)
	s.dispatchMu.Unlock()
	turnCtx, cancelTurnCtx := context.WithCancel(ctx)
	stopLifetimeCancel := context.AfterFunc(s.lifetime, cancelTurnCtx)
	defer func() {
		stopLifetimeCancel()
		cancelTurnCtx()
	}()
	if err := s.transport.Send(turnCtx, userMessage(prompt)); err != nil {
		if ctx.Err() != nil {
			return s.cancelTurn(ctx.Err(), turn)
		}
		if s.lifetime.Err() != nil {
			return s.transportError()
		}
		if errors.Is(err, io.ErrClosedPipe) || errors.Is(err, io.EOF) {
			return s.transportError()
		}
		return classifyError(turnCtx, harness.ErrTurnStart, err)
	}
	select {
	case <-turn.done:
		return turn.err
	case <-ctx.Done():
		return s.cancelTurn(ctx.Err(), turn)
	case <-s.lifetime.Done():
		// A turn that finished just before the exit keeps its result.
		if turn.finished() {
			return turn.err
		}
		return s.transportError()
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

func (s *session) Events() <-chan harness.Event { return s.stream.Events() }

func (s *session) readLoop() {
	defer s.reader.Done()
	for {
		msg, err := s.transport.Recv(s.lifetime)
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				s.fail(err)
			}
			return
		}
		s.dispatchMu.Lock()
		s.dispatch(msg)
		s.dispatchMu.Unlock()
	}
}

func (s *session) dispatch(msg message) {
	if msg.SessionID != "" {
		s.stateMu.Lock()
		s.sessionID = msg.SessionID
		s.stateMu.Unlock()
		s.transport.BindSessionID(msg.SessionID)
	}
	if msg.Type == "system" && msg.Subtype == "init" && msg.Version != "" {
		if err := checkMinimumVersion(msg.Version); err != nil {
			s.fail(err)
			return
		}
		s.stateMu.Lock()
		s.canSteer = slices.Contains(msg.Capabilities, "msg_lifecycle_v1") && slices.Contains(msg.Capabilities, "interrupt_cancel_queued_v1")
		s.stateMu.Unlock()
	}
	if msg.Type == "command_lifecycle" {
		s.steerLifecycle(msg.CommandUUID, msg.State)
		return
	}
	if msg.Type == "control_response" {
		var response struct {
			RequestID string `json:"request_id"`
		}
		if json.Unmarshal(msg.Response, &response) == nil {
			s.stateMu.Lock()
			waiter := s.responses[response.RequestID]
			if waiter == nil && (strings.HasPrefix(response.RequestID, "init-") || response.RequestID == "status-init") {
				s.responseBacklog[response.RequestID] = msg
			}
			s.stateMu.Unlock()
			if waiter != nil {
				waiter <- msg
				return
			}
			return
		}
	}
	if msg.Type == "control_request" {
		s.handleControlRequest(msg)
		return
	}
	if msg.Type == "control_cancel_request" {
		s.cancelApproval(msg.RequestID)
		return
	}
	if msg.Type == "result" && msg.Origin != nil && msg.Origin.Kind == "task-notification" {
		return
	}
	s.stateMu.Lock()
	isChild := msg.ParentToolUseID != ""
	if !s.running && !isChild && claudeTurnScoped(msg.Type) {
		s.stateMu.Unlock()
		s.emitDiagnostic(msg.RequestID, "discarded stale Claude message: "+msg.Type)
		return
	}
	turnID := s.turnID
	if s.running && !isChild && !s.started && (msg.Type == "stream_event" || msg.Type == "assistant") {
		s.started = true
		started := harness.Event{Kind: harness.EventTurnStarted, Phase: harness.PhaseStarted, SessionID: s.sessionID, TurnID: turnID, Status: "in_progress"}
		s.stream.Emit(started)
	}
	events, complete := s.mapSessionMessage(msg, turnID)
	turn := s.turn
	// Claude runs a queued steer right after any result, even a failed or
	// interrupted one, so the turn stays open until each is started or dropped.
	if complete && !isChild && len(s.steers) > 0 {
		var rest []harness.Event
		for _, event := range events {
			if event.Kind == harness.EventTurnCompleted || event.Kind == harness.EventError {
				s.held = append(s.held, event)
			} else {
				rest = append(rest, event)
			}
		}
		events, complete = rest, false
	}
	for _, event := range events {
		if event.Kind == harness.EventSubagent && taskTerminal(event.Phase) {
			s.cancelQuestionsLocked(event.ItemID, "Claude subagent ended")
		}
		if event.Kind == harness.EventTurnCompleted && !isChild {
			s.cancelQuestionsLocked("", "Claude turn ended")
		}
		s.stream.Emit(event)
	}
	if complete && !isChild && turn != nil {
		turn.finish(nil)
	}
	s.stateMu.Unlock()
}

func (s *session) handleControlRequest(msg message) {
	var request controlRequest
	if json.Unmarshal(msg.Request, &request) != nil {
		s.sendControlError(msg.RequestID, "invalid control request")
		s.emitDiagnostic(msg.RequestID, "could not decode Claude control request")
		return
	}
	if request.Subtype != "can_use_tool" {
		s.sendControlError(msg.RequestID, "unsupported control request: "+request.Subtype)
		s.emitDiagnostic(msg.RequestID, "unknown Claude control request: "+request.Subtype)
		return
	}
	if !s.interactive {
		_ = s.sendApproval(msg.RequestID, request, harness.DecisionDeny)
		return
	}
	var questions []harness.UserInputQuestion
	if request.ToolName == "AskUserQuestion" {
		questions = claudeQuestions(request.Input)
		if len(questions) == 0 {
			_ = s.sendApproval(msg.RequestID, request, harness.DecisionDeny)
			return
		}
	}
	s.stateMu.Lock()
	if s.stopped {
		s.stateMu.Unlock()
		_ = s.sendApproval(msg.RequestID, request, harness.DecisionDeny)
		return
	}
	if msg.ParentToolUseID == "" {
		msg.ParentToolUseID = request.ParentToolUseID
	}
	if msg.ParentToolUseID == "" {
		msg.ParentToolUseID = s.taskItems[request.AgentID]
	}
	if msg.ParentToolUseID == "" {
		msg.ParentToolUseID = s.itemParents[request.ToolUseID]
	}
	if questions != nil && msg.ParentToolUseID == "" && !s.running {
		s.stateMu.Unlock()
		_ = s.sendApproval(msg.RequestID, request, harness.DecisionDeny)
		return
	}
	event := approvalEvent(msg, request, s.eventTurnID(msg.ParentToolUseID))
	if event.SessionID == "" {
		event.SessionID = s.sessionID
	}
	if questions != nil {
		event.Kind, event.Questions = harness.EventUserInputRequested, questions
		event.Input, event.AllowForSession = nil, false
	}
	s.pending[msg.RequestID] = pendingApproval{request: request, event: event}
	s.stream.Emit(event)
	s.stateMu.Unlock()
}

func (s *session) cancelApproval(requestID string) {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	if pending, ok := s.pending[requestID]; ok {
		delete(s.pending, requestID)
		s.emitRequestCancelled(pending.event, "Claude withdrew the request")
	}
}

func (s *session) sendApproval(id string, request controlRequest, decision harness.Decision) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return s.transport.Send(ctx, approvalResponse(id, request, decision))
}

func (s *session) sendApprovalDuringStop(parent context.Context, id string, request controlRequest) error {
	ctx, cancel := context.WithTimeout(parent, shutdownApprovalWriteTimeout)
	defer cancel()
	return s.transport.Send(ctx, approvalResponse(id, request, harness.DecisionDeny))
}

func (s *session) sendControlError(id, text string) {
	response, _ := json.Marshal(map[string]any{"subtype": "error", "request_id": id, "error": text})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := s.transport.Send(ctx, message{Type: "control_response", Response: response}); err != nil {
		s.emitDiagnostic(id, fmt.Sprintf("could not reply to Claude control request: %v", err))
	}
}

func (s *session) emitDiagnostic(requestID, text string) {
	s.emit(harness.Event{Kind: harness.EventDiagnostic, Phase: harness.PhaseFailed, SessionID: s.ID(), RequestID: requestID, Text: text})
}

func (s *session) emit(event harness.Event) {
	if event.SessionID == "" {
		event.SessionID = s.ID()
	}
	s.stream.Emit(event)
}

func validDecision(decision harness.Decision) bool {
	return decision == harness.DecisionAllow || decision == harness.DecisionDeny || decision == harness.DecisionAllowForSession
}

func supportedPermissionMode(mode harness.PermissionMode) bool {
	return mode == "" || mode == harness.PermissionAuto || mode == harness.PermissionApprovalRequired || mode == harness.PermissionAutoAcceptEdits || mode == harness.PermissionFullAccess
}

func claudeTurnScoped(messageType string) bool {
	return messageType == "result" || messageType == "stream_event" || messageType == "assistant" || messageType == "user"
}

func classifyError(ctx context.Context, phase, err error) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(ctx.Err(), context.Canceled) {
		return harness.Phase(harness.ErrTimeout, ctx.Err())
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrClosedPipe) {
		return harness.Phase(harness.ErrTransportClosed, err)
	}
	return harness.Phase(phase, err)
}
