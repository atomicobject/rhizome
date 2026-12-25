package cmd

import (
	"context"
	"encoding/json"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"testing"

	"github.com/atomicobject/rhizome/pkg/app/agentcode"
	"github.com/stretchr/testify/require"
)

func TestAgentCodeDescribeSelectedSchemas(t *testing.T) {
	vault := setupAgentTestVault(t, map[string]string{"note.md": "# Fixture\n"})
	for _, selection := range []string{"input", "output", "both"} {
		t.Run(selection, func(t *testing.T) {
			stdout, _, err := runRootCLI(t, vaultconfig.WithEnv(context.Background(), vault.env), []string{
				"agent", "code", "describe", "--operation", "queryRecipe", "--schema", selection, "--vault", vault.name,
			})
			require.NoError(t, err)
			var response agentcode.DescribeResponse
			require.NoError(t, json.Unmarshal([]byte(stdout), &response))
			require.Equal(t, []string{"query_recipe"}, response.Selected)
			require.Len(t, response.Operations, 1)
			require.Equal(t, "queryRecipe", response.Operations[0].Method)
			if selection == "input" {
				require.NotEmpty(t, response.Operations[0].InputSchema)
				require.Empty(t, response.Operations[0].OutputSchema)
			} else if selection == "output" {
				require.Empty(t, response.Operations[0].InputSchema)
				require.NotEmpty(t, response.Operations[0].OutputSchema)
			} else {
				require.NotEmpty(t, response.Operations[0].InputSchema)
				require.NotEmpty(t, response.Operations[0].OutputSchema)
			}
		})
	}
	_, _, err := runRootCLI(t, vaultconfig.WithEnv(context.Background(), vault.env), []string{
		"agent", "code", "describe", "--operation", "files", "--schema", "inputs", "--vault", vault.name,
	})
	require.Error(t, err)
}

func TestAgentCodeSurfaceAbout(t *testing.T) {
	vault := setupAgentTestVault(t, map[string]string{"note.md": "# Fixture\n"})
	ctx := vaultconfig.WithEnv(context.Background(), vault.env)
	find := func(about string) agentcode.SurfaceResponse {
		t.Helper()
		stdout, _, err := runRootCLI(t, ctx, []string{"agent", "code", "surface", "--about", about, "--vault", vault.name})
		require.NoError(t, err)
		var result agentcode.SurfaceResponse
		require.NoError(t, json.Unmarshal([]byte(stdout), &result))
		require.Equal(t, about, result.About)
		return result
	}
	all := agentcode.Surface()
	for _, op := range all.Operations {
		matches, err := all.ForTopic(op.Method)
		require.NoError(t, err)
		require.Contains(t, matches.Operations, op)
	}
	found := find("ACTIONrun trusted")
	require.Equal(t, all.VersionHash, found.VersionHash)
	require.Len(t, found.Operations, 1)
	require.Equal(t, "action_run", found.Operations[0].Name)
	require.NotEmpty(t, found.Operations[0].Effects)
	require.Equal(t, []string{"rzm agent code describe --schema input --operation actionRun"}, found.Examples)
	missing := find("no-such-operation")
	require.Equal(t, []agentcode.OperationIndex{}, missing.Operations)
	require.Equal(t, []string{"rzm agent code surface"}, missing.Examples)
	_, err := all.ForTopic(" ")
	require.Error(t, err)
}
