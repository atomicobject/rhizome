package claude

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/harness/harnesstest"
	"github.com/stretchr/testify/require"
)

func TestMCPConfigEncodesEnvironmentValues(t *testing.T) {
	encoded, err := mcpConfig([]harness.MCPServer{{Name: "local", Command: "rzm", Env: []string{"MODE=first", "MODE=last", "EMPTY=", "ASSIGN=a=b"}}})
	require.NoError(t, err)
	var config struct {
		Servers map[string]struct {
			Env map[string]string `json:"env"`
		} `json:"mcpServers"`
	}
	require.NoError(t, json.Unmarshal([]byte(encoded), &config))
	require.Equal(t, map[string]string{"MODE": "last", "EMPTY": "", "ASSIGN": "a=b"}, config.Servers["local"].Env)
}

func TestSessionPassesMaximumMCPTimeoutToClaude(t *testing.T) {
	script := harnesstest.NewScriptedIO(`{"type":"control_response","response":{"subtype":"success","request_id":"init-1","response":{}}}`)
	driver := testDriver(script)
	start := driver.start
	var env []string
	driver.start = func(ctx context.Context, binary string, args []string, cwd string, overlays []string) (transport, error) {
		env = overlays
		return start(ctx, binary, args, cwd, overlays)
	}
	session, err := driver.StartSession(t.Context(), harness.SessionOptions{Cwd: t.TempDir(), Env: []string{"MODE=test"},
		MCPServers: []harness.MCPServer{
			{Name: "quick", Command: "rzm", ToolTimeout: time.Second},
			{Name: "slow", Command: "rzm", ToolTimeout: 2*time.Second + time.Microsecond},
		},
	})
	require.NoError(t, err)
	require.NoError(t, session.Stop())
	require.Equal(t, claudeEnv("MODE=test", "MCP_TOOL_TIMEOUT=2001"), env)
}
