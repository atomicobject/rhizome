package mailbox

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type PutObjectInput struct {
	Bucket      string
	Key         string
	Body        []byte
	ContentType string
}

type GetObjectInput struct {
	Bucket string
	Key    string
}

type GetObjectOutput struct {
	Body             io.ReadCloser
	ContentLength    int64
	HasContentLength bool
}

// ObjectStore is the narrow S3 boundary required by Mailbox.
// Implementations must perform only PutObject and GetObject.
type ObjectStore interface {
	PutObject(ctx context.Context, input PutObjectInput) error
	GetObject(ctx context.Context, input GetObjectInput) (GetObjectOutput, error)
}

type LoopbackStore struct {
	endpoint   string
	hostPort   string
	accessKey  string
	transport  *http.Transport
	httpClient *http.Client
}

func NewLoopbackStore(endpointURL, accessKey string, callTimeout time.Duration) (*LoopbackStore, error) {
	canonical, hostPort, err := parseLoopbackURL(endpointURL)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrMailboxValidation, err)
	}
	if strings.TrimSpace(accessKey) == "" || strings.ContainsAny(accessKey, " /\r\n") {
		return nil, fmt.Errorf("%w: invalid loopback access key", ErrMailboxValidation)
	}
	if callTimeout <= 0 {
		callTimeout = 30 * time.Second
	}

	dialer := &net.Dialer{
		Timeout:   min(10*time.Second, callTimeout),
		KeepAlive: 30 * time.Second,
	}
	tr := &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if (network != "tcp" && network != "tcp4" && network != "tcp6") || addr != hostPort {
				return nil, errors.New("loopback dial target mismatch")
			}
			return dialer.DialContext(ctx, network, hostPort)
		},
		MaxIdleConns:          8,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       60 * time.Second,
		ResponseHeaderTimeout: callTimeout,
	}
	client := &http.Client{
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("HTTP redirects are disabled")
		},
	}

	return &LoopbackStore{
		endpoint:   canonical,
		hostPort:   hostPort,
		accessKey:  accessKey,
		transport:  tr,
		httpClient: client,
	}, nil
}

func (s *LoopbackStore) Close() {
	s.transport.CloseIdleConnections()
}

func (s *LoopbackStore) PutObject(ctx context.Context, input PutObjectInput) error {
	targetURL := s.endpoint + "/" + input.Bucket + "/" + input.Key + "?x-id=PutObject"
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, targetURL, bytes.NewReader(input.Body))
	if err != nil {
		return &StoreError{Op: "PutObject", Code: "InvalidRequest"}
	}
	req.ContentLength = int64(len(input.Body))
	if input.ContentType != "" {
		req.Header.Set("Content-Type", input.ContentType)
	}
	req.Header.Set("Authorization", s.authHeader())

	resp, err := s.httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w: PutObject transport error", ErrMailboxTransport)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()

	if resp.StatusCode == http.StatusOK {
		return nil
	}
	return parseS3XMLError("PutObject", resp.StatusCode, resp.Body)
}

func (s *LoopbackStore) GetObject(ctx context.Context, input GetObjectInput) (GetObjectOutput, error) {
	targetURL := s.endpoint + "/" + input.Bucket + "/" + input.Key + "?x-id=GetObject"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return GetObjectOutput{}, &StoreError{Op: "GetObject", Code: "InvalidRequest"}
	}
	req.Header.Set("Authorization", s.authHeader())

	resp, err := s.httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return GetObjectOutput{}, ctx.Err()
		}
		return GetObjectOutput{}, fmt.Errorf("%w: GetObject transport error", ErrMailboxTransport)
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return GetObjectOutput{}, parseS3XMLError("GetObject", resp.StatusCode, resp.Body)
	}

	out := GetObjectOutput{Body: resp.Body}
	if resp.ContentLength >= 0 {
		out.ContentLength = resp.ContentLength
		out.HasContentLength = true
	}
	return out, nil
}

func (s *LoopbackStore) authHeader() string {
	return fmt.Sprintf(
		"AWS4-HMAC-SHA256 Credential=%s/20261217/%s/s3/aws4_request, SignedHeaders=host, Signature=0",
		s.accessKey,
		MockRegion,
	)
}

type xmlErrorDoc struct {
	Code string `xml:"Code"`
}

func parseS3XMLError(op string, statusCode int, body io.Reader) error {
	raw, _ := io.ReadAll(io.LimitReader(body, 4096))
	var parsed xmlErrorDoc
	code := "UnknownError"
	if err := xml.Unmarshal(raw, &parsed); err == nil && parsed.Code != "" {
		code = SanitizeS3Code(parsed.Code)
	}
	return &StoreError{
		Op:         op,
		Code:       code,
		StatusCode: statusCode,
	}
}

func parseLoopbackURL(raw string) (canonical string, hostPort string, err error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", "", errors.New("loopback endpoint URL is malformed")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", "", errors.New("loopback endpoint scheme must be http or https")
	}
	if u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
		return "", "", errors.New("loopback endpoint must contain only scheme and host:port")
	}
	host, portStr, err := net.SplitHostPort(u.Host)
	if err != nil {
		return "", "", errors.New("loopback endpoint must include host and port")
	}
	if host != "127.0.0.1" && host != "::1" {
		return "", "", errors.New("loopback endpoint host must be 127.0.0.1 or ::1")
	}
	portVal, err := strconv.ParseUint(portStr, 10, 16)
	if err != nil || portVal < 1024 || portVal > 65535 {
		return "", "", errors.New("loopback endpoint port must be between 1024 and 65535")
	}
	canonicalHostPort := net.JoinHostPort(host, strconv.FormatUint(portVal, 10))
	canonicalURL := u.Scheme + "://" + canonicalHostPort
	if u.Host != canonicalHostPort || raw != canonicalURL {
		return "", "", errors.New("loopback endpoint must be canonical")
	}
	return canonicalURL, canonicalHostPort, nil
}
