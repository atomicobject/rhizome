// Package wire defines the HTTP, outer-permit, and internal RPC contracts shared
// by the split Rhizome Cloud authorities (cloudpolicy, cloudrouter, cloudpublisher).
package wire

import (
	"crypto/ed25519"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
)

const (
	HeaderOriginVerify = "X-Rhizome-Origin-Verify"
	HeaderInternalAuth = "X-Rhizome-Internal-Auth"

	OuterPermitDomain    = "rhizome-outer-permit-v1"
	OuterOpHandshake     = "handshake"
	OuterOpRequest       = "request"
	MaxOuterPermitTTL    = 2 * time.Minute
	MaxInternalBodyBytes = 4 << 20
)

var (
	ErrInvalid = errors.New("invalid request")
	ErrDenied  = errors.New("access denied")
	ErrExpired = errors.New("permit expired")
)

// OuterPermit is signed by cloudpolicy (Ed25519) and verified by cloudrouter
// using only PolicyService's public key. It authorizes routing an opaque E2E
// handshake or request frame without revealing any plaintext query or secrets.
type OuterPermit struct {
	PermitID     string `json:"permit_id"`
	Vault        string `json:"vault"`
	Revision     string `json:"revision"`
	Lease        string `json:"lease"`
	Generation   uint64 `json:"generation"`
	E2ESessionID string `json:"e2e_session_id"`
	Op           string `json:"op"`
	Seq          uint64 `json:"seq"`
	IssuedAtMS   int64  `json:"issued_at_ms"`
	ExpiresAtMS  int64  `json:"expires_at_ms"`
	Signature    string `json:"signature"`
}

func appendLPString(dst []byte, s string) []byte {
	var lenBuf [4]byte
	binary.BigEndian.PutUint32(lenBuf[:], uint32(len(s)))
	dst = append(dst, lenBuf[:]...)
	return append(dst, s...)
}

func appendBE64(dst []byte, v uint64) []byte {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], v)
	return append(dst, b[:]...)
}

// OuterPermitTranscript returns the canonical signing payload for an OuterPermit.
func OuterPermitTranscript(p OuterPermit) ([]byte, error) {
	if readerwire.ValidateToken(p.PermitID) != nil ||
		readerwire.ValidateLabel(p.Vault) != nil ||
		readerwire.ValidateLabel(p.Revision) != nil ||
		readerwire.ValidateLabel(p.Lease) != nil ||
		readerwire.ValidateToken(p.E2ESessionID) != nil ||
		p.Generation == 0 ||
		(p.Op != OuterOpHandshake && p.Op != OuterOpRequest) ||
		(p.Op == OuterOpHandshake && p.Seq != 0) ||
		(p.Op == OuterOpRequest && p.Seq == 0) ||
		p.IssuedAtMS <= 0 || p.ExpiresAtMS <= p.IssuedAtMS {
		return nil, ErrInvalid
	}
	out := make([]byte, 0, 256)
	out = appendLPString(out, OuterPermitDomain)
	out = appendLPString(out, p.PermitID)
	out = appendLPString(out, p.Vault)
	out = appendLPString(out, p.Revision)
	out = appendLPString(out, p.Lease)
	out = appendBE64(out, p.Generation)
	out = appendLPString(out, p.E2ESessionID)
	out = appendLPString(out, p.Op)
	out = appendBE64(out, p.Seq)
	out = appendBE64(out, uint64(p.IssuedAtMS))
	out = appendBE64(out, uint64(p.ExpiresAtMS))
	return out, nil
}

// SignOuterPermit signs p with policyPriv and returns a copy with Signature populated.
func SignOuterPermit(policyPriv ed25519.PrivateKey, p OuterPermit) (OuterPermit, error) {
	if len(policyPriv) != ed25519.PrivateKeySize {
		return OuterPermit{}, ErrInvalid
	}
	tr, err := OuterPermitTranscript(p)
	if err != nil {
		return OuterPermit{}, err
	}
	sig := ed25519.Sign(policyPriv, tr)
	p.Signature = base64.StdEncoding.EncodeToString(sig)
	return p, nil
}

// VerifyOuterPermit checks signature, bounds, and expiry against policyPub.
func VerifyOuterPermit(policyPub ed25519.PublicKey, p OuterPermit, now time.Time) error {
	if len(policyPub) != ed25519.PublicKeySize {
		return ErrInvalid
	}
	tr, err := OuterPermitTranscript(p)
	if err != nil {
		return err
	}
	if time.Duration(p.ExpiresAtMS-p.IssuedAtMS)*time.Millisecond > MaxOuterPermitTTL {
		return ErrDenied
	}
	sig, err := base64.StdEncoding.DecodeString(p.Signature)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return ErrDenied
	}
	if !ed25519.Verify(policyPub, tr, sig) {
		return ErrDenied
	}
	nowMS := now.UnixMilli()
	if nowMS > p.ExpiresAtMS || p.IssuedAtMS > nowMS+30_000 {
		return ErrExpired
	}
	return nil
}

// ActiveAssignment records an attested Nitro Sandbox assignment published by
// cloudpublisher (Key Issuer) and read by cloudpolicy and cloudrouter.
type ActiveAssignment struct {
	Vault          string `json:"vault"`
	Revision       string `json:"revision"`
	Lease          string `json:"lease"`
	Generation     uint64 `json:"generation"`
	BundleDigest   string `json:"bundle_digest"`
	VMSignPub      string `json:"vm_sign_pub"`      // base64 65-byte uncompressed P-256
	ModelPublicKey string `json:"model_public_key"` // base64 32-byte Ed25519
	S3Key          string `json:"s3_key,omitempty"`
	CiphertextHash string `json:"ciphertext_sha256,omitempty"`
	UpdatedAtMS    int64  `json:"updated_at_ms"`
}

// PublishedRevision records an immutable sealed SQLite revision uploaded to S3
// by cloudpublisher. Router fetches only the ciphertext bytes from S3.
type PublishedRevision struct {
	Vault            string `json:"vault"`
	Revision         string `json:"revision"`
	Generation       uint64 `json:"generation"`
	S3Key            string `json:"s3_key"`
	CiphertextSHA256 string `json:"ciphertext_sha256"`
	CiphertextLen    uint64 `json:"ciphertext_len"`
	UpdatedAtMS      int64  `json:"updated_at_ms"`
}

// EdgeGuard enforces strict HTTPS origin, CloudFront VPC Origin secret header,
// and security headers on public-facing split services.
type EdgeGuard struct {
	Origin             string
	Host               string
	OriginVerifySecret string // required when behind CloudFront terminating TLS
}

// NewEdgeGuard validates an HTTPS origin and optional CloudFront verification secret.
func NewEdgeGuard(origin, originVerifySecret string) (EdgeGuard, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || origin != "https://"+u.Host {
		return EdgeGuard{}, errors.New("invalid HTTPS origin")
	}
	return EdgeGuard{
		Origin:             origin,
		Host:               u.Host,
		OriginVerifySecret: originVerifySecret,
	}, nil
}

// SetSecurityHeaders writes strict default security headers on every response.
func SetSecurityHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; frame-ancestors 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
	h.Set("X-Frame-Options", "DENY")
}

// ValidateRequest ensures the request arrived over HTTPS (either direct TLS or
// CloudFront VPC Origin with verified secret header), matches the exact Origin host,
// and has a clean URL path.
func (g EdgeGuard) ValidateRequest(r *http.Request) bool {
	if r.Host != g.Host || r.URL.RawPath != "" || path.Clean(r.URL.Path) != r.URL.Path {
		return false
	}
	if r.TLS != nil {
		if g.OriginVerifySecret != "" {
			return constantTimeEqual(r.Header.Get(HeaderOriginVerify), g.OriginVerifySecret)
		}
		return true
	}
	if g.OriginVerifySecret == "" {
		return false
	}
	// CloudFront VPC Origin -> internal HTTP ALB sets CloudFront-Forwarded-Proto: https
	// while the ALB itself writes X-Forwarded-Proto: http for the internal hop.
	// Require the shared CloudFront Origin-Verify secret plus an HTTPS viewer proto header.
	cfProto := r.Header.Get("CloudFront-Forwarded-Proto")
	xfProto := r.Header.Get("X-Forwarded-Proto")
	if !strings.EqualFold(cfProto, "https") && !strings.EqualFold(xfProto, "https") {
		return false
	}
	return constantTimeEqual(r.Header.Get(HeaderOriginVerify), g.OriginVerifySecret)
}

// ValidateSameOrigin enforces Origin and Sec-Fetch-Site headers for browser APIs.
func (g EdgeGuard) ValidateSameOrigin(r *http.Request) bool {
	origins := r.Header.Values("Origin")
	if len(origins) > 1 || (len(origins) == 1 && origins[0] != g.Origin) || (len(origins) == 0 && r.Method == http.MethodPost) {
		return false
	}
	sites := r.Header.Values("Sec-Fetch-Site")
	if len(sites) > 1 || (len(sites) == 1 && sites[0] != "same-origin" && sites[0] != "none") {
		return false
	}
	return true
}

// CheckInternalAuth verifies an internal VPC service-to-service shared secret.
func CheckInternalAuth(r *http.Request, expected string) bool {
	if expected == "" {
		return false
	}
	return constantTimeEqual(r.Header.Get(HeaderInternalAuth), expected)
}

func constantTimeEqual(a, b string) bool {
	if len(a) == 0 || len(a) != len(b) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// DecodeStrictJSON decodes a single JSON object rejecting unknown fields and trailing data.
func DecodeStrictJSON(r io.Reader, maxBytes int64, dst any) error {
	raw, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil || int64(len(raw)) > maxBytes || !utf8.Valid(raw) {
		return ErrInvalid
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return ErrInvalid
	}
	if err := dec.Decode(new(any)); !errors.Is(err, io.EOF) {
		return ErrInvalid
	}
	return nil
}

// WriteJSON writes a JSON response with UTF-8 content type.
func WriteJSON(w http.ResponseWriter, status int, payload any) {
	data, err := json.Marshal(payload)
	if err != nil {
		http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

// Internal RPC payloads between cloudrouter and cloudpublisher (Key Issuer).

type EnsureVaultRequest struct {
	Vault string `json:"vault"`
}

type EnsureVaultResponse struct {
	Assignment ActiveAssignment `json:"assignment"`
}

type SignModelTurnRequest struct {
	Vault      string `json:"vault"`
	Generation uint64 `json:"generation"`
	Lease      string `json:"lease"`
	Subject    string `json:"subject"`
	Digest     string `json:"digest"` // base64 32B SHA-256 turn digest
}

type SignModelTurnResponse struct {
	Signature string `json:"signature"` // base64 64B Ed25519
}

type SignAssignRequest struct {
	Run                 string `json:"run"`
	Vault               string `json:"vault"`
	Revision            string `json:"revision"`
	Lease               string `json:"lease"`
	Generation          uint64 `json:"generation"`
	SessionID           string `json:"session_id"`
	RecipientKeyHash    string `json:"recipient_key_hash"`   // base64 32B
	AssignmentChallenge string `json:"assignment_challenge"` // base64 32B
	AttestNonce         string `json:"attest_nonce"`         // base64 32B
}

type SignChallengeRequest struct {
	Run                   string `json:"run"`
	Vault                 string `json:"vault"`
	Revision              string `json:"revision"`
	Lease                 string `json:"lease"`
	Generation            uint64 `json:"generation"`
	SessionID             string `json:"session_id"`
	RecipientKeyHash      string `json:"recipient_key_hash"`      // base64 32B
	AssignmentChallenge   string `json:"assignment_challenge"`    // base64 32B
	AttestNonce           string `json:"attest_nonce"`            // base64 32B
	ChallengeEnvelopeHash string `json:"challenge_envelope_hash"` // base64 32B
}

type SignOpenRequest struct {
	Run                   string `json:"run"`
	Vault                 string `json:"vault"`
	Revision              string `json:"revision"`
	Lease                 string `json:"lease"`
	Generation            uint64 `json:"generation"`
	SessionID             string `json:"session_id"`
	RecipientKeyHash      string `json:"recipient_key_hash"`      // base64 32B
	AssignmentChallenge   string `json:"assignment_challenge"`    // base64 32B
	ChallengeEnvelopeHash string `json:"challenge_envelope_hash"` // base64 32B
	VaultKeyEnvelopeHash  string `json:"vault_key_envelope_hash"` // base64 32B
	CiphertextHash        string `json:"ciphertext_hash"`         // base64 32B
	CiphertextLen         uint64 `json:"ciphertext_len"`
	HandshakeNonce        string `json:"handshake_nonce"` // base64 32B
}

type SignatureResponse struct {
	Signature string `json:"signature"` // base64 64B Ed25519
}

type AttestRequest struct {
	Run                string `json:"run"`
	Vault              string `json:"vault"`
	Revision           string `json:"revision"`
	Lease              string `json:"lease"`
	Generation         uint64 `json:"generation"`
	SessionID          string `json:"session_id"`
	Document           string `json:"document"`             // base64 COSE attestation
	PublicKey          string `json:"public_key"`           // base64 RSA SPKI
	ModelPublicKey     string `json:"model_public_key"`     // base64 32B Ed25519
	E2EPublicKey       string `json:"e2e_public_key"`       // base64 65B P-256
	BundleDigest       string `json:"bundle_digest"`        // sha256:...
	E2EAttestSignature string `json:"e2e_attest_signature"` // base64 64B Ed25519
}

type WrapRequest struct {
	Vault    string `json:"vault"`
	Revision string `json:"revision"`
	Document string `json:"document"`         // base64 COSE attestation
	Secret   string `json:"secret,omitempty"` // base64 32B challenge secret; empty => wrap vault DEK
}

type WrapResponse struct {
	Envelope string `json:"envelope"` // base64 KMS CiphertextForRecipient
}

type SignModelTurnGrantRequest struct {
	Run              string `json:"run"`
	Vault            string `json:"vault"`
	Revision         string `json:"revision"`
	Lease            string `json:"lease"`
	Generation       uint64 `json:"generation"`
	SessionID        string `json:"session_id"`
	RecipientKeyHash string `json:"recipient_key_hash"` // base64 32B
	Subject          string `json:"subject"`
	Operation        string `json:"operation"`
	Seq              uint64 `json:"seq"`
	RequestDigest    string `json:"request_digest"` // base64 32B
	SessionNonce     string `json:"session_nonce"`  // base64 32B
	RequestNonce     string `json:"request_nonce"`  // base64 16B
	IssuedAtMS       int64  `json:"issued_at_ms"`
	ExpiresAtMS      int64  `json:"expires_at_ms"`
}
