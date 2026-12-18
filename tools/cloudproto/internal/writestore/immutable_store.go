// Package writestore implements single-writer fencing, durable conditional
// commit semantics, rollback prevention, immutable versioned object storage
// with Object Lock retention, and separate-authority operator restore for
// server-side Particles.
package writestore

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	// ErrInvalidInput indicates a malformed argument or invariant violation in a request.
	ErrInvalidInput = errors.New("writestore: invalid input")
	// ErrNotFound indicates the requested particle or historical revision does not exist.
	ErrNotFound = errors.New("writestore: not found")
	// ErrAlreadyExists indicates an immutable object, particle, or active staging slot already exists.
	ErrAlreadyExists = errors.New("writestore: already exists")
	// ErrDigestConflict indicates an object with conflicting digest or metadata already exists.
	ErrDigestConflict = errors.New("writestore: digest conflict")
	// ErrBlobNotFound indicates an object version does not exist in ImmutableStore.
	ErrBlobNotFound = errors.New("writestore: blob not found")
	// ErrBlobCorrupted indicates ciphertext failed SHA-256 integrity verification.
	ErrBlobCorrupted = errors.New("writestore: blob ciphertext integrity check failed")
	// ErrRetentionActive indicates Object Lock retention or a legal hold prevents deletion.
	ErrRetentionActive = errors.New("writestore: object lock retention or legal hold active")
	// ErrDeleteUnauthorized indicates the caller lacks a valid separate-role DeleteAuthority.
	ErrDeleteUnauthorized = errors.New("writestore: delete authority required")
)

// BlobRecord represents one immutable encrypted SQLite snapshot stored in ImmutableStore.
type BlobRecord struct {
	ParticleID     string
	VersionID      string
	Seq            int64
	Digest         string
	ParentDigest   string
	KeyID          string
	Ciphertext     []byte
	CreatedAt      time.Time
	RetentionUntil time.Time
	LegalHold      bool
}

// clone returns a deep copy of the BlobRecord so callers cannot alias stored ciphertext.
func (b BlobRecord) clone() BlobRecord {
	cp := b
	if b.Ciphertext != nil {
		cp.Ciphertext = make([]byte, len(b.Ciphertext))
		copy(cp.Ciphertext, b.Ciphertext)
	}
	return cp
}

// DeleteRole represents a separate IAM/storage administration role authorized
// to issue short-lived DeleteAuthority capabilities for expired objects.
// Writers, routers, and recovery operators do not possess this role.
type DeleteRole struct {
	key [32]byte
}

// NewDeleteRole creates a new DeleteRole backed by a fresh 256-bit secret key.
func NewDeleteRole() (*DeleteRole, error) {
	var r DeleteRole
	if _, err := rand.Read(r.key[:]); err != nil {
		return nil, fmt.Errorf("writestore: generate delete role key: %w", err)
	}
	return &r, nil
}

// DeleteAuthority is a signed capability token authorizing deletion of one
// specific object version once Object Lock retention and legal hold permit it.
type DeleteAuthority struct {
	Actor      string
	ParticleID string
	VersionID  string
	Reason     string
	ExpiresAt  time.Time
	MAC        []byte
}

// IssueDeleteAuthority mints a signed capability scoped to (particleID, versionID).
func (r *DeleteRole) IssueDeleteAuthority(actor, particleID, versionID, reason string, expiresAt time.Time) DeleteAuthority {
	auth := DeleteAuthority{
		Actor:      actor,
		ParticleID: particleID,
		VersionID:  versionID,
		Reason:     reason,
		ExpiresAt:  expiresAt.UTC(),
	}
	auth.MAC = r.computeMAC(auth)
	return auth
}

func (r *DeleteRole) verify(auth DeleteAuthority, particleID, versionID string, now time.Time) error {
	if r == nil {
		return ErrDeleteUnauthorized
	}
	if strings.TrimSpace(auth.Actor) == "" || strings.TrimSpace(auth.Reason) == "" {
		return fmt.Errorf("%w: missing actor or reason", ErrDeleteUnauthorized)
	}
	if auth.ParticleID != particleID || auth.VersionID != versionID {
		return fmt.Errorf("%w: authority scope mismatch", ErrDeleteUnauthorized)
	}
	if auth.ExpiresAt.IsZero() || !now.Before(auth.ExpiresAt) {
		return fmt.Errorf("%w: delete authority expired", ErrDeleteUnauthorized)
	}
	expected := r.computeMAC(auth)
	if len(auth.MAC) != len(expected) || !hmac.Equal(auth.MAC, expected) {
		return fmt.Errorf("%w: invalid delete authority signature", ErrDeleteUnauthorized)
	}
	return nil
}

func (r *DeleteRole) computeMAC(auth DeleteAuthority) []byte {
	mac := hmac.New(sha256.New, r.key[:])
	writeMACField(mac, "writestore-delete-authority-v1")
	writeMACField(mac, auth.Actor)
	writeMACField(mac, auth.ParticleID)
	writeMACField(mac, auth.VersionID)
	writeMACField(mac, auth.Reason)
	var ts [8]byte
	binary.BigEndian.PutUint64(ts[:], uint64(auth.ExpiresAt.UTC().UnixNano()))
	_, _ = mac.Write(ts[:])
	return mac.Sum(nil)
}

func writeMACField(h interface{ Write([]byte) (int, error) }, s string) {
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(s)))
	_, _ = h.Write(lenBuf[:])
	_, _ = h.Write([]byte(s))
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func isValidHexDigest(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// ImmutableStoreOption configures an ImmutableStore.
type ImmutableStoreOption func(*ImmutableStore)

// WithStoreClock injects a deterministic clock for Object Lock retention checks.
func WithStoreClock(now func() time.Time) ImmutableStoreOption {
	return func(s *ImmutableStore) {
		if now != nil {
			s.now = now
		}
	}
}

// WithDeleteRole attaches the separate-authority DeleteRole permitted to delete
// expired, non-held object versions.
func WithDeleteRole(role *DeleteRole) ImmutableStoreOption {
	return func(s *ImmutableStore) {
		s.deleteRole = role
	}
}

// WithDefaultRetention configures a minimum Object Lock retention duration
// enforced by PutObject (taking the later of caller-supplied RetentionUntil
// and now + defaultRetention).
func WithDefaultRetention(d time.Duration) ImmutableStoreOption {
	return func(s *ImmutableStore) {
		if d > 0 {
			s.defaultRetention = d
		}
	}
}

type versionKey struct {
	particleID string
	versionID  string
}

type digestKey struct {
	particleID string
	digest     string
}

// ImmutableStore provides S3 Versioning + Object Lock semantics for encrypted
// SQLite snapshot blobs. Objects are write-once, verified by SHA-256 digest on
// write and read, and protected against premature or unauthorized deletion.
type ImmutableStore struct {
	mu               sync.RWMutex
	now              func() time.Time
	deleteRole       *DeleteRole
	defaultRetention time.Duration

	byVersion map[versionKey]BlobRecord
	byDigest  map[digestKey]string // maps (particleID, digest) -> versionID
}

// NewImmutableStore constructs a new ImmutableStore.
func NewImmutableStore(opts ...ImmutableStoreOption) *ImmutableStore {
	s := &ImmutableStore{
		now:       time.Now,
		byVersion: make(map[versionKey]BlobRecord),
		byDigest:  make(map[digestKey]string),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// Now returns the current UTC time according to the store's configured clock.
func (s *ImmutableStore) Now() time.Time {
	s.mu.RLock()
	clock := s.now
	s.mu.RUnlock()
	return clock().UTC()
}

// PutObject durably stores a new immutable encrypted snapshot version.
// It rejects overwriting an existing (ParticleID, VersionID), a mismatched
// ciphertext digest, or a conflicting digest already recorded for the particle.
func (s *ImmutableStore) PutObject(rec BlobRecord) (BlobRecord, error) {
	if strings.TrimSpace(rec.ParticleID) == "" {
		return BlobRecord{}, fmt.Errorf("%w: particle id required", ErrInvalidInput)
	}
	if strings.TrimSpace(rec.VersionID) == "" {
		return BlobRecord{}, fmt.Errorf("%w: version id required", ErrInvalidInput)
	}
	if strings.TrimSpace(rec.KeyID) == "" {
		return BlobRecord{}, fmt.Errorf("%w: key id required", ErrInvalidInput)
	}
	if rec.Seq < 0 {
		return BlobRecord{}, fmt.Errorf("%w: seq must be non-negative", ErrInvalidInput)
	}
	if len(rec.Ciphertext) == 0 {
		return BlobRecord{}, fmt.Errorf("%w: ciphertext required", ErrInvalidInput)
	}
	if rec.Seq == 0 {
		if rec.ParentDigest != "" {
			return BlobRecord{}, fmt.Errorf("%w: genesis blob must have empty parent digest", ErrInvalidInput)
		}
	} else {
		if !isValidHexDigest(rec.ParentDigest) {
			return BlobRecord{}, fmt.Errorf("%w: non-genesis blob requires valid parent digest", ErrInvalidInput)
		}
	}

	computed := sha256Hex(rec.Ciphertext)
	if rec.Digest == "" {
		rec.Digest = computed
	} else if !isValidHexDigest(rec.Digest) || rec.Digest != computed {
		return BlobRecord{}, fmt.Errorf("%w: digest does not match ciphertext sha256", ErrDigestConflict)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	vk := versionKey{particleID: rec.ParticleID, versionID: rec.VersionID}
	if _, exists := s.byVersion[vk]; exists {
		return BlobRecord{}, fmt.Errorf("%w: version %q already exists for particle %q", ErrAlreadyExists, rec.VersionID, rec.ParticleID)
	}

	dk := digestKey{particleID: rec.ParticleID, digest: rec.Digest}
	if existingVer, exists := s.byDigest[dk]; exists {
		return BlobRecord{}, fmt.Errorf("%w: digest %s already stored under version %q", ErrDigestConflict, rec.Digest, existingVer)
	}

	stored := rec.clone()
	now := s.now().UTC()
	if stored.CreatedAt.IsZero() {
		stored.CreatedAt = now
	} else {
		stored.CreatedAt = stored.CreatedAt.UTC()
	}
	if !stored.RetentionUntil.IsZero() {
		stored.RetentionUntil = stored.RetentionUntil.UTC()
	}
	if s.defaultRetention > 0 {
		minRetention := now.Add(s.defaultRetention)
		if stored.RetentionUntil.IsZero() || stored.RetentionUntil.Before(minRetention) {
			stored.RetentionUntil = minRetention
		}
	}

	s.byVersion[vk] = stored
	s.byDigest[dk] = stored.VersionID
	return stored.clone(), nil
}

// GetObject retrieves a stored snapshot version and verifies that its
// ciphertext SHA-256 still matches the recorded Digest.
func (s *ImmutableStore) GetObject(particleID, versionID string) (BlobRecord, error) {
	s.mu.RLock()
	rec, ok := s.byVersion[versionKey{particleID: particleID, versionID: versionID}]
	if !ok {
		s.mu.RUnlock()
		return BlobRecord{}, fmt.Errorf("%w: particle=%q version=%q", ErrBlobNotFound, particleID, versionID)
	}
	cp := rec.clone()
	s.mu.RUnlock()

	if sha256Hex(cp.Ciphertext) != cp.Digest {
		return BlobRecord{}, fmt.Errorf("%w: particle=%q version=%q", ErrBlobCorrupted, particleID, versionID)
	}
	return cp, nil
}

// DeleteObject removes a version only if the caller presents a valid
// DeleteAuthority from the configured DeleteRole AND neither Object Lock
// retention (now < RetentionUntil) nor LegalHold is active.
func (s *ImmutableStore) DeleteObject(particleID, versionID string, auth DeleteAuthority) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now().UTC()
	if err := s.deleteRole.verify(auth, particleID, versionID, now); err != nil {
		return err
	}

	vk := versionKey{particleID: particleID, versionID: versionID}
	rec, ok := s.byVersion[vk]
	if !ok {
		return fmt.Errorf("%w: particle=%q version=%q", ErrBlobNotFound, particleID, versionID)
	}
	if rec.LegalHold {
		return fmt.Errorf("%w: legal hold prevents deleting %q/%q", ErrRetentionActive, particleID, versionID)
	}
	if !rec.RetentionUntil.IsZero() && now.Before(rec.RetentionUntil) {
		return fmt.Errorf("%w: retention active until %s for %q/%q", ErrRetentionActive, rec.RetentionUntil.Format(time.RFC3339), particleID, versionID)
	}

	delete(s.byVersion, vk)
	delete(s.byDigest, digestKey{particleID: particleID, digest: rec.Digest})
	return nil
}

// SetLegalHold updates the legal hold flag on an existing object using a valid
// DeleteAuthority scoped to that object.
func (s *ImmutableStore) SetLegalHold(particleID, versionID string, hold bool, auth DeleteAuthority) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now().UTC()
	if err := s.deleteRole.verify(auth, particleID, versionID, now); err != nil {
		return err
	}

	vk := versionKey{particleID: particleID, versionID: versionID}
	rec, ok := s.byVersion[vk]
	if !ok {
		return fmt.Errorf("%w: particle=%q version=%q", ErrBlobNotFound, particleID, versionID)
	}
	rec.LegalHold = hold
	s.byVersion[vk] = rec
	return nil
}

// ListVersions returns deep copies of all stored object versions for particleID,
// ordered deterministically by (Seq, CreatedAt, VersionID). This exposes all
// retained historical encrypted snapshots so tests can simulate a hostile EC2
// host replaying any older valid snapshot.
func (s *ImmutableStore) ListVersions(particleID string) []BlobRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]BlobRecord, 0)
	for k, rec := range s.byVersion {
		if k.particleID == particleID {
			out = append(out, rec.clone())
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Seq != out[j].Seq {
			return out[i].Seq < out[j].Seq
		}
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.Before(out[j].CreatedAt)
		}
		return out[i].VersionID < out[j].VersionID
	})
	return out
}

// corruptForTest mutates a stored ciphertext byte in place (for white-box tests
// verifying read-time SHA-256 detection).
func (s *ImmutableStore) corruptForTest(particleID, versionID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	vk := versionKey{particleID: particleID, versionID: versionID}
	rec, ok := s.byVersion[vk]
	if !ok || len(rec.Ciphertext) == 0 {
		return false
	}
	rec.Ciphertext[0] ^= 0xff
	s.byVersion[vk] = rec
	return true
}
