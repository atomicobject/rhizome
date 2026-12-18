package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDirectLedgerPathMatchesDirectPackage(t *testing.T) {
	got := directLedgerPath("/tmp/cloudrouter", "rzm-0123456789ab")
	want := filepath.Join("/tmp/cloudrouter", "rzm-0123456789ab-direct-state.json")
	if got != want {
		t.Fatalf("directLedgerPath: got %q, want %q", got, want)
	}
}

func TestPrepareWritableDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := prepareWritableDir(dir, -1, -1); err != nil {
		t.Fatalf("prepareWritableDir: %v", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("unexpected dir mode: %v", info.Mode())
	}
}
