package snapshot

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	"github.com/atomicobject/rhizome/pkg/sqliteutil/migration"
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
	if runtime.GOOS == "windows" {
		t.Skip("fixture CLI requires Unix permissions")
	}
	t.Helper()
	testCLIOnce.Do(func() {
		if envPath := strings.TrimSpace(os.Getenv("RZM_CLOUDPROTO_CLI")); envPath != "" {
			abs, err := filepath.Abs(envPath)
			if err != nil {
				testCLIErr = err
				return
			}
			if err := validateCLIPath(abs); err != nil {
				testCLIErr = fmt.Errorf("RZM_CLOUDPROTO_CLI invalid: %w", err)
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
		exe := "rzm-cli"
		candidate := filepath.Join(repoRoot, "bin", runtime.GOOS, exe)
		if validateCLIPath(candidate) == nil {
			testCLIPath = candidate
			return
		}

		tmpDir, err := os.MkdirTemp("", "cloudproto-test-cli-*")
		if err != nil {
			testCLIErr = err
			return
		}
		testCLITmpDir = tmpDir
		built := filepath.Join(tmpDir, exe)
		cmd := exec.Command("go", "build", "-mod=vendor", "-tags", "fts5", "-o", built, ".")
		cmd.Dir = repoRoot
		out, err := cmd.CombinedOutput()
		if err != nil {
			testCLIErr = fmt.Errorf("build rzm-cli for test: %w\n%s", err, string(out))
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

func isolatedTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	return dir
}

func assertDirEmpty(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir %s: %v", dir, err)
	}
	if len(entries) != 0 {
		names := make([]string, len(entries))
		for i, e := range entries {
			names[i] = e.Name()
		}
		t.Fatalf("expected %s to be empty, found %v", dir, names)
	}
}

func poisonAmbientEnv(t *testing.T) {
	t.Helper()
	poisonHome := t.TempDir()
	cfgDir := filepath.Join(poisonHome, ".config", "rhizome")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatalf("create poison config dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config.yml"), []byte(":::invalid-yaml::: [\n"), 0o600); err != nil {
		t.Fatalf("write poison config: %v", err)
	}
	t.Setenv("HOME", poisonHome)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(poisonHome, ".config"))
	t.Setenv("OPENAI_API_KEY", "sk-poison-openai-secret")
	t.Setenv("VOYAGE_API_KEY", "pa-poison-voyage-secret")
	t.Setenv("ATOMIC_RHIZOME_KEY", "ao-poison-team-secret")
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIA_POISON_KEY")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "poison-aws-secret")
}

func assertNoSecretLeak(t *testing.T, err error, forbidden ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	msg := err.Error()
	for _, needle := range forbidden {
		if needle != "" && strings.Contains(msg, needle) {
			t.Fatalf("error leaked sensitive value %q in %q", needle, msg)
		}
	}
}

func TestFixtureDeterminismAndVariance(t *testing.T) {
	pairs := [][2]string{
		{"alpha", "r1"},
		{"alpha", "r2"},
		{"beta", "r1"},
		{"beta", "r2"},
	}

	seenQueries := make(map[string]string)
	seenBodyHashes := make(map[[32]byte]string)

	for _, pair := range pairs {
		vault, rev := pair[0], pair[1]
		minLen, maxLen := 1<<30, 0
		distinctSizes := make(map[int]struct{})
		for i := 0; i < 32; i++ {
			q1, b1 := Fixture(vault, rev, i)
			q2, b2 := Fixture(vault, rev, i)
			if q1 == "" || len(b1) == 0 {
				t.Fatalf("empty fixture for %s/%s/%d", vault, rev, i)
			}
			if q1 != q2 || !bytes.Equal(b1, b2) {
				t.Fatalf("non-deterministic fixture for %s/%s/%d", vault, rev, i)
			}
			if !bytes.Contains(b1, []byte(q1)) {
				t.Fatalf("fixture body missing sentinel query for %s/%s/%d", vault, rev, i)
			}
			label := fmt.Sprintf("%s/%s/%d", vault, rev, i)
			if prev, dup := seenQueries[q1]; dup {
				t.Fatalf("duplicate sentinel query between %s and %s", prev, label)
			}
			seenQueries[q1] = label

			sum := sha256.Sum256(b1)
			if prev, dup := seenBodyHashes[sum]; dup {
				t.Fatalf("duplicate body hash between %s and %s", prev, label)
			}
			seenBodyHashes[sum] = label

			if len(b1) < minLen {
				minLen = len(b1)
			}
			if len(b1) > maxLen {
				maxLen = len(b1)
			}
			distinctSizes[len(b1)] = struct{}{}
		}
		if minLen >= 600 || maxLen <= 2000 || len(distinctSizes) < 4 {
			t.Fatalf("expected varied sizes for %s/%s, got min=%d max=%d distinct=%d", vault, rev, minLen, maxLen, len(distinctSizes))
		}
	}

	_, nAlphaR1 := fixtureNote("alpha", "r1", 7)
	_, nAlphaR2 := fixtureNote("alpha", "r2", 7)
	_, nBetaR1 := fixtureNote("beta", "r1", 7)
	if nAlphaR1.path != nAlphaR2.path || nAlphaR1.path != nBetaR1.path {
		t.Fatalf("expected colliding paths, got %q, %q, %q", nAlphaR1.path, nAlphaR2.path, nBetaR1.path)
	}

	for _, bad := range []struct {
		vault, rev string
		i          int
	}{
		{"alpha", "r1", -1},
		{"", "r1", 0},
		{"alpha", "", 0},
		{"../alpha", "r1", 0},
		{"alpha", "r1/r2", 0},
	} {
		q, b := Fixture(bad.vault, bad.rev, bad.i)
		if q != "" || b != nil {
			t.Fatalf("expected empty result for invalid input %+v, got (%q, %d bytes)", bad, q, len(b))
		}
	}
}

func TestBuildAndOpenSmoke(t *testing.T) {
	cliPath := resolveTestCLI(t)
	poisonAmbientEnv(t)
	tmp := isolatedTempDir(t)
	ctx := context.Background()

	const count = 30
	type builtSnapshot struct {
		vault, rev string
		key        Key
		ct         []byte
	}
	specs := [][2]string{
		{"alpha", "r1"},
		{"alpha", "r2"},
		{"beta", "r1"},
		{"beta", "r2"},
	}
	built := make([]builtSnapshot, 0, len(specs))
	for _, spec := range specs {
		key, ct, err := Build(ctx, cliPath, spec[0], spec[1], count)
		if err != nil {
			t.Fatalf("Build(%s, %s, %d): %v", spec[0], spec[1], count, err)
		}
		if len(ct) == 0 || len(ct) > MaxCiphertextBytes {
			t.Fatalf("unexpected ciphertext length %d", len(ct))
		}
		assertDirEmpty(t, tmp)
		built = append(built, builtSnapshot{vault: spec[0], rev: spec[1], key: key, ct: ct})
	}

	key2, ct2, err := Build(ctx, cliPath, "alpha", "r1", count)
	if err != nil {
		t.Fatalf("second Build(alpha, r1): %v", err)
	}
	assertDirEmpty(t, tmp)
	if key2 == built[0].key {
		t.Fatal("expected distinct random key per Build")
	}
	if bytes.Equal(ct2[:envelopeHeaderSize], built[0].ct[:envelopeHeaderSize]) {
		t.Fatal("expected distinct random nonce per Build")
	}

	for idx, snap := range built {
		r, timings, err := Open(ctx, snap.vault, snap.rev, snap.key, snap.ct)
		if err != nil {
			t.Fatalf("Open(%s, %s): %v", snap.vault, snap.rev, err)
		}
		if timings.Verify <= 0 || timings.Write <= 0 || timings.Open <= 0 {
			t.Fatalf("expected positive timings, got %+v", timings)
		}

		entries, err := os.ReadDir(tmp)
		if err != nil || len(entries) != 1 {
			t.Fatalf("expected 1 private reader dir in %s, got %d (err=%v)", tmp, len(entries), err)
		}
		readerDir := filepath.Join(tmp, entries[0].Name())
		dirInfo, err := os.Stat(readerDir)
		if err != nil {
			t.Fatalf("stat reader dir: %v", err)
		}
		if dirInfo.Mode().Perm() != 0o700 {
			t.Fatalf("expected reader dir mode 0700, got %o", dirInfo.Mode().Perm())
		}
		files, err := os.ReadDir(readerDir)
		if err != nil || len(files) != 1 || files[0].Name() != readerDBFilename {
			t.Fatalf("expected only %s in reader dir, got %v (err=%v)", readerDBFilename, files, err)
		}
		dbInfo, err := os.Stat(filepath.Join(readerDir, readerDBFilename))
		if err != nil {
			t.Fatalf("stat reader db: %v", err)
		}
		if dbInfo.Mode().Perm() != 0o400 {
			t.Fatalf("expected reader db mode 0400, got %o", dbInfo.Mode().Perm())
		}

		for _, noteIdx := range []int{0, 1, count / 2, count - 1} {
			q, wantBody := Fixture(snap.vault, snap.rev, noteIdx)
			ids, err := r.Search(ctx, q)
			if err != nil {
				t.Fatalf("Search(%s/%s/%d): %v", snap.vault, snap.rev, noteIdx, err)
			}
			if len(ids) != 1 {
				t.Fatalf("expected 1 hit for %s/%s/%d, got %d", snap.vault, snap.rev, noteIdx, len(ids))
			}
			if strings.Contains(ids[0], "note-") || strings.Contains(ids[0], ".md") || strings.Contains(ids[0], "/") {
				t.Fatalf("note ID is not opaque: %q", ids[0])
			}
			gotBody, err := r.Note(ids[0])
			if err != nil {
				t.Fatalf("Note(%s/%s/%d): %v", snap.vault, snap.rev, noteIdx, err)
			}
			if !bytes.Equal(gotBody, wantBody) {
				t.Fatalf("body mismatch for %s/%s/%d", snap.vault, snap.rev, noteIdx)
			}

			gotBody[0] ^= 0xff
			gotAgain, err := r.Note(ids[0])
			if err != nil || !bytes.Equal(gotAgain, wantBody) {
				t.Fatalf("reader note bytes were mutated by caller")
			}

			other := built[(idx+1)%len(built)]
			otherQ, _ := Fixture(other.vault, other.rev, noteIdx)
			otherIDs, err := r.Search(ctx, otherQ)
			if err != nil {
				t.Fatalf("cross Search: %v", err)
			}
			if len(otherIDs) != 0 {
				t.Fatalf("expected 0 cross-snapshot hits for %s/%s querying %s/%s, got %d", snap.vault, snap.rev, other.vault, other.rev, len(otherIDs))
			}
		}

		broadIDs, err := r.Search(ctx, "Sentinel")
		if err != nil {
			t.Fatalf("broad Search: %v", err)
		}
		if len(broadIDs) != maxSearchResults {
			t.Fatalf("expected bounded %d broad hits for count=%d, got %d", maxSearchResults, count, len(broadIDs))
		}
		seenIDs := make(map[string]struct{}, len(broadIDs))
		for _, id := range broadIDs {
			if _, dup := seenIDs[id]; dup {
				t.Fatalf("duplicate note id in Search results: %q", id)
			}
			seenIDs[id] = struct{}{}
			if body, err := r.Note(id); err != nil || len(body) == 0 {
				t.Fatalf("Note(%q) failed: %v", id, err)
			}
		}

		rSecond, _, err := Open(ctx, snap.vault, snap.rev, snap.key, snap.ct)
		if err != nil {
			t.Fatalf("second Open: %v", err)
		}
		q0, _ := Fixture(snap.vault, snap.rev, 0)
		ids1, err := r.Search(ctx, q0)
		if err != nil || len(ids1) != 1 {
			t.Fatalf("first reader search: %v (%v)", err, ids1)
		}
		ids2, err := rSecond.Search(ctx, q0)
		if err != nil || len(ids2) != 1 {
			t.Fatalf("second reader search: %v (%v)", err, ids2)
		}
		if ids1[0] == ids2[0] {
			t.Fatalf("expected distinct server-issued opaque IDs across Open calls")
		}
		if _, err := rSecond.Note(ids1[0]); !errors.Is(err, ErrNoteNotFound) {
			t.Fatalf("expected ErrNoteNotFound for ID from another reader, got %v", err)
		}
		if err := rSecond.Close(); err != nil {
			t.Fatalf("close second reader: %v", err)
		}

		if err := r.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
		if err := r.Close(); err != nil {
			t.Fatalf("second Close should be idempotent: %v", err)
		}
		assertDirEmpty(t, tmp)

		if _, err := r.Search(ctx, q0); !errors.Is(err, ErrReaderClosed) {
			t.Fatalf("expected ErrReaderClosed from Search after Close, got %v", err)
		}
		if _, err := r.Note(ids1[0]); !errors.Is(err, ErrReaderClosed) {
			t.Fatalf("expected ErrReaderClosed from Note after Close, got %v", err)
		}
	}
}

func TestBuildIsolatesCLIEnvironmentAndCleansUpOnFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture CLI environment test uses /bin/sh")
	}
	poisonAmbientEnv(t)
	tmp := isolatedTempDir(t)
	probeFile := filepath.Join(t.TempDir(), "env.txt")

	fakeCLIDir := t.TempDir()
	fakeCLI := filepath.Join(fakeCLIDir, "fake-rzm")
	script := fmt.Sprintf("#!/bin/sh\nenv > %q\nexit 17\n", probeFile)
	if err := os.WriteFile(fakeCLI, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake CLI: %v", err)
	}

	_, _, err := Build(context.Background(), fakeCLI, "alpha", "r1", 2)
	if err == nil {
		t.Fatal("expected Build to fail when CLI exits nonzero")
	}
	assertDirEmpty(t, tmp)

	rawEnv, err := os.ReadFile(probeFile)
	if err != nil {
		t.Fatalf("read captured env: %v", err)
	}
	envMap := make(map[string]string)
	for _, line := range strings.Split(strings.TrimSpace(string(rawEnv)), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			envMap[k] = v
		}
	}

	for _, key := range []string{"OPENAI_API_KEY", "VOYAGE_API_KEY", "ATOMIC_RHIZOME_KEY", "AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY"} {
		if v, present := envMap[key]; present {
			t.Fatalf("ambient secret %s leaked into CLI env: %q", key, v)
		}
	}
	for _, dirKey := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "TMPDIR"} {
		v := envMap[dirKey]
		if !strings.HasPrefix(v, tmp+string(filepath.Separator)) {
			t.Fatalf("expected %s=%q inside disposable workspace under %q", dirKey, v, tmp)
		}
	}
	if envMap["RZM_SKIP_REPO_DELEGATE"] != "1" || envMap["RZM_RUNTIME_AUTOSTART"] != "0" {
		t.Fatalf("missing isolation flags in CLI env: %v", envMap)
	}

	if _, _, err := Build(context.Background(), "relative/rzm-cli", "alpha", "r1", 1); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for relative cliPath, got %v", err)
	}
	if _, _, err := Build(context.Background(), fakeCLIDir, "alpha", "r1", 1); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for directory cliPath, got %v", err)
	}
	if _, _, err := Build(context.Background(), fakeCLI, "alpha", "r1", 0); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for count=0, got %v", err)
	}
	if _, _, err := Build(context.Background(), fakeCLI, "alpha", "r1", maxNoteCount+1); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for oversized count, got %v", err)
	}
	if _, _, err := Build(context.Background(), fakeCLI, "../bad", "r1", 1); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for bad vault, got %v", err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := Build(cancelled, fakeCLI, "alpha", "r1", 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	assertDirEmpty(t, tmp)
}

func TestOpenRejectsTamperingSwapReplayTruncationAndOversize(t *testing.T) {
	cliPath := resolveTestCLI(t)
	tmp := isolatedTempDir(t)
	ctx := context.Background()

	key, ct, err := Build(ctx, cliPath, "alpha", "r1", 4)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	q0, body0 := Fixture("alpha", "r1", 0)
	keyHex := hex.EncodeToString(key[:])

	wrongKey := key
	wrongKey[0] ^= 0x01
	_, _, err = Open(ctx, "alpha", "r1", wrongKey, ct)
	if !errors.Is(err, ErrAuthenticationFailed) {
		t.Fatalf("wrong key: expected ErrAuthenticationFailed, got %v", err)
	}
	assertNoSecretLeak(t, err, keyHex, q0, string(body0))

	for _, tc := range []struct {
		name, vault, rev string
	}{
		{"swapped vault", "beta", "r1"},
		{"replayed revision", "alpha", "r2"},
		{"swapped both", "beta", "r2"},
	} {
		_, _, err := Open(ctx, tc.vault, tc.rev, key, ct)
		if !errors.Is(err, ErrAuthenticationFailed) {
			t.Fatalf("%s: expected ErrAuthenticationFailed, got %v", tc.name, err)
		}
	}

	var ambigKey Key
	ambigCT, err := encryptPlaintext("a", "bc", ambigKey, []byte("payload"))
	if err != nil {
		t.Fatalf("encryptPlaintext: %v", err)
	}
	if _, _, err := Open(ctx, "ab", "c", ambigKey, ambigCT); !errors.Is(err, ErrAuthenticationFailed) {
		t.Fatalf("AAD boundary collision: expected ErrAuthenticationFailed, got %v", err)
	}

	flipOffsets := []int{0, 4, 5, envelopeHeaderSize, len(ct) / 2, len(ct) - 1}
	for _, off := range flipOffsets {
		mut := bytes.Clone(ct)
		mut[off] ^= 0x80
		_, _, err := Open(ctx, "alpha", "r1", key, mut)
		if !errors.Is(err, ErrAuthenticationFailed) {
			t.Fatalf("bit flip at %d: expected ErrAuthenticationFailed, got %v", off, err)
		}
	}

	for _, n := range []int{0, 1, envelopeHeaderSize - 1, envelopeHeaderSize, minCiphertextBytes - 1, len(ct) - 1} {
		_, _, err := Open(ctx, "alpha", "r1", key, ct[:n])
		if !errors.Is(err, ErrAuthenticationFailed) {
			t.Fatalf("truncation to %d: expected ErrAuthenticationFailed, got %v", n, err)
		}
	}

	oversized := make([]byte, MaxCiphertextBytes+1)
	if _, _, err := Open(ctx, "alpha", "r1", key, oversized); !errors.Is(err, ErrOversizedCiphertext) {
		t.Fatalf("oversized ciphertext: expected ErrOversizedCiphertext, got %v", err)
	}

	r, _, err := Open(ctx, "alpha", "r1", key, ct)
	if err != nil {
		t.Fatalf("Open valid: %v", err)
	}
	defer func() { _ = r.Close() }()

	for _, badID := range []string{"", "unknown", "../etc/passwd", "/etc/passwd", "notes/00/note-00000.md", strings.Repeat("a", 200)} {
		_, err := r.Note(badID)
		if !errors.Is(err, ErrNoteNotFound) {
			t.Fatalf("Note(%q): expected ErrNoteNotFound, got %v", badID, err)
		}
		assertNoSecretLeak(t, err, badID, q0)
	}

	longQuery := strings.Repeat("x", maxQueryBytes+1)
	for _, badQuery := range []string{"", "   \t\n", longQuery} {
		_, err := r.Search(ctx, badQuery)
		if !errors.Is(err, ErrInvalidQuery) {
			t.Fatalf("Search(len=%d): expected ErrInvalidQuery, got %v", len(badQuery), err)
		}
		if len(badQuery) > 10 {
			assertNoSecretLeak(t, err, badQuery)
		}
	}

	for _, safeQuery := range []string{"!!!", `NOT * "unterminated NEAR/5 ()`} {
		ids, err := r.Search(ctx, safeQuery)
		if err != nil {
			t.Fatalf("Search(%q) unexpected error: %v", safeQuery, err)
		}
		if len(ids) > maxSearchResults {
			t.Fatalf("Search(%q) exceeded bound: %d", safeQuery, len(ids))
		}
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := Open(cancelled, "alpha", "r1", key, ct); !errors.Is(err, context.Canceled) {
		t.Fatalf("Open(cancelled): expected context.Canceled, got %v", err)
	}
	if _, err := r.Search(cancelled, q0); !errors.Is(err, context.Canceled) {
		t.Fatalf("Search(cancelled): expected context.Canceled, got %v", err)
	}
	var nilReader *Reader
	if err := nilReader.Close(); err != nil {
		t.Fatalf("nil Reader.Close(): %v", err)
	}
	if _, err := nilReader.Search(ctx, q0); !errors.Is(err, ErrReaderClosed) {
		t.Fatalf("nil Reader.Search(): expected ErrReaderClosed, got %v", err)
	}
	if _, err := nilReader.Note("n_00"); !errors.Is(err, ErrReaderClosed) {
		t.Fatalf("nil Reader.Note(): expected ErrReaderClosed, got %v", err)
	}

	if err := r.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	assertDirEmpty(t, tmp)
}

func makeMinimalStandaloneSQLiteHeader() []byte {
	db := make([]byte, sqliteHeaderSize)
	copy(db, sqliteHeaderMagic)
	db[18] = 1
	db[19] = 1
	return db
}

func rawEncodePayload(vault, rev string, dbBytes []byte, dbSum [32]byte, noteCount uint32, rawNotes []byte) []byte {
	out := make([]byte, 0, 128+len(dbBytes)+len(rawNotes))
	out = append(out, payloadMagic...)
	out = append(out, payloadVersion)
	out = binary.BigEndian.AppendUint32(out, uint32(len(vault)))
	out = append(out, vault...)
	out = binary.BigEndian.AppendUint32(out, uint32(len(rev)))
	out = append(out, rev...)
	out = binary.BigEndian.AppendUint32(out, uint32(len(dbBytes)))
	out = append(out, dbSum[:]...)
	out = append(out, dbBytes...)
	out = binary.BigEndian.AppendUint32(out, noteCount)
	out = append(out, rawNotes...)
	return out
}

func appendRawNote(dst []byte, p string, body []byte, sum [32]byte) []byte {
	dst = binary.BigEndian.AppendUint32(dst, uint32(len(p)))
	dst = append(dst, p...)
	dst = binary.BigEndian.AppendUint32(dst, uint32(len(body)))
	dst = append(dst, sum[:]...)
	dst = append(dst, body...)
	return dst
}

func TestOpenRejectsValidlySealedMalformedPayloads(t *testing.T) {
	tmp := isolatedTempDir(t)
	ctx := context.Background()
	var key Key
	key[0] = 0x42

	validDB := makeMinimalStandaloneSQLiteHeader()
	validDBSum := sha256.Sum256(validDB)
	body := []byte("# Note\n\nhello\n")
	bodySum := sha256.Sum256(body)
	validOneNote := appendRawNote(nil, "notes/00/note-00000.md", body, bodySum)

	walDB := bytes.Clone(validDB)
	walDB[18] = 2
	walDB[19] = 2
	walDBSum := sha256.Sum256(walDB)

	nonSQLite := bytes.Repeat([]byte("A"), sqliteHeaderSize)
	nonSQLiteSum := sha256.Sum256(nonSQLite)

	badDBSum := validDBSum
	badDBSum[0] ^= 0xff

	badBodySum := bodySum
	badBodySum[0] ^= 0xff

	dupExact := appendRawNote(bytes.Clone(validOneNote), "notes/00/note-00000.md", body, bodySum)
	dupCase := appendRawNote(bytes.Clone(validOneNote), "notes/00/Note-00000.md", body, bodySum)

	cases := []struct {
		name      string
		plaintext []byte
	}{
		{
			name:      "bad payload magic",
			plaintext: []byte("XXXX\x01"),
		},
		{
			name:      "bad payload version",
			plaintext: []byte(payloadMagic + "\x02"),
		},
		{
			name:      "inner vault mismatch",
			plaintext: rawEncodePayload("beta", "r1", validDB, validDBSum, 1, validOneNote),
		},
		{
			name:      "inner revision mismatch",
			plaintext: rawEncodePayload("alpha", "r2", validDB, validDBSum, 1, validOneNote),
		},
		{
			name:      "non-sqlite header",
			plaintext: rawEncodePayload("alpha", "r1", nonSQLite, nonSQLiteSum, 1, validOneNote),
		},
		{
			name:      "wal mode sqlite header",
			plaintext: rawEncodePayload("alpha", "r1", walDB, walDBSum, 1, validOneNote),
		},
		{
			name:      "db sha256 mismatch",
			plaintext: rawEncodePayload("alpha", "r1", validDB, badDBSum, 1, validOneNote),
		},
		{
			name:      "zero notes",
			plaintext: rawEncodePayload("alpha", "r1", validDB, validDBSum, 0, nil),
		},
		{
			name:      "excessive note count",
			plaintext: rawEncodePayload("alpha", "r1", validDB, validDBSum, 0xffffffff, validOneNote),
		},
		{
			name:      "duplicate exact note path",
			plaintext: rawEncodePayload("alpha", "r1", validDB, validDBSum, 2, dupExact),
		},
		{
			name:      "duplicate case-folded note path",
			plaintext: rawEncodePayload("alpha", "r1", validDB, validDBSum, 2, dupCase),
		},
		{
			name:      "traversal note path",
			plaintext: rawEncodePayload("alpha", "r1", validDB, validDBSum, 1, appendRawNote(nil, "../escape.md", body, bodySum)),
		},
		{
			name:      "absolute note path",
			plaintext: rawEncodePayload("alpha", "r1", validDB, validDBSum, 1, appendRawNote(nil, "/etc/passwd.md", body, bodySum)),
		},
		{
			name:      "backslash note path",
			plaintext: rawEncodePayload("alpha", "r1", validDB, validDBSum, 1, appendRawNote(nil, `notes\a.md`, body, bodySum)),
		},
		{
			name:      "non-markdown extension",
			plaintext: rawEncodePayload("alpha", "r1", validDB, validDBSum, 1, appendRawNote(nil, "notes/00/note-00000.txt", body, bodySum)),
		},
		{
			name:      "oversized note path",
			plaintext: rawEncodePayload("alpha", "r1", validDB, validDBSum, 1, appendRawNote(nil, strings.Repeat("a", maxPathBytes)+".md", body, bodySum)),
		},
		{
			name:      "note sha256 mismatch",
			plaintext: rawEncodePayload("alpha", "r1", validDB, validDBSum, 1, appendRawNote(nil, "notes/00/note-00000.md", body, badBodySum)),
		},
		{
			name:      "trailing garbage bytes",
			plaintext: append(rawEncodePayload("alpha", "r1", validDB, validDBSum, 1, validOneNote), 0xde, 0xad),
		},
		{
			name:      "truncated note body",
			plaintext: rawEncodePayload("alpha", "r1", validDB, validDBSum, 1, validOneNote[:len(validOneNote)-3]),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ct, err := encryptPlaintext("alpha", "r1", key, tc.plaintext)
			if err != nil {
				t.Fatalf("encryptPlaintext: %v", err)
			}
			r, _, err := Open(ctx, "alpha", "r1", key, ct)
			if r != nil {
				_ = r.Close()
				t.Fatal("expected nil reader")
			}
			if !errors.Is(err, ErrInvalidPayload) {
				t.Fatalf("expected ErrInvalidPayload, got %v", err)
			}
			assertDirEmpty(t, tmp)
		})
	}
}

func mutateStandaloneDB(t *testing.T, dbBytes []byte, statements ...string) []byte {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "mut.sqlite")
	if err := os.WriteFile(dbPath, dbBytes, 0o600); err != nil {
		t.Fatalf("write temp db: %v", err)
	}
	dsn := sqliteutil.DSNWithOptions(dbPath, sqliteutil.DSNOptions{ExistingWrite: true})
	db, err := sqliteutil.OpenDSN(dsn, sqliteutil.Options{MaxOpenConns: 1, MaxIdleConns: 1})
	if err != nil {
		t.Fatalf("open temp db: %v", err)
	}
	for _, stmt := range statements {
		if _, err := db.ExecContext(context.Background(), stmt); err != nil {
			_ = db.Close()
			t.Fatalf("exec %q: %v", stmt, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close mutated db: %v", err)
	}
	if err := checkpointStandaloneDB(context.Background(), dbPath); err != nil {
		t.Fatalf("re-checkpoint mutated db: %v", err)
	}
	out, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatalf("read mutated db: %v", err)
	}
	return out
}

func decodeBuildOutput(t *testing.T, vault, rev string, key Key, ct []byte) ([]byte, []sourceNote) {
	t.Helper()
	pt, err := decryptCiphertext(vault, rev, key, ct)
	if err != nil {
		t.Fatalf("decryptCiphertext: %v", err)
	}
	dec, err := decodePayload(vault, rev, pt)
	if err != nil {
		t.Fatalf("decodePayload: %v", err)
	}
	notes := make([]sourceNote, len(dec.notes))
	for i, n := range dec.notes {
		notes[i] = sourceNote{path: n.path, body: bytes.Clone(n.body), sha256: n.sha256}
	}
	return bytes.Clone(dec.dbBytes), notes
}

func TestOpenRejectsMixedRevisionsAndCorruptOrIncompatibleDB(t *testing.T) {
	cliPath := resolveTestCLI(t)
	tmp := isolatedTempDir(t)
	ctx := context.Background()

	const count = 6
	keyR1, ctR1, err := Build(ctx, cliPath, "alpha", "r1", count)
	if err != nil {
		t.Fatalf("Build r1: %v", err)
	}
	keyR2, ctR2, err := Build(ctx, cliPath, "alpha", "r2", count)
	if err != nil {
		t.Fatalf("Build r2: %v", err)
	}
	dbR1, notesR1 := decodeBuildOutput(t, "alpha", "r1", keyR1, ctR1)
	_, notesR2 := decodeBuildOutput(t, "alpha", "r2", keyR2, ctR2)

	tamperedNotes := append([]sourceNote(nil), notesR1...)
	modBody := append(bytes.Clone(tamperedNotes[0].body), '\n')
	tamperedNotes[0].body = modBody
	tamperedNotes[0].sha256 = sha256.Sum256(modBody)

	extraBody := []byte("# Extra\n")
	extraNotes := append(append([]sourceNote(nil), notesR1...), sourceNote{
		path:   "notes/99/extra.md",
		body:   extraBody,
		sha256: sha256.Sum256(extraBody),
	})

	corruptDB := bytes.Clone(dbR1)
	for off := 4096; off < len(corruptDB) && off < 4096*16; off += 4096 {
		for j := 0; j < 64 && off+j < len(corruptDB); j++ {
			corruptDB[off+j] ^= 0xaa
		}
	}

	cases := []struct {
		name           string
		db             []byte
		notes          []sourceNote
		wantFutureType bool
	}{
		{
			name:  "empty lexical index",
			db:    mutateStandaloneDB(t, dbR1, `DELETE FROM intel_fts`),
			notes: notesR1,
		}, {
			name:  "mixed revisions",
			db:    dbR1,
			notes: notesR2,
		},
		{
			name:  "modified note body",
			db:    dbR1,
			notes: tamperedNotes,
		},
		{
			name:  "missing note from payload",
			db:    dbR1,
			notes: notesR1[:count-1],
		},
		{
			name:  "extra unindexed note in payload",
			db:    dbR1,
			notes: extraNotes,
		},
		{
			name:  "stale projection status",
			db:    mutateStandaloneDB(t, dbR1, `UPDATE note_projection_state SET status = 'stale'`),
			notes: notesR1,
		},
		{
			name:  "unready metadata state",
			db:    mutateStandaloneDB(t, dbR1, `UPDATE note_metadata_state SET ready = 0`),
			notes: notesR1,
		},
		{
			name:           "incompatible future schema",
			db:             mutateStandaloneDB(t, dbR1, `UPDATE rzm_migration_state SET version = 999999 WHERE domain = 'intel'`),
			notes:          notesR1,
			wantFutureType: true,
		},
		{
			name:  "missing schema validation proof",
			db:    mutateStandaloneDB(t, dbR1, `DELETE FROM rzm_migration_validation WHERE domain = 'intel'`),
			notes: notesR1,
		},
		{
			name:  "corrupt interior sqlite pages",
			db:    corruptDB,
			notes: notesR1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			k, ct, err := sealPayload("alpha", "r1", tc.db, tc.notes)
			if err != nil {
				t.Fatalf("sealPayload: %v", err)
			}
			r, _, err := Open(ctx, "alpha", "r1", k, ct)
			if r != nil {
				_ = r.Close()
				t.Fatal("expected nil reader")
			}
			if !errors.Is(err, ErrDatabaseMismatch) {
				t.Fatalf("expected ErrDatabaseMismatch, got %v", err)
			}
			if tc.wantFutureType {
				var futureErr *migration.ErrFutureSchema
				if !errors.As(err, &futureErr) {
					t.Fatalf("expected ErrFutureSchema, got %v", err)
				}
			}
			assertDirEmpty(t, tmp)
		})
	}
}

func TestReaderConcurrencyAndCloseDrain(t *testing.T) {
	cliPath := resolveTestCLI(t)
	tmp := isolatedTempDir(t)
	ctx := context.Background()

	const count = 40
	key, ct, err := Build(ctx, cliPath, "beta", "r2", count)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	r, _, err := Open(ctx, "beta", "r2", key, ct)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	const workers = 12
	var successes atomic.Int64
	var closedErrors atomic.Int64
	errCh := make(chan error, workers)
	var wg sync.WaitGroup
	start := make(chan struct{})

	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			<-start
			for iter := 0; iter < 50; iter++ {
				idx := (worker*13 + iter) % count
				q, wantBody := Fixture("beta", "r2", idx)
				ids, err := r.Search(ctx, q)
				if errors.Is(err, ErrReaderClosed) {
					closedErrors.Add(1)
					return
				}
				if err != nil {
					errCh <- fmt.Errorf("worker %d search: %w", worker, err)
					return
				}
				if len(ids) != 1 {
					errCh <- fmt.Errorf("worker %d expected 1 hit, got %d", worker, len(ids))
					return
				}
				gotBody, err := r.Note(ids[0])
				if errors.Is(err, ErrReaderClosed) {
					closedErrors.Add(1)
					return
				}
				if err != nil {
					errCh <- fmt.Errorf("worker %d note: %w", worker, err)
					return
				}
				if !bytes.Equal(gotBody, wantBody) {
					errCh <- fmt.Errorf("worker %d body mismatch at %d", worker, idx)
					return
				}
				successes.Add(1)
			}
		}(w)
	}

	close(start)
	for successes.Load() < 24 {
		time.Sleep(time.Millisecond)
	}
	var closeWG sync.WaitGroup
	for c := 0; c < 4; c++ {
		closeWG.Add(1)
		go func() {
			defer closeWG.Done()
			if err := r.Close(); err != nil {
				errCh <- fmt.Errorf("Close: %w", err)
			}
		}()
	}
	closeWG.Wait()
	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatal(err)
	}
	if successes.Load() == 0 {
		t.Fatal("expected successful concurrent reads before Close")
	}
	assertDirEmpty(t, tmp)
}

func TestBuildAndOpen4000Notes(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping 4000-note integration test in -short mode")
	}
	cliPath := resolveTestCLI(t)
	poisonAmbientEnv(t)
	tmp := isolatedTempDir(t)
	ctx := context.Background()

	const count = 4000
	buildStart := time.Now()
	key, ct, err := Build(ctx, cliPath, "alpha", "r1", count)
	if err != nil {
		t.Fatalf("Build 4000 notes: %v", err)
	}
	buildDur := time.Since(buildStart)
	assertDirEmpty(t, tmp)
	if len(ct) > MaxCiphertextBytes {
		t.Fatalf("4000-note ciphertext %d exceeds %d", len(ct), MaxCiphertextBytes)
	}

	r, timings, err := Open(ctx, "alpha", "r1", key, ct)
	if err != nil {
		t.Fatalf("Open 4000 notes: %v", err)
	}
	defer func() {
		if err := r.Close(); err != nil {
			t.Errorf("Close 4000-note reader: %v", err)
		}
		assertDirEmpty(t, tmp)
	}()

	probeStart := time.Now()
	probeIndices := []int{0, 1, 63, 64, 1337, 2000, 3998, 3999}
	for _, idx := range probeIndices {
		q, wantBody := Fixture("alpha", "r1", idx)
		ids, err := r.Search(ctx, q)
		if err != nil {
			t.Fatalf("Search(%d): %v", idx, err)
		}
		if len(ids) != 1 {
			t.Fatalf("Search(%d): expected 1 hit, got %d", idx, len(ids))
		}
		gotBody, err := r.Note(ids[0])
		if err != nil {
			t.Fatalf("Note(%d): %v", idx, err)
		}
		if !bytes.Equal(gotBody, wantBody) {
			t.Fatalf("Note(%d) body mismatch", idx)
		}
	}
	probeDur := time.Since(probeStart)

	broadIDs, err := r.Search(ctx, "architecture")
	if err != nil {
		t.Fatalf("broad Search(architecture): %v", err)
	}
	if len(broadIDs) != maxSearchResults {
		t.Fatalf("expected %d bounded hits for architecture, got %d", maxSearchResults, len(broadIDs))
	}

	t.Logf(
		"4000-note run: ciphertext=%d bytes (%.2f MiB), build=%s, open.verify=%s, open.write=%s, open.open=%s, 8-probes=%s",
		len(ct), float64(len(ct))/(1024*1024), buildDur, timings.Verify, timings.Write, timings.Open, probeDur,
	)
}
