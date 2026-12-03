// Package sessionmcp forwards agent tools over the authenticated session bridge.
package sessionmcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"
)

const (
	ServerName = "rhizome_session"
	URLEnv     = "RHIZOME_SESSION_BRIDGE_URL"
	// TokenFileEnv names a private file holding the bridge token. CLIs put an
	// MCP server's environment in their process arguments, which other users
	// can read on some systems, so the token itself never goes there.
	TokenFileEnv      = "RHIZOME_SESSION_BRIDGE_TOKEN_FILE"
	AskUserEnv        = "RHIZOME_SESSION_ASK_USER"
	ToolTimeout       = 30 * time.Minute
	OntologyQueryTool = "ontology_query"
)

type Request struct {
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments"`
}

type Response struct {
	Text  string `json:"text,omitempty"`
	Error string `json:"error,omitempty"`
}

type OntologyQueryArgs struct {
	Query         string         `json:"query"`
	Variables     map[string]any `json:"variables,omitempty"`
	OperationName string         `json:"operationName,omitempty"`
}

func ToolNames(askUser bool) []string {
	tools := toolDefinitions(askUser)
	names := make([]string, 0, len(tools))
	for _, tool := range tools {
		names = append(names, tool.Name)
	}
	return names
}

func toolDefinitions(askUser bool) []mcp.Tool {
	tools := []mcp.Tool{
		mcp.NewTool("page_text", mcp.WithDescription("Read the visible Rhizome view in the chat's window."), mcp.WithReadOnlyHintAnnotation(true), mcp.WithDestructiveHintAnnotation(false)),
		mcp.NewTool("inspect_element", mcp.WithDescription("Read the data saved behind an element the person cited in this chat: its values and record references as captured, and read-only lookups for the current data."),
			mcp.WithString("attachmentId", mcp.Required(), mcp.Description("The citation's attachmentId.")), mcp.WithReadOnlyHintAnnotation(true), mcp.WithDestructiveHintAnnotation(false)),
		mcp.NewTool(OntologyQueryTool, mcp.WithDescription("Run a bounded, read-only GraphQL query against this chat's current vault. Returns GraphQL data, errors, and coverage extensions."),
			mcp.WithString("query", mcp.Required()), mcp.WithObject("variables", mcp.AdditionalProperties(true)),
			mcp.WithString("operationName"), mcp.WithReadOnlyHintAnnotation(true), mcp.WithDestructiveHintAnnotation(false)),
		mcp.NewTool("orchestrator_capabilities", mcp.WithDescription("List ready agents, their models and efforts, and delegation limits."), mcp.WithReadOnlyHintAnnotation(true)),
		mcp.NewTool("delegate_task", mcp.WithDescription("Start a subagent. Its result will arrive in a later turn."),
			mcp.WithString("task", mcp.Required()), mcp.WithString("title"), mcp.WithString("agent"),
			mcp.WithString("model"), mcp.WithString("effort"), mcp.WithString("clientRequestId")),
		mcp.NewTool("task_status", mcp.WithDescription("Read the status and result of a task you delegated."), mcp.WithString("taskId", mcp.Required()), mcp.WithReadOnlyHintAnnotation(true)),
		mcp.NewTool("task_cancel", mcp.WithDescription("Stop a task you delegated."), mcp.WithString("taskId", mcp.Required())),
		mcp.NewTool("task_message", mcp.WithDescription("Send a follow-up to a task you delegated. It starts when the child is idle."),
			mcp.WithString("taskId", mcp.Required()), mcp.WithString("message", mcp.Required())),
	}
	if askUser {
		tools = append(tools, mcp.NewToolWithRawSchema("ask_user", "Ask the person structured questions and wait for their answer.", json.RawMessage(`{
			"type": "object",
			"required": ["questions"],
			"properties": {
				"questions": {"type": "array", "minItems": 1, "items": {
					"type": "object", "required": ["id", "question"],
					"properties": {
						"id": {"type": "string"}, "header": {"type": "string"}, "question": {"type": "string"},
						"multiSelect": {"type": "boolean"}, "allowOther": {"type": "boolean"},
						"options": {"type": "array", "items": {"type": "object", "required": ["label"], "properties": {
							"label": {"type": "string"}, "description": {"type": "string"}
						}}}
					}
				}}
			}
		}`)))
	}
	return tools
}

func Serve(ctx context.Context, input io.Reader, output io.Writer, bridgeURL, token string, askUser bool) error {
	u, err := url.Parse(bridgeURL)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Fragment != "" || u.RawQuery != "" {
		return errors.New("session bridge URL must be an absolute loopback HTTP URL")
	}
	ip := net.ParseIP(u.Hostname())
	if ip == nil || !ip.IsLoopback() || u.Port() == "" || token == "" {
		return errors.New("session bridge URL and token are required for a loopback server")
	}
	client := &http.Client{Timeout: ToolTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	server := mcpserver.NewMCPServer(ServerName, "1.0.0")
	for _, tool := range toolDefinitions(askUser) {
		server.AddTool(tool, func(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			args, err := json.Marshal(request.GetArguments())
			if err != nil {
				return mcp.NewToolResultError("invalid tool arguments"), nil
			}
			text, err := Call(ctx, client, bridgeURL, token, Request{Tool: tool.Name, Arguments: args})
			if err != nil {
				return mcp.NewToolResultError(err.Error()), nil
			}
			return mcp.NewToolResultText(text), nil
		})
	}
	return mcpserver.NewStdioServer(server).Listen(ctx, input, output)
}

func Call(ctx context.Context, client *http.Client, bridgeURL, token string, call Request) (string, error) {
	body, err := json.Marshal(call)
	if err != nil {
		return "", err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, bridgeURL, bytes.NewReader(body))
	if err != nil {
		return "", errors.New("could not create session bridge request")
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return "", errors.New("could not reach the Rhizome session bridge")
	}
	defer response.Body.Close()
	var result Response
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&result); err != nil {
		return "", errors.New("invalid session bridge response")
	}
	if result.Error != "" {
		return "", errors.New(result.Error)
	}
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("session bridge returned HTTP %d", response.StatusCode)
	}
	return result.Text, nil
}

// ReadToken reads the bridge token from the file TokenFileEnv names.
func ReadToken(path string) (string, error) {
	data, err := os.ReadFile(path)
	return strings.TrimSpace(string(data)), err
}
