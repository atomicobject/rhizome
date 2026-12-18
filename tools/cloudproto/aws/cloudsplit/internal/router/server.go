// Package router implements the untrusted E2E ciphertext router and placement
// scheduler (cloudrouter). It holds ONLY PolicyService's Ed25519 public key,
// enforces per-vault quotas, manages warm Nitro Sandbox sessions through a
// remote Key Issuer RPC, and relays opaque browser-to-VM E2E frames without
// ever holding OAuth secrets, KMS permissions, Issuer keys, or DeliveryGate keys.
package router

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/store"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/wire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/controlplane"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerclient"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
)

// CiphertextStore fetches sealed snapshot ciphertext bytes from S3.
// Router sees only ciphertext and verifies SHA-256 against the published revision.
type CiphertextStore interface {
	GetCiphertext(ctx context.Context, s3Key string) ([]byte, error)
}

// KeyIssuerRPC delegates Nitro attestation verification and KMS Decrypt(Recipient)
// wrapping to cloudpublisher so cloudrouter never holds KMS or Issuer keys.
type KeyIssuerRPC interface {
	Attest(ctx context.Context, vault, revision string, attestNonce, document, publicKey []byte) error
	Wrap(ctx context.Context, vault, revision string, document, secret []byte) ([]byte, error)
}

// Config configures the untrusted cloudrouter service.
type Config struct {
	Origin             string
	OriginVerifySecret string
	InternalAuthSecret string
	Run                string

	PolicyPub   ed25519.PublicKey
	Pool        hosted.Pool
	Assignments store.AssignmentStore
	Objects     CiphertextStore
	Issuer      KeyIssuerRPC
	Limits      controlplane.RouterLimits
	Clock       func() time.Time
}

// e2eGuestClient is the narrow interface satisfied by both *readerclient.Client
// and production wrappers such as *nitropool.guest that embed *readerclient.Client.
type e2eGuestClient interface {
	hosted.Guest
	E2EHandshake(ctx context.Context, req readerclient.E2EHandshakeRequest, check hosted.Authorize) (readerclient.E2EHandshakeResponse, error)
	E2ERelay(ctx context.Context, req readerclient.E2ERelayRequest, check hosted.Authorize) (readerclient.E2ERelayResponse, error)
	SignModelTurn(ctx context.Context, subject string, digest [32]byte, authorize func(context.Context) error) ([]byte, error)
}

type vaultClaim struct {
	claim      hosted.Claim
	client     e2eGuestClient
	assignment wire.ActiveAssignment
}

type windowSample struct {
	at        time.Time
	bytes     int64
	isRequest bool
}

type vaultTraffic struct {
	inFlight int
	samples  []windowSample
}

// Server serves /healthz, /internal/router/ensure, /api/vaults/{id}/e2e/handshake,
// and /api/vaults/{id}/e2e/request.
type Server struct {
	cfg    Config
	edge   wire.EdgeGuard
	limits controlplane.RouterLimits
	now    func() time.Time

	mu          sync.Mutex
	active      map[string]*vaultClaim
	usedPermits map[string]time.Time
	traffic     map[string]*vaultTraffic
	observed    []ObservedFrame
	observe     bool
}

// ObservedFrame captures opaque metadata and ciphertext observed by the router
// for testing confidentiality (verifying zero plaintext leakage).
type ObservedFrame struct {
	Direction  string
	Vault      string
	Ciphertext string
}

func New(cfg Config) (*Server, error) {
	edge, err := wire.NewEdgeGuard(cfg.Origin, cfg.OriginVerifySecret)
	if err != nil {
		return nil, err
	}
	if len(cfg.PolicyPub) != ed25519.PublicKeySize {
		return nil, errors.New("policy Ed25519 public key is required")
	}
	if cfg.Pool == nil || cfg.Assignments == nil || cfg.Objects == nil || cfg.Issuer == nil {
		return nil, errors.New("pool, assignments, ciphertext store, and key issuer RPC are required")
	}
	if readerwire.ValidateLabel(cfg.Run) != nil {
		return nil, errors.New("valid run ID is required")
	}
	limits := cfg.Limits
	if limits.MaxConcurrentPerParticle <= 0 {
		limits.MaxConcurrentPerParticle = 8
	}
	if limits.MaxCiphertextBytes <= 0 {
		limits.MaxCiphertextBytes = 1 << 20
	}
	if limits.MaxBytesPerSecPerParticle <= 0 {
		limits.MaxBytesPerSecPerParticle = 4 << 20
	}
	if limits.MaxRequestsPerWindowPerParticle <= 0 {
		limits.MaxRequestsPerWindowPerParticle = 64
	}
	if limits.RateWindow <= 0 {
		limits.RateWindow = time.Second
	}
	clockFn := cfg.Clock
	if clockFn == nil {
		clockFn = time.Now
	}
	return &Server{
		cfg:         cfg,
		edge:        edge,
		limits:      limits,
		now:         clockFn,
		active:      make(map[string]*vaultClaim),
		usedPermits: make(map[string]time.Time),
		traffic:     make(map[string]*vaultTraffic),
	}, nil
}

// EnableObservation records opaque frames seen by the router (for tests only).
func (s *Server) EnableObservation() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.observe = true
}

// Observed returns a snapshot of recorded frames.
func (s *Server) Observed() []ObservedFrame {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]ObservedFrame(nil), s.observed...)
}

// Close releases all active Nitro VM claims.
func (s *Server) Close() error {
	s.mu.Lock()
	claims := make([]*vaultClaim, 0, len(s.active))
	for k, vc := range s.active {
		claims = append(claims, vc)
		delete(s.active, k)
	}
	s.mu.Unlock()
	var err error
	for _, vc := range claims {
		if vc.claim != nil {
			err = errors.Join(err, vc.claim.Release())
		}
	}
	return err
}

// EnsureVault ensures an attested Nitro VM is running for vault's latest
// published revision, calling cloudpublisher's Key Issuer RPC without ever
// holding KMS permissions or Issuer private keys.
func (s *Server) EnsureVault(ctx context.Context, vault string) (wire.ActiveAssignment, error) {
	if readerwire.ValidateLabel(vault) != nil {
		return wire.ActiveAssignment{}, wire.ErrInvalid
	}
	rev, err := s.cfg.Assignments.GetRevision(ctx, vault)
	if err != nil {
		return wire.ActiveAssignment{}, err
	}

	s.mu.Lock()
	cur := s.active[vault]
	s.mu.Unlock()
	if cur != nil && cur.client.Alive() &&
		cur.assignment.Revision == rev.Revision && cur.assignment.Generation == rev.Generation {
		if liveAssign, err := s.cfg.Assignments.GetAssignment(ctx, vault); err == nil &&
			liveAssign.Lease == cur.assignment.Lease &&
			liveAssign.Revision == rev.Revision &&
			liveAssign.Generation == rev.Generation {
			return liveAssign, nil
		}
	}

	ct, err := s.cfg.Objects.GetCiphertext(ctx, rev.S3Key)
	if err != nil {
		return wire.ActiveAssignment{}, err
	}
	sum := sha256.Sum256(ct)
	if hex.EncodeToString(sum[:]) != rev.CiphertextSHA256 || uint64(len(ct)) != rev.CiphertextLen {
		return wire.ActiveAssignment{}, hosted.ErrDenied
	}

	// S6: When an existing claim is already held for vault (revision cutover or
	// dead-claim replacement), pass replacing=true so fixed-capacity warmpool
	// allows acquiring the spare slot reserved for replacements.
	replacing := cur != nil
	claim, err := s.cfg.Pool.Acquire(ctx, vault, replacing)
	if err != nil {
		return wire.ActiveAssignment{}, err
	}
	guest, ok := claim.Guest().(e2eGuestClient)
	if !ok {
		_ = claim.Release()
		return wire.ActiveAssignment{}, hosted.ErrDenied
	}

	lease := "lease-" + randomHex(12)
	assign := hosted.Assignment{
		Run:        s.cfg.Run,
		Vault:      vault,
		Revision:   rev.Revision,
		Lease:      lease,
		Generation: int64(rev.Generation),
		Ciphertext: ct,
		Attest: func(ctx context.Context, nonce, doc, pub []byte) error {
			return s.cfg.Issuer.Attest(ctx, vault, rev.Revision, nonce, doc, pub)
		},
		Wrap: func(ctx context.Context, doc, secret []byte) ([]byte, error) {
			return s.cfg.Issuer.Wrap(ctx, vault, rev.Revision, doc, secret)
		},
	}
	if err := guest.Open(ctx, assign, func(context.Context) error { return nil }); err != nil {
		_ = claim.Release()
		return wire.ActiveAssignment{}, err
	}

	// Read back the authoritative assignment published by cloudpublisher during SignOpen.
	published, err := s.cfg.Assignments.GetAssignment(ctx, vault)
	if err != nil || published.Lease != lease || published.Revision != rev.Revision || published.Generation != rev.Generation {
		_ = claim.Release()
		if err != nil {
			return wire.ActiveAssignment{}, err
		}
		return wire.ActiveAssignment{}, hosted.ErrStale
	}

	var old *vaultClaim
	if err := claim.Activate(func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		old = s.active[vault]
		s.active[vault] = &vaultClaim{
			claim:      claim,
			client:     guest,
			assignment: published,
		}
		return nil
	}); err != nil {
		_ = claim.Release()
		return wire.ActiveAssignment{}, err
	}
	if old != nil && old.claim != nil {
		_ = old.claim.Release()
	}
	return published, nil
}
