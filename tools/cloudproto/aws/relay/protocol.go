package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
)

const (
	protocolVersion     = 1
	nonceHexLen         = 64
	issuerHexLen        = 64
	maxVaultLen         = 64
	maxBootBytes        = 4 << 10
	maxMailBytes        = 8 << 20
	maxEnvelopeOverhead = 4 << 10
	maxReplyFrameBytes  = maxMailBytes - maxEnvelopeOverhead
	maxObjectBytes      = 128 << 20
	maxRefsPerFrame     = 4
	maxRefPathDepth     = 32
	maxRefIndex         = 1 << 20
	maxMmapCapBytes     = 64 << 20
	streamBufBytes      = 64 << 10
)

type vaultID string
type issuerHex string
type bucketName string
type regionName string
type hexNonce string
type objectDigest string

type loopbackEndpoint struct {
	raw      string
	scheme   string
	hostPort string
}

type bootDoc struct {
	V         int    `json:"v"`
	Vault     string `json:"vault"`
	Challenge string `json:"challenge"`
}

type helloDoc struct {
	V          int    `json:"v"`
	Vault      string `json:"vault"`
	Challenge  string `json:"challenge"`
	RelayNonce string `json:"relay_nonce"`
}

type rawObjectRef struct {
	Path   []any  `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type rawInEnvelope struct {
	V          int             `json:"v"`
	Vault      string          `json:"vault"`
	Challenge  string          `json:"challenge"`
	RelayNonce string          `json:"relay_nonce"`
	Seq        uint64          `json:"seq"`
	Frame      json.RawMessage `json:"frame"`
	Refs       []rawObjectRef  `json:"refs,omitempty"`
}

type pathStep struct {
	isIndex bool
	key     string
	index   int
}

type objectRef struct {
	path   []pathStep
	digest objectDigest
	size   int64
}

type inboundFrame struct {
	seq   uint64
	frame json.RawMessage
	refs  []objectRef
}

type relayMetrics struct {
	ObjectFetchMS float64 `json:"object_fetch_ms"`
	ObjectBytes   int64   `json:"object_bytes"`
	ObjectCount   int     `json:"object_count"`
	GuestMS       float64 `json:"guest_ms"`
	RelayTotalMS  float64 `json:"relay_total_ms"`
	InPolls       int     `json:"in_polls"`
}

type outEnvelope struct {
	V          int             `json:"v"`
	Vault      string          `json:"vault"`
	Challenge  string          `json:"challenge"`
	RelayNonce string          `json:"relay_nonce"`
	Seq        uint64          `json:"seq"`
	Frame      json.RawMessage `json:"frame"`
	Metrics    *relayMetrics   `json:"metrics,omitempty"`
}

type framePiece struct {
	literal []byte
	ref     *objectRef
}

func parseVaultID(raw string) (vaultID, error) {
	if len(raw) == 0 || len(raw) > maxVaultLen {
		return "", errors.New("vault id length must be between 1 and 64")
	}
	if raw == "." || raw == ".." {
		return "", errors.New("vault id cannot be dot path")
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		if !isAlpha && !isDigit && c != '-' && c != '_' && c != '.' {
			return "", errors.New("vault id contains invalid characters")
		}
	}
	return vaultID(raw), nil
}

func parseIssuerHex(raw string) (issuerHex, error) {
	if len(raw) != issuerHexLen {
		return "", fmt.Errorf("issuer must be %d hex characters", issuerHexLen)
	}
	lower := strings.ToLower(raw)
	if !isLowerHex(lower, issuerHexLen) {
		return "", fmt.Errorf("issuer must be %d hex characters", issuerHexLen)
	}
	return issuerHex(lower), nil
}

func parseBucketName(raw string) (bucketName, error) {
	if len(raw) < 3 || len(raw) > 63 {
		return "", errors.New("bucket name length must be between 3 and 63")
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		isLower := c >= 'a' && c <= 'z'
		isDigit := c >= '0' && c <= '9'
		isDash := c == '-'
		if !isLower && !isDigit && !isDash {
			return "", errors.New("bucket name contains invalid characters")
		}
		if (i == 0 || i == len(raw)-1) && isDash {
			return "", errors.New("bucket name cannot start or end with a hyphen")
		}
	}
	return bucketName(raw), nil
}

func parseRegionName(raw string) (regionName, error) {
	if len(raw) < 2 || len(raw) > 32 {
		return "", errors.New("region name length must be between 2 and 32")
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		isLower := c >= 'a' && c <= 'z'
		isDigit := c >= '0' && c <= '9'
		isDash := c == '-'
		if !isLower && !isDigit && !isDash {
			return "", errors.New("region name contains invalid characters")
		}
		if (i == 0 || i == len(raw)-1) && isDash {
			return "", errors.New("region name cannot start or end with a hyphen")
		}
	}
	return regionName(raw), nil
}

func parseHexNonce(raw string) (hexNonce, error) {
	if !isLowerHex(raw, nonceHexLen) {
		return "", fmt.Errorf("nonce must be %d lowercase hex characters", nonceHexLen)
	}
	return hexNonce(raw), nil
}

func parseObjectDigest(raw string) (objectDigest, error) {
	if !isLowerHex(raw, nonceHexLen) {
		return "", fmt.Errorf("object sha256 must be %d lowercase hex characters", nonceHexLen)
	}
	return objectDigest(raw), nil
}

func newRandomNonce() (hexNonce, error) {
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("generate random nonce: %w", err)
	}
	return hexNonce(hex.EncodeToString(buf[:])), nil
}

func parseLoopbackEndpoint(raw string) (loopbackEndpoint, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return loopbackEndpoint{}, errors.New("s3 endpoint URL is malformed")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return loopbackEndpoint{}, errors.New("s3 endpoint scheme must be http or https")
	}
	if u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
		return loopbackEndpoint{}, errors.New("s3 endpoint must contain only scheme and host:port")
	}
	host, portStr, err := net.SplitHostPort(u.Host)
	if err != nil {
		return loopbackEndpoint{}, errors.New("s3 endpoint must include host and port")
	}
	if host != "127.0.0.1" && host != "::1" {
		return loopbackEndpoint{}, errors.New("s3 endpoint host must be literal loopback 127.0.0.1 or ::1")
	}
	portVal, err := strconv.ParseUint(portStr, 10, 16)
	if err != nil || portVal < 1024 || portVal > 65535 {
		return loopbackEndpoint{}, errors.New("s3 endpoint port must be between 1024 and 65535")
	}
	canonicalHostPort := net.JoinHostPort(host, strconv.FormatUint(portVal, 10))
	canonicalURL := u.Scheme + "://" + canonicalHostPort
	if u.Host != canonicalHostPort || raw != canonicalURL {
		return loopbackEndpoint{}, errors.New("s3 endpoint must be canonical")
	}
	return loopbackEndpoint{
		raw:      canonicalURL,
		scheme:   u.Scheme,
		hostPort: canonicalHostPort,
	}, nil
}

func isLowerHex(s string, wantLen int) bool {
	if len(s) != wantLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func bootKey(v vaultID) string {
	return "mail/" + string(v) + "/in/boot"
}

func helloKey(v vaultID, c hexNonce) string {
	return "mail/" + string(v) + "/out/" + string(c) + "/hello"
}

func inboundKey(v vaultID, c, r hexNonce, seq uint64) string {
	return "mail/" + string(v) + "/in/" + string(c) + "/" + string(r) + "/" + strconv.FormatUint(seq, 10)
}

func outboundKey(v vaultID, c, r hexNonce, seq uint64) string {
	return "mail/" + string(v) + "/out/" + string(c) + "/" + string(r) + "/" + strconv.FormatUint(seq, 10)
}

func objectKeyForVault(v vaultID, d objectDigest) string {
	return "objects/" + string(v) + "/" + string(d)
}

func isAllowedRelayGetKey(v vaultID, key string) bool {
	if key == bootKey(v) {
		return true
	}
	objPrefix := "objects/" + string(v) + "/"
	if strings.HasPrefix(key, objPrefix) {
		return isLowerHex(strings.TrimPrefix(key, objPrefix), nonceHexLen)
	}
	inPrefix := "mail/" + string(v) + "/in/"
	if !strings.HasPrefix(key, inPrefix) {
		return false
	}
	rest := strings.TrimPrefix(key, inPrefix)
	parts := strings.Split(rest, "/")
	if len(parts) != 3 {
		return false
	}
	if !isLowerHex(parts[0], nonceHexLen) || !isLowerHex(parts[1], nonceHexLen) {
		return false
	}
	return isPositiveSeq(parts[2])
}

func isAllowedRelayPutKey(v vaultID, key string) bool {
	outPrefix := "mail/" + string(v) + "/out/"
	if !strings.HasPrefix(key, outPrefix) {
		return false
	}
	rest := strings.TrimPrefix(key, outPrefix)
	parts := strings.Split(rest, "/")
	if len(parts) == 2 && parts[1] == "hello" {
		return isLowerHex(parts[0], nonceHexLen)
	}
	if len(parts) == 3 {
		return isLowerHex(parts[0], nonceHexLen) && isLowerHex(parts[1], nonceHexLen) && isPositiveSeq(parts[2])
	}
	return false
}

func isPositiveSeq(s string) bool {
	if len(s) == 0 || len(s) > 18 || s[0] == '0' {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func decodeStrictJSON(data []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	if err := dec.Decode(dst); err != nil {
		return errors.New("malformed json payload")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return errors.New("trailing data after json payload")
	}
	return nil
}

func parseBootDoc(data []byte, expectedVault vaultID) (hexNonce, error) {
	if len(data) == 0 || len(data) > maxBootBytes {
		return "", errors.New("boot document size out of bounds")
	}
	var doc bootDoc
	if err := decodeStrictJSON(data, &doc); err != nil {
		return "", err
	}
	if doc.V != protocolVersion {
		return "", errors.New("unsupported boot version")
	}
	if doc.Vault != string(expectedVault) {
		return "", errors.New("boot vault mismatch")
	}
	return parseHexNonce(doc.Challenge)
}

func parseInboundEnvelope(data []byte, expectedVault vaultID, expectedChallenge, expectedRelay hexNonce, expectedSeq uint64) (inboundFrame, error) {
	if len(data) == 0 || len(data) > maxMailBytes {
		return inboundFrame{}, errors.New("inbound envelope size out of bounds")
	}
	var raw rawInEnvelope
	if err := decodeStrictJSON(data, &raw); err != nil {
		return inboundFrame{}, err
	}
	if raw.V != protocolVersion {
		return inboundFrame{}, errors.New("unsupported inbound version")
	}
	if raw.Vault != string(expectedVault) {
		return inboundFrame{}, errors.New("inbound vault mismatch")
	}
	if raw.Challenge != string(expectedChallenge) {
		return inboundFrame{}, errors.New("inbound challenge mismatch")
	}
	if raw.RelayNonce != string(expectedRelay) {
		return inboundFrame{}, errors.New("inbound relay nonce mismatch")
	}
	if raw.Seq == 0 || raw.Seq != expectedSeq {
		return inboundFrame{}, errors.New("inbound sequence mismatch")
	}
	if len(raw.Frame) == 0 {
		return inboundFrame{}, errors.New("inbound frame missing")
	}
	if len(raw.Refs) > maxRefsPerFrame {
		return inboundFrame{}, errors.New("inbound object reference count exceeds limit")
	}

	refs := make([]objectRef, len(raw.Refs))
	for i, rr := range raw.Refs {
		digest, err := parseObjectDigest(rr.SHA256)
		if err != nil {
			return inboundFrame{}, errors.New("invalid object reference digest")
		}
		if rr.Size < 1 || rr.Size > maxObjectBytes {
			return inboundFrame{}, errors.New("object reference size out of bounds")
		}
		steps, err := parseRefPath(rr.Path)
		if err != nil {
			return inboundFrame{}, err
		}
		refs[i] = objectRef{
			path:   steps,
			digest: digest,
			size:   rr.Size,
		}
	}

	return inboundFrame{
		seq:   raw.Seq,
		frame: raw.Frame,
		refs:  refs,
	}, nil
}

func parseRefPath(raw []any) ([]pathStep, error) {
	if len(raw) == 0 || len(raw) > maxRefPathDepth {
		return nil, errors.New("object reference path length out of bounds")
	}
	steps := make([]pathStep, len(raw))
	for i, elem := range raw {
		switch v := elem.(type) {
		case string:
			steps[i] = pathStep{key: v}
		case json.Number:
			s := v.String()
			if s == "" || strings.ContainsAny(s, ".eE+-") {
				return nil, errors.New("object reference path index must be non-negative integer")
			}
			idx, err := strconv.Atoi(s)
			if err != nil || idx < 0 || idx > maxRefIndex {
				return nil, errors.New("object reference path index out of bounds")
			}
			steps[i] = pathStep{isIndex: true, index: idx}
		default:
			return nil, errors.New("object reference path segment must be string or integer")
		}
	}
	return steps, nil
}

func validateJSONObjectLine(raw []byte, maxBytes int) ([]byte, error) {
	if len(raw) == 0 || len(raw) > maxBytes {
		return nil, errors.New("json frame line size out of bounds")
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, raw); err != nil {
		return nil, errors.New("json frame line is invalid")
	}
	out := compact.Bytes()
	if len(out) == 0 || len(out) > maxBytes || out[0] != '{' || out[len(out)-1] != '}' {
		return nil, errors.New("json frame line must be a json object")
	}
	return out, nil
}
