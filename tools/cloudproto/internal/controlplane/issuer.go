package controlplane

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"fmt"
	"slices"
	"strings"
	"sync"
)

// EnrolledRecipientRegistry stores trusted pre-authorized recipient public key
// hashes for active assignments (KeyIsolation.tla: enrolledKey,
// PinEnrolledRecipientKey). It is populated independently of the EC2 host and
// router so a rogue VM with identical PCR0+PCR16 cannot steal a Particle's key.
type EnrolledRecipientRegistry struct {
	mu      sync.RWMutex
	entries map[enrollmentKey]string
}

type enrollmentKey struct {
	particle   ParticleID
	assignment AssignmentID
}

// NewEnrolledRecipientRegistry creates an empty recipient pin registry.
func NewEnrolledRecipientRegistry() *EnrolledRecipientRegistry {
	return &EnrolledRecipientRegistry{
		entries: make(map[enrollmentKey]string),
	}
}

// Enroll pins the SHA-256 hex fingerprint of the authorized enclave recipient
// public key for (particleID, assignmentID). Once enrolled for an assignment,
// the pin cannot be silently overwritten without explicit revocation.
func (r *EnrolledRecipientRegistry) Enroll(
	particleID ParticleID,
	assignmentID AssignmentID,
	recipientPubKeyHash string,
) error {
	if strings.TrimSpace(string(particleID)) == "" ||
		strings.TrimSpace(string(assignmentID)) == "" ||
		strings.TrimSpace(recipientPubKeyHash) == "" {
		return fmt.Errorf("%w: particle_id, assignment_id, and recipientPubKeyHash are required", ErrInvalidArgument)
	}
	norm := strings.ToLower(strings.TrimSpace(recipientPubKeyHash))
	key := enrollmentKey{particle: particleID, assignment: assignmentID}

	r.mu.Lock()
	defer r.mu.Unlock()
	if existing, exists := r.entries[key]; exists && existing != norm {
		return fmt.Errorf("%w: recipient key already pinned for (%s, %s)", ErrRecipientKeyMismatch, particleID, assignmentID)
	}
	r.entries[key] = norm
	return nil
}

// Lookup returns the pinned recipient public key hash for (particleID, assignmentID).
func (r *EnrolledRecipientRegistry) Lookup(particleID ParticleID, assignmentID AssignmentID) (string, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	h, ok := r.entries[enrollmentKey{particle: particleID, assignment: assignmentID}]
	return h, ok
}

// Revoke removes an enrolled recipient pin for (particleID, assignmentID).
func (r *EnrolledRecipientRegistry) Revoke(particleID ParticleID, assignmentID AssignmentID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.entries, enrollmentKey{particle: particleID, assignment: assignmentID})
}

// DeploymentReader is the narrow read-only view of active deployments exposed
// to KeyIssuer. KeyIssuer cannot mutate sharing policy, approve releases, or
// sign AccessPermits.
type DeploymentReader interface {
	ActiveDeployment(particle ParticleID) (ActiveDeployment, bool)
}

// AttestationDocument represents the hardware-signed attestation claims
// presented by an enclave (PCR0, PCR16, nonce, recipient public key, and
// optional raw COSE_Sign1 bytes). Never carries a trusted host-supplied VM ID.
type AttestationDocument struct {
	PCR0            string
	PCR16           string
	Nonce           string
	RecipientPubKey []byte
	RawDocument     []byte
}

// AttestationExpectation captures the measurements, live challenge nonce, and
// enrolled recipient public key fingerprint expected by KeyIssuer.
type AttestationExpectation struct {
	ParticleID         ParticleID
	ExpectedPCR0       string
	ExpectedPCR16      string
	ExpectedNonce      string
	ExpectedPubKeyHash string
}

// AttestationVerifier verifies an enclave attestation document against
// KeyIssuer's expected PCR0, PCR16, nonce, and enrolled recipient key.
type AttestationVerifier interface {
	VerifyAttestation(ctx context.Context, doc AttestationDocument, want AttestationExpectation) error
}

// StrictAttestationVerifier is a deterministic AttestationVerifier checking
// exact PCR0, PCR16, nonce, and recipient public key hash using constant-time
// comparisons. Production deployments can plug in a Nitro COSE_Sign1 verifier
// implementing the same interface.
type StrictAttestationVerifier struct{}

// VerifyAttestation verifies PCR0, PCR16, nonce, and enrolled public key hash.
func (StrictAttestationVerifier) VerifyAttestation(_ context.Context, doc AttestationDocument, want AttestationExpectation) error {
	if doc.PCR0 == "" || subtle.ConstantTimeCompare([]byte(strings.ToLower(doc.PCR0)), []byte(strings.ToLower(want.ExpectedPCR0))) != 1 {
		return fmt.Errorf("%w: PCR0 mismatch", ErrAttestationFailed)
	}
	if doc.PCR16 == "" || subtle.ConstantTimeCompare([]byte(strings.ToLower(doc.PCR16)), []byte(strings.ToLower(want.ExpectedPCR16))) != 1 {
		return fmt.Errorf("%w: PCR16 mismatch", ErrAttestationFailed)
	}
	if doc.Nonce == "" || subtle.ConstantTimeCompare([]byte(doc.Nonce), []byte(want.ExpectedNonce)) != 1 {
		return fmt.Errorf("%w: nonce mismatch", ErrChallengeMismatch)
	}
	if len(doc.RecipientPubKey) == 0 {
		return fmt.Errorf("%w: missing recipient public key", ErrRecipientKeyMismatch)
	}
	gotHash := HashPublicKey(doc.RecipientPubKey)
	if subtle.ConstantTimeCompare([]byte(gotHash), []byte(strings.ToLower(want.ExpectedPubKeyHash))) != 1 {
		return ErrRecipientKeyMismatch
	}
	return nil
}

// KMSWrapRequest carries the issuer's attested decrypt/wrap request to KMS.
type KMSWrapRequest struct {
	KeyARN          string
	ParticleID      ParticleID
	IssuerRoleARN   string
	Attestation     AttestationDocument
	RecipientPubKey []byte
}

// WrappedKeyEnvelope is a DEK encrypted exclusively to the attested enclave's
// recipient public key (CiphertextForRecipient). Plaintext DEKs never leave KMS.
type WrappedKeyEnvelope struct {
	ParticleID             ParticleID
	KeyARN                 string
	RecipientPubKeyHash    string
	CiphertextForRecipient []byte
}

// KMSWrapper abstracts AWS KMS Decrypt-with-Recipient (which independently
// verifies PCR0/PCR16 key policies and wraps the DEK exclusively to
// doc.RecipientPubKey).
type KMSWrapper interface {
	WrapDEKForRecipient(ctx context.Context, req KMSWrapRequest) (WrappedKeyEnvelope, error)
}

// KeyAuthRequest is presented to KeyIssuer.AuthorizeAndWrapKey to request a
// recipient-encrypted DEK envelope for an active Particle assignment.
type KeyAuthRequest struct {
	ParticleID   ParticleID
	AssignmentID AssignmentID
	Approval     SignedReleaseApproval
	Attestation  AttestationDocument
}

type issuerAssignment struct {
	assignmentID  AssignmentID
	active        bool
	spent         bool
	currentNonce  string
	expectedPCR0  string
	expectedPCR16 string
}

// KeyIssuerConfig configures a separated KeyIssuer authority.
type KeyIssuerConfig struct {
	IssuerRoleARN      string
	IssuerSignerKey    ed25519.PrivateKey // optional; generated if nil
	ReleaseApproverPub ed25519.PublicKey
	PolicyPublicKey    ed25519.PublicKey // optional; checked for non-reuse when provided
	Deployments        DeploymentReader
	Enrolled           *EnrolledRecipientRegistry
	Verifier           AttestationVerifier
	KMS                KMSWrapper
}

// KeyIssuer is the dedicated key-release authority holding its own issuerRole
// identity, enrolled recipient registry, attestation verifier, and KMS wrapper.
// It never holds PolicyService's or ReleaseAuthority's signing keys and cannot
// mutate viewer sharing rules or active deployments.
type KeyIssuer struct {
	roleARN            string
	issuerPub          ed25519.PublicKey
	issuerPriv         ed25519.PrivateKey
	releaseApproverPub ed25519.PublicKey
	deployments        DeploymentReader
	enrolled           *EnrolledRecipientRegistry
	verifier           AttestationVerifier
	kms                KMSWrapper

	mu              sync.Mutex
	assignments     map[ParticleID]*issuerAssignment
	seenAssignments map[AssignmentID]struct{}
}

// NewKeyIssuer constructs a KeyIssuer with a distinct cryptographic identity.
func NewKeyIssuer(cfg KeyIssuerConfig) (*KeyIssuer, error) {
	if strings.TrimSpace(cfg.IssuerRoleARN) == "" {
		return nil, fmt.Errorf("%w: empty issuer_role_arn", ErrInvalidArgument)
	}
	if len(cfg.ReleaseApproverPub) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%w: invalid release approver public key", ErrInvalidArgument)
	}
	if cfg.Deployments == nil {
		return nil, fmt.Errorf("%w: deployments reader is required", ErrInvalidArgument)
	}
	if cfg.Enrolled == nil {
		return nil, fmt.Errorf("%w: enrolled recipient registry is required", ErrInvalidArgument)
	}
	if cfg.KMS == nil {
		return nil, fmt.Errorf("%w: KMS wrapper is required", ErrInvalidArgument)
	}
	verifier := cfg.Verifier
	if verifier == nil {
		verifier = StrictAttestationVerifier{}
	}

	var pub ed25519.PublicKey
	var priv ed25519.PrivateKey
	if len(cfg.IssuerSignerKey) > 0 {
		if len(cfg.IssuerSignerKey) != ed25519.PrivateKeySize {
			return nil, fmt.Errorf("%w: invalid issuer signer key", ErrInvalidArgument)
		}
		priv = slices.Clone(cfg.IssuerSignerKey)
		pub = slices.Clone(priv.Public().(ed25519.PublicKey))
	} else {
		var err error
		pub, priv, err = ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, fmt.Errorf("generate issuer key: %w", err)
		}
	}
	if bytes.Equal(pub, cfg.ReleaseApproverPub) {
		return nil, ErrSharedSigningKey
	}
	if len(cfg.PolicyPublicKey) > 0 && bytes.Equal(pub, cfg.PolicyPublicKey) {
		return nil, ErrSharedSigningKey
	}

	return &KeyIssuer{
		roleARN:            cfg.IssuerRoleARN,
		issuerPub:          pub,
		issuerPriv:         priv,
		releaseApproverPub: slices.Clone(cfg.ReleaseApproverPub),
		deployments:        cfg.Deployments,
		enrolled:           cfg.Enrolled,
		verifier:           verifier,
		kms:                cfg.KMS,
		assignments:        make(map[ParticleID]*issuerAssignment),
		seenAssignments:    make(map[AssignmentID]struct{}),
	}, nil
}

// RoleARN returns the IAM role identity bound to this KeyIssuer.
func (k *KeyIssuer) RoleARN() string { return k.roleARN }

// PublicKey returns a copy of KeyIssuer's distinct Ed25519 identity key.
func (k *KeyIssuer) PublicKey() ed25519.PublicKey {
	return slices.Clone(k.issuerPub)
}

// RegisterAssignment activates a fresh unspent assignment with expected PCR0
// and PCR16 measurements.
func (k *KeyIssuer) RegisterAssignment(
	particleID ParticleID,
	assignmentID AssignmentID,
	expectedPCR0, expectedPCR16 string,
) error {
	if strings.TrimSpace(string(particleID)) == "" ||
		strings.TrimSpace(string(assignmentID)) == "" ||
		strings.TrimSpace(expectedPCR0) == "" ||
		strings.TrimSpace(expectedPCR16) == "" {
		return fmt.Errorf("%w: particle_id, assignment_id, expectedPCR0, and expectedPCR16 are required", ErrInvalidArgument)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if _, exists := k.seenAssignments[assignmentID]; exists {
		return fmt.Errorf("%w: assignment %q already registered", ErrAssignmentExists, assignmentID)
	}
	k.seenAssignments[assignmentID] = struct{}{}
	k.assignments[particleID] = &issuerAssignment{
		assignmentID:  assignmentID,
		active:        true,
		spent:         false,
		expectedPCR0:  expectedPCR0,
		expectedPCR16: expectedPCR16,
	}
	return nil
}

// IssueChallenge emits a fresh single-use challenge nonce for an active,
// unspent assignment. Once an assignment has spent its challenge, reissuance is
// permanently forbidden (KeyIsolation.tla: PreventReissueAfterSpend).
func (k *KeyIssuer) IssueChallenge(particleID ParticleID, assignmentID AssignmentID) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()

	assign, ok := k.assignments[particleID]
	if !ok || assign.assignmentID != assignmentID || !assign.active {
		return "", ErrAssignmentInactive
	}
	if assign.spent {
		return "", ErrChallengeAlreadySpent
	}

	nonce, err := randomHex(32)
	if err != nil {
		return "", fmt.Errorf("generate challenge nonce: %w", err)
	}
	assign.currentNonce = nonce
	return nonce, nil
}

// RetireAssignment immediately marks the assignment inactive, stopping all new
// challenge issuances and key authorizations (KeyIsolation.tla: RetireAssignmentB).
func (k *KeyIssuer) RetireAssignment(particleID ParticleID, assignmentID AssignmentID) error {
	k.mu.Lock()
	defer k.mu.Unlock()

	assign, ok := k.assignments[particleID]
	if !ok || assign.assignmentID != assignmentID {
		return ErrAssignmentInactive
	}
	assign.active = false
	return nil
}

// AuthorizeAndWrapKey enforces the full key-release boundary from
// KeyIsolation.tla and DeploymentAccess.tla:
//  1. Verifies SignedReleaseApproval signature against ReleaseAuthority's public
//     key and verifies exact match against the Particle's active deployment
//     (including BundleDigest and KeyARN).
//  2. Atomically checks active assignment, unspent state, fresh challenge nonce,
//     enrolled recipient public key pin (PinEnrolledRecipientKey), and
//     AttestationVerifier (PCR0, PCR16, nonce, public key).
//  3. Marks the assignment spent atomically BEFORE invoking KMSWrapper
//     (authorization linearization point — IssuerChecksAssignment).
//  4. Calls KMSWrapper to wrap the DEK exclusively to the attested recipient
//     public key with independent PCR0/PCR16 enforcement.
func (k *KeyIssuer) AuthorizeAndWrapKey(ctx context.Context, req KeyAuthRequest) (WrappedKeyEnvelope, error) {
	// Step 1: Verify owner-signed release approval & match active deployment.
	if err := req.Approval.Verify(k.releaseApproverPub); err != nil {
		return WrappedKeyEnvelope{}, err
	}
	if req.Approval.Release.ParticleID != req.ParticleID {
		return WrappedKeyEnvelope{}, fmt.Errorf("%w: approval particle mismatch", ErrReleaseNotApproved)
	}
	activeDeploy, ok := k.deployments.ActiveDeployment(req.ParticleID)
	if !ok {
		return WrappedKeyEnvelope{}, ErrParticleNotFound
	}
	if activeDeploy.Release.BundleDigest != req.Approval.Release.BundleDigest {
		return WrappedKeyEnvelope{}, ErrBundleMismatch
	}
	if !activeDeploy.Release.Equal(req.Approval.Release) {
		return WrappedKeyEnvelope{}, ErrReleaseNotApproved
	}

	// Step 2: Atomic assignment, freshness, enrolled key pin, attestation check,
	// and spend linearization under k.mu.
	k.mu.Lock()
	assign, exists := k.assignments[req.ParticleID]
	if !exists || assign.assignmentID != req.AssignmentID || !assign.active {
		k.mu.Unlock()
		return WrappedKeyEnvelope{}, ErrAssignmentInactive
	}
	if assign.spent {
		k.mu.Unlock()
		return WrappedKeyEnvelope{}, ErrChallengeAlreadySpent
	}
	if assign.currentNonce == "" {
		k.mu.Unlock()
		return WrappedKeyEnvelope{}, ErrNoActiveChallenge
	}
	if subtle.ConstantTimeCompare([]byte(req.Attestation.Nonce), []byte(assign.currentNonce)) != 1 {
		k.mu.Unlock()
		return WrappedKeyEnvelope{}, ErrChallengeMismatch
	}

	enrolledHash, enrolledOK := k.enrolled.Lookup(req.ParticleID, req.AssignmentID)
	if !enrolledOK {
		k.mu.Unlock()
		return WrappedKeyEnvelope{}, ErrRecipientNotEnrolled
	}
	if len(req.Attestation.RecipientPubKey) == 0 {
		k.mu.Unlock()
		return WrappedKeyEnvelope{}, ErrRecipientKeyMismatch
	}
	gotHash := HashPublicKey(req.Attestation.RecipientPubKey)
	if subtle.ConstantTimeCompare([]byte(gotHash), []byte(enrolledHash)) != 1 {
		k.mu.Unlock()
		return WrappedKeyEnvelope{}, ErrRecipientKeyMismatch
	}

	want := AttestationExpectation{
		ParticleID:         req.ParticleID,
		ExpectedPCR0:       assign.expectedPCR0,
		ExpectedPCR16:      assign.expectedPCR16,
		ExpectedNonce:      assign.currentNonce,
		ExpectedPubKeyHash: enrolledHash,
	}
	if err := k.verifier.VerifyAttestation(ctx, req.Attestation, want); err != nil {
		k.mu.Unlock()
		return WrappedKeyEnvelope{}, err
	}

	// Step 3: Authorization linearization point — mark spent atomically before
	// leaving the critical section to invoke KMS.
	assign.spent = true
	k.mu.Unlock()

	// Step 4: Invoke KMS to wrap DEK exclusively to the attested recipient key.
	env, err := k.kms.WrapDEKForRecipient(ctx, KMSWrapRequest{
		KeyARN:          req.Approval.Release.KeyARN,
		ParticleID:      req.ParticleID,
		IssuerRoleARN:   k.roleARN,
		Attestation:     req.Attestation,
		RecipientPubKey: slices.Clone(req.Attestation.RecipientPubKey),
	})
	if err != nil {
		return WrappedKeyEnvelope{}, fmt.Errorf("%w: %v", ErrKMSRejected, err)
	}
	if len(env.CiphertextForRecipient) == 0 ||
		subtle.ConstantTimeCompare([]byte(strings.ToLower(env.RecipientPubKeyHash)), []byte(enrolledHash)) != 1 {
		return WrappedKeyEnvelope{}, fmt.Errorf("%w: KMS envelope not bound to enrolled recipient", ErrKMSRejected)
	}
	return env, nil
}
