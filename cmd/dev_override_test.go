package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	initactions "github.com/atomicobject/rhizome/pkg/app/cli/init"
	"github.com/atomicobject/rhizome/pkg/app/repoexec"
	appupdate "github.com/atomicobject/rhizome/pkg/app/update"
	"github.com/atomicobject/rhizome/pkg/repositorytrust"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/atomicobject/rhizome/pkg/vault/version"
	"github.com/stretchr/testify/require"
)

func TestVersionCommand_JSONAndLegacyFlag(t *testing.T) {
	prevChannel, prevCommit, prevDirty, prevBranch := version.Channel, version.Commit, version.Dirty, version.Branch
	version.Channel = "dev"
	version.Commit = "deadbeef"
	version.Dirty = "true"
	version.Branch = "feat/dev-pinning"
	t.Cleanup(func() {
		version.Channel, version.Commit, version.Dirty, version.Branch = prevChannel, prevCommit, prevDirty, prevBranch
	})

	env := testkit.Env(t)

	// Legacy --version stays strictly "rzm version vX.Y.Z" (install-rzm.sh reads last token).
	legacyCmd := newRootCommand(commandEnv{Config: env})
	legacyOut, _, err := runCommandInvocation(t, legacyCmd, context.Background(), []string{"--version"}, true)
	require.NoError(t, err)
	require.Equal(t, "rzm version "+version.Current().Version+"\n", legacyOut)

	// Structured JSON version output exposes channel, commit, dirty, branch, and buildId.
	jsonCmd := newRootCommand(commandEnv{Config: env})
	jsonOut, _, err := runCommandInvocation(t, jsonCmd, context.Background(), []string{"version", "--json"}, true)
	require.NoError(t, err)
	var id version.BuildIdentity
	require.NoError(t, json.Unmarshal([]byte(jsonOut), &id))
	require.Equal(t, version.Current().Version, id.Version)
	require.Equal(t, "dev", id.Channel)
	require.Equal(t, "deadbeef", id.Commit)
	require.True(t, id.Dirty)
	require.Equal(t, "feat/dev-pinning", id.Branch)
	require.NotEmpty(t, id.BuildID)

	// Plain `rzm version` shows the human-readable dev identity.
	plainCmd := newRootCommand(commandEnv{Config: env})
	plainOut, _, err := runCommandInvocation(t, plainCmd, context.Background(), []string{"version"}, true)
	require.NoError(t, err)
	require.Contains(t, plainOut, "dev")
	require.Contains(t, plainOut, "deadbeef")
}

func TestUseCommand_DevExecutableListAndDefault(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell-script executable fixture is Unix-only")
	}

	store := repoexec.OverrideStore{Dir: filepath.Join(t.TempDir(), "local-overrides")}
	restore := repoexec.SetOverrideStoreForTesting(store)
	t.Cleanup(restore)

	repo := t.TempDir()
	repo, err := filepath.EvalSymlinks(repo)
	require.NoError(t, err)
	require.NoError(t, repoconfig.SaveLocalConfig(repo, repoconfig.LocalConfig{
		Rhizome: repoconfig.LocalRhizomeConfig{Version: "v0.56.0"},
	}))
	configBefore, err := os.ReadFile(filepath.Join(repo, ".rhizome", "config.yml"))
	require.NoError(t, err)

	fakeDev := filepath.Join(t.TempDir(), "Rhizome Dev.app", "Contents", "MacOS", "rzm")
	require.NoError(t, os.MkdirAll(filepath.Dir(fakeDev), 0o755))
	require.NoError(t, os.WriteFile(fakeDev, []byte(`#!/bin/sh
if [ "$1" = "version" ] && [ "$2" = "--json" ]; then
  echo '{"version":"v0.56.0","channel":"dev","commit":"abc1234","dirty":false,"branch":"feat/test","buildId":"dev-build-1"}'
  exit 0
fi
echo "rzm version v0.56.0"
`), 0o755))

	fakeCustom := filepath.Join(t.TempDir(), "custom-rzm")
	require.NoError(t, os.WriteFile(fakeCustom, []byte("#!/bin/sh\necho 'rzm version v0.57.0'\n"), 0o755))

	env := testkit.Env(t)
	env.WorkingDir = repo
	baseLookup := env.LookupEnv
	env.LookupEnv = func(key string) (string, bool) {
		if key == "RZM_DEV_APP_RZM" {
			return fakeDev, true
		}
		if baseLookup != nil {
			return baseLookup(key)
		}
		return "", false
	}

	// 1. `rzm use dev` creates a local override without modifying .rhizome/config.yml.
	app := newRootCommand(commandEnv{Config: env})
	out, _, err := runCommandInvocation(t, app, context.Background(), []string{"use", "dev"}, true)
	require.NoError(t, err)
	require.Contains(t, out, "Using Rhizome Dev")
	require.Contains(t, out, ".rhizome/config.yml is unchanged")

	configAfter, err := os.ReadFile(filepath.Join(repo, ".rhizome", "config.yml"))
	require.NoError(t, err)
	require.Equal(t, string(configBefore), string(configAfter))

	// 2. `rzm use` reports local-override authority, repo pin, and dev build identity.
	statusCmd := newRootCommand(commandEnv{Config: env})
	statusOut, _, err := runCommandInvocation(t, statusCmd, context.Background(), []string{"use"}, true)
	require.NoError(t, err)
	require.Contains(t, statusOut, "Authority:    local-override")
	require.Contains(t, statusOut, "Repo config:  managed (pinned v0.56.0)")
	require.Contains(t, statusOut, "dev")
	require.Contains(t, statusOut, "abc1234")

	// 3. `rzm use --list` lists the active override.
	listCmd := newRootCommand(commandEnv{Config: env})
	listOut, _, err := runCommandInvocation(t, listCmd, context.Background(), []string{"use", "--list"}, true)
	require.NoError(t, err)
	require.Contains(t, listOut, repo)
	require.Contains(t, listOut, repoexec.OverrideModeDevApp)

	// 4. `rzm use <executable>` switches to explicit executable mode.
	customCmd := newRootCommand(commandEnv{Config: env})
	customOut, _, err := runCommandInvocation(t, customCmd, context.Background(), []string{"use", fakeCustom}, true)
	require.NoError(t, err)
	require.Contains(t, customOut, fakeCustom)

	// 5. Simulate dev-written generated-files.yml and revert with `rzm use default`.
	require.NoError(t, os.WriteFile(filepath.Join(repo, ".rhizome", "generated-files.yml"), []byte(
		"version: 1\nwrittenBy:\n  version: v0.56.0\n  channel: dev\n  commit: abc1234\nwritten: {}\n",
	), 0o644))
	resetCmd := newRootCommand(commandEnv{Config: env})
	resetOut, _, err := runCommandInvocation(t, resetCmd, context.Background(), []string{"use", "default"}, true)
	require.NoError(t, err)
	require.Contains(t, resetOut, "Cleared local Rhizome override")
	require.Contains(t, resetOut, "dev build")

	// 6. List is now empty.
	listAfterCmd := newRootCommand(commandEnv{Config: env})
	listAfterOut, _, err := runCommandInvocation(t, listAfterCmd, context.Background(), []string{"use", "--list"}, true)
	require.NoError(t, err)
	require.Contains(t, listAfterOut, "No local Rhizome executable overrides")
}

func TestHookDelegateOutcome_LocalOverrideAndMissing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell-script executable fixture is Unix-only")
	}

	store := repoexec.OverrideStore{Dir: filepath.Join(t.TempDir(), "local-overrides")}
	restore := repoexec.SetOverrideStoreForTesting(store)
	t.Cleanup(restore)

	repo := t.TempDir()
	repo, err := filepath.EvalSymlinks(repo)
	require.NoError(t, err)
	require.NoError(t, repoconfig.SaveLocalConfig(repo, repoconfig.LocalConfig{
		Rhizome: repoconfig.LocalRhizomeConfig{Version: "v0.56.0"},
	}))
	// Put a pinned repo binary in place to prove missing override never falls back to it.
	pinnedBin := writeRepoBinary(t, repo)
	writeVersionMarkerFile(t, pinnedBin, "v0.56.0")

	customExe := filepath.Join(t.TempDir(), "dev-rzm")
	require.NoError(t, os.WriteFile(customExe, []byte("#!/bin/sh\necho ok\n"), 0o755))

	_, err = store.Set(repo, repoexec.LocalOverride{
		Mode:       repoexec.OverrideModeExecutable,
		Executable: customExe,
	})
	require.NoError(t, err)

	// Present override delegates directly to customExe for a trusted checkout.
	trustStore := repositorytrust.Store{Dir: filepath.Join(t.TempDir(), "trust")}
	_, err = trustStore.Trust(repo)
	require.NoError(t, err)
	exe := filepath.Join(t.TempDir(), "global-rzm")
	target := hookDelegateTarget(repo, exe, trustStore)
	requireSameExecutablePath(t, customExe, target)

	// Missing override skips cleanly with diagnostic instead of falling back to pinnedBin.
	require.NoError(t, os.Remove(customExe))
	target, skip, reason := hookDelegateOutcome(repo)
	require.True(t, skip)
	require.Empty(t, target)
	require.Contains(t, reason, "missing")
}

func TestUpdateCommand_SkipsRefreshUnderLocalOverrideAndBlocksDowngrade(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell-script executable fixture is Unix-only")
	}

	store := repoexec.OverrideStore{Dir: filepath.Join(t.TempDir(), "local-overrides")}
	restore := repoexec.SetOverrideStoreForTesting(store)
	t.Cleanup(restore)

	t.Run("skips release-file refresh when local-override is active", func(t *testing.T) {
		repo := t.TempDir()
		repo, err := filepath.EvalSymlinks(repo)
		require.NoError(t, err)
		require.NoError(t, repoconfig.SaveLocalConfig(repo, repoconfig.LocalConfig{
			Rhizome: repoconfig.LocalRhizomeConfig{Version: "v0.56.0"},
		}))
		devExe := filepath.Join(t.TempDir(), "dev-rzm")
		require.NoError(t, os.WriteFile(devExe, []byte("#!/bin/sh\necho 'rzm version v0.56.0'\n"), 0o755))
		_, err = store.Set(repo, repoexec.LocalOverride{
			Mode:       repoexec.OverrideModeExecutable,
			Executable: devExe,
		})
		require.NoError(t, err)

		prevRun, prevInit := runUpdate, runUpdateInit
		t.Cleanup(func() { runUpdate, runUpdateInit = prevRun, prevInit })
		runUpdate = func(context.Context, appupdate.Options) (appupdate.Result, error) {
			return appupdate.Result{Targets: []appupdate.TargetResult{
				{Role: appupdate.UpdateTargetRepo, Path: filepath.Join(repo, ".rhizome", "bin", repoexec.PlatformDir(), "rzm"), Version: "v0.56.0", PinWritten: true},
			}}, nil
		}
		initCalls := 0
		runUpdateInit = func(*exec.Cmd) error {
			initCalls++
			return nil
		}

		env := testkit.Env(t)
		env.WorkingDir = repo
		app := newRootCommand(commandEnv{Config: env})
		out, _, err := runCommandInvocation(t, app, context.Background(), []string{"update"}, true)
		require.NoError(t, err)
		require.Equal(t, 0, initCalls, "update must not run release init while local-override is active")
		require.Contains(t, out, "local Rhizome override")
	})

	t.Run("blocks downgrade before launching older release init binary", func(t *testing.T) {
		repo := t.TempDir()
		repo, err := filepath.EvalSymlinks(repo)
		require.NoError(t, err)
		require.NoError(t, repoconfig.SaveLocalConfig(repo, repoconfig.LocalConfig{
			Rhizome: repoconfig.LocalRhizomeConfig{Version: "v0.55.0"},
		}))
		// Mark generated-files.yml as written by dev(v0.56.0).
		require.NoError(t, os.WriteFile(filepath.Join(repo, ".rhizome", "generated-files.yml"), []byte(
			"version: 1\nwrittenBy:\n  version: v0.56.0\n  channel: dev\n  commit: abc1234\nwritten: {}\n",
		), 0o644))

		// Fake older v0.56.0 release binary (no `version --json`, only `--version`).
		oldReleaseBin := filepath.Join(t.TempDir(), "old-v0.56.0-rzm")
		require.NoError(t, os.WriteFile(oldReleaseBin, []byte(`#!/bin/sh
if [ "$1" = "--version" ]; then
  echo "rzm version v0.56.0"
  exit 0
fi
exit 1
`), 0o755))

		prevRun, prevInit := runUpdate, runUpdateInit
		t.Cleanup(func() { runUpdate, runUpdateInit = prevRun, prevInit })
		runUpdate = func(context.Context, appupdate.Options) (appupdate.Result, error) {
			return appupdate.Result{Targets: []appupdate.TargetResult{
				{Role: appupdate.UpdateTargetRepo, Path: oldReleaseBin, Version: "v0.56.0", PinWritten: true, BinaryUpdated: true},
			}}, nil
		}
		initCalls := 0
		runUpdateInit = func(*exec.Cmd) error {
			initCalls++
			return nil
		}

		env := testkit.Env(t)
		env.WorkingDir = repo
		var stdout, stderr bytes.Buffer
		app := newRootCommand(commandEnv{Config: env})
		app.SetOut(&stdout)
		app.SetErr(&stderr)
		app.SetArgs([]string{"update"})
		err = app.Execute()
		require.Error(t, err)
		require.ErrorIs(t, err, initactions.ErrDowngradeBlocked)
		require.Equal(t, 0, initCalls, "older release binary must never be launched when downgrade is blocked")
		require.True(t, strings.Contains(err.Error(), "v0.56.0"))
	})
}

func TestUseCommand_StatusDoesNotProbeUntrustedRepoBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell-script executable fixture is Unix-only")
	}

	store := repoexec.OverrideStore{Dir: filepath.Join(t.TempDir(), "local-overrides")}
	restore := repoexec.SetOverrideStoreForTesting(store)
	t.Cleanup(restore)

	repo := t.TempDir()
	repo, err := filepath.EvalSymlinks(repo)
	require.NoError(t, err)
	require.NoError(t, repoconfig.SaveLocalConfig(repo, repoconfig.LocalConfig{
		Rhizome: repoconfig.LocalRhizomeConfig{Version: "v0.56.0"},
	}))
	sentinel := filepath.Join(t.TempDir(), "untrusted-probed")
	target := filepath.Join(repo, ".rhizome", "bin", repoexec.PlatformDir(), repoexec.ExecutableName())
	require.NoError(t, os.MkdirAll(filepath.Dir(target), 0o755))
	require.NoError(t, os.WriteFile(target, []byte("#!/bin/sh\ntouch \""+sentinel+"\"\necho 'rzm version v0.56.0'\n"), 0o755))

	env := testkit.Env(t)
	env.WorkingDir = repo
	app := newRootCommand(commandEnv{Config: env})
	out, _, err := runCommandInvocation(t, app, context.Background(), []string{"use"}, true)
	require.NoError(t, err)
	require.Contains(t, out, "Authority:    managed")
	require.Contains(t, out, "not trusted")
	require.NoFileExists(t, sentinel, "rzm use status must never probe an untrusted repository-selected executable")
}

func TestRepoDelegate_BlocksLegacyInitDowngradeAfterUseDefault(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell-script executable fixture is Unix-only")
	}

	store := repoexec.OverrideStore{Dir: filepath.Join(t.TempDir(), "local-overrides")}
	restore := repoexec.SetOverrideStoreForTesting(store)
	t.Cleanup(restore)

	repo := t.TempDir()
	repo, err := filepath.EvalSymlinks(repo)
	require.NoError(t, err)
	require.NoError(t, repoconfig.SaveLocalConfig(repo, repoconfig.LocalConfig{
		Rhizome: repoconfig.LocalRhizomeConfig{Version: "v0.56.0"},
	}))
	require.NoError(t, os.WriteFile(filepath.Join(repo, ".rhizome", "generated-files.yml"), []byte(
		"version: 1\nwrittenBy:\n  version: v0.56.0\n  channel: dev\n  commit: abc1234\nwritten: {}\n",
	), 0o644))

	// Legacy v0.56.0 release binary (ignores writtenBy; only supports --version).
	pinnedBin := filepath.Join(repo, ".rhizome", "bin", repoexec.PlatformDir(), repoexec.ExecutableName())
	require.NoError(t, os.MkdirAll(filepath.Dir(pinnedBin), 0o755))
	require.NoError(t, os.WriteFile(pinnedBin, []byte("#!/bin/sh\necho 'rzm version v0.56.0'\n"), 0o755))
	writeVersionMarkerFile(t, pinnedBin, "v0.56.0")

	trustStore := repositorytrust.Store{Dir: filepath.Join(t.TempDir(), "trust")}
	_, err = trustStore.Trust(repo)
	require.NoError(t, err)
	exe := filepath.Join(t.TempDir(), "global-rzm")

	// Normal `rzm init` delegation is blocked before launching legacy v0.56.0.
	decision := repoDelegateDecisionForTrust([]string{"init"}, repo, exe, trustStore, nil)
	require.ErrorIs(t, decision.Err, initactions.ErrDowngradeBlocked)
	require.False(t, decision.Delegate)

	// Read-only `--check` and explicit `--allow-downgrade` still delegate normally.
	checkDecision := repoDelegateDecisionForTrust([]string{"init", "--check"}, repo, exe, trustStore, nil)
	require.NoError(t, checkDecision.Err)
	require.True(t, checkDecision.Delegate)

	allowDecision := repoDelegateDecisionForTrust([]string{"init", "--allow-downgrade"}, repo, exe, trustStore, nil)
	require.NoError(t, allowDecision.Err)
	require.True(t, allowDecision.Delegate)

	// Bootstrap (when repo-local v0.56.0 is missing) is also blocked before downloading.
	require.NoError(t, os.Remove(pinnedBin))
	bootstrapDecision := repoDelegateDecisionForTrust([]string{"init"}, repo, exe, trustStore, nil)
	require.ErrorIs(t, bootstrapDecision.Err, initactions.ErrDowngradeBlocked)
	require.False(t, bootstrapDecision.Bootstrap)

	// `rzm init --path <dest>` checks provenance on <dest>, not just the current checkout.
	cleanRepo := t.TempDir()
	cleanRepo, err = filepath.EvalSymlinks(cleanRepo)
	require.NoError(t, err)
	require.NoError(t, repoconfig.SaveLocalConfig(cleanRepo, repoconfig.LocalConfig{
		Rhizome: repoconfig.LocalRhizomeConfig{Version: "v0.56.0"},
	}))
	_, err = trustStore.Trust(cleanRepo)
	require.NoError(t, err)
	pathDecision := repoDelegateDecisionForTrust([]string{"init", "--path", repo}, cleanRepo, exe, trustStore, nil)
	require.ErrorIs(t, pathDecision.Err, initactions.ErrDowngradeBlocked)
	require.False(t, pathDecision.Bootstrap)
	require.False(t, pathDecision.Delegate)

	// `--path` pointing to a subdirectory without project markers resolves to the Git root.
	require.NoError(t, os.MkdirAll(filepath.Join(repo, ".git"), 0o755))
	subdir := filepath.Join(repo, "docs", "nested")
	require.NoError(t, os.MkdirAll(subdir, 0o755))
	subDecision := repoDelegateDecisionForTrust([]string{"init", "--path", subdir}, cleanRepo, exe, trustStore, nil)
	require.ErrorIs(t, subDecision.Err, initactions.ErrDowngradeBlocked)
	require.False(t, subDecision.Bootstrap)
	require.False(t, subDecision.Delegate)

	// Repeated `--path` uses the last value, and `--check=false` re-enables apply guard (matching pflag).
	repeatedDecision := repoDelegateDecisionForTrust([]string{"init", "--check", "--check=false", "--path", cleanRepo, "--path", repo}, cleanRepo, exe, trustStore, nil)
	require.ErrorIs(t, repeatedDecision.Err, initactions.ErrDowngradeBlocked)
	require.False(t, repeatedDecision.Bootstrap)
	require.False(t, repeatedDecision.Delegate)

	// No-trust local override handoff pointing to an older release binary is ALSO blocked from downgrading dev-written files.
	oldBin := filepath.Join(t.TempDir(), "old-release-rzm")
	require.NoError(t, os.WriteFile(oldBin, []byte("#!/bin/sh\necho 'rzm version v0.56.0'\n"), 0o755))
	unpinnedDevRepo := t.TempDir()
	unpinnedDevRepo, err = filepath.EvalSymlinks(unpinnedDevRepo)
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Join(unpinnedDevRepo, ".rhizome"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(unpinnedDevRepo, ".rhizome", "generated-files.yml"), []byte(
		"version: 1\nwrittenBy:\n  version: v0.56.0\n  channel: dev\n  commit: abc1234\nwritten: {}\n",
	), 0o644))
	_, err = store.Set(unpinnedDevRepo, repoexec.LocalOverride{Mode: repoexec.OverrideModeExecutable, Executable: oldBin})
	require.NoError(t, err)
	noTrustDecision := repoDelegateDecisionForTrust([]string{"init"}, unpinnedDevRepo, exe, trustStore, nil)
	require.ErrorIs(t, noTrustDecision.Err, initactions.ErrDowngradeBlocked)
	require.False(t, noTrustDecision.Delegate)
}
