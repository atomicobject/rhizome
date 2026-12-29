package desktop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/pkg/app/appbundle"
	"github.com/atomicobject/rhizome/pkg/app/repoexec"
	appruntime "github.com/atomicobject/rhizome/pkg/app/runtime"
	appupdate "github.com/atomicobject/rhizome/pkg/app/update"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/atomicobject/rhizome/pkg/vault/version"
	"github.com/stretchr/testify/require"
)

func bundledAppScript(t *testing.T, appName, bundleID, scriptBody string) string {
	t.Helper()
	bundle := filepath.Join(t.TempDir(), appName)
	exe := script(t, filepath.Join(bundle, "Contents", "MacOS", repoexec.ExecutableName()), scriptBody)
	plist := fmt.Sprintf(
		`<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>%s</string><key>CFBundleShortVersionString</key><string>1.2.3</string></dict></plist>`,
		bundleID,
	)
	require.NoError(t, os.WriteFile(filepath.Join(bundle, "Contents", "Info.plist"), []byte(plist), 0o644))
	resolved, err := filepath.EvalSymlinks(exe)
	require.NoError(t, err)
	previous := desktopExecutable
	desktopExecutable = func() (string, error) { return exe, nil }
	t.Cleanup(func() { desktopExecutable = previous })
	return resolved
}

func setTestVersion(t *testing.T, v, channel string) {
	t.Helper()
	prevVersion, prevChannel := version.Version, version.Channel
	version.Version, version.Channel = v, channel
	t.Cleanup(func() {
		version.Version, version.Channel = prevVersion, prevChannel
	})
}

func recordRuntimeStart(s *Service, folder, version string) *appruntime.EnsureOptions {
	var opened appruntime.EnsureOptions
	s.ensure = func(_ context.Context, opts appruntime.EnsureOptions) (appruntime.EnsureResult, error) {
		opened = opts
		return appruntime.EnsureResult{
			Spawned: true,
			Client:  &appruntime.Client{Manifest: appruntime.InstanceManifest{HTTPURL: "http://127.0.0.1:4567"}},
			Health:  appruntime.Health{VaultPath: folder, Version: version, BuildID: opts.BuildID, PID: 123, Mode: appruntime.ModeHeadless},
		}, nil
	}
	return &opened
}

func TestOpenProtectsAnotherInstallationPublishedAfterTheIdentityCheck(t *testing.T) {
	setTestVersion(t, "v1.2.3", "release")
	selected := bundledAppScript(t, "Rhizome.app", appbundle.ReleaseIdentifier, `
case "$1" in
  --version) echo 'rzm version v1.2.3' ;;
  serve) echo 'serve --headless' ;;
  *) exit 2 ;;
esac`)
	dir := t.TempDir()
	owner := workingScript(t, filepath.Join(dir, repoexec.ExecutableName()))
	require.NoError(t, os.WriteFile(filepath.Join(dir, appbundle.DesktopExecutableName()), []byte("desktop"), 0o755))

	s := testService(t)
	folder := config(t, repoconfig.LocalRhizomeConfig{Version: "v1.2.3"})
	_, err := s.Trust(folder)
	require.NoError(t, err)
	s.ensure = func(ctx context.Context, opts appruntime.EnsureOptions) (appruntime.EnsureResult, error) {
		fakeRuntime(t, folder, appruntime.InstanceManifest{VaultPath: folder, Executable: owner}, appruntime.Health{
			VaultPath: folder, PID: os.Getpid(), RunID: "other-run", Mode: appruntime.ModeHeadless, BuildID: "other-build",
		}, 0)
		return appruntime.Ensure(ctx, opts)
	}
	_, err = s.Open(t.Context(), Request{Folder: folder, Executable: selected})
	code(t, err, "runtime_error")
	require.ErrorContains(t, err, "Restart Rhizome")
}

func TestExactBundledPinMatchUsesReleaseAppWithoutDownloadAcrossCallers(t *testing.T) {
	setTestVersion(t, "v1.2.3", "release")
	argsLog := filepath.Join(t.TempDir(), "invocations.log")
	bundled := bundledAppScript(t, "Rhizome.app", "com.atomicobject.rhizome", fmt.Sprintf(`
case "$1" in
  --version) echo 'rzm version v1.2.3' ;;
  serve) echo 'serve --headless' ;;
  new-worktree)
    if [ "$2" = "--help" ]; then echo 'new-worktree'; else printf 'seed %%s\n' "$2" >> '%s'; fi ;;
  init)
    if [ "$2" = "--help" ]; then echo 'repository settings once set up --search-key-stdin'; else printf 'init\n' >> '%s'; echo '{"schema":1}'; fi ;;
  index)
    if [ "$3" = "--help" ]; then echo '--remove-rule'; else printf 'scope\n' >> '%s'; echo '{"schema":1}'; fi ;;
  *) exit 2 ;;
esac`, argsLog, argsLog, argsLog))

	s := testService(t)
	s.ensurePinned = func(context.Context, appupdate.EnsureOptions) error {
		t.Fatal("exact bundled version match must not download a release")
		return nil
	}

	folder := config(t, repoconfig.LocalRhizomeConfig{Version: "v1.2.3"})
	// Trust still applies before running a managed worktree.
	_, err := s.Open(context.Background(), Request{Folder: folder})
	code(t, err, "trust_required")
	_, err = s.Trust(folder)
	require.NoError(t, err)

	// Open runs the bundled executable directly even when a global override exists.
	globalOverride := workingScript(t, filepath.Join(t.TempDir(), "global-override-rzm"))
	opened := recordRuntimeStart(s, folder, "v1.2.3")
	res, err := s.Open(context.Background(), Request{Folder: folder, GlobalExecutable: globalOverride})
	require.NoError(t, err)
	require.Equal(t, bundled, opened.Executable)
	require.Equal(t, appruntime.BuildID("v1.2.3", bundled), opened.BuildID)
	require.Equal(t, "v1.2.3", res.Version)
	require.Nil(t, opened.CheckBuildReplacement, "the pin authorizes replacement even when the app supplies it")

	_, err = s.Open(context.Background(), Request{Folder: folder, Executable: bundled})
	require.NoError(t, err)
	require.Equal(t, bundled, opened.Executable)
	require.Equal(t, appruntime.BuildID("v1.2.3", bundled), opened.BuildID, "selecting the app uses its exact build")

	// Scope and Settings also use the bundled executable without downloading.
	_, err = s.Scope(context.Background(), Request{Operation: "scope", Folder: folder, GlobalExecutable: globalOverride})
	require.NoError(t, err)
	_, err = s.Settings(context.Background(), Request{Operation: "settings-report", Folder: folder, GlobalExecutable: globalOverride})
	require.NoError(t, err)

	// Seed also uses the bundled executable without downloading.
	primary := config(t, repoconfig.LocalRhizomeConfig{Version: "v1.2.3"})
	require.NoError(t, os.WriteFile(filepath.Join(primary, ".rhizome", "db.sqlite"), []byte("db"), 0o600))
	seeded, err := s.Seed(context.Background(), Request{Folder: folder, Primary: primary, GlobalExecutable: globalOverride})
	require.NoError(t, err)
	require.True(t, seeded.Seeded)

	logged, err := os.ReadFile(argsLog)
	require.NoError(t, err)
	require.Contains(t, string(logged), "scope")
	require.Contains(t, string(logged), "init")
	require.Contains(t, string(logged), "seed "+primary)

	// Explicit per-worktree executable still takes precedence over exact bundled match.
	chosen := workingScript(t, filepath.Join(t.TempDir(), "chosen-rzm"))
	_, err = s.Open(context.Background(), Request{Folder: folder, Executable: chosen})
	require.NoError(t, err)
	require.Equal(t, chosen, opened.Executable)
	require.Empty(t, opened.BuildID, "explicit per-worktree choice may be a shim")

	// Shared pin stays untouched.
	_, cfg, err := repoconfig.FindLocalConfigForDelegation(folder)
	require.NoError(t, err)
	require.Equal(t, "v1.2.3", cfg.Rhizome.Version)
}

func TestBundledVersionMismatchUsesManagedPinAndDistinguishesErrors(t *testing.T) {
	setTestVersion(t, "v1.3.0", "dev")
	bundledAppScript(t, "Rhizome Dev.app", "com.atomicobject.rhizome.dev", "case \"$1\" in --version) echo 'rzm version v1.3.0';; serve) echo 'serve --headless';; *) exit 2;; esac")

	s := testService(t)
	folder := config(t, repoconfig.LocalRhizomeConfig{Version: "v1.2.3"})
	_, err := s.Trust(folder)
	require.NoError(t, err)

	// Confirmed unavailable release returns pinned_version_unavailable.
	s.ensurePinned = func(context.Context, appupdate.EnsureOptions) error {
		return fmt.Errorf("manifest stage failed: %w", appupdate.ErrReleaseNotFound)
	}
	_, err = s.Open(context.Background(), Request{Folder: folder})
	code(t, err, "pinned_version_unavailable")

	// Transient failure still returns install_error for normal retry.
	s.ensurePinned = func(context.Context, appupdate.EnsureOptions) error {
		return errors.New("connection refused")
	}
	_, err = s.Open(context.Background(), Request{Folder: folder})
	code(t, err, "install_error")

	// When the pinned release IS available, the normal managed-pin binary runs.
	pinned := filepath.Join(folder, ".rhizome", "bin", repoexec.PlatformDir(), repoexec.ExecutableName())
	s.ensurePinned = func(context.Context, appupdate.EnsureOptions) error {
		workingScript(t, pinned)
		return nil
	}
	opened := recordRuntimeStart(s, folder, "v1.2.3")
	_, err = s.Open(context.Background(), Request{Folder: folder})
	require.NoError(t, err)
	require.Equal(t, pinned, opened.Executable)
}

func TestExactBundledMatchPrefersCurrentRepoBinaryInReleaseAndNeverSubstitutesDev(t *testing.T) {
	t.Run("release", func(t *testing.T) {
		setTestVersion(t, "v1.2.3", "release")
		bundled := bundledAppScript(t, "Rhizome.app", "com.atomicobject.rhizome", "case \"$1\" in --version) echo 'rzm version v1.2.3';; serve) echo 'serve --headless';; *) exit 2;; esac")

		s := testService(t)
		folder := config(t, repoconfig.LocalRhizomeConfig{Version: "v1.2.3"})
		_, err := s.Trust(folder)
		require.NoError(t, err)

		opened := recordRuntimeStart(s, folder, "v1.2.3")

		// Without a repo-local binary, a release app uses its bundled matching binary without downloading.
		_, err = s.Open(context.Background(), Request{Folder: folder})
		require.NoError(t, err)
		require.Equal(t, bundled, opened.Executable)

		// Once a current repo-local binary exists, desktop keeps using it so it can attach to a terminal runtime.
		pinned := filepath.Join(folder, ".rhizome", "bin", repoexec.PlatformDir(), repoexec.ExecutableName())
		workingScript(t, pinned)
		require.NoError(t, appupdate.WriteVersionMarker(pinned, "v1.2.3"))
		ensureCalled := 0
		s.ensurePinned = func(context.Context, appupdate.EnsureOptions) error {
			ensureCalled++
			return nil
		}
		_, err = s.Open(context.Background(), Request{Folder: folder})
		require.NoError(t, err)
		require.Equal(t, pinned, opened.Executable)
		require.Equal(t, 1, ensureCalled)
	})

	t.Run("dev_never_substitutes_release_pin", func(t *testing.T) {
		setTestVersion(t, "v1.2.3", "dev")
		bundledAppScript(t, "Rhizome Dev.app", "com.atomicobject.rhizome.dev", "case \"$1\" in --version) echo 'rzm version v1.2.3';; serve) echo 'serve --headless';; *) exit 2;; esac")

		s := testService(t)
		folder := config(t, repoconfig.LocalRhizomeConfig{Version: "v1.2.3"})
		_, err := s.Trust(folder)
		require.NoError(t, err)

		pinned := filepath.Join(folder, ".rhizome", "bin", repoexec.PlatformDir(), repoexec.ExecutableName())
		ensureCalled := 0
		s.ensurePinned = func(context.Context, appupdate.EnsureOptions) error {
			ensureCalled++
			workingScript(t, pinned)
			require.NoError(t, appupdate.WriteVersionMarker(pinned, "v1.2.3"))
			return nil
		}
		opened := recordRuntimeStart(s, folder, "v1.2.3")

		// Without an explicit local override, Rhizome Dev installs/runs the pinned release.
		_, err = s.Open(context.Background(), Request{Folder: folder})
		require.NoError(t, err)
		require.Equal(t, 1, ensureCalled)
		require.Equal(t, pinned, opened.Executable)
	})
}
