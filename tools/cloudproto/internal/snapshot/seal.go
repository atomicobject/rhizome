package snapshot

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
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
