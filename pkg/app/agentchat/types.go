package agentchat

import (
	"encoding/json"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
)

type HarnessSettings struct {
	Model          string                 `json:"model,omitempty" yaml:"model,omitempty"`
	Effort         string                 `json:"effort,omitempty" yaml:"effort,omitempty"`
	PermissionMode harness.PermissionMode `json:"permissionMode" yaml:"permission-mode"`
	// Disabled hides the agent's models from chat, which never resolves it.
	Disabled bool `json:"disabled,omitempty" yaml:"disabled,omitempty"`
}

type Settings struct {
	SubagentMaxDepth int                              `json:"subagentMaxDepth,omitempty" yaml:"subagent-max-depth,omitempty"`
	Harness          harness.Kind                     `json:"harness,omitempty" yaml:"harness,omitempty"`
	Harnesses        map[harness.Kind]HarnessSettings `json:"harnesses" yaml:"harnesses"`
}

type ResolvedHarness struct {
	Harness harness.Kind `json:"harness,omitempty"`
	// Model is the configured model when the harness offers it, else empty
	// for the harness's own default.
	Model  string `json:"model,omitempty"`
	Reason string `json:"reason"`
}

type HarnessStatus struct {
	Kind   harness.Kind `json:"kind"`
	Status Status       `json:"status"`
}

type Status struct {
	Installed    bool                  `json:"installed"`
	Version      string                `json:"version,omitempty"`
	LoggedIn     bool                  `json:"loggedIn"`
	Account      string                `json:"account,omitempty"`
	Models       []harness.ModelOption `json:"models,omitempty"`
	Efforts      []string              `json:"efforts,omitempty"`
	Capabilities harness.Capabilities  `json:"capabilities"`
	LastError    string                `json:"lastError,omitempty"`
	LoginHint    string                `json:"loginHint,omitempty"`
}

type SettingsResponse struct {
	Settings  Settings        `json:"settings"`
	Resolved  ResolvedHarness `json:"resolved"`
	Harnesses []HarnessStatus `json:"harnesses"`
}

type Session struct {
	ScheduledTaskID   string                 `json:"scheduledTaskId,omitempty"`
	ParentSessionID   string                 `json:"parentSessionId,omitempty"`
	RootSessionID     string                 `json:"rootSessionId"`
	Depth             int                    `json:"depth"`
	Role              string                 `json:"role"`
	PermissionMode    harness.PermissionMode `json:"permissionMode"`
	Task              string                 `json:"task,omitempty"`
	Subagents         *SubagentCounts        `json:"subagents,omitempty"`
	permissionCeiling harness.PermissionMode
	effort            string
	// submission is the client's id for the send that created the chat.
	submission       string
	ID               string       `json:"id"`
	Title            string       `json:"title,omitempty"`
	Harness          harness.Kind `json:"harness,omitempty"`
	HarnessSessionID string       `json:"harnessSessionId,omitempty"`
	LastTurnID       string       `json:"-"`
	Model            string       `json:"model,omitempty"`
	CreatedAt        time.Time    `json:"createdAt"`
	UpdatedAt        time.Time    `json:"updatedAt"`
	Archived         bool         `json:"archived,omitempty"`
	ReadOnly         bool         `json:"readOnly"`
	TurnRunning      bool         `json:"turnRunning"`
	// TurnStarting is set when the session is read on its own: a turn is
	// claimed, so its message no longer waits, but its agent is still starting.
	TurnStarting bool `json:"turnStarting,omitempty"`
}

type TaskRunRef struct {
	TaskID         string   `json:"taskId"`
	RunID          string   `json:"runId,omitempty"`
	Scope          string   `json:"scope"`
	Outcome        string   `json:"outcome,omitempty"`
	At             string   `json:"at,omitempty"`
	Commit         string   `json:"commit,omitempty"`
	Landed         string   `json:"landed,omitempty"`
	Pushed         bool     `json:"pushed,omitempty"`
	Destination    string   `json:"destination,omitempty"`
	Branch         string   `json:"branch,omitempty"`
	PR             string   `json:"pr,omitempty"`
	Worktree       string   `json:"worktree,omitempty"`
	WorktreeExists *bool    `json:"worktreeExists,omitempty"`
	Changed        []string `json:"changed,omitempty"`
	Left           []string `json:"left,omitempty"`
	Summary        string   `json:"summary,omitempty"`
	Test           bool     `json:"test,omitempty"`
	SourceCheckout string   `json:"sourceCheckout,omitempty"`
	DefinitionPath string   `json:"definitionPath,omitempty"`
	PrimaryRef     string   `json:"primaryRef,omitempty"`
	DefaultLand    string   `json:"defaultLand,omitempty"`
}

type Message struct {
	TaskRunRef *TaskRunRef  `json:"taskRunRef,omitempty"`
	ID         int64        `json:"id"`
	SessionID  string       `json:"sessionId"`
	Role       string       `json:"role"`
	Content    string       `json:"content"`
	Context    *ViewContext `json:"context,omitempty"`
	Citations  []Citation   `json:"citations,omitempty"`
	CreatedAt  time.Time    `json:"createdAt"`
	// ClientSubmissionID matches an optimistic send to its stored message.
	ClientSubmissionID string `json:"clientSubmissionId,omitempty"`
	// Queued: the message waits for a turn of its own, behind the running one.
	Queued bool `json:"queued,omitempty"`
}

type EventResult struct {
	ParentItemID    string                      `json:"parentItemId,omitempty"`
	Questions       []harness.UserInputQuestion `json:"questions,omitempty"`
	TurnID          string                      `json:"turnId,omitempty"`
	ItemID          string                      `json:"itemId,omitempty"`
	RequestID       string                      `json:"requestId,omitempty"`
	Name            string                      `json:"name,omitempty"`
	Command         string                      `json:"command,omitempty"`
	Cwd             string                      `json:"cwd,omitempty"`
	Paths           []string                    `json:"paths,omitempty"`
	Status          string                      `json:"status,omitempty"`
	Phase           string                      `json:"phase,omitempty"`
	Reason          string                      `json:"reason,omitempty"`
	AllowForSession bool                        `json:"allowForSession,omitempty"`
	Input           json.RawMessage             `json:"input,omitempty"`
	Output          json.RawMessage             `json:"output,omitempty"`
	Truncated       bool                        `json:"truncated,omitempty"`
	ExitCode        *int                        `json:"exitCode,omitempty"`
	Diff            string                      `json:"diff,omitempty"`
	Usage           EventUsage                  `json:"usage,omitempty"`
}

type EventUsage struct {
	InputTokens           int64 `json:"inputTokens,omitempty"`
	CachedInputTokens     int64 `json:"cachedInputTokens,omitempty"`
	OutputTokens          int64 `json:"outputTokens,omitempty"`
	ReasoningOutputTokens int64 `json:"reasoningOutputTokens,omitempty"`
	TotalTokens           int64 `json:"totalTokens,omitempty"`
}

type Event struct {
	Subagent *SubagentNode `json:"subagent,omitempty"`
	Request  *InputRequest `json:"request,omitempty"`
	// Message is a message-updated event's message as it now stands.
	Message   *Message     `json:"message,omitempty"`
	ID        int64        `json:"id"`
	SessionID string       `json:"sessionId"`
	Type      string       `json:"type"`
	Role      string       `json:"role,omitempty"`
	Content   string       `json:"content,omitempty"`
	ToolName  string       `json:"toolName,omitempty"`
	Result    *EventResult `json:"result,omitempty"`
	Error     string       `json:"error,omitempty"`
	CreatedAt time.Time    `json:"createdAt"`
}

type SessionResponse struct {
	Session  Session   `json:"session"`
	Messages []Message `json:"messages,omitempty"`
	Events   []Event   `json:"events,omitempty"`
}

// RetryRequest names the failed turn a person saw, as its events do.
type RetryRequest struct {
	TurnID string `json:"turnId,omitempty"`
}

type SendMessageRequest struct {
	TaskRunRef *TaskRunRef  `json:"taskRunRef,omitempty"`
	Content    string       `json:"content"`
	Context    *ViewContext `json:"context,omitempty"`
	Citations  []Citation   `json:"citations,omitempty"`
	// ClientSubmissionID names one send, so a retry after a lost response
	// returns the stored message instead of sending it again.
	ClientSubmissionID string `json:"clientSubmissionId,omitempty"`
}

type CreateSessionRequest struct {
	Title string `json:"title,omitempty"`
	// ClientSubmissionID is the id of the send that needs the chat; a retry
	// returns the chat the first request created.
	ClientSubmissionID string `json:"clientSubmissionId,omitempty"`
}

type SendMessageResponse struct {
	Session Session `json:"session"`
	Events  []Event `json:"events,omitempty"`
}

type ApprovalRequest struct {
	Decision harness.Decision `json:"decision"`
}
