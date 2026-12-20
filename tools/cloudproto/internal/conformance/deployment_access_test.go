package conformance_test

import (
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/controlplane"
)

// TestConformance_DeploymentAccess_SeparatedApprovalBindingsAndLiveCapabilities
// maps DeploymentAccess.tla onto PublisherService, ReleaseAuthority,
// PolicyService, Router, and KeyIssuer.
func TestConformance_DeploymentAccess_SeparatedApprovalBindingsAndLiveCapabilities(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clk := newFakeClock(time.Date(2026, 6, 2, 10, 0, 0, 0, time.UTC))

	releaseAuth, err := controlplane.NewReleaseAuthority("owner-alice")
	if err != nil {
		t.Fatalf("NewReleaseAuthority: %v", err)
	}
	rogueAuth, err := controlplane.NewReleaseAuthority("rogue-ci")
	if err != nil {
		t.Fatalf("NewReleaseAuthority(rogue): %v", err)
	}
	policy, err := controlplane.NewPolicyService(releaseAuth.PublicKey(), controlplane.WithClock(clk.Now))
	if err != nil {
		t.Fatalf("NewPolicyService: %v", err)
	}
	publisher, err := controlplane.NewPublisherService(policy, controlplane.WithPublisherClock(clk.Now))
	if err != nil {
		t.Fatalf("NewPublisherService: %v", err)
	}

	bindingA := controlplane.ParticleBinding{
		ParticleID:    "particle-a",
		KeyARN:        "arn:aws:kms:us-east-1:222222222222:key/a",
		DBBinding:     "s3://state-bucket/particle-a",
		BrowserOrigin: "https://a.particles.example",
	}
	bindingB := controlplane.ParticleBinding{
		ParticleID:    "particle-b",
		KeyARN:        "arn:aws:kms:us-east-1:222222222222:key/b",
		DBBinding:     "s3://state-bucket/particle-b",
		BrowserOrigin: "https://b.particles.example",
	}

	bundleA1, err := publisher.PrepareBundle([]byte("particle-a-bundle-v1"))
	if err != nil {
		t.Fatalf("PrepareBundle(a1): %v", err)
	}
	bundleB1, err := publisher.PrepareBundle([]byte("particle-b-bundle-v1"))
	if err != nil {
		t.Fatalf("PrepareBundle(b1): %v", err)
	}

	relA1 := controlplane.ReleaseTuple{
		ParticleID:    bindingA.ParticleID,
		BundleDigest:  bundleA1.Digest,
		Capabilities:  []controlplane.Capability{controlplane.CapReadDB},
		KeyARN:        bindingA.KeyARN,
		DBBinding:     bindingA.DBBinding,
		BrowserOrigin: bindingA.BrowserOrigin,
	}
	relB1 := controlplane.ReleaseTuple{
		ParticleID:    bindingB.ParticleID,
		BundleDigest:  bundleB1.Digest,
		Capabilities:  []controlplane.Capability{controlplane.CapReadDB},
		KeyARN:        bindingB.KeyARN,
		DBBinding:     bindingB.DBBinding,
		BrowserOrigin: bindingB.BrowserOrigin,
	}
	approvalA1, err := releaseAuth.SignRelease(relA1, clk.Now())
	if err != nil {
		t.Fatalf("SignRelease(a1): %v", err)
	}
	approvalB1, err := releaseAuth.SignRelease(relB1, clk.Now())
	if err != nil {
		t.Fatalf("SignRelease(b1): %v", err)
	}

	if err := policy.RegisterParticle(bindingA, approvalA1, []controlplane.Capability{controlplane.CapReadDB}, []controlplane.ViewerID{"u1"}, "assign-a-1"); err != nil {
		t.Fatalf("RegisterParticle(A): %v", err)
	}
	if err := policy.RegisterParticle(bindingB, approvalB1, []controlplane.Capability{controlplane.CapReadDB}, []controlplane.ViewerID{"u2"}, "assign-b-1"); err != nil {
		t.Fatalf("RegisterParticle(B): %v", err)
	}

	// 1. DistinctOriginsAcrossParticles & ImmutableParticleBindings on registration.
	dupOriginBinding := controlplane.ParticleBinding{
		ParticleID:    "particle-c",
		KeyARN:        "arn:aws:kms:us-east-1:222222222222:key/c",
		DBBinding:     "s3://state-bucket/particle-c",
		BrowserOrigin: bindingB.BrowserOrigin, // collides with B!
	}
	dupOriginApproval, err := releaseAuth.SignRelease(controlplane.ReleaseTuple{
		ParticleID:    dupOriginBinding.ParticleID,
		BundleDigest:  "sha256:bundle-c-v1",
		Capabilities:  []controlplane.Capability{controlplane.CapReadDB},
		KeyARN:        dupOriginBinding.KeyARN,
		DBBinding:     dupOriginBinding.DBBinding,
		BrowserOrigin: dupOriginBinding.BrowserOrigin,
	}, clk.Now())
	if err != nil {
		t.Fatalf("SignRelease(dupOrigin): %v", err)
	}
	if err := policy.RegisterParticle(dupOriginBinding, dupOriginApproval, []controlplane.Capability{controlplane.CapReadDB}, nil, "assign-c-1"); !errors.Is(err, controlplane.ErrDuplicateOrigin) {
		t.Fatalf("duplicate browser origin across particles: got %v, want ErrDuplicateOrigin", err)
	}

	// 2. Deploying an unapproved bundle or capability expansion fails
	//    (ExactReleaseApprovalRequired, NoSilentCapabilityExpansion).
	snapA, err := publisher.PrepareEncryptedSnapshot(bindingA.ParticleID, []byte("opaque-encrypted-sqlite-snapshot"))
	if err != nil {
		t.Fatalf("PrepareEncryptedSnapshot: %v", err)
	}
	bundleA2, err := publisher.PrepareBundle([]byte("particle-a-bundle-v2-unapproved"))
	if err != nil {
		t.Fatalf("PrepareBundle(a2): %v", err)
	}
	if _, err := publisher.SubmitProposal(bindingA.ParticleID, bundleA2, snapA, []controlplane.Capability{controlplane.CapReadDB}); err != nil {
		t.Fatalf("SubmitProposal(unapproved): %v", err)
	}
	if _, err := policy.ActivateDeployment(bindingA.ParticleID); !errors.Is(err, controlplane.ErrReleaseNotApproved) {
		t.Fatalf("activate unapproved bundle: got %v, want ErrReleaseNotApproved", err)
	}

	// Rogue-signed approval must fail ApproveRelease with ErrInvalidApprovalSignature.
	relA2Expanded := controlplane.ReleaseTuple{
		ParticleID:    bindingA.ParticleID,
		BundleDigest:  bundleA2.Digest,
		Capabilities:  []controlplane.Capability{controlplane.CapReadDB, controlplane.CapSummarizeAPI},
		KeyARN:        bindingA.KeyARN,
		DBBinding:     bindingA.DBBinding,
		BrowserOrigin: bindingA.BrowserOrigin,
	}
	rogueApproval, err := rogueAuth.SignRelease(relA2Expanded, clk.Now())
	if err != nil {
		t.Fatalf("rogue SignRelease: %v", err)
	}
	if err := policy.ApproveRelease(rogueApproval); !errors.Is(err, controlplane.ErrInvalidApprovalSignature) {
		t.Fatalf("rogue-signed release approval: got %v, want ErrInvalidApprovalSignature", err)
	}

	// Owner-signed release requesting unapproved CapSummarizeAPI fails capability check.
	ownerExpandedApproval, err := releaseAuth.SignRelease(relA2Expanded, clk.Now())
	if err != nil {
		t.Fatalf("SignRelease(expanded): %v", err)
	}
	if err := policy.ApproveRelease(ownerExpandedApproval); !errors.Is(err, controlplane.ErrCapabilityNotApproved) {
		t.Fatalf("approve release with unapproved capability: got %v, want ErrCapabilityNotApproved", err)
	}

	// Staged proposal trying silent capability expansion against a release signed only for CapReadDB fails.
	relA2ReadOnly := relA2Expanded
	relA2ReadOnly.Capabilities = []controlplane.Capability{controlplane.CapReadDB}
	approvalA2ReadOnly, err := releaseAuth.SignRelease(relA2ReadOnly, clk.Now())
	if err != nil {
		t.Fatalf("SignRelease(a2 read-only): %v", err)
	}
	if err := policy.ApproveRelease(approvalA2ReadOnly); err != nil {
		t.Fatalf("ApproveRelease(a2 read-only): %v", err)
	}
	if _, err := publisher.SubmitProposal(bindingA.ParticleID, bundleA2, snapA, []controlplane.Capability{controlplane.CapReadDB, controlplane.CapSummarizeAPI}); err != nil {
		t.Fatalf("SubmitProposal(cap expansion): %v", err)
	}
	if _, err := policy.ActivateDeployment(bindingA.ParticleID); !errors.Is(err, controlplane.ErrReleaseNotApproved) {
		t.Fatalf("silent capability expansion at activation: got %v, want ErrReleaseNotApproved", err)
	}

	// 3. Submitting/activating a deployment CANNOT add viewers or clobber independent
	//    owner viewer grants/revocations (NoSilentViewerExpansion, EffectiveViewersMatchPolicy).
	if err := policy.SubmitDeployment(controlplane.DeploymentProposal{
		ParticleID:       bindingA.ParticleID,
		BundleDigest:     bundleA2.Digest,
		Capabilities:     []controlplane.Capability{controlplane.CapReadDB},
		KeyARN:           bindingA.KeyARN,
		DBBinding:        bindingA.DBBinding,
		BrowserOrigin:    bindingA.BrowserOrigin,
		SetsViewers:      true,
		RequestedViewers: []controlplane.ViewerID{"u1", "intruder"},
	}); err != nil {
		t.Fatalf("SubmitDeployment(sets viewers): %v", err)
	}
	if _, err := policy.ActivateDeployment(bindingA.ParticleID); !errors.Is(err, controlplane.ErrDeploymentCannotModifySharing) {
		t.Fatalf("deployment attempting to modify viewers: got %v, want ErrDeploymentCannotModifySharing", err)
	}
	if got := policy.EffectiveViewers(bindingA.ParticleID); !slices.Equal(got, []controlplane.ViewerID{"u1"}) {
		t.Fatalf("viewers mutated after rejected deploy: got %v, want [u1]", got)
	}

	// Independent owner sharing changes while a valid deployment is staged MUST persist across activation.
	if _, err := publisher.SubmitProposal(bindingA.ParticleID, bundleA2, snapA, []controlplane.Capability{controlplane.CapReadDB}); err != nil {
		t.Fatalf("SubmitProposal(valid a2): %v", err)
	}
	if err := policy.GrantViewer(bindingA.ParticleID, "u2"); err != nil {
		t.Fatalf("GrantViewer(u2): %v", err)
	}
	if err := policy.RevokeViewer(bindingA.ParticleID, "u1"); err != nil {
		t.Fatalf("RevokeViewer(u1): %v", err)
	}
	activeA2, err := policy.ActivateDeployment(bindingA.ParticleID)
	if err != nil {
		t.Fatalf("ActivateDeployment(a2): %v", err)
	}
	if activeA2.Version != 2 || activeA2.Release.BundleDigest != bundleA2.Digest {
		t.Fatalf("unexpected active deployment: %+v", activeA2)
	}
	if got := policy.EffectiveViewers(bindingA.ParticleID); !slices.Equal(got, []controlplane.ViewerID{"u2"}) {
		t.Fatalf("owner viewer changes clobbered by activation: got %v, want [u2]", got)
	}

	// Verify Router respects live viewer policy after deployment: u1 denied, u2 allowed.
	router, err := controlplane.NewRouter(
		policy.PublicKey(),
		policy,
		forwarderFunc(func(_ context.Context, assign controlplane.Assignment, req controlplane.EncryptedEnvelope) (controlplane.EncryptedReply, error) {
			return controlplane.EncryptedReply{
				ParticleID:   assign.ParticleID,
				AssignmentID: assign.AssignmentID,
				Generation:   assign.Generation,
				Ciphertext:   []byte("opaque-reply"),
			}, nil
		}),
		controlplane.RouterLimits{},
		controlplane.WithRouterClock(clk.Now),
	)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}
	if _, err := policy.IssuePermit(ctx, controlplane.PermitRequest{
		Viewer: "u1", ParticleID: bindingA.ParticleID, SessionID: "s1", Operation: "read", RequestDigest: "d1", Seq: 1,
	}); !errors.Is(err, controlplane.ErrUnauthorized) {
		t.Fatalf("revoked viewer u1 after deploy: got %v, want ErrUnauthorized", err)
	}
	permitU2, err := policy.IssuePermit(ctx, controlplane.PermitRequest{
		Viewer: "u2", ParticleID: bindingA.ParticleID, SessionID: "s2", Operation: "read", RequestDigest: "d2", Seq: 1,
	})
	if err != nil {
		t.Fatalf("IssuePermit(u2): %v", err)
	}
	if _, err := router.Route(ctx, controlplane.EncryptedEnvelope{Permit: permitU2, Ciphertext: []byte("opaque-req")}); err != nil {
		t.Fatalf("Route(u2): %v", err)
	}

	// 4. Revoking a capability blocks BOTH live runtime capability checks AND
	//    re-activating a previously signed release that requires it
	//    (CapabilityUseRequiresLiveApproval).
	if err := policy.GrantCapability(bindingA.ParticleID, controlplane.CapSummarizeAPI); err != nil {
		t.Fatalf("GrantCapability(summarize): %v", err)
	}
	if err := policy.ApproveRelease(ownerExpandedApproval); err != nil {
		t.Fatalf("ApproveRelease(expanded after grant): %v", err)
	}
	if _, err := publisher.SubmitProposal(bindingA.ParticleID, bundleA2, snapA, []controlplane.Capability{controlplane.CapReadDB, controlplane.CapSummarizeAPI}); err != nil {
		t.Fatalf("SubmitProposal(expanded): %v", err)
	}
	if _, err := policy.ActivateDeployment(bindingA.ParticleID); err != nil {
		t.Fatalf("ActivateDeployment(expanded): %v", err)
	}
	if err := policy.CheckRuntimeCapability(bindingA.ParticleID, controlplane.CapSummarizeAPI); err != nil {
		t.Fatalf("CheckRuntimeCapability before revoke: %v", err)
	}
	if err := policy.RevokeCapability(bindingA.ParticleID, controlplane.CapSummarizeAPI); err != nil {
		t.Fatalf("RevokeCapability: %v", err)
	}
	// Live running VM check MUST fail immediately after capability revocation.
	if err := policy.CheckRuntimeCapability(bindingA.ParticleID, controlplane.CapSummarizeAPI); !errors.Is(err, controlplane.ErrCapabilityNotApproved) {
		t.Fatalf("live runtime capability after revoke: got %v, want ErrCapabilityNotApproved", err)
	}
	// Re-activating the previously signed release requiring CapSummarizeAPI MUST also fail.
	if _, err := publisher.SubmitProposal(bindingA.ParticleID, bundleA2, snapA, []controlplane.Capability{controlplane.CapReadDB, controlplane.CapSummarizeAPI}); err != nil {
		t.Fatalf("SubmitProposal(re-activate revoked cap): %v", err)
	}
	if _, err := policy.ActivateDeployment(bindingA.ParticleID); !errors.Is(err, controlplane.ErrCapabilityNotApproved) {
		t.Fatalf("re-activating signed release with revoked capability: got %v, want ErrCapabilityNotApproved", err)
	}

	// 5. Attempting to rebind Particle A to Particle B's KMS key, DB, or browser origin fails
	//    (ImmutableParticleBindings).
	rebindAttempts := []struct {
		name     string
		proposal controlplane.DeploymentProposal
	}{
		{
			name: "rebind_kms_key_to_B",
			proposal: controlplane.DeploymentProposal{
				ParticleID:    bindingA.ParticleID,
				BundleDigest:  bundleA2.Digest,
				Capabilities:  []controlplane.Capability{controlplane.CapReadDB},
				KeyARN:        bindingB.KeyARN,
				DBBinding:     bindingA.DBBinding,
				BrowserOrigin: bindingA.BrowserOrigin,
			},
		},
		{
			name: "rebind_db_to_B",
			proposal: controlplane.DeploymentProposal{
				ParticleID:    bindingA.ParticleID,
				BundleDigest:  bundleA2.Digest,
				Capabilities:  []controlplane.Capability{controlplane.CapReadDB},
				KeyARN:        bindingA.KeyARN,
				DBBinding:     bindingB.DBBinding,
				BrowserOrigin: bindingA.BrowserOrigin,
			},
		},
		{
			name: "rebind_origin_to_B",
			proposal: controlplane.DeploymentProposal{
				ParticleID:    bindingA.ParticleID,
				BundleDigest:  bundleA2.Digest,
				Capabilities:  []controlplane.Capability{controlplane.CapReadDB},
				KeyARN:        bindingA.KeyARN,
				DBBinding:     bindingA.DBBinding,
				BrowserOrigin: bindingB.BrowserOrigin,
			},
		},
	}
	for _, tc := range rebindAttempts {
		t.Run(tc.name, func(t *testing.T) {
			if err := policy.SubmitDeployment(tc.proposal); err != nil {
				t.Fatalf("SubmitDeployment(%s): %v", tc.name, err)
			}
			if _, err := policy.ActivateDeployment(bindingA.ParticleID); !errors.Is(err, controlplane.ErrImmutableBindingViolation) {
				t.Fatalf("%s: got %v, want ErrImmutableBindingViolation", tc.name, err)
			}
		})
	}

	// 6. Host offering a stale, tampered, or cross-Particle bundle digest at launch is
	//    rejected by KeyIssuer (RunningBundleMatchesActiveDeploy).
	const (
		issuerRoleARN = "arn:aws:iam::222222222222:role/key-issuer"
		pcr0          = "pcr0:approved-launcher"
		pcr16A        = "pcr16:particle-a-launch"
	)
	var dekA [32]byte
	_, _ = rand.Read(dekA[:])
	kms := newSimulatedKMS()
	kms.PutPolicy(bindingA.KeyARN, kmsKeyPolicy{
		ParticleID:    bindingA.ParticleID,
		IssuerRoleARN: issuerRoleARN,
		ExpectedPCR0:  pcr0,
		ExpectedPCR16: pcr16A,
		DEK:           dekA,
	})
	enrolled := controlplane.NewEnrolledRecipientRegistry()
	_, vmAPub, vmAHash := generateEnclaveRecipientKey(t)
	if err := enrolled.Enroll(bindingA.ParticleID, "assign-a-1", vmAHash); err != nil {
		t.Fatalf("Enroll: %v", err)
	}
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
	if err := issuer.RegisterAssignment(bindingA.ParticleID, "assign-a-1", pcr0, pcr16A); err != nil {
		t.Fatalf("RegisterAssignment: %v", err)
	}
	nonce, err := issuer.IssueChallenge(bindingA.ParticleID, "assign-a-1")
	if err != nil {
		t.Fatalf("IssueChallenge: %v", err)
	}
	att := controlplane.AttestationDocument{
		PCR0:            pcr0,
		PCR16:           pcr16A,
		Nonce:           nonce,
		RecipientPubKey: vmAPub,
	}

	// 6a. Stale previous bundle (approvalA1) offered in place of active bundleA2 -> ErrBundleMismatch.
	if _, err := issuer.AuthorizeAndWrapKey(ctx, controlplane.KeyAuthRequest{
		ParticleID:   bindingA.ParticleID,
		AssignmentID: "assign-a-1",
		Approval:     approvalA1,
		Attestation:  att,
	}); !errors.Is(err, controlplane.ErrBundleMismatch) {
		t.Fatalf("stale previous bundle at launch: got %v, want ErrBundleMismatch", err)
	}

	// 6b. Cross-Particle bundle (approvalB1) offered for Particle A -> ErrReleaseNotApproved.
	if _, err := issuer.AuthorizeAndWrapKey(ctx, controlplane.KeyAuthRequest{
		ParticleID:   bindingA.ParticleID,
		AssignmentID: "assign-a-1",
		Approval:     approvalB1,
		Attestation:  att,
	}); !errors.Is(err, controlplane.ErrReleaseNotApproved) {
		t.Fatalf("cross-particle bundle at launch: got %v, want ErrReleaseNotApproved", err)
	}

	// 6c. Tampered bundle digest -> ErrInvalidApprovalSignature.
	activeApproval, ok := policy.ActiveReleaseApproval(bindingA.ParticleID)
	if !ok {
		t.Fatal("ActiveReleaseApproval(A) missing")
	}
	tampered := activeApproval
	tampered.Release.BundleDigest = "sha256:tampered-at-launch"
	if _, err := issuer.AuthorizeAndWrapKey(ctx, controlplane.KeyAuthRequest{
		ParticleID:   bindingA.ParticleID,
		AssignmentID: "assign-a-1",
		Approval:     tampered,
		Attestation:  att,
	}); !errors.Is(err, controlplane.ErrInvalidApprovalSignature) {
		t.Fatalf("tampered bundle at launch: got %v, want ErrInvalidApprovalSignature", err)
	}

	// 6d. Exact active approved release succeeds cleanly.
	if _, err := issuer.AuthorizeAndWrapKey(ctx, controlplane.KeyAuthRequest{
		ParticleID:   bindingA.ParticleID,
		AssignmentID: "assign-a-1",
		Approval:     activeApproval,
		Attestation:  att,
	}); err != nil {
		t.Fatalf("active approved release at launch failed: %v", err)
	}
}
