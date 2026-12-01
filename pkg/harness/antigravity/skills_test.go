package antigravity

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/harness/harnesstest"
	"github.com/atomicobject/rhizome/pkg/harness/internal/command"
	"github.com/atomicobject/rhizome/pkg/harness/internal/jsonstdio"
	"github.com/stretchr/testify/require"
)

type missingRunner struct{}

func (missingRunner) LookPath(string) (string, error) { return "", exec.ErrNotFound }
func (missingRunner) Run(context.Context, command.Spec) (command.Result, error) {
	return command.Result{}, errors.New("unexpected")
}

func TestListSkills(t *testing.T) {
	t.Run("not installed", func(t *testing.T) {
		driver := &Driver{binary: "agy", runner: missingRunner{}}
		_, err := driver.ListSkills(context.Background(), "/tmp/vault")
		require.ErrorIs(t, err, harness.ErrNotInstalled)
	})

	t.Run("reads available_commands_update and closes probe session", func(t *testing.T) {
		script := harnesstest.NewScriptedIO()
		var gotDir string
		driver := &Driver{
			binary: "agy", runner: &fakeRunner{}, cancelTimeout: time.Second, shutdownTimeout: time.Second,
			start: func(_ context.Context, _ string, _ []string, dir string, _ []string) (transport, error) {
				gotDir = dir
				return jsonstdio.New[rpcMessage]("antigravity", script, script, script), nil
			},
		}
		go func() {
			for requestCount(script) < 1 {
				time.Sleep(time.Millisecond)
			}
			script.Push(initialized)
			for requestCount(script) < 2 {
				time.Sleep(time.Millisecond)
			}
			script.Push(opened)
			script.Push(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"sess-1","update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"rhizome","description":"Vault skill"},{"name":"goal","description":"Run until finished"}]}}}`)
			for requestCount(script) < 3 {
				time.Sleep(time.Millisecond)
			}
			script.Push(`{"jsonrpc":"2.0","id":3,"result":{}}`)
		}()

		skills, err := driver.ListSkills(context.Background(), "/tmp/vault")
		require.NoError(t, err)
		require.Equal(t, "/tmp/vault", gotDir)
		require.Equal(t, []harness.Skill{
			{Name: "goal", Description: "Run until finished"},
			{Name: "rhizome", Description: "Vault skill"},
		}, skills)

		frames := writes(t, script)
		var sawNew, sawClose bool
		for _, f := range frames {
			if f.Method == "session/new" {
				var params sessionParams
				require.NoError(t, json.Unmarshal(f.Params, &params))
				require.Equal(t, "/tmp/vault", params.Cwd)
				sawNew = true
			}
			if f.Method == "session/close" {
				var params cancelParams
				require.NoError(t, json.Unmarshal(f.Params, &params))
				require.Equal(t, "sess-1", params.SessionID)
				sawClose = true
			}
		}
		require.True(t, sawNew)
		require.True(t, sawClose)
	})
}

func TestLiveListSkills(t *testing.T) {
	if os.Getenv("RHIZOME_HARNESS_LIVE") == "" {
		t.Skip("set RHIZOME_HARNESS_LIVE=1")
	}
	cwd, err := os.Getwd()
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	skills, err := New().ListSkills(ctx, cwd)
	require.NoError(t, err)
	require.NotEmpty(t, skills)
	t.Logf("antigravity listed %d skills", len(skills))
}
