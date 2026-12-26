package readerclient

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/confidential"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
)

func startRealE2EGuest(
	t *testing.T,
	issuerPriv ed25519.PrivateKey,
	policyPub ed25519.PublicKey,
	deliveryGatePub *ecdh.PublicKey,
	bundleDigest string,
	onC2G func([]byte, bool) ([][]byte, bool),
	onG2C func([]byte) ([][]byte, bool),
) (*Client, *maliciousRelayProxy) {
	t.Helper()
	rec := newInProcessTestRecipient(t)
	pg, err := confidential.NewPooledGuest(confidential.PooledGuestConfig{
		Issuer:             issuerPriv.Public().(ed25519.PublicKey),
		PolicySigner:       policyPub,
		DeliveryGatePubKey: deliveryGatePub,
		BundleDigest:       bundleDigest,
		Recipient:          rec,
		TmpDir:             t.TempDir(),
		VerifyScratch:      func(string) error { return nil },
	})
	if err != nil {
		t.Fatalf("NewPooledGuest: %v", err)
	}
	guestConn, relayConn := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = pg.ServeStdio(ctx, guestConn, guestConn)
		_ = guestConn.Close()
	}()
	proxy := startMaliciousRelayProxy(relayConn, onC2G, onG2C)
	t.Cleanup(func() {
		cancel()
		proxy.close()
		_ = guestConn.Close()
		<-done
		_ = pg.Close()
	})
	guest, err := New(context.Background(), proxy.clientStream, issuerPriv)
	if err != nil {
		t.Fatalf("New over real pooled guest: %v", err)
	}
	t.Cleanup(func() { _ = guest.Close() })
	return guest.(*Client), proxy
}

func TestE2ERelayIdentityGuardsAndRevocationAtDelivery(t *testing.T) {
	t.Parallel()
	_, routerPriv, _ := testSignerAndKey(t)
	policyPub, policyPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	gatePriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cli := buildTestCLI(t)
	vaultKey, ct, probes := buildTestSnapshot(t, cli, "alpha", "r1", 4)
	bundleDigest := "sha256:bundle-alpha-test"

	t.Run("tampered e2e_public_key in assign response is rejected before wrap", func(t *testing.T) {
		impostorECDSA, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		impostorRaw, _ := readerwire.MarshalP256PublicKeyRaw(&impostorECDSA.PublicKey)

		c, _ := startRealE2EGuest(t, routerPriv, policyPub, gatePriv.PublicKey(), bundleDigest, nil, func(frame []byte) ([][]byte, bool) {
			var m map[string]any
			if json.Unmarshal(frame, &m) == nil && m["op"] == readerwire.OpAssign {
				m["e2e_public_key"] = base64.StdEncoding.EncodeToString(impostorRaw)
				frame, _ = json.Marshal(m)
			}
			return [][]byte{frame}, true
		})
		a := makeAssignment("e2e-tamper", "alpha", "r1", "lease-tamper", 1, vaultKey, ct)
		a.Wrap = func(context.Context, []byte, []byte) ([]byte, error) {
			t.Fatal("wrapped vault key despite substituted e2e_public_key")
			return nil, nil
		}
		if err := c.Open(context.Background(), a, noopAuthorize); !errors.Is(err, ErrAuthentication) || c.E2EPublicKey() != nil || c.Alive() {
			t.Fatalf("substituted e2e_public_key: got %v", err)
		}
	})

	t.Run("accessors, concurrent e2e demux, handshake auth, and revocation before delivery", func(t *testing.T) {
		c, _ := startRealE2EGuest(t, routerPriv, policyPub, gatePriv.PublicKey(), bundleDigest, nil, nil)
		if c.E2EPublicKey() != nil || c.BundleDigest() != "" || c.Binding().Lease != "" {
			t.Fatal("E2E metadata must be unavailable before Open")
		}
		if err := c.Open(context.Background(), makeAssignment("e2e-run", "alpha", "r1", "lease-1", 4, vaultKey, ct), noopAuthorize); err != nil {
			t.Fatalf("Open: %v", err)
		}
		e2ePub := c.E2EPublicKey()
		if len(e2ePub) != readerwire.E2EP256PublicKeySize || c.BundleDigest() != bundleDigest {
			t.Fatalf("unexpected E2E metadata: pubLen=%d digest=%q", len(e2ePub), c.BundleDigest())
		}
		// Defensive copy check.
		e2ePub[0] ^= 0xff
		if bytes.Equal(e2ePub, c.E2EPublicKey()) {
			t.Fatal("E2EPublicKey aliased internal slice")
		}
		e2ePub[0] ^= 0xff

		binding := c.Binding()
		if binding.Vault != "alpha" || binding.Revision != "r1" || binding.Lease != "lease-1" || binding.Generation != 4 {
			t.Fatalf("unexpected binding: %+v", binding)
		}

		// Perform handshake as a Go browser client.
		browserECDH, err := ecdh.P256().GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		var browserNonce [32]byte
		_, _ = rand.Read(browserNonce[:])
		e2eSessID := "go-browser-1"

		// E2EHandshake enforces authorization callback (nil, pre-dispatch, and post-reply).
		hsReq := E2EHandshakeRequest{
			E2ESessionID:   e2eSessID,
			BrowserNonce:   base64.StdEncoding.EncodeToString(browserNonce[:]),
			BrowserECDHPub: base64.StdEncoding.EncodeToString(browserECDH.PublicKey().Bytes()),
		}
		if _, err := c.E2EHandshake(context.Background(), hsReq, nil); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("E2EHandshake(nil check): got %v, want ErrInvalidInput", err)
		}
		denied := errors.New("handshake viewer unauthorized")
		if _, err := c.E2EHandshake(context.Background(), hsReq, func(context.Context) error { return denied }); !errors.Is(err, denied) {
			t.Fatalf("E2EHandshake(pre-dispatch denied): got %v, want %v", err, denied)
		}
		hsCalls := 0
		hsPostRevoked := errors.New("viewer revoked during handshake")
		revokedReq := E2EHandshakeRequest{
			E2ESessionID:   "go-browser-revoked-post",
			BrowserNonce:   base64.StdEncoding.EncodeToString(browserNonce[:]),
			BrowserECDHPub: base64.StdEncoding.EncodeToString(browserECDH.PublicKey().Bytes()),
		}
		if respRev, err := c.E2EHandshake(context.Background(), revokedReq, func(context.Context) error {
			hsCalls++
			if hsCalls == 2 {
				return hsPostRevoked
			}
			return nil
		}); !errors.Is(err, hsPostRevoked) || respRev.Signature != "" {
			t.Fatalf("E2EHandshake(post-reply denied): resp=%+v err=%v", respRev, err)
		}

		hsResp, err := c.E2EHandshake(context.Background(), hsReq, noopAuthorize)
		if err != nil {
			t.Fatalf("E2EHandshake: %v", err)
		}
		vmNonceSlice, _ := readerwire.DecodeBase64Exact(hsResp.VMNonce, 32)
		vmECDHBytes, _ := readerwire.DecodeBase64Exact(hsResp.VMECDHPub, 65)
		vmSignBytes, _ := readerwire.DecodeBase64Exact(hsResp.VMSignPub, 65)
		sigBytes, _ := readerwire.DecodeBase64Exact(hsResp.Signature, 64)
		if !bytes.Equal(vmSignBytes, e2ePub) {
			t.Fatal("handshake vm_sign_pub does not match attested E2EPublicKey")
		}
		var vmNonce [32]byte
		copy(vmNonce[:], vmNonceSlice)
		transcript := readerwire.E2EHandshakeTranscript(readerwire.E2EHandshakeParams{
			Vault:          binding.Vault,
			Revision:       binding.Revision,
			Lease:          binding.Lease,
			Generation:     binding.Generation,
			BundleDigest:   bundleDigest,
			E2ESessionID:   e2eSessID,
			BrowserNonce:   browserNonce,
			VMNonce:        vmNonce,
			BrowserECDHPub: browserECDH.PublicKey().Bytes(),
			VMECDHPub:      vmECDHBytes,
			VMSignPub:      vmSignBytes,
		})
		vmPubParsed, _ := readerwire.ParseP256PublicKeyRaw(vmSignBytes)
		if !readerwire.VerifyP256Raw(vmPubParsed, transcript, sigBytes) {
			t.Fatal("handshake signature invalid")
		}
		vmECDHPub, _ := readerwire.ParseP256ECDHPublicKeyRaw(vmECDHBytes)
		shared, _ := browserECDH.ECDH(vmECDHPub)
		keys, err := readerwire.DeriveE2ESessionKeys(shared, transcript)
		if err != nil {
			t.Fatal(err)
		}

		makeSealedReq := func(seq uint64, op, value string, sealResp bool) (E2ERelayRequest, [32]byte, [16]byte) {
			var reqNonce [16]byte
			_, _ = rand.Read(reqNonce[:])
			digest := readerwire.E2ERequestDigest(op, value, reqNonce)
			nowMS := time.Now().UnixMilli()
			permit := readerwire.SignE2EPermit(policyPriv, readerwire.E2EPermitParams{
				Vault:         binding.Vault,
				Revision:      binding.Revision,
				Lease:         binding.Lease,
				Generation:    binding.Generation,
				Viewer:        "alice",
				E2ESessionID:  e2eSessID,
				Operation:     op,
				RequestDigest: digest,
				Seq:           seq,
				RequestNonce:  reqNonce,
				IssuedAtMS:    nowMS - 1000,
				ExpiresAtMS:   nowMS + 30_000,
			})
			inner, _ := json.Marshal(map[string]any{
				"permit":        permit,
				"value":         value,
				"seal_response": sealResp,
			})
			ctBytes, err := readerwire.SealAESGCM(
				keys.B2GKey,
				readerwire.DeriveE2ENonce(keys.B2GIV, readerwire.DirE2EB2G, seq),
				inner,
				readerwire.E2ERequestAAD(binding.Vault, binding.Revision, binding.Lease, binding.Generation, e2eSessID, bundleDigest, seq),
			)
			if err != nil {
				t.Fatal(err)
			}
			return E2ERelayRequest{
				E2ESessionID: e2eSessID,
				Seq:          seq,
				Ciphertext:   base64.StdEncoding.EncodeToString(ctBytes),
			}, digest, reqNonce
		}

		// Revocation between dispatch (call 1) and delivery (call 2) MUST withhold response + wrapped_key!
		revoked := errors.New("viewer revoked before delivery")
		calls := 0
		req1, _, _ := makeSealedReq(1, readerwire.ActionSearch, probes[0].query, true)
		resp1, err := c.E2ERelay(context.Background(), req1, func(context.Context) error {
			calls++
			if calls == 2 {
				return revoked
			}
			return nil
		})
		if !errors.Is(err, revoked) || resp1.Ciphertext != "" || resp1.WrappedKey != "" {
			t.Fatalf("revocation before delivery leaked response: resp=%+v err=%v", resp1, err)
		}

		// Gate-protected sealed response: hostile relay captures raw {ciphertext, wrapped_key}
		// BEFORE DeliveryGate runs and forwards it directly to a revoked browser -> MUST FAIL!
		// Authorized DeliveryGateUnwrap strips outer gate layer -> browser decrypts exact plaintext!
		reqSealed, dSealed, nSealed := makeSealedReq(5, readerwire.ActionSearch, probes[0].query, true)
		rawCapturedResp, err := c.E2ERelay(context.Background(), reqSealed, noopAuthorize)
		if err != nil || rawCapturedResp.Ciphertext == "" || rawCapturedResp.WrappedKey == "" {
			t.Fatalf("sealed E2ERelay failed: resp=%+v err=%v", rawCapturedResp, err)
		}
		sealedRespAAD := readerwire.E2EResponseAAD(binding.Vault, binding.Revision, binding.Lease, binding.Generation, e2eSessID, bundleDigest, 5, dSealed, nSealed)
		sealedKeyAAD := readerwire.E2EResponseKeyAAD(binding.Vault, binding.Revision, binding.Lease, binding.Generation, e2eSessID, bundleDigest, 5, dSealed, nSealed)
		rawCTBytes, err := readerwire.DecodeBase64Strict(rawCapturedResp.Ciphertext, MaxReplyFrameBytes)
		if err != nil {
			t.Fatalf("decode captured ciphertext: %v", err)
		}
		rawGateWKBytes, err := readerwire.DecodeBase64Strict(rawCapturedResp.WrappedKey, 1024)
		if err != nil {
			t.Fatalf("decode captured gate wrapped_key: %v", err)
		}
		// Hostile relay bypass: browser trying to decrypt raw captured {ciphertext, gate_wrapped_key} MUST fail!
		if _, err := readerwire.OpenE2EResponse(keys.G2BKey, keys.G2BIV, 5, sealedRespAAD, sealedKeyAAD, rawCTBytes, rawGateWKBytes); err == nil {
			t.Fatal("revoked browser decrypted raw gate-wrapped response bypassing DeliveryGate")
		}
		// DeliveryGateUnwrap serializes authorization and unwrap under one lock:
		// a revoked viewer is denied before OpenForDeliveryGate executes, and a
		// concurrent revocation cannot interleave between the check and unwrap.
		var gateMu sync.Mutex
		viewerAllowed := true
		atomicGate := func(_ context.Context, releaseFn func() error) error {
			gateMu.Lock()
			defer gateMu.Unlock()
			if !viewerAllowed {
				return revoked
			}
			return releaseFn()
		}
		// Wrong gate private key fails closed while holding lock.
		wrongGatePriv, _ := ecdh.P256().GenerateKey(rand.Reader)
		if _, err := DeliveryGateUnwrap(wrongGatePriv, sealedKeyAAD, atomicGate).Release(context.Background(), rawCapturedResp); !errors.Is(err, ErrAuthentication) {
			t.Fatalf("DeliveryGateUnwrap wrong gate key: got %v, want ErrAuthentication", err)
		}
		// Authorized DeliveryGateUnwrap strips outer gate layer inside atomicGate lock
		// and browser decrypts exact reply.
		releasedResp, err := DeliveryGateUnwrap(gatePriv, sealedKeyAAD, atomicGate).Release(context.Background(), rawCapturedResp)
		if err != nil || releasedResp.WrappedKey == "" {
			t.Fatalf("DeliveryGateUnwrap authorized: resp=%+v err=%v", releasedResp, err)
		}
		// Once viewer is revoked under the same lock, DeliveryGateUnwrap denies without unwrapping.
		gateMu.Lock()
		viewerAllowed = false
		gateMu.Unlock()
		if deniedResp, err := DeliveryGateUnwrap(gatePriv, sealedKeyAAD, atomicGate).Release(context.Background(), rawCapturedResp); !errors.Is(err, revoked) || deniedResp.WrappedKey != "" || deniedResp.Ciphertext != "" {
			t.Fatalf("DeliveryGateUnwrap denied: resp=%+v err=%v, want %v with cleared fields", deniedResp, err, revoked)
		}
		// Verify that a concurrent revocation cannot complete while DeliveryGateUnwrap is
		// between checking access and unwrapping (both happen inside gateMu).
		gateMu.Lock()
		viewerAllowed = true
		gateMu.Unlock()
		enteredCritical := make(chan struct{})
		allowFinish := make(chan struct{})
		revokeDone := make(chan struct{})
		var serializedResp E2ERelayResponse
		var serializedErr error
		releaseDone := make(chan struct{})
		go func() {
			defer close(releaseDone)
			serializedResp, serializedErr = DeliveryGateUnwrap(gatePriv, sealedKeyAAD, func(_ context.Context, releaseFn func() error) error {
				gateMu.Lock()
				defer gateMu.Unlock()
				if !viewerAllowed {
					return revoked
				}
				close(enteredCritical)
				<-allowFinish
				return releaseFn()
			}).Release(context.Background(), rawCapturedResp)
		}()
		<-enteredCritical
		go func() {
			defer close(revokeDone)
			gateMu.Lock()
			viewerAllowed = false
			gateMu.Unlock()
		}()
		select {
		case <-revokeDone:
			t.Fatal("revocation completed while DeliveryGateUnwrap held the atomic gate lock")
		case <-time.After(15 * time.Millisecond):
		}
		close(allowFinish)
		<-releaseDone
		<-revokeDone
		if serializedErr != nil || serializedResp.WrappedKey == "" {
			t.Fatalf("in-progress atomic release failed: resp=%+v err=%v", serializedResp, serializedErr)
		}
		if afterRevoke, err := DeliveryGateUnwrap(gatePriv, sealedKeyAAD, atomicGate).Release(context.Background(), rawCapturedResp); !errors.Is(err, revoked) || afterRevoke.WrappedKey != "" {
			t.Fatalf("post-revocation release succeeded: resp=%+v err=%v", afterRevoke, err)
		}
		unwrappedWKBytes, err := readerwire.DecodeBase64Strict(releasedResp.WrappedKey, 1024)
		if err != nil {
			t.Fatalf("decode browser wrapped_key: %v", err)
		}
		sealedPlain, err := readerwire.OpenE2EResponse(keys.G2BKey, keys.G2BIV, 5, sealedRespAAD, sealedKeyAAD, rawCTBytes, unwrappedWKBytes)
		if err != nil {
			t.Fatalf("browser decrypt after DeliveryGateUnwrap: %v", err)
		}
		var sealedDecoded struct {
			OK  bool     `json:"ok"`
			IDs []string `json:"ids"`
		}
		if err := json.Unmarshal(sealedPlain, &sealedDecoded); err != nil || !sealedDecoded.OK || len(sealedDecoded.IDs) != 1 {
			t.Fatalf("unexpected sealed reply: %s err=%v", string(sealedPlain), err)
		}

		// Attempting seal_response=false against a gated guest MUST be refused with ErrAuthentication
		// so a viewer cannot opt out of delivery-gate revocation enforcement.
		optOutReq, _, _ := makeSealedReq(99, readerwire.ActionSearch, probes[0].query, false)
		if _, err := c.E2ERelay(context.Background(), optOutReq, noopAuthorize); !errors.Is(err, ErrAuthentication) {
			t.Fatalf("gated guest allowed seal_response=false opt-out: got %v, want ErrAuthentication", err)
		}

		// Concurrent OpE2EHandshake and multiple OpE2ERequest frames demux cleanly on readerLoop.
		var wg sync.WaitGroup
		errCh := make(chan error, 5)
		wg.Add(1)
		go func() {
			defer wg.Done()
			otherECDH, err := ecdh.P256().GenerateKey(rand.Reader)
			if err != nil {
				errCh <- err
				return
			}
			var otherNonce [32]byte
			_, _ = rand.Read(otherNonce[:])
			otherResp, err := c.E2EHandshake(context.Background(), E2EHandshakeRequest{
				E2ESessionID:   "go-browser-concurrent",
				BrowserNonce:   base64.StdEncoding.EncodeToString(otherNonce[:]),
				BrowserECDHPub: base64.StdEncoding.EncodeToString(otherECDH.PublicKey().Bytes()),
			}, noopAuthorize)
			if err != nil || otherResp.E2ESessionID != "go-browser-concurrent" {
				errCh <- fmt.Errorf("concurrent E2EHandshake failed: resp=%+v err=%v", otherResp, err)
			}
		}()
		for i := range 3 {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				seq := uint64(idx + 2)
				e2eReq, d, n := makeSealedReq(seq, readerwire.ActionSearch, probes[idx].query, true)
				rawResp, err := c.E2ERelay(context.Background(), e2eReq, noopAuthorize)
				if err != nil {
					errCh <- fmt.Errorf("E2ERelay %d failed: %v", idx, err)
					return
				}
				keyAAD := readerwire.E2EResponseKeyAAD(binding.Vault, binding.Revision, binding.Lease, binding.Generation, e2eSessID, bundleDigest, seq, d, n)
				e2eResp, err := DeliveryGateUnwrap(gatePriv, keyAAD, func(_ context.Context, releaseFn func() error) error { return releaseFn() }).Release(context.Background(), rawResp)
				if err != nil {
					errCh <- fmt.Errorf("DeliveryGateUnwrap %d failed: %v", idx, err)
					return
				}
				rawCT, _ := readerwire.DecodeBase64Strict(e2eResp.Ciphertext, MaxReplyFrameBytes)
				rawWK, _ := readerwire.DecodeBase64Strict(e2eResp.WrappedKey, 1024)
				plain, err := readerwire.OpenE2EResponse(
					keys.G2BKey, keys.G2BIV, seq,
					readerwire.E2EResponseAAD(binding.Vault, binding.Revision, binding.Lease, binding.Generation, e2eSessID, bundleDigest, seq, d, n),
					keyAAD, rawCT, rawWK,
				)
				if err != nil {
					errCh <- fmt.Errorf("decrypt E2ERelay %d failed: %v", idx, err)
					return
				}
				var decoded struct {
					OK  bool     `json:"ok"`
					IDs []string `json:"ids"`
				}
				if err := json.Unmarshal(plain, &decoded); err != nil || !decoded.OK || len(decoded.IDs) != 1 {
					errCh <- fmt.Errorf("unexpected E2E reply %d: %s", idx, string(plain))
				}
			}(i)
		}
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Fatal(err)
		}

		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
		if c.E2EPublicKey() != nil || c.BundleDigest() != "" {
			t.Fatal("retired client exposed E2E metadata")
		}
		if _, err := c.E2ERelay(context.Background(), req1, noopAuthorize); !errors.Is(err, hosted.ErrDisconnected) {
			t.Fatalf("E2ERelay after Close: got %v, want ErrDisconnected", err)
		}
	})

	t.Run("E2E guest allows model-turn signing but rejects plaintext OpRequest with unauthorized", func(t *testing.T) {
		c, _ := startRealE2EGuest(t, routerPriv, policyPub, gatePriv.PublicKey(), bundleDigest, nil, nil)
		if err := c.Open(context.Background(), makeAssignment("e2e-no-plain", "alpha", "r1", "lease-no-plain", 1, vaultKey, ct), noopAuthorize); err != nil {
			t.Fatalf("Open: %v", err)
		}
		turnDigest := sha256.Sum256([]byte("model-turn-payload"))
		sig, err := c.SignModelTurn(context.Background(), "u1", turnDigest, noopAuthorize)
		if err != nil || len(sig) != ed25519.SignatureSize {
			t.Fatalf("SignModelTurn on E2E guest: got sigLen=%d err=%v, want valid signature", len(sig), err)
		}
		if _, err := c.Request(context.Background(), "u1", readerwire.ActionSearch, probes[0].query, noopAuthorize); !errors.Is(err, ErrAuthentication) {
			t.Fatalf("plaintext OpRequest on E2E guest: got %v, want ErrAuthentication", err)
		}
	})

	t.Run("cancelled E2EHandshake drops late reply without fencing pooled session", func(t *testing.T) {
		replyCaptured := make(chan struct{})
		releaseReply := make(chan struct{})
		var captureOnce sync.Once

		c, _ := startRealE2EGuest(t, routerPriv, policyPub, nil, bundleDigest, nil, func(frame []byte) ([][]byte, bool) {
			var m map[string]any
			if json.Unmarshal(frame, &m) == nil &&
				m["op"] == readerwire.OpE2EHandshake &&
				m["e2e_session_id"] == "cancelled-hs" {
				captureOnce.Do(func() { close(replyCaptured) })
				select {
				case <-releaseReply:
				case <-t.Context().Done():
					return nil, false
				}
			}
			return [][]byte{frame}, true
		})
		if err := c.Open(context.Background(), makeAssignment("e2e-cancel-hs", "alpha", "r1", "lease-cancel-hs", 2, vaultKey, ct), noopAuthorize); err != nil {
			t.Fatalf("Open: %v", err)
		}

		// Viewer 1 starts an E2EHandshake and cancels after the guest has already sent its reply.
		hs1ECDH, err := ecdh.P256().GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		var hs1Nonce [32]byte
		_, _ = rand.Read(hs1Nonce[:])

		cancelCtx, cancel := context.WithCancel(context.Background())
		defer cancel()
		hs1Done := make(chan error, 1)
		go func() {
			_, err := c.E2EHandshake(cancelCtx, E2EHandshakeRequest{
				E2ESessionID:   "cancelled-hs",
				BrowserNonce:   base64.StdEncoding.EncodeToString(hs1Nonce[:]),
				BrowserECDHPub: base64.StdEncoding.EncodeToString(hs1ECDH.PublicKey().Bytes()),
			}, noopAuthorize)
			hs1Done <- err
		}()

		waitSignal(t, replyCaptured, "E2EHandshake reply capture")
		waitWriteIdle(t, c, "E2EHandshake write")
		cancel()
		if err := waitErr(t, hs1Done, "cancelled E2EHandshake"); !errors.Is(err, ErrCancelled) {
			t.Fatalf("cancelled E2EHandshake: got %v, want ErrCancelled", err)
		}

		// Deliver the late handshake reply to readerLoop; the pooled session MUST NOT be fenced!
		close(releaseReply)

		// Viewer 2 performs a fresh E2EHandshake + E2ERelay and must succeed cleanly.
		hs2ECDH, err := ecdh.P256().GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		var hs2Nonce [32]byte
		_, _ = rand.Read(hs2Nonce[:])
		hs2Resp, err := c.E2EHandshake(context.Background(), E2EHandshakeRequest{
			E2ESessionID:   "survivor-hs",
			BrowserNonce:   base64.StdEncoding.EncodeToString(hs2Nonce[:]),
			BrowserECDHPub: base64.StdEncoding.EncodeToString(hs2ECDH.PublicKey().Bytes()),
		}, noopAuthorize)
		if err != nil {
			t.Fatalf("survivor E2EHandshake after cancelled peer failed: %v", err)
		}
		if !c.Alive() {
			t.Fatal("pooled client unexpectedly fenced after late handshake reply")
		}

		binding := c.Binding()
		vmNonceSlice, _ := readerwire.DecodeBase64Exact(hs2Resp.VMNonce, 32)
		vmECDHBytes, _ := readerwire.DecodeBase64Exact(hs2Resp.VMECDHPub, 65)
		vmSignBytes, _ := readerwire.DecodeBase64Exact(hs2Resp.VMSignPub, 65)
		var vmNonce [32]byte
		copy(vmNonce[:], vmNonceSlice)
		transcript := readerwire.E2EHandshakeTranscript(readerwire.E2EHandshakeParams{
			Vault:          binding.Vault,
			Revision:       binding.Revision,
			Lease:          binding.Lease,
			Generation:     binding.Generation,
			BundleDigest:   bundleDigest,
			E2ESessionID:   "survivor-hs",
			BrowserNonce:   hs2Nonce,
			VMNonce:        vmNonce,
			BrowserECDHPub: hs2ECDH.PublicKey().Bytes(),
			VMECDHPub:      vmECDHBytes,
			VMSignPub:      vmSignBytes,
		})
		vmECDHPub, _ := readerwire.ParseP256ECDHPublicKeyRaw(vmECDHBytes)
		shared, _ := hs2ECDH.ECDH(vmECDHPub)
		keys, err := readerwire.DeriveE2ESessionKeys(shared, transcript)
		if err != nil {
			t.Fatal(err)
		}

		var reqNonce [16]byte
		_, _ = rand.Read(reqNonce[:])
		digest := readerwire.E2ERequestDigest(readerwire.ActionSearch, probes[0].query, reqNonce)
		nowMS := time.Now().UnixMilli()
		permit := readerwire.SignE2EPermit(policyPriv, readerwire.E2EPermitParams{
			Vault:         binding.Vault,
			Revision:      binding.Revision,
			Lease:         binding.Lease,
			Generation:    binding.Generation,
			Viewer:        "bob",
			E2ESessionID:  "survivor-hs",
			Operation:     readerwire.ActionSearch,
			RequestDigest: digest,
			Seq:           1,
			RequestNonce:  reqNonce,
			IssuedAtMS:    nowMS - 1000,
			ExpiresAtMS:   nowMS + 30_000,
		})
		inner, _ := json.Marshal(map[string]any{"permit": permit, "value": probes[0].query})
		ctBytes, err := readerwire.SealAESGCM(
			keys.B2GKey,
			readerwire.DeriveE2ENonce(keys.B2GIV, readerwire.DirE2EB2G, 1),
			inner,
			readerwire.E2ERequestAAD(binding.Vault, binding.Revision, binding.Lease, binding.Generation, "survivor-hs", bundleDigest, 1),
		)
		if err != nil {
			t.Fatal(err)
		}
		relayResp, err := c.E2ERelay(context.Background(), E2ERelayRequest{
			E2ESessionID: "survivor-hs",
			Seq:          1,
			Ciphertext:   base64.StdEncoding.EncodeToString(ctBytes),
		}, noopAuthorize)
		if err != nil {
			t.Fatalf("survivor E2ERelay failed: %v", err)
		}
		rawCT, _ := readerwire.DecodeBase64Strict(relayResp.Ciphertext, MaxReplyFrameBytes)
		plain, err := readerwire.OpenE2EResponse(
			keys.G2BKey, keys.G2BIV, 1,
			readerwire.E2EResponseAAD(binding.Vault, binding.Revision, binding.Lease, binding.Generation, "survivor-hs", bundleDigest, 1, digest, reqNonce),
			nil, rawCT, nil,
		)
		if err != nil {
			t.Fatalf("decrypt survivor reply: %v", err)
		}
		var out struct {
			OK  bool     `json:"ok"`
			IDs []string `json:"ids"`
		}
		if err := json.Unmarshal(plain, &out); err != nil || !out.OK || len(out.IDs) != 1 {
			t.Fatalf("unexpected survivor reply: %s err=%v", string(plain), err)
		}
	})

	t.Run("retrying cancelled E2ERelay while late reply pending is rejected without fencing session", func(t *testing.T) {
		replyCaptured := make(chan struct{})
		releaseReply := make(chan struct{})
		var captureOnce sync.Once

		c, _ := startRealE2EGuest(t, routerPriv, policyPub, nil, bundleDigest, nil, func(frame []byte) ([][]byte, bool) {
			var m map[string]any
			if json.Unmarshal(frame, &m) == nil &&
				m["op"] == readerwire.OpE2ERequest &&
				m["e2e_session_id"] == "cancel-retry-sess" &&
				m["seq"] == float64(1) {
				captureOnce.Do(func() { close(replyCaptured) })
				select {
				case <-releaseReply:
				case <-t.Context().Done():
					return nil, false
				}
			}
			return [][]byte{frame}, true
		})
		if err := c.Open(context.Background(), makeAssignment("e2e-cancel-retry", "alpha", "r1", "lease-cancel-retry", 3, vaultKey, ct), noopAuthorize); err != nil {
			t.Fatalf("Open: %v", err)
		}

		hsECDH, err := ecdh.P256().GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		var hsNonce [32]byte
		_, _ = rand.Read(hsNonce[:])
		hsResp, err := c.E2EHandshake(context.Background(), E2EHandshakeRequest{
			E2ESessionID:   "cancel-retry-sess",
			BrowserNonce:   base64.StdEncoding.EncodeToString(hsNonce[:]),
			BrowserECDHPub: base64.StdEncoding.EncodeToString(hsECDH.PublicKey().Bytes()),
		}, noopAuthorize)
		if err != nil {
			t.Fatalf("E2EHandshake: %v", err)
		}
		binding := c.Binding()
		vmNonceSlice, _ := readerwire.DecodeBase64Exact(hsResp.VMNonce, 32)
		vmECDHBytes, _ := readerwire.DecodeBase64Exact(hsResp.VMECDHPub, 65)
		vmSignBytes, _ := readerwire.DecodeBase64Exact(hsResp.VMSignPub, 65)
		var vmNonce [32]byte
		copy(vmNonce[:], vmNonceSlice)
		transcript := readerwire.E2EHandshakeTranscript(readerwire.E2EHandshakeParams{
			Vault:          binding.Vault,
			Revision:       binding.Revision,
			Lease:          binding.Lease,
			Generation:     binding.Generation,
			BundleDigest:   bundleDigest,
			E2ESessionID:   "cancel-retry-sess",
			BrowserNonce:   hsNonce,
			VMNonce:        vmNonce,
			BrowserECDHPub: hsECDH.PublicKey().Bytes(),
			VMECDHPub:      vmECDHBytes,
			VMSignPub:      vmSignBytes,
		})
		vmECDHPub, _ := readerwire.ParseP256ECDHPublicKeyRaw(vmECDHBytes)
		shared, _ := hsECDH.ECDH(vmECDHPub)
		keys, err := readerwire.DeriveE2ESessionKeys(shared, transcript)
		if err != nil {
			t.Fatal(err)
		}

		makeSeqReq := func(seq uint64) (E2ERelayRequest, [32]byte, [16]byte) {
			var reqNonce [16]byte
			_, _ = rand.Read(reqNonce[:])
			digest := readerwire.E2ERequestDigest(readerwire.ActionSearch, probes[0].query, reqNonce)
			nowMS := time.Now().UnixMilli()
			permit := readerwire.SignE2EPermit(policyPriv, readerwire.E2EPermitParams{
				Vault:         binding.Vault,
				Revision:      binding.Revision,
				Lease:         binding.Lease,
				Generation:    binding.Generation,
				Viewer:        "alice",
				E2ESessionID:  "cancel-retry-sess",
				Operation:     readerwire.ActionSearch,
				RequestDigest: digest,
				Seq:           seq,
				RequestNonce:  reqNonce,
				IssuedAtMS:    nowMS - 1000,
				ExpiresAtMS:   nowMS + 30_000,
			})
			inner, _ := json.Marshal(map[string]any{"permit": permit, "value": probes[0].query})
			ctBytes, err := readerwire.SealAESGCM(
				keys.B2GKey,
				readerwire.DeriveE2ENonce(keys.B2GIV, readerwire.DirE2EB2G, seq),
				inner,
				readerwire.E2ERequestAAD(binding.Vault, binding.Revision, binding.Lease, binding.Generation, "cancel-retry-sess", bundleDigest, seq),
			)
			if err != nil {
				t.Fatal(err)
			}
			return E2ERelayRequest{
				E2ESessionID: "cancel-retry-sess",
				Seq:          seq,
				Ciphertext:   base64.StdEncoding.EncodeToString(ctBytes),
			}, digest, reqNonce
		}

		req1, _, _ := makeSeqReq(1)
		cancelCtx, cancel := context.WithCancel(context.Background())
		defer cancel()
		req1Done := make(chan error, 1)
		go func() {
			_, err := c.E2ERelay(cancelCtx, req1, noopAuthorize)
			req1Done <- err
		}()
		waitSignal(t, replyCaptured, "E2ERelay reply capture")
		waitWriteIdle(t, c, "E2ERelay write")
		cancel()
		if err := waitErr(t, req1Done, "cancelled E2ERelay"); !errors.Is(err, ErrCancelled) {
			t.Fatalf("cancelled E2ERelay: got %v, want ErrCancelled", err)
		}

		// Retrying the same (session, seq) while the cancelled reply is still in flight MUST fail
		// with ErrInvalidInput rather than overwriting the cancellation tombstone.
		if _, err := c.E2ERelay(context.Background(), req1, noopAuthorize); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("retry while cancelled reply pending: got %v, want ErrInvalidInput", err)
		}

		// Deliver the late reply and confirm the pooled session stays healthy for subsequent requests.
		close(releaseReply)
		req2, d2, n2 := makeSeqReq(2)
		resp2, err := c.E2ERelay(context.Background(), req2, noopAuthorize)
		if err != nil {
			t.Fatalf("subsequent E2ERelay after cancelled peer failed: %v", err)
		}
		if !c.Alive() {
			t.Fatal("pooled client unexpectedly fenced after late cancelled E2E reply")
		}
		rawCT, _ := readerwire.DecodeBase64Strict(resp2.Ciphertext, MaxReplyFrameBytes)
		if _, err := readerwire.OpenE2EResponse(
			keys.G2BKey, keys.G2BIV, 2,
			readerwire.E2EResponseAAD(binding.Vault, binding.Revision, binding.Lease, binding.Generation, "cancel-retry-sess", bundleDigest, 2, d2, n2),
			nil, rawCT, nil,
		); err != nil {
			t.Fatalf("decrypt seq 2 reply: %v", err)
		}
	})
}

func TestE2EGoToNodeCrossRuntimeInterop(t *testing.T) {
	t.Parallel()
	nodeBin, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}
	e2eModulePath, err := filepath.Abs(filepath.Join("..", "..", "..", "..", "web", "cloud", "e2e.mjs"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(e2eModulePath); err != nil {
		t.Fatalf("missing web/cloud/e2e.mjs at %s: %v", e2eModulePath, err)
	}

	_, routerPriv, _ := testSignerAndKey(t)
	policyPub, policyPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	// DeliveryGate's P-256 private key is held ONLY by DeliveryGate — NEVER by Client, proxy, or browser!
	gatePriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	manifestAuthorityPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	manifestAuthorityPubRaw, err := readerwire.MarshalP256PublicKeyRaw(&manifestAuthorityPriv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}

	cli := buildTestCLI(t)
	vaultKey, ct, probes := buildTestSnapshot(t, cli, "alpha", "r1", 4)
	target := probes[1]
	bundleDigest := "sha256:particle-alpha-release-2026"

	client, proxy := startRealE2EGuest(t, routerPriv, policyPub, gatePriv.PublicKey(), bundleDigest, nil, nil)
	if err := client.Open(context.Background(), makeAssignment("interop-run", "alpha", "r1", "lease-interop", 9, vaultKey, ct), noopAuthorize); err != nil {
		t.Fatalf("Open real confidential.PooledGuest: %v", err)
	}

	binding := client.Binding()
	nowMS := time.Now().UnixMilli()
	signedManifest, err := readerwire.SignE2EReleaseManifest(manifestAuthorityPriv, readerwire.E2EReleaseManifest{
		Vault:        binding.Vault,
		Revision:     binding.Revision,
		Lease:        binding.Lease,
		Generation:   binding.Generation,
		BundleDigest: client.BundleDigest(),
		VMSignPub:    base64.StdEncoding.EncodeToString(client.E2EPublicKey()),
		IssuedAtMS:   nowMS - 1000,
		ExpiresAtMS:  nowMS + 120_000,
	})
	if err != nil {
		t.Fatalf("SignE2EReleaseManifest: %v", err)
	}

	// HTTP loopback server acting as:
	//  - /handshake & /relay: the UNTRUSTED router calling client.E2EHandshake / client.E2ERelay
	//  - /permit: the INDEPENDENT PolicyService signing E2EPermits with policyPriv (never seeing VM keys or plaintext replies!)
	//  - DeliveryGate (inside /relay): holds gatePriv and strips outer gate layer ONLY when live authorization succeeds
	var permitAADMu sync.Mutex
	permitKeyAADs := make(map[e2eReqKey][]byte)

	mux := http.NewServeMux()
	mux.HandleFunc("/handshake", func(w http.ResponseWriter, r *http.Request) {
		var req E2EHandshakeRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		resp, err := client.E2EHandshake(r.Context(), req, noopAuthorize)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	})
	mux.HandleFunc("/permit", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Viewer        string `json:"viewer"`
			E2ESessionID  string `json:"e2e_session_id"`
			Operation     string `json:"operation"`
			RequestDigest string `json:"request_digest"`
			Seq           uint64 `json:"seq"`
			RequestNonce  string `json:"request_nonce"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		digest, err := readerwire.DecodeHex32(req.RequestDigest)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		nonceSlice, err := readerwire.DecodeBase64Exact(req.RequestNonce, 16)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var nonce [16]byte
		copy(nonce[:], nonceSlice)
		now := time.Now().UnixMilli()
		permit := readerwire.SignE2EPermit(policyPriv, readerwire.E2EPermitParams{
			Vault:         binding.Vault,
			Revision:      binding.Revision,
			Lease:         binding.Lease,
			Generation:    binding.Generation,
			Viewer:        req.Viewer,
			E2ESessionID:  req.E2ESessionID,
			Operation:     req.Operation,
			RequestDigest: digest,
			Seq:           req.Seq,
			RequestNonce:  nonce,
			IssuedAtMS:    now - 1000,
			ExpiresAtMS:   now + 30_000,
		})
		keyAAD := readerwire.E2EResponseKeyAAD(
			binding.Vault,
			binding.Revision,
			binding.Lease,
			binding.Generation,
			req.E2ESessionID,
			bundleDigest,
			req.Seq,
			digest,
			nonce,
		)
		permitAADMu.Lock()
		permitKeyAADs[e2eReqKey{sessionID: req.E2ESessionID, seq: req.Seq}] = keyAAD
		permitAADMu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(permit)
	})
	mux.HandleFunc("/relay", func(w http.ResponseWriter, r *http.Request) {
		var req E2ERelayRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		rawResp, err := client.E2ERelay(r.Context(), req, noopAuthorize)
		if err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		if rawResp.WrappedKey != "" {
			permitAADMu.Lock()
			keyAAD := permitKeyAADs[e2eReqKey{sessionID: req.E2ESessionID, seq: req.Seq}]
			permitAADMu.Unlock()

			// Simulate a HOSTILE RELAY capturing the raw wire {ciphertext, wrapped_key}
			// (containing gate_wrapped_key) BEFORE DeliveryGate runs and forwarding THAT
			// FULL CAPTURED RESPONSE directly to a revoked browser (bypassing DeliveryGate).
			if r.URL.Query().Get("bypass_gate") == "1" {
				revokedErr := errors.New("viewer revoked")
				denyGate := func(_ context.Context, _ func() error) error { return revokedErr }
				if denied, gateErr := DeliveryGateUnwrap(gatePriv, keyAAD, denyGate).Release(r.Context(), rawResp); !errors.Is(gateErr, revokedErr) || denied.WrappedKey != "" {
					http.Error(w, "delivery gate failed to deny revoked viewer", http.StatusInternalServerError)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(rawResp)
				return
			}

			allowGate := func(_ context.Context, releaseFn func() error) error { return releaseFn() }
			resp, err := DeliveryGateUnwrap(gatePriv, keyAAD, allowGate).Release(r.Context(), rawResp)
			if err != nil {
				http.Error(w, err.Error(), http.StatusForbidden)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(resp)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(rawResp)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	manifestJSON, _ := json.Marshal(signedManifest)
	nodeScript := fmt.Sprintf(`
import { pathToFileURL } from "node:url";
const {
  bytesToBase64,
  bytesToHex,
  computeRequestDigest,
  createHandshakeInit,
  decryptResponse,
  encryptRequest,
  verifyHandshakeAndEstablishSession,
} = await import(pathToFileURL(%q).href);

const baseURL = %q;
const expectedManifest = %s;
const manifestSignerPub = %q;
const searchQuery = %q;

async function postJSON(path, body) {
  const res = await fetch(baseURL + path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(body),
  });
  if (!res.ok) {
    throw new Error(path + " HTTP " + res.status + ": " + (await res.text()));
  }
  return res.json();
}

const init = await createHandshakeInit();
const hsResp = await postJSON("/handshake", init.request);

const session = await verifyHandshakeAndEstablishSession({
  expectedManifest,
  manifestSignerPub,
  browserNonce: init.browserNonce,
  browserECDHKeyPair: init.browserECDHKeyPair,
  e2eSessionID: init.e2eSessionID,
  handshakeResponse: hsResp,
  nowMS: Date.now(),
});

// 1. Attempting to bypass the delivery gate by requesting sealResponse: false MUST be rejected!
const nonce0 = globalThis.crypto.getRandomValues(new Uint8Array(16));
const digest0 = await computeRequestDigest("search", searchQuery, nonce0);
const permit0 = await postJSON("/permit", {
  viewer: "alice@example.com",
  e2e_session_id: session.e2eSessionID,
  operation: "search",
  request_digest: bytesToHex(digest0),
  seq: 1,
  request_nonce: bytesToBase64(nonce0),
});
const encOptOut = await encryptRequest(session, { seq: 1, permit: permit0, value: searchQuery, sealResponse: false });
const optOutRes = await fetch(baseURL + "/relay", {
  method: "POST",
  headers: { "Content-Type": "application/json" },
  body: JSON.stringify(encOptOut),
});
if (optOutRes.status !== 403) {
  throw new Error("expected gated guest to refuse sealResponse=false with 403, got " + optOutRes.status);
}

// 2. Search (gated sealed-envelope mode required by DeliveryGatePubKey, using fresh seq=2)
const nonce1 = globalThis.crypto.getRandomValues(new Uint8Array(16));
const digest1 = await computeRequestDigest("search", searchQuery, nonce1);
const permit1 = await postJSON("/permit", {
  viewer: "alice@example.com",
  e2e_session_id: session.e2eSessionID,
  operation: "search",
  request_digest: bytesToHex(digest1),
  seq: 2,
  request_nonce: bytesToBase64(nonce1),
});
const enc1 = await encryptRequest(session, { seq: 2, permit: permit1, value: searchQuery, sealResponse: true });
const relayResp1 = await postJSON("/relay", enc1);
if (!relayResp1.wrapped_key) {
  throw new Error("expected wrapped_key in gated search response");
}
const searchReply = await decryptResponse(session, {
  seq: 2,
  reqDigest: digest1,
  reqNonce: nonce1,
  ciphertext: relayResp1.ciphertext,
  wrapped_key: relayResp1.wrapped_key,
});
if (!searchReply.ok || !Array.isArray(searchReply.ids) || searchReply.ids.length !== 1) {
  throw new Error("unexpected search reply: " + JSON.stringify(searchReply));
}
const handle = searchReply.ids[0];

// 3. Read (sealed-envelope mode with wrapped_key, seq=3)
const nonce2 = globalThis.crypto.getRandomValues(new Uint8Array(16));
const digest2 = await computeRequestDigest("read", handle, nonce2);
const permit2 = await postJSON("/permit", {
  viewer: "alice@example.com",
  e2e_session_id: session.e2eSessionID,
  operation: "read",
  request_digest: bytesToHex(digest2),
  seq: 3,
  request_nonce: bytesToBase64(nonce2),
});
const enc2 = await encryptRequest(session, {
  seq: 3,
  permit: permit2,
  value: handle,
  sealResponse: true,
});
const relayResp2 = await postJSON("/relay", enc2);
if (!relayResp2.wrapped_key) {
  throw new Error("expected wrapped_key in sealed-envelope response");
}
const readReply = await decryptResponse(session, {
  seq: 3,
  reqDigest: digest2,
  reqNonce: nonce2,
  ciphertext: relayResp2.ciphertext,
  wrapped_key: relayResp2.wrapped_key,
});
if (!readReply.ok || typeof readReply.body !== "string") {
  throw new Error("unexpected read reply: " + JSON.stringify(readReply));
}

// 4. HOSTILE RELAY REGRESSION TEST: relay captures raw wire {ciphertext, wrapped_key}
//    (containing gate_wrapped_key) BEFORE DeliveryGate runs and forwards THAT FULL
//    CAPTURED RESPONSE directly to a revoked browser (bypassing DeliveryGate).
//    The browser MUST fail cryptographically because it lacks DeliveryGate's private key!
const nonce3 = globalThis.crypto.getRandomValues(new Uint8Array(16));
const digest3 = await computeRequestDigest("read", handle, nonce3);
const permit3 = await postJSON("/permit", {
  viewer: "alice@example.com",
  e2e_session_id: session.e2eSessionID,
  operation: "read",
  request_digest: bytesToHex(digest3),
  seq: 4,
  request_nonce: bytesToBase64(nonce3),
});
const enc3 = await encryptRequest(session, {
  seq: 4,
  permit: permit3,
  value: handle,
  sealResponse: true,
});
const hostileCapturedResp = await postJSON("/relay?bypass_gate=1", enc3);
if (!hostileCapturedResp.ciphertext || !hostileCapturedResp.wrapped_key) {
  throw new Error("expected hostile relay to forward full captured {ciphertext, wrapped_key}");
}
let bypassDecryptFailed = false;
try {
  await decryptResponse(session, {
    seq: 4,
    reqDigest: digest3,
    reqNonce: nonce3,
    ciphertext: hostileCapturedResp.ciphertext,
    wrapped_key: hostileCapturedResp.wrapped_key,
  });
} catch (e) {
  bypassDecryptFailed = true;
}
if (!bypassDecryptFailed) {
  throw new Error("revoked browser decrypted hostile-relay captured {ciphertext, gate_wrapped_key} bypassing DeliveryGate!");
}

process.stdout.write(JSON.stringify({ handle, body_b64: readReply.body }));
`, e2eModulePath, srv.URL, string(manifestJSON), base64.StdEncoding.EncodeToString(manifestAuthorityPubRaw), target.query)

	cmdCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cmdCtx, nodeBin, "--input-type=module", "-e", nodeScript)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("node e2e interop script failed: %v\nstderr:\n%s\nstdout:\n%s", err, stderr.String(), stdout.String())
	}

	var result struct {
		Handle  string `json:"handle"`
		BodyB64 string `json:"body_b64"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		t.Fatalf("decode node output %q: %v", stdout.String(), err)
	}
	gotBody, err := base64.StdEncoding.DecodeString(result.BodyB64)
	if err != nil {
		t.Fatalf("decode body_b64: %v", err)
	}
	if !bytes.Equal(gotBody, target.body) {
		t.Fatalf("decrypted note bytes mismatch:\ngot:  %q\nwant: %q", string(gotBody), string(target.body))
	}

	// Assert the relay wire transcript NEVER saw the search query, note handle, or secret note plaintext!
	c2g, g2c := proxy.snapshotCaptured()
	if len(c2g) == 0 || len(g2c) == 0 {
		t.Fatal("expected captured relay frames")
	}
	secrets := [][]byte{
		[]byte(target.query),
		[]byte(result.Handle),
		target.body,
		[]byte(result.BodyB64),
	}
	for _, frame := range append(c2g, g2c...) {
		for _, secret := range secrets {
			if len(secret) > 0 && bytes.Contains(frame, secret) {
				t.Fatalf("relay wire frame leaked secret %q!", string(secret))
			}
		}
	}
}
