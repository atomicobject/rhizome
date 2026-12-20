package mailbox

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func TestNewBaselineOfflineValidationAndPrestageOnly(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("requires Unix relay executable and socket fixtures")
	}
	var key [32]byte
	_, _ = rand.Read(key[:])
	ct := bytes.Repeat([]byte("prestage-snapshot-chunk-"), 512)

	if _, err := NewBaseline(context.Background(), "/nonexistent-dir-xyz", "img:1", testVault, "r1", key, ct); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for missing artifacts dir, got %v", err)
	}

	artDir := t.TempDir()
	relayFile := filepath.Join(artDir, "relay")
	if err := os.WriteFile(relayFile, []byte("#!/bin/sh\nexit 0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewBaseline(context.Background(), artDir, "img:1", testVault, "r1", key, ct); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for non-executable relay, got %v", err)
	}
	if err := os.Chmod(relayFile, 0o700); err != nil {
		t.Fatal(err)
	}

	if _, err := NewBaseline(context.Background(), artDir, "-bad-image", testVault, "r1", key, ct); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for flag-like image, got %v", err)
	}
	if _, err := NewBaseline(context.Background(), artDir, "img:1", "../bad", "r1", key, ct); !errors.Is(err, ErrMailboxValidation) {
		t.Fatalf("expected ErrMailboxValidation for bad vault, got %v", err)
	}

	guest, err := NewBaseline(context.Background(), artDir, "img:1", testVault, "r1", key, ct)
	if err != nil {
		t.Fatalf("NewBaseline: %v", err)
	}
	base, ok := guest.(*Baseline)
	if !ok {
		t.Fatalf("expected *Baseline concrete type")
	}
	if !guest.Alive() {
		t.Fatal("prestaged baseline should report Alive before Close")
	}
	if fp, chal := guest.Recipient(); fp != "" || chal != "" {
		t.Fatalf("expected empty Recipient before Open, got fp=%q chal=%q", fp, chal)
	}
	bm := base.BaselineMetrics()
	if bm.Preboot <= 0 || bm.Mailbox.PublishPuts != 1 || bm.Mailbox.PublishBytes != int64(len(ct)) || bm.ObjectBytes != 0 || bm.ForbiddenS3Ops != 0 {
		t.Fatalf("unexpected prestaged BaselineMetrics: %+v", bm)
	}
	if err := guest.Open(context.Background(), hosted.Assignment{Vault: "wrong"}, noopAuth); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected vault mismatch error, got %v", err)
	}
	if err := guest.Close(); err != nil {
		t.Fatalf("Close without Open: %v", err)
	}
	if guest.Alive() {
		t.Fatal("closed baseline must not report Alive")
	}
	if err := guest.Close(); err != nil {
		t.Fatalf("second Close must be idempotent, got %v", err)
	}

	if err := os.WriteFile(relayFile, append([]byte{0x7f, 'E', 'L', 'F'}, make([]byte, 32)...), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := rejectLinuxELF(relayFile); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected rejectLinuxELF to reject ELF binary, got %v", err)
	}
}
