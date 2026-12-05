package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/pkg/app/repoexec"
	appruntime "github.com/atomicobject/rhizome/pkg/app/runtime"
	appupdate "github.com/atomicobject/rhizome/pkg/app/update"
	"github.com/atomicobject/rhizome/pkg/repositorytrust"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"

	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

func testService(t *testing.T) *Service {
	t.Helper()
	s, err := New(filepath.Join(t.TempDir(), "desktop"), vaultconfig.Env{HomeDir: t.TempDir()})
	require.NoError(t, err)
	s.env.HomeDir = t.TempDir()
	// Selection must not depend on whether this machine has Rhizome Dev.
	s.env.LookupEnv = func(key string) (string, bool) { return "", key == repoexec.DevAppEnv }
	s.available = func() string { return "" }
	s.readsIndex = func(string) error { return nil }
	s.trust = repositorytrust.Store{Dir: filepath.Join(t.TempDir(), "trust")}
	s.ensure = func(context.Context, appruntime.EnsureOptions) (appruntime.EnsureResult, error) {
		t.Fatal("unexpected runtime start")
		return appruntime.EnsureResult{}, nil
	}
	s.ensurePinned = func(context.Context, appupdate.EnsureOptions) error { t.Fatal("unexpected download"); return nil }
	s.install = func(context.Context, appupdate.Options) (appupdate.Result, error) {
		t.Fatal("unexpected pin update")
		return appupdate.Result{}, nil
	}
	return s
}
func config(t *testing.T, cfg repoconfig.LocalRhizomeConfig) string {
	t.Helper()
	folder := t.TempDir()
	require.NoError(t, repoconfig.SaveLocalConfig(folder, repoconfig.LocalConfig{Rhizome: cfg}))
	canonical, err := repositorytrust.CanonicalCheckout(folder)
	require.NoError(t, err)
	return canonical
}
func script(t *testing.T, path, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("executable shell fixture requires Unix")
	}
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755))
	return path
}
func workingScript(t *testing.T, path string) string {
	return script(t, path, "case \"$1\" in --version) echo 'rzm version v1.2.3';; serve) echo 'serve --headless';; *) exit 2;; esac")
}
func code(t *testing.T, err error, want string) {
	t.Helper()
	var p *Problem
	require.ErrorAs(t, err, &p)
	require.Equal(t, want, p.Code)
}

func TestInspectIsInertAndTrustPrecedesAllExecution(t *testing.T) {
	for _, authority := range []string{"development", "managed", "external", "global"} {
		t.Run(authority, func(t *testing.T) {
			s := testService(t)
			cfg := repoconfig.LocalRhizomeConfig{}
			switch authority {
			case "development":
				cfg.DevBinaryDir = "dev"
			case "managed":
				cfg.Version = "v1.2.3"
			case "external":
				cfg.BinaryManager = "external"
			}
			folder := config(t, cfg)
			sentinel := filepath.Join(folder, "executed")
			target := filepath.Join(folder, "dev", runtime.GOOS, repoexec.ExecutableName())
			if authority == "managed" {
				target = filepath.Join(folder, ".rhizome", "bin", repoexec.PlatformDir(), repoexec.ExecutableName())
			}
			script(t, target, "touch '"+sentinel+"'; echo 'rzm version v1.2.3'")
			info, err := s.Inspect(folder)
			require.NoError(t, err)
			require.Equal(t, authority, info.Authority)
			require.True(t, info.Configured)
			if authority == "development" {
				require.Equal(t, target, info.Executable)
			} else {
				require.Empty(t, info.Executable)
			}
			require.NoFileExists(t, sentinel)
			require.NoDirExists(t, s.trust.Dir)
			require.NoDirExists(t, s.stateDir)
			if authority == "development" || authority == "managed" {
				_, err = s.Open(context.Background(), Request{Folder: folder})
				code(t, err, "trust_required")
				require.NoFileExists(t, sentinel)
			}
		})
	}
}

func TestFolderIdentityAndCanonicalTrust(t *testing.T) {
	s := testService(t)
	folder := config(t, repoconfig.LocalRhizomeConfig{Version: "v1.2.3"})
	nested := filepath.Join(folder, "nested")
	require.NoError(t, os.Mkdir(nested, 0o755))
	root, err := s.Inspect(folder)
	require.NoError(t, err)
	child, err := s.Inspect(nested)
	require.NoError(t, err)
	require.Equal(t, root.ID, child.ID)
	require.Equal(t, folder, child.Path)
	_, err = s.Trust(nested)
	code(t, err, "invalid_request")
	trusted, err := s.Trust(folder)
	require.NoError(t, err)
	require.True(t, trusted.Trusted)
	require.False(t, trusted.TrustRequired)
	_, err = s.Inspect("relative")
	code(t, err, "invalid_request")
	_, err = s.Inspect(filepath.Join(folder, "gone"))
	code(t, err, "folder_missing")
}

func TestExplicitTrustRecordsActionPermissionForExternalAndGlobalExecutables(t *testing.T) {
	for _, manager := range []string{"", "external"} {
		t.Run(manager, func(t *testing.T) {
			s := testService(t)
			folder := config(t, repoconfig.LocalRhizomeConfig{BinaryManager: manager})
			before, err := s.Inspect(folder)
			require.NoError(t, err)
			require.False(t, before.Trusted)
			require.False(t, before.TrustRequired, "opening with a global binary remains independent of action trust")
			after, err := s.Trust(folder)
			require.NoError(t, err)
			require.True(t, after.Trusted)
			trusted, err := s.trust.Trusted(folder)
			require.NoError(t, err)
			require.True(t, trusted, "module actions read the same checkout trust record")
		})
	}
}

func TestOpenPassesExactSelectedBinaryAndBuildToRuntime(t *testing.T) {
	for _, authority := range []string{"development", "managed", "external", "global"} {
		t.Run(authority, func(t *testing.T) {
			s := testService(t)
			cfg := repoconfig.LocalRhizomeConfig{}
			switch authority {
			case "development":
				cfg.DevBinaryDir = "dev"
			case "managed":
				cfg.Version = "v1.2.3"
			case "external":
				cfg.BinaryManager = "external"
			}
			folder := config(t, cfg)
			req := Request{Folder: folder}
			target := filepath.Join(folder, "chosen-rzm")
			switch authority {
			case "development":
				target = filepath.Join(folder, "dev", runtime.GOOS, repoexec.ExecutableName())
			case "managed":
				target = filepath.Join(folder, ".rhizome", "bin", repoexec.PlatformDir(), repoexec.ExecutableName())
			case "external":
				req.Executable = target
			case "global":
				req.GlobalExecutable = target
			}
			workingScript(t, target)
			if authority == "managed" || authority == "development" {
				_, err := s.Trust(folder)
				require.NoError(t, err)
			}
			prepared := false
			s.ensurePinned = func(_ context.Context, opts appupdate.EnsureOptions) error {
				require.Equal(t, folder, opts.CfgDir)
				require.Equal(t, "v1.2.3", opts.Config.Rhizome.Version)
				prepared = true
				return nil
			}
			s.ensure = func(_ context.Context, opts appruntime.EnsureOptions) (appruntime.EnsureResult, error) {
				require.Equal(t, target, opts.Executable)
				require.Equal(t, folder, opts.VaultPath)
				if authority == "external" {
					require.Empty(t, opts.BuildID)
					require.Equal(t, appruntime.BuildID("v1.2.3", target), opts.SameExecutableBuildID)
				} else {
					require.Equal(t, appruntime.BuildID("v1.2.3", target), opts.BuildID)
					require.Empty(t, opts.SameExecutableBuildID)
				}
				require.True(t, opts.Autostart)
				require.True(t, opts.Wait)
				if authority == "managed" {
					require.True(t, prepared)
				}
				return appruntime.EnsureResult{Spawned: true, Client: &appruntime.Client{Manifest: appruntime.InstanceManifest{HTTPURL: "http://127.0.0.1:4567", ControlToken: "synthetic-control-secret"}}, Health: appruntime.Health{VaultPath: folder, Version: "v1.2.3", BuildID: opts.BuildID, PID: 123, Mode: appruntime.ModeHeadless, RunID: "test-run"}}, nil
			}
			result, err := s.Open(context.Background(), req)
			require.NoError(t, err)
			require.Equal(t, "http://127.0.0.1:4567", result.URL)
			require.True(t, result.Spawned)
			data, err := json.Marshal(result)
			require.NoError(t, err)
			require.NotContains(t, string(data), "synthetic-control-secret")
			require.Contains(t, string(data), `"runId":"test-run"`)
		})
	}
}

func TestOpenReportsAnUnpublishedPinSeparatelyFromInstallFailures(t *testing.T) {
	s := testService(t)
	folder := config(t, repoconfig.LocalRhizomeConfig{Version: "v0.48.0"})
	_, err := s.Trust(folder)
	require.NoError(t, err)

	s.ensurePinned = func(context.Context, appupdate.EnsureOptions) error {
		return fmt.Errorf("manifest stage failed: %w", appupdate.ErrReleaseNotFound)
	}
	_, err = s.Open(context.Background(), Request{Folder: folder})
	code(t, err, "pinned_version_unavailable")
	require.Contains(t, err.Error(), "v0.48.0")

	s.ensurePinned = func(context.Context, appupdate.EnsureOptions) error { return errors.New("connection refused") }
	_, err = s.Open(context.Background(), Request{Folder: folder})
	code(t, err, "install_error")
}

func TestOpenReportsAPinTooOldForDesktopSeparately(t *testing.T) {
	s := testService(t)
	folder := config(t, repoconfig.LocalRhizomeConfig{Version: "v0.48.0"})
	_, err := s.Trust(folder)
	require.NoError(t, err)
	pinned := filepath.Join(folder, ".rhizome", "bin", repoexec.PlatformDir(), repoexec.ExecutableName())
	s.ensurePinned = func(context.Context, appupdate.EnsureOptions) error {
		script(t, pinned, "echo 'rzm version v0.48.0'")
		return nil
	}
	_, err = s.Open(context.Background(), Request{Folder: folder})
	code(t, err, "pinned_version_unsupported")
	require.Contains(t, err.Error(), "v0.48.0")

	s.ensurePinned = func(context.Context, appupdate.EnsureOptions) error {
		script(t, pinned, "case \"$1\" in --version) echo 'rzm version v0.48.0';; *) exit 1;; esac")
		return nil
	}
	_, err = s.Open(context.Background(), Request{Folder: folder})
	code(t, err, "runtime_error")
}

func TestOpenWorktreeChoiceOverridesPinAndClearingRestoresIt(t *testing.T) {
	s := testService(t)
	folder := config(t, repoconfig.LocalRhizomeConfig{Version: "v0.48.0"})
	chosen := workingScript(t, filepath.Join(t.TempDir(), "rzm"))
	pinned := filepath.Join(folder, ".rhizome", "bin", repoexec.PlatformDir(), repoexec.ExecutableName())
	installed := 0
	s.ensurePinned = func(context.Context, appupdate.EnsureOptions) error {
		installed++
		workingScript(t, pinned)
		return nil
	}
	s.ensure = func(_ context.Context, opts appruntime.EnsureOptions) (appruntime.EnsureResult, error) {
		if opts.Executable == chosen {
			require.Empty(t, opts.BuildID, "a chosen executable may be a shim")
		}
		return appruntime.EnsureResult{Spawned: true, Client: &appruntime.Client{Manifest: appruntime.InstanceManifest{HTTPURL: "http://127.0.0.1:4567"}}, Health: appruntime.Health{VaultPath: folder, PID: 123, Mode: appruntime.ModeHeadless, BuildID: opts.BuildID, Version: opts.Executable}}, nil
	}
	_, err := s.Open(context.Background(), Request{Folder: folder, Executable: chosen})
	code(t, err, "trust_required")
	require.Zero(t, installed)
	_, err = s.Trust(folder)
	require.NoError(t, err)
	result, err := s.Open(context.Background(), Request{Folder: folder, Executable: chosen})
	require.NoError(t, err)
	require.Equal(t, chosen, result.Version)
	require.Zero(t, installed)
	result, err = s.Open(context.Background(), Request{Folder: folder})
	require.NoError(t, err)
	require.Equal(t, pinned, result.Version)
	require.Equal(t, 1, installed)
}

func TestOpenRejectsUnsupportedBuildBeforeSpawn(t *testing.T) {
	s := testService(t)
	folder := config(t, repoconfig.LocalRhizomeConfig{})
	target := script(t, filepath.Join(t.TempDir(), "rzm"), "echo 'rzm version v0.1.0'")
	_, err := s.Open(context.Background(), Request{Folder: folder, GlobalExecutable: target})
	code(t, err, "runtime_error")
	require.Contains(t, err.Error(), "serve --headless")
}

func TestExternalAttachesVerifiedRuntimeWithoutExecutable(t *testing.T) {
	s := testService(t)
	folder := config(t, repoconfig.LocalRhizomeConfig{BinaryManager: "external"})
	health := appruntime.Health{VaultPath: folder, PID: 321, RunID: "fixture-run", Mode: appruntime.ModeAttached, Version: "v1.2.3"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, appruntime.HealthPath, r.URL.Path)
		require.Empty(t, r.Header.Get("Authorization"))
		require.NoError(t, json.NewEncoder(w).Encode(health))
	}))
	defer server.Close()
	require.NoError(t, appruntime.WriteManifest(folder, appruntime.InstanceManifest{VaultPath: folder, HTTPURL: server.URL, PID: health.PID, RunID: health.RunID, ControlToken: "synthetic-secret"}))
	result, err := s.Open(context.Background(), Request{Folder: folder})
	require.NoError(t, err)
	require.Equal(t, server.URL, result.URL)
	require.False(t, result.Spawned)
	// A runtime serving another folder is not this folder's runtime, so Open
	// starts one with the app's global executable instead of attaching.
	health.VaultPath = t.TempDir()
	global := workingScript(t, filepath.Join(t.TempDir(), "rzm"))
	s.ensure = func(_ context.Context, opts appruntime.EnsureOptions) (appruntime.EnsureResult, error) {
		require.Equal(t, global, opts.Executable)
		require.Empty(t, opts.BuildID)
		return appruntime.EnsureResult{Spawned: true, Client: &appruntime.Client{Manifest: appruntime.InstanceManifest{HTTPURL: "http://127.0.0.1:4567"}}, Health: appruntime.Health{VaultPath: folder, PID: 123, Mode: appruntime.ModeHeadless}}, nil
	}
	result, err = s.Open(context.Background(), Request{Folder: folder, GlobalExecutable: global})
	require.NoError(t, err)
	require.True(t, result.Spawned)
}

func TestOpenRejectsRemoteAndForeignManifestsBeforeProbe(t *testing.T) {
	s := testService(t)
	folder := config(t, repoconfig.LocalRhizomeConfig{BinaryManager: "external"})
	for _, m := range []appruntime.InstanceManifest{{VaultPath: folder, HTTPURL: "http://example.invalid:1234"}, {VaultPath: t.TempDir(), HTTPURL: "http://127.0.0.1:1234"}} {
		require.NoError(t, appruntime.WriteManifest(folder, m))
		_, err := s.Open(context.Background(), Request{Folder: folder})
		code(t, err, "runtime_error")
	}
}

func TestRuntimeOriginRejectsUnexpectedAddresses(t *testing.T) {
	for _, raw := range []string{"https://127.0.0.1:1234", "http://localhost:1234", "http://127.0.0.1", "http://u:p@127.0.0.1:1", "http://127.0.0.1:1234/path", "http://127.0.0.1:1234?q=1", "http://127.0.0.1:1234#fragment"} {
		_, err := runtimeOrigin(raw)
		require.Error(t, err, raw)
	}
	for _, raw := range []string{"http://127.0.0.1:1234", "http://[::1]:1234"} {
		got, err := runtimeOrigin(raw)
		require.NoError(t, err)
		require.Equal(t, raw, got)
	}
}

func TestProtocolRejectsMalformedAndOversizedRequests(t *testing.T) {
	s := testService(t)
	for _, input := range []string{`{}`, `{"protocol":2,"operation":"inspect"}`, `{"protocol":1,"operation":"unknown"}`, `{"protocol":1,"operation":"inspect","surprise":true}`, `{} {}`, strings.Repeat("x", MaxRequestBytes+1)} {
		var output bytes.Buffer
		require.Error(t, Serve(context.Background(), s, strings.NewReader(input), &output))
		var response Response
		require.NoError(t, json.Unmarshal(output.Bytes(), &response))
		require.Equal(t, Protocol, response.Protocol)
		require.Equal(t, "invalid_request", response.Error.Code)
	}
}

func TestRuntimeFailureAndCancellationRemainErrors(t *testing.T) {
	s := testService(t)
	folder := config(t, repoconfig.LocalRhizomeConfig{})
	target := workingScript(t, filepath.Join(t.TempDir(), "rzm"))
	s.ensure = func(ctx context.Context, _ appruntime.EnsureOptions) (appruntime.EnsureResult, error) {
		return appruntime.EnsureResult{}, context.Canceled
	}
	_, err := s.Open(context.Background(), Request{Folder: folder, GlobalExecutable: target})
	code(t, err, "runtime_error")
	require.ErrorContains(t, err, "canceled")
	s.ensure = func(context.Context, appruntime.EnsureOptions) (appruntime.EnsureResult, error) {
		return appruntime.EnsureResult{}, appruntime.ErrAttachedMismatch
	}
	_, err = s.Open(context.Background(), Request{Folder: folder, GlobalExecutable: target})
	code(t, err, "runtime_error")
	require.ErrorContains(t, err, "attached vault runtime runs a different build")
}

func TestGlobalStatusUsesNeutralCwd(t *testing.T) {
	s := testService(t)
	target := script(t, filepath.Join(t.TempDir(), "rzm"), `[ ! -f .rhizome/config.yml ] || exit 4
echo 'rzm version v1.2.3'`)
	status, err := s.GlobalStatus(context.Background(), target)
	require.NoError(t, err)
	require.Equal(t, target, status.Path)
	require.Equal(t, "v1.2.3", status.Version)
	require.Equal(t, "release", status.Channel)
	require.Equal(t, appruntime.BuildID("v1.2.3", target), status.BuildID)
	require.False(t, status.Bundled)
}

func TestInspectSelectsTheDevAppFromTheInvocationEnvironment(t *testing.T) {
	s := testService(t)
	devApp := workingScript(t, filepath.Join(t.TempDir(), "rzm"))
	s.env.LookupEnv = func(key string) (string, bool) {
		if key == repoexec.DevAppEnv {
			return devApp, true
		}
		return "", false
	}
	for _, tc := range []struct {
		pin   string
		trust bool
	}{{"", false}, {"v1.0.0", false}} {
		folder := config(t, repoconfig.LocalRhizomeConfig{Version: tc.pin})
		require.NoError(t, os.WriteFile(filepath.Join(folder, "go.mod"), []byte("module github.com/atomicobject/rhizome\n"), 0o644))

		info, err := s.Inspect(folder)
		require.NoError(t, err)
		require.Equal(t, "development", info.Authority)
		require.Equal(t, devApp, info.Executable)
		require.Equal(t, tc.trust, info.TrustRequired, "the app-owned Dev build needs no trust, even beside a pin; pin %q", tc.pin)
	}
}

// Desktop runs only serve, scope, and seeding with the Dev app's rzm, none of
// which act on the pin, so a pinned source checkout opens without trust.
func TestOpenRunsTheDevAppInAPinnedCheckoutWithoutTrust(t *testing.T) {
	s := testService(t)
	devApp := workingScript(t, filepath.Join(t.TempDir(), "dev-app-rzm"))
	s.env.LookupEnv = func(key string) (string, bool) { return devApp, key == repoexec.DevAppEnv }
	folder := config(t, repoconfig.LocalRhizomeConfig{Version: "v0.48.0"})
	require.NoError(t, os.WriteFile(filepath.Join(folder, "go.mod"), []byte("module github.com/atomicobject/rhizome\n"), 0o600))
	s.ensure = func(_ context.Context, opts appruntime.EnsureOptions) (appruntime.EnsureResult, error) {
		require.Equal(t, devApp, opts.Executable)
		return appruntime.EnsureResult{Spawned: true, Client: &appruntime.Client{Manifest: appruntime.InstanceManifest{HTTPURL: "http://127.0.0.1:4567"}}, Health: appruntime.Health{VaultPath: folder, PID: 123, Mode: appruntime.ModeHeadless, BuildID: opts.BuildID}}, nil
	}
	_, err := s.Open(context.Background(), Request{Folder: folder})
	require.NoError(t, err)
}

func TestOpenReportsTheRuntimeBuildWhenTheChosenExecutableIsAShim(t *testing.T) {
	s := testService(t)
	folder := config(t, repoconfig.LocalRhizomeConfig{})
	chosen := workingScript(t, filepath.Join(t.TempDir(), "rzm"))
	s.ensure = func(_ context.Context, opts appruntime.EnsureOptions) (appruntime.EnsureResult, error) {
		require.Equal(t, chosen, opts.Executable)
		require.Empty(t, opts.BuildID)
		return appruntime.EnsureResult{
			Spawned: true,
			Client:  &appruntime.Client{Manifest: appruntime.InstanceManifest{HTTPURL: "http://127.0.0.1:4567", Executable: "/tools/real-rzm"}},
			Health:  appruntime.Health{VaultPath: folder, PID: 123, Mode: appruntime.ModeHeadless, BuildID: "the-real-binary"},
		}, nil
	}
	opened, err := s.Open(context.Background(), Request{Folder: folder, Executable: chosen, GlobalExecutable: chosen})
	require.NoError(t, err)
	wire, err := json.Marshal(opened)
	require.NoError(t, err)
	require.Contains(t, string(wire), `"buildId":"the-real-binary"`)
	require.Contains(t, string(wire), `"executable":"/tools/real-rzm"`)
}

func TestOpenRejectsMismatchedCustomBuildReturnedByEnsure(t *testing.T) {
	s := testService(t)
	folder := config(t, repoconfig.LocalRhizomeConfig{})
	chosen := workingScript(t, filepath.Join(t.TempDir(), "rzm"))
	s.ensure = func(_ context.Context, opts appruntime.EnsureOptions) (appruntime.EnsureResult, error) {
		require.Empty(t, opts.BuildID)
		require.Equal(t, appruntime.BuildID("v1.2.3", chosen), opts.SameExecutableBuildID)
		return appruntime.EnsureResult{
			Client: &appruntime.Client{Manifest: appruntime.InstanceManifest{HTTPURL: "http://127.0.0.1:4567", Executable: chosen}},
			Health: appruntime.Health{VaultPath: folder, PID: 123, Mode: appruntime.ModeHeadless, BuildID: "old-build"},
		}, nil
	}
	_, err := s.Open(t.Context(), Request{Folder: folder, Executable: chosen})
	require.ErrorContains(t, err, "does not match the selected executable")
}
