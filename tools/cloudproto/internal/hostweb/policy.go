package hostweb

import (
	"errors"
	"net/http"
	"regexp"
	"sort"
	"time"
)

const (
	SessionCookieName   = "rzm_session"
	MaxTokenBytes       = 256
	MaxRequestBodyBytes = 4096
	MaxWebhookBodyBytes = 1024 * 1024
	MaxQueryBytes       = 1024
	MaxNoteBytes        = 4 * 1024 * 1024

	DefaultPollInterval      = 200 * time.Millisecond
	MinPollInterval          = 20 * time.Millisecond
	MaxPollInterval          = 5 * time.Second
	DefaultHeartbeatInterval = 15 * time.Second
	DefaultMaxSubscribers    = 32

	ContentSecurityPolicy = "default-src 'none'; " +
		"script-src 'self'; " +
		"style-src 'self'; " +
		"connect-src 'self'; " +
		"img-src 'none'; " +
		"font-src 'none'; " +
		"frame-src 'none'; " +
		"object-src 'none'; " +
		"base-uri 'none'; " +
		"form-action 'none'; " +
		"frame-ancestors 'none'"
)

var (
	NoteHandlePattern   = regexp.MustCompile(`^n_[0-9a-f]{32}_([0-9a-f]{32})$`)
	StableHandlePattern = regexp.MustCompile(`^s_([0-9a-f]{32})$`)
)

type OperationSpec struct {
	Name            string
	Method          string
	Path            string
	BrowserExposed  bool
	AssistantTool   bool
	Description     string
	InputFields     []string
	RequiredFields  []string
	ParameterSchema map[string]any
}

var allowedOperations = []OperationSpec{
	{
		Name:           "status",
		Method:         http.MethodGet,
		Path:           "/status",
		BrowserExposed: true,
		Description:    "Read current published generation, revision, and stale status.",
	},
	{
		Name:           "capabilities",
		Method:         http.MethodGet,
		Path:           "/capabilities",
		BrowserExposed: true,
		Description:    "Read server-owned read-only policy and enabled operations.",
	},
	{
		Name:           "events",
		Method:         http.MethodGet,
		Path:           "/events",
		BrowserExposed: true,
		Description:    "Subscribe to authorized generation and stale invalidation events.",
	},
	{
		Name:           "search",
		Method:         http.MethodPost,
		Path:           "/search",
		BrowserExposed: true,
		AssistantTool:  true,
		Description:    "Search published notes in the current read-only generation.",
		InputFields:    []string{"generation", "query"},
		RequiredFields: []string{"generation", "query"},
	},
	{
		Name:           "read",
		Method:         http.MethodPost,
		Path:           "/read",
		BrowserExposed: true,
		AssistantTool:  true,
		Description:    "Read Markdown bytes for one published note handle in a generation.",
		InputFields:    []string{"generation", "handle"},
		RequiredFields: []string{"generation", "handle"},
	},
}

var (
	operationsByName = indexOperationsByName(allowedOperations)
	operationsByPath = indexOperationsByPath(allowedOperations)
	assistantTools   = indexAssistantTools(allowedOperations)
)

var disabledCapabilities = []string{
	"edit", "save", "delete", "tasks", "actions", "code-mode",
	"plugins", "mcp", "subagents", "local-harness",
	"repository-views", "live-assistant", "model-picker",
}

var forgedHeaderPrefixes = []string{
	"x-rhizome-",
	"x-capability",
	"x-capabilities",
	"x-write",
	"x-read-write",
	"x-model",
	"x-provider",
	"x-vault",
	"x-subject",
	"x-override",
	"x-http-method-override",
	"x-method-override",
}

var forgedBodyKeys = map[string]struct{}{
	"action": {}, "actions": {}, "agent": {}, "agents": {},
	"allowwrite": {}, "allow_write": {}, "api_key": {}, "apikey": {},
	"bash": {}, "branch": {}, "capabilities": {}, "capability": {},
	"checkout": {}, "code": {}, "command": {}, "commit": {},
	"create": {}, "delegate": {}, "delete": {}, "edit": {},
	"edits": {}, "effort": {}, "endpoint": {}, "eval": {},
	"exec": {}, "fallback": {}, "git": {}, "harness": {},
	"max_tokens": {}, "maxtokens": {}, "mcp": {}, "mode": {},
	"model": {}, "models": {}, "override": {}, "patch": {},
	"path": {}, "permissions": {}, "plugin": {}, "plugins": {},
	"prompt": {}, "provider": {}, "publish": {}, "put": {},
	"readonly": {}, "read_only": {}, "readwrite": {}, "read_write": {},
	"ref": {}, "remove": {}, "rename": {}, "repo": {},
	"repository": {}, "role": {}, "run": {}, "save": {},
	"script": {}, "sh": {}, "shell": {}, "subagent": {},
	"subagents": {}, "subject": {}, "system": {}, "task": {},
	"tasks": {}, "temperature": {}, "token": {}, "tools": {},
	"update": {}, "url": {}, "vault": {}, "write": {}, "zsh": {},
}

func indexOperationsByName(ops []OperationSpec) map[string]OperationSpec {
	m := make(map[string]OperationSpec, len(ops))
	for _, op := range ops {
		m[op.Name] = op
	}
	return m
}

func indexOperationsByPath(ops []OperationSpec) map[string]OperationSpec {
	m := make(map[string]OperationSpec, len(ops))
	for _, op := range ops {
		m[op.Path] = op
	}
	return m
}

func indexAssistantTools(ops []OperationSpec) map[string]OperationSpec {
	m := make(map[string]OperationSpec, len(ops))
	for _, op := range ops {
		if op.AssistantTool {
			m[op.Name] = op
		}
	}
	return m
}

func cloneParameterSchema(name string) map[string]any {
	switch name {
	case "search":
		return map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"generation", "query"},
			"properties": map[string]any{
				"generation": map[string]any{"type": "integer", "minimum": 0},
				"query":      map[string]any{"type": "string", "minLength": 1, "maxLength": MaxQueryBytes},
			},
		}
	case "read":
		return map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"generation", "handle"},
			"properties": map[string]any{
				"generation": map[string]any{"type": "integer", "minimum": 0},
				"handle": map[string]any{
					"type":    "string",
					"pattern": `^(n_[0-9a-f]{32}_[0-9a-f]{32}|s_[0-9a-f]{32})$`,
				},
			},
		}
	default:
		return nil
	}
}

func AllowedOperations() []OperationSpec {
	out := make([]OperationSpec, len(allowedOperations))
	for i, op := range allowedOperations {
		op.InputFields = append([]string(nil), op.InputFields...)
		op.RequiredFields = append([]string(nil), op.RequiredFields...)
		op.ParameterSchema = cloneParameterSchema(op.Name)
		out[i] = op
	}
	return out
}

func CapabilitiesPayload() map[string]any {
	browserOps := make([]string, 0, len(allowedOperations))
	hasOp := make(map[string]bool, len(allowedOperations))
	for _, op := range allowedOperations {
		if op.BrowserExposed {
			browserOps = append(browserOps, op.Name)
			hasOp[op.Name] = true
		}
	}
	sort.Strings(browserOps)

	tools := make([]string, 0, len(assistantTools))
	for name := range assistantTools {
		tools = append(tools, name)
	}
	sort.Strings(tools)

	disabled := make([]string, len(disabledCapabilities))
	copy(disabled, disabledCapabilities)

	return map[string]any{
		"mode":           "read-only",
		"readOnly":       true,
		"operations":     browserOps,
		"assistantTools": tools,
		"controls": map[string]bool{
			"search":      hasOp["search"],
			"read":        hasOp["read"],
			"refresh":     hasOp["status"],
			"events":      hasOp["events"],
			"edit":        false,
			"save":        false,
			"delete":      false,
			"tasks":       false,
			"actions":     false,
			"assistant":   false,
			"modelPicker": false,
		},
		"disabled": disabled,
	}
}

func AssistantToolsPayload() map[string]any {
	tools := make([]map[string]any, 0, len(assistantTools))
	for _, op := range allowedOperations {
		if !op.AssistantTool {
			continue
		}
		tools = append(tools, map[string]any{
			"name":        op.Name,
			"description": op.Description,
			"readOnly":    true,
			"parameters":  cloneParameterSchema(op.Name),
		})
	}
	return map[string]any{
		"mode":                  "read-only",
		"readOnly":              true,
		"provider":              nil,
		"modelSelectionAllowed": false,
		"tools":                 tools,
	}
}

func StableHandleFor(handle string) (string, error) {
	if m := NoteHandlePattern.FindStringSubmatch(handle); m != nil {
		return "s_" + m[1], nil
	}
	if StableHandlePattern.MatchString(handle) {
		return handle, nil
	}
	return "", errors.New("invalid note handle format")
}
