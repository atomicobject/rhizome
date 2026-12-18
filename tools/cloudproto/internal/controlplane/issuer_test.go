package controlplane

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeKMSWrapper struct {
	mu              sync.Mutex
	allowedIssuer   string
	expectedPCR0    string
	expectedPCR16   map[ParticleID]string
	particleDEKs    map[ParticleID][]byte
	calls           int
	skipPCRCheck    bool
	delayBeforeWrap time.Duration
}

func (f *fakeKMSWrapper) WrapDEKForRecipient(_ context.Context, req KMSWrapRequest) (WrappedKeyEnvelope, error) {
	if f.delayBeforeWrap > 0 {
		time.Sleep(f.delayBeforeWrap)
	}
	f.mu.Lock()
	f.calls++
	allowedIssuer := f.allowedIssuer
	expPCR0 := f.expectedPCR0
	expPCR16 := f.expectedPCR16[req.ParticleID]
	dek := f.particleDEKs[req.ParticleID]
	skip := f.skipPCRCheck
	f.mu.Unlock()

	if allowedIssuer != "" && req.IssuerRoleARN != allowedIssuer {
		return WrappedKeyEnvelope{}, errors.New("AccessDeniedException: non-issuer role")
	}
	if !skip {
		if !strings.EqualFold(req.Attestation.PCR0, expPCR0) {
			return WrappedKeyEnvelope{}, errors.New("AccessDeniedException: KMS PCR0 mismatch")
		}
		if !strings.EqualFold(req.Attestation.PCR16, expPCR16) {
			return WrappedKeyEnvelope{}, errors.New("AccessDeniedException: KMS PCR16 mismatch")
		}
	}
	pubAny, err := x509.ParsePKIXPublicKey(req.RecipientPubKey)
	if err != nil {
		return WrappedKeyEnvelope{}, fmt.Errorf("invalid recipient SPKI: %w", err)
	}
	rsaPub, ok := pubAny.(*rsa.PublicKey)
	if !ok {
		return WrappedKeyEnvelope{}, errors.New("recipient key must be RSA")
	}
	ct, err := rsa.EncryptOAEP(sha256.New(), rand.Reader, rsaPub, dek, nil)
	if err != nil {
		return WrappedKeyEnvelope{}, err
	}
	return WrappedKeyEnvelope{
		ParticleID:             req.ParticleID,
		KeyARN:                 req.KeyARN,
		RecipientPubKeyHash:    HashPublicKey(req.RecipientPubKey),
		CiphertextForRecipient: ct,
	}, nil
}

func (f *fakeKMSWrapper) Calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func mustRSARecipient(t *testing.T) (*rsa.PrivateKey, []byte, string) {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa.GenerateKey: %v", err)
	}
	spki, err := x509.MarshalPKIXPublicKey(&priv.PublicKey)
	if err != nil {
		t.Fatalf("MarshalPKIXPublicKey: %v", err)
	}
	return priv, spki, HashPublicKey(spki)
}

func TestKeyIssuerHappyPathEnrolledPinAndPreventReissue(t *testing.T) {
	clk := newTestClock(time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC))
	owner, policy, _, bindingB := setupTwoParticles(t, clk)

	approvedPCR0 := strings.Repeat("aa", 48)
	pcr16B := strings.Repeat("bb", 48)
	dekB := []byte("particle-B-secret-dek-32-bytes!!")
	issuerRoleARN := "arn:aws:iam::123456789012:role/rhizome-key-issuer"

	kms := &fakeKMSWrapper{
		allowedIssuer: issuerRoleARN,
		expectedPCR0:  approvedPCR0,
		expectedPCR16: map[ParticleID]string{bindingB.ParticleID: pcr16B},
		particleDEKs:  map[ParticleID][]byte{bindingB.ParticleID: dekB},
	}
	enrolled := NewEnrolledRecipientRegistry()
	issuer, err := NewKeyIssuer(KeyIssuerConfig{
		IssuerRoleARN:      issuerRoleARN,
		ReleaseApproverPub: owner.PublicKey(),
		PolicyPublicKey:    policy.PublicKey(),
		Deployments:        policy,
		Enrolled:           enrolled,
		KMS:                kms,
	})
	if err != nil {
		t.Fatalf("NewKeyIssuer: %v", err)
	}

	vmBPriv, vmBPub, vmBHash := mustRSARecipient(t)
	_, roguePub, _ := mustRSARecipient(t)

	if err := enrolled.Enroll(bindingB.ParticleID, "assign-b-1", vmBHash); err != nil {
		t.Fatalf("Enroll vmB: %v", err)
	}
	if err := issuer.RegisterAssignment(bindingB.ParticleID, "assign-b-1", approvedPCR0, pcr16B); err != nil {
		t.Fatalf("RegisterAssignment: %v", err)
	}

	nonce1, err := issuer.IssueChallenge(bindingB.ParticleID, "assign-b-1")
	if err != nil {
		t.Fatalf("IssueChallenge 1: %v", err)
	}
	// Rotating challenge before spend invalidates nonce1.
	nonce2, err := issuer.IssueChallenge(bindingB.ParticleID, "assign-b-1")
	if err != nil || nonce2 == nonce1 {
		t.Fatalf("IssueChallenge rotate: err=%v same=%v", err, nonce2 == nonce1)
	}

	approvalB, ok := policy.ActiveReleaseApproval(bindingB.ParticleID)
	if !ok {
		t.Fatal("missing active release approval for B")
	}

	// Attack 1: Duplicate rogue VM with IDENTICAL ApprovedPCR0 + PCR16 + live nonce2,
	// but un-enrolled pkRogue -> MUST be rejected by PinEnrolledRecipientKey
	// WITHOUT burning vmB's unspent challenge!
	_, err = issuer.AuthorizeAndWrapKey(context.Background(), KeyAuthRequest{
		ParticleID:   bindingB.ParticleID,
		AssignmentID: "assign-b-1",
		Approval:     approvalB,
		Attestation: AttestationDocument{
			PCR0:            approvedPCR0,
			PCR16:           pcr16B,
			Nonce:           nonce2,
			RecipientPubKey: roguePub,
		},
	})
	if !errors.Is(err, ErrRecipientKeyMismatch) {
		t.Fatalf("rogue VM with identical PCR0+PCR16: want ErrRecipientKeyMismatch, got %v", err)
	}
	if kms.Calls() != 0 {
		t.Fatalf("KMS must not be invoked for un-enrolled rogue VM, got %d calls", kms.Calls())
	}

	// Attack 2: Stale nonce1 replay by legitimate vmB -> rejected without burning nonce2.
	_, err = issuer.AuthorizeAndWrapKey(context.Background(), KeyAuthRequest{
		ParticleID:   bindingB.ParticleID,
		AssignmentID: "assign-b-1",
		Approval:     approvalB,
		Attestation: AttestationDocument{
			PCR0:            approvedPCR0,
			PCR16:           pcr16B,
			Nonce:           nonce1,
			RecipientPubKey: vmBPub,
		},
	})
	if !errors.Is(err, ErrChallengeMismatch) {
		t.Fatalf("stale nonce replay: want ErrChallengeMismatch, got %v", err)
	}

	// Attack 3: Trojanized image (RoguePCR0) in B's enrolled slot holding vmBPub -> rejected!
	_, err = issuer.AuthorizeAndWrapKey(context.Background(), KeyAuthRequest{
		ParticleID:   bindingB.ParticleID,
		AssignmentID: "assign-b-1",
		Approval:     approvalB,
		Attestation: AttestationDocument{
			PCR0:            strings.Repeat("ee", 48),
			PCR16:           pcr16B,
			Nonce:           nonce2,
			RecipientPubKey: vmBPub,
		},
	})
	if !errors.Is(err, ErrAttestationFailed) {
		t.Fatalf("trojan PCR0: want ErrAttestationFailed, got %v", err)
	}

	// Legitimate enrolled vmB with live nonce2 -> succeeds and unwraps DEK!
	env, err := issuer.AuthorizeAndWrapKey(context.Background(), KeyAuthRequest{
		ParticleID:   bindingB.ParticleID,
		AssignmentID: "assign-b-1",
		Approval:     approvalB,
		Attestation: AttestationDocument{
			PCR0:            approvedPCR0,
			PCR16:           pcr16B,
			Nonce:           nonce2,
			RecipientPubKey: vmBPub,
		},
	})
	if err != nil {
		t.Fatalf("legitimate AuthorizeAndWrapKey: %v", err)
	}
	if kms.Calls() != 1 {
		t.Fatalf("want 1 KMS call, got %d", kms.Calls())
	}
	unwrapped, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, vmBPriv, env.CiphertextForRecipient, nil)
	if err != nil || !bytes.Equal(unwrapped, dekB) {
		t.Fatalf("vmB unwrap DEK failed: err=%v match=%v", err, bytes.Equal(unwrapped, dekB))
	}

	// PreventReissueAfterSpend: issuing another challenge or replaying attestation MUST fail!
	if _, err := issuer.IssueChallenge(bindingB.ParticleID, "assign-b-1"); !errors.Is(err, ErrChallengeAlreadySpent) {
		t.Fatalf("IssueChallenge after spend: want ErrChallengeAlreadySpent, got %v", err)
	}
	if _, err := issuer.AuthorizeAndWrapKey(context.Background(), KeyAuthRequest{
		ParticleID:   bindingB.ParticleID,
		AssignmentID: "assign-b-1",
		Approval:     approvalB,
		Attestation: AttestationDocument{
			PCR0:            approvedPCR0,
			PCR16:           pcr16B,
			Nonce:           nonce2,
			RecipientPubKey: vmBPub,
		},
	}); !errors.Is(err, ErrChallengeAlreadySpent) {
		t.Fatalf("replay after spend: want ErrChallengeAlreadySpent, got %v", err)
	}
}

func TestKeyIssuerRejectsMismatchedBundleRetireAndConcurrentSpend(t *testing.T) {
	clk := newTestClock(time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC))
	owner, policy, _, bindingB := setupTwoParticles(t, clk)

	approvedPCR0 := strings.Repeat("11", 48)
	pcr16B := strings.Repeat("22", 48)
	issuerRoleARN := "arn:aws:iam::123456789012:role/rhizome-key-issuer"

	kms := &fakeKMSWrapper{
		allowedIssuer:   issuerRoleARN,
		expectedPCR0:    approvedPCR0,
		expectedPCR16:   map[ParticleID]string{bindingB.ParticleID: pcr16B},
		particleDEKs:    map[ParticleID][]byte{bindingB.ParticleID: []byte("dek-b-concurrency-test-32-bytes!")},
		delayBeforeWrap: 5 * time.Millisecond,
	}
	enrolled := NewEnrolledRecipientRegistry()
	issuer, err := NewKeyIssuer(KeyIssuerConfig{
		IssuerRoleARN:      issuerRoleARN,
		ReleaseApproverPub: owner.PublicKey(),
		PolicyPublicKey:    policy.PublicKey(),
		Deployments:        policy,
		Enrolled:           enrolled,
		KMS:                kms,
	})
	if err != nil {
		t.Fatalf("NewKeyIssuer: %v", err)
	}

	_, vmBPub, vmBHash := mustRSARecipient(t)
	if err := enrolled.Enroll(bindingB.ParticleID, "assign-b-1", vmBHash); err != nil {
		t.Fatalf("Enroll: %v", err)
	}
	if err := issuer.RegisterAssignment(bindingB.ParticleID, "assign-b-1", approvedPCR0, pcr16B); err != nil {
		t.Fatalf("RegisterAssignment: %v", err)
	}
	nonce, err := issuer.IssueChallenge(bindingB.ParticleID, "assign-b-1")
	if err != nil {
		t.Fatalf("IssueChallenge: %v", err)
	}

	// Owner-signed approval for a different (not active) bundle digest -> ErrBundleMismatch!
	otherApproval, err := owner.SignRelease(ReleaseTuple{
		ParticleID:    bindingB.ParticleID,
		BundleDigest:  "sha256:bundle-b-v99",
		Capabilities:  []Capability{CapReadDB},
		KeyARN:        bindingB.KeyARN,
		DBBinding:     bindingB.DBBinding,
		BrowserOrigin: bindingB.BrowserOrigin,
	}, clk.Now())
	if err != nil {
		t.Fatalf("SignRelease other: %v", err)
	}
	if _, err := issuer.AuthorizeAndWrapKey(context.Background(), KeyAuthRequest{
		ParticleID:   bindingB.ParticleID,
		AssignmentID: "assign-b-1",
		Approval:     otherApproval,
		Attestation: AttestationDocument{
			PCR0:            approvedPCR0,
			PCR16:           pcr16B,
			Nonce:           nonce,
			RecipientPubKey: vmBPub,
		},
	}); !errors.Is(err, ErrBundleMismatch) {
		t.Fatalf("mismatched bundle digest: want ErrBundleMismatch, got %v", err)
	}

	// Concurrent spend race: 16 goroutines present the exact valid attestation.
	// Strictly ONE must succeed and invoke KMS once!
	approvalB, _ := policy.ActiveReleaseApproval(bindingB.ParticleID)
	var wins atomic.Int32
	var spentErrors atomic.Int32
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, callErr := issuer.AuthorizeAndWrapKey(context.Background(), KeyAuthRequest{
				ParticleID:   bindingB.ParticleID,
				AssignmentID: "assign-b-1",
				Approval:     approvalB,
				Attestation: AttestationDocument{
					PCR0:            approvedPCR0,
					PCR16:           pcr16B,
					Nonce:           nonce,
					RecipientPubKey: vmBPub,
				},
			})
			if callErr == nil {
				wins.Add(1)
			} else if errors.Is(callErr, ErrChallengeAlreadySpent) {
				spentErrors.Add(1)
			} else {
				t.Errorf("unexpected concurrent error: %v", callErr)
			}
		}()
	}
	close(start)
	wg.Wait()

	if wins.Load() != 1 || spentErrors.Load() != 15 || kms.Calls() != 1 {
		t.Fatalf("concurrent spend violated: wins=%d spent=%d kmsCalls=%d", wins.Load(), spentErrors.Load(), kms.Calls())
	}

	// Register a fresh assignment, retire it, and verify both IssueChallenge and
	// AuthorizeAndWrapKey are rejected (RetireAssignment).
	if err := enrolled.Enroll(bindingB.ParticleID, "assign-b-2", vmBHash); err != nil {
		t.Fatalf("Enroll assign-b-2: %v", err)
	}
	if err := issuer.RegisterAssignment(bindingB.ParticleID, "assign-b-2", approvedPCR0, pcr16B); err != nil {
		t.Fatalf("RegisterAssignment assign-b-2: %v", err)
	}
	nonceRetire, err := issuer.IssueChallenge(bindingB.ParticleID, "assign-b-2")
	if err != nil {
		t.Fatalf("IssueChallenge assign-b-2: %v", err)
	}
	if err := issuer.RetireAssignment(bindingB.ParticleID, "assign-b-2"); err != nil {
		t.Fatalf("RetireAssignment: %v", err)
	}
	if _, err := issuer.IssueChallenge(bindingB.ParticleID, "assign-b-2"); !errors.Is(err, ErrAssignmentInactive) {
		t.Fatalf("IssueChallenge after retire: want ErrAssignmentInactive, got %v", err)
	}
	if _, err := issuer.AuthorizeAndWrapKey(context.Background(), KeyAuthRequest{
		ParticleID:   bindingB.ParticleID,
		AssignmentID: "assign-b-2",
		Approval:     approvalB,
		Attestation: AttestationDocument{
			PCR0:            approvedPCR0,
			PCR16:           pcr16B,
			Nonce:           nonceRetire,
			RecipientPubKey: vmBPub,
		},
	}); !errors.Is(err, ErrAssignmentInactive) {
		t.Fatalf("AuthorizeAndWrapKey after retire: want ErrAssignmentInactive, got %v", err)
	}
}

type permissiveVerifier struct{}

func (permissiveVerifier) VerifyAttestation(context.Context, AttestationDocument, AttestationExpectation) error {
	return nil
}

func TestKeyIssuerDefenseInDepthKMSRejectsBadPCR(t *testing.T) {
	clk := newTestClock(time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC))
	owner, policy, _, bindingB := setupTwoParticles(t, clk)

	approvedPCR0 := strings.Repeat("11", 48)
	pcr16B := strings.Repeat("22", 48)
	issuerRoleARN := "arn:aws:iam::123456789012:role/rhizome-key-issuer"

	kms := &fakeKMSWrapper{
		allowedIssuer: issuerRoleARN,
		expectedPCR0:  approvedPCR0,
		expectedPCR16: map[ParticleID]string{bindingB.ParticleID: pcr16B},
		particleDEKs:  map[ParticleID][]byte{bindingB.ParticleID: []byte("dek-b-defense-in-depth-32-bytes!")},
	}
	enrolled := NewEnrolledRecipientRegistry()
	issuer, err := NewKeyIssuer(KeyIssuerConfig{
		IssuerRoleARN:      issuerRoleARN,
		ReleaseApproverPub: owner.PublicKey(),
		Deployments:        policy,
		Enrolled:           enrolled,
		Verifier:           permissiveVerifier{}, // simulate issuer PCR check bypassed
		KMS:                kms,
	})
	if err != nil {
		t.Fatalf("NewKeyIssuer: %v", err)
	}
	_, vmBPub, vmBHash := mustRSARecipient(t)
	_ = enrolled.Enroll(bindingB.ParticleID, "assign-b-1", vmBHash)
	_ = issuer.RegisterAssignment(bindingB.ParticleID, "assign-b-1", approvedPCR0, pcr16B)
	nonce, _ := issuer.IssueChallenge(bindingB.ParticleID, "assign-b-1")
	approvalB, _ := policy.ActiveReleaseApproval(bindingB.ParticleID)

	// Even with a permissive issuer verifier, KMS independently rejects RoguePCR0!
	if _, err := issuer.AuthorizeAndWrapKey(context.Background(), KeyAuthRequest{
		ParticleID:   bindingB.ParticleID,
		AssignmentID: "assign-b-1",
		Approval:     approvalB,
		Attestation: AttestationDocument{
			PCR0:            strings.Repeat("ff", 48),
			PCR16:           pcr16B,
			Nonce:           nonce,
			RecipientPubKey: vmBPub,
		},
	}); !errors.Is(err, ErrKMSRejected) {
		t.Fatalf("KMS independent PCR0 rejection: want ErrKMSRejected, got %v", err)
	}
}

func TestKeyIssuerRejectsDuplicateAssignmentRegistration(t *testing.T) {
	clk := newTestClock(time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC))
	owner, policy, _, bindingB := setupTwoParticles(t, clk)

	approvedPCR0 := strings.Repeat("aa", 48)
	pcr16B := strings.Repeat("bb", 48)
	issuerRoleARN := "arn:aws:iam::123456789012:role/rhizome-key-issuer"

	kms := &fakeKMSWrapper{
		allowedIssuer: issuerRoleARN,
		expectedPCR0:  approvedPCR0,
		expectedPCR16: map[ParticleID]string{bindingB.ParticleID: pcr16B},
		particleDEKs:  map[ParticleID][]byte{bindingB.ParticleID: []byte("dek-b-dup-assign-test-32-bytes!!")},
	}
	enrolled := NewEnrolledRecipientRegistry()
	issuer, err := NewKeyIssuer(KeyIssuerConfig{
		IssuerRoleARN:      issuerRoleARN,
		ReleaseApproverPub: owner.PublicKey(),
		Deployments:        policy,
		Enrolled:           enrolled,
		KMS:                kms,
	})
	if err != nil {
		t.Fatalf("NewKeyIssuer: %v", err)
	}

	_, vmBPub, vmBHash := mustRSARecipient(t)
	if err := enrolled.Enroll(bindingB.ParticleID, "assign-b-1", vmBHash); err != nil {
		t.Fatalf("Enroll: %v", err)
	}
	if err := issuer.RegisterAssignment(bindingB.ParticleID, "assign-b-1", approvedPCR0, pcr16B); err != nil {
		t.Fatalf("RegisterAssignment(assign-b-1): %v", err)
	}
	nonce, err := issuer.IssueChallenge(bindingB.ParticleID, "assign-b-1")
	if err != nil {
		t.Fatalf("IssueChallenge: %v", err)
	}
	approvalB, _ := policy.ActiveReleaseApproval(bindingB.ParticleID)
	if _, err := issuer.AuthorizeAndWrapKey(context.Background(), KeyAuthRequest{
		ParticleID:   bindingB.ParticleID,
		AssignmentID: "assign-b-1",
		Approval:     approvalB,
		Attestation: AttestationDocument{
			PCR0:            approvedPCR0,
			PCR16:           pcr16B,
			Nonce:           nonce,
			RecipientPubKey: vmBPub,
		},
	}); err != nil {
		t.Fatalf("first AuthorizeAndWrapKey: %v", err)
	}
	if kms.Calls() != 1 {
		t.Fatalf("want 1 KMS call, got %d", kms.Calls())
	}

	// Re-registering the spent assignment ID must fail and must NOT clear spent!
	if err := issuer.RegisterAssignment(bindingB.ParticleID, "assign-b-1", approvedPCR0, pcr16B); !errors.Is(err, ErrAssignmentExists) {
		t.Fatalf("re-registering spent assignment: want ErrAssignmentExists, got %v", err)
	}
	if _, err := issuer.IssueChallenge(bindingB.ParticleID, "assign-b-1"); !errors.Is(err, ErrChallengeAlreadySpent) {
		t.Fatalf("IssueChallenge after failed re-register: want ErrChallengeAlreadySpent, got %v", err)
	}
	if _, err := issuer.AuthorizeAndWrapKey(context.Background(), KeyAuthRequest{
		ParticleID:   bindingB.ParticleID,
		AssignmentID: "assign-b-1",
		Approval:     approvalB,
		Attestation: AttestationDocument{
			PCR0:            approvedPCR0,
			PCR16:           pcr16B,
			Nonce:           nonce,
			RecipientPubKey: vmBPub,
		},
	}); !errors.Is(err, ErrChallengeAlreadySpent) {
		t.Fatalf("second key release after failed re-register: want ErrChallengeAlreadySpent, got %v", err)
	}
	if kms.Calls() != 1 {
		t.Fatalf("KMS must not be invoked a second time, got %d calls", kms.Calls())
	}

	// Registering a brand-new assignment ID still works, and the old ID remains permanently rejected.
	if err := issuer.RegisterAssignment(bindingB.ParticleID, "assign-b-2", approvedPCR0, pcr16B); err != nil {
		t.Fatalf("RegisterAssignment(assign-b-2): %v", err)
	}
	if err := issuer.RegisterAssignment(bindingB.ParticleID, "assign-b-1", approvedPCR0, pcr16B); !errors.Is(err, ErrAssignmentExists) {
		t.Fatalf("re-registering old assignment after advance: want ErrAssignmentExists, got %v", err)
	}
}
