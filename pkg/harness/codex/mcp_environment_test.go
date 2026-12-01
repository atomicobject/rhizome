package codex

import (
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/stretchr/testify/require"
)

func TestAppServerArgsEncodeEnvironmentValues(t *testing.T) {
	args, err := appServerArgs([]harness.MCPServer{{Name: "local", Command: "rzm", Env: []string{"MODE=first", "MODE=last", "EMPTY=", "ASSIGN=a=b", "KEY.WITH.DOTS=literal"}}})
	require.NoError(t, err)
	require.Contains(t, args, `mcp_servers.local.env={"ASSIGN"="a=b","EMPTY"="","KEY.WITH.DOTS"="literal","MODE"="last"}`)
}

func TestAppServerArgsApplyEachMCPToolTimeout(t *testing.T) {
	args, err := appServerArgs([]harness.MCPServer{
		{Name: "short", Command: "rzm", ToolTimeout: time.Second + time.Millisecond},
		{Name: "long", Command: "rzm", ToolTimeout: 5 * time.Minute},
		{Name: "default", Command: "rzm"},
	})
	require.NoError(t, err)
	require.Contains(t, args, "mcp_servers.short.tool_timeout_sec=2")
	require.Contains(t, args, "mcp_servers.long.tool_timeout_sec=300")
	require.NotContains(t, strings.Join(args, " "), "mcp_servers.default.tool_timeout_sec")
}
