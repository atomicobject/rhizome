// Package controlplane implements separated control-plane authorities for the
// Rhizome Cloud / server-side Particles prototype. Each authority holds a
// distinct cryptographic identity (separate Ed25519 keys, zero shared signing
// keys) and narrowly scoped interfaces matching the formal TLA+ models
// (KeyIsolation.tla, RevocationAndDelivery.tla, DeploymentAccess.tla).
package controlplane

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	releaseTupleDomain    = "rhizome-cloudproto-release-tuple-v1"
	releaseApprovalDomain = "rhizome-cloudproto-release-approval-v1"
	accessPermitDomain    = "rhizome-cloudproto-access-permit-v1"
)

// Strongly typed control-plane identifiers.
type (
	ParticleID   string
	ViewerID     string
	AssignmentID string
	BundleDigest string
	Capability   string
)

// Standard Particle capabilities matching DeploymentAccess.tla.
const (
	CapReadDB       Capability = "read_db"
	CapSummarizeAPI Capability = "summarize_api"
)

// Sentinel errors for policy, deployment, key-issuance, and routing guards.
var (
	ErrInvalidArgument               = errors.New("invalid argument")
	ErrParticleNotFound              = errors.New("particle not found")
	ErrParticleAlreadyRegistered     = errors.New("particle already registered")
	ErrSharedSigningKey              = errors.New("control-plane authorities must not share signing keys")
	ErrUnauthorized                  = errors.New("viewer not authorized by authoritative policy store")
	ErrAuthorizerDenied              = errors.New("external authorizer denied request")
	ErrViewerRevoked                 = errors.New("viewer authorization revoked")
	ErrAssignmentInactive            = errors.New("assignment is not active")
	ErrAssignmentExists              = errors.New("assignment already registered")
	ErrStaleAssignment               = errors.New("stale or mismatched assignment")
	ErrPermitInvalid                 = errors.New("access permit signature or fields invalid")
	ErrPermitExpired                 = errors.New("access permit expired")
	ErrPermitReplayed                = errors.New("access permit already consumed")
	ErrReleaseNotApproved            = errors.New("release tuple not approved by owner")
	ErrInvalidApprovalSignature      = errors.New("invalid release approval signature")
	ErrCapabilityNotApproved         = errors.New("capability not currently approved by owner")
	ErrCapabilityNotDeclared         = errors.New("capability not declared by active deployment")
	ErrImmutableBindingViolation     = errors.New("deployment attempted to alter immutable particle binding")
	ErrDuplicateOrigin               = errors.New("browser origin already bound to another particle")
	ErrDuplicateBindingResource      = errors.New("key ARN or DB binding already bound to another particle")
	ErrDeploymentCannotModifySharing = errors.New("code deployment cannot modify viewer sharing rules")
	ErrNoStagedDeployment            = errors.New("no staged deployment for particle")
	ErrStagedDeploymentExists        = errors.New("staged deployment already pending for particle")
	ErrChallengeAlreadySpent         = errors.New("assignment challenge already spent")
	ErrNoActiveChallenge             = errors.New("no active challenge for assignment")
	ErrChallengeMismatch             = errors.New("attestation nonce does not match live challenge")
	ErrRecipientNotEnrolled          = errors.New("recipient public key not enrolled for assignment")
	ErrRecipientKeyMismatch          = errors.New("attestation public key does not match enrolled recipient pin")
	ErrAttestationFailed             = errors.New("attestation verification failed")
	ErrKMSRejected                   = errors.New("KMS rejected key release")
	ErrBundleMismatch                = errors.New("deployment bundle digest does not match approved release")
	ErrRateLimitExceeded             = errors.New("particle rate limit exceeded")
	ErrConcurrencyLimitExceeded      = errors.New("particle concurrency limit exceeded")
	ErrPayloadTooLarge               = errors.New("encrypted payload exceeds maximum ciphertext size")
)

// ParticleBinding captures the immutable per-Particle resource and browser
// origin bindings (DeploymentAccess.tla: ImmutableParticleBindings,
// DistinctOriginsAcrossParticles).
type ParticleBinding struct {
	ParticleID    ParticleID
	KeyARN        string
	DBBinding     string
	BrowserOrigin string
}

// NormalizeBrowserOrigin validates and canonicalizes a browser origin
// (`scheme://host[:non-default-port]`), rejecting paths, queries, fragments,
// userinfo, and non-HTTP(S) schemes so equivalent origins like
// `https://a.example` and `https://a.example:443` map to one canonical string.
func NormalizeBrowserOrigin(raw string) (string, error) {
	if raw == "" || strings.TrimSpace(raw) != raw {
		return "", fmt.Errorf("%w: invalid browser_origin", ErrInvalidArgument)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Opaque != "" || u.User != nil ||
		u.Path != "" || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", fmt.Errorf("%w: browser_origin must be scheme://host[:port] with no path or query", ErrInvalidArgument)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && scheme != "http" {
		return "", fmt.Errorf("%w: browser_origin scheme must be http or https", ErrInvalidArgument)
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return "", fmt.Errorf("%w: browser_origin missing host", ErrInvalidArgument)
	}
	port := u.Port()
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
			return "", fmt.Errorf("%w: browser_origin has invalid port", ErrInvalidArgument)
		}
		if (scheme == "https" && n == 443) || (scheme == "http" && n == 80) {
			port = ""
		}
	}
	if port != "" {
		return scheme + "://" + net.JoinHostPort(host, port), nil
	}
	if strings.Contains(host, ":") {
		return scheme + "://[" + host + "]", nil
	}
	return scheme + "://" + host, nil
}

// Validate checks that every required field in the binding is non-empty and
// normalized.
func (b ParticleBinding) Validate() error {
	if strings.TrimSpace(string(b.ParticleID)) == "" {
		return fmt.Errorf("%w: empty particle_id", ErrInvalidArgument)
	}
	if strings.TrimSpace(b.KeyARN) == "" {
		return fmt.Errorf("%w: empty key_arn", ErrInvalidArgument)
	}
	if strings.TrimSpace(b.DBBinding) == "" {
		return fmt.Errorf("%w: empty db_binding", ErrInvalidArgument)
	}
	if _, err := NormalizeBrowserOrigin(b.BrowserOrigin); err != nil {
		return err
	}
	return nil
}

// Equal reports exact equality of all immutable binding fields, comparing
// browser origins in canonical normalized form.
func (b ParticleBinding) Equal(other ParticleBinding) bool {
	normA, errA := NormalizeBrowserOrigin(b.BrowserOrigin)
	normB, errB := NormalizeBrowserOrigin(other.BrowserOrigin)
	originEq := b.BrowserOrigin == other.BrowserOrigin
	if errA == nil && errB == nil {
		originEq = normA == normB
	}
	return b.ParticleID == other.ParticleID &&
		b.KeyARN == other.KeyARN &&
		b.DBBinding == other.DBBinding &&
		originEq
}

// ReleaseTuple binds an exact build digest, capability set, and immutable
// per-Particle resource/origin bindings (DeploymentAccess.tla: ReleaseTuple).
type ReleaseTuple struct {
	ParticleID    ParticleID
	BundleDigest  BundleDigest
	Capabilities  []Capability
	KeyARN        string
	DBBinding     string
	BrowserOrigin string
}

// Normalized returns a copy of r with Capabilities sorted and deduplicated and
// BrowserOrigin normalized to canonical scheme://host[:port] form when valid.
func (r ReleaseTuple) Normalized() ReleaseTuple {
	r.Capabilities = canonicalCapabilities(r.Capabilities)
	if norm, err := NormalizeBrowserOrigin(r.BrowserOrigin); err == nil {
		r.BrowserOrigin = norm
	}
	return r
}

// Validate checks that all fields of the release tuple are non-empty.
func (r ReleaseTuple) Validate() error {
	if err := r.Binding().Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(string(r.BundleDigest)) == "" {
		return fmt.Errorf("%w: empty bundle_digest", ErrInvalidArgument)
	}
	for _, cap := range r.Capabilities {
		if strings.TrimSpace(string(cap)) == "" {
			return fmt.Errorf("%w: empty capability", ErrInvalidArgument)
		}
	}
	return nil
}

// Binding extracts the ParticleBinding carried by this ReleaseTuple.
func (r ReleaseTuple) Binding() ParticleBinding {
	return ParticleBinding{
		ParticleID:    r.ParticleID,
		KeyARN:        r.KeyARN,
		DBBinding:     r.DBBinding,
		BrowserOrigin: r.BrowserOrigin,
	}
}

// CanonicalBytes returns a domain-separated, length-prefixed deterministic
// encoding of the ReleaseTuple.
func (r ReleaseTuple) CanonicalBytes() []byte {
	nr := r.Normalized()
	out := make([]byte, 0, 256)
	out = appendLPString(out, releaseTupleDomain)
	out = appendLPString(out, string(nr.ParticleID))
	out = appendLPString(out, string(nr.BundleDigest))
	out = appendLPString(out, nr.KeyARN)
	out = appendLPString(out, nr.DBBinding)
	out = appendLPString(out, nr.BrowserOrigin)
	out = binary.BigEndian.AppendUint32(out, uint32(len(nr.Capabilities)))
	for _, cap := range nr.Capabilities {
		out = appendLPString(out, string(cap))
	}
	return out
}

// Digest returns the SHA-256 hex digest of the canonical ReleaseTuple bytes.
func (r ReleaseTuple) Digest() string {
	sum := sha256.Sum256(r.CanonicalBytes())
	return hex.EncodeToString(sum[:])
}

// Equal reports whether two release tuples represent the exact same normalized
// release.
func (r ReleaseTuple) Equal(other ReleaseTuple) bool {
	a := r.Normalized()
	b := other.Normalized()
	return a.ParticleID == b.ParticleID &&
		a.BundleDigest == b.BundleDigest &&
		a.KeyARN == b.KeyARN &&
		a.DBBinding == b.DBBinding &&
		a.BrowserOrigin == b.BrowserOrigin &&
		slices.Equal(a.Capabilities, b.Capabilities)
}

// SignedReleaseApproval is an owner-signed attestation authorizing one exact
// ReleaseTuple. Signed exclusively by a distinct ReleaseAuthority key.
type SignedReleaseApproval struct {
	Release    ReleaseTuple
	ApproverID string
	ApprovedAt time.Time
	Signature  []byte
}

// CanonicalTranscript returns the deterministic bytes signed by the
// ReleaseAuthority private key.
func (a SignedReleaseApproval) CanonicalTranscript() []byte {
	out := make([]byte, 0, 320)
	out = appendLPString(out, releaseApprovalDomain)
	out = appendLPString(out, a.ApproverID)
	out = binary.BigEndian.AppendUint64(out, uint64(a.ApprovedAt.UTC().UnixNano()))
	out = appendLPBytes(out, a.Release.CanonicalBytes())
	return out
}

// SignReleaseApproval creates a SignedReleaseApproval using the owner's
// Ed25519 private key.
func SignReleaseApproval(
	priv ed25519.PrivateKey,
	approverID string,
	approvedAt time.Time,
	release ReleaseTuple,
) (SignedReleaseApproval, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return SignedReleaseApproval{}, fmt.Errorf("%w: invalid release approver private key", ErrInvalidArgument)
	}
	if strings.TrimSpace(approverID) == "" {
		return SignedReleaseApproval{}, fmt.Errorf("%w: empty approver_id", ErrInvalidArgument)
	}
	if approvedAt.IsZero() {
		return SignedReleaseApproval{}, fmt.Errorf("%w: zero approved_at timestamp", ErrInvalidArgument)
	}
	nr := release.Normalized()
	if err := nr.Validate(); err != nil {
		return SignedReleaseApproval{}, err
	}
	approval := SignedReleaseApproval{
		Release:    nr,
		ApproverID: approverID,
		ApprovedAt: approvedAt.UTC(),
	}
	approval.Signature = ed25519.Sign(priv, approval.CanonicalTranscript())
	return approval, nil
}

// Verify checks the Ed25519 signature and structural validity of a
// SignedReleaseApproval against the ReleaseAuthority public key.
func (a SignedReleaseApproval) Verify(pub ed25519.PublicKey) error {
	if len(pub) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: invalid release approver public key", ErrInvalidApprovalSignature)
	}
	if strings.TrimSpace(a.ApproverID) == "" || a.ApprovedAt.IsZero() {
		return fmt.Errorf("%w: missing approval metadata", ErrInvalidApprovalSignature)
	}
	if err := a.Release.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidApprovalSignature, err)
	}
	if len(a.Signature) != ed25519.SignatureSize {
		return fmt.Errorf("%w: malformed signature length", ErrInvalidApprovalSignature)
	}
	if !ed25519.Verify(pub, a.CanonicalTranscript(), a.Signature) {
		return ErrInvalidApprovalSignature
	}
	return nil
}

// AccessPermit is a short-lived, single-use signed permit issued by
// PolicyService binding a viewer request to a specific Particle, active VM
// assignment, generation, session, operation, request digest, sequence number,
// expiry, and nonce.
type AccessPermit struct {
	PermitID      string
	Viewer        ViewerID
	ParticleID    ParticleID
	AssignmentID  AssignmentID
	Generation    uint64
	SessionID     string
	Operation     string
	RequestDigest string
	Seq           uint64
	IssuedAt      time.Time
	ExpiresAt     time.Time
	Nonce         string
	Signature     []byte
}

// CanonicalTranscript returns the domain-separated, length-prefixed canonical
// signing transcript for AccessPermit.
func (p AccessPermit) CanonicalTranscript() []byte {
	out := make([]byte, 0, 384)
	out = appendLPString(out, accessPermitDomain)
	out = appendLPString(out, p.PermitID)
	out = appendLPString(out, string(p.Viewer))
	out = appendLPString(out, string(p.ParticleID))
	out = appendLPString(out, string(p.AssignmentID))
	out = binary.BigEndian.AppendUint64(out, p.Generation)
	out = appendLPString(out, p.SessionID)
	out = appendLPString(out, p.Operation)
	out = appendLPString(out, p.RequestDigest)
	out = binary.BigEndian.AppendUint64(out, p.Seq)
	out = binary.BigEndian.AppendUint64(out, uint64(p.IssuedAt.UTC().UnixNano()))
	out = binary.BigEndian.AppendUint64(out, uint64(p.ExpiresAt.UTC().UnixNano()))
	out = appendLPString(out, p.Nonce)
	return out
}

// ValidateFields verifies that all required AccessPermit fields are populated
// and time bounds are well-formed.
func (p AccessPermit) ValidateFields() error {
	if strings.TrimSpace(p.PermitID) == "" ||
		strings.TrimSpace(string(p.Viewer)) == "" ||
		strings.TrimSpace(string(p.ParticleID)) == "" ||
		strings.TrimSpace(string(p.AssignmentID)) == "" ||
		p.Generation == 0 ||
		strings.TrimSpace(p.SessionID) == "" ||
		strings.TrimSpace(p.Operation) == "" ||
		strings.TrimSpace(p.RequestDigest) == "" ||
		strings.TrimSpace(p.Nonce) == "" ||
		p.IssuedAt.IsZero() ||
		p.ExpiresAt.IsZero() ||
		!p.ExpiresAt.After(p.IssuedAt) {
		return ErrPermitInvalid
	}
	return nil
}

// VerifySignature verifies the Ed25519 signature and field structure without
// checking wall-clock expiration.
func (p AccessPermit) VerifySignature(pub ed25519.PublicKey) error {
	if len(pub) != ed25519.PublicKeySize {
		return fmt.Errorf("%w: invalid policy public key", ErrPermitInvalid)
	}
	if err := p.ValidateFields(); err != nil {
		return err
	}
	if len(p.Signature) != ed25519.SignatureSize {
		return fmt.Errorf("%w: malformed signature length", ErrPermitInvalid)
	}
	if !ed25519.Verify(pub, p.CanonicalTranscript(), p.Signature) {
		return ErrPermitInvalid
	}
	return nil
}

// Verify checks both the Ed25519 signature and validity window at time now.
func (p AccessPermit) Verify(pub ed25519.PublicKey, now time.Time) error {
	if err := p.VerifySignature(pub); err != nil {
		return err
	}
	nowUTC := now.UTC()
	if nowUTC.Before(p.IssuedAt.UTC()) {
		return fmt.Errorf("%w: permit not yet valid", ErrPermitInvalid)
	}
	if nowUTC.After(p.ExpiresAt.UTC()) {
		return ErrPermitExpired
	}
	return nil
}

// Assignment records the currently active VM assignment and monotonic
// generation for a Particle.
type Assignment struct {
	ParticleID   ParticleID
	AssignmentID AssignmentID
	Generation   uint64
	Active       bool
}

// DeploymentProposal is submitted by a publisher/CI pipeline and staged for
// release/capability/binding/sharing checks before activation.
type DeploymentProposal struct {
	ParticleID       ParticleID
	BundleDigest     BundleDigest
	Capabilities     []Capability
	KeyARN           string
	DBBinding        string
	BrowserOrigin    string
	SnapshotDigest   string
	SetsViewers      bool
	RequestedViewers []ViewerID
}

// ReleaseTuple constructs the normalized ReleaseTuple corresponding to this
// deployment proposal.
func (d DeploymentProposal) ReleaseTuple() ReleaseTuple {
	return (ReleaseTuple{
		ParticleID:    d.ParticleID,
		BundleDigest:  d.BundleDigest,
		Capabilities:  d.Capabilities,
		KeyARN:        d.KeyARN,
		DBBinding:     d.DBBinding,
		BrowserOrigin: d.BrowserOrigin,
	}).Normalized()
}

// ActiveDeployment records the live activated deployment for a Particle.
type ActiveDeployment struct {
	Version        uint64
	Release        ReleaseTuple
	SnapshotDigest string
	ActivatedAt    time.Time
}

// HashPublicKey returns the canonical SHA-256 hex fingerprint of a recipient
// public key byte slice.
func HashPublicKey(pubKey []byte) string {
	sum := sha256.Sum256(pubKey)
	return hex.EncodeToString(sum[:])
}

func canonicalCapabilities(in []Capability) []Capability {
	if len(in) == 0 {
		return nil
	}
	out := slices.Clone(in)
	slices.Sort(out)
	return slices.Compact(out)
}

func appendLPString(dst []byte, s string) []byte {
	dst = binary.BigEndian.AppendUint32(dst, uint32(len(s)))
	return append(dst, s...)
}

func appendLPBytes(dst []byte, b []byte) []byte {
	dst = binary.BigEndian.AppendUint32(dst, uint32(len(b)))
	return append(dst, b...)
}
