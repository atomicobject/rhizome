package readerwire

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"fmt"
	"math/big"
)

const (
	OpE2EHandshake = "e2e-handshake"
	OpE2ERequest   = "e2e-request"

	DefaultBundleDigest = "reader-v2"

	DirE2EB2G    byte = 0x01
	DirE2EG2B    byte = 0x02
	DirE2EG2BKey byte = 0x03

	E2EP256PublicKeySize = 65
	E2EP256SignatureSize = 64
	E2ENonceSize         = 32
	E2ERequestNonceSize  = 16
	MaxE2ESessions       = 16
)

const (
	domainE2EHandshake   = "rhizome-e2e-handshake-v1"
	domainE2EVMIdentity  = "rhizome-e2e-vm-identity-v1"
	domainE2EB2G         = "rhizome-e2e-b2g-key-v1"
	domainE2EB2GIV       = "rhizome-e2e-b2g-iv-v1"
	domainE2EG2B         = "rhizome-e2e-g2b-key-v1"
	domainE2EG2BIV       = "rhizome-e2e-g2b-iv-v1"
	domainE2EReqAAD      = "rhizome-e2e-req-aad-v1"
	domainE2ERespAAD     = "rhizome-e2e-resp-aad-v1"
	domainE2ERespWrapAAD = "rhizome-e2e-resp-key-aad-v1"
	domainE2EGateWrap    = "rhizome-e2e-gate-wrap-v1"
	domainE2EGateIV      = "rhizome-e2e-gate-iv-v1"
	domainE2EPermit      = "rhizome-e2e-permit-v1"
	domainE2EReqDigest   = "rhizome-e2e-req-digest-v1"
	domainE2EManifest    = "rhizome-e2e-manifest-v1"
)

// E2ESessionKeys holds the directional AES-256-GCM traffic keys and IVs
// established directly between a browser and a confidential VM.
type E2ESessionKeys struct {
	B2GKey [32]byte
	B2GIV  [12]byte
	G2BKey [32]byte
	G2BIV  [12]byte
}

func (k *E2ESessionKeys) Zero() {
	ZeroBytes(k.B2GKey[:])
	ZeroBytes(k.B2GIV[:])
	ZeroBytes(k.G2BKey[:])
	ZeroBytes(k.G2BIV[:])
}

// E2EHandshakeParams contains all transcript fields bound into the browser-to-VM
// ECDH P-256 handshake and signed by the VM's ECDSA P-256 identity key.
type E2EHandshakeParams struct {
	Vault          string
	Revision       string
	Lease          string
	Generation     uint64
	BundleDigest   string
	E2ESessionID   string
	BrowserNonce   [E2ENonceSize]byte
	VMNonce        [E2ENonceSize]byte
	BrowserECDHPub []byte
	VMECDHPub      []byte
	VMSignPub      []byte
}

// E2EHandshakeTranscript returns the canonical length-prefixed binary encoding
// signed by the VM and hashed as the HKDF salt.
func E2EHandshakeTranscript(p E2EHandshakeParams) []byte {
	out := make([]byte, 0, 448)
	out = appendLPString(out, domainE2EHandshake)
	out = appendLPString(out, p.Vault)
	out = appendLPString(out, p.Revision)
	out = appendLPString(out, p.Lease)
	out = appendBE64(out, p.Generation)
	out = appendLPString(out, p.BundleDigest)
	out = appendLPString(out, p.E2ESessionID)
	out = appendLP(out, p.BrowserNonce[:])
	out = appendLP(out, p.VMNonce[:])
	out = appendLP(out, p.BrowserECDHPub)
	out = appendLP(out, p.VMECDHPub)
	out = appendLP(out, p.VMSignPub)
	return out
}

// E2EAttestCommitment binds the VM's E2E ECDSA P-256 identity public key and
// verified bundle digest to the assignment transcript.
func E2EAttestCommitment(assignTranscript []byte, vmSignPub []byte, bundleDigest string) [32]byte {
	out := make([]byte, 0, len(domainE2EVMIdentity)+len(assignTranscript)+len(vmSignPub)+len(bundleDigest)+16)
	out = appendLPString(out, domainE2EVMIdentity)
	out = appendLP(out, assignTranscript)
	out = appendLP(out, vmSignPub)
	out = appendLPString(out, bundleDigest)
	return sha256.Sum256(out)
}

// DeriveE2ESessionKeys derives directional AES-256-GCM keys and 12-byte IVs
// from an ECDH P-256 shared secret and the handshake transcript using HKDF-SHA256.
func DeriveE2ESessionKeys(sharedSecret []byte, handshakeTranscript []byte) (E2ESessionKeys, error) {
	if len(sharedSecret) != 32 {
		return E2ESessionKeys{}, fmt.Errorf("%w: invalid e2e shared secret length", ErrInvalidInput)
	}
	salt := sha256.Sum256(handshakeTranscript)
	var keys E2ESessionKeys

	b2gKey, err := hkdf.Key(sha256.New, sharedSecret, salt[:], domainE2EB2G, 32)
	if err != nil {
		return E2ESessionKeys{}, err
	}
	b2gIV, err := hkdf.Key(sha256.New, sharedSecret, salt[:], domainE2EB2GIV, 12)
	if err != nil {
		ZeroBytes(b2gKey)
		return E2ESessionKeys{}, err
	}
	g2bKey, err := hkdf.Key(sha256.New, sharedSecret, salt[:], domainE2EG2B, 32)
	if err != nil {
		ZeroBytes(b2gKey)
		ZeroBytes(b2gIV)
		return E2ESessionKeys{}, err
	}
	g2bIV, err := hkdf.Key(sha256.New, sharedSecret, salt[:], domainE2EG2BIV, 12)
	if err != nil {
		ZeroBytes(b2gKey)
		ZeroBytes(b2gIV)
		ZeroBytes(g2bKey)
		return E2ESessionKeys{}, err
	}

	copy(keys.B2GKey[:], b2gKey)
	copy(keys.B2GIV[:], b2gIV)
	copy(keys.G2BKey[:], g2bKey)
	copy(keys.G2BIV[:], g2bIV)
	ZeroBytes(b2gKey)
	ZeroBytes(b2gIV)
	ZeroBytes(g2bKey)
	ZeroBytes(g2bIV)
	return keys, nil
}

// DeriveE2ENonce computes the directional AES-GCM nonce by XORing iv with
// [0, 0, 0, dir, bigEndian64(seq)].
func DeriveE2ENonce(iv [12]byte, dir byte, seq uint64) [12]byte {
	return DeriveDirectionalNonceV2(iv, dir, seq)
}

// E2ERequestDigest hashes the operation, value, and per-request nonce with
// canonical framing so identical queries produce unlinkable digests.
func E2ERequestDigest(operation, value string, reqNonce [E2ERequestNonceSize]byte) [32]byte {
	buf := make([]byte, 0, len(domainE2EReqDigest)+len(operation)+len(value)+len(reqNonce)+16)
	buf = appendLPString(buf, domainE2EReqDigest)
	buf = appendLPString(buf, operation)
	buf = appendLPString(buf, value)
	buf = appendLP(buf, reqNonce[:])
	return sha256.Sum256(buf)
}

// E2ERequestAAD returns canonical AAD for browser-to-guest E2E requests.
func E2ERequestAAD(vault, revision, lease string, generation uint64, e2eSessionID, bundleDigest string, seq uint64) []byte {
	out := make([]byte, 0, 256)
	out = appendLPString(out, domainE2EReqAAD)
	out = appendLPString(out, vault)
	out = appendLPString(out, revision)
	out = appendLPString(out, lease)
	out = appendBE64(out, generation)
	out = appendLPString(out, e2eSessionID)
	out = appendLPString(out, bundleDigest)
	out = appendBE64(out, seq)
	return out
}

// E2EResponseAAD returns canonical AAD for guest-to-browser E2E responses.
func E2EResponseAAD(vault, revision, lease string, generation uint64, e2eSessionID, bundleDigest string, seq uint64, reqDigest [32]byte, reqNonce [E2ERequestNonceSize]byte) []byte {
	return e2eResponseAADWithDomain(domainE2ERespAAD, vault, revision, lease, generation, e2eSessionID, bundleDigest, seq, reqDigest, reqNonce)
}

// E2EResponseKeyAAD returns canonical AAD for wrapped per-response DEKs in
// sealed-envelope delivery mode.
func E2EResponseKeyAAD(vault, revision, lease string, generation uint64, e2eSessionID, bundleDigest string, seq uint64, reqDigest [32]byte, reqNonce [E2ERequestNonceSize]byte) []byte {
	return e2eResponseAADWithDomain(domainE2ERespWrapAAD, vault, revision, lease, generation, e2eSessionID, bundleDigest, seq, reqDigest, reqNonce)
}

func e2eResponseAADWithDomain(domain, vault, revision, lease string, generation uint64, e2eSessionID, bundleDigest string, seq uint64, reqDigest [32]byte, reqNonce [E2ERequestNonceSize]byte) []byte {
	out := make([]byte, 0, 320)
	out = appendLPString(out, domain)
	out = appendLPString(out, vault)
	out = appendLPString(out, revision)
	out = appendLPString(out, lease)
	out = appendBE64(out, generation)
	out = appendLPString(out, e2eSessionID)
	out = appendLPString(out, bundleDigest)
	out = appendBE64(out, seq)
	out = appendLP(out, reqDigest[:])
	out = appendLP(out, reqNonce[:])
	return out
}

// MarshalP256PublicKeyRaw returns the 65-byte uncompressed SEC1 encoding
// (0x04 || X || Y) matching WebCrypto's "raw" P-256 format.
func MarshalP256PublicKeyRaw(pub *ecdsa.PublicKey) ([]byte, error) {
	if pub == nil || pub.Curve != elliptic.P256() {
		return nil, fmt.Errorf("%w: public key must be P-256", ErrInvalidInput)
	}
	raw, err := pub.Bytes()
	if err != nil {
		return nil, fmt.Errorf("%w: marshal P-256 key: %v", ErrInvalidInput, err)
	}
	if len(raw) != E2EP256PublicKeySize || raw[0] != 0x04 {
		return nil, fmt.Errorf("%w: unexpected P-256 encoding", ErrInvalidInput)
	}
	return raw, nil
}

// ParseP256ECDHPublicKeyRaw validates and parses a 65-byte uncompressed SEC1 P-256 key.
func ParseP256ECDHPublicKeyRaw(raw []byte) (*ecdh.PublicKey, error) {
	if len(raw) != E2EP256PublicKeySize || raw[0] != 0x04 {
		return nil, fmt.Errorf("%w: invalid uncompressed P-256 public key", ErrInvalidInput)
	}
	pub, err := ecdh.P256().NewPublicKey(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid P-256 point: %v", ErrInvalidInput, err)
	}
	return pub, nil
}

// ParseP256PublicKeyRaw validates and parses a 65-byte uncompressed SEC1 P-256
// ECDSA public key.
func ParseP256PublicKeyRaw(raw []byte) (*ecdsa.PublicKey, error) {
	if len(raw) != E2EP256PublicKeySize || raw[0] != 0x04 {
		return nil, fmt.Errorf("%w: invalid uncompressed P-256 public key", ErrInvalidInput)
	}
	pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), raw)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid P-256 point: %v", ErrInvalidInput, err)
	}
	return pub, nil
}

// SignP256Raw signs SHA-256(msg) with ECDSA P-256 and encodes the signature in
// WebCrypto's native IEEE P1363 64-byte raw format (r || s).
func SignP256Raw(priv *ecdsa.PrivateKey, msg []byte) ([E2EP256SignatureSize]byte, error) {
	var out [E2EP256SignatureSize]byte
	if priv == nil || priv.Curve != elliptic.P256() {
		return out, fmt.Errorf("%w: private key must be P-256", ErrInvalidInput)
	}
	digest := sha256.Sum256(msg)
	r, s, err := ecdsa.Sign(rand.Reader, priv, digest[:])
	if err != nil {
		return out, err
	}
	r.FillBytes(out[0:32])
	s.FillBytes(out[32:64])
	return out, nil
}

// VerifyP256Raw verifies a 64-byte IEEE P1363 ECDSA P-256 signature over SHA-256(msg).
func VerifyP256Raw(pub *ecdsa.PublicKey, msg []byte, sig []byte) bool {
	if pub == nil || pub.Curve != elliptic.P256() || len(sig) != E2EP256SignatureSize {
		return false
	}
	r := new(big.Int).SetBytes(sig[0:32])
	s := new(big.Int).SetBytes(sig[32:64])
	if r.Sign() <= 0 || s.Sign() <= 0 {
		return false
	}
	digest := sha256.Sum256(msg)
	return ecdsa.Verify(pub, digest[:], r, s)
}

// ConstantTimeEqualBytes reports whether a and b have identical contents.
func ConstantTimeEqualBytes(a, b []byte) bool {
	return len(a) == len(b) && subtle.ConstantTimeCompare(a, b) == 1
}
