package controlplane

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash/fnv"
	"slices"
	"strings"
	"sync"
	"time"
)

// RouterLimits configures per-Particle resource quotas enforced by Router so
// one noisy or hostile Particle cannot starve peer Particles.
type RouterLimits struct {
	MaxConcurrentPerParticle        int
	MaxCiphertextBytes              int
	MaxBytesPerSecPerParticle       int64
	MaxRequestsPerWindowPerParticle int
	RateWindow                      time.Duration
}

func (l RouterLimits) withDefaults() RouterLimits {
	if l.MaxConcurrentPerParticle <= 0 {
		l.MaxConcurrentPerParticle = 8
	}
	if l.MaxCiphertextBytes <= 0 {
		l.MaxCiphertextBytes = 1 << 20 // 1 MiB
	}
	if l.MaxBytesPerSecPerParticle <= 0 {
		l.MaxBytesPerSecPerParticle = 4 << 20 // 4 MiB/s
	}
	if l.MaxRequestsPerWindowPerParticle <= 0 {
		l.MaxRequestsPerWindowPerParticle = 64
	}
	if l.RateWindow <= 0 {
		l.RateWindow = time.Second
	}
	return l
}

// AssignmentLookup is the read-only interface Router uses to verify that an
// incoming AccessPermit targets a Particle's live assignment and generation.
type AssignmentLookup interface {
	ActiveAssignment(particle ParticleID) (Assignment, bool)
}

// EncryptedEnvelope carries a PolicyService-signed AccessPermit and an opaque
// end-to-end encrypted request payload. Router never decrypts Ciphertext.
type EncryptedEnvelope struct {
	Permit     AccessPermit
	Ciphertext []byte
}

// EncryptedReply carries an opaque end-to-end encrypted response payload and
// assignment metadata returned by a backend VM relay.
type EncryptedReply struct {
	ParticleID   ParticleID
	AssignmentID AssignmentID
	Generation   uint64
	Ciphertext   []byte
}

// BackendForwarder relays opaque encrypted envelopes to the host/enclave
// running the active assignment.
type BackendForwarder interface {
	Forward(ctx context.Context, assignment Assignment, req EncryptedEnvelope) (EncryptedReply, error)
}

// ObservedPayload records the exact opaque ciphertext and metadata observed by
// Router, demonstrating that Router never sees plaintext queries, replies,
// DEKs, or secrets.
type ObservedPayload struct {
	Direction        string
	ParticleID       ParticleID
	AssignmentID     AssignmentID
	Generation       uint64
	PermitID         string
	CiphertextBytes  int
	CiphertextSHA256 string
	Ciphertext       []byte
}

type windowSample struct {
	at        time.Time
	bytes     int64
	isRequest bool
}

type particleTraffic struct {
	inFlight int
	samples  []windowSample
}

// RouterOption configures Router construction.
type RouterOption func(*Router)

// WithRouterClock overrides the wall clock used by Router for permit expiry
// and sliding-window rate checks.
func WithRouterClock(fn func() time.Time) RouterOption {
	return func(r *Router) {
		if fn != nil {
			r.now = fn
		}
	}
}

// WithObservePayloads enables or disables in-memory retention of observed
// encrypted request and reply payloads for testing and inspection. Disabled by
// default to avoid unbounded memory growth.
func WithObservePayloads(enabled bool) RouterOption {
	return func(r *Router) {
		r.observePayloads = enabled
	}
}

// Router is the untrusted request router and placement scheduler.
//
// Role separation: Router holds NO signing keys, NO KMS credentials, NO
// Secrets Manager access, and NO DB DEKs. It holds ONLY PolicyService's public
// Ed25519 verification key to verify outer AccessPermits, enforce per-Particle
// resource quotas, propose placement, and forward opaque ciphertext.
type Router struct {
	policyPub       ed25519.PublicKey
	assignments     AssignmentLookup
	forwarder       BackendForwarder
	limits          RouterLimits
	now             func() time.Time
	observePayloads bool

	mu       sync.Mutex
	traffic  map[ParticleID]*particleTraffic
	observed []ObservedPayload
}

// NewRouter constructs a Router holding only PolicyService's public key.
func NewRouter(
	policyPub ed25519.PublicKey,
	assignments AssignmentLookup,
	forwarder BackendForwarder,
	limits RouterLimits,
	opts ...RouterOption,
) (*Router, error) {
	if len(policyPub) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%w: invalid policy public key", ErrInvalidArgument)
	}
	if assignments == nil {
		return nil, fmt.Errorf("%w: assignments lookup is required", ErrInvalidArgument)
	}
	if forwarder == nil {
		return nil, fmt.Errorf("%w: backend forwarder is required", ErrInvalidArgument)
	}
	r := &Router{
		policyPub:   slices.Clone(policyPub),
		assignments: assignments,
		forwarder:   forwarder,
		limits:      limits.withDefaults(),
		now:         func() time.Time { return time.Now().UTC() },
		traffic:     make(map[ParticleID]*particleTraffic),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(r)
		}
	}
	return r, nil
}

// ProposePlacement deterministically proposes a candidate host for particle.
// Placement proposals are non-authoritative: actual key release still requires
// trusted enrollment, Nitro PCR0/PCR16 attestation, and KMS verification.
func (r *Router) ProposePlacement(particle ParticleID, candidateHosts []string) (string, error) {
	if strings.TrimSpace(string(particle)) == "" {
		return "", fmt.Errorf("%w: empty particle_id", ErrInvalidArgument)
	}
	filtered := make([]string, 0, len(candidateHosts))
	for _, host := range candidateHosts {
		if h := strings.TrimSpace(host); h != "" {
			filtered = append(filtered, h)
		}
	}
	if len(filtered) == 0 {
		return "", fmt.Errorf("%w: no candidate hosts", ErrInvalidArgument)
	}
	slices.Sort(filtered)
	filtered = slices.Compact(filtered)

	h := fnv.New64a()
	_, _ = h.Write([]byte(particle))
	idx := int(h.Sum64() % uint64(len(filtered)))
	return filtered[idx], nil
}

// Route verifies the outer AccessPermit signature, expiry, active assignment,
// and per-Particle resource quotas, then forwards the opaque encrypted envelope
// and returns the opaque encrypted reply.
func (r *Router) Route(ctx context.Context, env EncryptedEnvelope) (EncryptedReply, error) {
	now := r.now().UTC()
	if err := env.Permit.Verify(r.policyPub, now); err != nil {
		return EncryptedReply{}, err
	}

	assign, ok := r.assignments.ActiveAssignment(env.Permit.ParticleID)
	if !ok || !assign.Active ||
		assign.AssignmentID != env.Permit.AssignmentID ||
		assign.Generation != env.Permit.Generation {
		return EncryptedReply{}, ErrStaleAssignment
	}

	if len(env.Ciphertext) == 0 {
		return EncryptedReply{}, fmt.Errorf("%w: empty ciphertext", ErrInvalidArgument)
	}
	if len(env.Ciphertext) > r.limits.MaxCiphertextBytes {
		return EncryptedReply{}, ErrPayloadTooLarge
	}

	if err := r.admitTraffic(env.Permit, len(env.Ciphertext), now, env.Ciphertext); err != nil {
		return EncryptedReply{}, err
	}
	defer r.releaseInFlight(env.Permit.ParticleID)

	reply, err := r.forwarder.Forward(ctx, assign, EncryptedEnvelope{
		Permit:     env.Permit,
		Ciphertext: slices.Clone(env.Ciphertext),
	})
	if err != nil {
		return EncryptedReply{}, err
	}
	if reply.ParticleID != assign.ParticleID ||
		reply.AssignmentID != assign.AssignmentID ||
		reply.Generation != assign.Generation {
		return EncryptedReply{}, ErrStaleAssignment
	}
	if len(reply.Ciphertext) == 0 {
		return EncryptedReply{}, fmt.Errorf("%w: empty reply ciphertext", ErrInvalidArgument)
	}
	if len(reply.Ciphertext) > r.limits.MaxCiphertextBytes {
		return EncryptedReply{}, ErrPayloadTooLarge
	}
	if err := r.chargeReplyBytes(env.Permit, len(reply.Ciphertext), r.now().UTC(), reply.Ciphertext); err != nil {
		return EncryptedReply{}, err
	}
	reply.Ciphertext = slices.Clone(reply.Ciphertext)
	return reply, nil
}

// InspectObservedPayloads returns a copy of all opaque payloads observed by
// Router across routed requests and replies.
func (r *Router) InspectObservedPayloads() []ObservedPayload {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]ObservedPayload, len(r.observed))
	for i, item := range r.observed {
		item.Ciphertext = slices.Clone(item.Ciphertext)
		out[i] = item
	}
	return out
}

func (r *Router) admitTraffic(permit AccessPermit, payloadBytes int, now time.Time, ciphertext []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	pt := r.traffic[permit.ParticleID]
	if pt == nil {
		pt = &particleTraffic{}
		r.traffic[permit.ParticleID] = pt
	}

	// Prune samples older than the rate window.
	cutoff := now.Add(-r.limits.RateWindow)
	keep := pt.samples[:0]
	var bytesInWindow int64
	reqCount := 0
	for _, s := range pt.samples {
		if s.at.After(cutoff) {
			keep = append(keep, s)
			bytesInWindow += s.bytes
			if s.isRequest {
				reqCount++
			}
		}
	}
	pt.samples = keep

	if pt.inFlight >= r.limits.MaxConcurrentPerParticle {
		return ErrConcurrencyLimitExceeded
	}
	if reqCount >= r.limits.MaxRequestsPerWindowPerParticle {
		return ErrRateLimitExceeded
	}
	maxBytesInWindow := r.maxBytesInWindow()
	if bytesInWindow+int64(payloadBytes) > maxBytesInWindow {
		return ErrRateLimitExceeded
	}

	pt.inFlight++
	pt.samples = append(pt.samples, windowSample{at: now, bytes: int64(payloadBytes), isRequest: true})
	r.recordObservedLocked("request", permit.ParticleID, permit.AssignmentID, permit.Generation, permit.PermitID, ciphertext)
	return nil
}

func (r *Router) maxBytesInWindow() int64 {
	maxBytes := int64(float64(r.limits.MaxBytesPerSecPerParticle) * r.limits.RateWindow.Seconds())
	if maxBytes < 1 && r.limits.MaxBytesPerSecPerParticle > 0 {
		maxBytes = r.limits.MaxBytesPerSecPerParticle
	}
	return maxBytes
}

func (r *Router) chargeReplyBytes(permit AccessPermit, replyBytes int, now time.Time, ciphertext []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	pt := r.traffic[permit.ParticleID]
	if pt == nil {
		pt = &particleTraffic{}
		r.traffic[permit.ParticleID] = pt
	}
	cutoff := now.Add(-r.limits.RateWindow)
	keep := pt.samples[:0]
	var bytesInWindow int64
	for _, s := range pt.samples {
		if s.at.After(cutoff) {
			keep = append(keep, s)
			bytesInWindow += s.bytes
		}
	}
	pt.samples = keep

	if bytesInWindow+int64(replyBytes) > r.maxBytesInWindow() {
		return ErrRateLimitExceeded
	}
	pt.samples = append(pt.samples, windowSample{at: now, bytes: int64(replyBytes), isRequest: false})
	r.recordObservedLocked("reply", permit.ParticleID, permit.AssignmentID, permit.Generation, permit.PermitID, ciphertext)
	return nil
}

func (r *Router) releaseInFlight(particle ParticleID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if pt := r.traffic[particle]; pt != nil && pt.inFlight > 0 {
		pt.inFlight--
	}
}

func (r *Router) recordObservedLocked(
	direction string,
	particle ParticleID,
	assignmentID AssignmentID,
	generation uint64,
	permitID string,
	ciphertext []byte,
) {
	if !r.observePayloads {
		return
	}
	sum := sha256.Sum256(ciphertext)
	r.observed = append(r.observed, ObservedPayload{
		Direction:        direction,
		ParticleID:       particle,
		AssignmentID:     assignmentID,
		Generation:       generation,
		PermitID:         permitID,
		CiphertextBytes:  len(ciphertext),
		CiphertextSHA256: hex.EncodeToString(sum[:]),
		Ciphertext:       slices.Clone(ciphertext),
	})
}
