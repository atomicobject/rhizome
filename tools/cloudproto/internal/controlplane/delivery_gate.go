package controlplane

import (
	"fmt"
	"slices"
	"time"
)

// NewDeliveryGate returns a DeliveryGate serialized against this PolicyService's
// authoritative state mutex.
func (p *PolicyService) NewDeliveryGate() *DeliveryGate {
	return &DeliveryGate{policy: p}
}

// DeliveryGate serializes final reply release / decryption-key release
// atomically under PolicyService's authoritative mutex, eliminating the
// split-send revocation race (RevocationAndDelivery.tla: AtomicGateAndSend).
type DeliveryGate struct {
	policy *PolicyService
}

// Deliver verifies permit validity, single-use status, live viewer
// authorization, and active assignment match, then invokes releaseFn
// atomically while still holding PolicyService.mu. Neither RevokeViewer nor
// AdvanceAssignment can interleave between the authorization check and
// releaseFn execution.
func (g *DeliveryGate) Deliver(
	viewer ViewerID,
	particle ParticleID,
	assignmentID AssignmentID,
	generation uint64,
	permit AccessPermit,
	releaseFn func() error,
) error {
	if releaseFn == nil {
		return fmt.Errorf("%w: releaseFn must not be nil", ErrInvalidArgument)
	}

	p := g.policy
	p.mu.Lock()
	defer p.mu.Unlock()

	now := p.now().UTC()
	if err := permit.Verify(p.policyPub, now); err != nil {
		return err
	}
	if permit.Viewer != viewer ||
		permit.ParticleID != particle ||
		permit.AssignmentID != assignmentID ||
		permit.Generation != generation {
		return ErrPermitInvalid
	}
	if _, used := p.usedPermits[permit.PermitID]; used {
		return ErrPermitReplayed
	}

	viewers, exists := p.authorized[particle]
	if !exists {
		return ErrParticleNotFound
	}
	if !viewers[viewer] {
		return ErrViewerRevoked
	}

	assign := p.activeAssignments[particle]
	if assign == nil || !assign.Active ||
		assign.AssignmentID != assignmentID ||
		assign.Generation != generation {
		return ErrStaleAssignment
	}

	// Consume single-use permit before executing releaseFn.
	p.pruneExpiredPermitsLocked(now)
	p.usedPermits[permit.PermitID] = permit.ExpiresAt

	return releaseFn()
}

// ReleaseDecryptionKey atomically gates releasing the E2E response decryption
// key for an encrypted reply. If the viewer is revoked, the assignment moved,
// or the permit is invalid/expired/replayed, unwrapFn is never invoked and no
// key material is returned.
func (g *DeliveryGate) ReleaseDecryptionKey(
	viewer ViewerID,
	particle ParticleID,
	assignmentID AssignmentID,
	generation uint64,
	permit AccessPermit,
	wrappedResponseKey []byte,
	unwrapFn func(wrapped []byte) ([]byte, error),
) ([]byte, error) {
	if len(wrappedResponseKey) == 0 || unwrapFn == nil {
		return nil, fmt.Errorf("%w: wrappedResponseKey and unwrapFn are required", ErrInvalidArgument)
	}
	var releasedKey []byte
	err := g.Deliver(viewer, particle, assignmentID, generation, permit, func() error {
		key, unwrapErr := unwrapFn(wrappedResponseKey)
		if unwrapErr != nil {
			return unwrapErr
		}
		releasedKey = slices.Clone(key)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return releasedKey, nil
}

func (p *PolicyService) pruneExpiredPermitsLocked(now time.Time) {
	// Keep replay table bounded while retaining all unexpired permit IDs.
	for id, exp := range p.usedPermits {
		if now.After(exp) {
			delete(p.usedPermits, id)
		}
	}
}
