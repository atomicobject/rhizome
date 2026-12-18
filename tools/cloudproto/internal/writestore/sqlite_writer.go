package writestore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

var (
	// ErrVMCrashed indicates an operation was attempted on a crashed or closed VM.
	ErrVMCrashed = errors.New("writestore: vm is crashed or closed")
	// ErrPendingCommitUncertain indicates a prior Save had an unresolved outcome
	// (such as a lost acknowledgment) and must be retried with the same opID or
	// cleared via ReloadFromBlob before further mutations or new saves.
	ErrPendingCommitUncertain = errors.New("writestore: pending save outcome unresolved; retry pending opID or reload before further mutations")
)

// VMConfig configures an EncryptedSQLiteVM instance.
type VMConfig struct {
	ParticleID string
	VMID       string
	Epoch      int64
	Store      *ImmutableStore
	Manifest   *ManifestService
	Keys       *KeyStore
	Retention  time.Duration
	// CommitFn optionally wraps Manifest.CommitWrite (useful in tests to simulate
	// a dropped acknowledgment after a durable commit).
	CommitFn func(context.Context, CommitRequest) (CommitReceipt, error)
}

type pendingCommit struct {
	opID string
	req  CommitRequest
}

// EncryptedSQLiteVM simulates one Particle VM hosting a live decrypted SQLite
// database in private ephemeral storage. Mutations stay local until Save seals
// a consistent snapshot, uploads it to ImmutableStore, and commits to ManifestService.
type EncryptedSQLiteVM struct {
	mu            sync.Mutex
	particleID    string
	vmID          string
	epoch         int64
	baseSeq       int64
	baseDigest    string
	baseVersionID string
	dirty         bool
	crashed       bool
	closed        bool

	dir      string
	dbPath   string
	db       *sql.DB
	store    *ImmutableStore
	manifest *ManifestService
	keys     *KeyStore
	ret      time.Duration
	commitFn func(context.Context, CommitRequest) (CommitReceipt, error)
	pending  *pendingCommit
}

// OpenEncryptedSQLiteVM decrypts and verifies a BlobRecord into private ephemeral
// VM storage and opens a live SQLite database connection on it.
func OpenEncryptedSQLiteVM(ctx context.Context, cfg VMConfig, blob BlobRecord, dek [32]byte) (*EncryptedSQLiteVM, error) {
	if strings.TrimSpace(cfg.ParticleID) == "" || strings.TrimSpace(cfg.VMID) == "" {
		return nil, fmt.Errorf("%w: particle id and VM id required", ErrInvalidInput)
	}
	if cfg.Store == nil || cfg.Manifest == nil {
		return nil, fmt.Errorf("%w: store and manifest service required", ErrInvalidInput)
	}
	if cfg.Keys == nil {
		return nil, fmt.Errorf("%w: key store required", ErrInvalidInput)
	}
	if blob.ParticleID != cfg.ParticleID {
		return nil, fmt.Errorf("%w: blob particle %q does not match VM particle %q", ErrRollbackDetected, blob.ParticleID, cfg.ParticleID)
	}
	if len(blob.Ciphertext) == 0 || sha256Hex(blob.Ciphertext) != blob.Digest {
		return nil, fmt.Errorf("%w: blob ciphertext sha256 mismatch", ErrBlobCorrupted)
	}
	if err := verifyBlobMatchesManifestHead(ctx, cfg.Manifest, cfg.ParticleID, blob); err != nil {
		return nil, err
	}

	plainDB, err := OpenSQLiteBytes(blob.ParticleID, blob.Seq, blob.ParentDigest, dek, blob.Ciphertext)
	if err != nil {
		return nil, err
	}

	dir, err := os.MkdirTemp("", "writestore-vm-*")
	if err != nil {
		return nil, fmt.Errorf("writestore: create vm ephemeral dir: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("writestore: chmod vm ephemeral dir: %w", err)
	}

	dbPath := filepath.Join(dir, "particle.sqlite")
	if err := os.WriteFile(dbPath, plainDB, 0o600); err != nil {
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("writestore: write vm sqlite db: %w", err)
	}

	db, err := openVMSQLite(ctx, dbPath)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}

	commitFn := cfg.CommitFn
	if commitFn == nil {
		commitFn = cfg.Manifest.CommitWrite
	}

	return &EncryptedSQLiteVM{
		particleID:    cfg.ParticleID,
		vmID:          cfg.VMID,
		epoch:         cfg.Epoch,
		baseSeq:       blob.Seq,
		baseDigest:    blob.Digest,
		baseVersionID: blob.VersionID,
		dir:           dir,
		dbPath:        dbPath,
		db:            db,
		store:         cfg.Store,
		manifest:      cfg.Manifest,
		keys:          cfg.Keys,
		ret:           cfg.Retention,
		commitFn:      commitFn,
	}, nil
}

func verifyBlobMatchesManifestHead(ctx context.Context, manifest *ManifestService, particleID string, blob BlobRecord) error {
	head, err := manifest.ReadManifest(ctx, particleID)
	if err != nil {
		return err
	}
	if blob.Seq != head.Seq || blob.Digest != head.Digest || blob.VersionID != head.VersionID {
		return fmt.Errorf("%w: offered snapshot (seq=%d version=%s digest=%s) does not match manifest head (seq=%d version=%s digest=%s)",
			ErrRollbackDetected, blob.Seq, blob.VersionID, blob.Digest, head.Seq, head.VersionID, head.Digest)
	}
	return nil
}

func openVMSQLite(ctx context.Context, dbPath string) (*sql.DB, error) {
	dsn := buildSQLiteFileDSN(dbPath, "_busy_timeout=5000&_journal_mode=DELETE&_synchronous=FULL&_foreign_keys=on")
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, fmt.Errorf("writestore: open vm sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err := checkDBIntegrity(ctx, db); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// ReloadFromBlob replaces the VM's local SQLite state with a verified newer
// snapshot blob (used when a staged replacement VM catches up to a newer head).
func (v *EncryptedSQLiteVM) ReloadFromBlob(ctx context.Context, blob BlobRecord, dek [32]byte) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.crashed || v.closed {
		return ErrVMCrashed
	}
	if blob.ParticleID != v.particleID {
		return fmt.Errorf("%w: blob particle %q does not match %q", ErrRollbackDetected, blob.ParticleID, v.particleID)
	}
	if len(blob.Ciphertext) == 0 || sha256Hex(blob.Ciphertext) != blob.Digest {
		return fmt.Errorf("%w: blob ciphertext sha256 mismatch", ErrBlobCorrupted)
	}
	if err := verifyBlobMatchesManifestHead(ctx, v.manifest, v.particleID, blob); err != nil {
		return err
	}
	plainDB, err := OpenSQLiteBytes(blob.ParticleID, blob.Seq, blob.ParentDigest, dek, blob.Ciphertext)
	if err != nil {
		return err
	}

	nextPath := filepath.Join(v.dir, fmt.Sprintf("particle-seq-%d.sqlite", blob.Seq))
	if err := os.WriteFile(nextPath, plainDB, 0o600); err != nil {
		return fmt.Errorf("writestore: write reloaded sqlite db: %w", err)
	}
	nextDB, err := openVMSQLite(ctx, nextPath)
	if err != nil {
		_ = os.Remove(nextPath)
		return err
	}

	oldDB := v.db
	oldPath := v.dbPath
	v.db = nextDB
	v.dbPath = nextPath
	v.baseSeq = blob.Seq
	v.baseDigest = blob.Digest
	v.baseVersionID = blob.VersionID
	v.dirty = false
	v.pending = nil

	if oldDB != nil {
		_ = oldDB.Close()
	}
	if oldPath != "" && oldPath != nextPath {
		_ = os.Remove(oldPath)
	}
	return nil
}

// Activate transitions a staged VM to an active writer holding newEpoch after CutoverHandoff.
func (v *EncryptedSQLiteVM) Activate(newEpoch int64) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.crashed || v.closed {
		return ErrVMCrashed
	}
	if newEpoch < 1 || newEpoch <= v.epoch {
		return fmt.Errorf("%w: activation epoch %d must exceed current %d", ErrInvalidInput, newEpoch, v.epoch)
	}
	v.epoch = newEpoch
	return nil
}

// Head returns the VM's current fencing epoch and committed base revision metadata.
func (v *EncryptedSQLiteVM) Head() (epoch, baseSeq int64, baseDigest, baseVersionID string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.epoch, v.baseSeq, v.baseDigest, v.baseVersionID
}

// Exec executes a SQL statement against the VM's local ephemeral SQLite DB.
// Mutations are local/uncommitted until Save succeeds. If a prior Save outcome
// is unresolved, Exec fails with ErrPendingCommitUncertain so local state
// cannot diverge from the pending commit.
func (v *EncryptedSQLiteVM) Exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.crashed || v.closed {
		return nil, ErrVMCrashed
	}
	if v.pending != nil {
		return nil, fmt.Errorf("%w: pending op %q", ErrPendingCommitUncertain, v.pending.req.OpID)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	res, err := v.db.ExecContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	v.dirty = true
	return res, nil
}

// Query executes a read query against the VM's local SQLite DB.
func (v *EncryptedSQLiteVM) Query(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.crashed || v.closed {
		return nil, ErrVMCrashed
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return v.db.QueryContext(ctx, query, args...)
}

// QueryStringSlice is a convenience helper reading a single string column into a slice.
func (v *EncryptedSQLiteVM) QueryStringSlice(ctx context.Context, query string, args ...any) ([]string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.crashed || v.closed {
		return nil, ErrVMCrashed
	}
	if ctx == nil {
		ctx = context.Background()
	}
	rows, err := v.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var val string
		if err := rows.Scan(&val); err != nil {
			return nil, err
		}
		out = append(out, val)
	}
	return out, rows.Err()
}

// VerifyIntegrity runs SQLite PRAGMA integrity_check on the VM's live database.
func (v *EncryptedSQLiteVM) VerifyIntegrity(ctx context.Context) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.crashed || v.closed {
		return ErrVMCrashed
	}
	return checkDBIntegrity(ctx, v.db)
}

// Save snapshots the local SQLite database cleanly via VACUUM INTO, encrypts it
// with a fresh 256-bit DEK, uploads it to ImmutableStore, and executes a fenced
// conditional CAS commit on ManifestService. It acknowledges ONLY after the
// manifest commit succeeds.
//
// If a prior Save call with the same opID suffered a transient/transport failure
// (e.g., lost acknowledgment after server commit), calling Save again with the
// same opID replays the exact original CommitRequest to recover the receipt.
func (v *EncryptedSQLiteVM) Save(ctx context.Context, opID string) (CommitReceipt, error) {
	if strings.TrimSpace(opID) == "" {
		return CommitReceipt{}, fmt.Errorf("%w: op_id required", ErrInvalidInput)
	}
	if ctx == nil {
		ctx = context.Background()
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	if v.crashed || v.closed {
		return CommitReceipt{}, ErrVMCrashed
	}
	if v.epoch < 1 {
		return CommitReceipt{}, fmt.Errorf("%w: vm %q has not been activated with a valid epoch", ErrFenced, v.vmID)
	}

	var req CommitRequest
	if v.pending != nil {
		if v.pending.req.OpID != opID {
			return CommitReceipt{}, fmt.Errorf("%w: pending op %q must be resolved before saving %q", ErrPendingCommitUncertain, v.pending.req.OpID, opID)
		}
		// Retry an in-flight commit with the exact same uploaded blob and OpID.
		req = v.pending.req
	} else {
		snapBytes, err := snapshotSQLiteViaVacuumInto(ctx, v.db, v.dir)
		if err != nil {
			return CommitReceipt{}, err
		}
		newSeq := v.baseSeq + 1
		keyID, dek, err := v.keys.Generate(fmt.Sprintf("%s-seq%d", v.particleID, newSeq))
		if err != nil {
			return CommitReceipt{}, err
		}
		ciphertext, err := SealSQLiteBytes(v.particleID, newSeq, v.baseDigest, dek, snapBytes)
		clear(dek[:])
		if err != nil {
			return CommitReceipt{}, err
		}
		verSuffix, err := randomHex(8)
		if err != nil {
			return CommitReceipt{}, err
		}
		var createdAt, retUntil time.Time
		if v.ret > 0 {
			createdAt = v.store.Now()
			retUntil = createdAt.Add(v.ret)
		}
		blob := BlobRecord{
			ParticleID:     v.particleID,
			VersionID:      fmt.Sprintf("%s-v%d-%s", v.particleID, newSeq, verSuffix),
			Seq:            newSeq,
			Digest:         sha256Hex(ciphertext),
			ParentDigest:   v.baseDigest,
			KeyID:          keyID,
			Ciphertext:     ciphertext,
			CreatedAt:      createdAt,
			RetentionUntil: retUntil,
		}
		stored, err := v.store.PutObject(blob)
		if err != nil {
			return CommitReceipt{}, fmt.Errorf("writestore: upload snapshot: %w", err)
		}

		req = CommitRequest{
			ParticleID:   v.particleID,
			VMID:         v.vmID,
			Epoch:        v.epoch,
			ParentSeq:    v.baseSeq,
			ParentDigest: v.baseDigest,
			NewSeq:       newSeq,
			NewDigest:    stored.Digest,
			VersionID:    stored.VersionID,
			KeyID:        stored.KeyID,
			OpID:         opID,
		}
		v.pending = &pendingCommit{opID: opID, req: req}
	}

	receipt, err := v.commitFn(ctx, req)
	if err != nil {
		if isDefinitiveCommitRejection(err) {
			v.pending = nil
		}
		return CommitReceipt{}, err
	}

	// Acknowledge ONLY after CommitWrite durably succeeded.
	v.pending = nil
	v.baseSeq = receipt.Seq
	v.baseDigest = receipt.Digest
	v.baseVersionID = receipt.VersionID
	v.dirty = false
	return receipt, nil
}

func isDefinitiveCommitRejection(err error) bool {
	return errors.Is(err, ErrFenced) ||
		errors.Is(err, ErrParentMismatch) ||
		errors.Is(err, ErrOpIDConflict) ||
		errors.Is(err, ErrBlobNotDurable) ||
		errors.Is(err, ErrNotFound) ||
		errors.Is(err, ErrInvalidInput)
}

// Crash abruptly destroys the VM's local SQLite database and ephemeral storage
// without uploading or committing any dirty edits.
func (v *EncryptedSQLiteVM) Crash() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.crashed || v.closed {
		return nil
	}
	v.crashed = true
	v.pending = nil
	var closeErr error
	if v.db != nil {
		closeErr = v.db.Close()
		v.db = nil
	}
	var rmErr error
	if v.dir != "" {
		rmErr = os.RemoveAll(v.dir)
		v.dir = ""
	}
	return errors.Join(closeErr, rmErr)
}

// Close cleanly shuts down the VM and deletes its private ephemeral directory.
func (v *EncryptedSQLiteVM) Close() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.closed {
		return nil
	}
	v.closed = true
	v.pending = nil
	var closeErr error
	if v.db != nil {
		closeErr = v.db.Close()
		v.db = nil
	}
	var rmErr error
	if v.dir != "" {
		rmErr = os.RemoveAll(v.dir)
		v.dir = ""
	}
	return errors.Join(closeErr, rmErr)
}
