package snapshot

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readindex"
)

const offlineVaultConfig = `notes:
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

const maxCLIDiagnosticBytes = 4096

type limitedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	origLen := len(p)
	remain := b.limit - b.buf.Len()
	if remain > 0 {
		if len(p) > remain {
			p = p[:remain]
		}
		_, _ = b.buf.Write(p)
	}
	return origLen, nil
}

func (b *limitedBuffer) String() string {
	return strings.TrimSpace(b.buf.String())
}

func sanitizeCLIDiagnostic(raw string) string {
	const maxDetail = 240
	var last string
	for _, line := range strings.Split(raw, "\n") {
		if idx := strings.LastIndexByte(line, '\r'); idx >= 0 {
			line = line[idx+1:]
		}
		line = strings.TrimSpace(line)
		if line == "" || strings.Contains(line, "rzms") {
			continue
		}
		last = line
	}
	if len(last) > maxDetail {
		return last[:maxDetail]
	}
	return last
}

// Build generates count deterministic synthetic notes for (vault, revision),
// indexes them offline using the absolute cliPath binary in an isolated
// disposable workspace, checkpoints and verifies the standalone SQLite index,
// seals the payload with a fresh random AES-256-GCM key and nonce, and removes
// the workspace before returning.
func Build(ctx context.Context, cliPath, vault, revision string, count int) (Key, []byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return Key{}, nil, err
	}
	if err := validateLabel(vault); err != nil {
		return Key{}, nil, fmt.Errorf("%w: vault", err)
	}
	if err := validateLabel(revision); err != nil {
		return Key{}, nil, fmt.Errorf("%w: revision", err)
	}
	if count <= 0 || count > maxNoteCount {
		return Key{}, nil, fmt.Errorf("%w: count must be in [1, %d]", ErrInvalidInput, maxNoteCount)
	}
	if err := validateCLIPath(cliPath); err != nil {
		return Key{}, nil, err
	}

	workDir, err := os.MkdirTemp("", "cloudproto-build-*")
	if err != nil {
		return Key{}, nil, fmt.Errorf("snapshot: create build workspace: %w", err)
	}
	if err := os.Chmod(workDir, 0o700); err != nil {
		_ = os.RemoveAll(workDir)
		return Key{}, nil, fmt.Errorf("snapshot: secure build workspace: %w", err)
	}
	removed := false
	defer func() {
		if !removed {
			_ = os.RemoveAll(workDir)
		}
	}()

	vaultDir := filepath.Join(workDir, "vault")
	rhizomeDir := filepath.Join(vaultDir, ".rhizome")
	homeDir := filepath.Join(workDir, "home")
	xdgConfig := filepath.Join(workDir, "xdg", "config")
	xdgCache := filepath.Join(workDir, "xdg", "cache")
	xdgData := filepath.Join(workDir, "xdg", "data")
	xdgState := filepath.Join(workDir, "xdg", "state")
	tmpDir := filepath.Join(workDir, "tmp")

	for _, dir := range []string{vaultDir, rhizomeDir, homeDir, xdgConfig, xdgCache, xdgData, xdgState, tmpDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return Key{}, nil, fmt.Errorf("snapshot: create workspace subdir: %w", err)
		}
	}

	configPath := filepath.Join(rhizomeDir, "config.yml")
	if err := os.WriteFile(configPath, []byte(offlineVaultConfig), 0o600); err != nil {
		return Key{}, nil, fmt.Errorf("snapshot: write vault config: %w", err)
	}

	notes, err := writeFixtureNotes(vaultDir, vault, revision, count)
	if err != nil {
		return Key{}, nil, err
	}

	cmd := exec.CommandContext(ctx, cliPath, "index", "--rebuild")
	cmd.Dir = vaultDir
	cmd.Env = isolatedCLIEnv(homeDir, xdgConfig, xdgCache, xdgData, xdgState, tmpDir)
	detachCommandTerminal(cmd)
	cmd.Stdout = io.Discard
	stderr := limitedBuffer{limit: maxCLIDiagnosticBytes}
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		detail := sanitizeCLIDiagnostic(stderr.String())
		if detail != "" {
			return Key{}, nil, fmt.Errorf("snapshot: offline index failed: %w (%s)", err, detail)
		}
		return Key{}, nil, fmt.Errorf("snapshot: offline index failed: %w", err)
	}

	dbPath := filepath.Join(rhizomeDir, "db.sqlite")
	if err := checkpointStandaloneDB(ctx, dbPath); err != nil {
		return Key{}, nil, err
	}

	dbBytes, err := readBoundedStandaloneDB(dbPath)
	if err != nil {
		return Key{}, nil, err
	}

	verifyDir := filepath.Join(workDir, "verify")
	if err := os.MkdirAll(verifyDir, 0o700); err != nil {
		return Key{}, nil, fmt.Errorf("snapshot: create verify dir: %w", err)
	}
	verifyDBPath := filepath.Join(verifyDir, readerDBFilename)
	if err := writeReadOnlyFile(verifyDBPath, dbBytes); err != nil {
		return Key{}, nil, fmt.Errorf("snapshot: write verify database: %w", err)
	}

	if err := verifyStandaloneCopy(ctx, verifyDBPath, vault, revision, notes); err != nil {
		return Key{}, nil, err
	}

	key, ciphertext, err := sealPayload(vault, revision, dbBytes, notes)
	if err != nil {
		return Key{}, nil, err
	}

	if err := os.RemoveAll(workDir); err != nil {
		return Key{}, nil, fmt.Errorf("snapshot: remove build workspace: %w", err)
	}
	removed = true
	return key, ciphertext, nil
}

func validateCLIPath(cliPath string) error {
	if cliPath == "" || !filepath.IsAbs(cliPath) {
		return fmt.Errorf("%w: cliPath must be absolute", ErrInvalidInput)
	}
	info, err := os.Stat(cliPath)
	if err != nil {
		return fmt.Errorf("%w: cliPath unavailable: %w", ErrInvalidInput, err)
	}
	if info.IsDir() || info.Mode().Perm()&0o111 == 0 {
		return fmt.Errorf("%w: cliPath must be an executable file", ErrInvalidInput)
	}
	return nil
}

func isolatedCLIEnv(homeDir, xdgConfig, xdgCache, xdgData, xdgState, tmpDir string) []string {
	return []string{
		"HOME=" + homeDir,
		"XDG_CONFIG_HOME=" + xdgConfig,
		"XDG_CACHE_HOME=" + xdgCache,
		"XDG_DATA_HOME=" + xdgData,
		"XDG_STATE_HOME=" + xdgState,
		"TMPDIR=" + tmpDir,
		"PATH=/usr/bin:/bin",
		"RZM_SKIP_REPO_DELEGATE=1",
		"RZM_RUNTIME_AUTOSTART=0",
		"NO_COLOR=1",
	}
}

func writeFixtureNotes(vaultDir, vault, revision string, count int) ([]sourceNote, error) {
	bucketCount := min(count, 64)
	for b := 0; b < bucketCount; b++ {
		dir := filepath.Join(vaultDir, "notes", fmt.Sprintf("%02d", b))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("snapshot: create notes dir: %w", err)
		}
	}

	notes := make([]sourceNote, count)
	for i := 0; i < count; i++ {
		_, note := fixtureNote(vault, revision, i)
		notes[i] = note
		fullPath := filepath.Join(vaultDir, filepath.FromSlash(note.path))
		if err := os.WriteFile(fullPath, note.body, 0o600); err != nil {
			return nil, fmt.Errorf("snapshot: write fixture note: %w", err)
		}
	}
	return notes, nil
}

func checkpointStandaloneDB(ctx context.Context, dbPath string) error {
	dsn := sqliteutil.DSNWithOptions(dbPath, sqliteutil.DSNOptions{
		ExistingWrite: true,
		TxLockMode:    sqliteutil.TxLockExclusive,
	})
	db, err := sqliteutil.OpenDSN(dsn, sqliteutil.Options{MaxOpenConns: 1, MaxIdleConns: 1})
	if err != nil {
		return fmt.Errorf("snapshot: open indexed database for checkpoint: %w", err)
	}

	checkpointErr := func() error {
		conn, err := db.Conn(ctx)
		if err != nil {
			return fmt.Errorf("snapshot: acquire checkpoint connection: %w", err)
		}
		defer func() { _ = conn.Close() }()

		var busy, logFrames, checkpointed int
		if err := conn.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logFrames, &checkpointed); err != nil {
			return fmt.Errorf("snapshot: wal checkpoint: %w", err)
		}
		if busy != 0 || logFrames != checkpointed {
			return fmt.Errorf("%w: incomplete WAL checkpoint (busy=%d log=%d checkpointed=%d)", ErrDatabaseMismatch, busy, logFrames, checkpointed)
		}

		var mode string
		if err := conn.QueryRowContext(ctx, `PRAGMA journal_mode=DELETE`).Scan(&mode); err != nil {
			return fmt.Errorf("snapshot: switch journal mode: %w", err)
		}
		if !strings.EqualFold(strings.TrimSpace(mode), "delete") {
			return fmt.Errorf("%w: expected DELETE journal mode, got %q", ErrDatabaseMismatch, mode)
		}
		return nil
	}()

	closeErr := db.Close()
	if err := errors.Join(checkpointErr, closeErr); err != nil {
		return err
	}

	if _, err := os.Stat(dbPath + "-wal"); err == nil {
		return fmt.Errorf("%w: outstanding WAL file remains after checkpoint", ErrDatabaseMismatch)
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("snapshot: stat WAL sidecar: %w", err)
	}
	return nil
}

func readBoundedStandaloneDB(dbPath string) ([]byte, error) {
	info, err := os.Stat(dbPath)
	if err != nil {
		return nil, fmt.Errorf("snapshot: stat indexed database: %w", err)
	}
	if info.Size() < sqliteHeaderSize {
		return nil, fmt.Errorf("%w: indexed database shorter than SQLite header", ErrInvalidPayload)
	}
	if info.Size() > maxPlaintextBytes {
		return nil, ErrOversizedCiphertext
	}
	dbBytes, err := os.ReadFile(dbPath)
	if err != nil {
		return nil, fmt.Errorf("snapshot: read indexed database: %w", err)
	}
	if err := validateStandaloneSQLiteHeader(dbBytes); err != nil {
		return nil, err
	}
	return dbBytes, nil
}

func verifyStandaloneCopy(ctx context.Context, verifyDBPath, vault, revision string, notes []sourceNote) error {
	st, err := readindex.OpenReadOnlyExisting(verifyDBPath, ctx, sqliteutil.Options{MaxOpenConns: 1, MaxIdleConns: 1})
	if err != nil {
		return fmt.Errorf("%w: open standalone copy: %w", ErrDatabaseMismatch, err)
	}
	defer func() { _ = st.Close() }()

	expected := make(map[string]noteExpectation, len(notes))
	for _, n := range notes {
		expected[n.path] = noteExpectation{
			sha256Hex: hex.EncodeToString(n.sha256[:]),
			size:      int64(len(n.body)),
		}
	}
	if err := verifyDatabaseAgainstNotes(ctx, st, expected); err != nil {
		return err
	}

	return verifyLexicalHits(ctx, st, vault, revision, len(notes))
}

func verifyLexicalHits(ctx context.Context, st *readindex.Index, vault, revision string, count int) error {
	probeIndices := []int{0}
	if count > 2 {
		probeIndices = append(probeIndices, count/2)
	}
	if count > 1 {
		probeIndices = append(probeIndices, count-1)
	}
	for _, idx := range probeIndices {
		query := fixtureQuery(vault, revision, idx)
		rows, err := st.SearchNoteFTS(ctx, query, 10)
		if err != nil {
			return fmt.Errorf("%w: lexical verification query failed: %w", ErrDatabaseMismatch, err)
		}
		unique := make(map[string]struct{}, len(rows))
		for _, row := range rows {
			unique[row.Path] = struct{}{}
		}
		if len(unique) != 1 {
			return fmt.Errorf("%w: expected 1 unique lexical hit at index %d, got %d", ErrDatabaseMismatch, idx, len(unique))
		}
		if _, ok := unique[fixturePath(idx)]; !ok {
			return fmt.Errorf("%w: lexical hit path mismatch at index %d", ErrDatabaseMismatch, idx)
		}
	}
	return nil
}

// WritePrivateFile creates a mode 0600 snapshot artifact and removes it on write or close failure.
func WritePrivateFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}
