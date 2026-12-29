package writestore

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// CommitRequest describes a conditional CAS write from an active writer VM.
type CommitRequest struct {
	ParticleID   string
	VMID         string
	Epoch        int64
	ParentSeq    int64
	ParentDigest string
	NewSeq       int64
	NewDigest    string
	VersionID    string
	KeyID        string
	OpID         string
}

// CommitReceipt acknowledges a durably committed revision (or an idempotent
// replay of an already-committed OpID after a lost acknowledgment).
type CommitReceipt struct {
	ParticleID        string
	Epoch             int64
	OwnerVM           string
	Seq               int64
	Digest            string
	ParentDigest      string
	VersionID         string
	KeyID             string
	OpID              string
	SourceRevision    int64
	HasSourceRevision bool
	AlreadyCommitted  bool
}

// InitParticle creates genesis state (epoch=1, seq=0) pointing to a durably
// stored genesis blob in ImmutableStore.
func (m *ManifestService) InitParticle(ctx context.Context, particleID, initialOwnerVM string, genesisBlob BlobRecord) (Manifest, error) {
	if strings.TrimSpace(particleID) == "" || strings.TrimSpace(initialOwnerVM) == "" {
		return Manifest{}, fmt.Errorf("%w: particle id and initial owner VM required", ErrInvalidInput)
	}
	if genesisBlob.ParticleID != particleID || genesisBlob.Seq != 0 || genesisBlob.ParentDigest != "" ||
		strings.TrimSpace(genesisBlob.VersionID) == "" || !isValidHexDigest(genesisBlob.Digest) || strings.TrimSpace(genesisBlob.KeyID) == "" {
		return Manifest{}, fmt.Errorf("%w: invalid genesis blob metadata", ErrInvalidInput)
	}

	var out Manifest
	err := m.withTx(ctx, func(tx *sql.Tx) error {
		// Verify genesis blob is durable in ImmutableStore before creating manifest.
		stored, err := m.store.GetObject(particleID, genesisBlob.VersionID)
		if err != nil {
			return fmt.Errorf("%w: genesis blob unavailable: %v", ErrBlobNotDurable, err)
		}
		if stored.ParticleID != particleID || stored.Seq != 0 || stored.ParentDigest != "" ||
			stored.Digest != genesisBlob.Digest || stored.KeyID != genesisBlob.KeyID {
			return fmt.Errorf("%w: genesis blob metadata mismatch", ErrBlobNotDurable)
		}
		if len(genesisBlob.Ciphertext) > 0 && !bytes.Equal(stored.Ciphertext, genesisBlob.Ciphertext) {
			return fmt.Errorf("%w: genesis blob ciphertext mismatch", ErrBlobNotDurable)
		}

		var exists int
		if err := tx.QueryRowContext(ctx, `SELECT 1 FROM manifests WHERE particle_id = ?`, particleID).Scan(&exists); err == nil {
			return fmt.Errorf("%w: particle %q", ErrAlreadyExists, particleID)
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}

		now := m.now().UTC()
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO manifests (particle_id, epoch, owner_vm, seq, digest, parent_digest, version_id, key_id, source_revision, updated_at)
			VALUES (?, 1, ?, 0, ?, '', ?, ?, NULL, ?)`,
			particleID, initialOwnerVM, stored.Digest, stored.VersionID, stored.KeyID, now.UnixNano(),
		); err != nil {
			return err
		}

		genesisOpID := "genesis:" + particleID
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO commits (particle_id, seq, epoch, owner_vm, digest, parent_digest, version_id, op_id, source_revision)
			VALUES (?, 0, 1, ?, ?, '', ?, ?, NULL)`,
			particleID, initialOwnerVM, stored.Digest, stored.VersionID, genesisOpID,
		); err != nil {
			return err
		}

		out = Manifest{
			ParticleID:   particleID,
			Epoch:        1,
			OwnerVM:      initialOwnerVM,
			Seq:          0,
			Digest:       stored.Digest,
			ParentDigest: "",
			VersionID:    stored.VersionID,
			KeyID:        stored.KeyID,
			UpdatedAt:    now,
		}
		return nil
	})
	return out, err
}

func readCommitByOpTx(ctx context.Context, tx *sql.Tx, particleID, opID string) (CommitRecord, sql.NullInt64, error) {
	var (
		existing  CommitRecord
		sourceRev sql.NullInt64
	)
	err := tx.QueryRowContext(ctx, `
		SELECT particle_id, seq, epoch, owner_vm, digest, parent_digest, version_id, op_id, source_revision
		FROM commits
		WHERE particle_id = ? AND op_id = ?`, particleID, opID).Scan(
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
	return existing, sourceRev, err
}

// CommitWrite executes an atomic conditional CAS commit enforcing:
//  1. OpID idempotency (returns original CommitReceipt with AlreadyCommitted=true on retry),
//  2. CheckBlobDurable (sealed blob must already exist and verify in ImmutableStore),
//  3. CheckFenceOnCommit (Epoch == manifest.Epoch && VMID == manifest.OwnerVM),
//  4. CheckParentSeqOnCommit (ParentSeq == manifest.Seq && ParentDigest == manifest.Digest && NewSeq == manifest.Seq + 1).
//
// A CommitReceipt is returned only AFTER the SQLite transaction durably commits.
func (m *ManifestService) CommitWrite(ctx context.Context, req CommitRequest) (CommitReceipt, error) {
	if strings.TrimSpace(req.ParticleID) == "" || strings.TrimSpace(req.VMID) == "" ||
		strings.TrimSpace(req.VersionID) == "" || strings.TrimSpace(req.KeyID) == "" ||
		strings.TrimSpace(req.OpID) == "" {
		return CommitReceipt{}, fmt.Errorf("%w: required commit fields missing", ErrInvalidInput)
	}
	if req.Epoch < 1 || req.ParentSeq < 0 || req.NewSeq != req.ParentSeq+1 {
		return CommitReceipt{}, fmt.Errorf("%w: invalid epoch or seq progression", ErrInvalidInput)
	}
	if !isValidHexDigest(req.ParentDigest) || !isValidHexDigest(req.NewDigest) {
		return CommitReceipt{}, fmt.Errorf("%w: invalid parent or new digest", ErrInvalidInput)
	}

	var receipt CommitReceipt
	err := m.withTx(ctx, func(tx *sql.Tx) error {
		// 1. Idempotency check on (ParticleID, OpID) (supports retry after lost acknowledgment).
		existing, sourceRev, err := readCommitByOpTx(ctx, tx, req.ParticleID, req.OpID)
		if err == nil {
			if sourceRev.Valid {
				existing.SourceRevision = sourceRev.Int64
				existing.HasSourceRevision = true
			}
			if existing.HasSourceRevision ||
				existing.ParticleID != req.ParticleID ||
				existing.OwnerVM != req.VMID ||
				existing.Epoch != req.Epoch ||
				existing.Seq != req.NewSeq ||
				existing.ParentDigest != req.ParentDigest ||
				existing.Digest != req.NewDigest ||
				existing.VersionID != req.VersionID {
				return fmt.Errorf("%w: op_id %q does not match original commit", ErrOpIDConflict, req.OpID)
			}
			keyID := req.KeyID
			if stored, getErr := m.store.GetObject(existing.ParticleID, existing.VersionID); getErr == nil {
				if stored.KeyID != req.KeyID {
					return fmt.Errorf("%w: op_id %q key_id mismatch", ErrOpIDConflict, req.OpID)
				}
				keyID = stored.KeyID
			}
			receipt = CommitReceipt{
				ParticleID:       existing.ParticleID,
				Epoch:            existing.Epoch,
				OwnerVM:          existing.OwnerVM,
				Seq:              existing.Seq,
				Digest:           existing.Digest,
				ParentDigest:     existing.ParentDigest,
				VersionID:        existing.VersionID,
				KeyID:            keyID,
				OpID:             existing.OpID,
				AlreadyCommitted: true,
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}

		// 2. CheckBlobDurable: verify ImmutableStore durably holds matching VersionID.
		stored, err := m.store.GetObject(req.ParticleID, req.VersionID)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrBlobNotDurable, err)
		}
		if stored.ParticleID != req.ParticleID ||
			stored.Digest != req.NewDigest ||
			stored.Seq != req.NewSeq ||
			stored.ParentDigest != req.ParentDigest ||
			stored.KeyID != req.KeyID {
			return fmt.Errorf("%w: stored blob metadata does not match commit request", ErrBlobNotDurable)
		}

		// 3. Load current manifest and enforce CheckFenceOnCommit.
		man, err := readManifestTx(ctx, tx, req.ParticleID)
		if err != nil {
			return err
		}
		if man.OwnerVM == "" || req.Epoch != man.Epoch || req.VMID != man.OwnerVM {
			return fmt.Errorf("%w: request=(vm=%s epoch=%d) current=(vm=%s epoch=%d)",
				ErrFenced, req.VMID, req.Epoch, man.OwnerVM, man.Epoch)
		}

		// 4. Enforce CheckParentSeqOnCommit.
		if req.ParentSeq != man.Seq || req.ParentDigest != man.Digest || req.NewSeq != man.Seq+1 {
			return fmt.Errorf("%w: request parent=(seq=%d digest=%s) current=(seq=%d digest=%s)",
				ErrParentMismatch, req.ParentSeq, req.ParentDigest, man.Seq, man.Digest)
		}

		// 5. Conditional update + audit commit log insert in the same transaction.
		now := m.now().UTC()
		res, err := tx.ExecContext(ctx, `
			UPDATE manifests
			SET seq = ?, digest = ?, parent_digest = ?, version_id = ?, key_id = ?, source_revision = NULL, updated_at = ?
			WHERE particle_id = ? AND epoch = ? AND owner_vm = ? AND seq = ? AND digest = ?`,
			req.NewSeq, req.NewDigest, req.ParentDigest, req.VersionID, req.KeyID, now.UnixNano(),
			req.ParticleID, man.Epoch, man.OwnerVM, man.Seq, man.Digest,
		)
		if err != nil {
			return err
		}
		affected, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if affected != 1 {
			return fmt.Errorf("%w: conditional manifest update affected %d rows", ErrFenced, affected)
		}

		if _, err := tx.ExecContext(ctx, `
			INSERT INTO commits (particle_id, seq, epoch, owner_vm, digest, parent_digest, version_id, op_id, source_revision)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, NULL)`,
			req.ParticleID, req.NewSeq, req.Epoch, req.VMID, req.NewDigest, req.ParentDigest, req.VersionID, req.OpID,
		); err != nil {
			return err
		}

		receipt = CommitReceipt{
			ParticleID:       req.ParticleID,
			Epoch:            req.Epoch,
			OwnerVM:          req.VMID,
			Seq:              req.NewSeq,
			Digest:           req.NewDigest,
			ParentDigest:     req.ParentDigest,
			VersionID:        req.VersionID,
			KeyID:            req.KeyID,
			OpID:             req.OpID,
			AlreadyCommitted: false,
		}
		return nil
	})
	return receipt, err
}
