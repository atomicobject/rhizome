package trials

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"sync"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

type KeyWrapper interface {
	Wrap(ctx context.Context, document, secret []byte) ([]byte, error)
}

type AttestVerifier func(ctx context.Context, nonce, document, publicKey []byte) error

// RecipientRegistry enforces unique attested recipient public keys across
// generations for one driver run.
type RecipientRegistry struct {
	mu   sync.Mutex
	used map[[32]byte]struct{}
}

func NewRecipientRegistry() *RecipientRegistry {
	return &RecipientRegistry{used: make(map[[32]byte]struct{})}
}

// OpenGuard enforces single registration, document binding, challenge-before-release
// ordering, and pre/post-KMS authorization checks for one guest open.
type OpenGuard struct {
	registry   *RecipientRegistry
	verify     AttestVerifier
	key        KeyWrapper
	mu         sync.Mutex
	recipient  []byte
	attested   bool
	challenged bool
	released   bool
	inFlight   bool
}

func (r *RecipientRegistry) NewOpenGuard(verify AttestVerifier, key KeyWrapper) (*OpenGuard, error) {
	if r == nil || verify == nil || key == nil {
		return nil, fmt.Errorf("%w: registry, verifier, and key wrapper are required", ErrInvalidInput)
	}
	return &OpenGuard{
		registry: r,
		verify:   verify,
		key:      key,
	}, nil
}

func (g *OpenGuard) Attest(ctx context.Context, nonce, document, publicKey []byte) error {
	if err := g.verify(ctx, nonce, document, publicKey); err != nil {
		return err
	}
	fingerprint := sha256.Sum256(publicKey)

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.attested {
		return fmt.Errorf("%w: repeated registration", hosted.ErrDenied)
	}

	g.registry.mu.Lock()
	if _, seen := g.registry.used[fingerprint]; seen {
		g.registry.mu.Unlock()
		return fmt.Errorf("%w: repeated registration", hosted.ErrDenied)
	}
	g.registry.used[fingerprint] = struct{}{}
	g.registry.mu.Unlock()

	g.recipient = bytes.Clone(document)
	g.attested = true
	return nil
}

func (g *OpenGuard) Wrap(ctx context.Context, document, secret []byte, authorize hosted.Authorize) ([]byte, error) {
	if authorize == nil {
		return nil, fmt.Errorf("%w: authorization callback required", hosted.ErrDenied)
	}
	g.mu.Lock()
	if !g.attested || !bytes.Equal(g.recipient, document) {
		g.mu.Unlock()
		return nil, fmt.Errorf("%w: unregistered recipient", hosted.ErrDenied)
	}
	isRelease := secret == nil
	if g.inFlight || g.released || g.challenged != isRelease {
		g.mu.Unlock()
		return nil, fmt.Errorf("%w: out-of-order envelope", hosted.ErrDenied)
	}
	g.inFlight = true
	g.mu.Unlock()
	defer func() {
		g.mu.Lock()
		g.inFlight = false
		g.mu.Unlock()
	}()

	if err := authorize(ctx); err != nil {
		return nil, err
	}
	envelope, err := g.key.Wrap(ctx, document, secret)
	if err != nil {
		return nil, err
	}
	if err := authorize(ctx); err != nil {
		return nil, err
	}

	g.mu.Lock()
	if isRelease {
		g.released = true
	} else {
		g.challenged = true
	}
	g.mu.Unlock()
	return envelope, nil
}

func (g *OpenGuard) Complete() error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.challenged || !g.released {
		return fmt.Errorf("%w: incomplete bootstrap", ErrVerification)
	}
	return nil
}

// RetirementInvoker triggers the cloud expiry cleanup function for a reservation task.
type RetirementInvoker interface {
	InvokeRetirement(ctx context.Context, taskHandle string) (retiredHandle string, err error)
}

// RehearseRetirement verifies that the external cleanup function retires the
// single reservation task without masking failures via local stops.
func RehearseRetirement(ctx context.Context, runner *Runner, invoker RetirementInvoker) error {
	if runner == nil || invoker == nil {
		return fmt.Errorf("%w: runner and retirement invoker are required", ErrInvalidInput)
	}
	if err := runner.SetFloor(ctx, 1); err != nil {
		return err
	}
	reservations := runner.Reservations()
	if len(reservations) != 1 {
		return fmt.Errorf("%w: expected 1 reservation task, got %d", ErrVerification, len(reservations))
	}
	task := reservations[0]
	retired, err := invoker.InvokeRetirement(ctx, task)
	if err != nil {
		return fmt.Errorf("reservation cleanup invocation failed: %w", err)
	}
	if retired != task {
		return fmt.Errorf("%w: reservation cleanup mismatch", ErrVerification)
	}
	runner.ClearReservations()
	return runner.WaitHosts(ctx, 0)
}

func (r *Runner) ClearReservations() {
	r.mu.Lock()
	r.reservations = nil
	r.mu.Unlock()
}
