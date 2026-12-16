package confidential

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	ProtocolVersion = 1

	MaxLineBytes      = 10 << 20
	DefaultChunkBytes = 4 << 20
	MaxChunkBytes     = 4 << 20
	MaxEnvelopeBytes  = 64 << 10
	MaxDocumentBytes  = 64 << 10
	MaxPublicKeyBytes = 16 << 10

	MaxLabelBytes  = 64
	MaxTokenBytes  = 128
	MaxQueryBytes  = 1024
	MaxHandleBytes = 128

	MinRSABits = 2048

	DefaultGrantTTL = 30 * time.Second
	MaxGrantTTL     = 5 * time.Minute

	OpAttest    = "attest"
	OpChallenge = "challenge"
	OpOpen      = "open"
	OpOpenChunk = "open_chunk"
	OpNonce     = "nonce"
	OpRequest   = "request"

	ActionSearch = "search"
	ActionRead   = "read"

	CodeInvalidRequest = "invalid_request"
	CodeInvalidState   = "invalid_state"
	CodeUnauthorized   = "unauthorized"
	CodeReplay         = "replay"
	CodeGrantExpired   = "grant_expired"
	CodeStaleHandle    = "stale_handle"
	CodeInvalidQuery   = "invalid_query"
	CodeSnapshotError  = "snapshot_error"
	CodeScratchError   = "scratch_error"
	CodeRecipientError = "recipient_error"
	CodeOversized      = "oversized"
	CodeInternal       = "internal"
)

const (
	domainChallenge = "rhizome-cloudproto-challenge-v1"
	domainProof     = "rhizome-cloudproto-proof-v1"
	domainC2G       = "rhizome-cloudproto-c2g-v1"
	domainG2C       = "rhizome-cloudproto-g2c-v1"
	domainOpen      = "rhizome-cloudproto-open-v1"
	domainOpenAck   = "rhizome-cloudproto-open-ack-v1"
	domainNonceReq  = "rhizome-cloudproto-nonce-req-v1"
	domainNonceResp = "rhizome-cloudproto-nonce-resp-v1"
	domainReqDigest = "rhizome-cloudproto-req-digest-v1"
	domainGrant     = "rhizome-cloudproto-grant-v1"
	domainReqAAD    = "rhizome-cloudproto-req-v1"
	domainRespAAD   = "rhizome-cloudproto-resp-v1"
)

var (
	ErrInvalidInput   = errors.New("confidential: invalid input")
	ErrMessageTooLong = errors.New("confidential: message exceeds byte limit")
	ErrMalformedFrame = errors.New("confidential: malformed frame")
	ErrAuthFailed     = errors.New("confidential: authentication failed")
)

type SessionBinding struct {
	Run        string
	Vault      string
	Revision   string
	Lease      string
	Generation uint64
	SessionID  string
}

type ChallengeParams struct {
	SessionBinding
	RecipientKeyHash      [32]byte
	ChallengeEnvelopeHash [32]byte
	AttestNonce           [32]byte
}

type OpenParams struct {
	SessionBinding
	RecipientKeyHash      [32]byte
	ChallengeEnvelopeHash [32]byte
	VaultKeyEnvelopeHash  [32]byte
	CiphertextHash        [32]byte
	CiphertextLen         uint64
	GuestChallenge        [32]byte
}

type GrantParams struct {
	SessionBinding
	RecipientKeyHash [32]byte
	Subject          string
	Operation        string
	Seq              uint64
	RequestDigest    [32]byte
	GuestChallenge   [32]byte
	RequestNonce     [16]byte
	IssuedAtMS       int64
	ExpiresAtMS      int64
}

type SessionKeys struct {
	ProofKey [32]byte
	C2GKey   [32]byte
	G2CKey   [32]byte
}

func (k *SessionKeys) Zero() {
	ZeroBytes(k.ProofKey[:])
	ZeroBytes(k.C2GKey[:])
	ZeroBytes(k.G2CKey[:])
}

func ZeroBytes(b []byte) {
	clear(b)
}

func appendLP(dst, data []byte) []byte {
	dst = binary.BigEndian.AppendUint32(dst, uint32(len(data)))
	return append(dst, data...)
}

func appendLPString(dst []byte, s string) []byte {
	dst = binary.BigEndian.AppendUint32(dst, uint32(len(s)))
	return append(dst, s...)
}

func appendBE64(dst []byte, v uint64) []byte {
	return binary.BigEndian.AppendUint64(dst, v)
}

func appendBinding(dst []byte, b SessionBinding) []byte {
	dst = appendLPString(dst, b.Run)
	dst = appendLPString(dst, b.Vault)
	dst = appendLPString(dst, b.Revision)
	dst = appendLPString(dst, b.Lease)
	dst = appendBE64(dst, b.Generation)
	dst = appendLPString(dst, b.SessionID)
	return dst
}

func ChallengeTranscript(p ChallengeParams) []byte {
	out := make([]byte, 0, 256)
	out = appendLPString(out, domainChallenge)
	out = appendBinding(out, p.SessionBinding)
	out = appendLP(out, p.RecipientKeyHash[:])
	out = appendLP(out, p.ChallengeEnvelopeHash[:])
	out = appendLP(out, p.AttestNonce[:])
	return out
}

func OpenTranscript(p OpenParams) []byte {
	out := make([]byte, 0, 320)
	out = appendLPString(out, domainOpen)
	out = appendBinding(out, p.SessionBinding)
	out = appendLP(out, p.RecipientKeyHash[:])
	out = appendLP(out, p.ChallengeEnvelopeHash[:])
	out = appendLP(out, p.VaultKeyEnvelopeHash[:])
	out = appendLP(out, p.CiphertextHash[:])
	out = appendBE64(out, p.CiphertextLen)
	out = appendLP(out, p.GuestChallenge[:])
	return out
}

func DeriveSessionKeys(secret [32]byte, challengeTranscriptHash [32]byte) (SessionKeys, error) {
	var keys SessionKeys
	proof, err := hkdf.Key(sha256.New, secret[:], challengeTranscriptHash[:], domainProof, 32)
	if err != nil {
		return SessionKeys{}, err
	}
	c2g, err := hkdf.Key(sha256.New, secret[:], challengeTranscriptHash[:], domainC2G, 32)
	if err != nil {
		ZeroBytes(proof)
		return SessionKeys{}, err
	}
	g2c, err := hkdf.Key(sha256.New, secret[:], challengeTranscriptHash[:], domainG2C, 32)
	if err != nil {
		ZeroBytes(proof)
		ZeroBytes(c2g)
		return SessionKeys{}, err
	}
	copy(keys.ProofKey[:], proof)
	copy(keys.C2GKey[:], c2g)
	copy(keys.G2CKey[:], g2c)
	ZeroBytes(proof)
	ZeroBytes(c2g)
	ZeroBytes(g2c)
	return keys, nil
}

func ComputeProof(proofKey [32]byte, challengeTranscriptHash, guestChallenge [32]byte) [32]byte {
	buf := make([]byte, 0, 128)
	buf = appendLPString(buf, domainProof)
	buf = appendLP(buf, challengeTranscriptHash[:])
	buf = appendLP(buf, guestChallenge[:])
	mac := hmac.New(sha256.New, proofKey[:])
	_, _ = mac.Write(buf)
	var out [32]byte
	copy(out[:], mac.Sum(nil))
	return out
}

func RequestDigest(operation, value string) [32]byte {
	buf := make([]byte, 0, len(domainReqDigest)+len(operation)+len(value)+12)
	buf = appendLPString(buf, domainReqDigest)
	buf = appendLPString(buf, operation)
	buf = appendLPString(buf, value)
	return sha256.Sum256(buf)
}

func GrantTranscript(p GrantParams) []byte {
	out := make([]byte, 0, 384)
	out = appendLPString(out, domainGrant)
	out = appendBinding(out, p.SessionBinding)
	out = appendLP(out, p.RecipientKeyHash[:])
	out = appendLPString(out, p.Subject)
	out = appendLPString(out, p.Operation)
	out = appendBE64(out, p.Seq)
	out = appendLP(out, p.RequestDigest[:])
	out = appendLP(out, p.GuestChallenge[:])
	out = appendLP(out, p.RequestNonce[:])
	out = appendBE64(out, uint64(p.IssuedAtMS))
	out = appendBE64(out, uint64(p.ExpiresAtMS))
	return out
}

func OpenAckAAD(b SessionBinding, ciphertextHash [32]byte) []byte {
	out := make([]byte, 0, 224)
	out = appendLPString(out, domainOpenAck)
	out = appendBinding(out, b)
	out = appendLP(out, ciphertextHash[:])
	return out
}

func NonceReqAAD(b SessionBinding, ctrlSeq uint64) []byte {
	out := make([]byte, 0, 192)
	out = appendLPString(out, domainNonceReq)
	out = appendBinding(out, b)
	out = appendBE64(out, ctrlSeq)
	return out
}

func NonceRespAAD(b SessionBinding, ctrlSeq uint64, clientNonce [16]byte) []byte {
	out := make([]byte, 0, 224)
	out = appendLPString(out, domainNonceResp)
	out = appendBinding(out, b)
	out = appendBE64(out, ctrlSeq)
	out = appendLP(out, clientNonce[:])
	return out
}

func RequestAAD(b SessionBinding, seq uint64) []byte {
	out := make([]byte, 0, 192)
	out = appendLPString(out, domainReqAAD)
	out = appendBinding(out, b)
	out = appendBE64(out, seq)
	return out
}

func ResponseAAD(b SessionBinding, seq uint64, requestDigest [32]byte, requestNonce [16]byte) []byte {
	out := make([]byte, 0, 256)
	out = appendLPString(out, domainRespAAD)
	out = appendBinding(out, b)
	out = appendBE64(out, seq)
	out = appendLP(out, requestDigest[:])
	out = appendLP(out, requestNonce[:])
	return out
}

func SealAESGCM(key [32]byte, nonce [12]byte, plaintext, aad []byte) ([]byte, error) {
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return gcm.Seal(nil, nonce[:], plaintext, aad), nil
}

func OpenAESGCM(key [32]byte, nonce [12]byte, ciphertext, aad []byte) ([]byte, error) {
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	plain, err := gcm.Open(nil, nonce[:], ciphertext, aad)
	if err != nil {
		return nil, ErrAuthFailed
	}
	return plain, nil
}

func ValidateLabel(value string) error {
	if len(value) == 0 || len(value) > MaxLabelBytes {
		return ErrInvalidInput
	}
	if value == "." || value == ".." {
		return ErrInvalidInput
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		if !isAlpha && !isDigit && c != '-' && c != '_' && c != '.' {
			return ErrInvalidInput
		}
	}
	return nil
}

func ValidateToken(value string) error {
	if len(value) == 0 || len(value) > MaxTokenBytes {
		return ErrInvalidInput
	}
	if value == "." || value == ".." || strings.Contains(value, "..") {
		return ErrInvalidInput
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		isPunct := c == '-' || c == '_' || c == '.' || c == ':' || c == '@'
		if !isAlpha && !isDigit && !isPunct {
			return ErrInvalidInput
		}
	}
	return nil
}

func ValidateOperationValue(operation, value string) error {
	if !utf8.ValidString(value) {
		return ErrInvalidInput
	}
	switch operation {
	case ActionSearch:
		trimmed := strings.TrimSpace(value)
		if trimmed == "" || len(trimmed) > MaxQueryBytes {
			return ErrInvalidInput
		}
		return nil
	case ActionRead:
		if len(value) == 0 || len(value) > MaxHandleBytes {
			return ErrInvalidInput
		}
		return nil
	default:
		return ErrInvalidInput
	}
}

func ParseIssuerPublicKeyHex(raw string) (ed25519.PublicKey, error) {
	if len(raw) != ed25519.PublicKeySize*2 {
		return nil, fmt.Errorf("%w: issuer public key must be %d hex characters", ErrInvalidInput, ed25519.PublicKeySize*2)
	}
	decoded, err := hex.DecodeString(raw)
	if err != nil || len(decoded) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%w: issuer public key hex is invalid", ErrInvalidInput)
	}
	return ed25519.PublicKey(decoded), nil
}

func ValidateRSAPublicKeySPKI(der []byte) error {
	if len(der) == 0 || len(der) > MaxPublicKeyBytes {
		return fmt.Errorf("%w: public key length out of bounds", ErrInvalidInput)
	}
	parsed, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return fmt.Errorf("%w: invalid SPKI public key", ErrInvalidInput)
	}
	rsaPub, ok := parsed.(*rsa.PublicKey)
	if !ok || rsaPub.N == nil || rsaPub.N.BitLen() < MinRSABits {
		return fmt.Errorf("%w: public key must be RSA-%d or larger", ErrInvalidInput, MinRSABits)
	}
	return nil
}

func DecodeBase64Strict(encoded string, maxBytes int) ([]byte, error) {
	if encoded == "" || strings.ContainsAny(encoded, "\r\n") {
		return nil, ErrInvalidInput
	}
	if base64.StdEncoding.DecodedLen(len(encoded)) > maxBytes+2 {
		return nil, ErrInvalidInput
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, ErrInvalidInput
	}
	if len(raw) == 0 || len(raw) > maxBytes {
		return nil, ErrInvalidInput
	}
	return raw, nil
}

func DecodeBase64Exact(encoded string, exactLen int) ([]byte, error) {
	raw, err := DecodeBase64Strict(encoded, exactLen)
	if err != nil || len(raw) != exactLen {
		return nil, ErrInvalidInput
	}
	return raw, nil
}

func DecodeHex32(s string) ([32]byte, error) {
	var out [32]byte
	if len(s) != 64 {
		return out, ErrInvalidInput
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return out, ErrInvalidInput
		}
	}
	raw, err := hex.DecodeString(s)
	if err != nil || len(raw) != 32 {
		return out, ErrInvalidInput
	}
	copy(out[:], raw)
	return out, nil
}

func decodeStrictJSON(raw []byte, dst any) error {
	if len(bytes.TrimSpace(raw)) == 0 {
		return ErrMalformedFrame
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return ErrMalformedFrame
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return ErrMalformedFrame
	}
	return nil
}

type wireEnvelope struct {
	Version int    `json:"v"`
	Op      string `json:"op"`
}

type attestRequest struct {
	Version int    `json:"v"`
	Op      string `json:"op"`
	Nonce   string `json:"nonce"`
}

type attestResponse struct {
	Version   int    `json:"v"`
	Op        string `json:"op"`
	OK        bool   `json:"ok"`
	Document  string `json:"document,omitempty"`
	PublicKey string `json:"public_key,omitempty"`
	Code      string `json:"code,omitempty"`
}

type challengeRequest struct {
	Version    int    `json:"v"`
	Op         string `json:"op"`
	Run        string `json:"run"`
	Vault      string `json:"vault"`
	Revision   string `json:"revision"`
	Lease      string `json:"lease"`
	Generation uint64 `json:"generation"`
	SessionID  string `json:"session_id"`
	Envelope   string `json:"envelope"`
	Signature  string `json:"signature"`
}

type challengeResponse struct {
	Version        int    `json:"v"`
	Op             string `json:"op"`
	OK             bool   `json:"ok"`
	Proof          string `json:"proof,omitempty"`
	GuestChallenge string `json:"guest_challenge,omitempty"`
	Code           string `json:"code,omitempty"`
}

type openRequest struct {
	Version          int    `json:"v"`
	Op               string `json:"op"`
	Lease            string `json:"lease"`
	SessionID        string `json:"session_id"`
	Envelope         string `json:"envelope"`
	CiphertextLen    uint64 `json:"ciphertext_len"`
	CiphertextSHA256 string `json:"ciphertext_sha256"`
	Chunk            string `json:"chunk"`
	Signature        string `json:"signature"`
}

type openChunkRequest struct {
	Version   int    `json:"v"`
	Op        string `json:"op"`
	Lease     string `json:"lease"`
	SessionID string `json:"session_id"`
	Offset    uint64 `json:"offset"`
	Chunk     string `json:"chunk"`
}

type openResponse struct {
	Version    int    `json:"v"`
	Op         string `json:"op"`
	OK         bool   `json:"ok"`
	Done       bool   `json:"done"`
	Received   uint64 `json:"received,omitempty"`
	Nonce      string `json:"nonce,omitempty"`
	Ciphertext string `json:"ciphertext,omitempty"`
	Code       string `json:"code,omitempty"`
}

type openAckPlaintext struct {
	NextChallenge string  `json:"next_challenge"`
	OpenMS        float64 `json:"open_ms"`
}

type nonceRequest struct {
	Version    int    `json:"v"`
	Op         string `json:"op"`
	Lease      string `json:"lease"`
	SessionID  string `json:"session_id"`
	CtrlSeq    uint64 `json:"ctrl_seq"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ciphertext"`
}

type nonceReqPlaintext struct {
	ClientNonce string `json:"client_nonce"`
}

type nonceRespPlaintext struct {
	NextChallenge string `json:"next_challenge"`
}

type nonceResponse struct {
	Version    int    `json:"v"`
	Op         string `json:"op"`
	OK         bool   `json:"ok"`
	Lease      string `json:"lease,omitempty"`
	SessionID  string `json:"session_id,omitempty"`
	CtrlSeq    uint64 `json:"ctrl_seq,omitempty"`
	Nonce      string `json:"nonce,omitempty"`
	Ciphertext string `json:"ciphertext,omitempty"`
	Code       string `json:"code,omitempty"`
}

type encryptedRequest struct {
	Version    int    `json:"v"`
	Op         string `json:"op"`
	Lease      string `json:"lease"`
	SessionID  string `json:"session_id"`
	Seq        uint64 `json:"seq"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ciphertext"`
}

type wireGrant struct {
	Run              string `json:"run"`
	Vault            string `json:"vault"`
	Revision         string `json:"revision"`
	Lease            string `json:"lease"`
	Generation       uint64 `json:"generation"`
	SessionID        string `json:"session_id"`
	RecipientKeyHash string `json:"recipient_key_hash"`
	Subject          string `json:"subject"`
	Operation        string `json:"operation"`
	Seq              uint64 `json:"seq"`
	RequestDigest    string `json:"request_digest"`
	GuestChallenge   string `json:"guest_challenge"`
	RequestNonce     string `json:"request_nonce"`
	IssuedAtMS       int64  `json:"issued_at_ms"`
	ExpiresAtMS      int64  `json:"expires_at_ms"`
	Signature        string `json:"signature"`
}

type innerRequestPlaintext struct {
	Grant wireGrant `json:"grant"`
	Value string    `json:"value"`
}

type innerSearchReply struct {
	OK            bool     `json:"ok"`
	Revision      string   `json:"revision"`
	IDs           []string `json:"ids"`
	NextChallenge string   `json:"next_challenge"`
	QueryMS       float64  `json:"query_ms"`
}

type innerReadReply struct {
	OK            bool    `json:"ok"`
	Revision      string  `json:"revision"`
	Body          string  `json:"body"`
	NextChallenge string  `json:"next_challenge"`
	QueryMS       float64 `json:"query_ms"`
}

type innerErrorReply struct {
	OK            bool    `json:"ok"`
	Code          string  `json:"code"`
	NextChallenge string  `json:"next_challenge"`
	QueryMS       float64 `json:"query_ms,omitempty"`
}

type innerReplyPlaintext struct {
	OK            bool     `json:"ok"`
	Revision      string   `json:"revision,omitempty"`
	IDs           []string `json:"ids,omitempty"`
	Body          string   `json:"body,omitempty"`
	Code          string   `json:"code,omitempty"`
	NextChallenge string   `json:"next_challenge"`
	QueryMS       float64  `json:"query_ms,omitempty"`
}

type encryptedResponse struct {
	Version    int    `json:"v"`
	Op         string `json:"op"`
	OK         bool   `json:"ok"`
	Lease      string `json:"lease,omitempty"`
	SessionID  string `json:"session_id,omitempty"`
	Seq        uint64 `json:"seq,omitempty"`
	Nonce      string `json:"nonce,omitempty"`
	Ciphertext string `json:"ciphertext,omitempty"`
	Code       string `json:"code,omitempty"`
}

type errorResponse struct {
	Version int    `json:"v"`
	Op      string `json:"op"`
	OK      bool   `json:"ok"`
	Code    string `json:"code"`
}
