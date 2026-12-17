package readerwire

import (
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
)

const (
	PooledProtocolVersion = 2

	MaxV2RequestFrameBytes = 256 << 10
	MaxV2ReplyFrameBytes   = 10 << 20
	MaxConcurrentRequests  = 8

	OpHello  = "hello"
	OpAssign = "assign"
	OpCancel = "cancel"

	// Only the trusted issuer can request this operation via SignModelTurn.
	ActionModelTurn = "model-turn"

	CodeBusy      = "busy"
	CodeCancelled = "cancelled"
)

const (
	domainAssignV2    = "rhizome-cloudproto-assign-v2"
	domainChallengeV2 = "rhizome-cloudproto-challenge-v2"
	domainProofV2     = "rhizome-cloudproto-proof-v2"
	domainC2GV2       = "rhizome-cloudproto-c2g-v2"
	domainG2CV2       = "rhizome-cloudproto-g2c-v2"
	domainC2GIVV2     = "rhizome-cloudproto-c2g-iv-v2"
	domainG2CIVV2     = "rhizome-cloudproto-g2c-iv-v2"
	domainOpenV2      = "rhizome-cloudproto-open-v2"
	domainOpenAckV2   = "rhizome-cloudproto-open-ack-v2"
	domainReqDigestV2 = "rhizome-cloudproto-req-digest-v2"
	domainGrantV2     = "rhizome-cloudproto-grant-v2"
	domainReqAADV2    = "rhizome-cloudproto-req-v2"
	domainRespAADV2   = "rhizome-cloudproto-resp-v2"
	domainCancelAADV2 = "rhizome-cloudproto-cancel-v2"
)

type AssignParamsV2 struct {
	SessionBinding
	RecipientKeyHash    [32]byte
	AssignmentChallenge [32]byte
	AttestNonce         [32]byte
}

type ChallengeParamsV2 struct {
	SessionBinding
	RecipientKeyHash      [32]byte
	AssignmentChallenge   [32]byte
	AttestNonce           [32]byte
	ChallengeEnvelopeHash [32]byte
}

type OpenParamsV2 struct {
	SessionBinding
	RecipientKeyHash      [32]byte
	AssignmentChallenge   [32]byte
	ChallengeEnvelopeHash [32]byte
	VaultKeyEnvelopeHash  [32]byte
	CiphertextHash        [32]byte
	CiphertextLen         uint64
	HandshakeNonce        [32]byte
}

type GrantParamsV2 struct {
	SessionBinding
	RecipientKeyHash [32]byte
	Subject          string
	Operation        string
	Seq              uint64
	RequestDigest    [32]byte
	SessionNonce     [32]byte
	RequestNonce     [16]byte
	IssuedAtMS       int64
	ExpiresAtMS      int64
}

type PooledSessionKeys struct {
	ProofKey [32]byte
	C2GKey   [32]byte
	G2CKey   [32]byte
	C2GIV    [12]byte
	G2CIV    [12]byte
}

func (k *PooledSessionKeys) Zero() {
	ZeroBytes(k.ProofKey[:])
	ZeroBytes(k.C2GKey[:])
	ZeroBytes(k.G2CKey[:])
	ZeroBytes(k.C2GIV[:])
	ZeroBytes(k.G2CIV[:])
}

func AssignTranscriptV2(p AssignParamsV2) []byte {
	out := make([]byte, 0, 288)
	out = appendLPString(out, domainAssignV2)
	out = appendBinding(out, p.SessionBinding)
	out = appendLP(out, p.RecipientKeyHash[:])
	out = appendLP(out, p.AssignmentChallenge[:])
	out = appendLP(out, p.AttestNonce[:])
	return out
}

// ModelAttestNonceV2 commits the guest key to the complete signed assignment,
// including the issuer's fresh nonce. The challenge uses this same commitment.
func ModelAttestNonceV2(assignTranscript []byte, key ed25519.PublicKey) [32]byte {
	out := appendLPString(nil, "rhizome-cloudproto-model-attest-v2")
	out = appendLP(out, assignTranscript)
	return sha256.Sum256(appendLP(out, key))
}

func ModelTurnTranscript(digest [32]byte) []byte {
	return append([]byte("rhizome-model-turn-v1\x00"), digest[:]...)
}

func ChallengeTranscriptV2(p ChallengeParamsV2) []byte {
	out := make([]byte, 0, 320)
	out = appendLPString(out, domainChallengeV2)
	out = appendBinding(out, p.SessionBinding)
	out = appendLP(out, p.RecipientKeyHash[:])
	out = appendLP(out, p.AssignmentChallenge[:])
	out = appendLP(out, p.AttestNonce[:])
	out = appendLP(out, p.ChallengeEnvelopeHash[:])
	return out
}

func OpenTranscriptV2(p OpenParamsV2) []byte {
	out := make([]byte, 0, 384)
	out = appendLPString(out, domainOpenV2)
	out = appendBinding(out, p.SessionBinding)
	out = appendLP(out, p.RecipientKeyHash[:])
	out = appendLP(out, p.AssignmentChallenge[:])
	out = appendLP(out, p.ChallengeEnvelopeHash[:])
	out = appendLP(out, p.VaultKeyEnvelopeHash[:])
	out = appendLP(out, p.CiphertextHash[:])
	out = appendBE64(out, p.CiphertextLen)
	out = appendLP(out, p.HandshakeNonce[:])
	return out
}

func DerivePooledSessionKeys(secret [32]byte, challengeTranscriptHash [32]byte) (PooledSessionKeys, error) {
	var keys PooledSessionKeys
	proof, err := hkdf.Key(sha256.New, secret[:], challengeTranscriptHash[:], domainProofV2, 32)
	if err != nil {
		return PooledSessionKeys{}, err
	}
	c2g, err := hkdf.Key(sha256.New, secret[:], challengeTranscriptHash[:], domainC2GV2, 32)
	if err != nil {
		ZeroBytes(proof)
		return PooledSessionKeys{}, err
	}
	g2c, err := hkdf.Key(sha256.New, secret[:], challengeTranscriptHash[:], domainG2CV2, 32)
	if err != nil {
		ZeroBytes(proof)
		ZeroBytes(c2g)
		return PooledSessionKeys{}, err
	}
	c2gIV, err := hkdf.Key(sha256.New, secret[:], challengeTranscriptHash[:], domainC2GIVV2, 12)
	if err != nil {
		ZeroBytes(proof)
		ZeroBytes(c2g)
		ZeroBytes(g2c)
		return PooledSessionKeys{}, err
	}
	g2cIV, err := hkdf.Key(sha256.New, secret[:], challengeTranscriptHash[:], domainG2CIVV2, 12)
	if err != nil {
		ZeroBytes(proof)
		ZeroBytes(c2g)
		ZeroBytes(g2c)
		ZeroBytes(c2gIV)
		return PooledSessionKeys{}, err
	}

	copy(keys.ProofKey[:], proof)
	copy(keys.C2GKey[:], c2g)
	copy(keys.G2CKey[:], g2c)
	copy(keys.C2GIV[:], c2gIV)
	copy(keys.G2CIV[:], g2cIV)
	ZeroBytes(proof)
	ZeroBytes(c2g)
	ZeroBytes(g2c)
	ZeroBytes(c2gIV)
	ZeroBytes(g2cIV)
	return keys, nil
}

func ComputeProofV2(proofKey [32]byte, challengeTranscriptHash, handshakeNonce [32]byte) [32]byte {
	buf := make([]byte, 0, 128)
	buf = appendLPString(buf, domainProofV2)
	buf = appendLP(buf, challengeTranscriptHash[:])
	buf = appendLP(buf, handshakeNonce[:])
	mac := hmac.New(sha256.New, proofKey[:])
	_, _ = mac.Write(buf)
	var out [32]byte
	copy(out[:], mac.Sum(nil))
	return out
}

func DeriveDirectionalNonceV2(iv [12]byte, direction byte, seq uint64) [12]byte {
	var mask [12]byte
	mask[3] = direction
	binary.BigEndian.PutUint64(mask[4:], seq)
	var out [12]byte
	for i := range out {
		out[i] = iv[i] ^ mask[i]
	}
	return out
}

func RequestDigestV2(operation, value string) [32]byte {
	buf := make([]byte, 0, len(domainReqDigestV2)+len(operation)+len(value)+12)
	buf = appendLPString(buf, domainReqDigestV2)
	buf = appendLPString(buf, operation)
	buf = appendLPString(buf, value)
	return sha256.Sum256(buf)
}

func GrantTranscriptV2(p GrantParamsV2) []byte {
	out := make([]byte, 0, 384)
	out = appendLPString(out, domainGrantV2)
	out = appendBinding(out, p.SessionBinding)
	out = appendLP(out, p.RecipientKeyHash[:])
	out = appendLPString(out, p.Subject)
	out = appendLPString(out, p.Operation)
	out = appendBE64(out, p.Seq)
	out = appendLP(out, p.RequestDigest[:])
	out = appendLP(out, p.SessionNonce[:])
	out = appendLP(out, p.RequestNonce[:])
	out = appendBE64(out, uint64(p.IssuedAtMS))
	out = appendBE64(out, uint64(p.ExpiresAtMS))
	return out
}

func OpenAckAADV2(b SessionBinding, ciphertextHash, handshakeNonce [32]byte) []byte {
	out := make([]byte, 0, 260)
	out = appendLPString(out, domainOpenAckV2)
	out = appendBinding(out, b)
	out = appendLP(out, ciphertextHash[:])
	out = appendLP(out, handshakeNonce[:])
	return out
}

func RequestAADV2(b SessionBinding, seq uint64) []byte {
	out := make([]byte, 0, 192)
	out = appendLPString(out, domainReqAADV2)
	out = appendBinding(out, b)
	out = appendBE64(out, seq)
	return out
}

func ResponseAADV2(b SessionBinding, seq uint64, requestDigest [32]byte, requestNonce [16]byte) []byte {
	out := make([]byte, 0, 256)
	out = appendLPString(out, domainRespAADV2)
	out = appendBinding(out, b)
	out = appendBE64(out, seq)
	out = appendLP(out, requestDigest[:])
	out = appendLP(out, requestNonce[:])
	return out
}

func CancelAADV2(b SessionBinding, cancelSeq uint64) []byte {
	out := make([]byte, 0, 192)
	out = appendLPString(out, domainCancelAADV2)
	out = appendBinding(out, b)
	out = appendBE64(out, cancelSeq)
	return out
}
