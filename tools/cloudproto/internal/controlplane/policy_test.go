package controlplane

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func newTestClock(t time.Time) *testClock {
	return &testClock{now: t.UTC()}
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func setupTwoParticles(t *testing.T, clk *testClock, opts ...PolicyOption) (*ReleaseAuthority, *PolicyService, ParticleBinding, ParticleBinding) {
	t.Helper()
	owner, err := NewReleaseAuthority("owner-alice")
	if err != nil {
		t.Fatalf("NewReleaseAuthority: %v", err)
	}
	allOpts := append([]PolicyOption{WithClock(clk.Now), WithMaxPermitTTL(30 * time.Second)}, opts...)
	policy, err := NewPolicyService(owner.PublicKey(), allOpts...)
	if err != nil {
		t.Fatalf("NewPolicyService: %v", err)
	}

	bindingA := ParticleBinding{
		ParticleID:    "particle-A",
		KeyARN:        "arn:aws:kms:us-east-1:123456789012:key/aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
		DBBinding:     "s3://bucket/particles/A/db.sqlite.enc",
		BrowserOrigin: "https://a.particles.example",
	}
	bindingB := ParticleBinding{
		ParticleID:    "particle-B",
		KeyARN:        "arn:aws:kms:us-east-1:123456789012:key/bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb",
		DBBinding:     "s3://bucket/particles/B/db.sqlite.enc",
		BrowserOrigin: "https://b.particles.example",
	}

	relA1 := ReleaseTuple{
		ParticleID:    bindingA.ParticleID,
		BundleDigest:  "sha256:bundle-a-v1",
		Capabilities:  []Capability{CapReadDB},
		KeyARN:        bindingA.KeyARN,
		DBBinding:     bindingA.DBBinding,
		BrowserOrigin: bindingA.BrowserOrigin,
	}
	relB1 := ReleaseTuple{
		ParticleID:    bindingB.ParticleID,
		BundleDigest:  "sha256:bundle-b-v1",
		Capabilities:  []Capability{CapReadDB},
		KeyARN:        bindingB.KeyARN,
		DBBinding:     bindingB.DBBinding,
		BrowserOrigin: bindingB.BrowserOrigin,
	}

	appA1, err := owner.SignRelease(relA1, clk.Now())
	if err != nil {
		t.Fatalf("SignRelease A1: %v", err)
	}
	appB1, err := owner.SignRelease(relB1, clk.Now())
	if err != nil {
		t.Fatalf("SignRelease B1: %v", err)
	}

	if err := policy.RegisterParticle(bindingA, appA1, []Capability{CapReadDB}, []ViewerID{"u1", "u2"}, "assign-a-1"); err != nil {
		t.Fatalf("RegisterParticle A: %v", err)
	}
	if err := policy.RegisterParticle(bindingB, appB1, []Capability{CapReadDB}, []ViewerID{"u2"}, "assign-b-1"); err != nil {
		t.Fatalf("RegisterParticle B: %v", err)
	}
	return owner, policy, bindingA, bindingB
}

func TestAuthoritiesEnforceDistinctSigningKeys(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	owner, err := NewReleaseAuthorityWithKey("owner-1", priv)
	if err != nil {
		t.Fatalf("NewReleaseAuthorityWithKey: %v", err)
	}
	if !bytes.Equal(owner.PublicKey(), pub) {
		t.Fatal("owner public key mismatch")
	}

	// PolicyService MUST reject sharing the ReleaseAuthority signing key.
	if _, err := NewPolicyService(owner.PublicKey(), WithPolicySignerKey(priv)); !errors.Is(err, ErrSharedSigningKey) {
		t.Fatalf("want ErrSharedSigningKey when PolicyService reuses owner key, got %v", err)
	}

	policy, err := NewPolicyService(owner.PublicKey())
	if err != nil {
		t.Fatalf("NewPolicyService: %v", err)
	}
	if bytes.Equal(policy.PublicKey(), owner.PublicKey()) {
		t.Fatal("PolicyService and ReleaseAuthority must have distinct public keys")
	}

	// KeyIssuer MUST reject reusing either ReleaseAuthority or PolicyService key.
	enrolled := NewEnrolledRecipientRegistry()
	if _, err := NewKeyIssuer(KeyIssuerConfig{
		IssuerRoleARN:      "arn:aws:iam::123456789012:role/key-issuer",
		IssuerSignerKey:    priv,
		ReleaseApproverPub: owner.PublicKey(),
		PolicyPublicKey:    policy.PublicKey(),
		Deployments:        policy,
		Enrolled:           enrolled,
		KMS:                &fakeKMSWrapper{},
	}); !errors.Is(err, ErrSharedSigningKey) {
		t.Fatalf("want ErrSharedSigningKey when KeyIssuer reuses owner key, got %v", err)
	}
}

func TestDualCheckAuthorizationRejectsForgedLambdaAllow(t *testing.T) {
	clk := newTestClock(time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC))
	lambdaAllows := true
	_, policy, bindingA, bindingB := setupTwoParticles(t, clk, WithExternalAuthorizer(
		func(_ context.Context, _ ViewerID, _ ParticleID, _ string) (bool, error) {
			return lambdaAllows, nil
		},
	))

	// Both authoritative store and Lambda allow u1 on A -> succeeds.
	permit, err := policy.IssuePermit(context.Background(), PermitRequest{
		Viewer:        "u1",
		ParticleID:    bindingA.ParticleID,
		SessionID:     "sess-1",
		Operation:     "query",
		RequestDigest: "sha256:req-1",
		Seq:           1,
		TTL:           10 * time.Second,
	})
	if err != nil {
		t.Fatalf("IssuePermit allowed viewer: %v", err)
	}
	if err := permit.Verify(policy.PublicKey(), clk.Now()); err != nil {
		t.Fatalf("Verify valid permit: %v", err)
	}

	// Compromised/forged Lambda returns always-allow for unauthorized viewer u1 on B.
	// Authoritative policy store MUST reject it (ForgedLambdaCannotAuthorize).
	lambdaAllows = true
	if _, err := policy.IssuePermit(context.Background(), PermitRequest{
		Viewer:        "u1",
		ParticleID:    bindingB.ParticleID,
		SessionID:     "sess-forged",
		Operation:     "query",
		RequestDigest: "sha256:req-forged",
		Seq:           1,
		TTL:           10 * time.Second,
	}); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("forged Lambda allow for unauthorized viewer: want ErrUnauthorized, got %v", err)
	}

	// Authoritative store allows u1 on A, but external Lambda denies -> MUST reject (BOTH must agree).
	lambdaAllows = false
	if _, err := policy.IssuePermit(context.Background(), PermitRequest{
		Viewer:        "u1",
		ParticleID:    bindingA.ParticleID,
		SessionID:     "sess-2",
		Operation:     "query",
		RequestDigest: "sha256:req-2",
		Seq:           2,
		TTL:           10 * time.Second,
	}); !errors.Is(err, ErrAuthorizerDenied) {
		t.Fatalf("Lambda deny for authorized viewer: want ErrAuthorizerDenied, got %v", err)
	}
}

func TestDeploymentIsolationAndCapabilityRevocation(t *testing.T) {
	clk := newTestClock(time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC))
	owner, policy, bindingA, bindingB := setupTwoParticles(t, clk)

	// DistinctOriginsAcrossParticles: registering a third particle with A's origin must fail.
	dupOrigin := ParticleBinding{
		ParticleID:    "particle-C",
		KeyARN:        "arn:aws:kms:us-east-1:123456789012:key/cccccccc-cccc-4ccc-8ccc-cccccccccccc",
		DBBinding:     "s3://bucket/particles/C/db.sqlite.enc",
		BrowserOrigin: bindingA.BrowserOrigin,
	}
	dupApproval, err := owner.SignRelease(ReleaseTuple{
		ParticleID:    dupOrigin.ParticleID,
		BundleDigest:  "sha256:bundle-c-v1",
		Capabilities:  []Capability{CapReadDB},
		KeyARN:        dupOrigin.KeyARN,
		DBBinding:     dupOrigin.DBBinding,
		BrowserOrigin: dupOrigin.BrowserOrigin,
	}, clk.Now())
	if err != nil {
		t.Fatalf("SignRelease C: %v", err)
	}
	if err := policy.RegisterParticle(dupOrigin, dupApproval, []Capability{CapReadDB}, nil, "assign-c-1"); !errors.Is(err, ErrDuplicateOrigin) {
		t.Fatalf("duplicate browser origin: want ErrDuplicateOrigin, got %v", err)
	}

	// 1. Unapproved build digest with valid standing caps & bindings -> rejected.
	if err := policy.SubmitDeployment(DeploymentProposal{
		ParticleID:    bindingA.ParticleID,
		BundleDigest:  "sha256:bundle-a-v2-unapproved",
		Capabilities:  []Capability{CapReadDB},
		KeyARN:        bindingA.KeyARN,
		DBBinding:     bindingA.DBBinding,
		BrowserOrigin: bindingA.BrowserOrigin,
	}); err != nil {
		t.Fatalf("SubmitDeployment unapproved: %v", err)
	}
	if _, err := policy.ActivateDeployment(bindingA.ParticleID); !errors.Is(err, ErrReleaseNotApproved) {
		t.Fatalf("unapproved build: want ErrReleaseNotApproved, got %v", err)
	}

	// 2. Forged approval signed by attacker key -> rejected.
	attackerOwner, err := NewReleaseAuthority("attacker")
	if err != nil {
		t.Fatalf("NewReleaseAuthority attacker: %v", err)
	}
	forgedApproval, err := attackerOwner.SignRelease(ReleaseTuple{
		ParticleID:    bindingA.ParticleID,
		BundleDigest:  "sha256:bundle-a-v2",
		Capabilities:  []Capability{CapReadDB},
		KeyARN:        bindingA.KeyARN,
		DBBinding:     bindingA.DBBinding,
		BrowserOrigin: bindingA.BrowserOrigin,
	}, clk.Now())
	if err != nil {
		t.Fatalf("forged SignRelease: %v", err)
	}
	if err := policy.ApproveRelease(forgedApproval); !errors.Is(err, ErrInvalidApprovalSignature) {
		t.Fatalf("forged approval: want ErrInvalidApprovalSignature, got %v", err)
	}

	// 3. Deployment attempting to mutate viewer sharing rules -> rejected.
	if err := policy.SubmitDeployment(DeploymentProposal{
		ParticleID:       bindingA.ParticleID,
		BundleDigest:     "sha256:bundle-a-v1",
		Capabilities:     []Capability{CapReadDB},
		KeyARN:           bindingA.KeyARN,
		DBBinding:        bindingA.DBBinding,
		BrowserOrigin:    bindingA.BrowserOrigin,
		SetsViewers:      true,
		RequestedViewers: []ViewerID{"u1", "u2", "u-attacker"},
	}); err != nil {
		t.Fatalf("SubmitDeployment viewer override: %v", err)
	}
	if _, err := policy.ActivateDeployment(bindingA.ParticleID); !errors.Is(err, ErrDeploymentCannotModifySharing) {
		t.Fatalf("viewer mutation in deploy: want ErrDeploymentCannotModifySharing, got %v", err)
	}

	// 4. Deployment attempting to hijack Particle B's KMS key / DB / origin -> rejected.
	for _, hijack := range []DeploymentProposal{
		{ParticleID: bindingA.ParticleID, BundleDigest: "sha256:bundle-a-v1", Capabilities: []Capability{CapReadDB}, KeyARN: bindingB.KeyARN, DBBinding: bindingA.DBBinding, BrowserOrigin: bindingA.BrowserOrigin},
		{ParticleID: bindingA.ParticleID, BundleDigest: "sha256:bundle-a-v1", Capabilities: []Capability{CapReadDB}, KeyARN: bindingA.KeyARN, DBBinding: bindingB.DBBinding, BrowserOrigin: bindingA.BrowserOrigin},
		{ParticleID: bindingA.ParticleID, BundleDigest: "sha256:bundle-a-v1", Capabilities: []Capability{CapReadDB}, KeyARN: bindingA.KeyARN, DBBinding: bindingA.DBBinding, BrowserOrigin: bindingB.BrowserOrigin},
	} {
		if err := policy.SubmitDeployment(hijack); err != nil {
			t.Fatalf("SubmitDeployment hijack: %v", err)
		}
		if _, err := policy.ActivateDeployment(bindingA.ParticleID); !errors.Is(err, ErrImmutableBindingViolation) {
			t.Fatalf("binding hijack: want ErrImmutableBindingViolation, got %v", err)
		}
	}

	// 5. Clean owner-approved upgrade activates AND preserves viewer changes made while staged!
	if err := policy.GrantCapability(bindingA.ParticleID, CapSummarizeAPI); err != nil {
		t.Fatalf("GrantCapability: %v", err)
	}
	relA2 := ReleaseTuple{
		ParticleID:    bindingA.ParticleID,
		BundleDigest:  "sha256:bundle-a-v2",
		Capabilities:  []Capability{CapReadDB, CapSummarizeAPI},
		KeyARN:        bindingA.KeyARN,
		DBBinding:     bindingA.DBBinding,
		BrowserOrigin: bindingA.BrowserOrigin,
	}
	appA2, err := owner.SignRelease(relA2, clk.Now())
	if err != nil {
		t.Fatalf("SignRelease A2: %v", err)
	}
	if err := policy.ApproveRelease(appA2); err != nil {
		t.Fatalf("ApproveRelease A2: %v", err)
	}
	if err := policy.SubmitDeployment(DeploymentProposal{
		ParticleID:     bindingA.ParticleID,
		BundleDigest:   relA2.BundleDigest,
		Capabilities:   relA2.Capabilities,
		KeyARN:         bindingA.KeyARN,
		DBBinding:      bindingA.DBBinding,
		BrowserOrigin:  bindingA.BrowserOrigin,
		SnapshotDigest: "sha256:snap-a-2",
	}); err != nil {
		t.Fatalf("SubmitDeployment A2: %v", err)
	}
	// Owner revokes u1 and grants u3 while A2 is staged — MUST survive activation!
	if err := policy.RevokeViewer(bindingA.ParticleID, "u1"); err != nil {
		t.Fatalf("RevokeViewer u1: %v", err)
	}
	if err := policy.GrantViewer(bindingA.ParticleID, "u3"); err != nil {
		t.Fatalf("GrantViewer u3: %v", err)
	}

	active, err := policy.ActivateDeployment(bindingA.ParticleID)
	if err != nil {
		t.Fatalf("ActivateDeployment A2: %v", err)
	}
	if active.Version != 2 || active.Release.BundleDigest != relA2.BundleDigest {
		t.Fatalf("unexpected active deployment: %+v", active)
	}
	if got := policy.EffectiveViewers(bindingA.ParticleID); !slices.Equal(got, []ViewerID{"u2", "u3"}) {
		t.Fatalf("viewer changes did not survive deploy: got %v, want [u2 u3]", got)
	}

	// Live runtime capability check succeeds while approved.
	if err := policy.CheckRuntimeCapability(bindingA.ParticleID, CapSummarizeAPI); err != nil {
		t.Fatalf("CheckRuntimeCapability while approved: %v", err)
	}

	// 6. Owner revokes CapSummarizeAPI:
	// - Live runtime capability use in running VM MUST be blocked.
	// - Redeploying previously approved relA2 MUST also be blocked!
	if err := policy.RevokeCapability(bindingA.ParticleID, CapSummarizeAPI); err != nil {
		t.Fatalf("RevokeCapability: %v", err)
	}
	if err := policy.CheckRuntimeCapability(bindingA.ParticleID, CapSummarizeAPI); !errors.Is(err, ErrCapabilityNotApproved) {
		t.Fatalf("runtime cap check after revoke: want ErrCapabilityNotApproved, got %v", err)
	}
	// Declared capability remains visible on active deployment record, while live check blocks it.
	cur, _ := policy.ActiveDeployment(bindingA.ParticleID)
	if !slices.Contains(cur.Release.Capabilities, CapSummarizeAPI) {
		t.Fatal("revoking standing capability should leave active deployment declaration record intact")
	}
	if err := policy.SubmitDeployment(DeploymentProposal{
		ParticleID:    bindingA.ParticleID,
		BundleDigest:  relA2.BundleDigest,
		Capabilities:  relA2.Capabilities,
		KeyARN:        bindingA.KeyARN,
		DBBinding:     bindingA.DBBinding,
		BrowserOrigin: bindingA.BrowserOrigin,
	}); err != nil {
		t.Fatalf("SubmitDeployment redeploy A2: %v", err)
	}
	if _, err := policy.ActivateDeployment(bindingA.ParticleID); !errors.Is(err, ErrCapabilityNotApproved) {
		t.Fatalf("redeploying previously approved release with revoked cap: want ErrCapabilityNotApproved, got %v", err)
	}
}

func TestDeliveryGateRevocationPeerSurvivalStaleAssignmentAndReplay(t *testing.T) {
	clk := newTestClock(time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC))
	_, policy, bindingA, _ := setupTwoParticles(t, clk)
	gate := policy.NewDeliveryGate()

	permitU1, err := policy.IssuePermit(context.Background(), PermitRequest{
		Viewer:        "u1",
		ParticleID:    bindingA.ParticleID,
		SessionID:     "sess-u1",
		Operation:     "query",
		RequestDigest: "sha256:q1",
		Seq:           1,
		TTL:           15 * time.Second,
	})
	if err != nil {
		t.Fatalf("IssuePermit u1: %v", err)
	}
	permitU2, err := policy.IssuePermit(context.Background(), PermitRequest{
		Viewer:        "u2",
		ParticleID:    bindingA.ParticleID,
		SessionID:     "sess-u2",
		Operation:     "query",
		RequestDigest: "sha256:q2",
		Seq:           1,
		TTL:           15 * time.Second,
	})
	if err != nil {
		t.Fatalf("IssuePermit u2: %v", err)
	}

	// Revoke u1 in-flight before delivery -> u1 MUST be blocked, peer u2 MUST succeed!
	if err := policy.RevokeViewer(bindingA.ParticleID, "u1"); err != nil {
		t.Fatalf("RevokeViewer u1: %v", err)
	}
	u1Released := false
	err = gate.Deliver("u1", bindingA.ParticleID, permitU1.AssignmentID, permitU1.Generation, permitU1, func() error {
		u1Released = true
		return nil
	})
	if !errors.Is(err, ErrViewerRevoked) || u1Released {
		t.Fatalf("revoked u1 delivery: err=%v released=%v, want ErrViewerRevoked/false", err, u1Released)
	}

	u2Released := false
	err = gate.Deliver("u2", bindingA.ParticleID, permitU2.AssignmentID, permitU2.Generation, permitU2, func() error {
		u2Released = true
		return nil
	})
	if err != nil || !u2Released {
		t.Fatalf("peer u2 delivery failed: err=%v released=%v", err, u2Released)
	}

	// Replaying u2's single-use permit MUST fail.
	err = gate.Deliver("u2", bindingA.ParticleID, permitU2.AssignmentID, permitU2.Generation, permitU2, func() error {
		return nil
	})
	if !errors.Is(err, ErrPermitReplayed) {
		t.Fatalf("replayed permit: want ErrPermitReplayed, got %v", err)
	}

	// Stale assignment after VM move MUST be rejected.
	permitBeforeMove, err := policy.IssuePermit(context.Background(), PermitRequest{
		Viewer:        "u2",
		ParticleID:    bindingA.ParticleID,
		SessionID:     "sess-u2",
		Operation:     "query",
		RequestDigest: "sha256:q3",
		Seq:           2,
		TTL:           15 * time.Second,
	})
	if err != nil {
		t.Fatalf("IssuePermit before move: %v", err)
	}
	if _, err := policy.AdvanceAssignment(bindingA.ParticleID, "assign-a-2"); err != nil {
		t.Fatalf("AdvanceAssignment: %v", err)
	}
	err = gate.Deliver("u2", bindingA.ParticleID, permitBeforeMove.AssignmentID, permitBeforeMove.Generation, permitBeforeMove, func() error {
		return nil
	})
	if !errors.Is(err, ErrStaleAssignment) {
		t.Fatalf("stale assignment delivery: want ErrStaleAssignment, got %v", err)
	}

	// Expired permit MUST be rejected.
	permitToExpire, err := policy.IssuePermit(context.Background(), PermitRequest{
		Viewer:        "u2",
		ParticleID:    bindingA.ParticleID,
		SessionID:     "sess-u2",
		Operation:     "query",
		RequestDigest: "sha256:q4",
		Seq:           3,
		TTL:           5 * time.Second,
	})
	if err != nil {
		t.Fatalf("IssuePermit expire: %v", err)
	}
	clk.Advance(6 * time.Second)
	err = gate.Deliver("u2", bindingA.ParticleID, permitToExpire.AssignmentID, permitToExpire.Generation, permitToExpire, func() error {
		return nil
	})
	if !errors.Is(err, ErrPermitExpired) {
		t.Fatalf("expired permit delivery: want ErrPermitExpired, got %v", err)
	}
}

func TestDeliveryGateAtomicSerializationPreventsSplitSendRace(t *testing.T) {
	clk := newTestClock(time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC))
	_, policy, bindingA, _ := setupTwoParticles(t, clk)
	gate := policy.NewDeliveryGate()

	// Issue 40 valid permits for u1 before racing deliveries against RevokeViewer.
	const totalPermits = 40
	permits := make([]AccessPermit, totalPermits)
	for i := range permits {
		p, err := policy.IssuePermit(context.Background(), PermitRequest{
			Viewer:        "u1",
			ParticleID:    bindingA.ParticleID,
			SessionID:     "sess-race",
			Operation:     "query",
			RequestDigest: "sha256:race",
			Seq:           uint64(i + 1),
			TTL:           20 * time.Second,
		})
		if err != nil {
			t.Fatalf("IssuePermit %d: %v", i, err)
		}
		permits[i] = p
	}

	var revokedDone atomic.Bool
	var deliveredAfterRevoke atomic.Int64
	var deliveredBeforeRevoke atomic.Int64
	var blockedByRevoke atomic.Int64

	start := make(chan struct{})
	var wg sync.WaitGroup

	// Concurrent delivery goroutines.
	for i := range permits {
		p := permits[i]
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			err := gate.Deliver("u1", bindingA.ParticleID, p.AssignmentID, p.Generation, p, func() error {
				// Because Deliver holds policy.mu across the check AND releaseFn,
				// RevokeViewer CANNOT have completed before releaseFn executes!
				if revokedDone.Load() {
					deliveredAfterRevoke.Add(1)
				}
				deliveredBeforeRevoke.Add(1)
				time.Sleep(100 * time.Microsecond)
				return nil
			})
			if errors.Is(err, ErrViewerRevoked) {
				blockedByRevoke.Add(1)
			} else if err != nil {
				t.Errorf("unexpected deliver error: %v", err)
			}
		}()
	}

	// Revoke concurrently mid-burst.
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		time.Sleep(500 * time.Microsecond)
		if err := policy.RevokeViewer(bindingA.ParticleID, "u1"); err != nil {
			t.Errorf("RevokeViewer: %v", err)
			return
		}
		revokedDone.Store(true)
	}()

	close(start)
	wg.Wait()

	if deliveredAfterRevoke.Load() != 0 {
		t.Fatalf("split-send race violated: %d deliveries executed after RevokeViewer completed", deliveredAfterRevoke.Load())
	}
	if deliveredBeforeRevoke.Load()+blockedByRevoke.Load() != totalPermits {
		t.Fatalf("accounted permits=%d, want %d", deliveredBeforeRevoke.Load()+blockedByRevoke.Load(), totalPermits)
	}
}

func TestDeliveryGateReleaseDecryptionKeyE2E(t *testing.T) {
	clk := newTestClock(time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC))
	_, policy, bindingA, _ := setupTwoParticles(t, clk)
	gate := policy.NewDeliveryGate()

	// Encrypt a sensitive reply with a fresh AES-256-GCM response key.
	responseKey := make([]byte, 32)
	if _, err := rand.Read(responseKey); err != nil {
		t.Fatalf("rand key: %v", err)
	}
	block, err := aes.NewCipher(responseKey)
	if err != nil {
		t.Fatalf("aes: %v", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatalf("gcm: %v", err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		t.Fatalf("nonce: %v", err)
	}
	plaintext := []byte("TOP-SECRET-DASHBOARD-METRICS")
	ciphertext := gcm.Seal(nil, nonce, plaintext, nil)

	// Simulate wrapping the response key (XOR with static mask for test clarity).
	mask := byte(0x5A)
	wrappedKey := make([]byte, len(responseKey))
	for i, b := range responseKey {
		wrappedKey[i] = b ^ mask
	}
	unwrapCalls := 0
	unwrapFn := func(wrapped []byte) ([]byte, error) {
		unwrapCalls++
		out := make([]byte, len(wrapped))
		for i, b := range wrapped {
			out[i] = b ^ mask
		}
		return out, nil
	}

	// Authorized viewer u2 receives the response key and decrypts the reply.
	pU2, err := policy.IssuePermit(context.Background(), PermitRequest{
		Viewer:        "u2",
		ParticleID:    bindingA.ParticleID,
		SessionID:     "sess-e2e-u2",
		Operation:     "read",
		RequestDigest: "sha256:e2e-u2",
		Seq:           1,
		TTL:           10 * time.Second,
	})
	if err != nil {
		t.Fatalf("IssuePermit u2: %v", err)
	}
	gotKey, err := gate.ReleaseDecryptionKey("u2", bindingA.ParticleID, pU2.AssignmentID, pU2.Generation, pU2, wrappedKey, unwrapFn)
	if err != nil {
		t.Fatalf("ReleaseDecryptionKey u2: %v", err)
	}
	decBlock, _ := aes.NewCipher(gotKey)
	decGCM, _ := cipher.NewGCM(decBlock)
	gotPlain, err := decGCM.Open(nil, nonce, ciphertext, nil)
	if err != nil || !bytes.Equal(gotPlain, plaintext) {
		t.Fatalf("decrypt E2E reply failed: err=%v plain=%q", err, string(gotPlain))
	}

	// Revoked viewer u1 MUST NOT receive the response key and unwrapFn MUST NOT run.
	pU1, err := policy.IssuePermit(context.Background(), PermitRequest{
		Viewer:        "u1",
		ParticleID:    bindingA.ParticleID,
		SessionID:     "sess-e2e-u1",
		Operation:     "read",
		RequestDigest: "sha256:e2e-u1",
		Seq:           1,
		TTL:           10 * time.Second,
	})
	if err != nil {
		t.Fatalf("IssuePermit u1: %v", err)
	}
	if err := policy.RevokeViewer(bindingA.ParticleID, "u1"); err != nil {
		t.Fatalf("RevokeViewer u1: %v", err)
	}
	prevCalls := unwrapCalls
	if key, err := gate.ReleaseDecryptionKey("u1", bindingA.ParticleID, pU1.AssignmentID, pU1.Generation, pU1, wrappedKey, unwrapFn); !errors.Is(err, ErrViewerRevoked) || key != nil {
		t.Fatalf("revoked ReleaseDecryptionKey: err=%v key=%v, want ErrViewerRevoked/nil", err, key)
	}
	if unwrapCalls != prevCalls {
		t.Fatal("unwrapFn must not be invoked for revoked viewer")
	}
}

func TestBrowserOriginNormalizationRejectsEquivalentAndInvalidOrigins(t *testing.T) {
	clk := newTestClock(time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC))
	releaseAuth, policy, _, _ := setupTwoParticles(t, clk)

	// Invalid origins (paths, queries, fragments, userinfo, non-http(s) schemes) MUST be rejected.
	for _, bad := range []string{
		"https://c.particles.example/app",
		"https://c.particles.example/?x=1",
		"https://c.particles.example#frag",
		"https://user@c.particles.example",
		"javascript:alert(1)",
		"https://c.particles.example:99999",
		" https://c.particles.example",
	} {
		if _, err := NormalizeBrowserOrigin(bad); !errors.Is(err, ErrInvalidArgument) {
			t.Fatalf("NormalizeBrowserOrigin(%q): got %v, want ErrInvalidArgument", bad, err)
		}
	}

	// Equivalent origins (default port :443, uppercase host/scheme) MUST collide with particle-a.
	for i, equiv := range []string{
		"https://a.particles.example:443",
		"HTTPS://A.PARTICLES.EXAMPLE",
		"HTTPS://A.PARTICLES.EXAMPLE:443",
	} {
		pid := ParticleID(fmt.Sprintf("particle-equiv-%d", i))
		b := ParticleBinding{
			ParticleID:    pid,
			KeyARN:        fmt.Sprintf("arn:aws:kms:us-east-1:111122223333:key/equiv-%d", i),
			DBBinding:     fmt.Sprintf("s3://bucket/equiv-%d.sqlite", i),
			BrowserOrigin: equiv,
		}
		rel := ReleaseTuple{
			ParticleID:    pid,
			BundleDigest:  "sha256:bundle-equiv",
			Capabilities:  []Capability{CapReadDB},
			KeyARN:        b.KeyARN,
			DBBinding:     b.DBBinding,
			BrowserOrigin: b.BrowserOrigin,
		}
		approval, err := releaseAuth.SignRelease(rel, clk.Now())
		if err != nil {
			t.Fatalf("SignRelease(%q): %v", equiv, err)
		}
		if err := policy.RegisterParticle(b, approval, []Capability{CapReadDB}, []ViewerID{"u1"}, AssignmentID(fmt.Sprintf("assign-equiv-%d", i))); !errors.Is(err, ErrDuplicateOrigin) {
			t.Fatalf("RegisterParticle(%q): got %v, want ErrDuplicateOrigin", equiv, err)
		}
	}

	// Registering a Particle and signing releases with a non-canonical equivalent origin
	// (e.g. default port :443, uppercase host) MUST normalize consistently across signing,
	// registration, PublisherService.SubmitProposal, and ActivateDeployment so approved
	// redeploys succeed.
	pub, err := NewPublisherService(policy, WithPublisherClock(clk.Now))
	if err != nil {
		t.Fatalf("NewPublisherService: %v", err)
	}
	bundleV1, err := pub.PrepareBundle([]byte("particle-c-v1"))
	if err != nil {
		t.Fatalf("PrepareBundle v1: %v", err)
	}
	snapV1, err := pub.PrepareEncryptedSnapshot("particle-c", []byte("enc-snap-c-v1"))
	if err != nil {
		t.Fatalf("PrepareEncryptedSnapshot v1: %v", err)
	}
	rawOrigin := "HTTPS://C.PARTICLES.EXAMPLE:443"
	bindingC := ParticleBinding{
		ParticleID:    "particle-c",
		KeyARN:        "arn:aws:kms:us-east-1:111122223333:key/particle-c",
		DBBinding:     "s3://bucket/particle-c.sqlite",
		BrowserOrigin: rawOrigin,
	}
	relV1 := ReleaseTuple{
		ParticleID:    bindingC.ParticleID,
		BundleDigest:  bundleV1.Digest,
		Capabilities:  []Capability{CapReadDB},
		KeyARN:        bindingC.KeyARN,
		DBBinding:     bindingC.DBBinding,
		BrowserOrigin: rawOrigin,
	}
	approvalV1, err := releaseAuth.SignRelease(relV1, clk.Now())
	if err != nil {
		t.Fatalf("SignRelease v1: %v", err)
	}
	if err := policy.RegisterParticle(bindingC, approvalV1, []Capability{CapReadDB}, []ViewerID{"u1"}, "assign-c-1"); err != nil {
		t.Fatalf("RegisterParticle particle-c: %v", err)
	}
	// Redeploying the same approved bundle via PublisherService (which reads the normalized
	// binding origin "https://c.particles.example") MUST activate without ErrReleaseNotApproved.
	if _, err := pub.SubmitProposal(bindingC.ParticleID, bundleV1, snapV1, []Capability{CapReadDB}); err != nil {
		t.Fatalf("SubmitProposal redeploy v1: %v", err)
	}
	actV1, err := policy.ActivateDeployment(bindingC.ParticleID)
	if err != nil {
		t.Fatalf("ActivateDeployment redeploy v1: %v", err)
	}
	if actV1.Release.BrowserOrigin != "https://c.particles.example" {
		t.Fatalf("activated BrowserOrigin = %q, want %q", actV1.Release.BrowserOrigin, "https://c.particles.example")
	}
	// A new release signed with rawOrigin also approves and activates via PublisherService.
	bundleV2, err := pub.PrepareBundle([]byte("particle-c-v2"))
	if err != nil {
		t.Fatalf("PrepareBundle v2: %v", err)
	}
	relV2 := relV1
	relV2.BundleDigest = bundleV2.Digest
	approvalV2, err := releaseAuth.SignRelease(relV2, clk.Now())
	if err != nil {
		t.Fatalf("SignRelease v2: %v", err)
	}
	if err := policy.ApproveRelease(approvalV2); err != nil {
		t.Fatalf("ApproveRelease v2: %v", err)
	}
	if _, err := pub.SubmitProposal(bindingC.ParticleID, bundleV2, snapV1, []Capability{CapReadDB}); err != nil {
		t.Fatalf("SubmitProposal v2: %v", err)
	}
	if _, err := policy.ActivateDeployment(bindingC.ParticleID); err != nil {
		t.Fatalf("ActivateDeployment v2: %v", err)
	}
}
