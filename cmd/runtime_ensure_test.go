package cmd

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	appruntime "github.com/atomicobject/rhizome/pkg/app/runtime"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

func TestStartVaultRuntimeInBackgroundKeepsLiveBuild(t *testing.T) {
	t.Setenv(appruntime.AutostartEnv, "0")
	vault := newRuntimeTestVault(t)
	const build = "desktop-build"
	var shutdowns atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case appruntime.HealthPath:
			health := appruntime.Health{PID: os.Getpid(), RunID: "desktop", VaultPath: vault, Mode: appruntime.ModeHeadless, BuildID: build, Ready: true}
			if shutdowns.Load() != 0 {
				health.RunID = "stopped"
			}
			writeTestJSON(w, health)
		case appruntime.ShutdownPath:
			shutdowns.Add(1)
			w.WriteHeader(http.StatusAccepted)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	require.NoError(t, appruntime.WriteManifest(vault, appruntime.InstanceManifest{
		PID: os.Getpid(), RunID: "desktop", VaultPath: vault, Mode: appruntime.ModeHeadless,
		HTTPURL: server.URL, ControlToken: "synthetic-token",
	}))

	startAndWaitForBackgroundEnsure(t, t.Context(), vault)

	require.Zero(t, shutdowns.Load(), "background startup requested shutdown of Desktop's healthy runtime")
	_, health, err := appruntime.LiveManifest(t.Context(), vault)
	require.NoError(t, err)
	require.Equal(t, build, health.BuildID)
}

func TestStartVaultRuntimeInBackgroundSpawnsWhenMissing(t *testing.T) {
	vault := newRuntimeTestVault(t)
	require.NoError(t, repoconfig.SaveLocalConfig(vault, repoconfig.LocalConfig{}))
	env := testkit.Env(t)
	ctx := vaultconfig.WithEnv(t.Context(), env)
	t.Setenv("HOME", env.HomeDir)
	t.Setenv("USERPROFILE", env.HomeDir)
	t.Setenv("RZM_SKIP_REPO_DELEGATE", "1")
	t.Setenv(appruntime.AutostartEnv, "1")
	// TestMain routes the detached test binary through the real serve command.
	t.Setenv(agentCodeSearchHelperEnv, "1")
	var runtimePID atomic.Int64
	t.Cleanup(func() {
		stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		pid := int(runtimePID.Load())
		if pid <= 0 {
			if owner, live := appruntime.LockOwner(vault); live {
				pid = owner
			} else if manifest, err := appruntime.ReadManifest(vault); err == nil {
				pid = manifest.PID
			}
		}
		require.NoError(t, appruntime.StopVault(stopCtx, vault, 0))
		// StopVault returns once runtime.lock is released, which can precede
		// final child process exit and teardown of files in .rhizome. Wait for
		// the reaped child PID to disappear before t.TempDir removes the vault.
		if pid > 0 && pid != os.Getpid() {
			require.Eventually(t, func() bool {
				return !indexlock.PIDExists(pid)
			}, 10*time.Second, 10*time.Millisecond, "detached runtime pid %d did not exit before temp-dir cleanup", pid)
		}
	})

	startAndWaitForBackgroundEnsure(t, ctx, vault)

	var health appruntime.Health
	require.Eventually(t, func() bool {
		var err error
		_, health, err = appruntime.LiveManifest(ctx, vault)
		return err == nil
	}, 15*time.Second, 50*time.Millisecond, "background startup must publish a live runtime")
	runtimePID.Store(int64(health.PID))
	require.Equal(t, appruntime.ModeHeadless, health.Mode)
	require.NotEmpty(t, health.BuildID)
	require.NotEqual(t, os.Getpid(), health.PID)
}

func startAndWaitForBackgroundEnsure(t *testing.T, ctx context.Context, vault string) {
	t.Helper()
	done := make(chan struct{})
	ensure := backgroundEnsure
	backgroundEnsure = func(ctx context.Context, def obsidian.VaultDefinition) {
		defer close(done)
		ensure(ctx, def)
	}
	t.Cleanup(func() { backgroundEnsure = ensure })
	startVaultRuntimeInBackground(ctx, func(context.Context) (obsidian.VaultDefinition, error) {
		return obsidian.VaultDefinition{Path: vault}, nil
	})
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("background ensure did not return")
	}
}
