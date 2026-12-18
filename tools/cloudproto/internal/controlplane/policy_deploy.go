package controlplane

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"slices"
	"strings"
	"time"
)

// ReleaseAuthority represents the platform/Particle owner's separate release
// approval identity. Its Ed25519 signing key is never shared with PolicyService,
// PublisherService, KeyIssuer, or Router.
type ReleaseAuthority struct {
	ownerID string
	pub     ed25519.PublicKey
	priv    ed25519.PrivateKey
}

// NewReleaseAuthority creates a ReleaseAuthority with a freshly generated
// Ed25519 keypair.
func NewReleaseAuthority(ownerID string) (*ReleaseAuthority, error) {
	if strings.TrimSpace(ownerID) == "" {
		return nil, fmt.Errorf("%w: empty owner_id", ErrInvalidArgument)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate release authority key: %w", err)
	}
	return &ReleaseAuthority{
		ownerID: ownerID,
		pub:     pub,
		priv:    priv,
	}, nil
}

// NewReleaseAuthorityWithKey creates a ReleaseAuthority using an explicit
// Ed25519 private key.
func NewReleaseAuthorityWithKey(ownerID string, priv ed25519.PrivateKey) (*ReleaseAuthority, error) {
	if strings.TrimSpace(ownerID) == "" {
		return nil, fmt.Errorf("%w: empty owner_id", ErrInvalidArgument)
	}
	if len(priv) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("%w: invalid Ed25519 private key", ErrInvalidArgument)
	}
	pub := priv.Public().(ed25519.PublicKey)
	return &ReleaseAuthority{
		ownerID: ownerID,
		pub:     slices.Clone(pub),
		priv:    slices.Clone(priv),
	}, nil
}

// OwnerID returns the identifier of this release approver.
func (r *ReleaseAuthority) OwnerID() string { return r.ownerID }

// PublicKey returns a copy of the release approver's Ed25519 public key.
func (r *ReleaseAuthority) PublicKey() ed25519.PublicKey {
	return slices.Clone(r.pub)
}

// SignRelease signs an exact ReleaseTuple with the owner's private key.
func (r *ReleaseAuthority) SignRelease(release ReleaseTuple, approvedAt time.Time) (SignedReleaseApproval, error) {
	return SignReleaseApproval(r.priv, r.ownerID, approvedAt, release)
}

// RegisterParticle establishes a Particle's immutable resource/origin binding,
// initial standing capabilities, initial owner-signed release, initial viewer
// set, and initial active assignment (generation 1).
func (p *PolicyService) RegisterParticle(
	binding ParticleBinding,
	initialApproval SignedReleaseApproval,
	initialCaps []Capability,
	initialViewers []ViewerID,
	initialAssignment AssignmentID,
) error {
	if err := binding.Validate(); err != nil {
		return err
	}
	normOrigin, err := NormalizeBrowserOrigin(binding.BrowserOrigin)
	if err != nil {
		return err
	}
	binding.BrowserOrigin = normOrigin
	if strings.TrimSpace(string(initialAssignment)) == "" {
		return fmt.Errorf("%w: empty initial assignment_id", ErrInvalidArgument)
	}
	if err := initialApproval.Verify(p.releaseApproverPub); err != nil {
		return err
	}
	if !initialApproval.Release.Binding().Equal(binding) {
		return ErrImmutableBindingViolation
	}

	capSet := make(map[Capability]bool, len(initialCaps))
	for _, c := range canonicalCapabilities(initialCaps) {
		if strings.TrimSpace(string(c)) == "" {
			return fmt.Errorf("%w: empty capability", ErrInvalidArgument)
		}
		capSet[c] = true
	}
	for _, reqCap := range initialApproval.Release.Capabilities {
		if !capSet[reqCap] {
			return fmt.Errorf("%w: initial release requires unapproved capability %q", ErrCapabilityNotApproved, reqCap)
		}
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if _, exists := p.bindings[binding.ParticleID]; exists {
		return ErrParticleAlreadyRegistered
	}
	if owner, used := p.origins[normOrigin]; used && owner != binding.ParticleID {
		return fmt.Errorf("%w: %q already bound to %q", ErrDuplicateOrigin, normOrigin, owner)
	}
	if owner, used := p.keyARNs[binding.KeyARN]; used && owner != binding.ParticleID {
		return fmt.Errorf("%w: key %q already bound to %q", ErrDuplicateBindingResource, binding.KeyARN, owner)
	}
	if owner, used := p.dbBindings[binding.DBBinding]; used && owner != binding.ParticleID {
		return fmt.Errorf("%w: db %q already bound to %q", ErrDuplicateBindingResource, binding.DBBinding, owner)
	}

	viewers := make(map[ViewerID]bool, len(initialViewers))
	for _, v := range initialViewers {
		if strings.TrimSpace(string(v)) == "" {
			return fmt.Errorf("%w: empty viewer_id", ErrInvalidArgument)
		}
		viewers[v] = true
	}

	nr := initialApproval.Release.Normalized()
	initialApproval.Release = nr
	relDigest := nr.Digest()

	p.bindings[binding.ParticleID] = binding
	p.origins[normOrigin] = binding.ParticleID
	p.keyARNs[binding.KeyARN] = binding.ParticleID
	p.dbBindings[binding.DBBinding] = binding.ParticleID
	p.authorized[binding.ParticleID] = viewers
	p.approvedCaps[binding.ParticleID] = capSet
	p.approvedReleases[binding.ParticleID] = map[string]SignedReleaseApproval{
		relDigest: initialApproval,
	}
	p.activeDeployments[binding.ParticleID] = &ActiveDeployment{
		Version:     1,
		Release:     nr,
		ActivatedAt: p.now().UTC(),
	}
	p.activeAssignments[binding.ParticleID] = &Assignment{
		ParticleID:   binding.ParticleID,
		AssignmentID: initialAssignment,
		Generation:   1,
		Active:       true,
	}
	return nil
}

// Binding returns the immutable ParticleBinding for particle.
func (p *PolicyService) Binding(particle ParticleID) (ParticleBinding, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	b, ok := p.bindings[particle]
	return b, ok
}

// GrantCapability approves a standing capability entitlement for particle.
func (p *PolicyService) GrantCapability(particle ParticleID, cap Capability) error {
	if strings.TrimSpace(string(cap)) == "" {
		return fmt.Errorf("%w: empty capability", ErrInvalidArgument)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	caps, ok := p.approvedCaps[particle]
	if !ok {
		return ErrParticleNotFound
	}
	caps[cap] = true
	return nil
}

// RevokeCapability revokes a standing capability entitlement for particle.
// Existing active/staged deployment declarations and historical release
// approvals remain untouched, while future activations AND live runtime
// capability uses are blocked (DeploymentAccess.tla: OwnerRevokeCap,
// CapabilityUseRequiresLiveApproval).
func (p *PolicyService) RevokeCapability(particle ParticleID, cap Capability) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	caps, ok := p.approvedCaps[particle]
	if !ok {
		return ErrParticleNotFound
	}
	delete(caps, cap)
	return nil
}

// CheckRuntimeCapability verifies that cap is both declared in particle's
// active deployment AND live-approved in approvedCaps[particle].
func (p *PolicyService) CheckRuntimeCapability(particle ParticleID, cap Capability) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	active, ok := p.activeDeployments[particle]
	if !ok {
		return ErrParticleNotFound
	}
	if !slices.Contains(active.Release.Capabilities, cap) {
		return fmt.Errorf("%w: %q", ErrCapabilityNotDeclared, cap)
	}
	if !p.approvedCaps[particle][cap] {
		return fmt.Errorf("%w: %q", ErrCapabilityNotApproved, cap)
	}
	return nil
}

// ApproveRelease validates and records an owner-signed exact ReleaseTuple.
func (p *PolicyService) ApproveRelease(approval SignedReleaseApproval) error {
	if err := approval.Verify(p.releaseApproverPub); err != nil {
		return err
	}
	nr := approval.Release.Normalized()
	approval.Release = nr

	p.mu.Lock()
	defer p.mu.Unlock()

	binding, ok := p.bindings[nr.ParticleID]
	if !ok {
		return ErrParticleNotFound
	}
	if !nr.Binding().Equal(binding) {
		return ErrImmutableBindingViolation
	}
	for _, cap := range nr.Capabilities {
		if !p.approvedCaps[nr.ParticleID][cap] {
			return fmt.Errorf("%w: %q", ErrCapabilityNotApproved, cap)
		}
	}
	p.approvedReleases[nr.ParticleID][nr.Digest()] = approval
	return nil
}

// SubmitDeployment stages a candidate deployment proposal for particle without
// mutating effective viewers or active deployment state.
func (p *PolicyService) SubmitDeployment(proposal DeploymentProposal) error {
	if strings.TrimSpace(string(proposal.ParticleID)) == "" {
		return fmt.Errorf("%w: empty particle_id", ErrInvalidArgument)
	}
	if strings.TrimSpace(string(proposal.BundleDigest)) == "" {
		return fmt.Errorf("%w: empty bundle_digest", ErrInvalidArgument)
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if _, ok := p.bindings[proposal.ParticleID]; !ok {
		return ErrParticleNotFound
	}
	if p.stagedDeployments[proposal.ParticleID] != nil {
		return ErrStagedDeploymentExists
	}

	copied := proposal
	copied.Capabilities = canonicalCapabilities(proposal.Capabilities)
	copied.RequestedViewers = slices.Clone(proposal.RequestedViewers)
	p.stagedDeployments[proposal.ParticleID] = &copied
	return nil
}

// ActivateDeployment enforces all deployment isolation guards from
// DeploymentAccess.tla before activating the staged deployment:
//  1. SeparateDeployFromSharing: deployment cannot set or alter viewers.
//  2. ImmutableParticleBindings: KeyARN, DBBinding, and BrowserOrigin must match
//     the immutable ParticleBinding.
//  3. ExactReleaseApprovalRequired: exact ReleaseTuple must carry a valid
//     owner-signed approval.
//  4. NoSilentCapabilityExpansion: all declared capabilities must currently be
//     in live approvedCaps[particle].
//
// Any failure clears the staged deployment and leaves active deployments and
// viewer sharing rules untouched.
func (p *PolicyService) ActivateDeployment(particle ParticleID) (ActiveDeployment, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	binding, ok := p.bindings[particle]
	if !ok {
		return ActiveDeployment{}, ErrParticleNotFound
	}
	staged := p.stagedDeployments[particle]
	if staged == nil {
		return ActiveDeployment{}, ErrNoStagedDeployment
	}
	// Always consume/clear the staged slot on both success and rejection
	// (matching ActivateDeployA / RejectDeployA in DeploymentAccess.tla).
	delete(p.stagedDeployments, particle)

	// Guard 1: Code deployment cannot touch viewer sharing rules.
	if staged.SetsViewers || len(staged.RequestedViewers) > 0 {
		return ActiveDeployment{}, ErrDeploymentCannotModifySharing
	}

	rel := staged.ReleaseTuple()

	// Guard 2: Immutable per-Particle resource and origin bindings.
	if !rel.Binding().Equal(binding) {
		return ActiveDeployment{}, ErrImmutableBindingViolation
	}

	// Guard 3: Exact owner-signed release approval required.
	approval, approved := p.approvedReleases[particle][rel.Digest()]
	if !approved {
		return ActiveDeployment{}, ErrReleaseNotApproved
	}
	if err := approval.Verify(p.releaseApproverPub); err != nil {
		return ActiveDeployment{}, err
	}
	if !approval.Release.Equal(rel) {
		return ActiveDeployment{}, ErrReleaseNotApproved
	}

	// Guard 4: Every declared capability must be live-approved at activation.
	for _, cap := range rel.Capabilities {
		if !p.approvedCaps[particle][cap] {
			return ActiveDeployment{}, fmt.Errorf("%w: %q", ErrCapabilityNotApproved, cap)
		}
	}

	prev := p.activeDeployments[particle]
	next := &ActiveDeployment{
		Version:        prev.Version + 1,
		Release:        rel,
		SnapshotDigest: staged.SnapshotDigest,
		ActivatedAt:    p.now().UTC(),
	}
	p.activeDeployments[particle] = next
	return cloneActiveDeployment(next), nil
}

// ActiveDeployment returns a copy of the live active deployment for particle.
func (p *PolicyService) ActiveDeployment(particle ParticleID) (ActiveDeployment, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	d, ok := p.activeDeployments[particle]
	if !ok {
		return ActiveDeployment{}, false
	}
	return cloneActiveDeployment(d), true
}

// ActiveReleaseApproval returns the owner-signed release approval matching the
// currently active deployment for particle.
func (p *PolicyService) ActiveReleaseApproval(particle ParticleID) (SignedReleaseApproval, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	d, ok := p.activeDeployments[particle]
	if !ok {
		return SignedReleaseApproval{}, false
	}
	a, ok := p.approvedReleases[particle][d.Release.Digest()]
	if !ok {
		return SignedReleaseApproval{}, false
	}
	a.Signature = slices.Clone(a.Signature)
	a.Release = a.Release.Normalized()
	return a, true
}

func cloneActiveDeployment(d *ActiveDeployment) ActiveDeployment {
	return ActiveDeployment{
		Version:        d.Version,
		Release:        d.Release.Normalized(),
		SnapshotDigest: d.SnapshotDigest,
		ActivatedAt:    d.ActivatedAt,
	}
}
