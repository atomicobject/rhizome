package antigravity

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
)

func (s *session) Respond(requestID string, decision harness.Decision) error {
	if decision != harness.DecisionAllow && decision != harness.DecisionDeny && decision != harness.DecisionAllowForSession {
		return fmt.Errorf("invalid approval decision %q", decision)
	}
	s.mu.Lock()
	permission, ok := s.pending[requestID]
	delete(s.pending, requestID)
	s.mu.Unlock()
	if !ok {
		return fmt.Errorf("approval request %q not found", requestID)
	}
	ctx, cancel := context.WithTimeout(s.lifetime, 2*time.Second)
	defer cancel()
	return s.answer(ctx, permission, decision)
}

// answer replies to a permission request with the option that matches the
// decision, or "cancelled" for an empty decision or when none matches.
func (s *session) answer(ctx context.Context, permission pendingPermission, decision harness.Decision) error {
	var kinds []string
	switch decision {
	case harness.DecisionAllow:
		// Never widen a one-time allow to a standing one.
		kinds = []string{"allow_once"}
	case harness.DecisionAllowForSession:
		kinds = []string{"allow_always", "allow_once"}
	case harness.DecisionDeny:
		kinds = []string{"reject_once", "reject_always"}
	}
	var outcome permissionOutcome
	outcome.Outcome.Outcome = "cancelled"
	for _, kind := range kinds {
		if option := findOption(permission.options, kind); option != "" {
			outcome.Outcome.Outcome, outcome.Outcome.OptionID = "selected", option
			break
		}
	}
	encoded, _ := json.Marshal(outcome)
	return s.transport.Send(ctx, rpcMessage{JSONRPC: "2.0", ID: permission.id, Result: encoded})
}

// answerLater answers "cancelled" within a short bound, for a request the
// turn no longer waits on.
func (s *session) answerLater(permission pendingPermission) {
	ctx, cancel := context.WithTimeout(s.lifetime, 2*time.Second)
	defer cancel()
	_ = s.answer(ctx, permission, "")
}

func findOption(options []permissionOption, kind string) string {
	for _, option := range options {
		if option.Kind == kind {
			return option.OptionID
		}
	}
	return ""
}

func (s *session) takePending() map[string]pendingPermission {
	pending := s.pending
	s.pending = make(map[string]pendingPermission)
	return pending
}

func (s *session) handleRequest(message rpcMessage) {
	var request permissionRequest
	if message.Method != "session/request_permission" || json.Unmarshal(message.Params, &request) != nil {
		s.emitDiagnostic("unsupported Antigravity request: " + message.Method)
		encoded := rpcMessage{JSONRPC: "2.0", ID: message.ID, Error: &rpcError{Code: -32601, Message: "method not supported"}}
		ctx, cancel := context.WithTimeout(s.lifetime, 2*time.Second)
		_ = s.transport.Send(ctx, encoded)
		cancel()
		return
	}
	permission := pendingPermission{id: append(json.RawMessage(nil), message.ID...), options: request.Options}
	ctx, cancel := context.WithTimeout(s.lifetime, 2*time.Second)
	defer cancel()
	requestID := displayID(message.ID)
	s.mu.Lock()
	if s.stopped || !s.running || s.cancelling {
		s.mu.Unlock()
		_ = s.answer(ctx, permission, "")
		return
	}
	if s.autoApproved(request.ToolCall) {
		s.mu.Unlock()
		_ = s.answer(ctx, permission, harness.DecisionAllow)
		return
	}
	s.pending[requestID] = permission
	sessionID, turnID := s.sessionID, s.turnID
	s.mu.Unlock()
	call := request.ToolCall
	event := harness.Event{
		Kind: harness.EventApprovalRequested, Phase: harness.PhaseStarted, SessionID: sessionID, TurnID: turnID,
		ItemID: call.ToolCallID, RequestID: requestID, Name: toolName(call), Command: commandLine(call), Paths: locationPaths(call),
		AllowForSession: findOption(request.Options, "allow_always") != "", Input: append(json.RawMessage(nil), call.RawInput...),
	}
	s.emit(event)
}

// autoApproved reports a call to an MCP tool the caller pre-approved. agy
// names those calls mcp_<server>_<tool>.
func (s *session) autoApproved(call toolCall) bool {
	for _, server := range s.options.MCPServers {
		for _, tool := range server.AutoApproveTools {
			if call.Name == "mcp_"+server.Name+"_"+tool {
				return true
			}
		}
	}
	return false
}

// RespondUserInput: not yet wired for this harness.
func (s *session) RespondUserInput(string, []harness.UserInputAnswer) error {
	return harness.ErrUnsupported
}
