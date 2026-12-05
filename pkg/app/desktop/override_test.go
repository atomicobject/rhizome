package desktop

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/atomicobject/rhizome/pkg/app/repoexec"
	appruntime "github.com/atomicobject/rhizome/pkg/app/runtime"
	appupdate "github.com/atomicobject/rhizome/pkg/app/update"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

func TestLocalOverrideDevAppRunsPinnedRepoWithoutMutatingConfigAndBlocksOldWriter(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell stub")
	}
	cleanup := repoexec.SetOverrideStoreForTesting(repoexec.OverrideStore{Dir: t.TempDir()})
	defer cleanup()

	setTestVersion(t, "v0.56.0", "dev")
	bundled := bundledAppScript(t, "Rhizome Dev.app", "com.atomicobject.rhizome.dev", `
case "$1" in
  --version) echo 'rzm version v0.56.0' ;;
  version) echo '{"version":"v0.56.0","channel":"dev","commit":"eeeb788e4"}' ;;
  serve) echo 'serve --headless' ;;
  init)
    if [ "$2" = "--help" ]; then echo 'repository settings once set up --search-key-stdin --plan-digest'; else echo '{"schema":1,"configured":true,"writes":{"summary":[],"files":[],"decisions":[]}}'; fi ;;
  *) exit 2 ;;
esac`)

	s := testService(t)
	s.ensurePinned = func(context.Context, appupdate.EnsureOptions) error {
		t.Fatal("overridden worktree must not download the pinned release")
		return nil
	}

	folder := config(t, repoconfig.LocalRhizomeConfig{Version: "v0.56.0"})
	// Dev app must suppress misleading release PinOffer on pinned repos.
	info, err := s.Inspect(folder)
	require.NoError(t, err)
	require.Equal(t, "managed", info.Authority)
	require.Nil(t, info.PinOffer, "dev app must not offer release pin advances")

	// Opt into Rhizome Dev via local-override-set.
	setRes, err := s.LocalOverrideSet(context.Background(), Request{
		Folder:   folder,
		Override: &LocalOverrideRequest{Mode: repoexec.OverrideModeDevApp},
	})
	require.NoError(t, err)
	require.Equal(t, "local-override", setRes.Folder.Authority)
	require.Equal(t, "managed", setRes.Folder.RepoAuthority)
	require.Equal(t, "v0.56.0", setRes.Folder.PinnedVersion)
	require.NotNil(t, setRes.Folder.Override)
	require.Equal(t, repoexec.OverrideModeDevApp, setRes.Folder.Override.Mode)
	require.True(t, repoexec.SameExecutablePath(bundled, setRes.Folder.Executable))

	// Open runs the bundled Dev app binary without requiring checkout trust or touching .rhizome/config.yml.
	var openedExe string
	s.ensure = func(_ context.Context, opts appruntime.EnsureOptions) (appruntime.EnsureResult, error) {
		openedExe = opts.Executable
		return appruntime.EnsureResult{
			Spawned: true,
			Client:  &appruntime.Client{Manifest: appruntime.InstanceManifest{HTTPURL: "http://127.0.0.1:4567", Executable: opts.Executable}},
			Health:  appruntime.Health{VaultPath: folder, Version: "v0.56.0", BuildID: opts.BuildID, PID: 123, Mode: appruntime.ModeHeadless},
		}, nil
	}
	_, err = s.Open(context.Background(), Request{Folder: folder})
	require.NoError(t, err)
	require.True(t, repoexec.SameExecutablePath(bundled, openedExe))

	// Simulate dev-written generated-files.yml, then clear the override back to v0.56.0.
	require.NoError(t, os.WriteFile(filepath.Join(folder, ".rhizome", "generated-files.yml"), []byte("version: 1\nwrittenBy:\n  version: v0.56.0\n  channel: dev\n  commit: eeeb788e4\nwritten:\n  AGENTS.md: deadbeef\n"), 0o644))

	clearRes, err := s.LocalOverrideSet(context.Background(), Request{
		Folder:   folder,
		Override: &LocalOverrideRequest{Mode: "default"},
	})
	require.NoError(t, err)
	require.Equal(t, "managed", clearRes.Folder.Authority)
	require.True(t, clearRes.DevFilesWritten)
	require.Contains(t, clearRes.RevertNotice, "dev build")

	// With an older v0.56.0 release binary installed in .rhizome/bin, the
	// caller-side downgrade guard in Settings refuses to launch it!
	pinned := filepath.Join(folder, ".rhizome", "bin", repoexec.PlatformDir(), repoexec.ExecutableName())
	script(t, pinned, `
case "$1" in
  --version) echo 'rzm version v0.56.0' ;;
  init)
    if [ "$2" = "--help" ]; then echo 'repository settings once set up'; else exit 99; fi ;;
  *) exit 1 ;;
esac`)
	require.NoError(t, appupdate.WriteVersionMarker(pinned, "v0.56.0"))
	s.ensurePinned = func(context.Context, appupdate.EnsureOptions) error { return nil }
	_, err = s.Trust(folder)
	require.NoError(t, err)

	_, err = s.Settings(context.Background(), Request{
		Operation: "settings-apply",
		Folder:    folder,
		Settings:  &SettingsChoices{},
	})
	code(t, err, "downgrade_blocked")

	// Config stayed pinned to v0.56.0 throughout.
	_, cfg, err := repoconfig.FindLocalConfigForDelegation(folder)
	require.NoError(t, err)
	require.Equal(t, "v0.56.0", cfg.Rhizome.Version)
}

func TestSettingsApplyRejectsStaleExpectedBuildID(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell stub")
	}
	cleanup := repoexec.SetOverrideStoreForTesting(repoexec.OverrideStore{Dir: t.TempDir()})
	defer cleanup()

	setTestVersion(t, "v0.56.0", "dev")
	bundledAppScript(t, "Rhizome Dev.app", "com.atomicobject.rhizome.dev", `
case "$1" in
  --version) echo 'rzm version v0.56.0' ;;
  init)
    if [ "$2" = "--help" ]; then echo 'repository settings once set up --plan-digest'; else echo '{"schema":1}'; fi ;;
  *) exit 2 ;;
esac`)

	s := testService(t)
	folder := config(t, repoconfig.LocalRhizomeConfig{})
	_, err := s.Settings(context.Background(), Request{
		Operation: "settings-apply",
		Folder:    folder,
		Settings:  &SettingsChoices{ExpectedBuildID: "0000000000000000"},
	})
	code(t, err, "plan_stale")
}

func TestLocalOverrideMigrateReportsOnlyConfirmedFolders(t *testing.T) {
	store := repoexec.OverrideStore{Dir: filepath.Join(t.TempDir(), "local-overrides")}
	cleanup := repoexec.SetOverrideStoreForTesting(store)
	defer cleanup()

	s := testService(t)
	validFolder := config(t, repoconfig.LocalRhizomeConfig{Version: "v0.56.0"})
	missingFolder := filepath.Join(t.TempDir(), "does-not-exist")
	customExe := filepath.Join(t.TempDir(), "custom-rzm")

	res, err := s.LocalOverrideMigrate([]LocalOverrideMigrateEntry{
		{Folder: validFolder, Executable: customExe},
		{Folder: missingFolder, Executable: customExe},
	})
	if err != nil {
		t.Fatalf("LocalOverrideMigrate: %v", err)
	}
	if len(res.Migrated) != 1 || res.Migrated[0] != validFolder {
		t.Fatalf("expected only %q migrated, got %v", validFolder, res.Migrated)
	}
}
