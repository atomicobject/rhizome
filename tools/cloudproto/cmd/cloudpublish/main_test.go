package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
)

var (
	testCLIOnce   sync.Once
	testCLIPath   string
	testCLIErr    error
	testCLITmpDir string
)

func TestMain(m *testing.M) {
	code := m.Run()
	if testCLITmpDir != "" {
		_ = os.RemoveAll(testCLITmpDir)
	}
	os.Exit(code)
}

func resolveTestCLI(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fixture CLI requires Unix permissions")
	}
	testCLIOnce.Do(func() {
		if envPath := strings.TrimSpace(os.Getenv("RZM_CLOUDPROTO_CLI")); envPath != "" {
			abs, err := filepath.Abs(envPath)
			if err != nil {
				testCLIErr = err
				return
			}
			testCLIPath = abs
			return
		}
		repoRoot, err := findRepoRoot()
		if err != nil {
			testCLIErr = err
			return
		}
		candidate := filepath.Join(repoRoot, "bin", runtime.GOOS, "rzm-cli")
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode().Perm()&0o111 != 0 {
			testCLIPath = candidate
			return
		}
		tmpDir, err := os.MkdirTemp("", "cloudpublish-test-cli-*")
		if err != nil {
			testCLIErr = err
			return
		}
		testCLITmpDir = tmpDir
		built := filepath.Join(tmpDir, "rzm-cli")
		cmd := exec.Command("go", "build", "-mod=vendor", "-tags", "fts5", "-o", built, ".")
		cmd.Dir = repoRoot
		out, err := cmd.CombinedOutput()
		if err != nil {
			testCLIErr = fmt.Errorf("build rzm-cli: %w\n%s", err, string(out))
			return
		}
		testCLIPath = built
	})
	if testCLIErr != nil {
		t.Fatalf("resolve rzm-cli: %v", testCLIErr)
	}
	return testCLIPath
}

func findRepoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("go.mod not found")
		}
		dir = parent
	}
}

func TestCloudpublishWritesSealedArtifactsAndProbes(t *testing.T) {
	cli := resolveTestCLI(t)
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
