package snapshot

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/atomicobject/rhizome/pkg/markdownsyntax/sectionparse"
	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	"github.com/atomicobject/rhizome/pkg/store"
	"github.com/mattn/go-sqlite3"
)

type validatedManifestEntry struct {
	path     string
	sha256   [32]byte
	stableID [stableIDSize]byte
}

// ReadManifestFile reads and strictly parses a JSON manifest file from disk.
func ReadManifestFile(manifestPath string) ([]ManifestEntry, error) {
	if strings.TrimSpace(manifestPath) == "" {
		return nil, fmt.Errorf("%w: manifest path is required", ErrInvalidInput)
	}
	f, err := os.Open(manifestPath)
	if err != nil {
		return nil, fmt.Errorf("snapshot: open manifest: %w", err)
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("snapshot: stat manifest: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: manifest must be a regular file", ErrInvalidInput)
	}
	if info.Size() > maxManifestFileBytes {
		return nil, fmt.Errorf("%w: manifest exceeds size limit", ErrInvalidInput)
	}

	raw, err := io.ReadAll(io.LimitReader(f, maxManifestFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("snapshot: read manifest: %w", err)
	}
	if len(raw) > maxManifestFileBytes {
		return nil, fmt.Errorf("%w: manifest exceeds size limit", ErrInvalidInput)
	}
	return ParseManifest(raw)
}

// ParseManifest strictly parses and validates a JSON array of ManifestEntry values.
func ParseManifest(raw []byte) ([]ManifestEntry, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '[' {
		return nil, fmt.Errorf("%w: manifest must be a JSON array", ErrInvalidInput)
	}

	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	var entries []ManifestEntry
	if err := dec.Decode(&entries); err != nil {
		return nil, fmt.Errorf("%w: parse manifest JSON: %v", ErrInvalidInput, err)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: unexpected trailing manifest content", ErrInvalidInput)
	}
	if entries == nil {
		return nil, fmt.Errorf("%w: manifest must be a JSON array", ErrInvalidInput)
	}
	if _, err := validateManifestEntries(entries); err != nil {
		return nil, err
	}
	return entries, nil
}

func validateManifestEntries(entries []ManifestEntry) ([]validatedManifestEntry, error) {
	if len(entries) > maxNoteCount {
		return nil, fmt.Errorf("%w: manifest note count exceeds limit", ErrInvalidInput)
	}

	seenPaths := make(map[string]struct{}, len(entries))
	seenIDs := make(map[[stableIDSize]byte]struct{}, len(entries))
	validated := make([]validatedManifestEntry, 0, len(entries))

	for i, entry := range entries {
		if err := validateProjectionNotePath(entry.Path); err != nil {
			return nil, fmt.Errorf("%w: manifest entry %d path invalid", ErrInvalidInput, i)
		}
		lowerPath := strings.ToLower(entry.Path)
		if _, dup := seenPaths[lowerPath]; dup {
			return nil, fmt.Errorf("%w: duplicate manifest note path %q", ErrInvalidInput, entry.Path)
		}
		seenPaths[lowerPath] = struct{}{}

		var sum [32]byte
		if err := decodeLowerHexExact(entry.SHA256, sum[:]); err != nil {
			return nil, fmt.Errorf("%w: manifest entry %d sha256 must be 64 lowercase hex chars", ErrInvalidInput, i)
		}
		var stableID [stableIDSize]byte
		if err := decodeLowerHexExact(entry.ID, stableID[:]); err != nil {
			return nil, fmt.Errorf("%w: manifest entry %d id must be 32 lowercase hex chars", ErrInvalidInput, i)
		}
		if _, dup := seenIDs[stableID]; dup {
			return nil, fmt.Errorf("%w: duplicate manifest stable id", ErrInvalidInput)
		}
		seenIDs[stableID] = struct{}{}

		validated = append(validated, validatedManifestEntry{
			path:     entry.Path,
			sha256:   sum,
			stableID: stableID,
		})
	}

	sort.Slice(validated, func(i, j int) bool {
		return validated[i].path < validated[j].path
	})
	return validated, nil
}

// SealProjection takes a consistent online SQLite backup of a live trusted rzm
// projection at rootDir/.rhizome/db.sqlite, verifies the detached read-only
// backup (schema proof, integrity, exact metadata/content equality, and
// positive lexical completeness without synthetic assumptions) against the
// pinned regular Markdown files described by manifest, and seals a v2 payload
// carrying each note's stable manifest identity.
func SealProjection(ctx context.Context, rootDir, vault, revision string, manifest []ManifestEntry) (Key, []byte, error) {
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
	if strings.TrimSpace(rootDir) == "" {
		return Key{}, nil, fmt.Errorf("%w: root directory is required", ErrInvalidInput)
	}

	entries, err := validateManifestEntries(manifest)
	if err != nil {
		return Key{}, nil, err
	}

	srcDBPath, notes, err := loadProjectionInputs(ctx, rootDir, entries)
	if err != nil {
		return Key{}, nil, err
	}

	workDir, err := os.MkdirTemp("", "cloudproto-seal-*")
	if err != nil {
		return Key{}, nil, fmt.Errorf("snapshot: create seal workspace: %w", err)
	}
	if err := os.Chmod(workDir, 0o700); err != nil {
		_ = os.RemoveAll(workDir)
		return Key{}, nil, fmt.Errorf("snapshot: secure seal workspace: %w", err)
	}
	removed := false
	defer func() {
		if !removed {
			_ = os.RemoveAll(workDir)
		}
	}()

	backupPath := filepath.Join(workDir, "backup.sqlite")
	if err := backupLiveSQLiteDB(ctx, srcDBPath, backupPath); err != nil {
		return Key{}, nil, err
	}

	dbBytes, err := readBoundedStandaloneDB(backupPath)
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

	if err := verifyStandaloneCopyV2(ctx, verifyDBPath, notes); err != nil {
		return Key{}, nil, err
	}

	key, ciphertext, err := sealPayloadV2(vault, revision, dbBytes, notes)
	if err != nil {
		return Key{}, nil, err
	}

	if err := os.RemoveAll(workDir); err != nil {
		return Key{}, nil, fmt.Errorf("snapshot: remove seal workspace: %w", err)
	}
	removed = true
	return key, ciphertext, nil
}

func loadProjectionInputs(ctx context.Context, rootDir string, entries []validatedManifestEntry) (string, []sourceNote, error) {
	resolvedRoot, err := filepath.EvalSymlinks(rootDir)
	if err != nil {
		return "", nil, fmt.Errorf("%w: resolve projection root: %v", ErrInvalidInput, err)
	}
	rootInfo, err := os.Stat(resolvedRoot)
	if err != nil {
		return "", nil, fmt.Errorf("%w: stat projection root: %v", ErrInvalidInput, err)
	}
	if !rootInfo.IsDir() {
		return "", nil, fmt.Errorf("%w: projection root is not a directory", ErrInvalidInput)
	}

	rhizomeDir := filepath.Join(resolvedRoot, ".rhizome")
	rhizomeInfo, err := os.Lstat(rhizomeDir)
	if err != nil {
		return "", nil, fmt.Errorf("%w: projection .rhizome unavailable: %v", ErrInvalidInput, err)
	}
	if rhizomeInfo.Mode()&os.ModeSymlink != 0 || !rhizomeInfo.IsDir() {
		return "", nil, fmt.Errorf("%w: projection .rhizome must be a real directory", ErrInvalidInput)
	}

	srcDBPath := filepath.Join(rhizomeDir, "db.sqlite")
	dbInfo, err := os.Lstat(srcDBPath)
	if err != nil {
		return "", nil, fmt.Errorf("%w: projection db.sqlite unavailable: %v", ErrInvalidInput, err)
	}
	if dbInfo.Mode()&os.ModeSymlink != 0 || !dbInfo.Mode().IsRegular() {
		return "", nil, fmt.Errorf("%w: projection db.sqlite must be a regular file", ErrInvalidInput)
	}

	expectedPaths := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		expectedPaths[entry.path] = struct{}{}
	}

	notesRoot := filepath.Join(resolvedRoot, "notes")
	notesInfo, err := os.Lstat(notesRoot)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && len(entries) == 0 {
			return srcDBPath, []sourceNote{}, nil
		}
		return "", nil, fmt.Errorf("%w: projection notes directory unavailable: %v", ErrInvalidInput, err)
	}
	if notesInfo.Mode()&os.ModeSymlink != 0 || !notesInfo.IsDir() {
		return "", nil, fmt.Errorf("%w: projection notes must be a real directory", ErrInvalidInput)
	}

	foundFiles := make(map[string]struct{}, len(entries))
	walkErr := filepath.WalkDir(notesRoot, func(current string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("%w: symlink forbidden in projection notes", ErrInvalidInput)
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("%w: non-regular file forbidden in projection notes", ErrInvalidInput)
		}
		rel, err := filepath.Rel(resolvedRoot, current)
		if err != nil {
			return fmt.Errorf("%w: resolve relative note path: %v", ErrInvalidInput, err)
		}
		relSlash := filepath.ToSlash(rel)
		if _, ok := expectedPaths[relSlash]; !ok {
			return fmt.Errorf("%w: unexpected unmanifested file in projection notes: %s", ErrInvalidInput, relSlash)
		}
		foundFiles[relSlash] = struct{}{}
		return nil
	})
	if walkErr != nil {
		return "", nil, walkErr
	}

	notes := make([]sourceNote, 0, len(entries))
	var totalBodyBytes uint64
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return "", nil, err
		}
		if _, ok := foundFiles[entry.path]; !ok {
			return "", nil, fmt.Errorf("%w: manifest note missing from projection: %s", ErrInvalidInput, entry.path)
		}
		fullPath := filepath.Join(resolvedRoot, filepath.FromSlash(entry.path))
		info, err := os.Lstat(fullPath)
		if err != nil {
			return "", nil, fmt.Errorf("%w: stat manifest note %s: %v", ErrInvalidInput, entry.path, err)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
			return "", nil, fmt.Errorf("%w: manifest note must be a regular file: %s", ErrInvalidInput, entry.path)
		}
		if info.Size() > maxNoteBodyBytes {
			return "", nil, fmt.Errorf("%w: note body exceeds limit: %s", ErrInvalidPayload, entry.path)
		}

		body, err := readBoundedRegularFile(fullPath, maxNoteBodyBytes)
		if err != nil {
			return "", nil, fmt.Errorf("snapshot: read manifest note %s: %w", entry.path, err)
		}
		gotSum := sha256.Sum256(body)
		if gotSum != entry.sha256 {
			return "", nil, fmt.Errorf("%w: manifest sha256 mismatch for %s", ErrDatabaseMismatch, entry.path)
		}
		totalBodyBytes += uint64(len(body))
		if totalBodyBytes > maxPlaintextBytes {
			return "", nil, ErrOversizedCiphertext
		}

		notes = append(notes, sourceNote{
			path:     entry.path,
			body:     body,
			sha256:   gotSum,
			stableID: entry.stableID,
		})
	}

	return srcDBPath, notes, nil
}

func readBoundedRegularFile(filePath string, maxBytes int) ([]byte, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: not a regular file", ErrInvalidInput)
	}
	if info.Size() > int64(maxBytes) {
		return nil, fmt.Errorf("%w: file exceeds limit", ErrInvalidPayload)
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(maxBytes)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxBytes {
		return nil, fmt.Errorf("%w: file exceeds limit", ErrInvalidPayload)
	}
	return data, nil
}

func buildFileSQLiteDSN(dbPath string, mode string, queryOnly bool, journalMode string, busyTimeoutMs int) string {
	slashPath := filepath.ToSlash(dbPath)
	if runtime.GOOS == "windows" {
		if !strings.HasPrefix(slashPath, "/") && !strings.HasPrefix(slashPath, "//") {
			slashPath = "/" + slashPath
		}
	} else if !strings.HasPrefix(slashPath, "/") {
		slashPath = "/" + slashPath
	}

	u := &url.URL{Scheme: "file", Path: slashPath}
	q := url.Values{}
	if mode != "" {
		q.Set("mode", mode)
	}
	if queryOnly {
		q.Set("_query_only", "on")
	}
	if journalMode != "" {
		q.Set("_journal_mode", journalMode)
	}
	if busyTimeoutMs > 0 {
		q.Set("_busy_timeout", strconv.Itoa(busyTimeoutMs))
	}
	q.Set("_foreign_keys", "on")
	u.RawQuery = q.Encode()
	return u.String()
}

func openSourceSQLiteForBackup(ctx context.Context, srcDBPath string) (*sql.DB, *sql.Conn, int, error) {
	if err := sqliteutil.EnsureSQLiteVec(); err != nil {
		return nil, nil, 0, fmt.Errorf("snapshot: init sqlite-vec: %w", err)
	}

	modes := []string{"rw", "ro"}
	var lastErr error
	for _, mode := range modes {
		dsn := buildFileSQLiteDSN(srcDBPath, mode, true, "", 10000)
		db, err := sql.Open("sqlite3", dsn)
		if err != nil {
			lastErr = err
			continue
		}
		db.SetMaxOpenConns(1)
		db.SetMaxIdleConns(1)

		conn, err := db.Conn(ctx)
		if err != nil {
			_ = db.Close()
			lastErr = err
			if mode == "rw" && isSQLiteReadOnlyOrPermError(err) {
				continue
			}
			return nil, nil, 0, fmt.Errorf("snapshot: open source database connection: %w", err)
		}

		schemaVersion, err := pinSourceSnapshotAndReadSchemaVersion(ctx, conn)
		if err != nil {
			_ = conn.Close()
			_ = db.Close()
			lastErr = err
			if mode == "rw" && isSQLiteReadOnlyOrPermError(err) {
				continue
			}
			return nil, nil, 0, err
		}
		return db, conn, schemaVersion, nil
	}
	return nil, nil, 0, fmt.Errorf("snapshot: open source database for backup: %w", lastErr)
}

func isSQLiteReadOnlyOrPermError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, os.ErrPermission) {
		return true
	}
	var sqliteErr sqlite3.Error
	if errors.As(err, &sqliteErr) {
		return sqliteErr.Code == sqlite3.ErrReadonly || sqliteErr.Code == sqlite3.ErrPerm || sqliteErr.Code == sqlite3.ErrCantOpen
	}
	return false
}

func pinSourceSnapshotAndReadSchemaVersion(ctx context.Context, conn *sql.Conn) (int, error) {
	if _, err := conn.ExecContext(ctx, `BEGIN DEFERRED`); err != nil {
		return 0, fmt.Errorf("snapshot: begin source read transaction: %w", err)
	}
	rollback := true
	defer func() {
		if rollback {
			_, _ = conn.ExecContext(context.WithoutCancel(ctx), `ROLLBACK`)
		}
	}()

	var masterCount int
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master`).Scan(&masterCount); err != nil {
		return 0, fmt.Errorf("%w: read source sqlite_master: %w", ErrDatabaseMismatch, err)
	}
	var schemaVersion int
	if err := conn.QueryRowContext(ctx, `PRAGMA schema_version`).Scan(&schemaVersion); err != nil {
		return 0, fmt.Errorf("%w: read source schema_version: %w", ErrDatabaseMismatch, err)
	}
	rollback = false
	return schemaVersion, nil
}

// backupLiveSQLiteDB performs a real SQLite3 online backup from a live (possibly
// WAL-active) database into a new private detached file, switches the detached
// copy into standalone DELETE journal mode, and restores its exact pinned
// schema_version cookie (which sqlite3_backup_step resets to iDestSchema+1)
// without modifying the source database or regenerating any schema proof.
func backupLiveSQLiteDB(ctx context.Context, srcDBPath, destDBPath string) error {
	srcDB, srcSQLConn, srcSchemaVersion, err := openSourceSQLiteForBackup(ctx, srcDBPath)
	if err != nil {
		return err
	}

	var srcCloseErr error
	closeSource := func() error {
		if srcSQLConn == nil && srcDB == nil {
			return nil
		}
		var rbErr, connErr, dbErr error
		if srcSQLConn != nil {
			_, rbErr = srcSQLConn.ExecContext(context.WithoutCancel(ctx), `ROLLBACK`)
			connErr = srcSQLConn.Close()
			srcSQLConn = nil
		}
		if srcDB != nil {
			dbErr = srcDB.Close()
			srcDB = nil
		}
		return errors.Join(rbErr, connErr, dbErr)
	}
	defer func() {
		_ = closeSource()
	}()

	f, err := os.OpenFile(destDBPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("snapshot: create backup file: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("snapshot: close initial backup file: %w", err)
	}

	destDSN := buildFileSQLiteDSN(destDBPath, "rw", false, "DELETE", 5000)
	destDB, err := sql.Open("sqlite3", destDSN)
	if err != nil {
		return fmt.Errorf("snapshot: open backup destination: %w", err)
	}
	destDB.SetMaxOpenConns(1)
	destDB.SetMaxIdleConns(1)

	destSQLConn, err := destDB.Conn(ctx)
	if err != nil {
		_ = destDB.Close()
		return fmt.Errorf("snapshot: acquire backup destination connection: %w", err)
	}

	backupErr := destSQLConn.Raw(func(destDriver any) error {
		destConn, ok := destDriver.(*sqlite3.SQLiteConn)
		if !ok {
			return fmt.Errorf("snapshot: unexpected destination sqlite driver %T", destDriver)
		}
		return srcSQLConn.Raw(func(srcDriver any) error {
			srcConn, ok := srcDriver.(*sqlite3.SQLiteConn)
			if !ok {
				return fmt.Errorf("snapshot: unexpected source sqlite driver %T", srcDriver)
			}
			backup, err := destConn.Backup("main", srcConn, "main")
			if err != nil {
				return fmt.Errorf("snapshot: init sqlite online backup: %w", err)
			}
			defer func() {
				if backup != nil {
					_ = backup.Finish()
				}
			}()

			const pagesPerStep = 256
			const maxStalledSteps = 200
			prevRemaining := -1
			stalled := 0
			for {
				if err := ctx.Err(); err != nil {
					return err
				}
				done, err := backup.Step(pagesPerStep)
				if err != nil {
					return fmt.Errorf("snapshot: step sqlite online backup: %w", err)
				}
				if done {
					break
				}
				rem := backup.Remaining()
				if prevRemaining >= 0 && rem >= prevRemaining {
					stalled++
					if stalled > maxStalledSteps {
						return fmt.Errorf("%w: online backup stalled on busy source database", ErrDatabaseMismatch)
					}
					timer := time.NewTimer(5 * time.Millisecond)
					select {
					case <-ctx.Done():
						timer.Stop()
						return ctx.Err()
					case <-timer.C:
					}
				} else {
					stalled = 0
				}
				prevRemaining = rem
			}

			finishErr := backup.Finish()
			backup = nil
			if finishErr != nil {
				return fmt.Errorf("snapshot: finish sqlite online backup: %w", finishErr)
			}
			return nil
		})
	})

	destConnCloseErr := destSQLConn.Close()
	destDBCloseErr := destDB.Close()
	srcCloseErr = closeSource()
	if err := errors.Join(backupErr, destConnCloseErr, destDBCloseErr, srcCloseErr); err != nil {
		return err
	}

	return finalizeDetachedBackup(ctx, destDBPath, srcSchemaVersion)
}

func finalizeDetachedBackup(ctx context.Context, dbPath string, expectedSchemaVersion int) error {
	dsn := buildFileSQLiteDSN(dbPath, "rw", false, "", 5000)
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return fmt.Errorf("snapshot: open detached backup for finalization: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	finalizeErr := func() error {
		conn, err := db.Conn(ctx)
		if err != nil {
			return fmt.Errorf("snapshot: acquire detached backup connection: %w", err)
		}
		defer func() { _ = conn.Close() }()

		var mode string
		if err := conn.QueryRowContext(ctx, `PRAGMA journal_mode=DELETE`).Scan(&mode); err != nil {
			return fmt.Errorf("snapshot: switch detached backup journal mode: %w", err)
		}
		if !strings.EqualFold(strings.TrimSpace(mode), "delete") {
			return fmt.Errorf("%w: detached backup expected DELETE journal mode, got %q", ErrDatabaseMismatch, mode)
		}

		// sqlite3_backup_step sets destination schema_version to iDestSchema+1 (1 on
		// a brand-new file), overwriting page 1's schema cookie copied from the
		// source snapshot. Restore the exact schema_version observed inside the
		// pinned source read transaction so an authentic schema proof remains valid
		// while a missing or mismatched source proof still fails verification.
		var currentSchemaVersion int
		if err := conn.QueryRowContext(ctx, `PRAGMA schema_version`).Scan(&currentSchemaVersion); err != nil {
			return fmt.Errorf("snapshot: read detached backup schema_version: %w", err)
		}
		if currentSchemaVersion != expectedSchemaVersion {
			if _, err := conn.ExecContext(ctx, fmt.Sprintf("PRAGMA schema_version = %d", expectedSchemaVersion)); err != nil {
				return fmt.Errorf("snapshot: restore detached backup schema_version: %w", err)
			}
			var restoredSchemaVersion int
			if err := conn.QueryRowContext(ctx, `PRAGMA schema_version`).Scan(&restoredSchemaVersion); err != nil {
				return fmt.Errorf("snapshot: verify detached backup schema_version: %w", err)
			}
			if restoredSchemaVersion != expectedSchemaVersion {
				return fmt.Errorf("%w: detached backup schema_version mismatch after restore", ErrDatabaseMismatch)
			}
		}
		return nil
	}()

	closeErr := db.Close()
	if err := errors.Join(finalizeErr, closeErr); err != nil {
		return err
	}

	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Stat(dbPath + suffix); err == nil {
			return fmt.Errorf("%w: detached backup left sidecar file %s", ErrDatabaseMismatch, suffix)
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("snapshot: stat detached backup sidecar %s: %w", suffix, err)
		}
	}
	return nil
}

func verifyStandaloneCopyV2(ctx context.Context, verifyDBPath string, notes []sourceNote) error {
	st, err := store.OpenReadOnlyExisting(verifyDBPath, ctx, sqliteutil.Options{MaxOpenConns: 1, MaxIdleConns: 1})
	if err != nil {
		return fmt.Errorf("%w: open standalone copy: %w", ErrDatabaseMismatch, err)
	}
	defer func() { _ = st.Close() }()

	expected := make(map[string]noteExpectation, len(notes))
	decoded := make([]decodedNote, len(notes))
	for i, n := range notes {
		expected[n.path] = noteExpectation{
			sha256Hex: hex.EncodeToString(n.sha256[:]),
			size:      int64(len(n.body)),
		}
		decoded[i] = decodedNote{
			path:     n.path,
			body:     n.body,
			sha256:   n.sha256,
			stableID: n.stableID,
		}
	}
	return verifyDatabaseAndLexicalV2(ctx, st, expected, decoded)
}

type sectionKey struct {
	path      string
	startByte int64
}

type expectedDocSection struct {
	path        string
	title       string
	startByte   int64
	endByte     int64
	content     string
	fingerprint string
}

type expectedFTSDocSection struct {
	path  string
	title string
	body  string
}

func verifyDatabaseAndLexicalV2(ctx context.Context, st *store.Store, expected map[string]noteExpectation, notes []decodedNote) error {
	if err := verifyDatabaseAgainstNotes(ctx, st, expected); err != nil {
		return err
	}

	expectedSections := make(map[sectionKey]expectedDocSection, len(notes))
	sectionsByNote := make(map[string][]expectedDocSection, len(notes))
	for _, n := range notes {
		secs := extractExpectedMarkdownSections(n.path, n.body)
		sectionsByNote[n.path] = secs
		for _, sec := range secs {
			key := sectionKey{path: sec.path, startByte: sec.startByte}
			if _, dup := expectedSections[key]; dup {
				return fmt.Errorf("%w: duplicate expected section key", ErrDatabaseMismatch)
			}
			expectedSections[key] = sec
		}
	}

	sectionRows, err := st.DB().QueryContext(ctx, `
		SELECT section_id, path, title, start_byte, end_byte, content, fingerprint
		FROM intel_doc_sections
	`)
	if err != nil {
		return fmt.Errorf("%w: query intel_doc_sections: %w", ErrDatabaseMismatch, err)
	}
	seenSectionKeys := make(map[sectionKey]struct{}, len(expectedSections))
	expectedFTSByID := make(map[string]expectedFTSDocSection, len(expectedSections))
	for sectionRows.Next() {
		var sectionID, secPath, title, content, fingerprint string
		var startByte, endByte int64
		if err := sectionRows.Scan(&sectionID, &secPath, &title, &startByte, &endByte, &content, &fingerprint); err != nil {
			_ = sectionRows.Close()
			return fmt.Errorf("%w: scan intel_doc_sections: %w", ErrDatabaseMismatch, err)
		}
		if sectionID == "" {
			_ = sectionRows.Close()
			return fmt.Errorf("%w: empty section_id in intel_doc_sections", ErrDatabaseMismatch)
		}
		key := sectionKey{path: secPath, startByte: startByte}
		want, ok := expectedSections[key]
		if !ok {
			_ = sectionRows.Close()
			return fmt.Errorf("%w: unexpected section in intel_doc_sections", ErrDatabaseMismatch)
		}
		if _, dup := seenSectionKeys[key]; dup {
			_ = sectionRows.Close()
			return fmt.Errorf("%w: duplicate section in intel_doc_sections", ErrDatabaseMismatch)
		}
		if title != want.title || endByte != want.endByte || content != want.content || fingerprint != want.fingerprint {
			_ = sectionRows.Close()
			return fmt.Errorf("%w: section content mismatch in intel_doc_sections", ErrDatabaseMismatch)
		}
		if _, dup := expectedFTSByID[sectionID]; dup {
			_ = sectionRows.Close()
			return fmt.Errorf("%w: duplicate section_id in intel_doc_sections", ErrDatabaseMismatch)
		}
		seenSectionKeys[key] = struct{}{}
		expectedFTSByID[sectionID] = expectedFTSDocSection{
			path:  secPath,
			title: title,
			body:  content,
		}
	}
	if err := sectionRows.Close(); err != nil {
		return fmt.Errorf("%w: close intel_doc_sections: %w", ErrDatabaseMismatch, err)
	}
	if err := sectionRows.Err(); err != nil {
		return fmt.Errorf("%w: iterate intel_doc_sections: %w", ErrDatabaseMismatch, err)
	}
	if len(seenSectionKeys) != len(expectedSections) {
		return fmt.Errorf("%w: intel_doc_sections count %d does not match expected %d", ErrDatabaseMismatch, len(seenSectionKeys), len(expectedSections))
	}

	ftsRows, err := st.DB().QueryContext(ctx, `
		SELECT rowid, item_type, item_id, path, title, body
		FROM intel_fts
	`)
	if err != nil {
		return fmt.Errorf("%w: query intel_fts: %w", ErrDatabaseMismatch, err)
	}
	seenFTSSectionRowIDs := make(map[string]int64, len(expectedFTSByID))
	for ftsRows.Next() {
		var rowID int64
		var itemType, itemID, ftsPath, title, body string
		if err := ftsRows.Scan(&rowID, &itemType, &itemID, &ftsPath, &title, &body); err != nil {
			_ = ftsRows.Close()
			return fmt.Errorf("%w: scan intel_fts: %w", ErrDatabaseMismatch, err)
		}
		switch itemType {
		case "doc_section":
			want, ok := expectedFTSByID[itemID]
			if !ok {
				_ = ftsRows.Close()
				return fmt.Errorf("%w: unexpected doc_section row in intel_fts", ErrDatabaseMismatch)
			}
			if _, dup := seenFTSSectionRowIDs[itemID]; dup {
				_ = ftsRows.Close()
				return fmt.Errorf("%w: duplicate doc_section row in intel_fts", ErrDatabaseMismatch)
			}
			if ftsPath != want.path || title != want.title || body != want.body {
				_ = ftsRows.Close()
				return fmt.Errorf("%w: doc_section FTS content mismatch", ErrDatabaseMismatch)
			}
			seenFTSSectionRowIDs[itemID] = rowID
		case "note_region_visible", "note_region_supplemental", "ontology_record":
			if _, ok := expected[ftsPath]; !ok {
				_ = ftsRows.Close()
				return fmt.Errorf("%w: stale note FTS row for absent path", ErrDatabaseMismatch)
			}
		}
	}
	if err := ftsRows.Close(); err != nil {
		return fmt.Errorf("%w: close intel_fts: %w", ErrDatabaseMismatch, err)
	}
	if err := ftsRows.Err(); err != nil {
		return fmt.Errorf("%w: iterate intel_fts: %w", ErrDatabaseMismatch, err)
	}
	if len(seenFTSSectionRowIDs) != len(expectedFTSByID) {
		return fmt.Errorf("%w: intel_fts doc_section count %d does not match expected %d", ErrDatabaseMismatch, len(seenFTSSectionRowIDs), len(expectedFTSByID))
	}

	mapRows, err := st.DB().QueryContext(ctx, `
		SELECT item_id, fts_rowid
		FROM intel_fts_rowid
		WHERE item_type = 'doc_section'
	`)
	if err != nil {
		return fmt.Errorf("%w: query intel_fts_rowid: %w", ErrDatabaseMismatch, err)
	}
	matchedMapRows := 0
	for mapRows.Next() {
		var itemID string
		var ftsRowID int64
		if err := mapRows.Scan(&itemID, &ftsRowID); err != nil {
			_ = mapRows.Close()
			return fmt.Errorf("%w: scan intel_fts_rowid: %w", ErrDatabaseMismatch, err)
		}
		wantRowID, ok := seenFTSSectionRowIDs[itemID]
		if !ok || wantRowID != ftsRowID {
			_ = mapRows.Close()
			return fmt.Errorf("%w: intel_fts_rowid mismatch for doc_section", ErrDatabaseMismatch)
		}
		matchedMapRows++
	}
	if err := mapRows.Close(); err != nil {
		return fmt.Errorf("%w: close intel_fts_rowid: %w", ErrDatabaseMismatch, err)
	}
	if err := mapRows.Err(); err != nil {
		return fmt.Errorf("%w: iterate intel_fts_rowid: %w", ErrDatabaseMismatch, err)
	}
	if matchedMapRows != len(seenFTSSectionRowIDs) {
		return fmt.Errorf("%w: intel_fts_rowid count %d does not match expected %d", ErrDatabaseMismatch, matchedMapRows, len(seenFTSSectionRowIDs))
	}

	return verifyPositiveLexicalMatches(ctx, st, expected, notes, sectionsByNote)
}

func extractExpectedMarkdownSections(notePath string, body []byte) []expectedDocSection {
	content := string(body)
	nodes := sectionparse.Flatten(sectionparse.Parse(notePath, content))
	if len(nodes) == 0 {
		sum := sha256.Sum256(body)
		return []expectedDocSection{{
			path:        notePath,
			title:       path.Base(notePath),
			startByte:   0,
			endByte:     int64(len(content)),
			content:     content,
			fingerprint: hex.EncodeToString(sum[:]),
		}}
	}

	out := make([]expectedDocSection, 0, len(nodes))
	for _, node := range nodes {
		startByte := node.StartByte
		endByte := node.EndByte
		if endByte < startByte {
			endByte = startByte
		}
		secBody := substringBytes(content, startByte, endByte)
		sum := sha256.Sum256([]byte(secBody))
		out = append(out, expectedDocSection{
			path:        notePath,
			title:       node.Title,
			startByte:   int64(startByte),
			endByte:     int64(endByte),
			content:     secBody,
			fingerprint: hex.EncodeToString(sum[:]),
		})
	}
	return out
}

func substringBytes(s string, start, end int) string {
	if start < 0 {
		start = 0
	}
	if end > len(s) {
		end = len(s)
	}
	if start >= end {
		return ""
	}
	return s[start:end]
}

func verifyPositiveLexicalMatches(
	ctx context.Context,
	st *store.Store,
	expected map[string]noteExpectation,
	notes []decodedNote,
	sectionsByNote map[string][]expectedDocSection,
) error {
	if len(notes) == 0 {
		rows, err := st.SearchIntelFTSFiltered(ctx, "notes", 10, store.IntelSearchFilters{Types: []string{"note"}})
		if err != nil {
			return fmt.Errorf("%w: empty vault lexical probe failed: %w", ErrDatabaseMismatch, err)
		}
		if len(rows) != 0 {
			return fmt.Errorf("%w: empty vault lexical probe returned %d hits", ErrDatabaseMismatch, len(rows))
		}
		return nil
	}

	type noteCandidates struct {
		path   string
		tokens []string
	}
	candidates := make([]noteCandidates, len(notes))
	docFreq := make(map[string]int, len(notes)*4)

	for i, n := range notes {
		toks := selectCandidateProbeTokens(n.path, sectionsByNote[n.path])
		if len(toks) == 0 {
			return fmt.Errorf("%w: no lexical probe tokens available at index %d", ErrDatabaseMismatch, i)
		}
		candidates[i] = noteCandidates{path: n.path, tokens: toks}
		for _, tok := range toks {
			docFreq[tok]++
		}
	}

	chosenToken := make([]string, len(notes))
	for i, cand := range candidates {
		best := cand.tokens[0]
		bestFreq := docFreq[best]
		for _, tok := range cand.tokens[1:] {
			f := docFreq[tok]
			if f < bestFreq || (f == bestFreq && tok < best) {
				best = tok
				bestFreq = f
			}
		}
		chosenToken[i] = best
	}

	// Verify positive FTS5 inverted-index MATCH for every single note inside one
	// read transaction using a prepared statement.
	tx, err := st.DB().BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return fmt.Errorf("%w: begin lexical verification tx: %w", ErrDatabaseMismatch, err)
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
		SELECT 1
		FROM intel_fts
		WHERE intel_fts MATCH ?
		  AND item_type = 'doc_section'
		  AND path = ?
		LIMIT 1
	`)
	if err != nil {
		return fmt.Errorf("%w: prepare lexical verification query: %w", ErrDatabaseMismatch, err)
	}
	defer func() { _ = stmt.Close() }()

	for i, n := range notes {
		ftsQuery := sqliteutil.FTS5QueryFromText(chosenToken[i])
		if ftsQuery == "" {
			return fmt.Errorf("%w: empty FTS5 probe query at index %d", ErrDatabaseMismatch, i)
		}
		var present int
		if err := stmt.QueryRowContext(ctx, ftsQuery, n.path).Scan(&present); err != nil {
			return fmt.Errorf("%w: positive lexical match missing at index %d: %w", ErrDatabaseMismatch, i, err)
		}
	}
	if err := stmt.Close(); err != nil {
		return fmt.Errorf("%w: close lexical verification stmt: %w", ErrDatabaseMismatch, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("%w: commit lexical verification tx: %w", ErrDatabaseMismatch, err)
	}

	// Also exercise the full SearchIntelFTSFiltered retrieval path on
	// representative notes without assuming synthetic sentinels.
	probeLimit := maxSearchResults * searchFetchFactor
	probeIndices := selectRepresentativeProbeIndices(len(notes), chosenToken, docFreq)
	for _, idx := range probeIndices {
		notePath := notes[idx].path
		query := chosenToken[idx]
		rows, err := st.SearchIntelFTSFiltered(ctx, query, probeLimit, store.IntelSearchFilters{Types: []string{"note"}})
		if err != nil {
			return fmt.Errorf("%w: lexical search probe failed at index %d: %w", ErrDatabaseMismatch, idx, err)
		}
		if len(rows) == 0 {
			return fmt.Errorf("%w: lexical search probe returned zero hits at index %d", ErrDatabaseMismatch, idx)
		}
		foundTarget := false
		for _, row := range rows {
			if _, ok := expected[row.Path]; !ok {
				return fmt.Errorf("%w: lexical search probe returned unexpected path at index %d", ErrDatabaseMismatch, idx)
			}
			if row.Path == notePath {
				foundTarget = true
			}
		}
		if len(rows) < probeLimit && !foundTarget {
			return fmt.Errorf("%w: lexical search probe did not return expected note at index %d", ErrDatabaseMismatch, idx)
		}
	}
	return nil
}

func selectRepresentativeProbeIndices(count int, chosenToken []string, docFreq map[string]int) []int {
	if count == 0 {
		return nil
	}
	seen := make(map[int]struct{}, 8)
	out := make([]int, 0, 8)
	add := func(idx int) {
		if idx < 0 || idx >= count {
			return
		}
		if _, ok := seen[idx]; ok {
			return
		}
		seen[idx] = struct{}{}
		out = append(out, idx)
	}
	add(0)
	if count > 2 {
		add(count / 2)
	}
	if count > 1 {
		add(count - 1)
	}
	for i := 0; i < count && len(out) < 8; i++ {
		if docFreq[chosenToken[i]] == 1 {
			add(i)
		}
	}
	return out
}

func selectCandidateProbeTokens(notePath string, sections []expectedDocSection) []string {
	var bodyASCII, bodyUnicode []string
	var titleASCII, titleUnicode []string
	for _, sec := range sections {
		a, u := extractFTSProbeTokens(sec.content)
		bodyASCII = append(bodyASCII, a...)
		bodyUnicode = append(bodyUnicode, u...)
		ta, tu := extractFTSProbeTokens(sec.title)
		titleASCII = append(titleASCII, ta...)
		titleUnicode = append(titleUnicode, tu...)
	}
	if toks := dedupeValidFTSTokens(bodyASCII); len(toks) > 0 {
		return toks
	}
	if toks := dedupeValidFTSTokens(bodyUnicode); len(toks) > 0 {
		return toks
	}
	if toks := dedupeValidFTSTokens(titleASCII); len(toks) > 0 {
		return toks
	}
	if toks := dedupeValidFTSTokens(titleUnicode); len(toks) > 0 {
		return toks
	}
	pa, pu := extractFTSProbeTokens(notePath)
	if toks := dedupeValidFTSTokens(pa); len(toks) > 0 {
		return toks
	}
	return dedupeValidFTSTokens(pu)
}

func dedupeValidFTSTokens(tokens []string) []string {
	if len(tokens) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(tokens))
	out := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		if len(tok) < 2 {
			continue
		}
		if _, dup := seen[tok]; dup {
			continue
		}
		if sqliteutil.FTS5QueryFromText(tok) != `"`+tok+`"` {
			continue
		}
		seen[tok] = struct{}{}
		out = append(out, tok)
	}
	return out
}

func isASCIILetterOrDigit(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
}

func isFTSTokenRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

func extractFTSProbeTokens(s string) (asciiTokens []string, unicodeTokens []string) {
	runes := []rune(s)
	n := len(runes)
	i := 0
	for i < n {
		if !isFTSTokenRune(runes[i]) {
			i++
			continue
		}
		start := i
		allASCII := true
		for i < n && isFTSTokenRune(runes[i]) {
			if !isASCIILetterOrDigit(runes[i]) {
				allASCII = false
			}
			i++
		}
		end := i

		// Skip runs adjacent to combining marks or private-use runes so our
		// tokenization matches SQLite FTS5 unicode61/porter boundaries exactly.
		if start > 0 && (unicode.IsMark(runes[start-1]) || unicode.Is(unicode.Co, runes[start-1])) {
			continue
		}
		if end < n && (unicode.IsMark(runes[end]) || unicode.Is(unicode.Co, runes[end])) {
			continue
		}
		tok := strings.ToLower(string(runes[start:end]))
		if len(tok) < 2 {
			continue
		}
		if allASCII {
			asciiTokens = append(asciiTokens, tok)
		} else {
			unicodeTokens = append(unicodeTokens, tok)
		}
	}
	return asciiTokens, unicodeTokens
}
