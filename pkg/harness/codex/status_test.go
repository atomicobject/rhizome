package codex

import (
	"context"
	"testing"

	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/harness/harnesstest"
	"github.com/atomicobject/rhizome/pkg/harness/internal/command"
	"github.com/atomicobject/rhizome/pkg/harness/internal/commandtest"
	"github.com/stretchr/testify/require"
)

func TestStatusNotInstalled(t *testing.T) {
	driver := &Driver{binary: "codex", runner: notInstalledRunner()}
	status, err := driver.Status(context.Background())
	require.NoError(t, err)
	require.False(t, status.Installed)
	require.Contains(t, status.LastError, "not installed")
	require.Equal(t, "codex login", status.LoginHint)
}

func TestStatusInstalledNotLoggedInStillListsModels(t *testing.T) {
	script := harnesstest.NewScriptedIO(
		`{"jsonrpc":"2.0","id":1,"result":{"userAgent":"codex-cli/0.154.0"}}`,
		`{"jsonrpc":"2.0","id":2,"result":{"account":null,"requiresOpenaiAuth":true}}`,
		`{"jsonrpc":"2.0","id":3,"result":{"data":[{"id":"gpt-a","model":"gpt-a","displayName":"GPT A","isDefault":true,"defaultReasoningEffort":"low","supportedReasoningEfforts":[{"reasoningEffort":"low"},{"reasoningEffort":"high"}]}]}}`,
	)
	driver := testDriver(script)
	status, err := driver.Status(context.Background())
	require.NoError(t, err)
	require.True(t, status.Installed)
	require.Equal(t, "0.154.0", status.Version)
	require.False(t, status.LoggedIn)
	require.Empty(t, status.LastError)
	require.Equal(t, []harness.ModelOption{{ID: "gpt-a", DisplayName: "GPT A", Efforts: []string{"low", "high"}, DefaultEffort: "low", Default: true}}, status.Models)
}

func TestStatusSignedOutModelListFailureIsNotAnError(t *testing.T) {
	script := harnesstest.NewScriptedIO(
		`{"jsonrpc":"2.0","id":1,"result":{"userAgent":"codex-cli/0.154.0"}}`,
		`{"jsonrpc":"2.0","id":2,"result":{"account":null,"requiresOpenaiAuth":true}}`,
		`{"jsonrpc":"2.0","id":3,"error":{"code":-32603,"message":"models unavailable"}}`,
	)
	status, err := testDriver(script).Status(context.Background())
	require.NoError(t, err)
	require.False(t, status.LoggedIn)
	require.Empty(t, status.LastError, "signed out reads as signed out, not as a failed check")
	require.Empty(t, status.Models)
}

func TestStatusOldVersionIsProbeError(t *testing.T) {
	driver := &Driver{binary: "codex", runner: &commandtest.Runner{Results: []command.Result{{Stdout: "codex-cli 0.149.0"}}}}
	status, err := driver.Status(context.Background())
	require.NoError(t, err)
	require.True(t, status.Installed)
	require.False(t, status.LoggedIn)
	require.Equal(t, "0.149.0", status.Version)
	require.Contains(t, status.LastError, "older than minimum")
}

func TestStatusReady(t *testing.T) {
	script := harnesstest.NewScriptedIO(
		`{"jsonrpc":"2.0","id":1,"result":{"userAgent":"codex-cli/0.154.0"}}`,
		`{"jsonrpc":"2.0","id":2,"result":{"account":{"type":"chatgpt","email":"person@example.com","planType":"team"},"requiresOpenaiAuth":true}}`,
		`{"jsonrpc":"2.0","id":3,"result":{"data":[{"id":"gpt-a","model":"gpt-a","displayName":"GPT A","isDefault":true,"supportedReasoningEfforts":[{"reasoningEffort":"high"},{"reasoningEffort":"medium"}]},{"id":"gpt-b","model":"gpt-b","supportedReasoningEfforts":[{"reasoningEffort":"high"}]}]}}`,
	)
	driver := testDriver(script)
	status, err := driver.Status(context.Background())
	require.NoError(t, err)
	require.True(t, status.Installed)
	require.True(t, status.LoggedIn)
	require.Equal(t, "person@example.com", status.Account)
	require.Equal(t, []harness.ModelOption{{ID: "gpt-a", DisplayName: "GPT A", Efforts: []string{"high", "medium"}, Default: true}, {ID: "gpt-b", DisplayName: "gpt-b", Efforts: []string{"high"}}}, status.Models)
	require.False(t, status.Capabilities.SupportsAllowedTools)
	require.True(t, status.Capabilities.SupportsAllowForSession)
	require.Empty(t, status.LastError)
}

func TestStatusWithoutAccount(t *testing.T) {
	for _, tc := range []struct {
		name, result string
		ready        bool
	}{
		{"provider", `{"account":null,"requiresOpenaiAuth":false}`, true},
		{"omitted", `{"account":null}`, false},
		{"null", `{"account":null,"requiresOpenaiAuth":null}`, false},
		{"malformed", `{"account":null,"requiresOpenaiAuth":"false"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := harnesstest.NewScriptedIO(
				`{"jsonrpc":"2.0","id":1,"result":{"userAgent":"codex-cli/0.154.0"}}`,
				`{"jsonrpc":"2.0","id":2,"result":`+tc.result+`}`,
				`{"jsonrpc":"2.0","id":3,"result":{"data":[{"id":"gpt-a"}]}}`,
			)
			status, err := testDriver(script).Status(t.Context())
			require.NoError(t, err)
			require.True(t, status.Installed)
			require.Equal(t, tc.ready, status.LoggedIn)
			require.Empty(t, status.Account)
			require.Empty(t, status.LastError)
			require.Len(t, status.Models, 1)
			if tc.ready {
				require.Empty(t, status.LoginHint)
			} else {
				require.Equal(t, "codex login", status.LoginHint)
			}
		})
	}
}

func TestStatusProbeErrors(t *testing.T) {
	t.Run("account read error", func(t *testing.T) {
		script := harnesstest.NewScriptedIO(
			`{"jsonrpc":"2.0","id":1,"result":{"userAgent":"codex-cli/0.154.0"}}`,
			`{"jsonrpc":"2.0","id":2,"error":{"code":-32603,"message":"account probe failed"}}`,
		)
		status, err := testDriver(script).Status(t.Context())
		require.NoError(t, err)
		require.True(t, status.Installed)
		require.False(t, status.LoggedIn)
		require.Equal(t, "codex login", status.LoginHint)
		require.Contains(t, status.LastError, "account probe failed")
	})

	t.Run("provider model list error", func(t *testing.T) {
		script := harnesstest.NewScriptedIO(
			`{"jsonrpc":"2.0","id":1,"result":{"userAgent":"codex-cli/0.154.0"}}`,
			`{"jsonrpc":"2.0","id":2,"result":{"account":null,"requiresOpenaiAuth":false}}`,
			`{"jsonrpc":"2.0","id":3,"error":{"code":-32603,"message":"models unavailable"}}`,
		)
		status, err := testDriver(script).Status(t.Context())
		require.NoError(t, err)
		require.True(t, status.Installed)
		require.True(t, status.LoggedIn)
		require.Empty(t, status.Account)
		require.Empty(t, status.LoginHint)
		require.Contains(t, status.LastError, "models unavailable")
	})
}
