//go:build integration

package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/app/desktop"
	appruntime "github.com/atomicobject/rhizome/pkg/app/runtime"
	"github.com/atomicobject/rhizome/pkg/vault/version"
	"github.com/stretchr/testify/require"
)

func TestDesktopOpenPreservesAnotherInstallationUntilRestart(t *testing.T) {
	first := copyIntoTestBundle(t, rzmBinary(t))
	second := copyIntoTestBundle(t, rzmBinary(t))
	vault := newRuntimeVault(t, "")
	owner := openTestDesktopRuntime(t, vault, first, "")
	require.Equal(t, first, owner.Executable)
	require.Equal(t, string(appruntime.ModeHeadless), owner.Mode)
	require.NotEmpty(t, owner.RunID)

	shared := openTestDesktopRuntime(t, vault, second, "")
	require.False(t, shared.Spawned)
	require.Equal(t, owner.RunID, shared.RunID, "installations with the same build can share")

	info, err := os.Stat(second)
	require.NoError(t, err)
	stamp := info.ModTime().Add(-time.Hour)
	require.NoError(t, os.Chtimes(second, stamp, stamp))
	want := appruntime.BuildID(owner.Version, second)
	require.NotEqual(t, owner.BuildID, want)

	stream, err := http.NewRequestWithContext(t.Context(), http.MethodGet, owner.URL+"/api/v1/events", nil)
	require.NoError(t, err)
	resp, err := http.DefaultClient.Do(stream)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.Contains(t, resp.Header.Get("Content-Type"), "text/event-stream")
	closed := make(chan struct{})
	go func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		close(closed)
	}()

	requireConflict := func(req desktop.Request) {
		t.Helper()
		req.Operation, req.Folder = "open", vault.root
		reply, err := runTestDesktopBridge(t, vault, second, req)
		require.Error(t, err, "ordinary Open must leave the other installation running")
		require.NotNil(t, reply.Error)
		require.Equal(t, "runtime_error", reply.Error.Code)
		require.Contains(t, reply.Error.Message, "Restart Rhizome")
		require.Contains(t, reply.Error.Message, "Try again")
		client, live, err := appruntime.LiveManifest(t.Context(), vault.root)
		require.NoError(t, err)
		require.Equal(t, owner.PID, live.PID)
		require.Equal(t, owner.RunID, live.RunID)
		require.Equal(t, first, client.Manifest.Executable)
		select {
		case <-closed:
			t.Fatal("Open disconnected the original UI event stream")
		default:
		}
	}

	requireConflict(desktop.Request{})
	requireConflict(desktop.Request{Executable: second})
	requireConflict(desktop.Request{GlobalExecutable: vault.binary})

	plist := filepath.Join(filepath.Dir(filepath.Dir(first)), "Info.plist")
	require.NoError(t, os.Remove(plist))
	requireConflict(desktop.Request{})

	reply, err := runTestDesktopBridge(t, vault, second, desktop.Request{
		Operation: "open", Folder: vault.root, Restart: true,
	})
	require.NoError(t, err, "%+v", reply.Error)
	var restarted desktop.OpenResult
	require.NoError(t, json.Unmarshal(reply.Result, &restarted))
	require.True(t, restarted.Spawned)
	require.NotEqual(t, owner.RunID, restarted.RunID)
	require.Equal(t, second, restarted.Executable)
	require.Equal(t, want, restarted.BuildID)
	require.Equal(t, restarted.RunID, openTestDesktopRuntime(t, vault, second, "").RunID)
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Restart did not disconnect the original UI event stream")
	}
}

func TestDesktopOpenEnforcesSameVersionBundledBuild(t *testing.T) {
	bundled := copyIntoTestBundle(t, rzmBinary(t))
	expected := appruntime.BuildID(version.Version, bundled)
	for _, mode := range []appruntime.Mode{appruntime.ModeHeadless, appruntime.ModeAttached} {
		t.Run(string(mode), func(t *testing.T) {
			vault := newRuntimeVault(t, "")
			args := []string{"serve"}
			if mode == appruntime.ModeHeadless {
				args = append(args, "--headless")
			}
			old := vault.start(t, args...)
			before := vault.requireLiveRuntime(t)
			require.Equal(t, old.pid, before.PID)
			require.Equal(t, mode, before.Mode)
			require.Equal(t, version.Version, before.Version)
			require.NotEqual(t, expected, before.BuildID)

			reply, err := runTestDesktopBridge(t, vault, bundled, desktop.Request{
				Operation: "open", Folder: vault.root, Executable: bundled,
			})
			if mode == appruntime.ModeAttached {
				require.Error(t, err, "opening a different build must refuse the attached runtime")
				require.NotNil(t, reply.Error)
				require.Equal(t, "runtime_error", reply.Error.Code)
				require.Contains(t, reply.Error.Message, "attached vault runtime")
				require.Contains(t, reply.Error.Message, itoa(old.pid))
				require.False(t, stopTestDesktopRuntime(t, vault, bundled, true, ""))
				require.Equal(t, old.pid, vault.requireLiveRuntime(t).PID)
				require.True(t, stopTestDesktopRuntime(t, vault, bundled, false, ""))
				requireCleanProcessExit(t, old)
				return
			}

			require.NoError(t, err, "%+v", reply.Error)
			var opened struct {
				URL        string `json:"url"`
				Version    string `json:"version"`
				BuildID    string `json:"buildId"`
				Executable string `json:"executable"`
				PID        int    `json:"pid"`
				Spawned    bool   `json:"spawned"`
			}
			require.NoError(t, json.Unmarshal(reply.Result, &opened))
			require.NotEqual(t, old.pid, opened.PID, "Desktop must replace the old PID even at the same version")
			require.True(t, opened.Spawned)
			require.Equal(t, before.Version, opened.Version)
			require.Equal(t, expected, opened.BuildID)
			require.Equal(t, bundled, opened.Executable)
			requireCleanProcessExit(t, old)

			client, health, err := appruntime.LiveManifest(t.Context(), vault.root)
			require.NoError(t, err)
			require.Equal(t, opened.PID, health.PID)
			require.Equal(t, opened.BuildID, health.BuildID)
			require.Equal(t, opened.URL, client.Manifest.HTTPURL)
			require.Equal(t, bundled, client.Manifest.Executable)
			require.True(t, stopTestDesktopRuntime(t, vault, bundled, true, health.RunID))
			requirePIDExits(t, opened.PID, 10*time.Second)
		})
	}
}

func TestDesktopOpenReplacesRebuiltCustomExecutable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("replacing a running executable and opening it through a symlink requires Unix")
	}
	vault := newRuntimeVault(t, "")
	bridge := vault.binary
	dir, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	target := filepath.Join(dir, "custom-rzm")
	copyTestExecutable(t, bridge, target)
	selected := filepath.Join(dir, "selected-rzm")
	require.NoError(t, os.Symlink(target, selected))
	vault.binary = target

	old := vault.start(t, "serve", "--headless")
	before := vault.requireLiveRuntime(t)
	require.Equal(t, old.pid, before.PID)
	require.Equal(t, appruntime.ModeHeadless, before.Mode)
	manifest, err := appruntime.ReadManifest(vault.root)
	require.NoError(t, err)
	require.Equal(t, target, manifest.Executable)

	original, err := os.Stat(target)
	require.NoError(t, err)
	rebuilt := filepath.Join(dir, "rebuilt-rzm")
	copyTestExecutable(t, bridge, rebuilt)
	stamp := original.ModTime().Add(time.Hour)
	require.NoError(t, os.Chtimes(rebuilt, stamp, stamp))
	require.NoError(t, os.Rename(rebuilt, target))
	expected := appruntime.BuildID(before.Version, target)
	require.NotEqual(t, before.BuildID, expected)

	opened := openTestDesktopRuntime(t, vault, bridge, selected)
	require.NotEqual(t, old.pid, opened.PID, "the rebuilt custom executable must replace the old runtime")
	require.True(t, opened.Spawned)
	require.Equal(t, before.Version, opened.Version)
	require.Equal(t, expected, opened.BuildID)
	requireCleanProcessExit(t, old)
	live := vault.requireLiveRuntime(t)
	require.Equal(t, opened.PID, live.PID)
	require.Equal(t, expected, live.BuildID)
}

func TestDesktopOpenReusesHeadlessRuntimeForCustomShim(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires a Unix shell shim")
	}
	vault := newRuntimeVault(t, "")
	old := vault.start(t, "serve", "--headless")
	before := vault.requireLiveRuntime(t)
	require.Equal(t, old.pid, before.PID)
	require.Equal(t, appruntime.ModeHeadless, before.Mode)

	dir := t.TempDir()
	require.NoError(t, os.Symlink(vault.binary, filepath.Join(dir, "rzm")))
	shim := filepath.Join(dir, "shim")
	require.NoError(t, os.WriteFile(shim, []byte(`#!/bin/sh
exec "${0%/*}/rzm" "$@"
`), 0o700))
	require.NotEqual(t, before.BuildID, appruntime.BuildID(before.Version, shim))

	opened := openTestDesktopRuntime(t, vault, vault.binary, shim)
	require.False(t, opened.Spawned)
	require.Equal(t, old.pid, opened.PID)
	require.Equal(t, before.BuildID, opened.BuildID)
	require.NotEqual(t, shim, opened.Executable)
}

func openTestDesktopRuntime(t *testing.T, vault *runtimeVault, bridge, selected string) desktop.OpenResult {
	t.Helper()
	reply, err := runTestDesktopBridge(t, vault, bridge, desktop.Request{
		Operation: "open", Folder: vault.root, Executable: selected,
	})
	require.NoError(t, err, "%+v", reply.Error)
	var opened desktop.OpenResult
	require.NoError(t, json.Unmarshal(reply.Result, &opened))
	return opened
}

func requireCleanProcessExit(t *testing.T, process *startedProcess) {
	t.Helper()
	select {
	case <-process.exited:
		require.NoError(t, process.err, "runtime process must exit cleanly")
	case <-time.After(10 * time.Second):
		t.Fatalf("runtime process %d did not exit", process.pid)
	}
}

func stopTestDesktopRuntime(t *testing.T, vault *runtimeVault, binary string, headlessOnly bool, runID string) bool {
	t.Helper()
	reply, err := runTestDesktopBridge(t, vault, binary, desktop.Request{
		Operation: "stop", Folder: vault.root, HeadlessOnly: headlessOnly, RunID: runID,
	})
	require.NoError(t, err, "%+v", reply.Error)
	var result desktop.StopResult
	require.NoError(t, json.Unmarshal(reply.Result, &result))
	return result.Stopped
}

func copyIntoTestBundle(t *testing.T, executable string) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	contents := filepath.Join(root, "Rhizome Dev.app", "Contents")
	target := filepath.Join(contents, "MacOS", filepath.Base(executable))
	require.NoError(t, os.MkdirAll(filepath.Dir(target), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(contents, "Info.plist"), []byte(
		`<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundleIdentifier</key><string>com.atomicobject.rhizome.dev</string><key>CFBundleShortVersionString</key><string>0.55.0</string></dict></plist>`,
	), 0o644))
	copyTestExecutable(t, executable, target)
	info, err := os.Stat(executable)
	require.NoError(t, err)
	different := info.ModTime().Add(-time.Hour)
	require.NoError(t, os.Chtimes(target, different, different))
	return target
}

func copyTestExecutable(t *testing.T, executable, target string) {
	t.Helper()
	source, err := os.Open(executable)
	require.NoError(t, err)
	defer source.Close()
	binary, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	require.NoError(t, err)
	_, copyErr := io.Copy(binary, source)
	require.NoError(t, binary.Close())
	require.NoError(t, copyErr)
}

type testBridgeReply struct {
	Result json.RawMessage  `json:"result"`
	Error  *desktop.Problem `json:"error"`
}

func runTestDesktopBridge(t *testing.T, vault *runtimeVault, binary string, req desktop.Request) (testBridgeReply, error) {
	t.Helper()
	req.Protocol = desktop.Protocol
	input, err := json.Marshal(req)
	require.NoError(t, err)
	state := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), commandTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, binary, "desktop-bridge", "--state-dir", state)
	command.Dir, command.Env = state, vault.environment(nil)
	command.Stdin = bytes.NewReader(input)
	output, err := command.Output()
	var reply testBridgeReply
	require.NoError(t, json.Unmarshal(output, &reply), "bridge output %q, command error %v", output, err)
	return reply, err
}

func TestDesktopHeadlessStopPreservesSuccessor(t *testing.T) {
	vault := newRuntimeVault(t, "")
	old := vault.start(t, "serve", "--headless")
	before := vault.requireLiveRuntime(t)
	opened := openTestDesktopRuntime(t, vault, vault.binary, vault.binary)
	require.NotEmpty(t, opened.RunID)
	require.Equal(t, before.RunID, opened.RunID)

	stopped := vault.run(nil, "stop")
	require.NoError(t, stopped.err, stopped.stdout+stopped.stderr)
	requireCleanProcessExit(t, old)
	successor := vault.start(t, "serve", "--headless")
	after := vault.requireLiveRuntime(t)
	require.NotEqual(t, opened.RunID, after.RunID)

	reply, err := runTestDesktopBridge(t, vault, vault.binary, desktop.Request{
		Operation: "status", Folders: []string{vault.root},
	})
	require.NoError(t, err, "%+v", reply.Error)
	var status desktop.StatusResult
	require.NoError(t, json.Unmarshal(reply.Result, &status))
	require.Equal(t, after.RunID, status.Runtimes[vault.root].RunID)

	require.False(t, stopTestDesktopRuntime(t, vault, vault.binary, true, opened.RunID))
	require.Equal(t, after.RunID, vault.requireLiveRuntime(t).RunID)
	require.True(t, stopTestDesktopRuntime(t, vault, vault.binary, true, after.RunID))
	requireCleanProcessExit(t, successor)
}

func TestDesktopHeadlessStopReportsUnpublishedOwner(t *testing.T) {
	vault := newRuntimeVault(t, "")
	_, release := vault.holdIndexLock()
	t.Cleanup(func() { _ = release() })
	starting := vault.start(t, "serve", "--headless")
	require.Eventually(t, func() bool {
		pid, live := appruntime.LockOwner(vault.root)
		return live && pid == starting.pid
	}, 15*time.Second, 25*time.Millisecond)
	require.NoFileExists(t, appruntime.ManifestPath(vault.root))

	reply, err := runTestDesktopBridge(t, vault, vault.binary, desktop.Request{
		Operation: "stop", Folder: vault.root, HeadlessOnly: true,
	})
	require.Error(t, err)
	require.NotNil(t, reply.Error)
	require.Equal(t, "runtime_error", reply.Error.Code)
	require.Contains(t, reply.Error.Message, "without a responding runtime manifest")

	require.NoError(t, release())
	live := vault.requireLiveRuntime(t)
	require.Equal(t, starting.pid, live.PID, "stop must leave the unpublished owner alive")
	require.True(t, stopTestDesktopRuntime(t, vault, vault.binary, true, live.RunID))
	requireCleanProcessExit(t, starting)
}
