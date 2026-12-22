package claude

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
)

func approvalResponse(id string, request controlRequest, decision harness.Decision) message {
	body := map[string]any{"behavior": "deny", "message": "denied by user"}
	if decision == harness.DecisionAllow || decision == harness.DecisionAllowForSession {
		body = map[string]any{"behavior": "allow", "updatedInput": request.Input}
	}
	if decision == harness.DecisionAllowForSession {
		// Echo every session-scoped suggestion verbatim (setMode, addRules, ...)
		// so the session-wide permission the UI promised is what Claude applies.
		var session []permissionSuggestion
		for _, suggestion := range request.PermissionSuggestions {
			if suggestion.Destination == "session" {
				session = append(session, suggestion)
			}
		}
		if len(session) > 0 {
			body["updatedPermissions"] = session
		}
	}
	response, _ := json.Marshal(map[string]any{"subtype": "success", "request_id": id, "response": body})
	return message{Type: "control_response", Response: response}
}

func sessionArgs(options harness.SessionOptions, cwd string) ([]string, error) {
	mode, dangerous := permissionMode(options.PermissionMode)
	args := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--include-partial-messages"}
	if !options.UserMCPConfig {
		args = append(args, "--strict-mcp-config")
	}
	args = append(args, "--permission-prompt-tool", "stdio", "--permission-mode", mode)
	if dangerous {
		args = append(args, "--dangerously-skip-permissions")
	}
	if options.Model != "" {
		args = append(args, "--model", options.Model)
	}
	if options.Effort != "" {
		args = append(args, "--effort", options.Effort)
	}
	if options.Resume != "" {
		args = append(args, "--resume", options.Resume)
	}
	if options.Instructions != "" {
		args = append(args, "--append-system-prompt", options.Instructions)
	}
	allowed := append([]string(nil), options.AllowedTools...)
	for _, server := range options.MCPServers {
		for _, tool := range server.AutoApproveTools {
			allowed = append(allowed, "mcp__"+server.Name+"__"+tool)
		}
	}
	if len(allowed) > 0 {
		args = append(args, "--allowedTools")
		args = append(args, allowed...)
	}
	if len(options.DisallowedTools) > 0 {
		args = append(args, "--disallowedTools")
		args = append(args, options.DisallowedTools...)
	}
	if len(options.MCPServers) > 0 {
		config, err := mcpConfig(options.MCPServers)
		if err != nil {
			return nil, err
		}
		args = append(args, "--mcp-config", config)
	}
	return append(args, "--add-dir", cwd), nil
}

func permissionMode(mode harness.PermissionMode) (string, bool) {
	switch mode {
	case harness.PermissionAuto:
		return "auto", false
	case harness.PermissionAutoAcceptEdits:
		return "acceptEdits", false
	case harness.PermissionFullAccess:
		return "bypassPermissions", true
	default:
		return "default", false
	}
}

func mcpConfig(servers []harness.MCPServer) (string, error) {
	values := make(map[string]any, len(servers))
	for _, server := range servers {
		name := strings.TrimSpace(server.Name)
		if name == "" {
			return "", errors.New("MCP server name is required")
		}
		if _, exists := values[name]; exists {
			return "", fmt.Errorf("duplicate MCP server name %q", name)
		}
		if strings.TrimSpace(server.Command) == "" {
			return "", fmt.Errorf("MCP server %q command is required", name)
		}
		entry := map[string]any{"command": server.Command, "args": server.Args}
		if len(server.Env) > 0 {
			env, err := server.Environment()
			if err != nil {
				return "", fmt.Errorf("MCP server %q: %w", name, err)
			}
			entry["env"] = env
		}
		values[name] = entry
	}
	encoded, err := json.Marshal(map[string]any{"mcpServers": values})
	return string(encoded), err
}

// hostSessionVariables are what a Claude Code session exports to the commands
// it runs, so a runtime or rzm started by an agent carries them. A claude
// started with them joins that session (its id, messaging socket and token,
// attended state, effort) and reports that session's client, such as the
// interactive CLI or another app, as its entrypoint. Each Claude process this
// driver starts removes them (a bare name, see command.Environ), so Claude
// Code names its print-mode entrypoint itself.
var hostSessionVariables = []string{
	"CLAUDECODE",
	"CLAUDE_CODE_ENTRYPOINT",
	"CLAUDE_CODE_SESSION_ID",
	"CLAUDE_CODE_HOST_SESSION_ID",
	"CLAUDE_CODE_CHILD_SESSION",
	"CLAUDE_CODE_SESSION_ATTENDED",
	"CLAUDE_CODE_MESSAGING_SOCKET",
	"CLAUDE_CODE_MESSAGING_TOKEN",
	"CLAUDE_CODE_EXECPATH",
	"CLAUDE_CODE_DESKTOP_APP_VERSION",
	"CLAUDE_EFFORT",
	"CLAUDE_PID",
	"CLAUDE_AGENT_SDK_VERSION",
	"CLAUDE_AGENT_SDK_CLIENT_APP",
}

// claudeEnv is the environment overlay for a Claude process: the host
// session's variables removed, then extra.
func claudeEnv(extra ...string) []string {
	return append(append([]string(nil), hostSessionVariables...), extra...)
}

func sessionEnv(options harness.SessionOptions) []string {
	var timeout time.Duration
	for _, server := range options.MCPServers {
		timeout = max(timeout, server.ToolTimeout)
	}
	if timeout == 0 {
		return claudeEnv(options.Env...)
	}
	millis := (timeout-1)/time.Millisecond + 1
	return claudeEnv(append(append([]string(nil), options.Env...), "MCP_TOOL_TIMEOUT="+strconv.FormatInt(int64(millis), 10))...)
}
