package antigravity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/harness/internal/command"
	"github.com/atomicobject/rhizome/pkg/harness/internal/eventstream"
	"github.com/atomicobject/rhizome/pkg/harness/internal/jsonstdio"
)

const (
	turnCancelTimeout      = 5 * time.Second
	defaultShutdownTimeout = 3 * time.Second
	stopWriteTimeout       = 50 * time.Millisecond
)

type transport interface {
	Send(context.Context, rpcMessage) error
	Recv(context.Context) (rpcMessage, error)
	BindSessionID(string)
	Close(context.Context) error
}

type transportStarter func(context.Context, string, []string, string, []string) (transport, error)

type commandRunner interface {
	LookPath(string) (string, error)
	Run(context.Context, command.Spec) (command.Result, error)
}

type Driver struct {
	binary          string
	start           transportStarter
	runner          commandRunner
	cancelTimeout   time.Duration
	shutdownTimeout time.Duration
}

func New() *Driver {
	return &Driver{binary: "agy", start: startStdio, runner: command.OSRunner{Label: "agy command"}, cancelTimeout: turnCancelTimeout, shutdownTimeout: defaultShutdownTimeout}
}

func startStdio(ctx context.Context, binary string, args []string, cwd string, env []string) (transport, error) {
	return jsonstdio.Start[rpcMessage](ctx, "antigravity", binary, args, cwd, env)
}

func isNotFound(err error) bool {
	return errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist)
}

// sessionModes maps permission modes to ACP session modes. Full access is a
// launch flag instead, and approval-required is the agent's default mode.
var sessionModes = map[harness.PermissionMode]string{
	harness.PermissionAuto:            "auto",
	harness.PermissionAutoAcceptEdits: "accept-edits",
}

func (d *Driver) StartSession(ctx context.Context, options harness.SessionOptions) (harness.Session, error) {
	switch options.PermissionMode {
	case "", harness.PermissionApprovalRequired, harness.PermissionAuto, harness.PermissionAutoAcceptEdits, harness.PermissionFullAccess:
	default:
		return nil, harness.Phase(harness.ErrSpawn, fmt.Errorf("unsupported Antigravity permission mode %q", options.PermissionMode))
	}
	if len(options.AllowedTools) > 0 || len(options.DisallowedTools) > 0 {
		return nil, harness.Phase(harness.ErrSpawn, errors.New("antigravity cannot enforce AllowedTools/DisallowedTools"))
	}
	servers, err := mcpServers(options.MCPServers)
	if err != nil {
		return nil, harness.Phase(harness.ErrSpawn, err)
	}
	path, err := d.runner.LookPath(d.binary)
	if err != nil {
		return nil, harness.Phase(harness.ErrNotInstalled, err)
	}
	cwd := strings.TrimSpace(options.Cwd)
	if cwd == "" {
		if cwd, err = os.Getwd(); err != nil {
			return nil, harness.Phase(harness.ErrSpawn, err)
		}
	}
	args := []string{"acp"}
	if options.PermissionMode == harness.PermissionFullAccess {
		args = append(args, "--dangerously-skip-permissions")
	}
	connection, err := d.start(ctx, path, args, cwd, options.Env)
	if err != nil {
		if isNotFound(err) {
			return nil, harness.Phase(harness.ErrNotInstalled, err)
		}
		return nil, harness.Phase(harness.ErrSpawn, err)
	}
	s := newSession(connection, options, d.cancelTimeout, d.shutdownTimeout)
	if err := s.open(ctx, cwd, servers); err != nil {
		_ = s.Stop()
		return nil, s.preferTerminal(err)
	}
	return s, nil
}

func mcpServers(servers []harness.MCPServer) ([]mcpServer, error) {
	encoded := make([]mcpServer, 0, len(servers))
	seen := make(map[string]bool, len(servers))
	for _, server := range servers {
		if strings.TrimSpace(server.Name) == "" || strings.TrimSpace(server.Command) == "" {
			return nil, errors.New("MCP servers need a name and a command")
		}
		if seen[server.Name] {
			return nil, fmt.Errorf("duplicate MCP server %q", server.Name)
		}
		seen[server.Name] = true
		env, err := server.Environment()
		if err != nil {
			return nil, fmt.Errorf("MCP server %q: %w", server.Name, err)
		}
		entry := mcpServer{Name: server.Name, Command: server.Command, Args: append([]string{}, server.Args...), Env: []envEntry{}}
		for name, value := range env {
			entry.Env = append(entry.Env, envEntry{Name: name, Value: value})
		}
		encoded = append(encoded, entry)
	}
	return encoded, nil
}

type pendingPermission struct {
	id      json.RawMessage
	options []permissionOption
}

type session struct {
	transport       transport
	options         harness.SessionOptions
	stream          *eventstream.Stream
	lifetime        context.Context
	cancel          context.CancelFunc
	cancelTimeout   time.Duration
	shutdownTimeout time.Duration
	nextID          atomic.Int64
	reader          sync.WaitGroup
	stopOnce        sync.Once
	closeErr        error

	mu          sync.Mutex
	stopped     bool
	terminalErr error
	sessionID   string
	model       string
	effort      string
	running     bool
	turnSeq     int
	turnID      string
	messageSeq  int
	messageOpen bool
	tools       map[string]toolCall
	pending     map[string]pendingPermission
	responses   map[string]chan rpcMessage
	// backlog holds a response read before its request registered a waiter.
	backlog map[string]rpcMessage
}

func newSession(connection transport, options harness.SessionOptions, cancelTimeout, shutdownTimeout time.Duration) *session {
	lifetime, cancel := context.WithCancel(context.Background())
	s := &session{
		transport: connection, options: options, stream: eventstream.New(), lifetime: lifetime, cancel: cancel,
		cancelTimeout: cancelTimeout, shutdownTimeout: shutdownTimeout,
		tools: make(map[string]toolCall), pending: make(map[string]pendingPermission), responses: make(map[string]chan rpcMessage),
		backlog: make(map[string]rpcMessage),
	}
	s.reader.Add(1)
	go s.readLoop()
	return s
}

// open initializes the agent, then starts or resumes its session and applies
// the permission mode, model, and effort.
func (s *session) open(ctx context.Context, cwd string, servers []mcpServer) error {
	var initialized initializeResponse
	if err := s.request(ctx, harness.ErrInitialize, "initialize", initializeParams{
		ProtocolVersion:    1,
		ClientCapabilities: clientCapabilities{},
		ClientInfo:         clientInfo{Name: "rhizome", Title: "Rhizome", Version: "dev"},
	}, &initialized); err != nil {
		return err
	}
	params := sessionParams{Cwd: cwd, MCPServers: servers}
	if instructions := strings.TrimSpace(s.options.Instructions); instructions != "" {
		params.Meta = &sessionMeta{}
		params.Meta.Antigravity.SystemPrompt.Append = instructions
	}
	var opened sessionResponse
	var err error
	if s.options.Resume != "" {
		params.SessionID = s.options.Resume
		err = s.request(ctx, harness.ErrThreadStart, "session/resume", params, &opened)
		if err == nil && opened.SessionID == "" {
			opened.SessionID = s.options.Resume
		}
		if err != nil && unreadableSession(err) {
			params.SessionID, err = "", nil
		}
	}
	if params.SessionID == "" {
		err = s.request(ctx, harness.ErrThreadStart, "session/new", params, &opened)
	}
	if err != nil {
		return err
	}
	if opened.SessionID == "" {
		return harness.Phase(harness.ErrThreadStart, errors.New("response did not include sessionId"))
	}
	s.mu.Lock()
	s.sessionID = opened.SessionID
	s.mu.Unlock()
	s.transport.BindSessionID(opened.SessionID)
	if mode := sessionModes[s.options.PermissionMode]; mode != "" {
		if err := s.request(ctx, harness.ErrThreadStart, "session/set_mode", setModeParams{SessionID: opened.SessionID, ModeID: mode}, nil); err != nil {
			return err
		}
	}
	return s.applyModel(ctx, harness.ErrThreadStart, s.options.Model, s.options.Effort)
}

func unreadableSession(err error) bool {
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "failed to read session") || strings.Contains(message, "not found")
}

func (s *session) ID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessionID
}

// SetModel sets the model family and thinking level from the next turn on.
// An empty value keeps the session's current one.
func (s *session) SetModel(ctx context.Context, model, effort string) error {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return harness.Phase(harness.ErrTransportClosed, errors.New("session stopped"))
	}
	if s.running {
		s.mu.Unlock()
		return harness.Phase(harness.ErrTurnStart, errors.New("turn already running"))
	}
	s.mu.Unlock()
	return s.applyModel(ctx, harness.ErrTurnStart, model, effort)
}

// applyModel sends only the values that changed. The model goes first,
// since a model change can change the thinking levels on offer.
func (s *session) applyModel(ctx context.Context, phase error, model, effort string) error {
	s.mu.Lock()
	sessionID, currentModel, currentEffort := s.sessionID, s.model, s.effort
	s.mu.Unlock()
	for _, change := range []struct{ id, value, current string }{{"model", model, currentModel}, {"thought_level", effort, currentEffort}} {
		if change.value == "" || change.value == change.current {
			continue
		}
		if err := s.request(ctx, phase, "session/set_config_option", setConfigParams{SessionID: sessionID, ConfigID: change.id, Value: change.value}, nil); err != nil {
			return err
		}
		s.mu.Lock()
		if change.id == "model" {
			s.model = change.value
		} else {
			s.effort = change.value
		}
		s.mu.Unlock()
	}
	return nil
}

func (s *session) SendTurn(ctx context.Context, prompt string) error {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return harness.Phase(harness.ErrTransportClosed, errors.New("session stopped"))
	}
	if s.running {
		s.mu.Unlock()
		return harness.Phase(harness.ErrTurnStart, errors.New("turn already running"))
	}
	s.running = true
	s.turnSeq++
	s.turnID = fmt.Sprintf("turn-%d", s.turnSeq)
	s.messageOpen = false
	clear(s.tools)
	sessionID, turnID := s.sessionID, s.turnID
	s.mu.Unlock()
	s.emit(harness.Event{Kind: harness.EventTurnStarted, Phase: harness.PhaseStarted, SessionID: sessionID, TurnID: turnID, Status: "in_progress"})

	// The prompt request lives as long as the session: canceling the caller's
	// context cancels the turn through session/cancel, whose prompt response
	// still ends it.
	type promptResult struct {
		response promptResponse
		err      error
	}
	done := make(chan promptResult, 1)
	go func() {
		var response promptResponse
		err := s.request(s.lifetime, harness.ErrTurnStart, "session/prompt", promptParams{
			SessionID: sessionID, Prompt: []contentBlock{{Type: "text", Text: prompt}},
		}, &response)
		done <- promptResult{response, err}
	}()
	select {
	case result := <-done:
		return s.finishTurn(sessionID, turnID, result.response, result.err)
	case <-ctx.Done():
	}
	_ = s.Interrupt(context.Background())
	timer := time.NewTimer(s.cancelTimeout)
	defer timer.Stop()
	select {
	case result := <-done:
		if err := s.finishTurn(sessionID, turnID, result.response, result.err); err != nil {
			return harness.Phase(harness.ErrTransportClosed, ctx.Err())
		}
		return harness.Phase(harness.ErrTimeout, ctx.Err())
	case <-timer.C:
		s.endTurn()
		_ = s.Stop()
		return harness.Phase(harness.ErrTransportClosed, ctx.Err())
	}
}

// endTurn lets the next turn start. It runs before the completion event, so
// a caller that starts a turn as soon as it sees one is not refused.
func (s *session) endTurn() {
	s.mu.Lock()
	s.running = false
	s.mu.Unlock()
}

func (s *session) finishTurn(sessionID, turnID string, response promptResponse, err error) error {
	s.endTurn()
	if err != nil {
		if s.lifetime.Err() != nil {
			return s.transportError()
		}
		return err
	}
	usage := harness.TokenUsage{
		InputTokens: response.Usage.InputTokens, CachedInputTokens: response.Usage.CachedReadTokens,
		OutputTokens: response.Usage.OutputTokens, ReasoningOutputTokens: response.Usage.ThoughtTokens,
		TotalTokens: response.Usage.TotalTokens, CacheWriteInputTokens: response.Usage.CachedWriteTokens,
	}
	if usage != (harness.TokenUsage{}) {
		s.emit(harness.Event{Kind: harness.EventTokenUsage, SessionID: sessionID, TurnID: turnID, Usage: usage})
	}
	status, phase := "completed", harness.PhaseCompleted
	if response.StopReason == "cancelled" {
		status, phase = "interrupted", harness.PhaseDeclined
	}
	s.emit(harness.Event{Kind: harness.EventTurnCompleted, SessionID: sessionID, TurnID: turnID, Status: status, Phase: phase, Reason: response.StopReason})
	return nil
}

// Interrupt sends session/cancel. ACP requires the client to answer every
// pending permission request with "cancelled" once it cancels.
func (s *session) Interrupt(ctx context.Context) error {
	s.mu.Lock()
	sessionID, running := s.sessionID, s.running
	pending := s.takePending()
	s.mu.Unlock()
	if !running || sessionID == "" {
		return errors.New("no running turn")
	}
	for requestID, permission := range pending {
		_ = s.answer(ctx, permission, "")
		s.emit(harness.Event{Kind: harness.EventApprovalRequested, Phase: harness.PhaseCancelled, SessionID: sessionID, RequestID: requestID})
	}
	return s.notify(ctx, "session/cancel", cancelParams{SessionID: sessionID})
}

func (s *session) Events() <-chan harness.Event { return s.stream.Events() }
