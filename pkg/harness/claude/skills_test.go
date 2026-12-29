package claude

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/harness/harnesstest"
	"github.com/atomicobject/rhizome/pkg/harness/internal/command"
	"github.com/atomicobject/rhizome/pkg/harness/internal/commandtest"
	"github.com/stretchr/testify/require"
)

func TestListSkills(t *testing.T) {
	t.Run("not installed", func(t *testing.T) {
		_, err := (&Driver{binary: "claude", runner: notInstalledRunner()}).ListSkills(context.Background(), "/tmp/vault")
		require.ErrorIs(t, err, harness.ErrNotInstalled)
	})

	t.Run("lists skills and bundled skills in dir while filtering terminal builtins", func(t *testing.T) {
		script := harnesstest.NewScriptedIO(`{"type":"control_response","response":{"subtype":"success","request_id":"init-skills","response":{"commands":[{"name":"clear","description":"Clear session","builtin":true},{"name":"debug","description":"Help diagnose issues","builtin":true},{"name":"rhizome","description":"Use Rhizome tools. (project)"},{"name":"babysit-pr","description":"Watch PR. (user)"},{"name":"ao-punchit:punch","description":"Timesheet helper. (claude.ai sync)"},{"name":"custom-plugin:run","description":"Plugin skill."}]}}}`)
		var gotDir string
		driver := &Driver{
			binary: "claude",
			runner: &commandtest.Runner{Results: []command.Result{{Stdout: "2.1.325 (Claude Code)"}}},
			start: func(_ context.Context, _ string, _ []string, dir string, _ []string) (transport, error) {
				gotDir = dir
				return newJSONTransport(script, script, script), nil
			},
		}
		skills, err := driver.ListSkills(context.Background(), "/tmp/vault")
		require.NoError(t, err)
		require.Equal(t, "/tmp/vault", gotDir)
		require.Equal(t, []harness.Skill{
			{Name: "ao-punchit:punch", Description: "Timesheet helper.", Scope: "synced"},
			{Name: "babysit-pr", Description: "Watch PR.", Scope: "user"},
			{Name: "custom-plugin:run", Description: "Plugin skill.", Scope: "plugin"},
			{Name: "debug", Description: "Help diagnose issues", Scope: "bundled"},
			{Name: "rhizome", Description: "Use Rhizome tools.", Scope: "project"},
		}, skills)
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
	t.Logf("claude listed %d skills", len(skills))
}
