package mailbox

import (
	"bytes"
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
	ProtocolVersion    = 1
	MaxBootBytes       = 4 << 10
	MaxMailBytes       = 8 << 20
	MaxObjectBytes     = 128 << 20
	MaxCiphertextBytes = 128 << 20
	DefaultChunkBytes  = confidential.DefaultChunkBytes
	MaxChunkBytes      = confidential.MaxChunkBytes
	MaxRefsPerFrame    = 4
	MaxJSONDepth       = 32
)

type PublishedObject struct {
	Key       string
	SHA256    string
	B64SHA256 string
	Size      int64
	B64Len    int
}

type ObjectRef struct {
	Path   []any  `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

type RelayExchangeMetrics struct {
	ObjectFetchMS float64
	ObjectBytes   int64
	ObjectCount   int
	GuestMS       float64
	RelayTotalMS  float64
	InPolls       int
}

type ExchangeMetrics struct {
	Seq              uint64
	BindMS           float64
	BindPolls        int
	InPutMS          float64
	InBytes          int
	OutPollMS        float64
	OutPolls         int
	OutBytes         int
	TotalMS          float64
	SubstitutedRefs  int
	SubstitutedBytes int64
	Relay            *RelayExchangeMetrics
}

type MailboxMetrics struct {
	PublishPuts        int
	PublishDedupHits   int
	PublishBytes       int64
	PublishMS          float64
	Resets             int
	BootPutMS          float64
	Exchanges          int
	S3Puts             int
	S3Gets             int
	BindMS             float64
	BindPolls          int
	InPutMS            float64
	InBytes            int64
	OutPollMS          float64
	OutPolls           int
	OutBytes           int64
	ExchangeTotalMS    float64
	SubstitutedRefs    int
	SubstitutedBytes   int64
	RelayObjectFetchMS float64
	RelayObjectBytes   int64
	RelayGuestMS       float64
	RelayTotalMS       float64
}

func ValidateBucket(bucket string) error {
	if len(bucket) < 3 || len(bucket) > 63 {
		return fmt.Errorf("%w: bucket name must be 3-63 lowercase letters, digits, or hyphens", ErrMailboxValidation)
	}
	for i := 0; i < len(bucket); i++ {
		c := bucket[i]
		isLower := c >= 'a' && c <= 'z'
		isDigit := c >= '0' && c <= '9'
		isDash := c == '-'
		if !isLower && !isDigit && !isDash {
			return fmt.Errorf("%w: bucket name must be 3-63 lowercase letters, digits, or hyphens", ErrMailboxValidation)
		}
		if (i == 0 || i == len(bucket)-1) && isDash {
			return fmt.Errorf("%w: bucket name must be 3-63 lowercase letters, digits, or hyphens", ErrMailboxValidation)
		}
	}
	return nil
}

func ValidateVault(vault string) error {
	if err := confidential.ValidateLabel(vault); err != nil {
		return fmt.Errorf("%w: vault id must be 1-64 safe label characters", ErrMailboxValidation)
	}
	return nil
}

func isLowerHex64(s string) bool {
	if len(s) != 64 {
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

type strictUint64 struct {
	val uint64
	set bool
}

func (u *strictUint64) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "" || s == "null" || s[0] < '0' || s[0] > '9' || strings.ContainsAny(s, ".eE+-") {
		return errors.New("expected non-negative integer")
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return err
	}
	u.val = v
	u.set = true
	return nil
}

type strictNonNegFloat struct {
	val float64
	set bool
}

func (f *strictNonNegFloat) UnmarshalJSON(b []byte) error {
	s := strings.TrimSpace(string(b))
	if s == "" || s == "null" || s[0] == '"' || s[0] == 't' || s[0] == 'f' {
		return errors.New("expected number")
	}
	var v float64
	if err := json.Unmarshal(b, &v); err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return errors.New("expected finite non-negative number")
	}
	f.val = v
	f.set = true
	return nil
}

type bootDocument struct {
	V         int    `json:"v"`
	Vault     string `json:"vault"`
	Challenge string `json:"challenge"`
}

type rawHelloDocument struct {
	V          strictUint64 `json:"v"`
	Vault      *string      `json:"vault"`
	Challenge  *string      `json:"challenge"`
	RelayNonce *string      `json:"relay_nonce"`
}

type inboundEnvelope struct {
	V          int             `json:"v"`
	Vault      string          `json:"vault"`
	Challenge  string          `json:"challenge"`
	RelayNonce string          `json:"relay_nonce"`
	Seq        uint64          `json:"seq"`
	Frame      json.RawMessage `json:"frame"`
	Refs       []ObjectRef     `json:"refs,omitempty"`
}

type rawRelayMetrics struct {
	ObjectFetchMS strictNonNegFloat `json:"object_fetch_ms"`
	ObjectBytes   strictUint64      `json:"object_bytes"`
	ObjectCount   strictUint64      `json:"object_count"`
	GuestMS       strictNonNegFloat `json:"guest_ms"`
	RelayTotalMS  strictNonNegFloat `json:"relay_total_ms"`
	InPolls       strictUint64      `json:"in_polls"`
}

type rawOutboundEnvelope struct {
	V          strictUint64     `json:"v"`
	Vault      *string          `json:"vault"`
	Challenge  *string          `json:"challenge"`
	RelayNonce *string          `json:"relay_nonce"`
	Seq        strictUint64     `json:"seq"`
	Frame      *json.RawMessage `json:"frame"`
	Metrics    *json.RawMessage `json:"metrics"`
}

func decodeStrictJSON(data []byte, dst any) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return errors.New("empty json payload")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return errors.New("trailing data after json payload")
	}
	return nil
}

func parseHelloDoc(data []byte, expectedVault, expectedChallenge string) (string, error) {
	if len(data) == 0 || len(data) > MaxBootBytes {
		return "", fmt.Errorf("%w: hello document size out of bounds", ErrMailboxProtocol)
	}
	var doc rawHelloDocument
	if err := decodeStrictJSON(data, &doc); err != nil {
		return "", fmt.Errorf("%w: hello document malformed", ErrMailboxProtocol)
	}
	if !doc.V.set || doc.Vault == nil || doc.Challenge == nil || doc.RelayNonce == nil {
		return "", fmt.Errorf("%w: hello document missing required fields", ErrMailboxProtocol)
	}
	if doc.V.val != ProtocolVersion {
		return "", fmt.Errorf("%w: hello document version unsupported", ErrMailboxProtocol)
	}
	if *doc.Vault != expectedVault {
		return "", fmt.Errorf("%w: hello document vault mismatch", ErrMailboxProtocol)
	}
	if *doc.Challenge != expectedChallenge {
		return "", fmt.Errorf("%w: hello document challenge mismatch", ErrMailboxProtocol)
	}
	if !isLowerHex64(*doc.RelayNonce) {
		return "", fmt.Errorf("%w: hello document relay_nonce invalid", ErrMailboxProtocol)
	}
	return *doc.RelayNonce, nil
}

func parseRelayMetrics(raw []byte) (*RelayExchangeMetrics, error) {
	trimmed := bytes.TrimSpace(raw)
	if bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	var m rawRelayMetrics
	if err := decodeStrictJSON(trimmed, &m); err != nil {
		return nil, fmt.Errorf("%w: outbound metrics malformed", ErrMailboxProtocol)
	}
	if !m.ObjectFetchMS.set || !m.GuestMS.set || !m.RelayTotalMS.set ||
		!m.ObjectBytes.set || !m.ObjectCount.set || !m.InPolls.set {
		return nil, fmt.Errorf("%w: outbound metrics missing required fields", ErrMailboxProtocol)
	}
	if m.ObjectBytes.val > math.MaxInt64 || m.ObjectCount.val > math.MaxInt || m.InPolls.val > math.MaxInt {
		return nil, fmt.Errorf("%w: outbound counter metric overflow", ErrMailboxProtocol)
	}
	return &RelayExchangeMetrics{
		ObjectFetchMS: m.ObjectFetchMS.val,
		ObjectBytes:   int64(m.ObjectBytes.val),
		ObjectCount:   int(m.ObjectCount.val),
		GuestMS:       m.GuestMS.val,
		RelayTotalMS:  m.RelayTotalMS.val,
		InPolls:       int(m.InPolls.val),
	}, nil
}

func parseOutboundEnvelope(
	data []byte,
	expectedVault, expectedChallenge, expectedRelayNonce string,
	expectedSeq uint64,
	maxMailBytes int,
) ([]byte, *RelayExchangeMetrics, error) {
	if len(data) == 0 || len(data) > maxMailBytes {
		return nil, nil, fmt.Errorf("%w: outbound envelope size out of bounds", ErrMailboxProtocol)
	}
	var doc rawOutboundEnvelope
	if err := decodeStrictJSON(data, &doc); err != nil {
		return nil, nil, fmt.Errorf("%w: outbound envelope malformed", ErrMailboxProtocol)
	}
	if !doc.V.set || doc.Vault == nil || doc.Challenge == nil ||
		doc.RelayNonce == nil || !doc.Seq.set || doc.Frame == nil {
		return nil, nil, fmt.Errorf("%w: outbound envelope missing required fields", ErrMailboxProtocol)
	}
	if doc.V.val != ProtocolVersion {
		return nil, nil, fmt.Errorf("%w: outbound envelope version unsupported", ErrMailboxProtocol)
	}
	if *doc.Vault != expectedVault {
		return nil, nil, fmt.Errorf("%w: outbound envelope vault mismatch", ErrMailboxProtocol)
	}
	if *doc.Challenge != expectedChallenge {
		return nil, nil, fmt.Errorf("%w: outbound envelope challenge mismatch", ErrMailboxProtocol)
	}
	if *doc.RelayNonce != expectedRelayNonce {
		return nil, nil, fmt.Errorf("%w: outbound envelope relay_nonce mismatch", ErrMailboxProtocol)
	}
	if doc.Seq.val != expectedSeq {
		return nil, nil, fmt.Errorf("%w: outbound envelope sequence mismatch", ErrMailboxProtocol)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, *doc.Frame); err != nil {
		return nil, nil, fmt.Errorf("%w: outbound reply frame malformed", ErrMailboxProtocol)
	}
	frameBytes := compact.Bytes()
	if len(frameBytes) == 0 || frameBytes[0] != '{' || frameBytes[len(frameBytes)-1] != '}' {
		return nil, nil, fmt.Errorf("%w: outbound reply frame must be a JSON object", ErrMailboxProtocol)
	}
	var metrics *RelayExchangeMetrics
	if doc.Metrics != nil {
		var err error
		metrics, err = parseRelayMetrics(*doc.Metrics)
		if err != nil {
			return nil, nil, err
		}
	}
	return append([]byte(nil), frameBytes...), metrics, nil
}

func marshalCompactJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}
