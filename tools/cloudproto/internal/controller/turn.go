package controller

import (
	"bytes"
	"context"
	"crypto/ed25519"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

// Only pooled readers which bound a signing key to the attested handshake can authorize egress.
type turnSigner interface {
	ModelPublicKey() ed25519.PublicKey
	SignModelTurn(context.Context, string, [32]byte, func(context.Context) error) ([]byte, error)
}

type TurnLease struct {
	Lease, Revision string
	Epoch           int64
	Key             ed25519.PublicKey
	Check           func(context.Context) error
	Sign            func(context.Context, [32]byte) ([]byte, error)
}

// Turn pins the same assignment for note selection, signing and reply delivery.
// An hour-old permission is sufficient for reading but never for model egress.
func (c *Controller) Turn(ctx context.Context, subject string, generation int64, session func(context.Context) error) (TurnLease, error) {
	var none TurnLease
	t, err := c.ticket(subject)
	if err != nil || session == nil {
		return none, hosted.ErrDenied
	}
	active := c.currentClaim()
	if active == nil || !active.Healthy() || t.base.Generation != generation || t.base.lease == "" || t.base.Stale {
		return none, hosted.ErrStale
	}
	guest, ok := active.Guest().(turnSigner)
	if !ok {
		return none, hosted.ErrDenied
	}
	key := bytes.Clone(guest.ModelPublicKey())
	if len(key) != ed25519.PublicKeySize || bytes.Equal(key, make([]byte, ed25519.PublicKeySize)) {
		return none, hosted.ErrDenied
	}
	current := func(ctx context.Context) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if session(ctx) != nil {
			return hosted.ErrDenied
		}
		if !active.Healthy() || !bytes.Equal(key, guest.ModelPublicKey()) {
			return hosted.ErrStale
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if err := c.validLocked(t); err != nil {
			return err
		}
		if c.active != active || c.current != t.base {
			return hosted.ErrStale
		}
		return nil
	}
	check := func(ctx context.Context) error {
		if err := current(ctx); err != nil {
			return err
		}
		if err := c.check(ctx, t, "read", t.base.Revision, false); err != nil {
			return err
		}
		return current(ctx)
	}
	if err := check(ctx); err != nil {
		return none, err
	}
	sign := func(ctx context.Context, digest [32]byte) ([]byte, error) {
		if err := current(ctx); err != nil {
			return nil, err
		}
		signature, err := guest.SignModelTurn(ctx, subject, digest, current)
		if err != nil {
			return nil, err
		}
		if err := current(ctx); err != nil {
			return nil, err
		}
		return signature, nil
	}
	return TurnLease{Lease: t.base.lease, Revision: t.base.Revision, Epoch: t.epoch, Key: bytes.Clone(key), Sign: sign, Check: check}, nil
}
