package hostagent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUnconfirmedStartStopReceipt(t *testing.T) {
	rt := &Runtime{RunDir: t.TempDir(), StateDir: t.TempDir()}
	const handle = "rzm-0123456789ab-p-123456abcdef"
	dir := filepath.Join(rt.RunDir, handle)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := atomicWriteJSON(filepath.Join(dir, "state.json"), SandboxState{
		Handle: handle, Pooled: true, EIFSHA256: strings.Repeat("a", 64),
		FirecrackerPID: 99999991, VsockUDS: filepath.Join(dir, "v.sock"),
	}); err != nil {
		t.Fatal(err)
	}
	// Receipt persistence must precede deleting the verified state.
	stateDir := rt.StateDir
	rt.StateDir = filepath.Join(dir, "state.json")
	if _, err := rt.stopSandbox(handle, true); err == nil {
		t.Fatal("confirmed stop without saving proof")
	}
	rt.StateDir = stateDir
	if _, err := rt.stopSandbox(handle, true); err != nil {
		t.Fatal(err)
	}
	again := &Runtime{RunDir: t.TempDir(), StateDir: stateDir}
	if _, err := again.stopSandbox(handle, true); err != nil {
		t.Fatalf("retry after host restart: %v", err)
	}
	if _, err := again.stopSandbox(handle+"b", true); err == nil {
		t.Fatal("receipt covered a different handle")
	}
	if _, err := again.reserveSandboxDir(handle); err == nil {
		t.Fatal("replayed start reused a stopped handle")
	}
	if err := os.WriteFile(again.stopReceipt(handle), []byte(strings.Repeat("x", len(handle))), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := again.stopSandbox(handle, true); err == nil {
		t.Fatal("accepted corrupt receipt")
	}
}
