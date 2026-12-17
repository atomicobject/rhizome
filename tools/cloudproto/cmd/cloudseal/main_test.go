package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/confidential"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
)

const testOfflineConfig = `notes:
  includes:
    - "notes/**/*.md"
code:
  enabled: false
noteEmbeddings:
  enabled: false
codeEmbeddings:
  enabled: false
compression:
  enabled: false
runtime:
  autostart: false
`

var (
	testCLIOnce   sync.Once
	testCLIPath   string
	testCLIErr    error
	testCLITmpDir string
	v2HandleRe    = regexp.MustCompile(`^n_[0-9a-f]{32}_[0-9a-f]{32}$`)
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
		tmpDir, err := os.MkdirTemp("", "cloudseal-test-cli-*")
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

func buildRealProjection(t *testing.T, cliPath string, files map[string][]byte, ids map[string]string) (string, string) {
	t.Helper()
	work := t.TempDir()
	projRoot := filepath.Join(work, "proj")
	rhizomeDir := filepath.Join(projRoot, ".rhizome")
	for _, dir := range []string{
		projRoot, rhizomeDir, filepath.Join(projRoot, "notes"),
		filepath.Join(work, "home"), filepath.Join(work, "xdg", "config"),
		filepath.Join(work, "xdg", "cache"), filepath.Join(work, "xdg", "data"),
		filepath.Join(work, "xdg", "state"), filepath.Join(work, "tmp"),
	} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", dir, err)
		}
	}
	if err := os.WriteFile(filepath.Join(rhizomeDir, "config.yml"), []byte(testOfflineConfig), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	manifest := make([]snapshot.ManifestEntry, 0, len(files))
	for rel, body := range files {
		full := filepath.Join(projRoot, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatalf("mkdir note parent: %v", err)
		}
		if err := os.WriteFile(full, body, 0o600); err != nil {
			t.Fatalf("write note %s: %v", rel, err)
		}
		sum := sha256.Sum256(body)
		manifest = append(manifest, snapshot.ManifestEntry{
			Path:   rel,
			SHA256: hex.EncodeToString(sum[:]),
			ID:     ids[rel],
		})
	}

	cmd := exec.CommandContext(context.Background(), cliPath, "index", "--rebuild")
	cmd.Dir = projRoot
	cmd.Env = []string{
		"HOME=" + filepath.Join(work, "home"),
		"XDG_CONFIG_HOME=" + filepath.Join(work, "xdg", "config"),
		"XDG_CACHE_HOME=" + filepath.Join(work, "xdg", "cache"),
		"XDG_DATA_HOME=" + filepath.Join(work, "xdg", "data"),
		"XDG_STATE_HOME=" + filepath.Join(work, "xdg", "state"),
		"TMPDIR=" + filepath.Join(work, "tmp"),
		"PATH=/usr/bin:/bin",
		"RZM_SKIP_REPO_DELEGATE=1",
		"RZM_RUNTIME_AUTOSTART=0",
		"NO_COLOR=1",
	}
	cmd.Stdout = io.Discard
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("rzm index --rebuild: %v\n%s", err, stderr.String())
	}

	manifestJSON, err := json.Marshal(manifest)
	if err != nil {
		t.Fatalf("marshal manifest: %v", err)
	}
	manifestPath := filepath.Join(work, "manifest.json")
	if err := os.WriteFile(manifestPath, manifestJSON, 0o600); err != nil {
		t.Fatalf("write manifest: %v", err)
	}
	return projRoot, manifestPath
}

func TestCloudsealWritesPrivateArtifactsFromLiveWALProjection(t *testing.T) {
	cli := resolveTestCLI(t)
	ctx := context.Background()

	idOne := "abcdef0123456789abcdef0123456789"
	idTwo := "fedcba9876543210fedcba9876543210"
	bodyOne := []byte("# Launch Notes\n\nCloudsealprobealpha lives here.\n")
	bodyTwo := []byte("Unheaded note containing cloudsealprobebeta.\n")

	projRoot, manifestPath := buildRealProjection(t, cli,
		map[string][]byte{
			"notes/launch.md":   bodyOne,
			"notes/sub/memo.md": bodyTwo,
		},
		map[string]string{
			"notes/launch.md":   idOne,
			"notes/sub/memo.md": idTwo,
		},
	)

	// Keep live WAL active while cloudseal runs.
	dbPath := filepath.Join(projRoot, ".rhizome", "db.sqlite")
	liveDB, err := sqliteutil.OpenDSN(sqliteutil.DSNWithOptions(dbPath, sqliteutil.DSNOptions{ExistingWrite: true}), sqliteutil.Options{MaxOpenConns: 2, MaxIdleConns: 2})
	if err != nil {
		t.Fatalf("open live db: %v", err)
	}
	defer func() { _ = liveDB.Close() }()
	if _, err := liveDB.ExecContext(ctx, `PRAGMA wal_autocheckpoint = 0`); err != nil {
		t.Fatalf("disable autocheckpoint: %v", err)
	}
	if _, err := liveDB.ExecContext(ctx, `INSERT OR REPLACE INTO index_metadata(key, value) VALUES ('cli_wal_check', 'yes')`); err != nil {
		t.Fatalf("write live wal row: %v", err)
	}

	revSHA := "0123456789abcdef0123456789abcdef01234567"
	outDir := filepath.Join(t.TempDir(), "sealed-out")
	if err := run(ctx, []string{
		"--root", projRoot,
		"--manifest", manifestPath,
		"--vault", "vault-cli",
		"--revision", revSHA,
		"--out", outDir,
	}); err != nil {
		t.Fatalf("run cloudseal: %v", err)
	}

	dirInfo, err := os.Stat(outDir)
	if err != nil {
		t.Fatalf("stat out dir: %v", err)
	}
	if dirInfo.Mode().Perm() != 0o700 {
		t.Fatalf("expected output dir perm 0700, got %o", dirInfo.Mode().Perm())
	}

	entries, err := os.ReadDir(outDir)
	if err != nil {
		t.Fatalf("readdir outDir: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("expected exactly 2 files (key.bin, ciphertext.bin), got %d", len(entries))
	}
	for _, name := range []string{"key.bin", "ciphertext.bin"} {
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

	var key snapshot.Key
	copy(key[:], keyBytes)
	r1, _, err := snapshot.Open(ctx, "vault-cli", revSHA, key, ctBytes)
	if err != nil {
		t.Fatalf("snapshot.Open cloudseal output: %v", err)
	}
	defer func() { _ = r1.Close() }()

	ids, err := r1.Search(ctx, "Cloudsealprobealpha")
	if err != nil || len(ids) != 1 || !v2HandleRe.MatchString(ids[0]) || !strings.HasSuffix(ids[0], "_"+idOne) {
		t.Fatalf("unexpected search result: err=%v ids=%v", err, ids)
	}
	if err := confidential.ValidateOperationValue(confidential.ActionRead, ids[0]); err != nil {
		t.Fatalf("guest ValidateOperationValue rejected search handle %q: %v", ids[0], err)
	}
	if err := confidential.ValidateOperationValue(confidential.ActionRead, "s_"+idOne); err != nil {
		t.Fatalf("guest ValidateOperationValue rejected stable handle: %v", err)
	}
	gotBody, err := r1.Note(ids[0])
	if err != nil || !bytes.Equal(gotBody, bodyOne) {
		t.Fatalf("Note(search handle) mismatch: err=%v", err)
	}
	gotStable, err := r1.Note("s_" + idTwo)
	if err != nil || !bytes.Equal(gotStable, bodyTwo) {
		t.Fatalf("Note(stable handle) mismatch: err=%v", err)
	}

	// Second Open rejects prior n_ handle while accepting s_<stable>.
	r2, _, err := snapshot.Open(ctx, "vault-cli", revSHA, key, ctBytes)
	if err != nil {
		t.Fatalf("second Open: %v", err)
	}
	defer func() { _ = r2.Close() }()
	if _, err := r2.Note(ids[0]); !errors.Is(err, snapshot.ErrNoteNotFound) {
		t.Fatalf("expected ErrNoteNotFound for prior n_ handle, got %v", err)
	}
	if got, err := r2.Note("s_" + idOne); err != nil || !bytes.Equal(got, bodyOne) {
		t.Fatalf("r2.Note(s_idOne) mismatch: err=%v", err)
	}

	// Refuses existing output dir.
	if err := run(ctx, []string{
		"--root", projRoot,
		"--manifest", manifestPath,
		"--vault", "vault-cli",
		"--revision", revSHA,
		"--out", outDir,
	}); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected os.ErrExist for existing --out, got %v", err)
	}
}

func TestCloudsealSupportsVerifiedEmptyVault(t *testing.T) {
	cli := resolveTestCLI(t)
	ctx := context.Background()

	projRoot, manifestPath := buildRealProjection(t, cli, map[string][]byte{}, map[string]string{})
	revSHA := "1111111111111111111111111111111111111111"
	outDir := filepath.Join(t.TempDir(), "sealed-empty")

	if err := run(ctx, []string{
		"--root", projRoot,
		"--manifest", manifestPath,
		"--vault", "vault-empty",
		"--revision", revSHA,
		"--out", outDir,
	}); err != nil {
		t.Fatalf("cloudseal empty vault: %v", err)
	}

	keyBytes, err := os.ReadFile(filepath.Join(outDir, "key.bin"))
	if err != nil || len(keyBytes) != 32 {
		t.Fatalf("read key.bin: %v (len=%d)", err, len(keyBytes))
	}
	ctBytes, err := os.ReadFile(filepath.Join(outDir, "ciphertext.bin"))
	if err != nil || len(ctBytes) == 0 {
		t.Fatalf("read ciphertext.bin: %v", err)
	}
	var key snapshot.Key
	copy(key[:], keyBytes)
	r, _, err := snapshot.Open(ctx, "vault-empty", revSHA, key, ctBytes)
	if err != nil {
		t.Fatalf("Open empty sealed vault: %v", err)
	}
	defer func() { _ = r.Close() }()

	if hits, err := r.Search(ctx, "anything"); err != nil || len(hits) != 0 {
		t.Fatalf("expected 0 hits on empty vault, got err=%v hits=%v", err, hits)
	}
}

func TestCloudsealValidatesArgsAndCleansUpOnFailure(t *testing.T) {
	cli := resolveTestCLI(t)
	parent := t.TempDir()
	revSHA := "2222222222222222222222222222222222222222"

	for _, tc := range []struct {
		name string
		args []string
	}{
		{"missing flags", nil},
		{"missing manifest", []string{"--root", parent, "--vault", "v", "--revision", revSHA, "--out", filepath.Join(parent, "a")}},
		{"bad vault", []string{"--root", parent, "--manifest", filepath.Join(parent, "m.json"), "--vault", "../bad", "--revision", revSHA, "--out", filepath.Join(parent, "b")}},
		{"bad revision", []string{"--root", parent, "--manifest", filepath.Join(parent, "m.json"), "--vault", "v", "--revision", "a/b", "--out", filepath.Join(parent, "c")}},
		{"positional arg", []string{"--root", parent, "--manifest", filepath.Join(parent, "m.json"), "--vault", "v", "--revision", revSHA, "--out", filepath.Join(parent, "d"), "extra"}},
		{"unknown flag", []string{"--unknown", "1"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := run(context.Background(), tc.args); !errors.Is(err, errUsage) {
				t.Fatalf("expected errUsage, got %v", err)
			}
		})
	}

	// Missing FTS in live DB causes cloudseal failure and cleans up --out.
	projRoot, manifestPath := buildRealProjection(t, cli,
		map[string][]byte{"notes/fail.md": []byte("# Fail\n\nMissingftstoken.\n")},
		map[string]string{"notes/fail.md": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
	)
	dbPath := filepath.Join(projRoot, ".rhizome", "db.sqlite")
	db, err := sqliteutil.OpenDSN(sqliteutil.DSNWithOptions(dbPath, sqliteutil.DSNOptions{ExistingWrite: true}), sqliteutil.Options{MaxOpenConns: 1, MaxIdleConns: 1})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if _, err := db.ExecContext(context.Background(), `DELETE FROM intel_fts`); err != nil {
		_ = db.Close()
		t.Fatalf("delete intel_fts: %v", err)
	}
	_ = db.Close()

	failOut := filepath.Join(parent, "fail-out")
	if err := run(context.Background(), []string{
		"--root", projRoot,
		"--manifest", manifestPath,
		"--vault", "v",
		"--revision", revSHA,
		"--out", failOut,
	}); !errors.Is(err, snapshot.ErrDatabaseMismatch) {
		t.Fatalf("expected ErrDatabaseMismatch when FTS missing, got %v", err)
	}
	if _, err := os.Stat(failOut); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected failed output dir to be removed, stat err=%v", err)
	}
}
