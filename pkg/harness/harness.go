// Package harness defines the process-independent boundary for coding agents.
package harness

import (
	"context"
	"encoding/json"
	"time"
)

type Kind string

const (
	KindCodex       Kind = "codex"
	KindClaude      Kind = "claude"
	KindAntigravity Kind = "antigravity"
)

type Harness interface {
	Status(context.Context) (Status, error)
	StartSession(context.Context, SessionOptions) (Session, error)
	Generate(context.Context, GenerateRequest) (GenerateResult, error)
}

type Session interface {
	ID() string
	SendTurn(context.Context, string) error
	// SetModel switches the model and reasoning effort from the next turn on,
	// and fails while a turn runs. An empty value asks for the CLI's default:
	// Claude Code restores it, while Codex keeps the session's current value,
	// so callers pass a concrete model and effort when they know one.
	SetModel(ctx context.Context, model, effort string) error
	Interrupt(context.Context) error
	Respond(string, Decision) error
	// RespondUserInput answers a pending user-input-requested event. Respond
	// with DecisionDeny declines a pending question instead, so shutdown and
	// timeout paths stay uniform across approvals and questions.
	RespondUserInput(requestID string, answers []UserInputAnswer) error
	Events() <-chan Event
	Stop() error
}

// Steerer is a Session that can add a person's message to its running turn.
type Steerer interface {
	// Steer sends text into the running turn under id. It fails with
	// ErrSteerRefused when no running turn can take it: none has started, it
	// ended, or the CLI refuses to steer it. Success means the CLI took the
	// text, and an EventSteer with id in ItemID reports that the agent read it.
	// A steer still unread when its turn ends was never read and never will be.
	// ErrTimeout means the CLI may have taken it; an EventSteer or the turn's
	// end tells.
	Steer(ctx context.Context, id, text string) error
}

type SessionOptions struct {
	// Env adds per-session variables to the inherited process environment.
	Env             []string
	Instructions    string
	AllowedTools    []string
	DisallowedTools []string
	PermissionMode  PermissionMode
	MCPServers      []MCPServer
	// UserMCPConfig loads the person's own MCP servers (user, project,
	// plugin, and connector configuration) alongside MCPServers. Zero keeps
	// Claude Code on a strict configuration holding only MCPServers. Codex
	// app-server always loads the person's config.toml servers.
	UserMCPConfig bool
	Model         string
	Effort        string
	Cwd           string
	Resume        string
}

type MCPServer struct {
	AutoApproveTools []string
	Name             string
	Command          string
	Args             []string
	Env              []string
	// ToolTimeout raises the CLI's per-call MCP tool timeout where the CLI
	// supports one (Codex tool_timeout_sec, Claude Code MCP_TOOL_TIMEOUT).
	// Zero keeps the CLI default.
	ToolTimeout time.Duration
}

// GenerateRequest is one tool-free, sessionless model call.
type GenerateRequest struct {
	Prompt string
	Schema json.RawMessage
	Model  string
	Effort string
}

// GenerateResult carries the output with the usage and model the vendor
// reported, and the tool policy the call ran under.
type GenerateResult struct {
	Output     json.RawMessage `json:"output"`
	Usage      TokenUsage      `json:"usage"`
	Model      string          `json:"model,omitempty"`
	ToolPolicy ToolPolicy      `json:"toolPolicy"`
}

// ToolPolicy names how a generation was kept from using tools.
type ToolPolicy string

const (
	// ToolPolicyNone: the CLI removed every tool.
	ToolPolicyNone ToolPolicy = "none"
	// ToolPolicySandboxed: configuration removed every tool it can, and a
	// read-only, network-less sandbox with no approvals bounds the rest.
	ToolPolicySandboxed ToolPolicy = "sandboxed"
)

type PermissionMode string

const (
	PermissionAuto             PermissionMode = "auto"
	PermissionApprovalRequired PermissionMode = "approval-required"
	PermissionAutoAcceptEdits  PermissionMode = "auto-accept-edits"
	PermissionFullAccess       PermissionMode = "full-access"
)

type Decision string

const (
	DecisionAllow           Decision = "allow"
	DecisionDeny            Decision = "deny"
	DecisionAllowForSession Decision = "allow-for-session"
)

type EventKind string

const (
	EventTurnStarted        EventKind = "turn-started"
	EventTurnCompleted      EventKind = "turn-completed"
	EventAssistantTextDelta EventKind = "assistant-text-delta"
	EventReasoning          EventKind = "reasoning"
	EventCommandExecution   EventKind = "command-execution"
	EventFileChange         EventKind = "file-change"
	EventToolCall           EventKind = "tool-call"
	EventApprovalRequested  EventKind = "approval-requested"
	// EventUserInputRequested asks the person structured questions
	// (Claude Code AskUserQuestion, Codex requestUserInput). RequestID
	// correlates the answer; Phase is started, or cancelled when withdrawn.
	EventUserInputRequested EventKind = "user-input-requested"
	// EventSubagent reports a provider-native subagent (Claude Code Task,
	// Codex collab agent). ItemID names the subagent; events it produces
	// carry the same id in ParentItemID. Phase is started, updated,
	// completed, or failed; Name is the agent type and Text its description
	// or final summary.
	EventSubagent EventKind = "subagent"
	// EventSteer reports that the agent read the steer named by ItemID.
	EventSteer      EventKind = "steer"
	EventTokenUsage EventKind = "token-usage"
	EventDiagnostic EventKind = "diagnostic"
	EventError      EventKind = "error"
)

type Event struct {
	Kind      EventKind `json:"kind"`
	SessionID string    `json:"sessionId,omitempty"`
	TurnID    string    `json:"turnId,omitempty"`
	ItemID    string    `json:"itemId,omitempty"`
	// ParentItemID is the provider-native subagent this event belongs to,
	// empty for the session's own agent.
	ParentItemID    string          `json:"parentItemId,omitempty"`
	RequestID       string          `json:"requestId,omitempty"`
	Text            string          `json:"text,omitempty"`
	Name            string          `json:"name,omitempty"`
	Command         string          `json:"command,omitempty"`
	Cwd             string          `json:"cwd,omitempty"`
	Paths           []string        `json:"paths,omitempty"`
	Status          string          `json:"status,omitempty"`
	Phase           string          `json:"phase,omitempty"`
	Reason          string          `json:"reason,omitempty"`
	AllowForSession bool            `json:"allowForSession,omitempty"`
	Input           json.RawMessage `json:"input,omitempty"`
	Output          json.RawMessage `json:"output,omitempty"`
	Truncated       bool            `json:"truncated,omitempty"`
	ExitCode        *int            `json:"exitCode,omitempty"`
	Diff            string          `json:"diff,omitempty"`
	Usage           TokenUsage      `json:"usage,omitempty"`
	// Questions are the user-input-requested event's questions.
	Questions []UserInputQuestion `json:"questions,omitempty"`
}

type UserInputQuestion struct {
	ID          string            `json:"id"`
	Header      string            `json:"header,omitempty"`
	Question    string            `json:"question"`
	Options     []UserInputOption `json:"options,omitempty"`
	MultiSelect bool              `json:"multiSelect,omitempty"`
	// AllowOther accepts free text besides the options.
	AllowOther bool `json:"allowOther,omitempty"`
	// Secret answers are never stored or echoed.
	Secret bool `json:"secret,omitempty"`
}

type UserInputOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// UserInputAnswer answers one question: the chosen option labels, or free
// text, in Answers.
type UserInputAnswer struct {
	QuestionID string   `json:"questionId"`
	Answers    []string `json:"answers"`
}

const (
	PhaseStarted   = "started"
	PhaseUpdated   = "updated"
	PhaseCompleted = "completed"
	PhaseFailed    = "failed"
	PhaseDeclined  = "declined"
	PhaseCancelled = "cancelled" // a pending request withdrawn before a decision
)

type TokenUsage struct {
	InputTokens           int64   `json:"inputTokens"`
	CachedInputTokens     int64   `json:"cachedInputTokens"`
	OutputTokens          int64   `json:"outputTokens"`
	ReasoningOutputTokens int64   `json:"reasoningOutputTokens"`
	TotalTokens           int64   `json:"totalTokens"`
	CacheWriteInputTokens int64   `json:"cacheWriteInputTokens,omitempty"`
	CostUSD               float64 `json:"costUsd,omitempty"`
}

type Status struct {
	Kind         Kind          `json:"kind"`
	Installed    bool          `json:"installed"`
	Version      string        `json:"version,omitempty"`
	LoggedIn     bool          `json:"loggedIn"`
	Account      string        `json:"account,omitempty"`
	Models       []ModelOption `json:"models,omitempty"`
	Capabilities Capabilities  `json:"capabilities"`
	LastError    string        `json:"lastError,omitempty"`
	LoginHint    string        `json:"loginHint,omitempty"`
}

type ModelOption struct {
	ID          string   `json:"id"`
	DisplayName string   `json:"displayName"`
	Efforts     []string `json:"efforts,omitempty"`
	// DefaultEffort is the effort the CLI uses when none is chosen, empty
	// when the CLI does not report it (Claude Code).
	DefaultEffort string `json:"defaultEffort,omitempty"`
	Default       bool   `json:"default,omitempty"`
	// Featured marks a model the chat picker lists before "Show all models".
	Featured bool `json:"featured,omitempty"`
}

type Capabilities struct {
	SupportsAllowedTools    bool `json:"supportsAllowedTools"`
	SupportsAllowForSession bool `json:"supportsAllowForSession"`
	// SupportsUserInput: the CLI asks structured questions through
	// EventUserInputRequested. Without it, chat offers the ask_user tool.
	SupportsUserInput bool             `json:"supportsUserInput"`
	PermissionModes   []PermissionMode `json:"permissionModes"`
}

// MaxOutputBytes bounds tool and command output on an Event.
const MaxOutputBytes = 16 * 1024

// BoundedRaw returns raw unchanged when it fits in MaxOutputBytes. Otherwise
// it returns a JSON string of at most MaxOutputBytes: the leading text of a
// JSON string value, or the leading bytes of any other value, and true.
func BoundedRaw(raw json.RawMessage) (json.RawMessage, bool) {
	if len(raw) <= MaxOutputBytes {
		return append(json.RawMessage(nil), raw...), false
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		bytes := []byte(text)
		if len(bytes) > MaxOutputBytes-2 {
			bytes = bytes[:MaxOutputBytes-2]
		}
		encoded, _ := json.Marshal(string(bytes))
		return encoded, true
	}
	encoded, _ := json.Marshal(string(raw[:MaxOutputBytes-2]))
	return encoded, true
}
