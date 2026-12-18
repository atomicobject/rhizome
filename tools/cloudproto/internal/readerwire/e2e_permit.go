package readerwire

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
)

// E2EPermitParams are the decoded, verified fields of a policy-signed E2E permit.
type E2EPermitParams struct {
	Vault         string
	Revision      string
	Lease         string
	Generation    uint64
	Viewer        string
	E2ESessionID  string
	Operation     string
	RequestDigest [32]byte
	Seq           uint64
	RequestNonce  [E2ERequestNonceSize]byte
	IssuedAtMS    int64
	ExpiresAtMS   int64
}

// E2EPermit is the wire JSON representation of a single-use policy permit
// signed by the independent PolicySigner and verified inside the confidential VM.
type E2EPermit struct {
	Vault         string `json:"vault"`
	Revision      string `json:"revision"`
	Lease         string `json:"lease"`
	Generation    uint64 `json:"generation"`
	Viewer        string `json:"viewer"`
	E2ESessionID  string `json:"e2e_session_id"`
	Operation     string `json:"operation"`
	RequestDigest string `json:"request_digest"`
	Seq           uint64 `json:"seq"`
	RequestNonce  string `json:"request_nonce"`
	IssuedAtMS    int64  `json:"issued_at_ms"`
	ExpiresAtMS   int64  `json:"expires_at_ms"`
	Signature     string `json:"signature"`
}

// E2EPermitTranscript returns the canonical binary transcript signed by PolicySigner.
func E2EPermitTranscript(p E2EPermitParams) []byte {
	out := make([]byte, 0, 384)
	out = appendLPString(out, domainE2EPermit)
	out = appendLPString(out, p.Vault)
	out = appendLPString(out, p.Revision)
	out = appendLPString(out, p.Lease)
	out = appendBE64(out, p.Generation)
	out = appendLPString(out, p.Viewer)
	out = appendLPString(out, p.E2ESessionID)
	out = appendLPString(out, p.Operation)
	out = appendLP(out, p.RequestDigest[:])
	out = appendBE64(out, p.Seq)
	out = appendLP(out, p.RequestNonce[:])
	out = appendBE64(out, uint64(p.IssuedAtMS))
	out = appendBE64(out, uint64(p.ExpiresAtMS))
	return out
}

// SignE2EPermit signs an E2E request permit with the PolicySigner Ed25519 key.
func SignE2EPermit(signer ed25519.PrivateKey, p E2EPermitParams) E2EPermit {
	sig := ed25519.Sign(signer, E2EPermitTranscript(p))
	return E2EPermit{
		Vault:         p.Vault,
		Revision:      p.Revision,
		Lease:         p.Lease,
		Generation:    p.Generation,
		Viewer:        p.Viewer,
		E2ESessionID:  p.E2ESessionID,
		Operation:     p.Operation,
		RequestDigest: hex.EncodeToString(p.RequestDigest[:]),
		Seq:           p.Seq,
		RequestNonce:  base64.StdEncoding.EncodeToString(p.RequestNonce[:]),
		IssuedAtMS:    p.IssuedAtMS,
		ExpiresAtMS:   p.ExpiresAtMS,
		Signature:     base64.StdEncoding.EncodeToString(sig),
	}
}

// VerifyE2EPermit parses and cryptographically verifies an E2E permit against policyPub.
func VerifyE2EPermit(policyPub ed25519.PublicKey, permit E2EPermit) (E2EPermitParams, error) {
	if len(policyPub) != ed25519.PublicKeySize {
		return E2EPermitParams{}, ErrInvalidInput
	}
	if ValidateLabel(permit.Vault) != nil ||
		ValidateLabel(permit.Revision) != nil ||
		ValidateLabel(permit.Lease) != nil ||
		ValidateToken(permit.Viewer) != nil ||
		ValidateToken(permit.E2ESessionID) != nil {
		return E2EPermitParams{}, ErrInvalidInput
	}
	if permit.Operation != ActionSearch && permit.Operation != ActionRead && permit.Operation != ActionBrowse {
		return E2EPermitParams{}, ErrInvalidInput
	}
	if permit.Seq == 0 {
		return E2EPermitParams{}, ErrInvalidInput
	}
	if permit.IssuedAtMS <= 0 || permit.ExpiresAtMS <= permit.IssuedAtMS ||
		permit.ExpiresAtMS-permit.IssuedAtMS > MaxGrantTTL.Milliseconds() {
		return E2EPermitParams{}, ErrAuthFailed
	}
	reqDigest, err := DecodeHex32(permit.RequestDigest)
	if err != nil {
		return E2EPermitParams{}, ErrInvalidInput
	}
	reqNonceSlice, err := DecodeBase64Exact(permit.RequestNonce, E2ERequestNonceSize)
	if err != nil {
		return E2EPermitParams{}, ErrInvalidInput
	}
	var reqNonce [E2ERequestNonceSize]byte
	copy(reqNonce[:], reqNonceSlice)

	sigBytes, err := DecodeBase64Exact(permit.Signature, ed25519.SignatureSize)
	if err != nil {
		return E2EPermitParams{}, ErrAuthFailed
	}

	params := E2EPermitParams{
		Vault:         permit.Vault,
		Revision:      permit.Revision,
		Lease:         permit.Lease,
		Generation:    permit.Generation,
		Viewer:        permit.Viewer,
		E2ESessionID:  permit.E2ESessionID,
		Operation:     permit.Operation,
		RequestDigest: reqDigest,
		Seq:           permit.Seq,
		RequestNonce:  reqNonce,
		IssuedAtMS:    permit.IssuedAtMS,
		ExpiresAtMS:   permit.ExpiresAtMS,
	}
	if !ed25519.Verify(policyPub, E2EPermitTranscript(params), sigBytes) {
		return E2EPermitParams{}, ErrAuthFailed
	}
	return params, nil
}

// E2EReleaseManifest describes an independently approved VM assignment and
// release bundle that the browser verifies before trusting an E2E handshake.
type E2EReleaseManifest struct {
	Vault        string `json:"vault"`
	Revision     string `json:"revision"`
	Lease        string `json:"lease"`
	Generation   uint64 `json:"generation"`
	BundleDigest string `json:"bundle_digest"`
	VMSignPub    string `json:"vm_sign_pub"`
	IssuedAtMS   int64  `json:"issued_at_ms"`
	ExpiresAtMS  int64  `json:"expires_at_ms"`
	Signature    string `json:"signature,omitempty"`
}

// E2EReleaseManifestTranscript returns the canonical encoding signed by an
// independent release/manifest authority using ECDSA P-256 SHA-256.
func E2EReleaseManifestTranscript(m E2EReleaseManifest) ([]byte, error) {
	vmSignPub, err := DecodeBase64Exact(m.VMSignPub, E2EP256PublicKeySize)
	if err != nil {
		return nil, ErrInvalidInput
	}
	if _, err := ParseP256PublicKeyRaw(vmSignPub); err != nil {
		return nil, err
	}
	out := make([]byte, 0, 256)
	out = appendLPString(out, domainE2EManifest)
	out = appendLPString(out, m.Vault)
	out = appendLPString(out, m.Revision)
	out = appendLPString(out, m.Lease)
	out = appendBE64(out, m.Generation)
	out = appendLPString(out, m.BundleDigest)
	out = appendLP(out, vmSignPub)
	out = appendBE64(out, uint64(m.IssuedAtMS))
	out = appendBE64(out, uint64(m.ExpiresAtMS))
	return out, nil
}

// SignE2EReleaseManifest signs a release manifest using IEEE P1363 ECDSA P-256.
func SignE2EReleaseManifest(signer *ecdsa.PrivateKey, m E2EReleaseManifest) (E2EReleaseManifest, error) {
	transcript, err := E2EReleaseManifestTranscript(m)
	if err != nil {
		return E2EReleaseManifest{}, err
	}
	sig, err := SignP256Raw(signer, transcript)
	if err != nil {
		return E2EReleaseManifest{}, err
	}
	m.Signature = base64.StdEncoding.EncodeToString(sig[:])
	return m, nil
}

// VerifyE2EReleaseManifest verifies a release manifest signature.
func VerifyE2EReleaseManifest(pub *ecdsa.PublicKey, m E2EReleaseManifest) error {
	transcript, err := E2EReleaseManifestTranscript(m)
	if err != nil {
		return err
	}
	sig, err := DecodeBase64Exact(m.Signature, E2EP256SignatureSize)
	if err != nil {
		return ErrAuthFailed
	}
	if !VerifyP256Raw(pub, transcript, sig) {
		return ErrAuthFailed
	}
	return nil
}

// SealE2EResponse encrypts an E2E response payload directly under g2bKey.
func SealE2EResponse(g2bKey [32]byte, g2bIV [12]byte, seq uint64, respAAD, plain []byte) ([]byte, error) {
	nonce := DeriveE2ENonce(g2bIV, DirE2EG2B, seq)
	return SealAESGCM(g2bKey, nonce, plain, respAAD)
}

// SealE2EResponseWithWrappedKey encrypts an E2E response payload under a fresh
// per-response DEK and wraps that DEK under g2bKey so an external DeliveryGate
// can withhold wrappedKey if viewer access is revoked before delivery.
func SealE2EResponseWithWrappedKey(g2bKey [32]byte, g2bIV [12]byte, seq uint64, respAAD, respKeyAAD, plain []byte) (ciphertext, wrappedKey []byte, err error) {
	var dek [32]byte
	defer ZeroBytes(dek[:])
	if _, err := rand.Read(dek[:]); err != nil {
		return nil, nil, err
	}
	bodyNonce := DeriveE2ENonce(g2bIV, DirE2EG2B, seq)
	ciphertext, err = SealAESGCM(dek, bodyNonce, plain, respAAD)
	if err != nil {
		return nil, nil, err
	}
	keyNonce := DeriveE2ENonce(g2bIV, DirE2EG2BKey, seq)
	wrappedKey, err = SealAESGCM(g2bKey, keyNonce, dek[:], respKeyAAD)
	if err != nil {
		return nil, nil, err
	}
	return ciphertext, wrappedKey, nil
}

// OpenE2EResponse decrypts an E2E response payload in either direct mode
// (wrappedKey empty) or sealed-envelope mode (wrappedKey present).
func OpenE2EResponse(g2bKey [32]byte, g2bIV [12]byte, seq uint64, respAAD, respKeyAAD, ciphertext, wrappedKey []byte) ([]byte, error) {
	key := g2bKey
	if len(wrappedKey) > 0 {
		keyNonce := DeriveE2ENonce(g2bIV, DirE2EG2BKey, seq)
		dekSlice, err := OpenAESGCM(g2bKey, keyNonce, wrappedKey, respKeyAAD)
		if err != nil {
			return nil, ErrAuthFailed
		}
		defer ZeroBytes(dekSlice)
		if len(dekSlice) != 32 {
			return nil, ErrAuthFailed
		}
		var dek [32]byte
		copy(dek[:], dekSlice)
		defer ZeroBytes(dek[:])
		key = dek
	}
	bodyNonce := DeriveE2ENonce(g2bIV, DirE2EG2B, seq)
	return OpenAESGCM(key, bodyNonce, ciphertext, respAAD)
}

func deriveGateWrapMaterial(sharedSecret, ephPubBytes, gatePubBytes, aad []byte) ([32]byte, [12]byte, error) {
	var (
		wrapAES [32]byte
		wrapIV  [12]byte
	)
	if len(sharedSecret) != 32 || len(ephPubBytes) != E2EP256PublicKeySize || len(gatePubBytes) != E2EP256PublicKeySize {
		return wrapAES, wrapIV, fmt.Errorf("%w: invalid delivery gate wrap inputs", ErrInvalidInput)
	}
	h := sha256.New()
	_, _ = h.Write(ephPubBytes)
	_, _ = h.Write(gatePubBytes)
	_, _ = h.Write(aad)
	salt := h.Sum(nil)
	defer ZeroBytes(salt)

	aesBytes, err := hkdf.Key(sha256.New, sharedSecret, salt, domainE2EGateWrap, 32)
	if err != nil {
		return wrapAES, wrapIV, err
	}
	ivBytes, err := hkdf.Key(sha256.New, sharedSecret, salt, domainE2EGateIV, 12)
	if err != nil {
		ZeroBytes(aesBytes)
		return wrapAES, wrapIV, err
	}
	copy(wrapAES[:], aesBytes)
	copy(wrapIV[:], ivBytes)
	ZeroBytes(aesBytes)
	ZeroBytes(ivBytes)
	return wrapAES, wrapIV, nil
}

// SealForDeliveryGate double-wraps browserWrappedKey to the trusted
// DeliveryGate's P-256 ECDH public key using ephemeral ECDH + HKDF-SHA256 +
// AES-256-GCM bound to aad. Returns ephPub(65B uncompressed P-256) || ct.
// An untrusted relay capturing the wire response cannot bypass DeliveryGate,
// while DeliveryGate itself still cannot decrypt the reply plaintext because
// browserWrappedKey remains encrypted under G2BKey.
func SealForDeliveryGate(gatePub *ecdh.PublicKey, aad, browserWrappedKey []byte) ([]byte, error) {
	if gatePub == nil || gatePub.Curve() != ecdh.P256() || len(browserWrappedKey) == 0 {
		return nil, fmt.Errorf("%w: P-256 delivery gate public key and wrapped key required", ErrInvalidInput)
	}
	eph, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	shared, err := eph.ECDH(gatePub)
	if err != nil {
		return nil, fmt.Errorf("%w: delivery gate ecdh: %v", ErrInvalidInput, err)
	}
	defer ZeroBytes(shared)

	ephPubBytes := eph.PublicKey().Bytes()
	gatePubBytes := gatePub.Bytes()
	wrapAES, wrapIV, err := deriveGateWrapMaterial(shared, ephPubBytes, gatePubBytes, aad)
	if err != nil {
		return nil, err
	}
	defer ZeroBytes(wrapAES[:])
	defer ZeroBytes(wrapIV[:])

	ct, err := SealAESGCM(wrapAES, wrapIV, browserWrappedKey, aad)
	if err != nil {
		return nil, err
	}
	out := make([]byte, len(ephPubBytes)+len(ct))
	copy(out, ephPubBytes)
	copy(out[len(ephPubBytes):], ct)
	return out, nil
}

// OpenForDeliveryGate strips the outer DeliveryGate ECDH + AES-256-GCM layer
// using DeliveryGate's P-256 private key, returning browserWrappedKey for
// release to an authorized viewer. Fails closed on wrong gate key, tampered
// bytes, or mismatched aad.
func OpenForDeliveryGate(gatePriv *ecdh.PrivateKey, aad, gateWrappedKey []byte) ([]byte, error) {
	if gatePriv == nil || gatePriv.Curve() != ecdh.P256() {
		return nil, fmt.Errorf("%w: P-256 delivery gate private key required", ErrInvalidInput)
	}
	if len(gateWrappedKey) <= E2EP256PublicKeySize+16 {
		return nil, ErrAuthFailed
	}
	ephPubBytes := gateWrappedKey[:E2EP256PublicKeySize]
	ct := gateWrappedKey[E2EP256PublicKeySize:]
	ephPub, err := ParseP256ECDHPublicKeyRaw(ephPubBytes)
	if err != nil {
		return nil, ErrAuthFailed
	}
	shared, err := gatePriv.ECDH(ephPub)
	if err != nil {
		return nil, ErrAuthFailed
	}
	defer ZeroBytes(shared)

	gatePubBytes := gatePriv.PublicKey().Bytes()
	wrapAES, wrapIV, err := deriveGateWrapMaterial(shared, ephPubBytes, gatePubBytes, aad)
	if err != nil {
		return nil, ErrAuthFailed
	}
	defer ZeroBytes(wrapAES[:])
	defer ZeroBytes(wrapIV[:])

	plain, err := OpenAESGCM(wrapAES, wrapIV, ct, aad)
	if err != nil || len(plain) == 0 {
		return nil, ErrAuthFailed
	}
	return plain, nil
}
