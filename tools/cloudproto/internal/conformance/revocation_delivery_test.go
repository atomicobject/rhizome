package conformance_test

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/confidential"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/controlplane"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerclient"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/testcli"
)

func startRealPooledGuestWithGate(
	t *testing.T,
	routerPriv ed25519.PrivateKey,
	policyPub ed25519.PublicKey,
	deliveryGatePub *ecdh.PublicKey,
	bundleDigest string,
	nowFn func() time.Time,
) (*readerclient.Client, *wireTap) {
	t.Helper()
	rec := newInProcessTestRecipient(t)
	pg, err := confidential.NewPooledGuest(confidential.PooledGuestConfig{
		Issuer:             routerPriv.Public().(ed25519.PublicKey),
		PolicySigner:       policyPub,
		DeliveryGatePubKey: deliveryGatePub,
		BundleDigest:       bundleDigest,
		Recipient:          rec,
		TmpDir:             t.TempDir(),
		VerifyScratch:      func(string) error { return nil },
		Now:                nowFn,
	})
	if err != nil {
		t.Fatalf("NewPooledGuest: %v", err)
	}
	guestConn, clientConn := net.Pipe()
	tap := newWireTap(clientConn)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = pg.ServeStdio(ctx, guestConn, guestConn)
		_ = guestConn.Close()
	}()

	t.Cleanup(func() {
		cancel()
		_ = tap.Close()
		_ = guestConn.Close()
		<-done
		_ = pg.Close()
	})

	guest, err := readerclient.New(context.Background(), tap, routerPriv)
	if err != nil {
		t.Fatalf("readerclient.New over real PooledGuest: %v", err)
	}
	t.Cleanup(func() { _ = guest.Close() })
	return guest.(*readerclient.Client), tap
}

type goBrowserSession struct {
	sessionID    string
	bundleDigest string
	binding      readerwire.SessionBinding
	keys         readerwire.E2ESessionKeys
}

func establishGoBrowserSession(t *testing.T, client *readerclient.Client, sessionID string) goBrowserSession {
	t.Helper()
	browserECDH, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("ecdh keygen: %v", err)
	}
	var browserNonce [readerwire.E2ENonceSize]byte
	if _, err := rand.Read(browserNonce[:]); err != nil {
		t.Fatalf("browser nonce: %v", err)
	}
	hsResp, err := client.E2EHandshake(context.Background(), readerclient.E2EHandshakeRequest{
		E2ESessionID:   sessionID,
		BrowserNonce:   base64.StdEncoding.EncodeToString(browserNonce[:]),
		BrowserECDHPub: base64.StdEncoding.EncodeToString(browserECDH.PublicKey().Bytes()),
	}, noopAuthorize)
	if err != nil {
		t.Fatalf("E2EHandshake(%s): %v", sessionID, err)
	}
	vmNonceSlice, err := readerwire.DecodeBase64Exact(hsResp.VMNonce, readerwire.E2ENonceSize)
	if err != nil {
		t.Fatalf("decode vm_nonce: %v", err)
	}
	vmECDHBytes, err := readerwire.DecodeBase64Exact(hsResp.VMECDHPub, readerwire.E2EP256PublicKeySize)
	if err != nil {
		t.Fatalf("decode vm_ecdh_pub: %v", err)
	}
	vmSignBytes, err := readerwire.DecodeBase64Exact(hsResp.VMSignPub, readerwire.E2EP256PublicKeySize)
	if err != nil {
		t.Fatalf("decode vm_sign_pub: %v", err)
	}
	sigBytes, err := readerwire.DecodeBase64Exact(hsResp.Signature, readerwire.E2EP256SignatureSize)
	if err != nil {
		t.Fatalf("decode handshake sig: %v", err)
	}
	if !bytes.Equal(vmSignBytes, client.E2EPublicKey()) {
		t.Fatal("handshake vm_sign_pub does not match attested VM key")
	}

	var vmNonce [readerwire.E2ENonceSize]byte
	copy(vmNonce[:], vmNonceSlice)
	binding := client.Binding()
	bundleDigest := client.BundleDigest()

	transcript := readerwire.E2EHandshakeTranscript(readerwire.E2EHandshakeParams{
		Vault:          binding.Vault,
		Revision:       binding.Revision,
		Lease:          binding.Lease,
		Generation:     binding.Generation,
		BundleDigest:   bundleDigest,
		E2ESessionID:   sessionID,
		BrowserNonce:   browserNonce,
		VMNonce:        vmNonce,
		BrowserECDHPub: browserECDH.PublicKey().Bytes(),
		VMECDHPub:      vmECDHBytes,
		VMSignPub:      vmSignBytes,
	})
	vmPubParsed, err := readerwire.ParseP256PublicKeyRaw(vmSignBytes)
	if err != nil {
		t.Fatalf("ParseP256PublicKeyRaw: %v", err)
	}
	if !readerwire.VerifyP256Raw(vmPubParsed, transcript, sigBytes) {
		t.Fatal("VM handshake ECDSA P-256 signature invalid")
	}
	vmECDHPub, err := readerwire.ParseP256ECDHPublicKeyRaw(vmECDHBytes)
	if err != nil {
		t.Fatalf("ParseP256ECDHPublicKeyRaw: %v", err)
	}
	shared, err := browserECDH.ECDH(vmECDHPub)
	if err != nil {
		t.Fatalf("ECDH: %v", err)
	}
	keys, err := readerwire.DeriveE2ESessionKeys(shared, transcript)
	if err != nil {
		t.Fatalf("DeriveE2ESessionKeys: %v", err)
	}
	return goBrowserSession{
		sessionID:    sessionID,
		bundleDigest: bundleDigest,
		binding:      binding,
		keys:         keys,
	}
}

func (s goBrowserSession) sealRequest(
	t *testing.T,
	policyPriv ed25519.PrivateKey,
	viewer string,
	seq uint64,
	op, value string,
	sealResp bool,
	issuedAt, expiresAt time.Time,
) (readerclient.E2ERelayRequest, [32]byte, [readerwire.E2ERequestNonceSize]byte) {
	t.Helper()
	var reqNonce [readerwire.E2ERequestNonceSize]byte
	if _, err := rand.Read(reqNonce[:]); err != nil {
		t.Fatalf("reqNonce: %v", err)
	}
	digest := readerwire.E2ERequestDigest(op, value, reqNonce)
	permit := readerwire.SignE2EPermit(policyPriv, readerwire.E2EPermitParams{
		Vault:         s.binding.Vault,
		Revision:      s.binding.Revision,
		Lease:         s.binding.Lease,
		Generation:    s.binding.Generation,
		Viewer:        viewer,
		E2ESessionID:  s.sessionID,
		Operation:     op,
		RequestDigest: digest,
		Seq:           seq,
		RequestNonce:  reqNonce,
		IssuedAtMS:    issuedAt.UnixMilli(),
		ExpiresAtMS:   expiresAt.UnixMilli(),
	})
	inner, err := json.Marshal(map[string]any{
		"permit":        permit,
		"value":         value,
		"seal_response": sealResp,
	})
	if err != nil {
		t.Fatalf("marshal inner request: %v", err)
	}
	ct, err := readerwire.SealAESGCM(
		s.keys.B2GKey,
		readerwire.DeriveE2ENonce(s.keys.B2GIV, readerwire.DirE2EB2G, seq),
		inner,
		readerwire.E2ERequestAAD(s.binding.Vault, s.binding.Revision, s.binding.Lease, s.binding.Generation, s.sessionID, s.bundleDigest, seq),
	)
	if err != nil {
		t.Fatalf("SealAESGCM: %v", err)
	}
	return readerclient.E2ERelayRequest{
		E2ESessionID: s.sessionID,
		Seq:          seq,
		Ciphertext:   base64.StdEncoding.EncodeToString(ct),
	}, digest, reqNonce
}

func (s goBrowserSession) openResponse(
	seq uint64,
	reqDigest [32]byte,
	reqNonce [readerwire.E2ERequestNonceSize]byte,
	resp readerclient.E2ERelayResponse,
) ([]byte, error) {
	rawCT, err := readerwire.DecodeBase64Strict(resp.Ciphertext, readerclient.MaxReplyFrameBytes)
	if err != nil {
		return nil, err
	}
	var rawWK []byte
	if resp.WrappedKey != "" {
		rawWK, err = readerwire.DecodeBase64Strict(resp.WrappedKey, 1024)
		if err != nil {
			return nil, err
		}
	}
	respAAD := readerwire.E2EResponseAAD(s.binding.Vault, s.binding.Revision, s.binding.Lease, s.binding.Generation, s.sessionID, s.bundleDigest, seq, reqDigest, reqNonce)
	respKeyAAD := readerwire.E2EResponseKeyAAD(s.binding.Vault, s.binding.Revision, s.binding.Lease, s.binding.Generation, s.sessionID, s.bundleDigest, seq, reqDigest, reqNonce)
	return readerwire.OpenE2EResponse(s.keys.G2BKey, s.keys.G2BIV, seq, respAAD, respKeyAAD, rawCT, rawWK)
}

// TestConformance_RevocationAndDelivery_DualCheckAtomicGateAndSpliceRejection maps
// RevocationAndDelivery.tla onto PolicyService (with a compromised always-allow
// external Lambda authorizer), DeliveryGate, Router, and real confidential.PooledGuest
// + readerclient.Client instances for Particles A and B.
func TestConformance_RevocationAndDelivery_DualCheckAtomicGateAndSpliceRejection(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	clk := newFakeClock(time.Date(2026, 6, 5, 12, 0, 0, 0, time.UTC))

	// Distinct control-plane identities: ReleaseAuthority, PolicyService, Router v2 channel.
	releaseAuth, err := controlplane.NewReleaseAuthority("owner-sec")
	if err != nil {
		t.Fatalf("NewReleaseAuthority: %v", err)
	}
	policyPub, policyPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("policy keygen: %v", err)
	}
	_, routerPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("router keygen: %v", err)
	}
	// DeliveryGate P-256 private key held ONLY by DeliveryGate (never Router, Client, or browser).
	gatePriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("gate keygen: %v", err)
	}

	// Wire a COMPROMISED external Lambda authorizer that ALWAYS returns allow=true!
	forgedAlwaysAllowLambda := func(context.Context, controlplane.ViewerID, controlplane.ParticleID, string) (bool, error) {
		return true, nil
	}
	policy, err := controlplane.NewPolicyService(
		releaseAuth.PublicKey(),
		controlplane.WithClock(clk.Now),
		controlplane.WithPolicySignerKey(policyPriv),
		controlplane.WithExternalAuthorizer(forgedAlwaysAllowLambda),
	)
	if err != nil {
		t.Fatalf("NewPolicyService: %v", err)
	}
	gate := policy.NewDeliveryGate()

	// Build two real encrypted snapshots and start two real confidential.PooledGuest VMs
	// (Particle A and Particle B).
	cli := testcli.Resolve(t)
	keyA, ctA, probesA := buildTestSnapshot(t, cli, "alpha", "r1", 3)
	keyB, ctB, probesB := buildTestSnapshot(t, cli, "beta", "r1", 2)

	const (
		particleA = controlplane.ParticleID("alpha")
		particleB = controlplane.ParticleID("beta")
		bundleA   = "sha256:bundle-alpha-rev-test"
		bundleB   = "sha256:bundle-beta-rev-test"
	)

	regParticle := func(pid controlplane.ParticleID, bundle string, assign controlplane.AssignmentID, viewers []controlplane.ViewerID) {
		b := controlplane.ParticleBinding{
			ParticleID:    pid,
			KeyARN:        "arn:aws:kms:us-east-1:444444444444:key/" + string(pid),
			DBBinding:     "s3://state/" + string(pid),
			BrowserOrigin: "https://" + string(pid) + ".particles.example",
		}
		app, err := releaseAuth.SignRelease(controlplane.ReleaseTuple{
			ParticleID:    pid,
			BundleDigest:  controlplane.BundleDigest(bundle),
			Capabilities:  []controlplane.Capability{controlplane.CapReadDB},
			KeyARN:        b.KeyARN,
			DBBinding:     b.DBBinding,
			BrowserOrigin: b.BrowserOrigin,
		}, clk.Now())
		if err != nil {
			t.Fatalf("SignRelease(%s): %v", pid, err)
		}
		if err := policy.RegisterParticle(b, app, []controlplane.Capability{controlplane.CapReadDB}, viewers, assign); err != nil {
			t.Fatalf("RegisterParticle(%s): %v", pid, err)
		}
	}
	regParticle(particleA, bundleA, "lease-a-1", []controlplane.ViewerID{"u1", "u2"})
	regParticle(particleB, bundleB, "lease-b-1", []controlplane.ViewerID{"u1", "u2"})

	guestA, _ := startRealPooledGuestWithGate(t, routerPriv, policyPub, gatePriv.PublicKey(), bundleA, clk.Now)
	if err := guestA.Open(ctx, makeHostedAssignment("run-a", "alpha", "r1", "lease-a-1", 1, keyA, ctA), noopAuthorize); err != nil {
		t.Fatalf("guestA.Open: %v", err)
	}
	guestB, _ := startRealPooledGuestWithGate(t, routerPriv, policyPub, gatePriv.PublicKey(), bundleB, clk.Now)
	if err := guestB.Open(ctx, makeHostedAssignment("run-b", "beta", "r1", "lease-b-1", 1, keyB, ctB), noopAuthorize); err != nil {
		t.Fatalf("guestB.Open: %v", err)
	}

	clients := map[controlplane.ParticleID]*readerclient.Client{
		particleA: guestA,
		particleB: guestB,
	}

	router, err := controlplane.NewRouter(
		policy.PublicKey(),
		policy,
		forwarderFunc(func(fCtx context.Context, assign controlplane.Assignment, env controlplane.EncryptedEnvelope) (controlplane.EncryptedReply, error) {
			var relayReq readerclient.E2ERelayRequest
			if err := json.Unmarshal(env.Ciphertext, &relayReq); err != nil {
				return controlplane.EncryptedReply{}, err
			}
			c := clients[assign.ParticleID]
			if c == nil {
				return controlplane.EncryptedReply{}, controlplane.ErrParticleNotFound
			}
			relayResp, err := c.E2ERelay(fCtx, relayReq, noopAuthorize)
			if err != nil {
				return controlplane.EncryptedReply{}, err
			}
			rawResp, err := json.Marshal(relayResp)
			if err != nil {
				return controlplane.EncryptedReply{}, err
			}
			return controlplane.EncryptedReply{
				ParticleID:   assign.ParticleID,
				AssignmentID: assign.AssignmentID,
				Generation:   assign.Generation,
				Ciphertext:   rawResp,
			}, nil
		}),
		controlplane.RouterLimits{},
		controlplane.WithRouterClock(clk.Now),
	)
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	sessU1A := establishGoBrowserSession(t, guestA, "u1-sess-a")
	sessU2A := establishGoBrowserSession(t, guestA, "u2-sess-a")
	sessU2B := establishGoBrowserSession(t, guestB, "u2-sess-b")

	// Helper running the full browser -> PolicyService -> Router -> PooledGuest -> DeliveryGate pipeline.
	routeAndGate := func(
		t *testing.T,
		sess goBrowserSession,
		particle controlplane.ParticleID,
		viewer controlplane.ViewerID,
		seq uint64,
		op, value string,
		sealResp bool,
		beforeGate func(rawWireResp readerclient.E2ERelayResponse),
	) (readerclient.E2ERelayResponse, [32]byte, [readerwire.E2ERequestNonceSize]byte, error) {
		t.Helper()
		relayReq, digest, reqNonce := sess.sealRequest(t, policyPriv, string(viewer), seq, op, value, sealResp, clk.Now().Add(-time.Second), clk.Now().Add(20*time.Second))
		permit, err := policy.IssuePermit(ctx, controlplane.PermitRequest{
			Viewer:        viewer,
			ParticleID:    particle,
			SessionID:     sess.sessionID,
			Operation:     op,
			RequestDigest: hex.EncodeToString(digest[:]),
			Seq:           seq,
			TTL:           20 * time.Second,
		})
		if err != nil {
			return readerclient.E2ERelayResponse{}, digest, reqNonce, err
		}
		wireReq, err := json.Marshal(relayReq)
		if err != nil {
			t.Fatalf("marshal relayReq: %v", err)
		}
		replyEnv, err := router.Route(ctx, controlplane.EncryptedEnvelope{
			Permit:     permit,
			Ciphertext: wireReq,
		})
		if err != nil {
			return readerclient.E2ERelayResponse{}, digest, reqNonce, err
		}
		var relayResp readerclient.E2ERelayResponse
		if err := json.Unmarshal(replyEnv.Ciphertext, &relayResp); err != nil {
			t.Fatalf("unmarshal relayResp: %v", err)
		}

		if beforeGate != nil {
			beforeGate(relayResp)
		}

		if sealResp {
			gateWrappedRaw, decErr := readerwire.DecodeBase64Strict(relayResp.WrappedKey, 1024)
			if decErr != nil {
				t.Fatalf("decode gate wrapped_key: %v", decErr)
			}
			respKeyAAD := readerwire.E2EResponseKeyAAD(
				sess.binding.Vault,
				sess.binding.Revision,
				sess.binding.Lease,
				sess.binding.Generation,
				sess.sessionID,
				sess.bundleDigest,
				seq,
				digest,
				reqNonce,
			)
			// Gate the per-response wrapped_key release atomically under PolicyService.mu,
			// stripping the outer DeliveryGate ECDH layer ONLY if live authorization succeeds.
			releasedWK, gateErr := gate.ReleaseDecryptionKey(
				viewer,
				particle,
				replyEnv.AssignmentID,
				replyEnv.Generation,
				permit,
				gateWrappedRaw,
				func(wrapped []byte) ([]byte, error) {
					return readerwire.OpenForDeliveryGate(gatePriv, respKeyAAD, wrapped)
				},
			)
			if gateErr != nil {
				// Revoked/stale/expired: withhold wrapped_key completely!
				relayResp.WrappedKey = ""
				return relayResp, digest, reqNonce, gateErr
			}
			relayResp.WrappedKey = base64.StdEncoding.EncodeToString(releasedWK)
			return relayResp, digest, reqNonce, nil
		}

		var released readerclient.E2ERelayResponse
		gateErr := gate.Deliver(viewer, particle, replyEnv.AssignmentID, replyEnv.Generation, permit, func() error {
			released = relayResp
			return nil
		})
		return released, digest, reqNonce, gateErr
	}

	// 1. Revoke u1 in-flight AFTER VM produces sealed reply, BEFORE DeliveryGate releases wrapped_key.
	//    Proves: NoDeliveryToRevokedViewer (defeats split-send gap AND hostile relay bypass!).
	var capturedU1Raw readerclient.E2ERelayResponse
	respU1Revoked, dU1, nU1, err := routeAndGate(t, sessU1A, particleA, "u1", 1, readerwire.ActionSearch, probesA[0].query, true, func(raw readerclient.E2ERelayResponse) {
		capturedU1Raw = raw
		if revErr := policy.RevokeViewer(particleA, "u1"); revErr != nil {
			t.Fatalf("RevokeViewer(u1): %v", revErr)
		}
	})
	if !errors.Is(err, controlplane.ErrViewerRevoked) {
		t.Fatalf("post-dispatch/pre-delivery revocation: got %v, want ErrViewerRevoked", err)
	}
	if respU1Revoked.WrappedKey != "" {
		t.Fatalf("revoked viewer received wrapped_key: %q", respU1Revoked.WrappedKey)
	}
	if capturedU1Raw.Ciphertext == "" || capturedU1Raw.WrappedKey == "" {
		t.Fatalf("expected hostile relay to capture full wire {ciphertext, gate_wrapped_key}: %+v", capturedU1Raw)
	}
	// Even if a hostile relay bypasses DeliveryGate and hands the FULL captured wire
	// {ciphertext, gate_wrapped_key} directly to revoked viewer u1, u1 CANNOT decrypt it!
	if _, decErr := sessU1A.openResponse(1, dU1, nU1, capturedU1Raw); decErr == nil {
		t.Fatal("revoked viewer decrypted raw captured {ciphertext, gate_wrapped_key} bypassing DeliveryGate")
	}
	// And without wrapped_key, u1 CANNOT decrypt it either!
	if _, decErr := sessU1A.openResponse(1, dU1, nU1, respU1Revoked); decErr == nil {
		t.Fatal("revoked viewer decrypted sealed response without wrapped_key")
	}

	// 2. Forged always-allow Lambda alone CANNOT authorize revoked viewer u1
	//    (ForgedLambdaCannotAuthorize).
	if _, _, _, err := routeAndGate(t, sessU1A, particleA, "u1", 2, readerwire.ActionSearch, probesA[0].query, true, nil); !errors.Is(err, controlplane.ErrUnauthorized) {
		t.Fatalf("forged always-allow Lambda admitted revoked viewer u1: got %v, want ErrUnauthorized", err)
	}

	// 3. Authorized peer u2 continues reading unimpeded after u1's revocation
	//    (CoverRevocationAndPeerSurvival).
	respU2Search, dU2S, nU2S, err := routeAndGate(t, sessU2A, particleA, "u2", 1, readerwire.ActionSearch, probesA[0].query, true, nil)
	if err != nil {
		t.Fatalf("authorized peer u2 search failed after u1 revoked: %v", err)
	}
	plainSearch, err := sessU2A.openResponse(1, dU2S, nU2S, respU2Search)
	if err != nil {
		t.Fatalf("u2 decrypt search reply: %v", err)
	}
	var searchOut struct {
		OK  bool     `json:"ok"`
		IDs []string `json:"ids"`
	}
	if err := json.Unmarshal(plainSearch, &searchOut); err != nil || !searchOut.OK || len(searchOut.IDs) != 1 {
		t.Fatalf("unexpected u2 search reply: %s (err=%v)", string(plainSearch), err)
	}
	respU2Read, dU2R, nU2R, err := routeAndGate(t, sessU2A, particleA, "u2", 2, readerwire.ActionRead, searchOut.IDs[0], true, nil)
	if err != nil {
		t.Fatalf("authorized peer u2 read failed: %v", err)
	}
	plainRead, err := sessU2A.openResponse(2, dU2R, nU2R, respU2Read)
	if err != nil {
		t.Fatalf("u2 decrypt read reply: %v", err)
	}
	var readOut struct {
		OK   bool   `json:"ok"`
		Body string `json:"body"`
	}
	if err := json.Unmarshal(plainRead, &readOut); err != nil || !readOut.OK {
		t.Fatalf("unexpected u2 read reply: %s", string(plainRead))
	}
	gotNote, err := base64.StdEncoding.DecodeString(readOut.Body)
	if err != nil || !bytes.Equal(gotNote, probesA[0].body) {
		t.Fatalf("u2 decrypted note mismatch: err=%v len=%d want=%d", err, len(gotNote), len(probesA[0].body))
	}

	// 4. Splicing a genuine encrypted reply from request 1 onto request 2, OR from
	//    Particle B onto Particle A, fails AEAD authentication (NoMismatchedOrForgedReply).
	// 4a. Splice reply from seq=1 (search) onto seq=2 (read) on same Particle A session.
	if _, err := sessU2A.openResponse(2, dU2R, nU2R, respU2Search); err == nil {
		t.Fatal("splicing genuine reply from req 1 onto req 2 succeeded; want AEAD auth failure")
	}
	// 4b. Obtain genuine sealed reply from Particle B and splice it onto Particle A.
	respU2B, _, _, err := routeAndGate(t, sessU2B, particleB, "u2", 1, readerwire.ActionSearch, probesB[0].query, true, nil)
	if err != nil {
		t.Fatalf("Particle B genuine search failed: %v", err)
	}
	if _, err := sessU2A.openResponse(1, dU2S, nU2S, respU2B); err == nil {
		t.Fatal("splicing genuine reply from Particle B onto Particle A succeeded; want AEAD auth failure")
	}

	// 5. Concurrent revocation racing against DeliveryGate is serialized atomically
	//    under -race (NoDeliveryToRevokedViewer — zero deliveries observed after revoke).
	t.Run("concurrent_revocation_race_serialized_atomically", func(t *testing.T) {
		for round := range 20 {
			viewer := controlplane.ViewerID(fmt.Sprintf("racer-%d", round))
			if err := policy.GrantViewer(particleA, viewer); err != nil {
				t.Fatalf("GrantViewer(%s): %v", viewer, err)
			}
			permit, err := policy.IssuePermit(ctx, controlplane.PermitRequest{
				Viewer:        viewer,
				ParticleID:    particleA,
				SessionID:     "race-sess",
				Operation:     "read",
				RequestDigest: fmt.Sprintf("race-digest-%d", round),
				Seq:           uint64(round + 1),
				TTL:           20 * time.Second,
			})
			if err != nil {
				t.Fatalf("IssuePermit(%s): %v", viewer, err)
			}

			var (
				revokedDone     atomic.Bool
				deliveredAfter  atomic.Bool
				deliveredBefore atomic.Bool
				startGate       = make(chan struct{})
				wg              sync.WaitGroup
			)
			wg.Add(2)
			go func() {
				defer wg.Done()
				<-startGate
				if err := policy.RevokeViewer(particleA, viewer); err != nil {
					t.Errorf("RevokeViewer: %v", err)
				}
				revokedDone.Store(true)
			}()
			go func() {
				defer wg.Done()
				<-startGate
				key, err := gate.ReleaseDecryptionKey(
					viewer,
					particleA,
					permit.AssignmentID,
					permit.Generation,
					permit,
					[]byte("wrapped-response-dek"),
					func(w []byte) ([]byte, error) {
						// Inside PolicyService.mu: viewer MUST still be authorized at this exact linearization point.
						if revokedDone.Load() {
							deliveredAfter.Store(true)
						}
						return w, nil
					},
				)
				if err == nil {
					if len(key) == 0 {
						t.Errorf("expected non-empty key on successful delivery")
					}
					deliveredBefore.Store(true)
				} else if !errors.Is(err, controlplane.ErrViewerRevoked) {
					t.Errorf("unexpected DeliveryGate error: %v", err)
				} else if len(key) != 0 {
					t.Errorf("revoked viewer received key material")
				}
			}()
			close(startGate)
			wg.Wait()

			if deliveredAfter.Load() {
				t.Fatalf("round %d: delivery linearized AFTER revocation completed", round)
			}
			// After race completes, any subsequent delivery attempt MUST fail with ErrViewerRevoked or ErrPermitReplayed.
			if _, err := gate.ReleaseDecryptionKey(
				viewer,
				particleA,
				permit.AssignmentID,
				permit.Generation,
				permit,
				[]byte("wrapped-response-dek"),
				func(w []byte) ([]byte, error) { return w, nil },
			); err == nil {
				t.Fatalf("round %d: post-revocation delivery unexpectedly succeeded (deliveredBefore=%v)", round, deliveredBefore.Load())
			}
		}
	})

	// 6. Expired permit is rejected at BOTH Router and inside PooledGuest (NoExpiredDelivery).
	t.Run("expired_permit_rejected_at_router_and_guest", func(t *testing.T) {
		relayReq, dExp, nExp := sessU2A.sealRequest(
			t, policyPriv, "u2", 3,
			readerwire.ActionSearch, probesA[1].query, true,
			clk.Now().Add(-2*time.Second), clk.Now().Add(5*time.Second),
		)
		outerPermit, err := policy.IssuePermit(ctx, controlplane.PermitRequest{
			Viewer:        "u2",
			ParticleID:    particleA,
			SessionID:     sessU2A.sessionID,
			Operation:     readerwire.ActionSearch,
			RequestDigest: hex.EncodeToString(dExp[:]),
			Seq:           3,
			TTL:           5 * time.Second,
		})
		if err != nil {
			t.Fatalf("IssuePermit(exp): %v", err)
		}

		// Advance clock past permit expiry (both PolicyService/Router and PooledGuest use clk.Now).
		clk.Advance(10 * time.Second)

		// 6a. Router rejects expired outer AccessPermit with ErrPermitExpired.
		wireReq, _ := json.Marshal(relayReq)
		if _, err := router.Route(ctx, controlplane.EncryptedEnvelope{
			Permit:     outerPermit,
			Ciphertext: wireReq,
		}); !errors.Is(err, controlplane.ErrPermitExpired) {
			t.Fatalf("Router with expired permit: got %v, want ErrPermitExpired", err)
		}

		// 6b. Even if a compromised router bypasses its own check and forwards directly to
		//     PooledGuest, PooledGuest independently rejects the expired E2EPermit with grant_expired!
		guestResp, err := guestA.E2ERelay(ctx, relayReq, noopAuthorize)
		if err != nil {
			t.Fatalf("direct E2ERelay for expired guest check: %v", err)
		}
		if guestResp.WrappedKey == "" {
			t.Fatalf("expected gate-wrapped key on gated guest error reply: %+v", guestResp)
		}
		gateWK, err := readerwire.DecodeBase64Strict(guestResp.WrappedKey, 1024)
		if err != nil {
			t.Fatalf("decode expired gate wrapped_key: %v", err)
		}
		expKeyAAD := readerwire.E2EResponseKeyAAD(
			sessU2A.binding.Vault, sessU2A.binding.Revision, sessU2A.binding.Lease,
			sessU2A.binding.Generation, sessU2A.sessionID, sessU2A.bundleDigest, 3, dExp, nExp,
		)
		browserWK, err := readerwire.OpenForDeliveryGate(gatePriv, expKeyAAD, gateWK)
		if err != nil {
			t.Fatalf("OpenForDeliveryGate expired reply: %v", err)
		}
		guestResp.WrappedKey = base64.StdEncoding.EncodeToString(browserWK)
		plainExp, err := sessU2A.openResponse(3, dExp, nExp, guestResp)
		if err != nil {
			t.Fatalf("decrypt guest grant_expired reply: %v", err)
		}
		var errReply struct {
			OK   bool   `json:"ok"`
			Code string `json:"code"`
		}
		if err := json.Unmarshal(plainExp, &errReply); err != nil || errReply.OK || errReply.Code != readerwire.CodeGrantExpired {
			t.Fatalf("expected guest grant_expired reply, got: %s", string(plainExp))
		}
	})

	// 7. Advancing assignment / VM move rejects in-flight replies from stale assignment
	//    (NoDeliveryFromStaleAssignment).
	_, _, _, err = routeAndGate(t, sessU2A, particleA, "u2", 4, readerwire.ActionSearch, probesA[1].query, true, func(readerclient.E2ERelayResponse) {
		if _, moveErr := policy.AdvanceAssignment(particleA, "lease-a-2"); moveErr != nil {
			t.Fatalf("AdvanceAssignment: %v", moveErr)
		}
	})
	if !errors.Is(err, controlplane.ErrStaleAssignment) {
		t.Fatalf("in-flight reply after AdvanceAssignment: got %v, want ErrStaleAssignment", err)
	}

	// 8. A viewer CANNOT opt out of delivery-gate sealing by sending seal_response=false
	//    to a guest configured with DeliveryGatePubKey, and an ungated guest refuses seal_response=true.
	t.Run("delivery_gate_mode_cannot_be_bypassed_by_viewer", func(t *testing.T) {
		optOutReq, _, _ := sessU2A.sealRequest(
			t, policyPriv, "u2", 5,
			readerwire.ActionSearch, probesA[0].query, false,
			clk.Now().Add(-time.Second), clk.Now().Add(20*time.Second),
		)
		if resp, err := guestA.E2ERelay(ctx, optOutReq, noopAuthorize); !errors.Is(err, readerclient.ErrAuthentication) || resp.Ciphertext != "" || resp.WrappedKey != "" {
			t.Fatalf("gated guest accepted seal_response=false: resp=%+v err=%v, want ErrAuthentication", resp, err)
		}

		ungatedGuest, _ := startRealPooledGuest(t, routerPriv, policyPub, bundleA, clk.Now)
		if err := ungatedGuest.Open(ctx, makeHostedAssignment("run-ungated", "alpha", "r1", "lease-ungated-1", 1, keyA, ctA), noopAuthorize); err != nil {
			t.Fatalf("ungatedGuest.Open: %v", err)
		}
		sessUngated := establishGoBrowserSession(t, ungatedGuest, "u2-sess-ungated")
		sealedReq, _, _ := sessUngated.sealRequest(
			t, policyPriv, "u2", 1,
			readerwire.ActionSearch, probesA[0].query, true,
			clk.Now().Add(-time.Second), clk.Now().Add(20*time.Second),
		)
		if resp, err := ungatedGuest.E2ERelay(ctx, sealedReq, noopAuthorize); !errors.Is(err, readerclient.ErrAuthentication) || resp.WrappedKey != "" {
			t.Fatalf("ungated guest sealed E2ERelay: resp=%+v err=%v, want ErrAuthentication with empty WrappedKey", resp, err)
		}
	})
}
