package codex

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/harness/harnesstest"
	"github.com/atomicobject/rhizome/pkg/harness/internal/command"
	"github.com/stretchr/testify/require"
)

func TestListSkills(t *testing.T) {
	t.Run("not installed", func(t *testing.T) {
		_, err := (&Driver{binary: "codex", runner: notInstalledRunner()}).ListSkills(context.Background(), "/tmp/vault")
		require.ErrorIs(t, err, harness.ErrNotInstalled)
	})

	t.Run("refreshes plugins then queries skills/list for dir and filters disabled", func(t *testing.T) {
		script := harnesstest.NewScriptedIO(
			`{"jsonrpc":"2.0","id":1,"result":{"userAgent":"codex-cli/0.171.0"}}`,
			`{"jsonrpc":"2.0","id":2,"result":{"marketplaces":[]}}`,
			`{"jsonrpc":"2.0","id":3,"result":{"data":[{"cwd":"/tmp/vault","errors":[],"skills":[{"name":"rhizome","description":"Vault context.","scope":"repo","enabled":true},{"name":"disabled-skill","description":"Off.","scope":"user","enabled":false},{"name":"impeccable","description":"","interface":{"shortDescription":"Polish UI."},"scope":"user","enabled":true},{"name":"ao-kb:curate","description":"Curate KB.","scope":"user","pluginId":"ao-kb@ao-toolkit","enabled":true},{"name":"system-skill","description":"","shortDescription":"Built in.","scope":"system","enabled":true}]}]}}`,
		)
		var gotDir string
		driver := &Driver{
			binary: "codex",
			runner: &fakeRunner{results: []command.Result{{Stdout: "codex-cli 0.171.0"}}},
			start: func(_ context.Context, _ string, _ []string, dir string, _ []string) (transport, error) {
				gotDir = dir
				return newJSONTransport(script, script, script), nil
			},
		}
		skills, err := driver.ListSkills(context.Background(), "/tmp/vault")
		require.NoError(t, err)
		require.Equal(t, "/tmp/vault", gotDir)
		require.Equal(t, []harness.Skill{
			{Name: "ao-kb:curate", Description: "Curate KB.", Scope: "plugin"},
			{Name: "impeccable", Description: "Polish UI.", Scope: "user"},
			{Name: "rhizome", Description: "Vault context.", Scope: "project"},
			{Name: "system-skill", Description: "Built in.", Scope: "system"},
		}, skills)

		var methods []string
		for _, line := range script.Writes() {
			var req struct {
				Method string `json:"method"`
				Params struct {
					Cwds        []string `json:"cwds"`
					ForceReload bool     `json:"forceReload"`
				} `json:"params"`
			}
			if json.Unmarshal([]byte(line), &req) == nil && req.Method != "" {
				methods = append(methods, req.Method)
				if req.Method == "plugin/list" {
					require.Equal(t, []string{"/tmp/vault"}, req.Params.Cwds)
				}
				if req.Method == "skills/list" {
					require.Equal(t, []string{"/tmp/vault"}, req.Params.Cwds)
					require.True(t, req.Params.ForceReload)
				}
			}
		}
		require.Equal(t, []string{"initialize", "initialized", "plugin/list", "skills/list"}, methods)
	})

	t.Run("falls back to skills/list when plugin/list fails", func(t *testing.T) {
		script := harnesstest.NewScriptedIO(
			`{"jsonrpc":"2.0","id":1,"result":{"userAgent":"codex-cli/0.171.0"}}`,
			`{"jsonrpc":"2.0","id":2,"error":{"code":-32601,"message":"offline"}}`,
			`{"jsonrpc":"2.0","id":3,"result":{"data":[{"cwd":"/tmp/vault","errors":[],"skills":[{"name":"rhizome","description":"Vault context.","scope":"repo","enabled":true}]}]}}`,
		)
		driver := &Driver{
			binary: "codex",
			runner: &fakeRunner{results: []command.Result{{Stdout: "codex-cli 0.171.0"}}},
			start: func(_ context.Context, _ string, _ []string, _ string, _ []string) (transport, error) {
				return newJSONTransport(script, script, script), nil
			},
		}
		skills, err := driver.ListSkills(context.Background(), "/tmp/vault")
		require.NoError(t, err)
		require.Equal(t, []harness.Skill{
			{Name: "rhizome", Description: "Vault context.", Scope: "project"},
		}, skills)
	})

	t.Run("falls back to skills/list when plugin/list stalls past sub-timeout", func(t *testing.T) {
		script := harnesstest.NewScriptedIO(
			`{"jsonrpc":"2.0","id":1,"result":{"userAgent":"codex-cli/0.171.0"}}`,
			// No reply for id:2 (plugin/list); reply only for id:3 (skills/list).
			`{"jsonrpc":"2.0","id":3,"result":{"data":[{"cwd":"/tmp/vault","errors":[],"skills":[{"name":"rhizome","description":"Vault context.","scope":"repo","enabled":true}]}]}}`,
		)
		driver := &Driver{
			binary:               "codex",
			pluginRefreshTimeout: 30 * time.Millisecond,
			runner:               &fakeRunner{results: []command.Result{{Stdout: "codex-cli 0.171.0"}}},
			start: func(_ context.Context, _ string, _ []string, _ string, _ []string) (transport, error) {
				return newJSONTransport(script, script, script), nil
			},
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		skills, err := driver.ListSkills(ctx, "/tmp/vault")
		require.NoError(t, err)
		require.Equal(t, []harness.Skill{
			{Name: "rhizome", Description: "Vault context.", Scope: "project"},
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
	t.Logf("codex listed %d skills", len(skills))
}
