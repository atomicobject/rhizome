package claude

import (
	"context"
	"testing"

	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/harness/harnesstest"
	"github.com/atomicobject/rhizome/pkg/harness/internal/command"
	"github.com/atomicobject/rhizome/pkg/harness/internal/commandtest"
	"github.com/stretchr/testify/require"
)

// A runtime or rzm that a Claude Code agent started carries that session's
// variables. Every Claude process the driver starts must drop them, or it joins
// the agent's session and reports the agent's client as its entrypoint.
func TestClaudeProcessesDropTheHostSession(t *testing.T) {
	host := []string{
		"PATH=/usr/bin", "CLAUDE_CONFIG_DIR=/home/me/.claude-work", "CLAUDE_CODE_TASK_LIST_ID=shared",
		"CLAUDECODE=1", "CLAUDE_CODE_ENTRYPOINT=cli", "CLAUDE_CODE_SESSION_ID=agent", "CLAUDE_CODE_SESSION_ATTENDED=1",
		"CLAUDE_CODE_MESSAGING_SOCKET=/tmp/inbox.sock", "CLAUDE_CODE_MESSAGING_TOKEN=x", "CLAUDE_EFFORT=high", "CLAUDE_PID=42",
	}
	kept := []string{"PATH=/usr/bin", "CLAUDE_CONFIG_DIR=/home/me/.claude-work", "CLAUDE_CODE_TASK_LIST_ID=shared"}
	check := func(t *testing.T, overlay []string, extra ...string) {
		t.Helper()
		require.Equal(t, append(append([]string(nil), kept...), extra...), command.Environ(host, overlay))
	}

	t.Run("session keeps the caller's variables after the removals", func(t *testing.T) {
		script := harnesstest.NewScriptedIO(`{"type":"control_response","response":{"subtype":"success","request_id":"init-1","response":{}}}`)
		driver := testDriver(script)
		start := driver.start
		var overlay []string
		driver.start = func(ctx context.Context, binary string, args []string, cwd string, env []string) (transport, error) {
			overlay = env
			return start(ctx, binary, args, cwd, env)
		}
		session, err := driver.StartSession(t.Context(), harness.SessionOptions{Cwd: t.TempDir(), Env: []string{"CLAUDE_CODE_ENTRYPOINT=chosen"}})
		require.NoError(t, err)
		require.NoError(t, session.Stop())
		check(t, overlay, "CLAUDE_CODE_ENTRYPOINT=chosen")
	})

	t.Run("version, generate and MCP listing", func(t *testing.T) {
		seen := map[string][]string{}
		runner := &commandtest.Runner{RunFunc: func(_ context.Context, spec command.Spec) (command.Result, error) {
			seen[spec.Args[0]] = spec.Env
			switch spec.Args[0] {
			case "--version":
				return command.Result{Stdout: "2.1.355 (Claude Code)"}, nil
			case "mcp":
				return command.Result{Stdout: "No MCP servers configured."}, nil
			}
			return command.Result{Stdout: `{"result":"ok","usage":{}}`}, nil
		}}
		driver := New()
		driver.runner = runner
		_, err := driver.Generate(t.Context(), harness.GenerateRequest{Prompt: "hi"})
		require.NoError(t, err)
		_, _ = driver.ListMCPServers(t.Context(), t.TempDir())
		check(t, seen["--version"])
		check(t, seen["-p"], "FORCE_PROMPT_CACHING_5M=1")
		check(t, seen["mcp"])
	})

	t.Run("status and skills probes", func(t *testing.T) {
		for probe, id := range map[string]string{"status": "status-init", "skills": "init-skills"} {
			script := harnesstest.NewScriptedIO(`{"type":"control_response","response":{"subtype":"success","request_id":"` + id + `","response":{}}}`)
			driver := testDriver(script)
			driver.runner = &commandtest.Runner{RunFunc: func(context.Context, command.Spec) (command.Result, error) {
				return command.Result{Stdout: "2.1.355 (Claude Code)"}, nil
			}}
			var overlay []string
			driver.start = func(_ context.Context, _ string, _ []string, _ string, env []string) (transport, error) {
				overlay = env
				return newJSONTransport(script, script, script), nil
			}
			var err error
			if probe == "status" {
				_, err = driver.Status(t.Context())
			} else {
				_, err = driver.ListSkills(t.Context(), t.TempDir())
			}
			require.NoError(t, err, probe)
			check(t, overlay)
		}
	})
}
