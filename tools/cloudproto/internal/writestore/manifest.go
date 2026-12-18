package writestore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

var (
	// ErrFenced indicates a writer's epoch or VM identity no longer owns the particle.
	ErrFenced = errors.New("writestore: writer fenced")
	// ErrParentMismatch indicates a commit's parent (seq, digest) does not match manifest head.
	ErrParentMismatch = errors.New("writestore: parent seq or digest mismatch")
	// ErrBlobNotDurable indicates the referenced encrypted blob is missing or mismatched in ImmutableStore.
	ErrBlobNotDurable = errors.New("writestore: blob not durable in immutable store")
	// ErrRollbackDetected indicates a staging or catch-up snapshot does not match the current manifest head.
	ErrRollbackDetected = errors.New("writestore: stale snapshot rollback detected")
	// ErrStaleCutover indicates the active writer advanced the manifest while staging was in flight.
	ErrStaleCutover = errors.New("writestore: staging head is stale at cutover")
	// ErrNoStaging indicates no matching active staging slot exists for the particle and VM.
	ErrNoStaging = errors.New("writestore: no matching staging slot")
	// ErrRecoveryUnauthorized indicates the caller lacks a valid separate-role RecoveryAuthority.
	ErrRecoveryUnauthorized = errors.New("writestore: recovery authority required")
	// ErrOpIDConflict indicates an operation ID was reused with different commit parameters.
	ErrOpIDConflict = errors.New("writestore: op_id already used for a different commit")
)

const manifestSchema = `
CREATE TABLE IF NOT EXISTS manifests (
	particle_id TEXT PRIMARY KEY,
	epoch INTEGER NOT NULL,
	owner_vm TEXT NOT NULL,
	seq INTEGER NOT NULL,
	digest TEXT NOT NULL,
	parent_digest TEXT NOT NULL,
	version_id TEXT NOT NULL,
	key_id TEXT NOT NULL,
	source_revision INTEGER,
	updated_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS commits (
	particle_id TEXT NOT NULL,
	seq INTEGER NOT NULL,
	epoch INTEGER NOT NULL,
	owner_vm TEXT NOT NULL,
	digest TEXT NOT NULL,
	parent_digest TEXT NOT NULL,
	version_id TEXT NOT NULL,
	op_id TEXT NOT NULL,
	source_revision INTEGER,
	PRIMARY KEY (particle_id, seq),
	UNIQUE (particle_id, op_id)
);

CREATE TABLE IF NOT EXISTS staging (
	particle_id TEXT PRIMARY KEY,
	vm_id TEXT NOT NULL,
	base_seq INTEGER NOT NULL,
	base_digest TEXT NOT NULL,
	version_id TEXT NOT NULL
);
`

// Manifest is the authoritative strongly-consistent head state for one Particle.
type Manifest struct {
	ParticleID        string
	Epoch             int64
	OwnerVM           string
	Seq               int64
	Digest            string
	ParentDigest      string
	VersionID         string
	KeyID             string
	SourceRevision    int64
	HasSourceRevision bool
	UpdatedAt         time.Time
}

// CommitRecord is one immutable entry in the linear durable commit audit log.
type CommitRecord struct {
	ParticleID        string
	Seq               int64
	Epoch             int64
	OwnerVM           string
	Digest            string
	ParentDigest      string
	VersionID         string
	OpID              string
	SourceRevision    int64
	HasSourceRevision bool
}

// ManifestOption configures a ManifestService.
type ManifestOption func(*ManifestService)

// WithManifestClock injects a deterministic clock for timestamps and token expiry.
func WithManifestClock(now func() time.Time) ManifestOption {
	return func(m *ManifestService) {
		if now != nil {
			m.now = now
		}
	}
}

// WithRecoveryRole configures the separate-authority RecoveryRole verified by OperatorRestore.
func WithRecoveryRole(role *RecoveryRole) ManifestOption {
	return func(m *ManifestService) {
		m.recoveryRole = role
	}
}

// ManifestService provides a strongly-consistent, durable conditional CAS
// control manifest backed by SQLite in EXCLUSIVE + FULL synchronous mode.
type ManifestService struct {
	mu           sync.Mutex
	db           *sql.DB
	store        *ImmutableStore
	recoveryRole *RecoveryRole
	now          func() time.Time
}

// OpenManifestService opens or initializes a durable ManifestService at dbPath.
func OpenManifestService(dbPath string, store *ImmutableStore, opts ...ManifestOption) (*ManifestService, error) {
	if strings.TrimSpace(dbPath) == "" {
		return nil, fmt.Errorf("%w: manifest db path required", ErrInvalidInput)
	}
	if store == nil {
		return nil, fmt.Errorf("%w: immutable store required", ErrInvalidInput)
	}
	absPath, err := filepath.Abs(dbPath)
	if err != nil {
		return nil, fmt.Errorf("writestore: resolve manifest db path: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(absPath), 0o700); err != nil {
		return nil, fmt.Errorf("writestore: create manifest dir: %w", err)
	}
	f, err := os.OpenFile(absPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("writestore: open manifest db file: %w", err)
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("writestore: close initial manifest db file: %w", err)
	}

	dsn := buildSQLiteFileDSN(absPath, "_busy_timeout=5000&_locking_mode=EXCLUSIVE&_synchronous=FULL&_txlock=immediate&_foreign_keys=on")
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, fmt.Errorf("writestore: open sqlite manifest: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	if _, err := db.Exec(`PRAGMA locking_mode = EXCLUSIVE; PRAGMA synchronous = FULL; PRAGMA journal_mode = DELETE;`); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("writestore: configure sqlite pragmas: %w", err)
	}
	if _, err := db.Exec(manifestSchema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("writestore: init manifest schema: %w", err)
	}

	svc := &ManifestService{
		db:    db,
		store: store,
		now:   time.Now,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(svc)
		}
	}
	return svc, nil
}

func buildSQLiteFileDSN(absPath, rawQuery string) string {
	slashPath := filepath.ToSlash(absPath)
	if runtime.GOOS == "windows" {
		if !strings.HasPrefix(slashPath, "/") && !strings.HasPrefix(slashPath, "//") {
			slashPath = "/" + slashPath
		}
	} else if !strings.HasPrefix(slashPath, "/") {
		slashPath = "/" + slashPath
	}
	u := url.URL{
		Scheme:   "file",
		Path:     slashPath,
		RawQuery: rawQuery,
	}
	return u.String()
}

// Close closes the underlying SQLite database connection.
func (m *ManifestService) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.db == nil {
		return nil
	}
	err := m.db.Close()
	m.db = nil
	return err
}

func (m *ManifestService) withTx(ctx context.Context, fn func(*sql.Tx) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.db == nil {
		return errors.New("writestore: manifest service closed")
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func readManifestTx(ctx context.Context, tx *sql.Tx, particleID string) (Manifest, error) {
	var (
		man       Manifest
		sourceRev sql.NullInt64
		updatedAt int64
	)
	err := tx.QueryRowContext(ctx, `
		SELECT particle_id, epoch, owner_vm, seq, digest, parent_digest, version_id, key_id, source_revision, updated_at
		FROM manifests
		WHERE particle_id = ?`, particleID).Scan(
		&man.ParticleID,
		&man.Epoch,
		&man.OwnerVM,
		&man.Seq,
		&man.Digest,
		&man.ParentDigest,
		&man.VersionID,
		&man.KeyID,
		&sourceRev,
		&updatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Manifest{}, fmt.Errorf("%w: particle %q", ErrNotFound, particleID)
	}
	if err != nil {
		return Manifest{}, err
	}
	if sourceRev.Valid {
		man.SourceRevision = sourceRev.Int64
		man.HasSourceRevision = true
	}
	man.UpdatedAt = time.Unix(0, updatedAt).UTC()
	return man, nil
}

func readStagingTx(ctx context.Context, tx *sql.Tx, particleID string) (StagedState, bool, error) {
	var st StagedState
	err := tx.QueryRowContext(ctx, `
		SELECT particle_id, vm_id, base_seq, base_digest, version_id
		FROM staging
		WHERE particle_id = ?`, particleID).Scan(
		&st.ParticleID,
		&st.VMID,
		&st.BaseSeq,
		&st.BaseDigest,
		&st.VersionID,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return StagedState{}, false, nil
	}
	if err != nil {
		return StagedState{}, false, err
	}
	return st, true, nil
}

// ReadManifest performs a strongly-consistent read of the current manifest head.
func (m *ManifestService) ReadManifest(ctx context.Context, particleID string) (Manifest, error) {
	if strings.TrimSpace(particleID) == "" {
		return Manifest{}, fmt.Errorf("%w: particle id required", ErrInvalidInput)
	}
	var out Manifest
	err := m.withTx(ctx, func(tx *sql.Tx) error {
		man, err := readManifestTx(ctx, tx, particleID)
		if err != nil {
			return err
		}
		out = man
		return nil
	})
	return out, err
}

// ReadStaging performs a strongly-consistent read of any active staging slot.
func (m *ManifestService) ReadStaging(ctx context.Context, particleID string) (StagedState, bool, error) {
	if strings.TrimSpace(particleID) == "" {
		return StagedState{}, false, fmt.Errorf("%w: particle id required", ErrInvalidInput)
	}
	var (
		st StagedState
		ok bool
	)
	err := m.withTx(ctx, func(tx *sql.Tx) error {
		var err error
		st, ok, err = readStagingTx(ctx, tx, particleID)
		return err
	})
	return st, ok, err
}

// ListCommits returns the full durable linear commit history for a particle in seq order.
func (m *ManifestService) ListCommits(ctx context.Context, particleID string) ([]CommitRecord, error) {
	if strings.TrimSpace(particleID) == "" {
		return nil, fmt.Errorf("%w: particle id required", ErrInvalidInput)
	}
	var out []CommitRecord
	err := m.withTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `
			SELECT particle_id, seq, epoch, owner_vm, digest, parent_digest, version_id, op_id, source_revision
			FROM commits
			WHERE particle_id = ?
			ORDER BY seq ASC`, particleID)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()

		for rows.Next() {
			var (
				rec       CommitRecord
				sourceRev sql.NullInt64
			)
			if err := rows.Scan(
				&rec.ParticleID,
				&rec.Seq,
				&rec.Epoch,
				&rec.OwnerVM,
				&rec.Digest,
				&rec.ParentDigest,
				&rec.VersionID,
				&rec.OpID,
				&sourceRev,
			); err != nil {
				return err
			}
			if sourceRev.Valid {
				rec.SourceRevision = sourceRev.Int64
				rec.HasSourceRevision = true
			}
			out = append(out, rec)
		}
		return rows.Err()
	})
	return out, err
}
