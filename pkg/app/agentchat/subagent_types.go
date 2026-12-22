package agentchat

import (
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
)

const (
	rootRole        = "root"
	subagentRole    = "subagent"
	delegatedOrigin = "delegated"
	nativeOrigin    = "native"

	humanTrigger      = "human"
	delegationTrigger = "delegation"
	deliveryTrigger   = "delivery"

	statusQueued    = "queued"
	statusRunning   = "running"
	statusWaiting   = "waiting"
	statusCompleted = "completed"
	statusFailed    = "failed"
	statusCancelled = "cancelled"

	requestPending   = "pending"
	requestAnswering = "answering"
	requestAnswered  = "answered"
	requestDeclined  = "declined"
	requestExpired   = "expired"
	approvalKind     = "approval"
	questionKind     = "question"
	harnessSource    = "harness"
	mcpSource        = "mcp"

	runtimeRestarted      = "runtime_restarted"
	maxUnfinishedChildren = 4
)

type SubagentCounts struct {
	Total   int `json:"total"`
	Active  int `json:"active"`
	Waiting int `json:"waiting"`
}

type SubagentNode struct {
	ID              string       `json:"id"`
	SessionID       string       `json:"sessionId"`
	ParentSessionID string       `json:"parentSessionId"`
	ParentTurnID    string       `json:"parentTurnId"`
	Depth           int          `json:"depth"`
	Origin          string       `json:"origin"`
	Title           string       `json:"title"`
	Task            string       `json:"task"`
	Harness         harness.Kind `json:"harness"`
	Model           string       `json:"model"`
	Status          string       `json:"status"`
	Summary         string       `json:"summary"`
	Activity        string       `json:"activity"`
	ToolCount       int          `json:"toolCount"`
	PendingCount    int          `json:"pendingCount"`
	Failure         string       `json:"failure"`
	CreatedAt       time.Time    `json:"createdAt"`
	UpdatedAt       time.Time    `json:"updatedAt"`
	CompletedAt     *time.Time   `json:"completedAt"`
	ReadOnly        bool         `json:"readOnly,omitempty"`
}

type InputRequest struct {
	ID            string    `json:"id"`
	SessionID     string    `json:"sessionId"`
	RootSessionID string    `json:"rootSessionId"`
	Kind          string    `json:"kind"`
	Source        string    `json:"source"`
	Status        string    `json:"status"`
	Title         string    `json:"title"`
	Event         Event     `json:"event"`
	CreatedAt     time.Time `json:"createdAt"`
}

type RespondRequest struct {
	Decision harness.Decision          `json:"decision"`
	Answers  []harness.UserInputAnswer `json:"answers"`
}

type Tree struct {
	Root    Session        `json:"root"`
	Nodes   []SubagentNode `json:"nodes"`
	Pending []InputRequest `json:"pending"`
	Cursor  int64          `json:"cursor"`
}

type DelegateRequest struct {
	Task            string       `json:"task"`
	Title           string       `json:"title,omitempty"`
	Agent           harness.Kind `json:"agent,omitempty"`
	Model           string       `json:"model,omitempty"`
	Effort          string       `json:"effort,omitempty"`
	ClientRequestID string       `json:"clientRequestId,omitempty"`
}

type DelegateResult struct {
	TaskID         string `json:"taskId"`
	ChildSessionID string `json:"childSessionId"`
	Status         string `json:"status"`
}

type turnRecord struct {
	id, sessionID, trigger, generation, status, providerID string
	message                                                Message
	// stopGeneration is the session's stop count when a wake claimed this
	// turn; a later Stop all retires the turn's delivery retries.
	stopGeneration int
	// claimed marks a turn a wake claimed, rather than one a person or a
	// parent started directly.
	claimed bool
	// replayed marks a send whose submission id an earlier request already
	// stored, so nothing new runs.
	replayed bool
	// retryOf is the provider turn of the failed turn a retry repeats, empty
	// when that turn never reached the harness.
	retryOf string
}

// eventID names the turn in its events: by the provider's id, or its own
// when the harness never started it.
func (t turnRecord) eventID() string {
	if t.providerID != "" {
		return t.providerID
	}
	return t.id
}

type requestRecord struct {
	InputRequest
	turnID, generation, harnessID string
}

type callerTurn struct {
	sessionID, turnID, generation string
}
