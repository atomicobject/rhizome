package codex

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/harness/harnesstest"
	"github.com/atomicobject/rhizome/pkg/harness/internal/command"
	"github.com/atomicobject/rhizome/pkg/harness/internal/commandtest"
	"github.com/stretchr/testify/require"
)

func TestCanceledVersionProbeDoesNotPoisonCache(t *testing.T) {
	calls := 0
	runner := &commandtest.Runner{}
	driver := &Driver{runner: runner}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runner.RunFunc = func(ctx context.Context, _ command.Spec) (command.Result, error) {
		calls++
		if calls == 1 {
			cancel()
			return command.Result{}, ctx.Err()
		}
		return command.Result{Stdout: "0.154.0"}, nil
	}
	_, err := driver.checkedVersion(ctx, "fake-version")
	require.ErrorIs(t, err, harness.ErrTimeout)
	require.ErrorIs(t, err, context.Canceled)
	version, err := driver.checkedVersion(context.Background(), "fake-version")
	require.NoError(t, err)
	require.Equal(t, "0.154.0", version)
	require.Equal(t, 2, calls, "interrupted probe must be retried")
	version, err = driver.checkedVersion(context.Background(), "fake-version")
	require.NoError(t, err)
	require.Equal(t, "0.154.0", version)
	require.Equal(t, 2, calls, "healthy version must remain cached")
}

func TestVersionProbeCachesCompletedFailure(t *testing.T) {
	runner := &commandtest.Runner{Results: []command.Result{{ExitCode: 7, Stderr: "version unavailable"}}}
	driver := &Driver{runner: runner}
	for i := 0; i < 2; i++ {
		_, err := driver.checkedVersion(context.Background(), "fake-version")
		require.ErrorIs(t, err, harness.ErrCommandFailed)
		require.Contains(t, err.Error(), "version unavailable")
	}
	require.Len(t, runner.Commands, 1)
}

func TestForgetVersionSeesAnUpgradedCLI(t *testing.T) {
	runner := &commandtest.Runner{Results: []command.Result{{Stdout: "0.140.0"}, {Stdout: "0.154.0"}}}
	driver := &Driver{runner: runner}
	_, err := driver.checkedVersion(context.Background(), "fake-version")
	require.ErrorIs(t, err, harness.ErrInitialize)
	driver.ForgetVersion()
	version, err := driver.checkedVersion(context.Background(), "fake-version")
	require.NoError(t, err)
	require.Equal(t, "0.154.0", version)
}

func TestHandshakeProductVersion(t *testing.T) {
	for _, tc := range []struct {
		name, agent string
		wantErr     error
		userInput   bool
	}{
		{"prerelease", "rhizome/0.172.0-alpha.3 (Mac OS 26.1.2; arm64) Terminal/2.1.0 (rhizome; dev)", nil, true},
		{"build metadata", "rhizome/0.171.0-beta.1+build.42 (Mac OS 26.1.2; arm64)", nil, false},
		{"older", "codex-cli/0.154.0 (Mac OS 26.1.2; arm64)", nil, false},
		{"multiword product", "Example App/0.154.0 (Mac OS 26.1.2; arm64) Terminal/2.1.0", nil, false},
		{"minimum", "rhizome/0.150.0", nil, false},
		{"unsupported", "rhizome/0.149.0 (Mac OS 26.1.2; arm64)", harness.ErrInitialize, false},
		{"development", "rhizome/dev (Mac OS 26.1.2; arm64)", harness.ErrDecode, false},
		{"missing", "rhizome (Mac OS 26.1.2; arm64) Terminal/2.1.0", harness.ErrDecode, false},
		{"os only", "(Mac OS 26.1.2; arm64)", harness.ErrDecode, false},
		{"partial", "rhizome/0.170 (Mac OS 26.1.2; arm64)", harness.ErrDecode, false},
		{"extra component", "rhizome/0.172.0.1", harness.ErrDecode, false},
		{"embedded", "rhizome/dev-0.172.0", harness.ErrDecode, false},
		{"empty suffix", "rhizome/0.172.0- Terminal/2.1.0", harness.ErrDecode, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := harnesstest.NewScriptedIO(
				`{"id":1,"result":{"userAgent":"`+tc.agent+`"}}`,
				`{"id":2,"result":{"thread":{"id":"test"}}}`,
			)
			session, err := testDriver(script).StartSession(t.Context(), harness.SessionOptions{Cwd: t.TempDir()})
			if session != nil {
				require.NoError(t, session.Stop())
			}
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr, "sent %s", script.Writes())
				require.NotContains(t, transcriptMethods(t, script.Writes()), "thread/start")
				return
			}
			require.NoError(t, err)
			var start rpcMessage
			require.NoError(t, json.Unmarshal([]byte(script.Writes()[2]), &start))
			var params threadParams
			require.NoError(t, json.Unmarshal(start.Params, &params))
			features, _ := params.Config["features"].(map[string]any)
			require.Equal(t, tc.userInput, features["default_mode_request_user_input"] == true)
		})
	}
}
