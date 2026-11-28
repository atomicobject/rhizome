package antigravity

import (
	"context"
	"os"
	"testing"

	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/harness/internal/command"
	"github.com/stretchr/testify/require"
)

func TestStatusGroupsModelsByThinkingLevel(t *testing.T) {
	listing, err := os.ReadFile("testdata/models-1.5.14.txt")
	require.NoError(t, err)
	runner := &fakeRunner{results: map[string]command.Result{"--version": {Stdout: "1.5.14\n"}, "models": {Stdout: string(listing)}}}
	status, err := (&Driver{binary: "agy", runner: runner}).Status(context.Background())
	require.NoError(t, err)
	require.True(t, status.Installed)
	require.True(t, status.LoggedIn)
	require.Equal(t, "1.5.14", status.Version)

	byID := make(map[string]harness.ModelOption)
	for _, model := range status.Models {
		byID[model.ID] = model
	}
	require.Equal(t, harness.ModelOption{ID: "gemini-4-neon", DisplayName: "Gemini 4 Neon", Efforts: []string{"low", "medium", "high", "xhigh"}, DefaultEffort: "high", Default: true}, byID["gemini-4-neon"])
	require.Equal(t, []string{"low", "medium", "high"}, byID["claude-opus-5-5"].Efforts)
	// Families listed once keep their full ID, as the agent's model option does.
	require.Equal(t, harness.ModelOption{ID: "gpt-oss-120b-medium", DisplayName: "GPT-OSS 120B (Medium)"}, byID["gpt-oss-120b-medium"])
	require.Contains(t, byID, "gemini-pro-orchestrator-neon")
	require.Len(t, status.Models, 11)
}

func TestStatusReportsListingFailure(t *testing.T) {
	runner := &fakeRunner{results: map[string]command.Result{"--version": {Stdout: "1.5.14"}, "models": {ExitCode: 1, Stderr: "⠋ Fetching available models...\rnot signed in"}}}
	status, err := (&Driver{binary: "agy", runner: runner}).Status(context.Background())
	require.NoError(t, err)
	require.False(t, status.LoggedIn)
	require.Contains(t, status.LastError, "not signed in")
	require.NotContains(t, status.LastError, "Fetching")
}
