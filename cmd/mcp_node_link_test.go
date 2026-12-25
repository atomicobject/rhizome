package cmd

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"
)

func TestMCPServeAppliesNodeLinksOnlyWhenReadWrite(t *testing.T) {
	previous := backgroundEnsure
	backgroundEnsure = func(context.Context, obsidian.VaultDefinition) {}
	t.Cleanup(func() { backgroundEnsure = previous })
	source := "---\nsummary: Test\n---\n\n# Spec\n\n## Stories\n\n### Story A\nstatus:: TODO\n"
	for _, readWrite := range []bool{false, true} {
		t.Run(map[bool]string{false: "read only", true: "read write"}[readWrite], func(t *testing.T) {
			vault := setupAgentTestVault(t, map[string]string{
				".rhizome/ontology/schema.graphql": `
type Story implements Section @node(locator: EMBEDDED) { status: String @field }
type StoriesSection implements Section { stories: [Story!] @contains(level: H3) }
type Spec @node(paths: ["specs/*.md"]) { stories: StoriesSection @contains(level: H2, heading: "Stories") }
`,
				".rhizome/ignore":  "specs/ignored.md\n",
				"specs/one.md":     source,
				"specs/ignored.md": source,
			})
			args := []string{"mcp", "serve", "--tools", "node_link"}
			if readWrite {
				args = append(args, "--read-write")
			}
			response := callMCPServe(t, vault.env, args, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"node_link","arguments":{"targets":["specs/one.md#Story A","specs/ignored.md#Story A","specs/missing.md#Story A"],"ensure":"apply"}}}`)
			require.Len(t, response.Content, 1)
			text := response.Content[0].(mcp.TextContent).Text
			require.Equal(t, !readWrite, response.IsError, text)
			if !readWrite {
				require.Contains(t, text, "apply_requires_read_write")
				content, err := os.ReadFile(filepath.Join(vault.path, "specs/one.md"))
				require.NoError(t, err)
				require.Equal(t, source, string(content))
				return
			}
			var payload struct {
				Locators map[string]struct {
					Status     string `json:"status"`
					LinkTarget struct {
						BlockID string `json:"blockId"`
					} `json:"linkTarget"`
				} `json:"locators"`
			}
			require.NoError(t, json.Unmarshal([]byte(text), &payload))
			for _, path := range []string{"specs/one.md", "specs/ignored.md"} {
				locator := payload.Locators[path+"#Story A"]
				require.Equal(t, "linkable", locator.Status, text)
				require.NotEmpty(t, locator.LinkTarget.BlockID)
				content, err := os.ReadFile(filepath.Join(vault.path, path))
				require.NoError(t, err)
				require.Contains(t, string(content), "^"+locator.LinkTarget.BlockID)
			}
			require.Equal(t, "unresolved", payload.Locators["specs/missing.md#Story A"].Status, text)
		})
	}
}

// callMCPServe keeps stdin open until the response arrives, because the stdio
// server answers tool calls concurrently and exits at end of input.
func callMCPServe(t *testing.T, env vaultconfig.Env, args []string, request string) mcp.CallToolResult {
	t.Helper()
	app := newRootCommand(commandEnv{Config: env})
	stdin, input := io.Pipe()
	output, stdout := io.Pipe()
	app.SetIn(stdin)
	app.SetOut(stdout)
	app.SetErr(io.Discard)
	app.SetArgs(args)
	done := make(chan error, 1)
	go func() {
		_, err := app.ExecuteContextC(t.Context())
		_ = stdin.CloseWithError(io.ErrClosedPipe)
		_ = stdout.CloseWithError(err)
		done <- err
	}()
	_, err := io.WriteString(input, request+"\n")
	require.NoError(t, err)
	line, err := bufio.NewReader(output).ReadBytes('\n')
	require.NoError(t, err)
	require.NoError(t, input.Close())
	require.NoError(t, <-done)
	var response struct {
		Result mcp.CallToolResult `json:"result"`
	}
	require.NoError(t, json.Unmarshal(line, &response), string(line))
	return response.Result
}
