package snapshot

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	"github.com/atomicobject/rhizome/pkg/store"
)

type noteExpectation struct {
	sha256Hex string
	size      int64
}

type Reader struct {
	mu        sync.RWMutex
	closed    bool
	store     *store.Store
	tempDir   string
	pathToID  map[string]string
	notesByID map[string][]byte
}

// Open authenticates and validates ciphertext for (vault, revision) under key,
// writes the standalone database to a fixed filename in a private temporary
// directory, verifies the opened read-only index against the packaged notes,
// and returns a concurrency-safe Reader. The caller owns Close.
func Open(ctx context.Context, vault, revision string, key Key, ciphertext []byte) (*Reader, Timings, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, Timings{}, err
	}

	var timings Timings

	verifyStart := time.Now()
	plaintext, err := decryptCiphertext(vault, revision, key, ciphertext)
	if err != nil {
		return nil, timings, err
	}
	decoded, err := decodePayload(vault, revision, plaintext)
	if err != nil {
		return nil, timings, err
	}

	var salt [32]byte
	if _, err := rand.Read(salt[:]); err != nil {
		return nil, timings, fmt.Errorf("snapshot: generate opaque id salt: %w", err)
	}

	pathToID := make(map[string]string, len(decoded.notes))
	notesByIDCap := len(decoded.notes)
	if decoded.version == payloadVersionV2 {
		notesByIDCap *= 2
	}
	notesByID := make(map[string][]byte, notesByIDCap)
	expected := make(map[string]noteExpectation, len(decoded.notes))
	for _, n := range decoded.notes {
		if decoded.version == payloadVersionV2 {
			stableHex := hex.EncodeToString(n.stableID[:])
			perOpenHex := derivePerOpenNoteToken(salt, n.stableID, n.path)
			handle := "n_" + perOpenHex + "_" + stableHex
			stableHandle := "s_" + stableHex
			if _, collision := notesByID[handle]; collision {
				return nil, timings, fmt.Errorf("%w: opaque id collision", ErrInvalidPayload)
			}
			if _, collision := notesByID[stableHandle]; collision {
				return nil, timings, fmt.Errorf("%w: stable id collision", ErrInvalidPayload)
			}
			pathToID[n.path] = handle
			notesByID[handle] = n.body
			notesByID[stableHandle] = n.body
		} else {
			id := deriveOpaqueNoteID(salt, n.path)
			if _, collision := notesByID[id]; collision {
				return nil, timings, fmt.Errorf("%w: opaque id collision", ErrInvalidPayload)
			}
			pathToID[n.path] = id
			notesByID[id] = n.body
		}
		expected[n.path] = noteExpectation{
			sha256Hex: hex.EncodeToString(n.sha256[:]),
			size:      int64(len(n.body)),
		}
	}
	timings.Verify = time.Since(verifyStart)

	writeStart := time.Now()
	tempDir, err := os.MkdirTemp("", "cloudproto-reader-*")
	if err != nil {
		return nil, timings, fmt.Errorf("snapshot: create reader directory: %w", err)
	}
	if err := os.Chmod(tempDir, 0o700); err != nil {
		_ = os.RemoveAll(tempDir)
		return nil, timings, fmt.Errorf("snapshot: secure reader directory: %w", err)
	}

	var st *store.Store
	cleanup := true
	defer func() {
		if cleanup {
			if st != nil {
				_ = st.Close()
			}
			_ = os.RemoveAll(tempDir)
		}
	}()

	dbPath := filepath.Join(tempDir, readerDBFilename)
	if err := writeReadOnlyFile(dbPath, decoded.dbBytes); err != nil {
		return nil, timings, fmt.Errorf("snapshot: write database: %w", err)
	}
	// Release plaintext (which backs dbBytes) so GC can reclaim it once
	// index.sqlite is written and note bodies live in the smaller arena.
	decoded.dbBytes = nil
	plaintext = nil
	timings.Write = time.Since(writeStart)

	openStart := time.Now()
	st, err = store.OpenReadOnlyExisting(dbPath, ctx, sqliteutil.Options{
		MaxOpenConns: 8,
		MaxIdleConns: 4,
	})
	if err != nil {
		return nil, timings, fmt.Errorf("%w: open read-only index: %w", ErrDatabaseMismatch, err)
	}
	if decoded.version == payloadVersionV2 {
		if err := verifyDatabaseAndLexicalV2(ctx, st, expected, decoded.notes); err != nil {
			return nil, timings, err
		}
	} else {
		if err := verifyDatabaseAgainstNotes(ctx, st, expected); err != nil {
			return nil, timings, err
		}
		if err := verifyLexicalHits(ctx, st, vault, revision, len(decoded.notes)); err != nil {
			return nil, timings, err
		}
	}
	timings.Open = time.Since(openStart)

	cleanup = false
	return &Reader{
		store:     st,
		tempDir:   tempDir,
		pathToID:  pathToID,
		notesByID: notesByID,
	}, timings, nil
}

// Close drains in-flight reads, closes the SQLite handle, and removes the
// reader's private temporary directory. Close is idempotent.
func (r *Reader) Close() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil
	}
	r.closed = true

	var closeErr error
	if r.store != nil {
		closeErr = r.store.Close()
		r.store = nil
	}
	r.pathToID = nil
	r.notesByID = nil

	var removeErr error
	if r.tempDir != "" {
		removeErr = os.RemoveAll(r.tempDir)
		r.tempDir = ""
	}
	return errors.Join(closeErr, removeErr)
}

// Search runs a bounded lexical search over indexed notes and returns
// server-issued opaque note IDs in ranked order.
func (r *Reader) Search(ctx context.Context, query string) ([]string, error) {
	if r == nil {
		return nil, ErrReaderClosed
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(query)
	if trimmed == "" || len(trimmed) > maxQueryBytes {
		return nil, ErrInvalidQuery
	}

	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.closed {
		return nil, ErrReaderClosed
	}

	rows, err := r.store.SearchIntelFTSFiltered(
		ctx,
		trimmed,
		maxSearchResults*searchFetchFactor,
		store.IntelSearchFilters{Types: []string{"note"}},
	)
	if err != nil {
		return nil, fmt.Errorf("snapshot: search failed: %w", err)
	}

	limit := min(len(rows), maxSearchResults)
	ids := make([]string, 0, limit)
	seen := make(map[string]struct{}, limit)
	for _, row := range rows {
		if _, dup := seen[row.Path]; dup {
			continue
		}
		id, ok := r.pathToID[row.Path]
		if !ok {
			return nil, fmt.Errorf("%w: search hit absent from snapshot", ErrDatabaseMismatch)
		}
		seen[row.Path] = struct{}{}
		ids = append(ids, id)
		if len(ids) == maxSearchResults {
			break
		}
	}
	return ids, nil
}

// Note returns a defensive copy of the Markdown bytes for the opaque note ID.
func (r *Reader) Note(id string) ([]byte, error) {
	if r == nil {
		return nil, ErrReaderClosed
	}
	if len(id) == 0 || len(id) > 128 {
		return nil, ErrNoteNotFound
	}

	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.closed {
		return nil, ErrReaderClosed
	}
	body, ok := r.notesByID[id]
	if !ok {
		return nil, ErrNoteNotFound
	}
	return bytes.Clone(body), nil
}

func deriveOpaqueNoteID(salt [32]byte, notePath string) string {
	h := sha256.New()
	h.Write(salt[:])
	h.Write([]byte(notePath))
	var sum [32]byte
	h.Sum(sum[:0])
	return "n_" + hex.EncodeToString(sum[:16])
}

func derivePerOpenNoteToken(salt [32]byte, stableID [stableIDSize]byte, notePath string) string {
	h := sha256.New()
	h.Write([]byte("rhizome-cloudproto-open-handle-v2\x00"))
	h.Write(salt[:])
	h.Write(stableID[:])
	h.Write([]byte(notePath))
	var sum [32]byte
	h.Sum(sum[:0])
	return hex.EncodeToString(sum[:16])
}

func writeReadOnlyFile(dst string, data []byte) error {
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o400)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(data)
	closeErr := f.Close()
	if err := errors.Join(writeErr, closeErr); err != nil {
		_ = os.Remove(dst)
		return err
	}
	return nil
}

func verifyDatabaseAgainstNotes(ctx context.Context, st *store.Store, expected map[string]noteExpectation) error {
	if err := st.CheckIntegrity(ctx); err != nil {
		return fmt.Errorf("%w: integrity check: %w", ErrDatabaseMismatch, err)
	}
	state, err := st.GetNoteMetadataState(ctx)
	if err != nil {
		return fmt.Errorf("%w: read metadata state: %w", ErrDatabaseMismatch, err)
	}
	if !state.Ready || state.LoadedAt <= 0 {
		return fmt.Errorf("%w: note metadata state not ready", ErrDatabaseMismatch)
	}
	var totalNoteRows int
	if err := st.DB().QueryRowContext(ctx, `SELECT COUNT(*) FROM notes`).Scan(&totalNoteRows); err != nil {
		return fmt.Errorf("%w: count notes table: %w", ErrDatabaseMismatch, err)
	}
	if totalNoteRows != len(expected) {
		return fmt.Errorf("%w: total notes table count %d does not match packaged %d", ErrDatabaseMismatch, totalNoteRows, len(expected))
	}
	rows, err := st.CurrentNoteMetadataRows(ctx)
	if err != nil {
		return fmt.Errorf("%w: read metadata rows: %w", ErrDatabaseMismatch, err)
	}
	if len(rows) != len(expected) {
		return fmt.Errorf("%w: indexed note count %d does not match packaged %d", ErrDatabaseMismatch, len(rows), len(expected))
	}

	seen := make(map[string]struct{}, len(rows))
	for _, row := range rows {
		if _, dup := seen[row.Path]; dup {
			return fmt.Errorf("%w: duplicate indexed note path", ErrDatabaseMismatch)
		}
		seen[row.Path] = struct{}{}

		want, ok := expected[row.Path]
		if !ok {
			return fmt.Errorf("%w: indexed note absent from payload", ErrDatabaseMismatch)
		}
		if row.Projection.Status != store.NoteProjectionStatusCurrent {
			return fmt.Errorf("%w: note projection not current", ErrDatabaseMismatch)
		}
		if row.ContentHash != want.sha256Hex || row.Projection.SourceContentHash != want.sha256Hex {
			return fmt.Errorf("%w: note content hash mismatch", ErrDatabaseMismatch)
		}
		if row.Size != want.size {
			return fmt.Errorf("%w: note size mismatch", ErrDatabaseMismatch)
		}
		if row.FormatID != "markdown" {
			return fmt.Errorf("%w: unexpected note format", ErrDatabaseMismatch)
		}
	}

	return nil
}
