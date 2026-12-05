package repoexec

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/atomicobject/rhizome/pkg/repositorytrust"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

func makeFakeMacApp(t *testing.T, name, bundleID string) (appRoot, exe string) {
	t.Helper()
	appRoot = filepath.Join(t.TempDir(), name)
	exe = writeExecutable(t, filepath.Join(appRoot, "Contents", "MacOS", ExecutableName()))
	plist := `<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>` + bundleID + `</string><key>CFBundleShortVersionString</key><string>0.56.0</string></dict></plist>`
	require.NoError(t, os.WriteFile(filepath.Join(appRoot, "Contents", "Info.plist"), []byte(plist), 0o644))
	return appRoot, exe
}

func TestLocalOverrideOutranksPinAndExternalAndFailsLoudlyWhenMissing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX app bundle layout")
	}
	store := OverrideStore{Dir: t.TempDir()}
	cleanup := SetOverrideStoreForTesting(store)
	defer cleanup()

	repo := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(repo, ".rhizome"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(repo, ".rhizome", "config.yml"), []byte("rhizome:\n  version: v0.56.0\n"), 0o644))

	devAppRoot, devExe := makeFakeMacApp(t, "Rhizome Dev.app", "com.atomicobject.rhizome.dev")
	globalExe := writeExecutable(t, filepath.Join(t.TempDir(), "global-rzm"))

	_, err := store.Set(repo, LocalOverride{Mode: OverrideModeDevApp, AppRoot: devAppRoot})
	require.NoError(t, err)

	plan, err := Select(repo, globalExe)
	require.NoError(t, err)
	require.Equal(t, "local-override", plan.Authority)
	require.Equal(t, "managed", plan.RepoAuthority)
	require.Equal(t, "v0.56.0", plan.PinnedVersion)
	require.True(t, plan.OverrideAppOwned)
	require.False(t, plan.OverrideMissing)
	require.True(t, SameExecutablePath(devExe, plan.Target))

	// Validated app-owned override requires no checkout trust and hands off via DevAppHandoff.
	_, required, err := TrustRequirement([]string{"search", "x"}, repo, globalExe)
	require.NoError(t, err)
	require.False(t, required)
	handoff := DevAppHandoff([]string{"search", "x"}, repo, globalExe)
	require.True(t, SameExecutablePath(devExe, handoff))

	// DecisionFor delegates to the Dev app without bootstrapping the release pin.
	dec := DecisionFor([]string{"search", "x"}, repo, globalExe)
	require.NoError(t, dec.Err)
	require.True(t, dec.Delegate)
	require.False(t, dec.Bootstrap)
	require.True(t, SameExecutablePath(devExe, dec.Target))

	// Already running on devExe does not re-delegate.
	selfDec := DecisionFor([]string{"search", "x"}, repo, devExe)
	require.NoError(t, selfDec.Err)
	require.False(t, selfDec.Delegate)
	require.False(t, selfDec.Bootstrap)

	// External binary manager is also overridden when the user explicitly opts in.
	require.NoError(t, os.WriteFile(filepath.Join(repo, ".rhizome", "config.yml"), []byte("rhizome:\n  binaryManager: external\n"), 0o644))
	extPlan, err := Select(repo, globalExe)
	require.NoError(t, err)
	require.Equal(t, "local-override", extPlan.Authority)
	require.Equal(t, "external", extPlan.RepoAuthority)
	require.True(t, SameExecutablePath(devExe, extPlan.Target))

	// Removing the Dev app causes an explicit OverrideMissingError instead of
	// silently falling back to the release pin.
	require.NoError(t, os.WriteFile(filepath.Join(repo, ".rhizome", "config.yml"), []byte("rhizome:\n  version: v0.56.0\n"), 0o644))
	require.NoError(t, os.RemoveAll(devAppRoot))

	missingPlan, err := Select(repo, globalExe)
	require.NoError(t, err)
	require.Equal(t, "local-override", missingPlan.Authority)
	require.True(t, missingPlan.OverrideMissing)

	ex := Resolve(missingPlan, Caller{Executable: globalExe})
	require.True(t, ex.MissingOverride)
	require.Error(t, ex.OverrideErr)

	_, _, trustErr := TrustRequirement([]string{"search", "x"}, repo, globalExe)
	var missingErr *OverrideMissingError
	require.True(t, errors.As(trustErr, &missingErr))

	// Control-plane `rzm use default` stays unblocked when the override is missing.
	_, requiredUse, err := TrustRequirement([]string{"use", "default"}, repo, globalExe)
	require.NoError(t, err)
	require.False(t, requiredUse)
	useDec := DecisionFor([]string{"use", "default"}, repo, globalExe)
	require.NoError(t, useDec.Err)
	require.False(t, useDec.Delegate)

	// Clearing the override restores the repository pin cleanly.
	_, removed, err := store.Clear(repo)
	require.NoError(t, err)
	require.True(t, removed)
	restored, err := Select(repo, globalExe)
	require.NoError(t, err)
	require.Equal(t, "managed", restored.Authority)
	require.Equal(t, "v0.56.0", restored.PinnedVersion)
}

func TestLocalOverrideCustomExecutableDoesNotInheritAcrossCheckouts(t *testing.T) {
	store := OverrideStore{Dir: t.TempDir()}
	cleanup := SetOverrideStoreForTesting(store)
	defer cleanup()

	wt1 := t.TempDir()
	wt2 := t.TempDir()
	custom := writeExecutable(t, filepath.Join(t.TempDir(), ExecutableName()))
	global := writeExecutable(t, filepath.Join(t.TempDir(), "global-"+ExecutableName()))

	_, err := store.Set(wt1, LocalOverride{Mode: OverrideModeExecutable, Executable: custom})
	require.NoError(t, err)

	p1, err := Select(wt1, global)
	require.NoError(t, err)
	require.Equal(t, "local-override", p1.Authority)
	require.True(t, SameExecutablePath(custom, p1.Target))

	p2, err := Select(wt2, global)
	require.NoError(t, err)
	require.Equal(t, "global", p2.Authority)
	require.Nil(t, p2.Override)

	// Unpinned custom executable hands off via DevAppHandoff when no checkout trust is required.
	_, req, err := TrustRequirement([]string{"search", "x"}, wt1, global)
	require.NoError(t, err)
	require.False(t, req)
	require.True(t, SameExecutablePath(custom, DevAppHandoff([]string{"search", "x"}, wt1, global)))
}

func TestLocalOverrideRetainsPinTrustForUpdateCommands(t *testing.T) {
	store := OverrideStore{Dir: t.TempDir()}
	cleanup := SetOverrideStoreForTesting(store)
	defer cleanup()

	repo := t.TempDir()
	require.NoError(t, repoconfig.SaveLocalConfig(repo, repoconfig.LocalConfig{
		Rhizome: repoconfig.LocalRhizomeConfig{Version: "v0.56.0"},
	}))
	devApp := filepath.Join(t.TempDir(), "Rhizome Dev.app", "Contents", "MacOS", ExecutableName())
	writeExecutable(t, devApp)
	t.Setenv("RZM_DEV_APP_RZM", devApp)
	globalExe := writeExecutable(t, filepath.Join(t.TempDir(), "global-"+ExecutableName()))

	_, err := store.Set(repo, LocalOverride{Mode: OverrideModeDevApp})
	require.NoError(t, err)

	// Normal commands do not require checkout trust for an app-owned override,
	// but `rzm update --pinned` acts on the repository pin and MUST still require trust.
	checkout, req, err := TrustRequirement([]string{"update", "--pinned"}, repo, globalExe)
	require.NoError(t, err)
	require.True(t, req, "rzm update --pinned must still require repository trust under a local override")
	require.NotEmpty(t, checkout)
}

func TestSelectWithEnvReturnsErrorForCorruptOverrideRecord(t *testing.T) {
	store := OverrideStore{Dir: t.TempDir()}
	cleanup := SetOverrideStoreForTesting(store)
	defer cleanup()

	repo := t.TempDir()
	require.NoError(t, repoconfig.SaveLocalConfig(repo, repoconfig.LocalConfig{
		Rhizome: repoconfig.LocalRhizomeConfig{Version: "v0.56.0"},
	}))
	canonical, err := repositorytrust.CanonicalCheckout(repo)
	require.NoError(t, err)
	// Write malformed JSON to the override record path.
	require.NoError(t, os.WriteFile(store.recordPath(canonical), []byte("{corrupt"), 0o600))

	globalExe := writeExecutable(t, filepath.Join(t.TempDir(), "global-"+ExecutableName()))
	_, err = Select(repo, globalExe)
	require.Error(t, err, "corrupt override record must fail loudly instead of silently falling back to the release pin")
}

func TestSetExecutableOverrideRejectsNonExecutableFileWithoutOverwritingExisting(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX execute bit check")
	}
	store := OverrideStore{Dir: t.TempDir()}
	cleanup := SetOverrideStoreForTesting(store)
	defer cleanup()

	repo := t.TempDir()
	good := writeExecutable(t, filepath.Join(t.TempDir(), "good-rzm"))
	bad := filepath.Join(t.TempDir(), "not-exec-rzm")
	require.NoError(t, os.WriteFile(bad, []byte("#!/bin/sh\necho hi\n"), 0o644))

	_, err := SetExecutableOverride(t.Context(), repo, repo, good, false)
	require.NoError(t, err)

	_, err = SetExecutableOverride(t.Context(), repo, repo, bad, false)
	require.ErrorContains(t, err, "not an executable")

	// Existing working override remains intact.
	saved, err := store.Get(repo)
	require.NoError(t, err)
	require.NotNil(t, saved)
	require.True(t, SameExecutablePath(good, saved.Executable))
}
