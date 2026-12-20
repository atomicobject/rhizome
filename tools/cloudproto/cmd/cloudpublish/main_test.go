package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/testcli"
)

func TestMain(m *testing.M) {
	testcli.Main(m)
}

func TestCloudpublishWritesSealedArtifactsAndProbes(t *testing.T) {
	t.Parallel()
	cli := testcli.Resolve(t)
	parent := t.TempDir()
	outDir := filepath.Join(parent, "pub-alpha-r1")

	if err := run(context.Background(), []string{
		"--cli", cli,
		"--vault", "alpha",
		"--revision", "r1",
		"--count", "16",
		"--out", outDir,
	}); err != nil {
		t.Fatalf("run cloudpublish: %v", err)
	}

	dirInfo, err := os.Stat(outDir)
	if err != nil {
		t.Fatalf("stat out dir: %v", err)
	}
	if dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("expected output dir perm 0700, got %o", dirInfo.Mode().Perm())
	}

	for _, name := range []string{"key.bin", "ciphertext.bin", "probes.json"} {
		info, err := os.Stat(filepath.Join(outDir, name))
		if err != nil {
			t.Fatalf("stat %s: %v", name, err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("expected %s perm 0600, got %o", name, info.Mode().Perm())
		}
	}

	keyBytes, err := os.ReadFile(filepath.Join(outDir, "key.bin"))
	if err != nil || len(keyBytes) != 32 {
		t.Fatalf("expected 32-byte key.bin, got %d (%v)", len(keyBytes), err)
	}
	ctBytes, err := os.ReadFile(filepath.Join(outDir, "ciphertext.bin"))
	if err != nil || len(ctBytes) == 0 {
		t.Fatalf("expected non-empty ciphertext.bin: %v", err)
	}
	probesRaw, err := os.ReadFile(filepath.Join(outDir, "probes.json"))
	if err != nil {
		t.Fatalf("read probes.json: %v", err)
	}

	var probes []probeEntry
	if err := json.Unmarshal(probesRaw, &probes); err != nil {
		t.Fatalf("unmarshal probes.json: %v", err)
	}
	if len(probes) != 16 {
		t.Fatalf("expected 16 probes, got %d", len(probes))
	}

	var key snapshot.Key
	copy(key[:], keyBytes)
	reader, _, err := snapshot.Open(context.Background(), "alpha", "r1", key, ctBytes)
	if err != nil {
		t.Fatalf("snapshot.Open published output: %v", err)
	}
	defer func() { _ = reader.Close() }()

	for _, idx := range []int{0, 5, 15} {
		wantQ, wantBody := snapshot.Fixture("alpha", "r1", idx)
		if probes[idx].Query != wantQ {
			t.Fatalf("probe %d query mismatch", idx)
		}
		gotBody, err := base64.StdEncoding.DecodeString(probes[idx].Body)
		if err != nil || !bytes.Equal(gotBody, wantBody) {
			t.Fatalf("probe %d body mismatch", idx)
		}
		ids, err := reader.Search(context.Background(), probes[idx].Query)
		if err != nil || len(ids) != 1 {
			t.Fatalf("search probe %d failed: %v (%v)", idx, err, ids)
		}
		noteBody, err := reader.Note(ids[0])
		if err != nil || !bytes.Equal(noteBody, gotBody) {
			t.Fatalf("opened note %d body mismatch", idx)
		}
	}

	if err := run(context.Background(), []string{
		"--cli", cli,
		"--vault", "alpha",
		"--revision", "r1",
		"--count", "16",
		"--out", outDir,
	}); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected os.ErrExist for existing output dir, got %v", err)
	}
}

func TestCloudpublishValidatesArgsAndCleansUpOnFailure(t *testing.T) {
	t.Parallel()
	parent := t.TempDir()
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"missing flags", nil},
		{"zero count", []string{"--cli", "/bin/true", "--vault", "alpha", "--revision", "r1", "--count", "0", "--out", filepath.Join(parent, "a")}},
		{"bad vault", []string{"--cli", "/bin/true", "--vault", "../bad", "--revision", "r1", "--count", "1", "--out", filepath.Join(parent, "b")}},
		{"positional arg", []string{"--cli", "/bin/true", "--vault", "alpha", "--revision", "r1", "--count", "1", "--out", filepath.Join(parent, "c"), "extra"}},
		{"unknown flag", []string{"--unknown", "1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := run(context.Background(), tc.args); !errors.Is(err, errUsage) {
				t.Fatalf("expected errUsage, got %v", err)
			}
		})
	}

	failOut := filepath.Join(parent, "fail-out")
	if err := run(context.Background(), []string{
		"--cli", "/nonexistent/rzm-cli",
		"--vault", "alpha",
		"--revision", "r1",
		"--count", "1",
		"--out", failOut,
	}); err == nil {
		t.Fatal("expected build failure")
	}
	if _, err := os.Stat(failOut); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected failed output dir to be removed, stat err=%v", err)
	}
}
