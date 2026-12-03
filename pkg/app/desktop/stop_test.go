package desktop

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"

	appruntime "github.com/atomicobject/rhizome/pkg/app/runtime"

	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

func TestStopReportsAFolderWithoutARuntimeAsStopped(t *testing.T) {
	s := testService(t)
	folder := config(t, repoconfig.LocalRhizomeConfig{})
	result, err := s.Stop(context.Background(), Request{Folder: folder})
	require.NoError(t, err)
	require.True(t, result.Stopped)
}

func TestStopHeadlessOnlyLeavesAttachedRuntimeRunning(t *testing.T) {
	for _, mode := range []appruntime.Mode{appruntime.ModeHeadless, appruntime.ModeAttached} {
		t.Run(string(mode), func(t *testing.T) {
			s := testService(t)
			folder := config(t, repoconfig.LocalRhizomeConfig{})
			release, acquired, err := indexlock.TryAcquire(appruntime.LockPath(folder))
			require.NoError(t, err)
			require.True(t, acquired)
			var shutdown atomic.Bool
			t.Cleanup(func() {
				if !shutdown.Load() {
					_ = release()
				}
			})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == appruntime.ShutdownPath {
					shutdown.Store(true)
					_ = release()
					w.WriteHeader(http.StatusAccepted)
					return
				}
				health := appruntime.Health{VaultPath: folder, PID: os.Getpid(), RunID: "running", Mode: mode}
				if shutdown.Load() {
					health.RunID = "stopped"
				}
				_ = json.NewEncoder(w).Encode(health)
			}))
			t.Cleanup(server.Close)
			require.NoError(t, appruntime.WriteManifest(folder, appruntime.InstanceManifest{
				VaultPath: folder, PID: os.Getpid(), RunID: "running", Mode: mode, HTTPURL: server.URL, ControlToken: "synthetic-token",
			}))

			result, err := s.Stop(t.Context(), Request{Folder: folder, HeadlessOnly: true, RunID: "previous-run"})
			require.NoError(t, err)
			require.False(t, result.Stopped)
			require.False(t, shutdown.Load())

			result, err = s.Stop(t.Context(), Request{Folder: folder, HeadlessOnly: true, RunID: "running"})
			require.NoError(t, err)
			require.Equal(t, mode == appruntime.ModeHeadless, result.Stopped)
			require.Equal(t, result.Stopped, shutdown.Load())
		})
	}
}

func TestStopNeverShutsDownARuntimeAnotherFoldersManifestNames(t *testing.T) {
	s := testService(t)
	folder := config(t, repoconfig.LocalRhizomeConfig{})
	other := t.TempDir()
	var posts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			posts.Add(1)
		}
		_ = json.NewEncoder(w).Encode(appruntime.Health{VaultPath: other, PID: os.Getpid(), RunID: "other", Mode: appruntime.ModeHeadless, Ready: true})
	}))
	t.Cleanup(server.Close)
	require.NoError(t, appruntime.WriteManifest(folder, appruntime.InstanceManifest{
		VaultPath: other, HTTPURL: server.URL, PID: os.Getpid(), RunID: "other", ControlToken: "synthetic-control-secret",
	}))

	_, err := s.Stop(context.Background(), Request{Folder: folder})
	require.ErrorContains(t, err, "another folder")
	require.Zero(t, posts.Load(), "no shutdown request reaches the other runtime")
}
