package antigravity

import (
	"encoding/json"

	"github.com/atomicobject/rhizome/pkg/vault/version"
)

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc,omitempty"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *rpcError) Error() string { return e.Message }

type initializeParams struct {
	ProtocolVersion    int                `json:"protocolVersion"`
	ClientCapabilities clientCapabilities `json:"clientCapabilities"`
	ClientInfo         clientInfo         `json:"clientInfo"`
}

type clientCapabilities struct {
	FS       fsCapabilities `json:"fs"`
	Terminal bool           `json:"terminal"`
}

type fsCapabilities struct {
	ReadTextFile  bool `json:"readTextFile"`
	WriteTextFile bool `json:"writeTextFile"`
}

type clientInfo struct {
	Name    string `json:"name"`
	Title   string `json:"title,omitempty"`
	Version string `json:"version"`
}

// rhizomeClient identifies Rhizome and its real build version, as ACP's
// initialize asks of clients.
func rhizomeClient() clientInfo {
	return clientInfo{Name: "rhizome", Title: "Rhizome", Version: version.Version}
}

type initializeResponse struct {
	ProtocolVersion int `json:"protocolVersion"`
	AgentInfo       struct {
		Version string `json:"version"`
	} `json:"agentInfo"`
}

type sessionParams struct {
	SessionID  string       `json:"sessionId,omitempty"`
	Cwd        string       `json:"cwd"`
	MCPServers []mcpServer  `json:"mcpServers"`
	Meta       *sessionMeta `json:"_meta,omitempty"`
}

type sessionMeta struct {
	Antigravity struct {
		SystemPrompt struct {
			Append string `json:"append"`
		} `json:"systemPrompt"`
	} `json:"antigravity"`
}

type mcpServer struct {
	Name    string     `json:"name"`
	Command string     `json:"command"`
	Args    []string   `json:"args"`
	Env     []envEntry `json:"env"`
}

type envEntry struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type sessionResponse struct {
	SessionID string `json:"sessionId"`
}

type setConfigParams struct {
	SessionID string `json:"sessionId"`
	ConfigID  string `json:"configId"`
	Value     string `json:"value"`
}

type setModeParams struct {
	SessionID string `json:"sessionId"`
	ModeID    string `json:"modeId"`
}

type promptParams struct {
	SessionID string         `json:"sessionId"`
	Prompt    []contentBlock `json:"prompt"`
}

type contentBlock struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`
}

type promptResponse struct {
	StopReason string `json:"stopReason"`
	Usage      struct {
		InputTokens       int64 `json:"inputTokens"`
		OutputTokens      int64 `json:"outputTokens"`
		CachedReadTokens  int64 `json:"cachedReadTokens"`
		CachedWriteTokens int64 `json:"cachedWriteTokens"`
		ThoughtTokens     int64 `json:"thoughtTokens"`
		TotalTokens       int64 `json:"totalTokens"`
	} `json:"usage"`
}

type cancelParams struct {
	SessionID string `json:"sessionId"`
}

type updateNotification struct {
	SessionID string        `json:"sessionId"`
	Update    sessionUpdate `json:"update"`
}

type sessionUpdate struct {
	SessionUpdate     string             `json:"sessionUpdate"`
	Content           json.RawMessage    `json:"content"`
	AvailableCommands []availableCommand `json:"availableCommands,omitempty"`
	Entries           []struct {
		Content string `json:"content"`
		Status  string `json:"status"`
	} `json:"entries"`
	toolCall
}

type availableCommand struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// toolCall is the shared shape of tool_call, tool_call_update, and the
// toolCall of session/request_permission. agy repeats every field on each
// update; the driver still merges updates onto the first report.
type toolCall struct {
	ToolCallID string          `json:"toolCallId"`
	Name       string          `json:"name"`
	Title      string          `json:"title"`
	Kind       string          `json:"kind"`
	Status     string          `json:"status"`
	RawInput   json.RawMessage `json:"rawInput"`
	RawOutput  json.RawMessage `json:"rawOutput"`
	Locations  []struct {
		Path string `json:"path"`
	} `json:"locations"`
}

type textContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type permissionRequest struct {
	SessionID string             `json:"sessionId"`
	ToolCall  toolCall           `json:"toolCall"`
	Options   []permissionOption `json:"options"`
}

type permissionOption struct {
	OptionID string `json:"optionId"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
}

type permissionOutcome struct {
	Outcome struct {
		Outcome  string `json:"outcome"`
		OptionID string `json:"optionId,omitempty"`
	} `json:"outcome"`
}
