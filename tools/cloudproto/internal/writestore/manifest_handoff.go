package writestore

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// StageRequest registers a replacement VM staged at a verified snapshot.
type StageRequest struct {
	ParticleID  string
	VMID        string
	OfferedBlob BlobRecord
}

// StagedState records the currently staged replacement VM and the snapshot head it loaded.
type StagedState struct {
	ParticleID string
	VMID       string
	BaseSeq    int64
	BaseDigest string
	VersionID  string
}

func (m *ManifestService) verifyOfferedBlobAgainstHead(man Manifest, offered BlobRecord) error {
	if offered.ParticleID != man.ParticleID {
		return fmt.Errorf("%w: offered blob particle %q does not match %q", ErrRollbackDetected, offered.ParticleID, man.ParticleID)
	}
	if len(offered.Ciphertext) == 0 || !isValidHexDigest(offered.Digest) || sha256Hex(offered.Ciphertext) != offered.Digest {
		return fmt.Errorf("%w: offered blob ciphertext sha256 mismatch", ErrBlobCorrupted)
	}

	// VerifySnapshotAtLoad: reject any stale or mismatched version/seq/digest.
	if offered.Seq != man.Seq || offered.Digest != man.Digest || offered.VersionID != man.VersionID || offered.ParentDigest != man.ParentDigest {
		return fmt.Errorf("%w: offered=(seq=%d ver=%s digest=%s) manifest=(seq=%d ver=%s digest=%s)",
			ErrRollbackDetected, offered.Seq, offered.VersionID, offered.Digest, man.Seq, man.VersionID, man.Digest)
	}

	// Verify the blob is durably present and unaltered in ImmutableStore.
	stored, err := m.store.GetObject(man.ParticleID, offered.VersionID)
	if err != nil {
		if errors.Is(err, ErrBlobCorrupted) {
			return err
		}
		return fmt.Errorf("%w: %v", ErrBlobNotDurable, err)
	}
	if stored.Seq != man.Seq || stored.Digest != man.Digest || stored.ParentDigest != man.ParentDigest || !bytes.Equal(stored.Ciphertext, offered.Ciphertext) {
		return fmt.Errorf("%w: offered blob diverges from immutable store", ErrBlobCorrupted)
	}
	return nil
}

// StageReplacement verifies an offered encrypted snapshot against the strongly-
// consistent manifest head (VerifySnapshotAtLoad) and records an active staging
// slot for VMID. Any hostile replay of an older retained snapshot is rejected
// with ErrRollbackDetected.
func (m *ManifestService) StageReplacement(ctx context.Context, req StageRequest) (StagedState, error) {
	if strings.TrimSpace(req.ParticleID) == "" || strings.TrimSpace(req.VMID) == "" {
		return StagedState{}, fmt.Errorf("%w: particle id and VM id required", ErrInvalidInput)
	}

	var out StagedState
	err := m.withTx(ctx, func(tx *sql.Tx) error {
		man, err := readManifestTx(ctx, tx, req.ParticleID)
		if err != nil {
			return err
		}
		if req.VMID == man.OwnerVM {
			return fmt.Errorf("%w: replacement VM %q cannot match active owner", ErrInvalidInput, req.VMID)
		}
		if existing, hasStaging, err := readStagingTx(ctx, tx, req.ParticleID); err != nil {
			return err
		} else if hasStaging {
			return fmt.Errorf("%w: staging slot already held by %q", ErrAlreadyExists, existing.VMID)
		}

		if err := m.verifyOfferedBlobAgainstHead(man, req.OfferedBlob); err != nil {
			return err
		}

		if _, err := tx.ExecContext(ctx, `
			INSERT INTO staging (particle_id, vm_id, base_seq, base_digest, version_id)
			VALUES (?, ?, ?, ?, ?)`,
			req.ParticleID, req.VMID, man.Seq, man.Digest, man.VersionID,
		); err != nil {
			return err
		}

		out = StagedState{
			ParticleID: req.ParticleID,
			VMID:       req.VMID,
			BaseSeq:    man.Seq,
			BaseDigest: man.Digest,
			VersionID:  man.VersionID,
		}
		return nil
	})
	return out, err
}

// CatchUpStaging updates an active replacement VM's staging slot after loading
// a newer committed manifest head. Stale snapshots are rejected with ErrRollbackDetected.
func (m *ManifestService) CatchUpStaging(ctx context.Context, particleID, vmID string, newerBlob BlobRecord) (StagedState, error) {
	if strings.TrimSpace(particleID) == "" || strings.TrimSpace(vmID) == "" {
		return StagedState{}, fmt.Errorf("%w: particle id and VM id required", ErrInvalidInput)
	}

	var out StagedState
	err := m.withTx(ctx, func(tx *sql.Tx) error {
		man, err := readManifestTx(ctx, tx, particleID)
		if err != nil {
			return err
		}
		st, hasStaging, err := readStagingTx(ctx, tx, particleID)
		if err != nil {
			return err
		}
		if !hasStaging || st.VMID != vmID {
			return fmt.Errorf("%w: vm %q not staged for %q", ErrNoStaging, vmID, particleID)
		}

		if err := m.verifyOfferedBlobAgainstHead(man, newerBlob); err != nil {
			return err
		}

		res, err := tx.ExecContext(ctx, `
			UPDATE staging
			SET base_seq = ?, base_digest = ?, version_id = ?
			WHERE particle_id = ? AND vm_id = ?`,
			man.Seq, man.Digest, man.VersionID, particleID, vmID,
		)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return ErrNoStaging
		}

		out = StagedState{
			ParticleID: particleID,
			VMID:       vmID,
			BaseSeq:    man.Seq,
			BaseDigest: man.Digest,
			VersionID:  man.VersionID,
		}
		return nil
	})
	return out, err
}

// AbortStaging discards the active staging slot without disturbing the
// currently active writer VM.
func (m *ManifestService) AbortStaging(ctx context.Context, particleID, vmID string) error {
	if strings.TrimSpace(particleID) == "" || strings.TrimSpace(vmID) == "" {
		return fmt.Errorf("%w: particle id and VM id required", ErrInvalidInput)
	}

	return m.withTx(ctx, func(tx *sql.Tx) error {
		st, hasStaging, err := readStagingTx(ctx, tx, particleID)
		if err != nil {
			return err
		}
		if !hasStaging || st.VMID != vmID {
			return fmt.Errorf("%w: vm %q not staged for %q", ErrNoStaging, vmID, particleID)
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM staging WHERE particle_id = ? AND vm_id = ?`, particleID, vmID)
		return err
	})
}

// CutoverHandoff atomically activates stagingVMID if and only if its staged
// (BaseSeq, BaseDigest, VersionID) still matches the current manifest head
// (RequireHeadMatchAtCutover). It increments Epoch and immediately fences any
// previous active owner.
func (m *ManifestService) CutoverHandoff(ctx context.Context, particleID, stagingVMID string) (Manifest, error) {
	if strings.TrimSpace(particleID) == "" || strings.TrimSpace(stagingVMID) == "" {
		return Manifest{}, fmt.Errorf("%w: particle id and staging VM id required", ErrInvalidInput)
	}

	var out Manifest
	err := m.withTx(ctx, func(tx *sql.Tx) error {
		man, err := readManifestTx(ctx, tx, particleID)
		if err != nil {
			return err
		}
		st, hasStaging, err := readStagingTx(ctx, tx, particleID)
		if err != nil {
			return err
		}
		if !hasStaging || st.VMID != stagingVMID {
			return fmt.Errorf("%w: vm %q not staged for %q", ErrNoStaging, stagingVMID, particleID)
		}

		// RequireHeadMatchAtCutover: if active writer committed while staging was
		// in flight, keep the staging slot intact and reject cutover so the
		// replacement can catch up first.
		if st.BaseSeq != man.Seq || st.BaseDigest != man.Digest || st.VersionID != man.VersionID {
			return fmt.Errorf("%w: staged=(seq=%d digest=%s) current=(seq=%d digest=%s)",
				ErrStaleCutover, st.BaseSeq, st.BaseDigest, man.Seq, man.Digest)
		}

		// Confirm the head blob is still durably readable and intact.
		stored, err := m.store.GetObject(particleID, man.VersionID)
		if err != nil {
			return fmt.Errorf("%w: head blob unreadable at cutover: %v", ErrBlobNotDurable, err)
		}
		if stored.Seq != man.Seq || stored.Digest != man.Digest {
			return fmt.Errorf("%w: head blob metadata mismatch at cutover", ErrBlobNotDurable)
		}

		newEpoch := man.Epoch + 1
		now := m.now().UTC()
		res, err := tx.ExecContext(ctx, `
			UPDATE manifests
			SET epoch = ?, owner_vm = ?, updated_at = ?
			WHERE particle_id = ? AND epoch = ? AND seq = ? AND digest = ?`,
			newEpoch, stagingVMID, now.UnixNano(),
			particleID, man.Epoch, man.Seq, man.Digest,
		)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return fmt.Errorf("%w: conditional cutover update failed", ErrStaleCutover)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM staging WHERE particle_id = ?`, particleID); err != nil {
			return err
		}

		man.Epoch = newEpoch
		man.OwnerVM = stagingVMID
		man.UpdatedAt = now
		out = man
		return nil
	})
	return out, err
}

// FenceOwner handles an abrupt VM crash or network partition by incrementing
// Epoch, clearing OwnerVM, and clearing any staging slot. Any zombie VM holding
// the old epoch is permanently fenced.
func (m *ManifestService) FenceOwner(ctx context.Context, particleID, reason string) (Manifest, error) {
	if strings.TrimSpace(particleID) == "" {
		return Manifest{}, fmt.Errorf("%w: particle id required", ErrInvalidInput)
	}

	var out Manifest
	err := m.withTx(ctx, func(tx *sql.Tx) error {
		man, err := readManifestTx(ctx, tx, particleID)
		if err != nil {
			return err
		}

		newEpoch := man.Epoch + 1
		now := m.now().UTC()
		res, err := tx.ExecContext(ctx, `
			UPDATE manifests
			SET epoch = ?, owner_vm = '', updated_at = ?
			WHERE particle_id = ? AND epoch = ?`,
			newEpoch, now.UnixNano(), particleID, man.Epoch,
		)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return fmt.Errorf("%w: fence update failed for %q", ErrFenced, particleID)
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM staging WHERE particle_id = ?`, particleID); err != nil {
			return err
		}

		man.Epoch = newEpoch
		man.OwnerVM = ""
		man.UpdatedAt = now
		out = man
		return nil
	})
	return out, err
}
