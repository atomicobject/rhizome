package controlplane

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"time"
)

// DeploymentSubmitter is the narrow write interface exposed by PolicyService to
// PublisherService. It permits ONLY reading immutable particle bindings and
// staging deployment proposals — never approving releases, signing permits,
// decrypting keys, or mutating viewer sharing rules.
type DeploymentSubmitter interface {
	Binding(particle ParticleID) (ParticleBinding, bool)
	SubmitDeployment(proposal DeploymentProposal) error
}

// BundleArtifact represents a content-addressed application bundle prepared by
// PublisherService.
type BundleArtifact struct {
	Digest    BundleDigest
	SizeBytes int
}

// SnapshotArtifact represents opaque encrypted database snapshot metadata
// prepared by PublisherService. PublisherService never decrypts snapshots.
type SnapshotArtifact struct {
	ParticleID     ParticleID
	SnapshotDigest string
	SizeBytes      int
	PreparedAt     time.Time
}

// PublisherOption configures PublisherService construction.
type PublisherOption func(*PublisherService)

// WithPublisherClock overrides the wall clock used when preparing snapshots.
func WithPublisherClock(fn func() time.Time) PublisherOption {
	return func(p *PublisherService) {
		if fn != nil {
			p.now = fn
		}
	}
}

// PublisherService prepares content-addressed bundle digests and encrypted
// snapshot metadata, and submits deployment proposals to PolicyService.
//
// Role separation: PublisherService holds NO policy signing key, NO release
// approval key, NO KMS decrypt capability, and NO access to viewer sharing
// policy mutation.
type PublisherService struct {
	submitter DeploymentSubmitter
	now       func() time.Time
}

// NewPublisherService creates a PublisherService wired only to a narrow
// DeploymentSubmitter.
func NewPublisherService(submitter DeploymentSubmitter, opts ...PublisherOption) (*PublisherService, error) {
	if submitter == nil {
		return nil, fmt.Errorf("%w: deployment submitter is required", ErrInvalidArgument)
	}
	p := &PublisherService{
		submitter: submitter,
		now:       func() time.Time { return time.Now().UTC() },
	}
	for _, opt := range opts {
		if opt != nil {
			opt(p)
		}
	}
	return p, nil
}

// PrepareBundle computes a deterministic content-addressed SHA-256 BundleDigest
// for an app bundle archive.
func (p *PublisherService) PrepareBundle(bundleBytes []byte) (BundleArtifact, error) {
	if len(bundleBytes) == 0 {
		return BundleArtifact{}, fmt.Errorf("%w: empty bundle bytes", ErrInvalidArgument)
	}
	sum := sha256.Sum256(bundleBytes)
	return BundleArtifact{
		Digest:    BundleDigest("sha256:" + hex.EncodeToString(sum[:])),
		SizeBytes: len(bundleBytes),
	}, nil
}

// PrepareEncryptedSnapshot computes content-addressed metadata for an already
// encrypted snapshot ciphertext. PublisherService never receives or decrypts
// plaintext database bytes or DEKs.
func (p *PublisherService) PrepareEncryptedSnapshot(
	particle ParticleID,
	encryptedSnapshot []byte,
) (SnapshotArtifact, error) {
	if strings.TrimSpace(string(particle)) == "" {
		return SnapshotArtifact{}, fmt.Errorf("%w: empty particle_id", ErrInvalidArgument)
	}
	if len(encryptedSnapshot) == 0 {
		return SnapshotArtifact{}, fmt.Errorf("%w: empty encrypted snapshot", ErrInvalidArgument)
	}
	sum := sha256.Sum256(encryptedSnapshot)
	return SnapshotArtifact{
		ParticleID:     particle,
		SnapshotDigest: "sha256:" + hex.EncodeToString(sum[:]),
		SizeBytes:      len(encryptedSnapshot),
		PreparedAt:     p.now().UTC(),
	}, nil
}

// SubmitProposal builds a deployment proposal bound to the Particle's
// immutable (KeyARN, DBBinding, BrowserOrigin) and stages it with
// PolicyService. Activation still requires a separate owner-signed
// SignedReleaseApproval and live capability approval.
func (p *PublisherService) SubmitProposal(
	particle ParticleID,
	bundle BundleArtifact,
	snapshot SnapshotArtifact,
	capabilities []Capability,
) (DeploymentProposal, error) {
	if strings.TrimSpace(string(bundle.Digest)) == "" {
		return DeploymentProposal{}, fmt.Errorf("%w: empty bundle digest", ErrInvalidArgument)
	}
	if snapshot.ParticleID != "" && snapshot.ParticleID != particle {
		return DeploymentProposal{}, fmt.Errorf("%w: snapshot particle mismatch", ErrInvalidArgument)
	}
	binding, ok := p.submitter.Binding(particle)
	if !ok {
		return DeploymentProposal{}, ErrParticleNotFound
	}
	proposal := DeploymentProposal{
		ParticleID:     particle,
		BundleDigest:   bundle.Digest,
		Capabilities:   canonicalCapabilities(slices.Clone(capabilities)),
		KeyARN:         binding.KeyARN,
		DBBinding:      binding.DBBinding,
		BrowserOrigin:  binding.BrowserOrigin,
		SnapshotDigest: snapshot.SnapshotDigest,
		SetsViewers:    false,
	}
	if err := p.submitter.SubmitDeployment(proposal); err != nil {
		return DeploymentProposal{}, err
	}
	return proposal, nil
}
