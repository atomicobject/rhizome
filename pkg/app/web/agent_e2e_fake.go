//go:build e2efake

package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/pkg/app/agentchat/sessionmcp"
	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/harness/harnesstest"
)

func init() {
	agentHarnessOverride = newAgentE2EHarnesses
	// The e2e fixture vault is a fresh temporary folder that its views must
	// run from; trusting it in the person's own store would leave records behind.
	defaultRepositoryTrusted = func(string) (bool, error) { return true, nil }
}

func newAgentE2EHarnesses() map[harness.Kind]harness.Harness {
	return map[harness.Kind]harness.Harness{
		harness.KindCodex:  &agentE2EHarness{kind: harness.KindCodex},
		harness.KindClaude: &agentE2EHarness{kind: harness.KindClaude},
	}
}

type agentE2EHarness struct {
	mu      sync.Mutex
	kind    harness.Kind
	started int
}

// Status reports Claude Code ready and Codex signed out, so the journey can
// choose a model from either and see the sign-in notice.
func (h *agentE2EHarness) Status(context.Context) (harness.Status, error) {
	status := harness.Status{
		Kind: h.kind, Installed: true, LoggedIn: true, Version: "e2e-fake", Account: "fixture",
		Models: []harness.ModelOption{
			{ID: "fake-opus", DisplayName: "Fake Opus", Efforts: []string{"low", "high"}, Default: true},
			{ID: "fake-sonnet", DisplayName: "Fake Sonnet", Efforts: []string{"low", "high"}},
		},
		Capabilities: harness.Capabilities{
			SupportsAllowedTools: true, SupportsAllowForSession: true, SupportsUserInput: true,
			PermissionModes: []harness.PermissionMode{harness.PermissionAuto, harness.PermissionApprovalRequired},
		},
	}
	if h.kind == harness.KindCodex {
		status.LoggedIn, status.Account, status.LoginHint = false, "", "codex login"
		status.Models = []harness.ModelOption{{ID: "fake-sol", DisplayName: "Fake Sol", Efforts: []string{"low", "medium"}, DefaultEffort: "medium", Default: true}}
	}
	return status, nil
}

func (h *agentE2EHarness) StartSession(_ context.Context, options harness.SessionOptions) (harness.Session, error) {
	h.mu.Lock()
	h.started++
	id := fmt.Sprintf("e2e-%s-%d", h.kind, h.started)
	h.mu.Unlock()
	return newAgentE2ESession(id, options), nil
}

func (h *agentE2EHarness) Generate(context.Context, harness.GenerateRequest) (harness.GenerateResult, error) {
	return harness.GenerateResult{Output: json.RawMessage(`{}`)}, nil
}

func (h *agentE2EHarness) ListSkills(context.Context, string) ([]harness.Skill, error) {
	if h.kind == harness.KindCodex {
		return []harness.Skill{
			{Name: "codex-review", Description: "Codex-specific review workflow", Scope: "user"},
			{Name: "rhizome", Description: "Project Rhizome skill", Scope: "project"},
		}, nil
	}
	return []harness.Skill{
		{Name: "claude-review", Description: "Claude-specific review workflow", Scope: "user"},
		{Name: "rhizome", Description: "Project Rhizome skill", Scope: "project"},
	}, nil
}

type agentE2EApproval struct {
	requestID string
	decision  harness.Decision
}

type agentE2EAnswer struct {
	requestID string
	answer    string
}

type agentE2ESession struct {
	bridgeURL   string
	bridgeToken string
	answers     chan agentE2EAnswer
	mu          sync.Mutex
	id          string
	fake        *harnesstest.Session
	approvals   chan agentE2EApproval
	interrupt   chan struct{}
	stop        chan struct{}
	done        chan struct{}
	stopOnce    sync.Once
	turn        int
	active      int
	stopping    bool
}

func newAgentE2ESession(id string, options harness.SessionOptions) *agentE2ESession {
	fake := harnesstest.NewSession()
	fake.SessionID = id
	session := &agentE2ESession{
		id: id, fake: fake, approvals: make(chan agentE2EApproval, 4), answers: make(chan agentE2EAnswer, 1),
		interrupt: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{}),
	}
	for _, server := range options.MCPServers {
		if server.Name != sessionmcp.ServerName {
			continue
		}
		for _, assignment := range server.Env {
			key, value, _ := strings.Cut(assignment, "=")
			switch key {
			case sessionmcp.URLEnv:
				session.bridgeURL = value
			case sessionmcp.TokenFileEnv:
				session.bridgeToken, _ = sessionmcp.ReadToken(value)
			}
		}
	}
	return session
}

func (s *agentE2ESession) ID() string { return s.id }

func (s *agentE2ESession) SendTurn(ctx context.Context, prompt string) error {
	s.mu.Lock()
	if s.stopping {
		s.mu.Unlock()
		return context.Canceled
	}
	s.active++
	s.turn++
	turnID := fmt.Sprintf("turn-%d", s.turn)
	requestID := fmt.Sprintf("approval-%d", s.turn)
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.active--
		if s.stopping && s.active == 0 {
			close(s.done)
		}
		s.mu.Unlock()
	}()
	s.fake.Emit(harness.Event{Kind: harness.EventTurnStarted, SessionID: s.id, TurnID: turnID})
	if handled, err := s.runMarker(ctx, prompt, turnID, requestID); handled {
		return err
	}
	s.fake.Emit(harness.Event{
		Kind: harness.EventApprovalRequested, SessionID: s.id, TurnID: turnID, RequestID: requestID,
		Name: "Run command", Command: "printf pong", Reason: "The fake harness needs approval to respond.",
		Input: json.RawMessage(`{"command":"printf pong"}`),
	})
	select {
	case response := <-s.approvals:
		if response.requestID != requestID || response.decision == harness.DecisionDeny {
			s.fake.Emit(harness.Event{Kind: harness.EventTurnCompleted, SessionID: s.id, TurnID: turnID, Status: "declined"})
			return nil
		}
		s.fake.Emit(harness.Event{Kind: harness.EventCommandExecution, SessionID: s.id, TurnID: turnID, ItemID: "command-1", Command: "printf pong", Phase: harness.PhaseStarted})
		exitCode := 0
		s.fake.Emit(harness.Event{Kind: harness.EventCommandExecution, SessionID: s.id, TurnID: turnID, ItemID: "command-1", Command: "printf pong", Phase: harness.PhaseCompleted, ExitCode: &exitCode, Output: json.RawMessage(`"pong"`)})
		s.fake.Emit(harness.Event{Kind: harness.EventAssistantTextDelta, SessionID: s.id, TurnID: turnID, Text: "pong"})
		s.fake.Emit(harness.Event{Kind: harness.EventTokenUsage, SessionID: s.id, TurnID: turnID, Usage: harness.TokenUsage{InputTokens: 1, OutputTokens: 1, TotalTokens: 2}})
		s.fake.Emit(harness.Event{Kind: harness.EventTurnCompleted, SessionID: s.id, TurnID: turnID})
		return nil
	case <-s.interrupt:
		s.fake.Emit(harness.Event{Kind: harness.EventTurnCompleted, SessionID: s.id, TurnID: turnID, Status: "interrupted"})
		return nil
	case <-s.stop:
		return context.Canceled
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *agentE2ESession) SetModel(ctx context.Context, model, effort string) error {
	return s.fake.SetModel(ctx, model, effort)
}

func (s *agentE2ESession) Interrupt(ctx context.Context) error {
	if err := s.fake.Interrupt(ctx); err != nil {
		return err
	}
	select {
	case s.interrupt <- struct{}{}:
	default:
	}
	return nil
}

func (s *agentE2ESession) Respond(requestID string, decision harness.Decision) error {
	if err := s.fake.Respond(requestID, decision); err != nil {
		return err
	}
	s.approvals <- agentE2EApproval{requestID: requestID, decision: decision}
	return nil
}

func (s *agentE2ESession) Events() <-chan harness.Event { return s.fake.Events() }

func (s *agentE2ESession) Stop() error {
	s.stopOnce.Do(func() {
		s.mu.Lock()
		s.stopping = true
		close(s.stop)
		if s.active == 0 {
			close(s.done)
		}
		s.mu.Unlock()
		<-s.done
		_ = s.fake.Stop()
	})
	return nil
}

func (s *agentE2ESession) RespondUserInput(requestID string, answers []harness.UserInputAnswer) error {
	if len(answers) != 1 || len(answers[0].Answers) != 1 {
		return fmt.Errorf("expected one answer")
	}
	s.answers <- agentE2EAnswer{requestID: requestID, answer: answers[0].Answers[0]}
	return nil
}

// [e2e:delegate] starts Research notes and Check links, whose delayed answers
// are "Child result: <title>". [e2e:ask] asks "Which notes?" under Scope and
// replies "You chose <answer>". [e2e:child-ask] delegates that same question.
// [e2e:native] reports a native agent's start, one linked tool, and "Native done".
func (s *agentE2ESession) runMarker(ctx context.Context, prompt, turnID, requestID string) (bool, error) {
	complete := func(text, status string) {
		if text != "" {
			s.fake.Emit(harness.Event{Kind: harness.EventAssistantTextDelta, SessionID: s.id, TurnID: turnID, Text: text})
		}
		s.fake.Emit(harness.Event{Kind: harness.EventTurnCompleted, SessionID: s.id, TurnID: turnID, Status: status})
	}
	switch {
	case strings.Contains(prompt, "[e2e:delegate]"):
		for _, title := range []string{"Research notes", "Check links"} {
			if err := s.delegate(ctx, title, "[e2e:child-result] "+title); err != nil {
				return true, err
			}
		}
		complete("I delegated two tasks.", "")
	case strings.Contains(prompt, "[e2e:child-ask]"):
		if err := s.delegate(ctx, "Research notes", "[e2e:ask]"); err != nil {
			return true, err
		}
		complete("I delegated the research.", "")
	case strings.Contains(prompt, "[e2e:ask]"):
		return true, s.ask(ctx, turnID, requestID, complete)
	case strings.Contains(prompt, "[e2e:child-result]"):
		_, title, _ := strings.Cut(prompt, "[e2e:child-result]")
		timer := time.NewTimer(300 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-timer.C:
			complete("Child result: "+strings.TrimSpace(title), "")
		case <-s.interrupt:
			complete("", "interrupted")
		case <-s.stop:
			return true, context.Canceled
		case <-ctx.Done():
			return true, ctx.Err()
		}
	case strings.Contains(prompt, "[e2e:native]"):
		nativeID := turnID + "-native"
		s.fake.Emit(harness.Event{Kind: harness.EventSubagent, SessionID: s.id, TurnID: turnID, ItemID: nativeID,
			Phase: harness.PhaseStarted, Name: "Native explorer", Text: "Inspect notes"})
		s.fake.Emit(harness.Event{Kind: harness.EventToolCall, SessionID: s.id, TurnID: turnID, ItemID: "native-tool",
			ParentItemID: nativeID, Name: "Read", Phase: harness.PhaseCompleted})
		s.fake.Emit(harness.Event{Kind: harness.EventSubagent, SessionID: s.id, TurnID: turnID, ItemID: nativeID,
			Phase: harness.PhaseCompleted, Name: "Native explorer", Text: "Native done"})
		complete("Native work finished.", "")
	case strings.HasPrefix(prompt, "[Rhizome subagent results]"):
		complete("Subagent results received.", "")
	default:
		return false, nil
	}
	return true, nil
}

func (s *agentE2ESession) delegate(ctx context.Context, title, task string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	args, err := json.Marshal(map[string]string{"task": task, "title": title})
	if err != nil {
		return err
	}
	_, err = sessionmcp.Call(ctx, http.DefaultClient, s.bridgeURL, s.bridgeToken, sessionmcp.Request{Tool: "delegate_task", Arguments: args})
	return err
}

func (s *agentE2ESession) ask(ctx context.Context, turnID, requestID string, complete func(string, string)) error {
	s.fake.Emit(harness.Event{Kind: harness.EventUserInputRequested, SessionID: s.id, TurnID: turnID, RequestID: requestID,
		Phase: harness.PhaseStarted, Questions: []harness.UserInputQuestion{{
			ID: "scope", Header: "Scope", Question: "Which notes?",
			Options: []harness.UserInputOption{{Label: "All notes"}, {Label: "Only this note"}},
		}}})
	select {
	case answer := <-s.answers:
		if answer.requestID == requestID {
			complete("You chose "+answer.answer, "")
		}
	case <-s.approvals:
		complete("", "declined")
	case <-s.interrupt:
		complete("", "interrupted")
	case <-s.stop:
		return context.Canceled
	case <-ctx.Done():
		return ctx.Err()
	}
	return nil
}
