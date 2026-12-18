package writestore

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "github.com/mattn/go-sqlite3"
)

const (
	wsEnvelopeMagic    = "WSDB"
	wsEnvelopeVersion  = byte(1)
	wsGCMNonceSize     = 12
	wsGCMTagSize       = 16
	wsEnvelopeHdrSize  = len(wsEnvelopeMagic) + 1 + wsGCMNonceSize
	wsMinCiphertextLen = wsEnvelopeHdrSize + wsGCMTagSize
	sqliteHeaderLen    = 100
	sqliteHeaderMagic  = "SQLite format 3\x00"
)

var (
	// ErrAuthFailed indicates AES-256-GCM authentication failed (wrong key, tampered ciphertext, or mismatched AAD).
	ErrAuthFailed = errors.New("writestore: snapshot decryption/authentication failed")
	// ErrKeyNotFound indicates the requested DEK key ID is not registered in the KeyStore.
	ErrKeyNotFound = errors.New("writestore: key id not found")
)

// KeyStore is a thread-safe per-version DEK registry simulating KMS-protected
// data keys. Every sealed revision uses a distinct 256-bit DEK.
type KeyStore struct {
	mu   sync.RWMutex
	keys map[string][32]byte
}

// NewKeyStore creates an empty KeyStore.
func NewKeyStore() *KeyStore {
	return &KeyStore{keys: make(map[string][32]byte)}
}

// Register stores a 256-bit DEK under keyID, rejecting overwrites of existing key IDs.
func (ks *KeyStore) Register(keyID string, dek [32]byte) error {
	if strings.TrimSpace(keyID) == "" {
		return fmt.Errorf("%w: key id required", ErrInvalidInput)
	}
	ks.mu.Lock()
	defer ks.mu.Unlock()
	if _, exists := ks.keys[keyID]; exists {
		return fmt.Errorf("%w: key id %q already exists", ErrAlreadyExists, keyID)
	}
	ks.keys[keyID] = dek
	return nil
}

// Get retrieves a copy of the DEK for keyID.
func (ks *KeyStore) Get(keyID string) ([32]byte, error) {
	ks.mu.RLock()
	defer ks.mu.RUnlock()
	dek, ok := ks.keys[keyID]
	if !ok {
		return [32]byte{}, fmt.Errorf("%w: %q", ErrKeyNotFound, keyID)
	}
	return dek, nil
}

// Generate creates and registers a brand-new 256-bit DEK with a unique keyID.
func (ks *KeyStore) Generate(prefix string) (string, [32]byte, error) {
	var dek [32]byte
	if _, err := rand.Read(dek[:]); err != nil {
		return "", [32]byte{}, fmt.Errorf("writestore: generate dek: %w", err)
	}
	suffix, err := randomHex(8)
	if err != nil {
		return "", [32]byte{}, err
	}
	if strings.TrimSpace(prefix) == "" {
		prefix = "dek"
	}
	keyID := fmt.Sprintf("%s-%s", prefix, suffix)
	if ks != nil {
		if err := ks.Register(keyID, dek); err != nil {
			return "", [32]byte{}, err
		}
	}
	return keyID, dek, nil
}

func randomHex(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("writestore: random bytes: %w", err)
	}
	return hex.EncodeToString(b), nil
}

func buildSnapshotAAD(particleID string, seq int64, parentDigest string) []byte {
	aad := make([]byte, 0, len(wsEnvelopeMagic)+1+4+len(particleID)+8+4+len(parentDigest))
	aad = append(aad, wsEnvelopeMagic...)
	aad = append(aad, wsEnvelopeVersion)
	aad = binary.BigEndian.AppendUint32(aad, uint32(len(particleID)))
	aad = append(aad, particleID...)
	aad = binary.BigEndian.AppendUint64(aad, uint64(seq))
	aad = binary.BigEndian.AppendUint32(aad, uint32(len(parentDigest)))
	aad = append(aad, parentDigest...)
	return aad
}

func validateSQLiteBytes(dbBytes []byte) error {
	if len(dbBytes) < sqliteHeaderLen || string(dbBytes[:len(sqliteHeaderMagic)]) != sqliteHeaderMagic {
		return fmt.Errorf("%w: payload is not a valid SQLite database", ErrInvalidInput)
	}
	return nil
}

// SealSQLiteBytes encrypts standalone SQLite database bytes with AES-256-GCM,
// authenticating (particleID, seq, parentDigest) as AAD.
func SealSQLiteBytes(particleID string, seq int64, parentDigest string, dek [32]byte, dbBytes []byte) ([]byte, error) {
	if strings.TrimSpace(particleID) == "" || seq < 0 {
		return nil, fmt.Errorf("%w: invalid particle id or seq", ErrInvalidInput)
	}
	if err := validateSQLiteBytes(dbBytes); err != nil {
		return nil, err
	}

	block, err := aes.NewCipher(dek[:])
	if err != nil {
		return nil, fmt.Errorf("writestore: init aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("writestore: init gcm: %w", err)
	}

	out := make([]byte, wsEnvelopeHdrSize, wsEnvelopeHdrSize+len(dbBytes)+wsGCMTagSize)
	copy(out[:len(wsEnvelopeMagic)], wsEnvelopeMagic)
	out[len(wsEnvelopeMagic)] = wsEnvelopeVersion
	nonce := out[len(wsEnvelopeMagic)+1 : wsEnvelopeHdrSize]
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("writestore: generate gcm nonce: %w", err)
	}

	aad := buildSnapshotAAD(particleID, seq, parentDigest)
	return gcm.Seal(out, nonce, dbBytes, aad), nil
}

// OpenSQLiteBytes authenticates and decrypts an AES-256-GCM sealed SQLite
// snapshot bound to (particleID, seq, parentDigest).
func OpenSQLiteBytes(particleID string, seq int64, parentDigest string, dek [32]byte, ciphertext []byte) ([]byte, error) {
	if len(ciphertext) < wsMinCiphertextLen {
		return nil, fmt.Errorf("%w: truncated ciphertext", ErrAuthFailed)
	}
	if string(ciphertext[:len(wsEnvelopeMagic)]) != wsEnvelopeMagic {
		return nil, fmt.Errorf("%w: unknown envelope magic", ErrAuthFailed)
	}
	if ciphertext[len(wsEnvelopeMagic)] != wsEnvelopeVersion {
		return nil, fmt.Errorf("%w: unsupported envelope version", ErrAuthFailed)
	}

	block, err := aes.NewCipher(dek[:])
	if err != nil {
		return nil, fmt.Errorf("writestore: init aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("writestore: init gcm: %w", err)
	}

	nonce := ciphertext[len(wsEnvelopeMagic)+1 : wsEnvelopeHdrSize]
	sealed := ciphertext[wsEnvelopeHdrSize:]
	aad := buildSnapshotAAD(particleID, seq, parentDigest)
	plain, err := gcm.Open(nil, nonce, sealed, aad)
	if err != nil {
		return nil, ErrAuthFailed
	}
	if err := validateSQLiteBytes(plain); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrAuthFailed, err)
	}
	return plain, nil
}

func verifySQLiteFileIntegrity(ctx context.Context, dbPath string) error {
	dsn := buildSQLiteFileDSN(dbPath, "mode=ro&_busy_timeout=5000")
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return fmt.Errorf("writestore: open sqlite for integrity check: %w", err)
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	return checkDBIntegrity(ctx, db)
}

func checkDBIntegrity(ctx context.Context, db *sql.DB) error {
	if ctx == nil {
		ctx = context.Background()
	}
	rows, err := db.QueryContext(ctx, `PRAGMA integrity_check`)
	if err != nil {
		return fmt.Errorf("writestore: sqlite integrity_check: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var results []string
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			return err
		}
		results = append(results, line)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(results) != 1 || results[0] != "ok" {
		return fmt.Errorf("writestore: sqlite integrity_check failed: %v", results)
	}
	return nil
}

func snapshotSQLiteViaVacuumInto(ctx context.Context, db *sql.DB, workDir string) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	suffix, err := randomHex(8)
	if err != nil {
		return nil, err
	}
	snapPath := filepath.Join(workDir, "snap-"+suffix+".sqlite")
	defer func() { _ = os.Remove(snapPath) }()

	if _, err := db.ExecContext(ctx, `VACUUM INTO ?`, snapPath); err != nil {
		return nil, fmt.Errorf("writestore: vacuum into snapshot: %w", err)
	}
	if err := os.Chmod(snapPath, 0o600); err != nil {
		return nil, fmt.Errorf("writestore: chmod snapshot: %w", err)
	}
	if err := verifySQLiteFileIntegrity(ctx, snapPath); err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(snapPath)
	if err != nil {
		return nil, fmt.Errorf("writestore: read snapshot bytes: %w", err)
	}
	if err := validateSQLiteBytes(raw); err != nil {
		return nil, err
	}
	return raw, nil
}

// BootstrapGenesisSQLite creates an initial standalone SQLite database, runs
// initSQL against it, seals it with a fresh 256-bit DEK at seq=0, and returns
// the resulting immutable BlobRecord and DEK (not yet uploaded to ImmutableStore).
func BootstrapGenesisSQLite(ctx context.Context, particleID string, keys *KeyStore, initSQL func(*sql.DB) error, retention time.Duration) (BlobRecord, [32]byte, error) {
	if strings.TrimSpace(particleID) == "" {
		return BlobRecord{}, [32]byte{}, fmt.Errorf("%w: particle id required", ErrInvalidInput)
	}
	workDir, err := os.MkdirTemp("", "writestore-genesis-*")
	if err != nil {
		return BlobRecord{}, [32]byte{}, fmt.Errorf("writestore: create genesis workspace: %w", err)
	}
	defer func() { _ = os.RemoveAll(workDir) }()
	if err := os.Chmod(workDir, 0o700); err != nil {
		return BlobRecord{}, [32]byte{}, err
	}

	dbPath := filepath.Join(workDir, "genesis.sqlite")
	dsn := buildSQLiteFileDSN(dbPath, "_busy_timeout=5000&_journal_mode=DELETE&_synchronous=FULL")
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return BlobRecord{}, [32]byte{}, fmt.Errorf("writestore: open genesis db: %w", err)
	}
	db.SetMaxOpenConns(1)
	if initSQL != nil {
		if err := initSQL(db); err != nil {
			_ = db.Close()
			return BlobRecord{}, [32]byte{}, fmt.Errorf("writestore: init genesis schema: %w", err)
		}
	}
	snapBytes, err := snapshotSQLiteViaVacuumInto(ctx, db, workDir)
	closeErr := db.Close()
	if err != nil {
		return BlobRecord{}, [32]byte{}, err
	}
	if closeErr != nil {
		return BlobRecord{}, [32]byte{}, closeErr
	}

	keyID, dek, err := keys.Generate(particleID + "-seq0")
	if err != nil {
		return BlobRecord{}, [32]byte{}, err
	}
	ciphertext, err := SealSQLiteBytes(particleID, 0, "", dek, snapBytes)
	if err != nil {
		return BlobRecord{}, [32]byte{}, err
	}
	verSuffix, err := randomHex(8)
	if err != nil {
		return BlobRecord{}, [32]byte{}, err
	}
	var createdAt, retUntil time.Time
	if retention > 0 {
		createdAt = time.Now().UTC()
		retUntil = createdAt.Add(retention)
	}
	blob := BlobRecord{
		ParticleID:     particleID,
		VersionID:      fmt.Sprintf("%s-v0-%s", particleID, verSuffix),
		Seq:            0,
		Digest:         sha256Hex(ciphertext),
		ParentDigest:   "",
		KeyID:          keyID,
		Ciphertext:     ciphertext,
		CreatedAt:      createdAt,
		RetentionUntil: retUntil,
	}
	return blob, dek, nil
}

// MakeResealFunc builds a ResealFunc for OperatorRestore that decrypts a
// verified historical blob using its recorded DEK in keys, validates SQLite
// integrity, generates a brand-new 256-bit DEK under newKeyID, and re-encrypts
// the database under (particleID, newSeq, parentDigest).
func MakeResealFunc(keys *KeyStore, retention time.Duration) ResealFunc {
	return func(historicalBlob BlobRecord, newSeq int64, parentDigest, newKeyID string) (BlobRecord, error) {
		if keys == nil {
			return BlobRecord{}, fmt.Errorf("%w: keystore required for reseal", ErrInvalidInput)
		}
		oldDEK, err := keys.Get(historicalBlob.KeyID)
		if err != nil {
			return BlobRecord{}, fmt.Errorf("writestore: load historical key %q: %w", historicalBlob.KeyID, err)
		}
		plainDB, err := OpenSQLiteBytes(historicalBlob.ParticleID, historicalBlob.Seq, historicalBlob.ParentDigest, oldDEK, historicalBlob.Ciphertext)
		clear(oldDEK[:])
		if err != nil {
			return BlobRecord{}, fmt.Errorf("writestore: decrypt historical blob: %w", err)
		}

		// Verify SQLite integrity before resealing under the new revision.
		workDir, err := os.MkdirTemp("", "writestore-reseal-*")
		if err != nil {
			return BlobRecord{}, fmt.Errorf("writestore: create reseal workspace: %w", err)
		}
		defer func() { _ = os.RemoveAll(workDir) }()
		checkPath := filepath.Join(workDir, "verify.sqlite")
		if err := os.WriteFile(checkPath, plainDB, 0o600); err != nil {
			return BlobRecord{}, fmt.Errorf("writestore: write reseal verification db: %w", err)
		}
		if err := verifySQLiteFileIntegrity(context.Background(), checkPath); err != nil {
			return BlobRecord{}, fmt.Errorf("writestore: historical sqlite corrupted: %w", err)
		}

		var newDEK [32]byte
		if _, err := rand.Read(newDEK[:]); err != nil {
			return BlobRecord{}, fmt.Errorf("writestore: generate fresh restore dek: %w", err)
		}
		ciphertext, err := SealSQLiteBytes(historicalBlob.ParticleID, newSeq, parentDigest, newDEK, plainDB)
		if err != nil {
			clear(newDEK[:])
			return BlobRecord{}, err
		}
		if err := keys.Register(newKeyID, newDEK); err != nil {
			clear(newDEK[:])
			return BlobRecord{}, err
		}
		clear(newDEK[:])

		verSuffix, err := randomHex(8)
		if err != nil {
			return BlobRecord{}, err
		}
		var createdAt, retUntil time.Time
		if retention > 0 {
			createdAt = time.Now().UTC()
			retUntil = createdAt.Add(retention)
		}
		return BlobRecord{
			ParticleID:     historicalBlob.ParticleID,
			VersionID:      fmt.Sprintf("%s-v%d-restore-%s", historicalBlob.ParticleID, newSeq, verSuffix),
			Seq:            newSeq,
			Digest:         sha256Hex(ciphertext),
			ParentDigest:   parentDigest,
			KeyID:          newKeyID,
			Ciphertext:     ciphertext,
			CreatedAt:      createdAt,
			RetentionUntil: retUntil,
		}, nil
	}
}
