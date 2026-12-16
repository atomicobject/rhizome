package confidential

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"
)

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
	PeakRSSKiB    int64   `json:"peak_rss_kib,omitempty"`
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
