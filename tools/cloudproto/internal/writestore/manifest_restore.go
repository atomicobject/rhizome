package writestore

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

// RecoveryRole represents a separate operator recovery role authorized to issue
// short-lived RecoveryAuthority credentials for explicit historical restores.
// Writers, routers, and EC2 hosts do not hold this role.
type RecoveryRole struct {
	key [32]byte
}

// NewRecoveryRole creates a new RecoveryRole with a fresh 256-bit secret key.
func NewRecoveryRole() (*RecoveryRole, error) {
	var r RecoveryRole
	if _, err := rand.Read(r.key[:]); err != nil {
		return nil, fmt.Errorf("writestore: generate recovery role key: %w", err)
	}
	return &r, nil
}

// RecoveryAuthority is a signed separate-authority credential authorizing one
// explicit OperatorRestore of a specific (ParticleID, TargetSeq, NewOwnerVM, OpID).
type RecoveryAuthority struct {
	OperatorID string
	ParticleID string
	TargetSeq  int64
	NewOwnerVM string
	OpID       string
	Reason     string
	ExpiresAt  time.Time
	MAC        []byte
}

// IssueRecoveryAuthority mints a signed recovery credential scoped to a
// specific particle, historical sequence number, target owner VM, and op_id.
func (r *RecoveryRole) IssueRecoveryAuthority(operatorID, particleID string, targetSeq int64, newOwnerVM, opID, reason string, expiresAt time.Time) RecoveryAuthority {
	auth := RecoveryAuthority{
		OperatorID: operatorID,
		ParticleID: particleID,
		TargetSeq:  targetSeq,
		NewOwnerVM: newOwnerVM,
		OpID:       opID,
		Reason:     reason,
		ExpiresAt:  expiresAt.UTC(),
	}
	auth.MAC = r.computeMAC(auth)
	return auth
}

func (r *RecoveryRole) verify(auth RecoveryAuthority, particleID string, targetSeq int64, newOwnerVM, opID string, now time.Time) error {
	if r == nil {
		return ErrRecoveryUnauthorized
	}
	if strings.TrimSpace(auth.OperatorID) == "" || strings.TrimSpace(auth.Reason) == "" {
		return fmt.Errorf("%w: missing operator or reason", ErrRecoveryUnauthorized)
	}
	if strings.TrimSpace(auth.NewOwnerVM) == "" || strings.TrimSpace(auth.OpID) == "" {
		return fmt.Errorf("%w: missing new owner VM or op_id", ErrRecoveryUnauthorized)
	}
	if auth.ParticleID != particleID || auth.TargetSeq != targetSeq || auth.NewOwnerVM != newOwnerVM || auth.OpID != opID {
		return fmt.Errorf("%w: recovery scope mismatch", ErrRecoveryUnauthorized)
	}
	if auth.ExpiresAt.IsZero() || !now.Before(auth.ExpiresAt) {
		return fmt.Errorf("%w: recovery authority expired", ErrRecoveryUnauthorized)
	}
	expected := r.computeMAC(auth)
	if len(auth.MAC) != len(expected) || !hmac.Equal(auth.MAC, expected) {
		return fmt.Errorf("%w: invalid recovery authority signature", ErrRecoveryUnauthorized)
	}
	return nil
}

func (r *RecoveryRole) computeMAC(auth RecoveryAuthority) []byte {
	mac := hmac.New(sha256.New, r.key[:])
	writeMACField(mac, "writestore-recovery-authority-v2")
	writeMACField(mac, auth.OperatorID)
	writeMACField(mac, auth.ParticleID)
	writeMACField(mac, auth.NewOwnerVM)
	writeMACField(mac, auth.OpID)
	writeMACField(mac, auth.Reason)
	var nums [16]byte
	binary.BigEndian.PutUint64(nums[0:8], uint64(auth.TargetSeq))
	binary.BigEndian.PutUint64(nums[8:16], uint64(auth.ExpiresAt.UTC().UnixNano()))
	_, _ = mac.Write(nums[:])
	return mac.Sum(nil)
}

// ResealFunc re-encrypts recovered historical SQLite snapshot contents under a
// brand-new sequence number, current parent digest, and fresh data key ID.
type ResealFunc func(historicalBlob BlobRecord, newSeq int64, parentDigest, newKeyID string) (BlobRecord, error)

// RestoreRequest describes an explicit separate-authority operator restore.
type RestoreRequest struct {
	ParticleID   string
	TargetSeq    int64
	NewOwnerVM   string
	RecoveryAuth RecoveryAuthority
	ResealFn     ResealFunc
	OpID         string
}

// OperatorRestore performs an explicit separate-authority historical restore:
//   - Verifies RecoveryAuthority issued by the configured RecoveryRole.
//   - Looks up the historical committed revision at TargetSeq and verifies its
//     ciphertext integrity in ImmutableStore.
//   - Invokes ResealFn to re-encrypt the recovered SQLite contents under a
//     brand-new Seq = manifest.Seq + 1, ParentDigest = manifest.Digest, and
//     fresh data key ID.
//   - Uploads the newly sealed immutable blob to ImmutableStore BEFORE advancing
//     the manifest.
//   - Fences any previous owner (Epoch++), sets OwnerVM = NewOwnerVM, clears
//     staging, and records SourceRevision = TargetSeq in both manifests and commits.
func (m *ManifestService) OperatorRestore(ctx context.Context, req RestoreRequest) (CommitReceipt, error) {
	if strings.TrimSpace(req.ParticleID) == "" || strings.TrimSpace(req.NewOwnerVM) == "" || strings.TrimSpace(req.OpID) == "" {
		return CommitReceipt{}, fmt.Errorf("%w: particle id, new owner VM, and op_id required", ErrInvalidInput)
	}
	if req.TargetSeq < 0 {
		return CommitReceipt{}, fmt.Errorf("%w: target seq must be non-negative", ErrInvalidInput)
	}
	if req.ResealFn == nil {
		return CommitReceipt{}, fmt.Errorf("%w: reseal function required", ErrInvalidInput)
	}

	var receipt CommitReceipt
	err := m.withTx(ctx, func(tx *sql.Tx) error {
		now := m.now().UTC()
		// 1. Verify separate-authority RecoveryAuthority before touching state or probing OpID.
		if err := m.recoveryRole.verify(req.RecoveryAuth, req.ParticleID, req.TargetSeq, req.NewOwnerVM, req.OpID, now); err != nil {
			return err
		}

		// 2. Idempotency check on (ParticleID, OpID).
		var (
			existing  CommitRecord
			sourceRev sql.NullInt64
		)
		err := tx.QueryRowContext(ctx, `
			SELECT particle_id, seq, epoch, owner_vm, digest, parent_digest, version_id, op_id, source_revision
			FROM commits
			WHERE particle_id = ? AND op_id = ?`, req.ParticleID, req.OpID).Scan(
			&existing.ParticleID,
			&existing.Seq,
			&existing.Epoch,
			&existing.OwnerVM,
			&existing.Digest,
			&existing.ParentDigest,
			&existing.VersionID,
			&existing.OpID,
			&sourceRev,
		)
		if err == nil {
			if !sourceRev.Valid ||
				existing.ParticleID != req.ParticleID ||
				existing.OwnerVM != req.NewOwnerVM ||
				sourceRev.Int64 != req.TargetSeq {
				return fmt.Errorf("%w: op_id %q does not match original restore", ErrOpIDConflict, req.OpID)
			}
			keyID := ""
			if stored, getErr := m.store.GetObject(existing.ParticleID, existing.VersionID); getErr == nil {
				keyID = stored.KeyID
			}
			receipt = CommitReceipt{
				ParticleID:        existing.ParticleID,
				Epoch:             existing.Epoch,
				OwnerVM:           existing.OwnerVM,
				Seq:               existing.Seq,
				Digest:            existing.Digest,
				ParentDigest:      existing.ParentDigest,
				VersionID:         existing.VersionID,
				KeyID:             keyID,
				OpID:              existing.OpID,
				SourceRevision:    sourceRev.Int64,
				HasSourceRevision: true,
				AlreadyCommitted:  true,
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}

		// 3. Load current manifest and historical commit record at TargetSeq.
		man, err := readManifestTx(ctx, tx, req.ParticleID)
		if err != nil {
			return err
		}
		if req.TargetSeq > man.Seq {
			return fmt.Errorf("%w: target seq %d exceeds current seq %d", ErrNotFound, req.TargetSeq, man.Seq)
		}

		var hist CommitRecord
		err = tx.QueryRowContext(ctx, `
			SELECT particle_id, seq, epoch, owner_vm, digest, parent_digest, version_id, op_id
			FROM commits
			WHERE particle_id = ? AND seq = ?`, req.ParticleID, req.TargetSeq).Scan(
			&hist.ParticleID,
			&hist.Seq,
			&hist.Epoch,
			&hist.OwnerVM,
			&hist.Digest,
			&hist.ParentDigest,
			&hist.VersionID,
			&hist.OpID,
		)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: historical seq %d for particle %q", ErrNotFound, req.TargetSeq, req.ParticleID)
		}
		if err != nil {
			return err
		}

		// 4. Verify historical blob integrity in ImmutableStore.
		historicalBlob, err := m.store.GetObject(req.ParticleID, hist.VersionID)
		if err != nil {
			if errors.Is(err, ErrBlobCorrupted) {
				return err
			}
			return fmt.Errorf("%w: historical blob unavailable: %v", ErrBlobNotDurable, err)
		}
		if historicalBlob.Digest != hist.Digest || historicalBlob.Seq != hist.Seq || historicalBlob.ParentDigest != hist.ParentDigest {
			return fmt.Errorf("%w: historical blob metadata mismatch", ErrBlobCorrupted)
		}

		// 5. Reseal historical SQLite contents under a brand-new seq and fresh key.
		newSeq := man.Seq + 1
		newKeyID, err := generateRestoreKeyID(req.ParticleID, newSeq)
		if err != nil {
			return err
		}
		resealed, err := req.ResealFn(historicalBlob, newSeq, man.Digest, newKeyID)
		if err != nil {
			return fmt.Errorf("writestore: reseal historical revision %d: %w", req.TargetSeq, err)
		}
		if resealed.ParticleID != req.ParticleID ||
			resealed.Seq != newSeq ||
			resealed.ParentDigest != man.Digest ||
			resealed.KeyID != newKeyID ||
			resealed.KeyID == historicalBlob.KeyID ||
			resealed.KeyID == man.KeyID ||
			strings.TrimSpace(resealed.VersionID) == "" ||
			resealed.VersionID == historicalBlob.VersionID ||
			len(resealed.Ciphertext) == 0 {
			return fmt.Errorf("%w: resealed blob violated restore invariants", ErrInvalidInput)
		}
		computed := sha256Hex(resealed.Ciphertext)
		if resealed.Digest == "" {
			resealed.Digest = computed
		} else if resealed.Digest != computed {
			return fmt.Errorf("%w: resealed blob digest mismatch", ErrBlobCorrupted)
		}
		if resealed.Digest == historicalBlob.Digest {
			return fmt.Errorf("%w: resealed blob must use fresh encryption", ErrInvalidInput)
		}

		// 6. Upload newly sealed immutable blob BEFORE advancing manifest.
		storedNew, err := m.store.PutObject(resealed)
		if err != nil {
			return fmt.Errorf("writestore: persist resealed restore blob: %w", err)
		}

		// 7. Fence previous owner (Epoch++), clear staging, advance manifest & record SourceRevision.
		newEpoch := man.Epoch + 1
		res, err := tx.ExecContext(ctx, `
			UPDATE manifests
			SET epoch = ?, owner_vm = ?, seq = ?, digest = ?, parent_digest = ?, version_id = ?, key_id = ?, source_revision = ?, updated_at = ?
			WHERE particle_id = ? AND epoch = ? AND seq = ? AND digest = ?`,
			newEpoch, req.NewOwnerVM, newSeq, storedNew.Digest, man.Digest, storedNew.VersionID, storedNew.KeyID, req.TargetSeq, now.UnixNano(),
			req.ParticleID, man.Epoch, man.Seq, man.Digest,
		)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return fmt.Errorf("%w: conditional restore update failed", ErrFenced)
		}

		if _, err := tx.ExecContext(ctx, `DELETE FROM staging WHERE particle_id = ?`, req.ParticleID); err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			INSERT INTO commits (particle_id, seq, epoch, owner_vm, digest, parent_digest, version_id, op_id, source_revision)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			req.ParticleID, newSeq, newEpoch, req.NewOwnerVM, storedNew.Digest, man.Digest, storedNew.VersionID, req.OpID, req.TargetSeq,
		); err != nil {
			return err
		}

		receipt = CommitReceipt{
			ParticleID:        req.ParticleID,
			Epoch:             newEpoch,
			OwnerVM:           req.NewOwnerVM,
			Seq:               newSeq,
			Digest:            storedNew.Digest,
			ParentDigest:      man.Digest,
			VersionID:         storedNew.VersionID,
			KeyID:             storedNew.KeyID,
			OpID:              req.OpID,
			SourceRevision:    req.TargetSeq,
			HasSourceRevision: true,
			AlreadyCommitted:  false,
		}
		return nil
	})
	return receipt, err
}

func generateRestoreKeyID(particleID string, seq int64) (string, error) {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("writestore: generate restore key id: %w", err)
	}
	return fmt.Sprintf("restore-dek-%s-seq-%d-%s", particleID, seq, hex.EncodeToString(buf[:])), nil
}
