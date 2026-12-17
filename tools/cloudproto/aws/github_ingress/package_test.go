package main

import (
	"archive/zip"
	"bytes"
	"debug/elf"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestBuildScriptProducesDeterministicStaticArm64BootstrapZip(t *testing.T) {
	tmp := t.TempDir()
	zip1 := filepath.Join(tmp, "ingress-1.zip")
	zip2 := filepath.Join(tmp, "ingress-2.zip")

	for _, outPath := range []string{zip1, zip2} {
		cmd := exec.Command("./build.sh", outPath, "arm64")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("build.sh %s failed: %v\n%s", outPath, err, string(out))
		}
	}

	b1, err := os.ReadFile(zip1)
	if err != nil {
		t.Fatalf("read zip1: %v", err)
	}
	b2, err := os.ReadFile(zip2)
	if err != nil {
		t.Fatalf("read zip2: %v", err)
	}
	if !bytes.Equal(b1, b2) {
		t.Fatalf("build.sh output is not deterministic (%d vs %d bytes)", len(b1), len(b2))
	}

	zr, err := zip.NewReader(bytes.NewReader(b1), int64(len(b1)))
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	if len(zr.File) != 1 || zr.File[0].Name != "bootstrap" {
		t.Fatalf("expected single 'bootstrap' entry, got %d entries", len(zr.File))
	}
	entry := zr.File[0]
	if entry.Mode().Perm() != 0o755 {
		t.Fatalf("bootstrap zip mode=%#o, want 0755", entry.Mode().Perm())
	}
	wantTime := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if !entry.Modified.Equal(wantTime) {
		t.Fatalf("bootstrap zip mtime=%v, want %v", entry.Modified, wantTime)
	}

	rc, err := entry.Open()
	if err != nil {
		t.Fatalf("open bootstrap entry: %v", err)
	}
	defer rc.Close()
	elfBytes, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read bootstrap entry: %v", err)
	}

	ef, err := elf.NewFile(bytes.NewReader(elfBytes))
	if err != nil {
		t.Fatalf("bootstrap is not a valid ELF binary: %v", err)
	}
	defer ef.Close()
	if ef.Class != elf.ELFCLASS64 || ef.Machine != elf.EM_AARCH64 {
		t.Fatalf("unexpected ELF target class=%v machine=%v, want ELF64 AArch64", ef.Class, ef.Machine)
	}
	for _, prog := range ef.Progs {
		if prog.Type == elf.PT_INTERP {
			t.Fatalf("bootstrap binary is dynamically linked (PT_INTERP present)")
		}
	}
}
