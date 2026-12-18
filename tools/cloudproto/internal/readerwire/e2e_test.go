package readerwire

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"testing"
	"time"
)

func TestE2EHandshakeKeysAndDirectionalNonces(t *testing.T) {
	browserECDH, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	vmECDH, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	vmSignPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	vmSignPubRaw, err := MarshalP256PublicKeyRaw(&vmSignPriv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}

	var bNonce, vNonce [32]byte
	_, _ = rand.Read(bNonce[:])
	_, _ = rand.Read(vNonce[:])

	params := E2EHandshakeParams{
		Vault:          "client-b",
		Revision:       "rev-42",
		Lease:          "lease-1",
		Generation:     7,
		BundleDigest:   "sha256:abc123",
		E2ESessionID:   "e2e-sess-1",
		BrowserNonce:   bNonce,
		VMNonce:        vNonce,
		BrowserECDHPub: browserECDH.PublicKey().Bytes(),
		VMECDHPub:      vmECDH.PublicKey().Bytes(),
		VMSignPub:      vmSignPubRaw,
	}
	transcript := E2EHandshakeTranscript(params)

	sig, err := SignP256Raw(vmSignPriv, transcript)
	if err != nil {
		t.Fatal(err)
	}
	parsedPub, err := ParseP256PublicKeyRaw(vmSignPubRaw)
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyP256Raw(parsedPub, transcript, sig[:]) {
		t.Fatal("valid P-256 raw signature rejected")
	}

	// Tampering transcript or signature must fail.
	tampered := append([]byte(nil), transcript...)
	tampered[len(tampered)-1] ^= 0x01
	if VerifyP256Raw(parsedPub, tampered, sig[:]) {
		t.Fatal("tampered transcript accepted")
	}
	badSig := sig
	badSig[0] ^= 0x80
	if VerifyP256Raw(parsedPub, transcript, badSig[:]) {
		t.Fatal("tampered signature accepted")
	}

	// Both sides derive identical directional keys.
	browserShared, err := browserECDH.ECDH(vmECDH.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	vmShared, err := vmECDH.ECDH(browserECDH.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	bKeys, err := DeriveE2ESessionKeys(browserShared, transcript)
	if err != nil {
		t.Fatal(err)
	}
	vKeys, err := DeriveE2ESessionKeys(vmShared, transcript)
	if err != nil {
		t.Fatal(err)
	}
	if bKeys != vKeys {
		t.Fatal("derived E2E session keys do not match")
	}
	if bytes.Equal(bKeys.B2GKey[:], bKeys.G2BKey[:]) {
		t.Fatal("B2GKey and G2BKey must be distinct")
	}
	if bytes.Equal(bKeys.B2GIV[:], bKeys.G2BIV[:]) {
		t.Fatal("B2GIV and G2BIV must be distinct")
	}

	// Different transcript produces different keys (domain/transcript binding).
	params2 := params
	params2.BundleDigest = "sha256:other"
	keys2, err := DeriveE2ESessionKeys(vmShared, E2EHandshakeTranscript(params2))
	if err != nil {
		t.Fatal(err)
	}
	if keys2.B2GKey == bKeys.B2GKey || keys2.G2BKey == bKeys.G2BKey {
		t.Fatal("different bundle digest produced identical keys")
	}

	// Nonce uniqueness across direction and sequence.
	n1 := DeriveE2ENonce(bKeys.B2GIV, DirE2EB2G, 1)
	n2 := DeriveE2ENonce(bKeys.B2GIV, DirE2EB2G, 2)
	n3 := DeriveE2ENonce(bKeys.B2GIV, DirE2EG2B, 1)
	if n1 == n2 || n1 == n3 || n2 == n3 {
		t.Fatal("directional nonces collided")
	}

	bKeys.Zero()
	if bKeys != (E2ESessionKeys{}) {
		t.Fatal("Zero did not clear keys")
	}
}

func TestE2EPermitSignAndVerify(t *testing.T) {
	policyPub, policyPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, otherPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	var reqNonce [16]byte
	_, _ = rand.Read(reqNonce[:])
	now := time.Now().UnixMilli()
	params := E2EPermitParams{
		Vault:         "alpha",
		Revision:      "r1",
		Lease:         "lease-1",
		Generation:    3,
		Viewer:        "alice@example.com",
		E2ESessionID:  "e2e-1",
		Operation:     ActionSearch,
		RequestDigest: E2ERequestDigest(ActionSearch, "secret query", reqNonce),
		Seq:           1,
		RequestNonce:  reqNonce,
		IssuedAtMS:    now,
		ExpiresAtMS:   now + 30_000,
	}

	permit := SignE2EPermit(policyPriv, params)
	got, err := VerifyE2EPermit(policyPub, permit)
	if err != nil {
		t.Fatalf("VerifyE2EPermit valid: %v", err)
	}
	if got != params {
		t.Fatalf("decoded permit mismatch: got %+v want %+v", got, params)
	}

	// Wrong signer must fail.
	forged := SignE2EPermit(otherPriv, params)
	if _, err := VerifyE2EPermit(policyPub, forged); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("forged permit: got %v want ErrAuthFailed", err)
	}

	// Mutating any field must fail.
	mut := permit
	mut.Seq = 2
	if _, err := VerifyE2EPermit(policyPub, mut); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("mutated seq: got %v want ErrAuthFailed", err)
	}

	// Distinct reqNonce values must produce distinct, unlinkable digests for the same query.
	var reqNonceOther [16]byte
	_, _ = rand.Read(reqNonceOther[:])
	if reqNonceOther == reqNonce {
		reqNonceOther[0] ^= 0xff
	}
	if E2ERequestDigest(ActionSearch, "secret query", reqNonce) == E2ERequestDigest(ActionSearch, "secret query", reqNonceOther) {
		t.Fatal("identical query with different reqNonce produced identical digest")
	}

	// Disallowed operation must fail.
	badOp := params
	badOp.Operation = ActionModelTurn
	if _, err := VerifyE2EPermit(policyPub, SignE2EPermit(policyPriv, badOp)); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("model-turn permit: got %v want ErrInvalidInput", err)
	}
}

func TestE2EResponseDirectAndSealedEnvelope(t *testing.T) {
	var g2bKey [32]byte
	var g2bIV [12]byte
	var reqNonce [16]byte
	_, _ = rand.Read(g2bKey[:])
	_, _ = rand.Read(g2bIV[:])
	_, _ = rand.Read(reqNonce[:])
	reqDigest := E2ERequestDigest(ActionRead, "n_0001", reqNonce)

	respAAD := E2EResponseAAD("alpha", "r1", "lease-1", 1, "e2e-1", DefaultBundleDigest, 4, reqDigest, reqNonce)
	keyAAD := E2EResponseKeyAAD("alpha", "r1", "lease-1", 1, "e2e-1", DefaultBundleDigest, 4, reqDigest, reqNonce)
	plain := []byte(`{"ok":true,"revision":"r1","body":"c2VjcmV0"}`)

	// Direct mode.
	ct, err := SealE2EResponse(g2bKey, g2bIV, 4, respAAD, plain)
	if err != nil {
		t.Fatal(err)
	}
	got, err := OpenE2EResponse(g2bKey, g2bIV, 4, respAAD, keyAAD, ct, nil)
	if err != nil || !bytes.Equal(got, plain) {
		t.Fatalf("direct open: got %q err %v", got, err)
	}

	// Sealed-envelope mode (wrapped per-response DEK).
	sealedCT, wrappedKey, err := SealE2EResponseWithWrappedKey(g2bKey, g2bIV, 4, respAAD, keyAAD, plain)
	if err != nil {
		t.Fatal(err)
	}
	// Without wrappedKey (withheld by DeliveryGate on revocation), decryption fails!
	if _, err := OpenE2EResponse(g2bKey, g2bIV, 4, respAAD, keyAAD, sealedCT, nil); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("sealed ciphertext decrypted without wrapped key: %v", err)
	}
	// With wrappedKey, decryption succeeds.
	got2, err := OpenE2EResponse(g2bKey, g2bIV, 4, respAAD, keyAAD, sealedCT, wrappedKey)
	if err != nil || !bytes.Equal(got2, plain) {
		t.Fatalf("sealed open: got %q err %v", got2, err)
	}
	// Cross-request splice (different seq or AAD) fails.
	wrongAAD := E2EResponseAAD("alpha", "r1", "lease-1", 1, "e2e-1", DefaultBundleDigest, 5, reqDigest, reqNonce)
	if _, err := OpenE2EResponse(g2bKey, g2bIV, 4, wrongAAD, keyAAD, sealedCT, wrappedKey); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("wrong AAD accepted: %v", err)
	}
}

func TestE2EReleaseManifestAndAttestCommitment(t *testing.T) {
	manifestPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	vmPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	vmPubRaw, err := MarshalP256PublicKeyRaw(&vmPriv.PublicKey)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().UnixMilli()
	m := E2EReleaseManifest{
		Vault:        "alpha",
		Revision:     "r1",
		Lease:        "lease-1",
		Generation:   1,
		BundleDigest: "sha256:bundle1",
		VMSignPub:    base64.StdEncoding.EncodeToString(vmPubRaw),
		IssuedAtMS:   now,
		ExpiresAtMS:  now + 60_000,
	}
	signed, err := SignE2EReleaseManifest(manifestPriv, m)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyE2EReleaseManifest(&manifestPriv.PublicKey, signed); err != nil {
		t.Fatalf("VerifyE2EReleaseManifest valid: %v", err)
	}
	bad := signed
	bad.BundleDigest = "sha256:other"
	if err := VerifyE2EReleaseManifest(&manifestPriv.PublicKey, bad); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("mutated manifest accepted: %v", err)
	}

	c1 := E2EAttestCommitment([]byte("assign-1"), vmPubRaw, "sha256:bundle1")
	c2 := E2EAttestCommitment([]byte("assign-1"), vmPubRaw, "sha256:bundle2")
	if c1 == c2 {
		t.Fatal("attest commitment did not bind bundle digest")
	}
}

func TestSealAndOpenForDeliveryGate(t *testing.T) {
	gatePriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	wrongGatePriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	x25519Priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	var g2bKey [32]byte
	var g2bIV [12]byte
	var reqNonce [16]byte
	_, _ = rand.Read(g2bKey[:])
	_, _ = rand.Read(g2bIV[:])
	_, _ = rand.Read(reqNonce[:])
	reqDigest := E2ERequestDigest(ActionRead, "n_0007", reqNonce)

	respAAD := E2EResponseAAD("alpha", "r1", "lease-1", 2, "e2e-gate-1", DefaultBundleDigest, 9, reqDigest, reqNonce)
	keyAAD := E2EResponseKeyAAD("alpha", "r1", "lease-1", 2, "e2e-gate-1", DefaultBundleDigest, 9, reqDigest, reqNonce)
	plain := []byte(`{"ok":true,"revision":"r1","body":"c2VjcmV0LW5vdGU="}`)

	sealedCT, browserWrapped, err := SealE2EResponseWithWrappedKey(g2bKey, g2bIV, 9, respAAD, keyAAD, plain)
	if err != nil {
		t.Fatalf("SealE2EResponseWithWrappedKey: %v", err)
	}

	gateWrapped, err := SealForDeliveryGate(gatePriv.PublicKey(), keyAAD, browserWrapped)
	if err != nil {
		t.Fatalf("SealForDeliveryGate: %v", err)
	}
	// 65B ephemeral P-256 pubkey + (32B DEK + 16B inner GCM tag) + 16B outer GCM tag = 129 bytes.
	if wantLen := E2EP256PublicKeySize + len(browserWrapped) + 16; len(gateWrapped) != wantLen {
		t.Fatalf("gateWrapped length = %d, want %d", len(gateWrapped), wantLen)
	}

	// Fresh ephemeral keypair per seal produces distinct ciphertexts.
	gateWrapped2, err := SealForDeliveryGate(gatePriv.PublicKey(), keyAAD, browserWrapped)
	if err != nil {
		t.Fatalf("second SealForDeliveryGate: %v", err)
	}
	if bytes.Equal(gateWrapped, gateWrapped2) {
		t.Fatal("two SealForDeliveryGate calls produced identical output")
	}

	// Direct browser unwrap WITHOUT DeliveryGate private key MUST fail!
	if _, err := OpenE2EResponse(g2bKey, g2bIV, 9, respAAD, keyAAD, sealedCT, gateWrapped); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("browser decrypted gate-wrapped key directly without DeliveryGate: %v", err)
	}

	// Wrong DeliveryGate private key MUST fail.
	if _, err := OpenForDeliveryGate(wrongGatePriv, keyAAD, gateWrapped); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("wrong gate key accepted: %v", err)
	}

	// Mismatched AAD MUST fail.
	wrongKeyAAD := E2EResponseKeyAAD("alpha", "r1", "lease-1", 2, "e2e-gate-1", DefaultBundleDigest, 10, reqDigest, reqNonce)
	if _, err := OpenForDeliveryGate(gatePriv, wrongKeyAAD, gateWrapped); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("wrong AAD accepted: %v", err)
	}

	// Tampered ephemeral pubkey, tampered ciphertext, or truncated input MUST fail.
	tamperedPub := append([]byte(nil), gateWrapped...)
	tamperedPub[10] ^= 0x01
	if _, err := OpenForDeliveryGate(gatePriv, keyAAD, tamperedPub); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("tampered ephPub accepted: %v", err)
	}
	tamperedCT := append([]byte(nil), gateWrapped...)
	tamperedCT[len(tamperedCT)-1] ^= 0x80
	if _, err := OpenForDeliveryGate(gatePriv, keyAAD, tamperedCT); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("tampered ct accepted: %v", err)
	}
	if _, err := OpenForDeliveryGate(gatePriv, keyAAD, gateWrapped[:E2EP256PublicKeySize+16]); !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("truncated gateWrapped accepted: %v", err)
	}

	// Invalid key / empty input rejected with ErrInvalidInput.
	if _, err := SealForDeliveryGate(nil, keyAAD, browserWrapped); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("nil gate pub: got %v want ErrInvalidInput", err)
	}
	if _, err := SealForDeliveryGate(x25519Priv.PublicKey(), keyAAD, browserWrapped); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("x25519 gate pub: got %v want ErrInvalidInput", err)
	}
	if _, err := SealForDeliveryGate(gatePriv.PublicKey(), keyAAD, nil); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("empty browserWrapped: got %v want ErrInvalidInput", err)
	}
	if _, err := OpenForDeliveryGate(nil, keyAAD, gateWrapped); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("nil gate priv: got %v want ErrInvalidInput", err)
	}
	if _, err := OpenForDeliveryGate(x25519Priv, keyAAD, gateWrapped); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("x25519 gate priv: got %v want ErrInvalidInput", err)
	}

	// Authorized DeliveryGate unwraps browserWrappedKey; browser then decrypts exact plaintext.
	unwrapped, err := OpenForDeliveryGate(gatePriv, keyAAD, gateWrapped)
	if err != nil {
		t.Fatalf("OpenForDeliveryGate valid: %v", err)
	}
	if !bytes.Equal(unwrapped, browserWrapped) {
		t.Fatal("unwrapped browserWrappedKey does not match original")
	}
	gotPlain, err := OpenE2EResponse(g2bKey, g2bIV, 9, respAAD, keyAAD, sealedCT, unwrapped)
	if err != nil || !bytes.Equal(gotPlain, plain) {
		t.Fatalf("browser decrypt after gate unwrap: got %q err=%v", gotPlain, err)
	}
}
