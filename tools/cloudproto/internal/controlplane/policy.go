package controlplane

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

const defaultMaxPermitTTL = 30 * time.Second

// AuthorizerFunc is an optional external authorizer (e.g., an AWS Lambda
// Cedar/AVP authorizer). PolicyService enforces dual-check authorization:
// BOTH AuthorizerFunc (when configured) AND the authoritative policy store
// must allow the request (RevocationAndDelivery.tla: ForgedLambdaCannotAuthorize).
type AuthorizerFunc func(ctx context.Context, viewer ViewerID, particle ParticleID, operation string) (bool, error)

// PermitRequest specifies the parameters for issuing a short-lived AccessPermit.
type PermitRequest struct {
	Viewer        ViewerID
	ParticleID    ParticleID
	SessionID     string
	Operation     string
	RequestDigest string
	Seq           uint64
	TTL           time.Duration
}

// PolicyOption configures PolicyService construction.
type PolicyOption func(*policyConfig)

type policyConfig struct {
	externalAuth AuthorizerFunc
	clock        func() time.Time
	maxPermitTTL time.Duration
	signerPriv   ed25519.PrivateKey
}

// WithExternalAuthorizer attaches an external authorizer for dual-check
// admission enforcement.
func WithExternalAuthorizer(fn AuthorizerFunc) PolicyOption {
	return func(c *policyConfig) { c.externalAuth = fn }
}

// WithClock overrides the PolicyService wall clock (useful in deterministic tests).
func WithClock(fn func() time.Time) PolicyOption {
	return func(c *policyConfig) { c.clock = fn }
}

// WithMaxPermitTTL sets the maximum allowed TTL for issued AccessPermits.
func WithMaxPermitTTL(d time.Duration) PolicyOption {
	return func(c *policyConfig) { c.maxPermitTTL = d }
}

// WithPolicySignerKey provides an explicit Ed25519 private key for PolicyService.
// Construction fails with ErrSharedSigningKey if it matches the ReleaseAuthority key.
func WithPolicySignerKey(priv ed25519.PrivateKey) PolicyOption {
	return func(c *policyConfig) { c.signerPriv = slices.Clone(priv) }
}

// PolicyService owns the authoritative viewer sharing store, standing
// capability entitlements, verified release approvals, active deployments,
// active assignments, and permit signing key.
//
// It NEVER holds the ReleaseAuthority private key, KMS credentials, or DB DEKs.
type PolicyService struct {
	policyPub          ed25519.PublicKey
	policyPriv         ed25519.PrivateKey
	releaseApproverPub ed25519.PublicKey
	now                func() time.Time
	maxPermitTTL       time.Duration

	mu                sync.Mutex
	externalAuth      AuthorizerFunc
	bindings          map[ParticleID]ParticleBinding
	origins           map[string]ParticleID
	keyARNs           map[string]ParticleID
	dbBindings        map[string]ParticleID
	authorized        map[ParticleID]map[ViewerID]bool
	approvedCaps      map[ParticleID]map[Capability]bool
	approvedReleases  map[ParticleID]map[string]SignedReleaseApproval
	stagedDeployments map[ParticleID]*DeploymentProposal
	activeDeployments map[ParticleID]*ActiveDeployment
	activeAssignments map[ParticleID]*Assignment
	usedPermits       map[string]time.Time
}

// NewPolicyService creates a PolicyService with its own distinct Ed25519
// policySigner keypair, verifying that it does not share a key with
// releaseApproverPub.
func NewPolicyService(releaseApproverPub ed25519.PublicKey, opts ...PolicyOption) (*PolicyService, error) {
	if len(releaseApproverPub) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%w: invalid release approver public key", ErrInvalidArgument)
	}
	cfg := policyConfig{
		clock:        func() time.Time { return time.Now().UTC() },
		maxPermitTTL: defaultMaxPermitTTL,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.clock == nil {
		cfg.clock = func() time.Time { return time.Now().UTC() }
	}
	if cfg.maxPermitTTL <= 0 {
		return nil, fmt.Errorf("%w: maxPermitTTL must be positive", ErrInvalidArgument)
	}

	var pub ed25519.PublicKey
	var priv ed25519.PrivateKey
	if len(cfg.signerPriv) > 0 {
		if len(cfg.signerPriv) != ed25519.PrivateKeySize {
			return nil, fmt.Errorf("%w: invalid policy signer key", ErrInvalidArgument)
		}
		priv = slices.Clone(cfg.signerPriv)
		pub = slices.Clone(priv.Public().(ed25519.PublicKey))
	} else {
		var err error
		pub, priv, err = ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, fmt.Errorf("generate policy signer key: %w", err)
		}
	}
	if bytes.Equal(pub, releaseApproverPub) {
		return nil, ErrSharedSigningKey
	}

	return &PolicyService{
		policyPub:          pub,
		policyPriv:         priv,
		releaseApproverPub: slices.Clone(releaseApproverPub),
		now:                cfg.clock,
		maxPermitTTL:       cfg.maxPermitTTL,
		externalAuth:       cfg.externalAuth,
		bindings:           make(map[ParticleID]ParticleBinding),
		origins:            make(map[string]ParticleID),
		keyARNs:            make(map[string]ParticleID),
		dbBindings:         make(map[string]ParticleID),
		authorized:         make(map[ParticleID]map[ViewerID]bool),
		approvedCaps:       make(map[ParticleID]map[Capability]bool),
		approvedReleases:   make(map[ParticleID]map[string]SignedReleaseApproval),
		stagedDeployments:  make(map[ParticleID]*DeploymentProposal),
		activeDeployments:  make(map[ParticleID]*ActiveDeployment),
		activeAssignments:  make(map[ParticleID]*Assignment),
		usedPermits:        make(map[string]time.Time),
	}, nil
}

// PublicKey returns a copy of PolicyService's Ed25519 verification key.
func (p *PolicyService) PublicKey() ed25519.PublicKey {
	return slices.Clone(p.policyPub)
}

// SetExternalAuthorizer updates the external authorizer callback used in
// dual-check admission.
func (p *PolicyService) SetExternalAuthorizer(fn AuthorizerFunc) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.externalAuth = fn
}

// GrantViewer authorizes viewer on particle independently of code deployments.
func (p *PolicyService) GrantViewer(particle ParticleID, viewer ViewerID) error {
	if strings.TrimSpace(string(viewer)) == "" {
		return fmt.Errorf("%w: empty viewer_id", ErrInvalidArgument)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	viewers, ok := p.authorized[particle]
	if !ok {
		return ErrParticleNotFound
	}
	viewers[viewer] = true
	return nil
}

// RevokeViewer immediately revokes viewer on particle under the authoritative
// policy mutex, leaving all other viewers unaffected.
func (p *PolicyService) RevokeViewer(particle ParticleID, viewer ViewerID) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	viewers, ok := p.authorized[particle]
	if !ok {
		return ErrParticleNotFound
	}
	delete(viewers, viewer)
	return nil
}

// IsViewerAuthorized reports whether viewer is currently authorized on particle.
func (p *PolicyService) IsViewerAuthorized(particle ParticleID, viewer ViewerID) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.authorized[particle][viewer]
}

// EffectiveViewers returns the sorted list of viewers currently authorized on
// particle.
func (p *PolicyService) EffectiveViewers(particle ParticleID) []ViewerID {
	p.mu.Lock()
	defer p.mu.Unlock()
	viewers := p.authorized[particle]
	out := make([]ViewerID, 0, len(viewers))
	for v, ok := range viewers {
		if ok {
			out = append(out, v)
		}
	}
	slices.Sort(out)
	return out
}

// AdvanceAssignment atomically moves particle to a new active assignment ID and
// increments its generation under the authoritative policy mutex.
func (p *PolicyService) AdvanceAssignment(particle ParticleID, newAssignmentID AssignmentID) (Assignment, error) {
	if strings.TrimSpace(string(newAssignmentID)) == "" {
		return Assignment{}, fmt.Errorf("%w: empty assignment_id", ErrInvalidArgument)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	cur, ok := p.activeAssignments[particle]
	if !ok {
		return Assignment{}, ErrParticleNotFound
	}
	next := &Assignment{
		ParticleID:   particle,
		AssignmentID: newAssignmentID,
		Generation:   cur.Generation + 1,
		Active:       true,
	}
	p.activeAssignments[particle] = next
	return *next, nil
}

// RetireAssignment marks particle's current assignment inactive under the
// authoritative policy mutex.
func (p *PolicyService) RetireAssignment(particle ParticleID) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	cur, ok := p.activeAssignments[particle]
	if !ok {
		return ErrParticleNotFound
	}
	cur.Active = false
	return nil
}

// ActiveAssignment returns the current assignment state for particle.
func (p *PolicyService) ActiveAssignment(particle ParticleID) (Assignment, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	cur, ok := p.activeAssignments[particle]
	if !ok {
		return Assignment{}, false
	}
	return *cur, true
}

// IssuePermit validates dual-check authorization (external authorizer AND
// authoritative policy store), verifies an active assignment and TTL bounds,
// and signs a short-lived single-use AccessPermit.
func (p *PolicyService) IssuePermit(ctx context.Context, req PermitRequest) (AccessPermit, error) {
	if strings.TrimSpace(string(req.Viewer)) == "" ||
		strings.TrimSpace(string(req.ParticleID)) == "" ||
		strings.TrimSpace(req.SessionID) == "" ||
		strings.TrimSpace(req.Operation) == "" ||
		strings.TrimSpace(req.RequestDigest) == "" {
		return AccessPermit{}, fmt.Errorf("%w: missing required permit request fields", ErrInvalidArgument)
	}
	ttl := req.TTL
	if ttl == 0 {
		ttl = p.maxPermitTTL
	}
	if ttl <= 0 || ttl > p.maxPermitTTL {
		return AccessPermit{}, fmt.Errorf("%w: ttl %v outside (0, %v]", ErrInvalidArgument, ttl, p.maxPermitTTL)
	}

	// Capture external authorizer without holding lock during external call.
	p.mu.Lock()
	extAuth := p.externalAuth
	p.mu.Unlock()

	if extAuth != nil {
		allowed, err := extAuth(ctx, req.Viewer, req.ParticleID, req.Operation)
		if err != nil {
			return AccessPermit{}, fmt.Errorf("%w: %v", ErrAuthorizerDenied, err)
		}
		if !allowed {
			return AccessPermit{}, ErrAuthorizerDenied
		}
	}

	// Authoritative check + assignment read under policy mutex.
	// Even if extAuth returned true (e.g., compromised/forged Lambda),
	// unauthorized viewers are rejected here (ForgedLambdaCannotAuthorize).
	p.mu.Lock()
	viewers, exists := p.authorized[req.ParticleID]
	if !exists {
		p.mu.Unlock()
		return AccessPermit{}, ErrParticleNotFound
	}
	if !viewers[req.Viewer] {
		p.mu.Unlock()
		return AccessPermit{}, ErrUnauthorized
	}
	assign := p.activeAssignments[req.ParticleID]
	if assign == nil || !assign.Active {
		p.mu.Unlock()
		return AccessPermit{}, ErrAssignmentInactive
	}
	assignCopy := *assign
	issuedAt := p.now().UTC()
	p.mu.Unlock()

	permitID, err := randomHex(16)
	if err != nil {
		return AccessPermit{}, fmt.Errorf("generate permit_id: %w", err)
	}
	nonce, err := randomHex(16)
	if err != nil {
		return AccessPermit{}, fmt.Errorf("generate permit nonce: %w", err)
	}

	permit := AccessPermit{
		PermitID:      permitID,
		Viewer:        req.Viewer,
		ParticleID:    req.ParticleID,
		AssignmentID:  assignCopy.AssignmentID,
		Generation:    assignCopy.Generation,
		SessionID:     req.SessionID,
		Operation:     req.Operation,
		RequestDigest: req.RequestDigest,
		Seq:           req.Seq,
		IssuedAt:      issuedAt,
		ExpiresAt:     issuedAt.Add(ttl),
		Nonce:         nonce,
	}
	permit.Signature = ed25519.Sign(p.policyPriv, permit.CanonicalTranscript())
	return permit, nil
}

func randomHex(nBytes int) (string, error) {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}
