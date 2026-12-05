package desktop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	appruntime "github.com/atomicobject/rhizome/pkg/app/runtime"
	"github.com/stretchr/testify/require"
)

func TestBundledGlobalExecutableUsesInvokingBundleUnlessOverridden(t *testing.T) {
	setTestVersion(t, "v1.2.3", "dev")
	s := testService(t)
	original := desktopExecutable
	t.Cleanup(func() { desktopExecutable = original })
	bundle := filepath.Join(t.TempDir(), "Rhizome.app")
	target := workingScript(t, filepath.Join(bundle, "Contents", "MacOS", "rzm"))
	require.NoError(t, os.WriteFile(filepath.Join(bundle, "Contents", "Info.plist"), []byte(`<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>com.atomicobject.rhizome</string><key>CFBundleShortVersionString</key><string>1.2.3</string></dict></plist>`), 0o644))
	link := filepath.Join(t.TempDir(), "rzm")
	require.NoError(t, os.Symlink(target, link))
	desktopExecutable = func() (string, error) { return link, nil }
	chosen, err := s.globalExecutable("")
	require.NoError(t, err)
	resolved, err := filepath.EvalSymlinks(target)
	require.NoError(t, err)
	require.Equal(t, resolved, chosen)
	status, err := s.GlobalStatus(context.Background(), "")
	require.NoError(t, err)
	build := appruntime.BuildID("v1.2.3", resolved)
	require.Equal(t, resolved, status.Path)
	require.Equal(t, "v1.2.3", status.Version)
	require.Equal(t, "dev", status.Channel)
	require.True(t, status.IsDevApp)
	require.True(t, status.Bundled)
	require.Equal(t, resolved, status.BundledPath)
	require.Equal(t, "v1.2.3", status.BundledVersion)
	require.Equal(t, build, status.BuildID)
	require.Equal(t, build, status.BundledBuildID)
	require.NotNil(t, status.Build)
	require.NotNil(t, status.BundledBuild)
	override := script(t, filepath.Join(t.TempDir(), "override-rzm"), "echo 'rzm version v2.0.0'")
	chosen, err = s.globalExecutable(override)
	require.NoError(t, err)
	require.Equal(t, override, chosen)
	status, err = s.GlobalStatus(context.Background(), override)
	require.NoError(t, err)
	require.False(t, status.Bundled)
	require.Equal(t, resolved, status.BundledPath)
	require.Equal(t, appruntime.BuildID("v2.0.0", override), status.BuildID)
	require.Equal(t, build, status.BundledBuildID)
	wire, err := json.Marshal(status)
	require.NoError(t, err)
	require.Contains(t, string(wire), `"buildId":"`+status.BuildID+`"`)
	require.Contains(t, string(wire), `"bundledBuildId":"`+build+`"`)
	require.Contains(t, string(wire), `"bundledVersion":"v1.2.3"`)
}

func TestLinuxGlobalExecutableIsTheRzmBesideTheDesktopApp(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the Windows desktop executable is rhizome-desktop.exe")
	}
	s := testService(t)
	original := desktopExecutable
	t.Cleanup(func() { desktopExecutable = original })
	dir := t.TempDir()
	own := workingScript(t, filepath.Join(dir, "rzm"))
	// A release on the search path must not displace the app's own rzm.
	workingScript(t, filepath.Join(s.env.HomeDir, ".local", "bin", "rzm"))
	desktopExecutable = func() (string, error) { return own, nil }

	chosen, err := s.globalExecutable("")
	require.NoError(t, err)
	require.NotEqual(t, own, chosen, "without the desktop executable beside it, rzm is not bundled")

	require.NoError(t, os.WriteFile(filepath.Join(dir, "rhizome-desktop"), []byte("app"), 0o755))
	chosen, err = s.globalExecutable("")
	require.NoError(t, err)
	resolved, err := filepath.EvalSymlinks(own)
	require.NoError(t, err)
	require.Equal(t, resolved, chosen)
	status, err := s.GlobalStatus(context.Background(), "")
	require.NoError(t, err)
	require.True(t, status.Bundled)
}
