package mailbox

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/confidential"
)

const (
	MaxReplyCiphertextBytes = 10 << 20
	MaxReadBodyBytes        = 4 << 20
)

type attestReq struct {
	V     int    `json:"v"`
	Op    string `json:"op"`
	Nonce string `json:"nonce"`
}

type challengeReq struct {
	V          int    `json:"v"`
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

type openReq struct {
	V                int    `json:"v"`
	Op               string `json:"op"`
	Lease            string `json:"lease"`
	SessionID        string `json:"session_id"`
	Envelope         string `json:"envelope"`
	CiphertextLen    uint64 `json:"ciphertext_len"`
	CiphertextSHA256 string `json:"ciphertext_sha256"`
	Chunk            string `json:"chunk"`
	Signature        string `json:"signature"`
}

type openChunkReq struct {
	V         int    `json:"v"`
	Op        string `json:"op"`
	Lease     string `json:"lease"`
	SessionID string `json:"session_id"`
	Offset    uint64 `json:"offset"`
	Chunk     string `json:"chunk"`
}

type nonceReq struct {
	V          int    `json:"v"`
	Op         string `json:"op"`
	Lease      string `json:"lease"`
	SessionID  string `json:"session_id"`
	CtrlSeq    uint64 `json:"ctrl_seq"`
	Nonce      string `json:"nonce"`
	Ciphertext string `json:"ciphertext"`
}

type nonceReqPlain struct {
	ClientNonce string `json:"client_nonce"`
}

type encryptedReq struct {
	V          int    `json:"v"`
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

type innerReqPlain struct {
	Grant wireGrant `json:"grant"`
	Value string    `json:"value"`
}

func IssuerPublicKeyHex(signingKey ed25519.PrivateKey) (string, error) {
	if len(signingKey) != ed25519.PrivateKeySize {
		return "", fmt.Errorf("%w: signing key must be an Ed25519 private key", ErrInvalidInput)
	}
	pub := signingKey.Public().(ed25519.PublicKey)
	return hex.EncodeToString(pub), nil
}

func SnapshotChunks(ciphertext []byte, chunkSize int) [][]byte {
	if chunkSize <= 0 {
		chunkSize = DefaultChunkBytes
	}
	if len(ciphertext) == 0 {
		return nil
	}
	count := (len(ciphertext) + chunkSize - 1) / chunkSize
	chunks := make([][]byte, 0, count)
	for off := 0; off < len(ciphertext); off += chunkSize {
		end := min(off+chunkSize, len(ciphertext))
		chunks = append(chunks, ciphertext[off:end])
	}
	return chunks
}

func errorFromCode(code string) error {
	if code == "" {
		return fmt.Errorf("%w: guest returned malformed error code", ErrAuthentication)
	}
	switch code {
	case confidential.CodeReplay:
		return ErrReplay
	case confidential.CodeGrantExpired:
		return ErrGrantExpired
	case confidential.CodeStaleHandle:
		return ErrStaleHandle
	case confidential.CodeUnauthorized:
		return fmt.Errorf("%w: guest rejected authorization", ErrAuthentication)
	case confidential.CodeInvalidState:
		return fmt.Errorf("%w: guest rejected request for current state", ErrState)
	default:
		return &GuestError{Code: code}
	}
}

func decodeJSONObjectMap(raw []byte) (map[string]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, fmt.Errorf("%w: payload must be a JSON object", ErrAuthentication)
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var fields map[string]json.RawMessage
	if err := dec.Decode(&fields); err != nil {
		return nil, fmt.Errorf("%w: malformed JSON object", ErrAuthentication)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("%w: trailing tokens after JSON object", ErrAuthentication)
	}
	if fields == nil {
		return nil, fmt.Errorf("%w: payload must be a JSON object", ErrAuthentication)
	}
	return fields, nil
}

func parseOuterResponse(raw []byte, expectedOp string) (map[string]json.RawMessage, error) {
	fields, err := decodeJSONObjectMap(raw)
	if err != nil {
		return nil, err
	}
	ver, ok := decodeFieldExactInt64(fields, "v")
	if !ok || ver != ProtocolVersion {
		return nil, fmt.Errorf("%w: unexpected protocol version in response", ErrStaleReply)
	}
	op, ok := decodeFieldString(fields, "op")
	if !ok || op != expectedOp {
		return nil, fmt.Errorf("%w: unexpected op in response", ErrStaleReply)
	}
	okVal, hasOK := decodeFieldBool(fields, "ok")
	if !hasOK {
		return nil, fmt.Errorf("%w: missing boolean ok field in response", ErrAuthentication)
	}
	if !okVal {
		code, _ := decodeFieldString(fields, "code")
		return nil, errorFromCode(code)
	}
	return fields, nil
}

func decodeFieldBool(fields map[string]json.RawMessage, key string) (bool, bool) {
	raw, ok := fields[key]
	if !ok {
		return false, false
	}
	trimmed := bytes.TrimSpace(raw)
	if bytes.Equal(trimmed, []byte("true")) {
		return true, true
	}
	if bytes.Equal(trimmed, []byte("false")) {
		return false, true
	}
	return false, false
}

func decodeFieldString(fields map[string]json.RawMessage, key string) (string, bool) {
	raw, ok := fields[key]
	if !ok {
		return "", false
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) < 2 || trimmed[0] != '"' {
		return "", false
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return "", false
	}
	return s, true
}

func decodeFieldExactInt64(fields map[string]json.RawMessage, key string) (int64, bool) {
	raw, ok := fields[key]
	if !ok {
		return 0, false
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.ContainsAny(trimmed, ".eE+") {
		return 0, false
	}
	if trimmed[0] != '-' && (trimmed[0] < '0' || trimmed[0] > '9') {
		return 0, false
	}
	val, err := strconv.ParseInt(string(trimmed), 10, 64)
	return val, err == nil
}

func decodeFieldExactUint64(fields map[string]json.RawMessage, key string) (uint64, bool) {
	raw, ok := fields[key]
	if !ok {
		return 0, false
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] < '0' || trimmed[0] > '9' || bytes.ContainsAny(trimmed, ".eE+-") {
		return 0, false
	}
	val, err := strconv.ParseUint(string(trimmed), 10, 64)
	return val, err == nil
}

func decodeStrictB64Field(fields map[string]json.RawMessage, key string, maxBytes int) ([]byte, error) {
	encoded, ok := decodeFieldString(fields, key)
	if !ok || encoded == "" {
		return nil, fmt.Errorf("%w: missing or non-string base64 field", ErrAuthentication)
	}
	if strings.ContainsAny(encoded, "\r\n") {
		return nil, fmt.Errorf("%w: base64 field contains line break", ErrAuthentication)
	}
	if base64.StdEncoding.DecodedLen(len(encoded)) > maxBytes+2 {
		return nil, fmt.Errorf("%w: base64 field length out of bounds", ErrAuthentication)
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("%w: malformed base64 field", ErrAuthentication)
	}
	if len(raw) == 0 || len(raw) > maxBytes {
		return nil, fmt.Errorf("%w: base64 field length out of bounds", ErrAuthentication)
	}
	return raw, nil
}

func decodeExactB64Field(fields map[string]json.RawMessage, key string, exactLen int) ([]byte, error) {
	raw, err := decodeStrictB64Field(fields, key, exactLen)
	if err != nil {
		return nil, err
	}
	if len(raw) != exactLen {
		return nil, fmt.Errorf("%w: base64 field has unexpected length", ErrAuthentication)
	}
	return raw, nil
}

func decodeOptionalPositiveInt64(fields map[string]json.RawMessage, key string) (int64, bool, error) {
	raw, exists := fields[key]
	if !exists || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return 0, false, nil
	}
	val, ok := decodeFieldExactInt64(fields, key)
	if !ok || val < 1 {
		return 0, false, fmt.Errorf("%w: invalid positive integer field %s", ErrAuthentication, key)
	}
	return val, true, nil
}

func decodeOptionalNonNegFloat64(fields map[string]json.RawMessage, key string) (float64, bool, error) {
	raw, exists := fields[key]
	if !exists || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return 0, false, nil
	}
	var f float64
	if err := json.Unmarshal(raw, &f); err != nil || math.IsNaN(f) || math.IsInf(f, 0) || f < 0 {
		return 0, false, fmt.Errorf("%w: malformed timing field %s", ErrAuthentication, key)
	}
	return f, true, nil
}

func decodeSearchIDs(fields map[string]json.RawMessage) ([]string, error) {
	raw, exists := fields["ids"]
	if !exists || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, fmt.Errorf("%w: malformed search ids in reply", ErrAuthentication)
	}
	var ids []string
	if err := json.Unmarshal(raw, &ids); err != nil {
		return nil, fmt.Errorf("%w: malformed search ids in reply", ErrAuthentication)
	}
	for _, id := range ids {
		if id == "" {
			return nil, fmt.Errorf("%w: malformed search ids in reply", ErrAuthentication)
		}
	}
	if ids == nil {
		ids = []string{}
	}
	return ids, nil
}

func decodeReadBody(fields map[string]json.RawMessage) ([]byte, error) {
	bodyStr, ok := decodeFieldString(fields, "body")
	if !ok {
		return nil, fmt.Errorf("%w: malformed read body in reply", ErrAuthentication)
	}
	if bodyStr == "" {
		return []byte{}, nil
	}
	return decodeStrictB64Field(fields, "body", MaxReadBodyBytes)
}
