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
	IdleTimeout time.Duration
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
	lastUsed   time.Time
	inFlight   int
	retired    bool
	released   bool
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
	cfg         Config
	edge        wire.EdgeGuard
	limits      controlplane.RouterLimits
	idleTimeout time.Duration
	now         func() time.Time

	mu          sync.Mutex
	closed      bool
	ensuring    map[string]chan struct{}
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
	idleTimeout := cfg.IdleTimeout
	if idleTimeout <= 0 {
		idleTimeout = 15 * time.Minute
	}
	clockFn := cfg.Clock
	if clockFn == nil {
		clockFn = time.Now
	}
	return &Server{
		cfg:         cfg,
		edge:        edge,
		limits:      limits,
		idleTimeout: idleTimeout,
		now:         clockFn,
		ensuring:    make(map[string]chan struct{}),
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

// Close retires all active Nitro VM claims and releases any with no in-flight requests.
// Claims still serving an active request are released when their final request completes.
func (s *Server) Close() error {
	s.mu.Lock()
	s.closed = true
	var claims []hosted.Claim
	for k, vc := range s.active {
		vc.retired = true
		delete(s.active, k)
		if vc.inFlight == 0 && !vc.released && vc.claim != nil {
			vc.released = true
			claims = append(claims, vc.claim)
		}
	}
	s.mu.Unlock()
	var err error
	for _, cl := range claims {
		err = errors.Join(err, cl.Release())
	}
	return err
}

// ReapIdle releases active vault claims whose guest is dead or has been idle
// for at least IdleTimeout with zero in-flight requests and no EnsureVault in progress.
func (s *Server) ReapIdle(ctx context.Context) int {
	now := s.now()
	var toRelease []hosted.Claim
	s.mu.Lock()
	for vault, vc := range s.active {
		if s.ensuring[vault] != nil || vc.inFlight > 0 {
			continue
		}
		if !vc.client.Alive() || (s.idleTimeout > 0 && now.Sub(vc.lastUsed) >= s.idleTimeout) {
			vc.retired = true
			delete(s.active, vault)
			if !vc.released && vc.claim != nil {
				vc.released = true
				toRelease = append(toRelease, vc.claim)
			}
		}
	}
	s.mu.Unlock()
	for _, cl := range toRelease {
		_ = cl.Release()
	}
	if len(toRelease) > 0 && ctx.Err() == nil {
		_, _ = s.cfg.Pool.Maintain(ctx)
	}
	return len(toRelease)
}

// RunReaper periodically reaps idle vault claims and maintains warm pool spares until ctx ends.
func (s *Server) RunReaper(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = s.idleTimeout / 4
	}
	if interval < time.Second {
		interval = time.Second
	}
	if interval > 30*time.Second {
		interval = 30 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			reaped := s.ReapIdle(ctx)
			if reaped == 0 && ctx.Err() == nil {
				_, _ = s.cfg.Pool.Maintain(ctx)
			}
		}
	}
}

func (s *Server) evictLRUIdle(ctx context.Context, excludeVault string) bool {
	var (
		victimVault string
		victim      *vaultClaim
	)
	s.mu.Lock()
	for vault, vc := range s.active {
		if vault == excludeVault || s.ensuring[vault] != nil || vc.inFlight > 0 {
			continue
		}
		if victim == nil || vc.lastUsed.Before(victim.lastUsed) {
			victimVault = vault
			victim = vc
		}
	}
	var toRelease hosted.Claim
	if victim != nil {
		victim.retired = true
		delete(s.active, victimVault)
		if !victim.released && victim.claim != nil {
			victim.released = true
			toRelease = victim.claim
		}
	}
	s.mu.Unlock()
	if toRelease == nil {
		return false
	}
	_ = toRelease.Release()
	if ctx.Err() == nil {
		_, _ = s.cfg.Pool.Maintain(ctx)
	}
	return true
}

func (s *Server) lockVaultEnsure(ctx context.Context, vault string) (func(), error) {
	for {
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return nil, hosted.ErrDisconnected
		}
		wait := s.ensuring[vault]
		if wait == nil {
			ch := make(chan struct{})
			s.ensuring[vault] = ch
			s.mu.Unlock()
			return func() {
				s.mu.Lock()
				delete(s.ensuring, vault)
				close(ch)
				s.mu.Unlock()
			}, nil
		}
		s.mu.Unlock()
		select {
		case <-wait:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

func (s *Server) releaseClaim(vc *vaultClaim, traffic *vaultTraffic) {
	var toRelease hosted.Claim
	s.mu.Lock()
	if traffic != nil && traffic.inFlight > 0 {
		traffic.inFlight--
	}
	if vc.inFlight > 0 {
		vc.inFlight--
	}
	vc.lastUsed = s.now()
	if vc.inFlight == 0 && vc.retired && !vc.released && vc.claim != nil {
		vc.released = true
		toRelease = vc.claim
	}
	s.mu.Unlock()
	if toRelease != nil {
		_ = toRelease.Release()
	}
}

// EnsureVault ensures an attested Nitro VM is running for vault's latest
// published revision, calling cloudpublisher's Key Issuer RPC without ever
// holding KMS permissions or Issuer private keys. Open-and-activate work is
// serialized per vault so concurrent requests cannot activate mismatched guests.
func (s *Server) EnsureVault(ctx context.Context, vault string) (wire.ActiveAssignment, error) {
	if readerwire.ValidateLabel(vault) != nil {
		return wire.ActiveAssignment{}, wire.ErrInvalid
	}
	unlock, err := s.lockVaultEnsure(ctx, vault)
	if err != nil {
		return wire.ActiveAssignment{}, err
	}
	defer unlock()

	rev, err := s.cfg.Assignments.GetRevision(ctx, vault)
	if err != nil {
		return wire.ActiveAssignment{}, err
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return wire.ActiveAssignment{}, hosted.ErrDisconnected
	}
	cur := s.active[vault]
	var curAssign wire.ActiveAssignment
	curUsable := cur != nil && !cur.retired && cur.client.Alive() &&
		cur.assignment.Revision == rev.Revision && cur.assignment.Generation == rev.Generation
	if curUsable {
		curAssign = cur.assignment
	}
	s.mu.Unlock()
	if curUsable {
		if liveAssign, err := s.cfg.Assignments.GetAssignment(ctx, vault); err == nil &&
			liveAssign.Lease == curAssign.Lease &&
			liveAssign.Revision == rev.Revision &&
			liveAssign.Generation == rev.Generation {
			s.mu.Lock()
			if s.active[vault] == cur && !cur.retired {
				cur.lastUsed = s.now()
			}
			s.mu.Unlock()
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

	// Reap idle/dead claims on other vaults before acquiring capacity.
	s.ReapIdle(ctx)

	// S6: When an existing claim is already held for vault (revision cutover or
	// dead-claim replacement), pass replacing=true so fixed-capacity warmpool
	// allows acquiring the spare slot reserved for replacements.
	replacing := cur != nil
	claim, err := s.cfg.Pool.Acquire(ctx, vault, replacing)
	if errors.Is(err, hosted.ErrCapacity) && s.evictLRUIdle(ctx, vault) {
		claim, err = s.cfg.Pool.Acquire(ctx, vault, replacing)
	}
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

	var releaseOld hosted.Claim
	if err := claim.Activate(func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.closed {
			return hosted.ErrDisconnected
		}
		old := s.active[vault]
		s.active[vault] = &vaultClaim{
			claim:      claim,
			client:     guest,
			assignment: published,
			lastUsed:   s.now(),
		}
		if old != nil {
			old.retired = true
			if old.inFlight == 0 && !old.released && old.claim != nil {
				old.released = true
				releaseOld = old.claim
			}
		}
		return nil
	}); err != nil {
		_ = claim.Release()
		return wire.ActiveAssignment{}, err
	}
	if releaseOld != nil {
		_ = releaseOld.Release()
	}
	return published, nil
}
