package desktop

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/harness/harnesstest"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

func TestChangeSummaryRunsTheSmallModelOfAnAgentThatCanGenerate(t *testing.T) {
	env := testkit.Env(t)
	env.CLIConfigFile = filepath.Join(t.TempDir(), "config.yml")
	// Chat runs on Antigravity, which has no one-shot mode, so the summary
	// falls back to the signed-in Claude Code.
	require.NoError(t, repoconfig.SaveCliConfig(env, repoconfig.CliConfig{Agent: &repoconfig.AgentUserConfig{Harness: "antigravity"}}))
	claude := &harnesstest.Harness{
		StatusResult: harness.Status{Installed: true, LoggedIn: true, Models: []harness.ModelOption{
			{ID: "claude-haiku-4-5", DisplayName: "Haiku 4.5", Efforts: []string{"low", "high"}},
			{ID: "claude-haiku-5-5", DisplayName: "Haiku 5.5", Efforts: []string{"low", "high"}},
			{ID: "claude-opus-5-5", DisplayName: "Opus 5.5"},
		}},
		GenerateResult: harness.GenerateResult{Model: "claude-haiku-5-5", Output: json.RawMessage(`{"summaries":[{"path":"AGENTS.md","summary":"Drops your custom testing note."}]}`)},
	}
	service := &Service{env: env, stateDir: t.TempDir(), chatHarnesses: func() map[harness.Kind]harness.Harness {
		return map[harness.Kind]harness.Harness{
			harness.KindAntigravity: &harnesstest.Harness{StatusResult: harness.Status{Installed: true, LoggedIn: true}},
			harness.KindClaude:      claude,
		}
	}}

	response := service.Handle(context.Background(), Request{Protocol: Protocol, Operation: "change-summary", Changes: []ChangeInput{
		{Path: "AGENTS.md", Kind: "edited", Diff: "@@ -1 +1 @@\n-Run make test-all.\n+Run make test.\n"},
	}})

	require.Nil(t, response.Error)
	require.Equal(t, ChangeSummaries{Provider: harness.KindClaude, Model: "claude-haiku-5-5", Summaries: []ChangeSummary{
		{Path: "AGENTS.md", Summary: "Drops your custom testing note."},
	}}, response.Result)
	require.Len(t, claude.GeneratedWith, 1)
	require.Equal(t, "claude-haiku-5-5", claude.GeneratedWith[0].Model)
	require.Equal(t, "low", claude.GeneratedWith[0].Effort)
	require.Contains(t, claude.GeneratedWith[0].Prompt, "-Run make test-all.")
}

func TestChangeSummaryNamesTheAgentsItNeeds(t *testing.T) {
	env := testkit.Env(t)
	env.CLIConfigFile = filepath.Join(t.TempDir(), "config.yml")
	service := &Service{env: env, stateDir: t.TempDir(), chatHarnesses: func() map[harness.Kind]harness.Harness {
		return map[harness.Kind]harness.Harness{harness.KindCodex: &harnesstest.Harness{StatusResult: harness.Status{Installed: true}}}
	}}

	response := service.Handle(context.Background(), Request{Protocol: Protocol, Operation: "change-summary", Changes: []ChangeInput{{Path: "AGENTS.md"}}})

	require.Equal(t, &Problem{Code: "summary_unavailable", Message: "Sign in to Claude Code or Codex to see summaries of these changes."}, response.Error)
}
