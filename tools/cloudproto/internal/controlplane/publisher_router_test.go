package controlplane

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"sync"
	"testing"
	"time"
)

type funcForwarder struct {
	fn func(ctx context.Context, assign Assignment, req EncryptedEnvelope) (EncryptedReply, error)
}

func (f funcForwarder) Forward(ctx context.Context, assign Assignment, req EncryptedEnvelope) (EncryptedReply, error) {
	return f.fn(ctx, assign, req)
}

func TestPublisherPreparesContentAddressedProposalWithoutPolicyAuthority(t *testing.T) {
	clk := newTestClock(time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC))
	owner, policy, bindingA, _ := setupTwoParticles(t, clk)

	pubSvc, err := NewPublisherService(policy, WithPublisherClock(clk.Now))
	if err != nil {
		t.Fatalf("NewPublisherService: %v", err)
	}

	bundle, err := pubSvc.PrepareBundle([]byte("particle-a-wasm-binary-v2"))
	if err != nil {
		t.Fatalf("PrepareBundle: %v", err)
	}
	snap, err := pubSvc.PrepareEncryptedSnapshot(bindingA.ParticleID, []byte{0xde, 0xad, 0xbe, 0xef, 0x01, 0x02})
	if err != nil {
		t.Fatalf("PrepareEncryptedSnapshot: %v", err)
	}

	proposal, err := pubSvc.SubmitProposal(bindingA.ParticleID, bundle, snap, []Capability{CapReadDB})
	if err != nil {
		t.Fatalf("SubmitProposal: %v", err)
	}
	if proposal.SetsViewers || len(proposal.RequestedViewers) != 0 {
		t.Fatal("PublisherService proposal must never set viewers")
	}
	if proposal.KeyARN != bindingA.KeyARN || proposal.DBBinding != bindingA.DBBinding || proposal.BrowserOrigin != bindingA.BrowserOrigin {
		t.Fatalf("PublisherService proposal did not preserve immutable bindings: %+v", proposal)
	}

	// Submitting alone CANNOT activate without separate owner ReleaseAuthority approval.
	if _, err := policy.ActivateDeployment(bindingA.ParticleID); !errors.Is(err, ErrReleaseNotApproved) {
		t.Fatalf("activate without owner approval: want ErrReleaseNotApproved, got %v", err)
	}

	// Owner approves exact ReleaseTuple -> resubmission activates cleanly.
	approval, err := owner.SignRelease(proposal.ReleaseTuple(), clk.Now())
	if err != nil {
		t.Fatalf("SignRelease: %v", err)
	}
	if err := policy.ApproveRelease(approval); err != nil {
		t.Fatalf("ApproveRelease: %v", err)
	}
	if _, err := pubSvc.SubmitProposal(bindingA.ParticleID, bundle, snap, []Capability{CapReadDB}); err != nil {
		t.Fatalf("resubmit proposal: %v", err)
	}
	active, err := policy.ActivateDeployment(bindingA.ParticleID)
	if err != nil {
		t.Fatalf("ActivateDeployment: %v", err)
	}
	if active.Version != 2 || active.Release.BundleDigest != bundle.Digest || active.SnapshotDigest != snap.SnapshotDigest {
		t.Fatalf("unexpected active deployment: %+v", active)
	}
}

func TestRouterBoundaryOpaqueCiphertextPermitChecksAndLimits(t *testing.T) {
	clk := newTestClock(time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC))
	_, policy, bindingA, bindingB := setupTwoParticles(t, clk)

	// Shared E2E key held only by client and enclave — Router NEVER possesses it.
	e2eKey := make([]byte, 32)
	_, _ = rand.Read(e2eKey)
	block, _ := aes.NewCipher(e2eKey)
	gcm, _ := cipher.NewGCM(block)
	encrypt := func(plain []byte) []byte {
		nonce := make([]byte, gcm.NonceSize())
		_, _ = rand.Read(nonce)
		return append(nonce, gcm.Seal(nil, nonce, plain, nil)...)
	}

	secretQuery := []byte("SELECT secret_revenue FROM client_a_ledger")
	secretReply := []byte("revenue=987654321-CONFIDENTIAL")

	forwarder := funcForwarder{
		fn: func(_ context.Context, assign Assignment, _ EncryptedEnvelope) (EncryptedReply, error) {
			return EncryptedReply{
				ParticleID:   assign.ParticleID,
				AssignmentID: assign.AssignmentID,
				Generation:   assign.Generation,
				Ciphertext:   encrypt(secretReply),
			}, nil
		},
	}

	router, err := NewRouter(
		policy.PublicKey(),
		policy,
		forwarder,
		RouterLimits{
			MaxConcurrentPerParticle:        1,
			MaxCiphertextBytes:              256,
			MaxBytesPerSecPerParticle:       260,
			MaxRequestsPerWindowPerParticle: 2,
			RateWindow:                      time.Second,
		},
		WithRouterClock(clk.Now),
		WithObservePayloads(true),
	)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	// ProposePlacement is deterministic regardless of input ordering.
	h1, err := router.ProposePlacement(bindingA.ParticleID, []string{"host-3", "host-1", "host-2"})
	if err != nil {
		t.Fatalf("ProposePlacement: %v", err)
	}
	h2, err := router.ProposePlacement(bindingA.ParticleID, []string{"host-2", "host-3", "host-1"})
	if err != nil || h1 != h2 {
		t.Fatalf("ProposePlacement not deterministic: h1=%q h2=%q err=%v", h1, h2, err)
	}

	permitA, err := policy.IssuePermit(context.Background(), PermitRequest{
		Viewer:        "u1",
		ParticleID:    bindingA.ParticleID,
		SessionID:     "sess-r1",
		Operation:     "query",
		RequestDigest: "sha256:r1",
		Seq:           1,
		TTL:           10 * time.Second,
	})
	if err != nil {
		t.Fatalf("IssuePermit A: %v", err)
	}

	// Valid routed request succeeds and Router only ever observes ciphertext!
	reqCT := encrypt(secretQuery)
	reply, err := router.Route(context.Background(), EncryptedEnvelope{
		Permit:     permitA,
		Ciphertext: reqCT,
	})
	if err != nil {
		t.Fatalf("Route valid: %v", err)
	}
	if len(reply.Ciphertext) == 0 {
		t.Fatal("expected non-empty encrypted reply")
	}

	observed := router.InspectObservedPayloads()
	if len(observed) != 2 {
		t.Fatalf("expected 2 observed payloads (request+reply), got %d", len(observed))
	}
	for _, obs := range observed {
		if bytes.Contains(obs.Ciphertext, []byte("secret_revenue")) || bytes.Contains(obs.Ciphertext, []byte("CONFIDENTIAL")) {
			t.Fatalf("Router observed plaintext in %s payload!", obs.Direction)
		}
	}

	// Forged permit signed by a rogue Ed25519 key -> rejected!
	_, roguePriv, _ := ed25519.GenerateKey(rand.Reader)
	forgedPermit := permitA
	forgedPermit.Signature = ed25519.Sign(roguePriv, forgedPermit.CanonicalTranscript())
	if _, err := router.Route(context.Background(), EncryptedEnvelope{
		Permit:     forgedPermit,
		Ciphertext: reqCT,
	}); !errors.Is(err, ErrPermitInvalid) {
		t.Fatalf("forged permit: want ErrPermitInvalid, got %v", err)
	}

	// Oversized ciphertext -> ErrPayloadTooLarge!
	if _, err := router.Route(context.Background(), EncryptedEnvelope{
		Permit:     permitA,
		Ciphertext: bytes.Repeat([]byte("x"), 300),
	}); !errors.Is(err, ErrPayloadTooLarge) {
		t.Fatalf("oversized ciphertext: want ErrPayloadTooLarge, got %v", err)
	}

	// Second request within window succeeds; third request trips MaxRequestsPerWindowPerParticle!
	smallCT := bytes.Repeat([]byte("a"), 40)
	if _, err := router.Route(context.Background(), EncryptedEnvelope{Permit: permitA, Ciphertext: smallCT}); err != nil {
		t.Fatalf("second request within window: %v", err)
	}
	if _, err := router.Route(context.Background(), EncryptedEnvelope{Permit: permitA, Ciphertext: smallCT}); !errors.Is(err, ErrRateLimitExceeded) {
		t.Fatalf("third request exceeding window count: want ErrRateLimitExceeded, got %v", err)
	}

	// Peer Particle B MUST NOT be affected by Particle A's rate limit saturation!
	permitB, err := policy.IssuePermit(context.Background(), PermitRequest{
		Viewer:        "u2",
		ParticleID:    bindingB.ParticleID,
		SessionID:     "sess-b1",
		Operation:     "query",
		RequestDigest: "sha256:b1",
		Seq:           1,
		TTL:           10 * time.Second,
	})
	if err != nil {
		t.Fatalf("IssuePermit B: %v", err)
	}
	if _, err := router.Route(context.Background(), EncryptedEnvelope{Permit: permitB, Ciphertext: smallCT}); err != nil {
		t.Fatalf("peer Particle B starved by A's rate limit: %v", err)
	}

	// Advance past RateWindow: Particle A recovers, then verify MaxBytesPerSecPerParticle!
	clk.Advance(2 * time.Second)
	bigAllowed := bytes.Repeat([]byte("b"), 150) // 150B req + 58B reply = 208B <= 260B/s
	if _, err := router.Route(context.Background(), EncryptedEnvelope{Permit: permitA, Ciphertext: bigAllowed}); err != nil {
		t.Fatalf("first 150B request after window reset: %v", err)
	}
	// Another 100B in same window -> 208 + 100 = 308 > 260 -> ErrRateLimitExceeded!
	if _, err := router.Route(context.Background(), EncryptedEnvelope{Permit: permitA, Ciphertext: bytes.Repeat([]byte("c"), 100)}); !errors.Is(err, ErrRateLimitExceeded) {
		t.Fatalf("bytes/sec quota exceeded: want ErrRateLimitExceeded, got %v", err)
	}

	// Expired permit -> ErrPermitExpired!
	clk.Advance(20 * time.Second)
	if _, err := router.Route(context.Background(), EncryptedEnvelope{Permit: permitA, Ciphertext: smallCT}); !errors.Is(err, ErrPermitExpired) {
		t.Fatalf("expired permit: want ErrPermitExpired, got %v", err)
	}
}

func TestRouterPerParticleConcurrencyIsolation(t *testing.T) {
	clk := newTestClock(time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC))
	_, policy, bindingA, bindingB := setupTwoParticles(t, clk)

	inFlightA := make(chan struct{})
	releaseA := make(chan struct{})

	forwarder := funcForwarder{
		fn: func(_ context.Context, assign Assignment, req EncryptedEnvelope) (EncryptedReply, error) {
			if assign.ParticleID == bindingA.ParticleID {
				select {
				case inFlightA <- struct{}{}:
				default:
				}
				<-releaseA
			}
			return EncryptedReply{
				ParticleID:   assign.ParticleID,
				AssignmentID: assign.AssignmentID,
				Generation:   assign.Generation,
				Ciphertext:   req.Ciphertext,
			}, nil
		},
	}

	router, err := NewRouter(
		policy.PublicKey(),
		policy,
		forwarder,
		RouterLimits{
			MaxConcurrentPerParticle:        1,
			MaxCiphertextBytes:              256,
			MaxBytesPerSecPerParticle:       1024,
			MaxRequestsPerWindowPerParticle: 16,
			RateWindow:                      time.Second,
		},
		WithRouterClock(clk.Now),
	)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	permitA, _ := policy.IssuePermit(context.Background(), PermitRequest{
		Viewer: "u1", ParticleID: bindingA.ParticleID, SessionID: "sA", Operation: "q", RequestDigest: "dA", Seq: 1, TTL: 10 * time.Second,
	})
	permitB, _ := policy.IssuePermit(context.Background(), PermitRequest{
		Viewer: "u2", ParticleID: bindingB.ParticleID, SessionID: "sB", Operation: "q", RequestDigest: "dB", Seq: 1, TTL: 10 * time.Second,
	})

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if _, err := router.Route(context.Background(), EncryptedEnvelope{Permit: permitA, Ciphertext: []byte("ctA1")}); err != nil {
			t.Errorf("first A request failed: %v", err)
		}
	}()

	// Wait until A's 1 concurrency slot is occupied.
	<-inFlightA

	// Second concurrent request to A MUST fail with ErrConcurrencyLimitExceeded.
	if _, err := router.Route(context.Background(), EncryptedEnvelope{Permit: permitA, Ciphertext: []byte("ctA2")}); !errors.Is(err, ErrConcurrencyLimitExceeded) {
		t.Fatalf("second concurrent A request: want ErrConcurrencyLimitExceeded, got %v", err)
	}

	// Meanwhile, peer Particle B MUST succeed immediately!
	if _, err := router.Route(context.Background(), EncryptedEnvelope{Permit: permitB, Ciphertext: []byte("ctB1")}); err != nil {
		t.Fatalf("peer Particle B blocked by A concurrency limit: %v", err)
	}

	close(releaseA)
	wg.Wait()

	// Advancing A's assignment makes permitA stale and rejected by Router.
	if _, err := policy.AdvanceAssignment(bindingA.ParticleID, "assign-a-2"); err != nil {
		t.Fatalf("AdvanceAssignment: %v", err)
	}
	if _, err := router.Route(context.Background(), EncryptedEnvelope{Permit: permitA, Ciphertext: []byte("ctA3")}); !errors.Is(err, ErrStaleAssignment) {
		t.Fatalf("stale assignment permit at router: want ErrStaleAssignment, got %v", err)
	}
}

func TestRouterDefaultDoesNotRetainObservedPayloads(t *testing.T) {
	clk := newTestClock(time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC))
	_, policy, bindingA, _ := setupTwoParticles(t, clk)

	forwarder := funcForwarder{
		fn: func(_ context.Context, assign Assignment, req EncryptedEnvelope) (EncryptedReply, error) {
			return EncryptedReply{
				ParticleID:   assign.ParticleID,
				AssignmentID: assign.AssignmentID,
				Generation:   assign.Generation,
				Ciphertext:   append([]byte("reply:"), req.Ciphertext...),
			}, nil
		},
	}

	router, err := NewRouter(
		policy.PublicKey(),
		policy,
		forwarder,
		RouterLimits{},
		WithRouterClock(clk.Now),
	)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	permitA, err := policy.IssuePermit(context.Background(), PermitRequest{
		Viewer:        "u1",
		ParticleID:    bindingA.ParticleID,
		SessionID:     "sess-default-obs",
		Operation:     "query",
		RequestDigest: "sha256:def1",
		Seq:           1,
		TTL:           10 * time.Second,
	})
	if err != nil {
		t.Fatalf("IssuePermit: %v", err)
	}
	if _, err := router.Route(context.Background(), EncryptedEnvelope{
		Permit:     permitA,
		Ciphertext: []byte("opaque-ciphertext"),
	}); err != nil {
		t.Fatalf("Route: %v", err)
	}
	if got := router.InspectObservedPayloads(); len(got) != 0 {
		t.Fatalf("default Router retained %d observed payloads, want 0", len(got))
	}
}

func TestRouterByteLimitCountsReplyBytes(t *testing.T) {
	clk := newTestClock(time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC))
	_, policy, bindingA, _ := setupTwoParticles(t, clk)

	largeReply := bytes.Repeat([]byte("R"), 400)
	forwarder := funcForwarder{
		fn: func(_ context.Context, assign Assignment, _ EncryptedEnvelope) (EncryptedReply, error) {
			return EncryptedReply{
				ParticleID:   assign.ParticleID,
				AssignmentID: assign.AssignmentID,
				Generation:   assign.Generation,
				Ciphertext:   largeReply,
			}, nil
		},
	}

	router, err := NewRouter(
		policy.PublicKey(),
		policy,
		forwarder,
		RouterLimits{
			MaxConcurrentPerParticle:        4,
			MaxCiphertextBytes:              1024,
			MaxBytesPerSecPerParticle:       500,
			MaxRequestsPerWindowPerParticle: 64,
			RateWindow:                      time.Second,
		},
		WithRouterClock(clk.Now),
	)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	permit, err := policy.IssuePermit(context.Background(), PermitRequest{
		Viewer:        "u1",
		ParticleID:    bindingA.ParticleID,
		SessionID:     "sess-reply-cap",
		Operation:     "read",
		RequestDigest: "sha256:rc1",
		Seq:           1,
		TTL:           10 * time.Second,
	})
	if err != nil {
		t.Fatalf("IssuePermit: %v", err)
	}

	// First tiny request (10B) + large reply (400B) = 410B <= 500B succeeds.
	if _, err := router.Route(context.Background(), EncryptedEnvelope{
		Permit:     permit,
		Ciphertext: bytes.Repeat([]byte("q"), 10),
	}); err != nil {
		t.Fatalf("first Route: %v", err)
	}

	// Second tiny request (10B -> 420B admitted) + large reply (400B -> 820B > 500B) MUST fail with ErrRateLimitExceeded!
	if _, err := router.Route(context.Background(), EncryptedEnvelope{
		Permit:     permit,
		Ciphertext: bytes.Repeat([]byte("q"), 10),
	}); !errors.Is(err, ErrRateLimitExceeded) {
		t.Fatalf("second Route exceeding reply byte budget: got %v, want ErrRateLimitExceeded", err)
	}
}
