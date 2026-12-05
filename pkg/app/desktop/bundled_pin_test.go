package desktop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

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
	var openedExecutable, openedBuild string
	s.ensure = func(_ context.Context, opts appruntime.EnsureOptions) (appruntime.EnsureResult, error) {
		openedExecutable, openedBuild = opts.Executable, opts.BuildID
		return appruntime.EnsureResult{
			Spawned: true,
			Client:  &appruntime.Client{Manifest: appruntime.InstanceManifest{HTTPURL: "http://127.0.0.1:4567"}},
			Health:  appruntime.Health{VaultPath: folder, Version: "v1.2.3", BuildID: opts.BuildID, PID: 123, Mode: appruntime.ModeHeadless},
		}, nil
	}
	res, err := s.Open(context.Background(), Request{Folder: folder, GlobalExecutable: globalOverride})
	require.NoError(t, err)
	require.Equal(t, bundled, openedExecutable)
	require.Equal(t, appruntime.BuildID("v1.2.3", bundled), openedBuild)
	require.Equal(t, "v1.2.3", res.Version)

	_, err = s.Open(context.Background(), Request{Folder: folder, Executable: bundled})
	require.NoError(t, err)
	require.Equal(t, bundled, openedExecutable)
	require.Equal(t, appruntime.BuildID("v1.2.3", bundled), openedBuild, "selecting the app uses its exact build")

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
	require.Equal(t, chosen, openedExecutable)
	require.Empty(t, openedBuild, "explicit per-worktree choice may be a shim")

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
	var openedExecutable string
	s.ensure = func(_ context.Context, opts appruntime.EnsureOptions) (appruntime.EnsureResult, error) {
		openedExecutable = opts.Executable
		return appruntime.EnsureResult{
			Spawned: true,
			Client:  &appruntime.Client{Manifest: appruntime.InstanceManifest{HTTPURL: "http://127.0.0.1:4567"}},
			Health:  appruntime.Health{VaultPath: folder, Version: "v1.2.3", BuildID: opts.BuildID, PID: 123, Mode: appruntime.ModeHeadless},
		}, nil
	}
	_, err = s.Open(context.Background(), Request{Folder: folder})
	require.NoError(t, err)
	require.Equal(t, pinned, openedExecutable)
}

func TestExactBundledMatchPrefersCurrentRepoBinaryInReleaseAndNeverSubstitutesDev(t *testing.T) {
	t.Run("release", func(t *testing.T) {
		setTestVersion(t, "v1.2.3", "release")
		bundled := bundledAppScript(t, "Rhizome.app", "com.atomicobject.rhizome", "case \"$1\" in --version) echo 'rzm version v1.2.3';; serve) echo 'serve --headless';; *) exit 2;; esac")

		s := testService(t)
		folder := config(t, repoconfig.LocalRhizomeConfig{Version: "v1.2.3"})
		_, err := s.Trust(folder)
		require.NoError(t, err)

		var openedExecutable string
		s.ensure = func(_ context.Context, opts appruntime.EnsureOptions) (appruntime.EnsureResult, error) {
			openedExecutable = opts.Executable
			return appruntime.EnsureResult{
				Spawned: true,
				Client:  &appruntime.Client{Manifest: appruntime.InstanceManifest{HTTPURL: "http://127.0.0.1:4567"}},
				Health:  appruntime.Health{VaultPath: folder, Version: "v1.2.3", BuildID: opts.BuildID, PID: 123, Mode: appruntime.ModeHeadless},
			}, nil
		}

		// Without a repo-local binary, a release app uses its bundled matching binary without downloading.
		_, err = s.Open(context.Background(), Request{Folder: folder})
		require.NoError(t, err)
		require.Equal(t, bundled, openedExecutable)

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
		require.Equal(t, pinned, openedExecutable)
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
		var openedExecutable string
		s.ensure = func(_ context.Context, opts appruntime.EnsureOptions) (appruntime.EnsureResult, error) {
			openedExecutable = opts.Executable
			return appruntime.EnsureResult{
				Spawned: true,
				Client:  &appruntime.Client{Manifest: appruntime.InstanceManifest{HTTPURL: "http://127.0.0.1:4567"}},
				Health:  appruntime.Health{VaultPath: folder, Version: "v1.2.3", BuildID: opts.BuildID, PID: 123, Mode: appruntime.ModeHeadless},
			}, nil
		}

		// Without an explicit local override, Rhizome Dev installs/runs the pinned release.
		_, err = s.Open(context.Background(), Request{Folder: folder})
		require.NoError(t, err)
		require.Equal(t, 1, ensureCalled)
		require.Equal(t, pinned, openedExecutable)
	})
}
