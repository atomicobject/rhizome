package conformance_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/controlplane"
)

// TestConformance_KeyIsolation_CrossAppAndDuplicateVMBlocked maps KeyIsolation.tla
// onto the real controlplane authorities (PolicyService, ReleaseAuthority,
// KeyIssuer, EnrolledRecipientRegistry, StrictAttestationVerifier) and per-Particle
// KMS key policies for Particles A and B sharing a hostile host.
func TestConformance_KeyIsolation_CrossAppAndDuplicateVMBlocked(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clk := newFakeClock(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))

	releaseAuth, err := controlplane.NewReleaseAuthority("owner-platform")
	if err != nil {
		t.Fatalf("NewReleaseAuthority: %v", err)
	}
	policy, err := controlplane.NewPolicyService(releaseAuth.PublicKey(), controlplane.WithClock(clk.Now))
	if err != nil {
		t.Fatalf("NewPolicyService: %v", err)
	}

	bindingA := controlplane.ParticleBinding{
		ParticleID:    "particle-a",
		KeyARN:        "arn:aws:kms:us-east-1:111111111111:key/particle-a",
		DBBinding:     "s3://particles-state/particle-a",
		BrowserOrigin: "https://particle-a.particles.example",
	}
	bindingB := controlplane.ParticleBinding{
		ParticleID:    "particle-b",
		KeyARN:        "arn:aws:kms:us-east-1:111111111111:key/particle-b",
		DBBinding:     "s3://particles-state/particle-b",
		BrowserOrigin: "https://particle-b.particles.example",
	}

	releaseA := controlplane.ReleaseTuple{
		ParticleID:    bindingA.ParticleID,
		BundleDigest:  "sha256:bundle-a-v1",
		Capabilities:  []controlplane.Capability{controlplane.CapReadDB},
		KeyARN:        bindingA.KeyARN,
		DBBinding:     bindingA.DBBinding,
		BrowserOrigin: bindingA.BrowserOrigin,
	}
	releaseB := controlplane.ReleaseTuple{
		ParticleID:    bindingB.ParticleID,
		BundleDigest:  "sha256:bundle-b-v1",
		Capabilities:  []controlplane.Capability{controlplane.CapReadDB},
		KeyARN:        bindingB.KeyARN,
		DBBinding:     bindingB.DBBinding,
		BrowserOrigin: bindingB.BrowserOrigin,
	}

	approvalA, err := releaseAuth.SignRelease(releaseA, clk.Now())
	if err != nil {
		t.Fatalf("SignRelease(A): %v", err)
	}
	approvalB, err := releaseAuth.SignRelease(releaseB, clk.Now())
	if err != nil {
		t.Fatalf("SignRelease(B): %v", err)
	}

	if err := policy.RegisterParticle(bindingA, approvalA, []controlplane.Capability{controlplane.CapReadDB}, []controlplane.ViewerID{"u1"}, "assign-a-1"); err != nil {
		t.Fatalf("RegisterParticle(A): %v", err)
	}
	if err := policy.RegisterParticle(bindingB, approvalB, []controlplane.Capability{controlplane.CapReadDB}, []controlplane.ViewerID{"u2"}, "assign-b-1"); err != nil {
		t.Fatalf("RegisterParticle(B): %v", err)
	}

	const (
		issuerRoleARN = "arn:aws:iam::111111111111:role/rhizome-key-issuer"
		approvedPCR0  = "pcr0:approved-launcher-image-v1"
		roguePCR0     = "pcr0:unapproved-host-image-v99"
		pcr16A        = "pcr16:particle-a-assign-a-1"
		pcr16B        = "pcr16:particle-b-assign-b-1"
	)

	var dekA, dekB [32]byte
	_, _ = rand.Read(dekA[:])
	_, _ = rand.Read(dekB[:])

	kms := newSimulatedKMS()
	kms.PutPolicy(bindingA.KeyARN, kmsKeyPolicy{
		ParticleID:    bindingA.ParticleID,
		IssuerRoleARN: issuerRoleARN,
		ExpectedPCR0:  approvedPCR0,
		ExpectedPCR16: pcr16A,
		DEK:           dekA,
	})
	kms.PutPolicy(bindingB.KeyARN, kmsKeyPolicy{
		ParticleID:    bindingB.ParticleID,
		IssuerRoleARN: issuerRoleARN,
		ExpectedPCR0:  approvedPCR0,
		ExpectedPCR16: pcr16B,
		DEK:           dekB,
	})

	enrolled := controlplane.NewEnrolledRecipientRegistry()
	issuer, err := controlplane.NewKeyIssuer(controlplane.KeyIssuerConfig{
		IssuerRoleARN:      issuerRoleARN,
		ReleaseApproverPub: releaseAuth.PublicKey(),
		PolicyPublicKey:    policy.PublicKey(),
		Deployments:        policy,
		Enrolled:           enrolled,
		Verifier:           controlplane.StrictAttestationVerifier{},
		KMS:                kms,
	})
	if err != nil {
		t.Fatalf("NewKeyIssuer: %v", err)
	}

	// Generate distinct enclave recipient keys for:
	//  - vmA (compromised Particle A enclave on shared host)
	//  - vmB (legitimate enrolled Particle B enclave)
	//  - vmBDup (host-spawned duplicate rogue VM running identical approved PCR0 + PCR16 for B)
	vmAPriv, vmAPub, vmAHash := generateEnclaveRecipientKey(t)
	vmBPriv, vmBPub, vmBHash := generateEnclaveRecipientKey(t)
	_, vmBDupPub, vmBDupHash := generateEnclaveRecipientKey(t)

	if err := enrolled.Enroll(bindingA.ParticleID, "assign-a-1", vmAHash); err != nil {
		t.Fatalf("Enroll(A): %v", err)
	}
	if err := enrolled.Enroll(bindingB.ParticleID, "assign-b-1", vmBHash); err != nil {
		t.Fatalf("Enroll(B): %v", err)
	}
	// Duplicate host attempt to overwrite B's enrolled pin must fail (AtMostOneRecipientForB).
	if err := enrolled.Enroll(bindingB.ParticleID, "assign-b-1", vmBDupHash); !errors.Is(err, controlplane.ErrRecipientKeyMismatch) {
		t.Fatalf("overwriting enrolled recipient pin: got %v, want ErrRecipientKeyMismatch", err)
	}

	if err := issuer.RegisterAssignment(bindingA.ParticleID, "assign-a-1", approvedPCR0, pcr16A); err != nil {
		t.Fatalf("RegisterAssignment(A): %v", err)
	}
	if err := issuer.RegisterAssignment(bindingB.ParticleID, "assign-b-1", approvedPCR0, pcr16B); err != nil {
		t.Fatalf("RegisterAssignment(B): %v", err)
	}

	nonceB, err := issuer.IssueChallenge(bindingB.ParticleID, "assign-b-1")
	if err != nil {
		t.Fatalf("IssueChallenge(B): %v", err)
	}

	// 1. Duplicate rogue VM running IDENTICAL approved PCR0 + PCR16 for B is REJECTED
	//    via EnrolledRecipientRegistry pin (NoReleaseToUnauthorizedRecipient, AtMostOneRecipientForB).
	callsBefore := kms.CallCount()
	_, err = issuer.AuthorizeAndWrapKey(ctx, controlplane.KeyAuthRequest{
		ParticleID:   bindingB.ParticleID,
		AssignmentID: "assign-b-1",
		Approval:     approvalB,
		Attestation: controlplane.AttestationDocument{
			PCR0:            approvedPCR0,
			PCR16:           pcr16B,
			Nonce:           nonceB,
			RecipientPubKey: vmBDupPub,
		},
	})
	if !errors.Is(err, controlplane.ErrRecipientKeyMismatch) {
		t.Fatalf("duplicate rogue VM with identical PCR0+PCR16: got %v, want ErrRecipientKeyMismatch", err)
	}
	if kms.CallCount() != callsBefore {
		t.Fatalf("duplicate rogue VM reached KMS: callsBefore=%d after=%d", callsBefore, kms.CallCount())
	}

	// 2. Compromised VM A trying to claim B's key or swap PCR0/PCR16 is rejected
	//    (NoCrossAppKeyLeak, OnlyMeasuredCleanVMHoldsBKey).
	t.Run("cross_app_and_measurement_swaps_rejected", func(t *testing.T) {
		// 2a. VM A presents its own recipient key for B's assignment.
		_, err := issuer.AuthorizeAndWrapKey(ctx, controlplane.KeyAuthRequest{
			ParticleID:   bindingB.ParticleID,
			AssignmentID: "assign-b-1",
			Approval:     approvalB,
			Attestation: controlplane.AttestationDocument{
				PCR0:            approvedPCR0,
				PCR16:           pcr16B,
				Nonce:           nonceB,
				RecipientPubKey: vmAPub,
			},
		})
		if !errors.Is(err, controlplane.ErrRecipientKeyMismatch) {
			t.Fatalf("VM A claiming B's key: got %v, want ErrRecipientKeyMismatch", err)
		}

		// 2b. Host swaps PCR0 (unapproved image) even with enrolled VM B key.
		_, err = issuer.AuthorizeAndWrapKey(ctx, controlplane.KeyAuthRequest{
			ParticleID:   bindingB.ParticleID,
			AssignmentID: "assign-b-1",
			Approval:     approvalB,
			Attestation: controlplane.AttestationDocument{
				PCR0:            roguePCR0,
				PCR16:           pcr16B,
				Nonce:           nonceB,
				RecipientPubKey: vmBPub,
			},
		})
		if !errors.Is(err, controlplane.ErrAttestationFailed) {
			t.Fatalf("rogue PCR0: got %v, want ErrAttestationFailed", err)
		}

		// 2c. Host presents A's PCR16 while requesting B's key.
		_, err = issuer.AuthorizeAndWrapKey(ctx, controlplane.KeyAuthRequest{
			ParticleID:   bindingB.ParticleID,
			AssignmentID: "assign-b-1",
			Approval:     approvalB,
			Attestation: controlplane.AttestationDocument{
				PCR0:            approvedPCR0,
				PCR16:           pcr16A,
				Nonce:           nonceB,
				RecipientPubKey: vmBPub,
			},
		})
		if !errors.Is(err, controlplane.ErrAttestationFailed) {
			t.Fatalf("cross-app PCR16 swap: got %v, want ErrAttestationFailed", err)
		}

		// 2d. Approval for Particle A presented for Particle B is rejected.
		_, err = issuer.AuthorizeAndWrapKey(ctx, controlplane.KeyAuthRequest{
			ParticleID:   bindingB.ParticleID,
			AssignmentID: "assign-b-1",
			Approval:     approvalA,
			Attestation: controlplane.AttestationDocument{
				PCR0:            approvedPCR0,
				PCR16:           pcr16B,
				Nonce:           nonceB,
				RecipientPubKey: vmBPub,
			},
		})
		if !errors.Is(err, controlplane.ErrReleaseNotApproved) {
			t.Fatalf("cross-app approval swap: got %v, want ErrReleaseNotApproved", err)
		}

		// 2e. Defense-in-depth KMS-only check (KeyIsolation.tla KMS-only PCR16 control):
		//     Even if KMS were contacted directly with A's PCR16 for B's KeyARN, KMS rejects it.
		if _, err := kms.WrapDEKForRecipient(ctx, controlplane.KMSWrapRequest{
			KeyARN:        bindingB.KeyARN,
			ParticleID:    bindingB.ParticleID,
			IssuerRoleARN: issuerRoleARN,
			Attestation: controlplane.AttestationDocument{
				PCR0:            approvedPCR0,
				PCR16:           pcr16A,
				Nonce:           nonceB,
				RecipientPubKey: vmBPub,
			},
			RecipientPubKey: vmBPub,
		}); err == nil {
			t.Fatal("KMS must independently reject mismatched PCR16 for Particle B key")
		}
	})

	// 3. Tampered bundle digest mismatching approved release is rejected before key release.
	t.Run("tampered_bundle_digest_rejected", func(t *testing.T) {
		tamperedApproval := approvalB
		tamperedApproval.Release.BundleDigest = "sha256:tampered-bundle-b"
		if _, err := issuer.AuthorizeAndWrapKey(ctx, controlplane.KeyAuthRequest{
			ParticleID:   bindingB.ParticleID,
			AssignmentID: "assign-b-1",
			Approval:     tamperedApproval,
			Attestation: controlplane.AttestationDocument{
				PCR0:            approvedPCR0,
				PCR16:           pcr16B,
				Nonce:           nonceB,
				RecipientPubKey: vmBPub,
			},
		}); !errors.Is(err, controlplane.ErrInvalidApprovalSignature) {
			t.Fatalf("unsigned tampered bundle digest: got %v, want ErrInvalidApprovalSignature", err)
		}

		// Even a legitimately signed approval for a DIFFERENT (non-active) bundle is rejected with ErrBundleMismatch.
		otherReleaseB := releaseB
		otherReleaseB.BundleDigest = "sha256:bundle-b-v2-not-active"
		otherApprovalB, err := releaseAuth.SignRelease(otherReleaseB, clk.Now())
		if err != nil {
			t.Fatalf("SignRelease(other B): %v", err)
		}
		if _, err := issuer.AuthorizeAndWrapKey(ctx, controlplane.KeyAuthRequest{
			ParticleID:   bindingB.ParticleID,
			AssignmentID: "assign-b-1",
			Approval:     otherApprovalB,
			Attestation: controlplane.AttestationDocument{
				PCR0:            approvedPCR0,
				PCR16:           pcr16B,
				Nonce:           nonceB,
				RecipientPubKey: vmBPub,
			},
		}); !errors.Is(err, controlplane.ErrBundleMismatch) {
			t.Fatalf("signed non-active bundle digest: got %v, want ErrBundleMismatch", err)
		}
	})

	// 4. Legitimate enrolled VM B with approved PCR0 + PCR16 + fresh nonce + approved release receives wrapped DEK.
	envB, err := issuer.AuthorizeAndWrapKey(ctx, controlplane.KeyAuthRequest{
		ParticleID:   bindingB.ParticleID,
		AssignmentID: "assign-b-1",
		Approval:     approvalB,
		Attestation: controlplane.AttestationDocument{
			PCR0:            approvedPCR0,
			PCR16:           pcr16B,
			Nonce:           nonceB,
			RecipientPubKey: vmBPub,
		},
	})
	if err != nil {
		t.Fatalf("legitimate AuthorizeAndWrapKey(B) failed: %v", err)
	}
	if envB.RecipientPubKeyHash != vmBHash || envB.KeyARN != bindingB.KeyARN {
		t.Fatalf("unexpected wrapped envelope metadata: %+v", envB)
	}
	unwrappedB, err := unwrapKMSDEK(vmBPriv, envB.CiphertextForRecipient)
	if err != nil || !bytes.Equal(unwrappedB[:], dekB[:]) {
		t.Fatalf("VM B failed to unwrap exact DEK for Particle B: err=%v", err)
	}
	// Compromised VM A cannot decrypt VM B's recipient-bound envelope.
	if _, err := unwrapKMSDEK(vmAPriv, envB.CiphertextForRecipient); err == nil {
		t.Fatal("VM A must not be able to decrypt envelope wrapped to VM B")
	}

	// 5. Reissuing challenge after spend, replaying spend, or using a retired assignment
	//    is rejected (NoStaleRelease / PreventReissueAfterSpend).
	if _, err := issuer.IssueChallenge(bindingB.ParticleID, "assign-b-1"); !errors.Is(err, controlplane.ErrChallengeAlreadySpent) {
		t.Fatalf("reissue challenge after spend: got %v, want ErrChallengeAlreadySpent", err)
	}
	if _, err := issuer.AuthorizeAndWrapKey(ctx, controlplane.KeyAuthRequest{
		ParticleID:   bindingB.ParticleID,
		AssignmentID: "assign-b-1",
		Approval:     approvalB,
		Attestation: controlplane.AttestationDocument{
			PCR0:            approvedPCR0,
			PCR16:           pcr16B,
			Nonce:           nonceB,
			RecipientPubKey: vmBPub,
		},
	}); !errors.Is(err, controlplane.ErrChallengeAlreadySpent) {
		t.Fatalf("second AuthorizeAndWrapKey after spend: got %v, want ErrChallengeAlreadySpent", err)
	}

	// Retiring Particle A's unspent assignment permanently blocks challenge & key release.
	nonceA, err := issuer.IssueChallenge(bindingA.ParticleID, "assign-a-1")
	if err != nil {
		t.Fatalf("IssueChallenge(A): %v", err)
	}
	if err := issuer.RetireAssignment(bindingA.ParticleID, "assign-a-1"); err != nil {
		t.Fatalf("RetireAssignment(A): %v", err)
	}
	if _, err := issuer.IssueChallenge(bindingA.ParticleID, "assign-a-1"); !errors.Is(err, controlplane.ErrAssignmentInactive) {
		t.Fatalf("IssueChallenge on retired assignment: got %v, want ErrAssignmentInactive", err)
	}
	if _, err := issuer.AuthorizeAndWrapKey(ctx, controlplane.KeyAuthRequest{
		ParticleID:   bindingA.ParticleID,
		AssignmentID: "assign-a-1",
		Approval:     approvalA,
		Attestation: controlplane.AttestationDocument{
			PCR0:            approvedPCR0,
			PCR16:           pcr16A,
			Nonce:           nonceA,
			RecipientPubKey: vmAPub,
		},
	}); !errors.Is(err, controlplane.ErrAssignmentInactive) {
		t.Fatalf("AuthorizeAndWrapKey on retired assignment: got %v, want ErrAssignmentInactive", err)
	}
}
