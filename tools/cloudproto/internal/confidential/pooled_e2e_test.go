package confidential

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
)

func doE2EHandshake(
	t *testing.T,
	h *pooledTestHarness,
	e2eSessionID string,
	expectedBundleDigest string,
) (readerwire.E2ESessionKeys, []byte, pooledE2EHandshakeResponse) {
	t.Helper()
	browserECDH, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate browser ecdh: %v", err)
	}
	var browserNonce [readerwire.E2ENonceSize]byte
	_, _ = rand.Read(browserNonce[:])

	h.writeJSON(pooledE2EHandshakeRequest{
		Version:        readerwire.PooledProtocolVersion,
		Op:             readerwire.OpE2EHandshake,
		Lease:          h.binding.Lease,
		SessionID:      h.binding.SessionID,
		E2ESessionID:   e2eSessionID,
		BrowserNonce:   base64.StdEncoding.EncodeToString(browserNonce[:]),
		BrowserECDHPub: base64.StdEncoding.EncodeToString(browserECDH.PublicKey().Bytes()),
	})

	var resp pooledE2EHandshakeResponse
	if err := json.Unmarshal(h.readFrame(), &resp); err != nil {
		t.Fatalf("unmarshal e2e handshake resp: %v", err)
	}
	if !resp.OK {
		return readerwire.E2ESessionKeys{}, nil, resp
	}
	if resp.BundleDigest != expectedBundleDigest {
		t.Fatalf("bundle digest mismatch: got %q want %q", resp.BundleDigest, expectedBundleDigest)
	}
	vmNonceSlice, err := readerwire.DecodeBase64Exact(resp.VMNonce, readerwire.E2ENonceSize)
	if err != nil {
		t.Fatalf("decode vm_nonce: %v", err)
	}
	vmECDHBytes, err := readerwire.DecodeBase64Exact(resp.VMECDHPub, readerwire.E2EP256PublicKeySize)
	if err != nil {
		t.Fatalf("decode vm_ecdh_pub: %v", err)
	}
	vmSignBytes, err := readerwire.DecodeBase64Exact(resp.VMSignPub, readerwire.E2EP256PublicKeySize)
	if err != nil {
		t.Fatalf("decode vm_sign_pub: %v", err)
	}
	sigBytes, err := readerwire.DecodeBase64Exact(resp.Signature, readerwire.E2EP256SignatureSize)
	if err != nil {
		t.Fatalf("decode signature: %v", err)
	}

	var vmNonce [readerwire.E2ENonceSize]byte
	copy(vmNonce[:], vmNonceSlice)
	transcript := readerwire.E2EHandshakeTranscript(readerwire.E2EHandshakeParams{
		Vault:          h.binding.Vault,
		Revision:       h.binding.Revision,
		Lease:          h.binding.Lease,
		Generation:     h.binding.Generation,
		BundleDigest:   resp.BundleDigest,
		E2ESessionID:   e2eSessionID,
		BrowserNonce:   browserNonce,
		VMNonce:        vmNonce,
		BrowserECDHPub: browserECDH.PublicKey().Bytes(),
		VMECDHPub:      vmECDHBytes,
		VMSignPub:      vmSignBytes,
	})
	vmSignPub, err := readerwire.ParseP256PublicKeyRaw(vmSignBytes)
	if err != nil {
		t.Fatalf("parse vm_sign_pub: %v", err)
	}
	if !readerwire.VerifyP256Raw(vmSignPub, transcript, sigBytes) {
		t.Fatal("VM ECDSA P-256 handshake signature invalid")
	}

	vmECDHPub, err := readerwire.ParseP256ECDHPublicKeyRaw(vmECDHBytes)
	if err != nil {
		t.Fatalf("parse vm_ecdh_pub: %v", err)
	}
	shared, err := browserECDH.ECDH(vmECDHPub)
	if err != nil {
		t.Fatalf("ecdh: %v", err)
	}
	keys, err := readerwire.DeriveE2ESessionKeys(shared, transcript)
	if err != nil {
		t.Fatalf("derive e2e keys: %v", err)
	}
	return keys, vmSignBytes, resp
}

func sendE2ERequest(
	t *testing.T,
	h *pooledTestHarness,
	keys readerwire.E2ESessionKeys,
	bundleDigest string,
	e2eSessionID string,
	seq uint64,
	permit readerwire.E2EPermit,
	value string,
	sealResponse bool,
) pooledE2EResponse {
	t.Helper()
	innerBytes, err := json.Marshal(pooledE2EInnerRequest{
		Permit:       permit,
		Value:        value,
		SealResponse: sealResponse,
	})
	if err != nil {
		t.Fatalf("marshal e2e inner req: %v", err)
	}
	nonce := readerwire.DeriveE2ENonce(keys.B2GIV, readerwire.DirE2EB2G, seq)
	aad := readerwire.E2ERequestAAD(h.binding.Vault, h.binding.Revision, h.binding.Lease, h.binding.Generation, e2eSessionID, bundleDigest, seq)
	ct, err := readerwire.SealAESGCM(keys.B2GKey, nonce, innerBytes, aad)
	if err != nil {
		t.Fatalf("seal e2e req: %v", err)
	}
	h.writeJSON(pooledE2ERequest{
		Version:      readerwire.PooledProtocolVersion,
		Op:           readerwire.OpE2ERequest,
		Lease:        h.binding.Lease,
		SessionID:    h.binding.SessionID,
		E2ESessionID: e2eSessionID,
		Seq:          seq,
		Ciphertext:   base64.StdEncoding.EncodeToString(ct),
	})
	var resp pooledE2EResponse
	if err := json.Unmarshal(h.readFrame(), &resp); err != nil {
		t.Fatalf("unmarshal e2e resp: %v", err)
	}
	return resp
}

func TestPooledGuestE2EHandshakeSearchReadAndPolicySeparation(t *testing.T) {
	cli := resolveTestCLI(t)
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("RHIZOME_SQLITE_MMAP_SIZE", "0")

	keyA1, ctA1, err := snapshot.Build(context.Background(), cli, "alpha", "r1", 4)
	if err != nil {
		t.Fatalf("build alpha/r1: %v", err)
	}

	routerPub, routerPriv, _ := ed25519.GenerateKey(rand.Reader)
	policyPub, policyPriv, _ := ed25519.GenerateKey(rand.Reader)
	gatePriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate gate key: %v", err)
	}
	now := time.Unix(1700000000, 0)
	bundleDigest := "sha256:bundle-alpha-v1"

	rec := newFakePooledRecipient(t)
	h := startPooledHarness(t, routerPub, routerPriv, rec, PooledGuestConfig{
		Issuer:             routerPub,
		PolicySigner:       policyPub,
		DeliveryGatePubKey: gatePriv.PublicKey(),
		BundleDigest:       bundleDigest,
		TmpDir:             tmp,
		Now:                func() time.Time { return now },
	})
	h.handshake("run-e2e", "alpha", "r1", 3, keyA1, ctA1)

	keys, vmSignPub, hsResp := doE2EHandshake(t, h, "browser-sess-1", bundleDigest)
	if !hsResp.OK || len(vmSignPub) != readerwire.E2EP256PublicKeySize {
		t.Fatalf("e2e handshake failed: %+v", hsResp)
	}

	// Duplicate e2e_session_id must be rejected with replay without killing the VM.
	_, _, dupResp := doE2EHandshake(t, h, "browser-sess-1", bundleDigest)
	if dupResp.OK || dupResp.Code != readerwire.CodeReplay {
		t.Fatalf("duplicate e2e handshake: got %+v, want replay", dupResp)
	}

	openGatedReply := func(k readerwire.E2ESessionKeys, sessID string, seq uint64, digest [32]byte, reqNonce [16]byte, resp pooledE2EResponse) []byte {
		t.Helper()
		if !resp.OK || resp.WrappedKey == "" {
			t.Fatalf("%s seq=%d gated reply missing wrapped_key or not ok: %+v", sessID, seq, resp)
		}
		ctBytes, err := readerwire.DecodeBase64Strict(resp.Ciphertext, readerwire.MaxV2ReplyFrameBytes)
		if err != nil {
			t.Fatalf("%s seq=%d decode ct: %v", sessID, seq, err)
		}
		gateWK, err := readerwire.DecodeBase64Strict(resp.WrappedKey, 1024)
		if err != nil {
			t.Fatalf("%s seq=%d decode wrapped_key: %v", sessID, seq, err)
		}
		respAAD := readerwire.E2EResponseAAD(h.binding.Vault, h.binding.Revision, h.binding.Lease, h.binding.Generation, sessID, bundleDigest, seq, digest, reqNonce)
		keyAAD := readerwire.E2EResponseKeyAAD(h.binding.Vault, h.binding.Revision, h.binding.Lease, h.binding.Generation, sessID, bundleDigest, seq, digest, reqNonce)
		browserWK, err := readerwire.OpenForDeliveryGate(gatePriv, keyAAD, gateWK)
		if err != nil {
			t.Fatalf("%s seq=%d OpenForDeliveryGate: %v", sessID, seq, err)
		}
		plain, err := readerwire.OpenE2EResponse(k.G2BKey, k.G2BIV, seq, respAAD, keyAAD, ctBytes, browserWK)
		if err != nil {
			t.Fatalf("%s seq=%d OpenE2EResponse: %v", sessID, seq, err)
		}
		return plain
	}

	// 1. Permit signed by ROUTER (Issuer) instead of PolicySigner MUST be rejected!
	query, wantBody := snapshot.Fixture("alpha", "r1", 0)
	var reqNonce1 [16]byte
	_, _ = rand.Read(reqNonce1[:])
	badPermit := readerwire.SignE2EPermit(routerPriv, readerwire.E2EPermitParams{
		Vault:         h.binding.Vault,
		Revision:      h.binding.Revision,
		Lease:         h.binding.Lease,
		Generation:    h.binding.Generation,
		Viewer:        "alice",
		E2ESessionID:  "browser-sess-1",
		Operation:     readerwire.ActionSearch,
		RequestDigest: readerwire.E2ERequestDigest(readerwire.ActionSearch, query, reqNonce1),
		Seq:           1,
		RequestNonce:  reqNonce1,
		IssuedAtMS:    now.UnixMilli(),
		ExpiresAtMS:   now.UnixMilli() + 30_000,
	})
	badResp := sendE2ERequest(t, h, keys, bundleDigest, "browser-sess-1", 1, badPermit, query, true)
	if badResp.OK || badResp.Code != readerwire.CodeUnauthorized {
		t.Fatalf("router-signed permit accepted: %+v", badResp)
	}

	// 1b. A viewer attempting seal_response=false on a gated guest MUST be refused with unauthorized
	//     (cannot opt out of delivery gate; seq=1 stays free because rejection occurs before replay mark).
	searchDigest := readerwire.E2ERequestDigest(readerwire.ActionSearch, query, reqNonce1)
	searchPermit := readerwire.SignE2EPermit(policyPriv, readerwire.E2EPermitParams{
		Vault:         h.binding.Vault,
		Revision:      h.binding.Revision,
		Lease:         h.binding.Lease,
		Generation:    h.binding.Generation,
		Viewer:        "alice",
		E2ESessionID:  "browser-sess-1",
		Operation:     readerwire.ActionSearch,
		RequestDigest: searchDigest,
		Seq:           1,
		RequestNonce:  reqNonce1,
		IssuedAtMS:    now.UnixMilli(),
		ExpiresAtMS:   now.UnixMilli() + 30_000,
	})
	optOutResp := sendE2ERequest(t, h, keys, bundleDigest, "browser-sess-1", 1, searchPermit, query, false)
	if optOutResp.OK || optOutResp.Code != readerwire.CodeUnauthorized {
		t.Fatalf("gated guest allowed viewer seal_response=false opt-out: %+v", optOutResp)
	}

	// 2. Permit signed by PolicySigner succeeds for gated search (seq=1 is still free).
	searchResp := sendE2ERequest(t, h, keys, bundleDigest, "browser-sess-1", 1, searchPermit, query, true)
	searchPlain := openGatedReply(keys, "browser-sess-1", 1, searchDigest, reqNonce1, searchResp)
	var searchReply pooledInnerSearchReply
	if err := json.Unmarshal(searchPlain, &searchReply); err != nil || !searchReply.OK || len(searchReply.IDs) != 1 {
		t.Fatalf("unexpected search reply: %+v err=%v", searchReply, err)
	}
	handle := searchReply.IDs[0]

	// 3. Replay of seq=1 must be rejected.
	replayResp := sendE2ERequest(t, h, keys, bundleDigest, "browser-sess-1", 1, searchPermit, query, true)
	if replayResp.OK || replayResp.Code != readerwire.CodeReplay {
		t.Fatalf("replayed seq=1: got %+v want replay", replayResp)
	}

	// 4. Read note in sealed-envelope delivery mode (seal_response=true).
	var reqNonce2 [16]byte
	_, _ = rand.Read(reqNonce2[:])
	readDigest := readerwire.E2ERequestDigest(readerwire.ActionRead, handle, reqNonce2)
	readPermit := readerwire.SignE2EPermit(policyPriv, readerwire.E2EPermitParams{
		Vault:         h.binding.Vault,
		Revision:      h.binding.Revision,
		Lease:         h.binding.Lease,
		Generation:    h.binding.Generation,
		Viewer:        "alice",
		E2ESessionID:  "browser-sess-1",
		Operation:     readerwire.ActionRead,
		RequestDigest: readDigest,
		Seq:           2,
		RequestNonce:  reqNonce2,
		IssuedAtMS:    now.UnixMilli(),
		ExpiresAtMS:   now.UnixMilli() + 30_000,
	})
	readResp := sendE2ERequest(t, h, keys, bundleDigest, "browser-sess-1", 2, readPermit, handle, true)
	if !readResp.OK || readResp.WrappedKey == "" {
		t.Fatalf("sealed read e2e failed: %+v", readResp)
	}
	readCT, _ := readerwire.DecodeBase64Strict(readResp.Ciphertext, readerwire.MaxV2ReplyFrameBytes)
	gateWrappedKey, err := readerwire.DecodeBase64Strict(readResp.WrappedKey, 1024)
	if err != nil {
		t.Fatalf("decode gate wrapped_key: %v", err)
	}
	readAAD := readerwire.E2EResponseAAD(h.binding.Vault, h.binding.Revision, h.binding.Lease, h.binding.Generation, "browser-sess-1", bundleDigest, 2, readDigest, reqNonce2)
	readKeyAAD := readerwire.E2EResponseKeyAAD(h.binding.Vault, h.binding.Revision, h.binding.Lease, h.binding.Generation, "browser-sess-1", bundleDigest, 2, readDigest, reqNonce2)

	// Without wrapped_key (withheld by DeliveryGate on revocation), decrypt must fail.
	if _, err := readerwire.OpenE2EResponse(keys.G2BKey, keys.G2BIV, 2, readAAD, readKeyAAD, readCT, nil); err == nil {
		t.Fatal("sealed response decrypted without wrapped_key")
	}
	// Bypassing DeliveryGate: handing raw gate_wrapped_key directly to browser MUST fail!
	if _, err := readerwire.OpenE2EResponse(keys.G2BKey, keys.G2BIV, 2, readAAD, readKeyAAD, readCT, gateWrappedKey); err == nil {
		t.Fatal("sealed response decrypted directly from gate-wrapped key without DeliveryGate private key")
	}
	// DeliveryGate strips outer gate layer with its private key to recover browserWrappedKey.
	browserWrappedKey, err := readerwire.OpenForDeliveryGate(gatePriv, readKeyAAD, gateWrappedKey)
	if err != nil {
		t.Fatalf("OpenForDeliveryGate: %v", err)
	}
	readPlain, err := readerwire.OpenE2EResponse(keys.G2BKey, keys.G2BIV, 2, readAAD, readKeyAAD, readCT, browserWrappedKey)
	if err != nil {
		t.Fatalf("decrypt sealed read reply: %v", err)
	}
	var readReply pooledInnerReadReply
	if err := json.Unmarshal(readPlain, &readReply); err != nil || !readReply.OK {
		t.Fatalf("unexpected read reply: %+v err=%v", readReply, err)
	}
	bodyBytes, err := base64.StdEncoding.DecodeString(readReply.Body)
	if err != nil || !bytes.Equal(bodyBytes, wantBody) {
		t.Fatalf("decoded note body mismatch: got %q want %q err=%v", string(bodyBytes), string(wantBody), err)
	}

	// 5. Wire transcript must NEVER expose query, handle, or plaintext note body!
	h.capturedMu.Lock()
	frames := append([][]byte(nil), h.capturedFrames...)
	h.capturedMu.Unlock()
	for _, f := range frames {
		for _, secret := range [][]byte{[]byte(query), []byte(handle), bodyBytes} {
			if bytes.Contains(f, secret) {
				t.Fatalf("plaintext secret %q leaked onto relay wire!", string(secret))
			}
		}
	}

	// 6. Expired permit returns encrypted inner grant_expired reply.
	var reqNonce3 [16]byte
	_, _ = rand.Read(reqNonce3[:])
	expDigest := readerwire.E2ERequestDigest(readerwire.ActionSearch, query, reqNonce3)
	expPermit := readerwire.SignE2EPermit(policyPriv, readerwire.E2EPermitParams{
		Vault:         h.binding.Vault,
		Revision:      h.binding.Revision,
		Lease:         h.binding.Lease,
		Generation:    h.binding.Generation,
		Viewer:        "alice",
		E2ESessionID:  "browser-sess-1",
		Operation:     readerwire.ActionSearch,
		RequestDigest: expDigest,
		Seq:           3,
		RequestNonce:  reqNonce3,
		IssuedAtMS:    now.UnixMilli() - 60_000,
		ExpiresAtMS:   now.UnixMilli() - 1_000,
	})
	expResp := sendE2ERequest(t, h, keys, bundleDigest, "browser-sess-1", 3, expPermit, query, true)
	expPlain := openGatedReply(keys, "browser-sess-1", 3, expDigest, reqNonce3, expResp)
	var errReply pooledInnerErrorReply
	if err := json.Unmarshal(expPlain, &errReply); err != nil || errReply.OK || errReply.Code != readerwire.CodeGrantExpired {
		t.Fatalf("expected grant_expired inner reply, got %+v err=%v", errReply, err)
	}

	// 7. Max sessions limit (16 total): 17th handshake succeeds, evicts session 1, and keeps sessions 2..17 working.
	var keys2 readerwire.E2ESessionKeys
	for i := 2; i <= readerwire.MaxE2ESessions; i++ {
		k, _, r := doE2EHandshake(t, h, fmt.Sprintf("browser-sess-%d", i), bundleDigest)
		if !r.OK {
			t.Fatalf("session %d failed unexpectedly: %+v", i, r)
		}
		if i == 2 {
			keys2 = k
		}
	}
	keys17, _, r17 := doE2EHandshake(t, h, "browser-sess-17", bundleDigest)
	if !r17.OK {
		t.Fatalf("17th session should evict oldest and succeed: got %+v", r17)
	}

	// Session 1 was evicted, so a subsequent request on browser-sess-1 must be rejected as unauthorized.
	var reqNonceEvicted [16]byte
	_, _ = rand.Read(reqNonceEvicted[:])
	evictedPermit := readerwire.SignE2EPermit(policyPriv, readerwire.E2EPermitParams{
		Vault:         h.binding.Vault,
		Revision:      h.binding.Revision,
		Lease:         h.binding.Lease,
		Generation:    h.binding.Generation,
		Viewer:        "alice",
		E2ESessionID:  "browser-sess-1",
		Operation:     readerwire.ActionSearch,
		RequestDigest: readerwire.E2ERequestDigest(readerwire.ActionSearch, query, reqNonceEvicted),
		Seq:           4,
		RequestNonce:  reqNonceEvicted,
		IssuedAtMS:    now.UnixMilli(),
		ExpiresAtMS:   now.UnixMilli() + 30_000,
	})
	evictedResp := sendE2ERequest(t, h, keys, bundleDigest, "browser-sess-1", 4, evictedPermit, query, true)
	if evictedResp.OK || evictedResp.Code != readerwire.CodeUnauthorized {
		t.Fatalf("evicted session 1 accepted request: got %+v want unauthorized", evictedResp)
	}

	// Sessions 2 and 17 must both continue working cleanly.
	for _, tc := range []struct {
		sessID string
		k      readerwire.E2ESessionKeys
	}{
		{sessID: "browser-sess-2", k: keys2},
		{sessID: "browser-sess-17", k: keys17},
	} {
		var n [16]byte
		_, _ = rand.Read(n[:])
		d := readerwire.E2ERequestDigest(readerwire.ActionSearch, query, n)
		p := readerwire.SignE2EPermit(policyPriv, readerwire.E2EPermitParams{
			Vault:         h.binding.Vault,
			Revision:      h.binding.Revision,
			Lease:         h.binding.Lease,
			Generation:    h.binding.Generation,
			Viewer:        "alice",
			E2ESessionID:  tc.sessID,
			Operation:     readerwire.ActionSearch,
			RequestDigest: d,
			Seq:           1,
			RequestNonce:  n,
			IssuedAtMS:    now.UnixMilli(),
			ExpiresAtMS:   now.UnixMilli() + 30_000,
		})
		resp := sendE2ERequest(t, h, tc.k, bundleDigest, tc.sessID, 1, p, query, true)
		plain := openGatedReply(tc.k, tc.sessID, 1, d, n, resp)
		var out pooledInnerSearchReply
		if err := json.Unmarshal(plain, &out); err != nil || !out.OK || len(out.IDs) != 1 {
			t.Fatalf("%s unexpected search reply: %+v err=%v", tc.sessID, out, err)
		}
	}
}

func TestPooledGuestPolicySignerValidationAndModeIsolation(t *testing.T) {
	cli := resolveTestCLI(t)
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	t.Setenv("RHIZOME_SQLITE_MMAP_SIZE", "0")

	keyA1, ctA1, err := snapshot.Build(context.Background(), cli, "alpha", "r1", 2)
	if err != nil {
		t.Fatalf("build alpha/r1: %v", err)
	}
	query, _ := snapshot.Fixture("alpha", "r1", 0)

	routerPub, routerPriv, _ := ed25519.GenerateKey(rand.Reader)
	policyPub, policyPriv, _ := ed25519.GenerateKey(rand.Reader)
	now := time.Unix(1700000000, 0)

	t.Run("NewPooledGuest rejects non-P256 DeliveryGatePubKey", func(t *testing.T) {
		rec := newFakePooledRecipient(t)
		xPriv, err := ecdh.X25519().GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		_, err = NewPooledGuest(PooledGuestConfig{
			Issuer:             routerPub,
			PolicySigner:       policyPub,
			DeliveryGatePubKey: xPriv.PublicKey(),
			Recipient:          rec,
			TmpDir:             tmp,
		})
		if !errors.Is(err, readerwire.ErrInvalidInput) {
			t.Fatalf("non-P256 DeliveryGatePubKey: got %v, want ErrInvalidInput", err)
		}
	})

	t.Run("E2E guest without DeliveryGatePubKey refuses seal_response=true with unauthorized", func(t *testing.T) {
		rec := newFakePooledRecipient(t)
		bundleDigest := "sha256:bundle-no-gate-key"
		h := startPooledHarness(t, routerPub, routerPriv, rec, PooledGuestConfig{
			Issuer:       routerPub,
			PolicySigner: policyPub,
			BundleDigest: bundleDigest,
			Recipient:    rec,
			TmpDir:       tmp,
			Now:          func() time.Time { return now },
		})
		h.handshake("run-no-gate", "alpha", "r1", 1, keyA1, ctA1)

		keys, _, hsResp := doE2EHandshake(t, h, "browser-no-gate", bundleDigest)
		if !hsResp.OK {
			t.Fatalf("e2e handshake failed: %+v", hsResp)
		}
		var reqNonce [16]byte
		_, _ = rand.Read(reqNonce[:])
		digest := readerwire.E2ERequestDigest(readerwire.ActionSearch, query, reqNonce)
		permit := readerwire.SignE2EPermit(policyPriv, readerwire.E2EPermitParams{
			Vault:         h.binding.Vault,
			Revision:      h.binding.Revision,
			Lease:         h.binding.Lease,
			Generation:    h.binding.Generation,
			Viewer:        "alice",
			E2ESessionID:  "browser-no-gate",
			Operation:     readerwire.ActionSearch,
			RequestDigest: digest,
			Seq:           1,
			RequestNonce:  reqNonce,
			IssuedAtMS:    now.UnixMilli(),
			ExpiresAtMS:   now.UnixMilli() + 30_000,
		})
		resp := sendE2ERequest(t, h, keys, bundleDigest, "browser-no-gate", 1, permit, query, true)
		if resp.OK || resp.Code != readerwire.CodeUnauthorized || resp.WrappedKey != "" {
			t.Fatalf("seal_response=true without DeliveryGatePubKey: got %+v, want unauthorized", resp)
		}
		// Direct mode (seal_response=false) works cleanly on an ungated guest.
		directResp := sendE2ERequest(t, h, keys, bundleDigest, "browser-no-gate", 1, permit, query, false)
		if !directResp.OK || directResp.WrappedKey != "" {
			t.Fatalf("direct mode without DeliveryGatePubKey: got %+v, want ok without wrapped_key", directResp)
		}
		directCT, err := readerwire.DecodeBase64Strict(directResp.Ciphertext, readerwire.MaxV2ReplyFrameBytes)
		if err != nil {
			t.Fatalf("decode direct ct: %v", err)
		}
		directAAD := readerwire.E2EResponseAAD(h.binding.Vault, h.binding.Revision, h.binding.Lease, h.binding.Generation, "browser-no-gate", bundleDigest, 1, digest, reqNonce)
		directPlain, err := readerwire.OpenE2EResponse(keys.G2BKey, keys.G2BIV, 1, directAAD, nil, directCT, nil)
		if err != nil {
			t.Fatalf("open direct response: %v", err)
		}
		var directOut pooledInnerSearchReply
		if err := json.Unmarshal(directPlain, &directOut); err != nil || !directOut.OK || len(directOut.IDs) != 1 {
			t.Fatalf("unexpected direct reply: %+v err=%v", directOut, err)
		}
	})

	t.Run("NewPooledGuest rejects PolicySigner equal to Issuer", func(t *testing.T) {
		rec := newFakePooledRecipient(t)
		_, err := NewPooledGuest(PooledGuestConfig{
			Issuer:       routerPub,
			PolicySigner: routerPub,
			Recipient:    rec,
			TmpDir:       tmp,
		})
		if !errors.Is(err, readerwire.ErrInvalidInput) {
			t.Fatalf("PolicySigner == Issuer: got %v, want ErrInvalidInput", err)
		}
	})

	t.Run("nil PolicySigner guest refuses OpE2EHandshake and OpE2ERequest", func(t *testing.T) {
		rec := newFakePooledRecipient(t)
		h := startPooledHarness(t, routerPub, routerPriv, rec, PooledGuestConfig{
			Issuer:    routerPub,
			Recipient: rec,
			TmpDir:    tmp,
			Now:       func() time.Time { return now },
		})
		h.handshake("run-legacy", "alpha", "r1", 1, keyA1, ctA1)

		_, _, hsResp := doE2EHandshake(t, h, "legacy-e2e-1", readerwire.DefaultBundleDigest)
		if hsResp.OK || hsResp.Code != readerwire.CodeUnauthorized {
			t.Fatalf("nil PolicySigner OpE2EHandshake: got %+v, want unauthorized", hsResp)
		}

		h.writeJSON(pooledE2ERequest{
			Version:      readerwire.PooledProtocolVersion,
			Op:           readerwire.OpE2ERequest,
			Lease:        h.binding.Lease,
			SessionID:    h.binding.SessionID,
			E2ESessionID: "legacy-e2e-1",
			Seq:          1,
			Ciphertext:   base64.StdEncoding.EncodeToString([]byte("opaque")),
		})
		var reqResp pooledE2EResponse
		if err := json.Unmarshal(h.readFrame(), &reqResp); err != nil {
			t.Fatalf("unmarshal legacy e2e req resp: %v", err)
		}
		if reqResp.OK || reqResp.Code != readerwire.CodeUnauthorized {
			t.Fatalf("nil PolicySigner OpE2ERequest: got %+v, want unauthorized", reqResp)
		}
	})

	t.Run("E2E guest with PolicySigner refuses plaintext OpRequest", func(t *testing.T) {
		rec := newFakePooledRecipient(t)
		h := startPooledHarness(t, routerPub, routerPriv, rec, PooledGuestConfig{
			Issuer:       routerPub,
			PolicySigner: policyPub,
			BundleDigest: "sha256:bundle-e2e-only",
			Recipient:    rec,
			TmpDir:       tmp,
			Now:          func() time.Time { return now },
		})
		h.handshake("run-e2e-only", "alpha", "r1", 1, keyA1, ctA1)

		req, _, _ := h.makeRequest("router-attacker", readerwire.ActionSearch, query, 1, now, now.Add(30*time.Second))
		h.writeJSON(req)
		var resp pooledErrorResponse
		if err := json.Unmarshal(h.readFrame(), &resp); err != nil {
			t.Fatalf("unmarshal plaintext OpRequest error: %v", err)
		}
		if resp.OK || resp.Code != readerwire.CodeUnauthorized {
			t.Fatalf("E2E guest accepted plaintext OpRequest: got %+v, want unauthorized", resp)
		}
		if err := h.waitExit(); !errors.Is(err, readerwire.ErrAuthFailed) {
			t.Fatalf("E2E guest exit err after plaintext OpRequest: got %v, want ErrAuthFailed", err)
		}
	})
}
