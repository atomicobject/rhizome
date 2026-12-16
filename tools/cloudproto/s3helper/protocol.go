package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strconv"
	"strings"
)

const (
	protocolVersion    = 1
	frameHeaderBytes   = 8
	maxMetaBytes       = 64 << 10
	maxCABytes         = 1 << 20
	maxCiphertextBytes = 128 << 20
	objectKeyHexLen    = 64
)

var (
	errFrameOversized = errors.New("frame payload exceeds limit")
	errFrameMalformed = errors.New("frame header is malformed")
)

type requestOp string

const (
	opInit requestOp = "init"
	opPut  requestOp = "put"
	opGet  requestOp = "get"
)

type errorCode string

const (
	errCodeInvalidInput errorCode = "invalid_input"
	errCodeNotFound     errorCode = "not_found"
	errCodeHostPolicy   errorCode = "host_policy"
	errCodeTLS          errorCode = "tls_error"
	errCodeTimeout      errorCode = "timeout"
	errCodeOversized    errorCode = "oversized"
	errCodeS3           errorCode = "s3_error"
	errCodeInternal     errorCode = "internal"
)

type requestMeta struct {
	Version         int       `json:"v"`
	ID              uint64    `json:"id"`
	Op              requestOp `json:"op"`
	TimeoutMS       int64     `json:"timeout_ms,omitempty"`
	Key             string    `json:"key,omitempty"`
	Endpoint        string    `json:"endpoint,omitempty"`
	Region          string    `json:"region,omitempty"`
	Bucket          string    `json:"bucket,omitempty"`
	AccessKeyID     string    `json:"access_key_id,omitempty"`
	SecretAccessKey string    `json:"secret_access_key,omitempty"`
	CreateBucket    bool      `json:"create_bucket,omitempty"`
}

type responseMeta struct {
	Version   int       `json:"v"`
	ID        uint64    `json:"id"`
	OK        bool      `json:"ok"`
	Code      errorCode `json:"code,omitempty"`
	Error     string    `json:"error,omitempty"`
	ReqPuts   int64     `json:"req_puts"`
	ReqGets   int64     `json:"req_gets"`
	TotalPuts int64     `json:"total_puts"`
	TotalGets int64     `json:"total_gets"`
}

type objectKey string

func parseObjectKey(raw string) (objectKey, error) {
	if len(raw) != objectKeyHexLen {
		return "", fmt.Errorf("object key must be %d lowercase hex characters", objectKeyHexLen)
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		isDigit := c >= '0' && c <= '9'
		isHex := c >= 'a' && c <= 'f'
		if !isDigit && !isHex {
			return "", fmt.Errorf("object key must be %d lowercase hex characters", objectKeyHexLen)
		}
	}
	return objectKey(raw), nil
}

type bucketName string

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

type regionName string

func parseRegionName(raw string) (regionName, error) {
	if len(raw) < 2 || len(raw) > 32 {
		return "", errors.New("region name is invalid")
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
			return "", errors.New("region name contains invalid characters")
		}
	}
	return regionName(raw), nil
}

type loopbackEndpoint struct {
	raw      string
	hostPort string
	port     uint16
}

func parseLoopbackEndpoint(raw string) (loopbackEndpoint, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return loopbackEndpoint{}, &hostPolicyError{msg: "endpoint URL is malformed"}
	}
	if u.Scheme != "https" {
		return loopbackEndpoint{}, &hostPolicyError{msg: "endpoint scheme must be https"}
	}
	if u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
		return loopbackEndpoint{}, &hostPolicyError{msg: "endpoint URL must contain only scheme and host:port"}
	}
	host, portStr, err := net.SplitHostPort(u.Host)
	if err != nil {
		return loopbackEndpoint{}, &hostPolicyError{msg: "endpoint must specify literal 127.0.0.1 and port"}
	}
	if host != "127.0.0.1" {
		return loopbackEndpoint{}, &hostPolicyError{msg: "endpoint host must be literal 127.0.0.1"}
	}
	portVal, err := strconv.ParseUint(portStr, 10, 16)
	if err != nil || portVal < 1024 || portVal > 65535 {
		return loopbackEndpoint{}, &hostPolicyError{msg: "endpoint port must be an unprivileged TCP port"}
	}
	canonicalHostPort := fmt.Sprintf("127.0.0.1:%d", portVal)
	canonicalURL := "https://" + canonicalHostPort
	if u.Host != canonicalHostPort || raw != canonicalURL {
		return loopbackEndpoint{}, &hostPolicyError{msg: "endpoint must be canonical https://127.0.0.1:<port>"}
	}
	return loopbackEndpoint{
		raw:      canonicalURL,
		hostPort: canonicalHostPort,
		port:     uint16(portVal),
	}, nil
}

func readFrame(r io.Reader, maxPayload uint32) ([]byte, []byte, error) {
	var header [frameHeaderBytes]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return nil, nil, err
	}
	metaLen := binary.BigEndian.Uint32(header[0:4])
	payloadLen := binary.BigEndian.Uint32(header[4:8])
	if metaLen == 0 || metaLen > maxMetaBytes {
		return nil, nil, errFrameMalformed
	}
	if payloadLen > maxPayload {
		return nil, nil, errFrameOversized
	}
	meta := make([]byte, metaLen)
	if _, err := io.ReadFull(r, meta); err != nil {
		return nil, nil, err
	}
	if payloadLen == 0 {
		return meta, nil, nil
	}
	payload := make([]byte, payloadLen)
	if _, err := io.ReadFull(r, payload); err != nil {
		return nil, nil, err
	}
	return meta, payload, nil
}

func writeFrame(w io.Writer, meta []byte, payload []byte) error {
	if len(meta) == 0 || len(meta) > maxMetaBytes {
		return errFrameMalformed
	}
	if len(payload) > maxCiphertextBytes {
		return errFrameOversized
	}
	buf := make([]byte, frameHeaderBytes+len(meta))
	binary.BigEndian.PutUint32(buf[0:4], uint32(len(meta)))
	binary.BigEndian.PutUint32(buf[4:8], uint32(len(payload)))
	copy(buf[frameHeaderBytes:], meta)
	if err := writeAll(w, buf); err != nil {
		return err
	}
	if len(payload) > 0 {
		return writeAll(w, payload)
	}
	return nil
}

func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

func sanitizeError(msg string, secrets ...string) string {
	out := msg
	for _, s := range secrets {
		if s != "" {
			out = strings.ReplaceAll(out, s, "[REDACTED]")
		}
	}
	return out
}
