package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
	smithyhttp "github.com/aws/smithy-go/transport/http"
)

var (
	errNotFound             = errors.New("s3 object not found")
	errPolicyViolation      = errors.New("s3 request violates relay policy")
	errRequestBudgetReached = errors.New("s3 request budget exceeded")
	errObjectOversized      = errors.New("s3 object exceeds size limit")
)

type objectStream struct {
	body          io.ReadCloser
	contentLength int64
	hasLength     bool
}

type mailboxStore interface {
	GetBoot(ctx context.Context) ([]byte, error)
	GetInbound(ctx context.Context, challenge, relayNonce hexNonce, seq uint64) ([]byte, error)
	OpenObject(ctx context.Context, digest objectDigest) (objectStream, error)
	PutHello(ctx context.Context, challenge hexNonce, body []byte) error
	PutOutbound(ctx context.Context, challenge, relayNonce hexNonce, seq uint64, body []byte) error
	RequestCount() int64
	Close()
}

type s3MailboxStore struct {
	client     *s3.Client
	transport  *http.Transport
	policy     *policyTransport
	bucket     bucketName
	vault      vaultID
	callBudget time.Duration
}

type s3StoreConfig struct {
	bucket           bucketName
	region           regionName
	vault            vaultID
	creds            aws.CredentialsProvider
	loopback         *loopbackEndpoint
	maxTotalRequests int64
	callTimeout      time.Duration
}

func newS3Transport(loopback *loopbackEndpoint, callTimeout time.Duration) *http.Transport {
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	tr := &http.Transport{
		Proxy: nil,
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12,
		},
		MaxIdleConns:          8,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: callTimeout,
		ExpectContinueTimeout: 1 * time.Second,
	}
	if loopback != nil {
		pinnedHostPort := loopback.hostPort
		tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			if (network != "tcp" && network != "tcp4" && network != "tcp6") || addr != pinnedHostPort {
				return nil, fmt.Errorf("%w: dial target mismatch", errPolicyViolation)
			}
			return dialer.DialContext(ctx, network, pinnedHostPort)
		}
	} else {
		tr.DialContext = dialer.DialContext
	}

	return tr
}

func newS3Client(region regionName, creds aws.CredentialsProvider, loopback *loopbackEndpoint, policy http.RoundTripper) *s3.Client {
	httpClient := &http.Client{
		Transport: policy,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return fmt.Errorf("%w: HTTP redirects are disabled", errPolicyViolation)
		},
	}

	awsCfg := aws.Config{
		Region:      string(region),
		Credentials: creds,
		HTTPClient:  httpClient,
		Retryer: func() aws.Retryer {
			return aws.NopRetryer{}
		},
	}
	return s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		o.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
		o.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
		if loopback != nil {
			o.BaseEndpoint = aws.String(loopback.raw)
			o.UsePathStyle = true
		}
	})
}

func newS3MailboxStore(cfg s3StoreConfig) (*s3MailboxStore, error) {
	if cfg.creds == nil {
		return nil, errors.New("credentials provider is required")
	}
	if cfg.maxTotalRequests <= 0 {
		return nil, errors.New("max total S3 requests must be positive")
	}
	if cfg.callTimeout <= 0 {
		cfg.callTimeout = 30 * time.Second
	}

	tr := newS3Transport(cfg.loopback, cfg.callTimeout)
	policy := &policyTransport{
		base:        tr,
		bucket:      cfg.bucket,
		region:      cfg.region,
		vault:       cfg.vault,
		loopback:    cfg.loopback,
		maxRequests: cfg.maxTotalRequests,
	}
	client := newS3Client(cfg.region, cfg.creds, cfg.loopback, policy)

	return &s3MailboxStore{
		client:     client,
		transport:  tr,
		policy:     policy,
		bucket:     cfg.bucket,
		vault:      cfg.vault,
		callBudget: cfg.callTimeout,
	}, nil
}

func (s *s3MailboxStore) GetBoot(ctx context.Context) ([]byte, error) {
	return s.getSmallBounded(ctx, bootKey(s.vault), maxBootBytes, true)
}

func (s *s3MailboxStore) GetInbound(ctx context.Context, challenge, relayNonce hexNonce, seq uint64) ([]byte, error) {
	return s.getSmallBounded(ctx, inboundKey(s.vault, challenge, relayNonce, seq), maxMailBytes, true)
}

func (s *s3MailboxStore) OpenObject(ctx context.Context, digest objectDigest) (objectStream, error) {
	key := objectKeyForVault(s.vault, digest)
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(string(s.bucket)),
		Key:    aws.String(key),
	})
	if err != nil {
		return objectStream{}, sanitizeS3Error("open_object", err, false)
	}
	stream := objectStream{body: out.Body}
	if out.ContentLength != nil {
		if *out.ContentLength < 1 || *out.ContentLength > maxObjectBytes {
			_ = out.Body.Close()
			return objectStream{}, errObjectOversized
		}
		stream.contentLength = *out.ContentLength
		stream.hasLength = true
	}
	return stream, nil
}

func (s *s3MailboxStore) PutHello(ctx context.Context, challenge hexNonce, body []byte) error {
	if len(body) == 0 || len(body) > maxBootBytes {
		return errors.New("hello document size out of bounds")
	}
	return s.putBounded(ctx, helloKey(s.vault, challenge), body)
}

func (s *s3MailboxStore) PutOutbound(ctx context.Context, challenge, relayNonce hexNonce, seq uint64, body []byte) error {
	if len(body) == 0 || len(body) > maxMailBytes {
		return errors.New("outbound envelope size out of bounds")
	}
	return s.putBounded(ctx, outboundKey(s.vault, challenge, relayNonce, seq), body)
}

func (s *s3MailboxStore) RequestCount() int64 {
	return s.policy.requests.Load()
}

func (s *s3MailboxStore) Close() {
	s.transport.CloseIdleConnections()
}

func (s *s3MailboxStore) getSmallBounded(ctx context.Context, key string, limit int64, treatAccessDeniedAsMissing bool) ([]byte, error) {
	callCtx, cancel := context.WithTimeout(ctx, s.callBudget)
	defer cancel()

	out, err := s.client.GetObject(callCtx, &s3.GetObjectInput{
		Bucket: aws.String(string(s.bucket)),
		Key:    aws.String(key),
	})
	if err != nil {
		return nil, sanitizeS3Error("get_mail", err, treatAccessDeniedAsMissing)
	}
	defer out.Body.Close()

	if out.ContentLength != nil && *out.ContentLength > limit {
		return nil, errObjectOversized
	}
	data, err := io.ReadAll(io.LimitReader(out.Body, limit+1))
	if err != nil {
		return nil, errors.New("read S3 mailbox object failed")
	}
	if int64(len(data)) > limit {
		return nil, errObjectOversized
	}
	return data, nil
}

func (s *s3MailboxStore) putBounded(ctx context.Context, key string, body []byte) error {
	callCtx, cancel := context.WithTimeout(ctx, s.callBudget)
	defer cancel()

	_, err := s.client.PutObject(callCtx, &s3.PutObjectInput{
		Bucket:        aws.String(string(s.bucket)),
		Key:           aws.String(key),
		Body:          bytes.NewReader(body),
		ContentLength: aws.Int64(int64(len(body))),
		ContentType:   aws.String("application/json"),
	})
	if err != nil {
		return sanitizeS3Error("put_mail", err, false)
	}
	return nil
}

func sanitizeS3Error(stage string, err error, treatAccessDeniedAsMissing bool) error {
	if errors.Is(err, errPolicyViolation) || errors.Is(err, errRequestBudgetReached) || errors.Is(err, errObjectOversized) {
		return err
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return err
	}
	var noSuchKey *types.NoSuchKey
	if errors.As(err, &noSuchKey) {
		return errNotFound
	}
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		code := apiErr.ErrorCode()
		switch code {
		case "NoSuchKey", "NotFound":
			return errNotFound
		case "AccessDenied":
			// Without s3:ListBucket, S3 returns 403 AccessDenied for absent keys.
			if treatAccessDeniedAsMissing {
				return errNotFound
			}
			return fmt.Errorf("s3 %s failed: AccessDenied", stage)
		default:
			return fmt.Errorf("s3 %s failed: %s", stage, sanitizeCode(code))
		}
	}
	var respErr *smithyhttp.ResponseError
	if errors.As(err, &respErr) {
		if respErr.HTTPStatusCode() == http.StatusNotFound {
			return errNotFound
		}
		return fmt.Errorf("s3 %s failed: HTTP %d", stage, respErr.HTTPStatusCode())
	}
	return fmt.Errorf("s3 %s failed: transport error", stage)
}

func sanitizeCode(code string) string {
	if len(code) == 0 || len(code) > 64 {
		return "UnknownError"
	}
	for i := 0; i < len(code); i++ {
		c := code[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		if !isAlpha && !isDigit && c != '_' && c != '-' {
			return "UnknownError"
		}
	}
	return code
}

type policyTransport struct {
	base        http.RoundTripper
	bucket      bucketName
	region      regionName
	vault       vaultID
	loopback    *loopbackEndpoint
	maxRequests int64
	requests    atomic.Int64
}

func (rt *policyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := rt.validateRequest(req); err != nil {
		return nil, err
	}
	if rt.requests.Add(1) > rt.maxRequests {
		return nil, errRequestBudgetReached
	}
	return rt.base.RoundTrip(req)
}

func (rt *policyTransport) validateRequest(req *http.Request) error {
	if req == nil || req.URL == nil {
		return fmt.Errorf("%w: missing URL", errPolicyViolation)
	}
	if req.URL.User != nil {
		return fmt.Errorf("%w: URL userinfo forbidden", errPolicyViolation)
	}

	key, err := rt.extractBucketKey(req)
	if err != nil {
		return err
	}

	switch req.Method {
	case http.MethodGet:
		if req.URL.RawQuery != "" && req.URL.RawQuery != "x-id=GetObject" {
			return fmt.Errorf("%w: unsupported GET query", errPolicyViolation)
		}
		if !isAllowedRelayGetKey(rt.vault, key) {
			return fmt.Errorf("%w: GET key outside vault policy", errPolicyViolation)
		}
		return nil
	case http.MethodPut:
		if req.URL.RawQuery != "" && req.URL.RawQuery != "x-id=PutObject" {
			return fmt.Errorf("%w: unsupported PUT query", errPolicyViolation)
		}
		if !isAllowedRelayPutKey(rt.vault, key) {
			return fmt.Errorf("%w: PUT key outside vault policy", errPolicyViolation)
		}
		return nil
	default:
		return fmt.Errorf("%w: HTTP method not permitted", errPolicyViolation)
	}
}

func (rt *policyTransport) extractBucketKey(req *http.Request) (string, error) {
	if rt.loopback != nil {
		if req.URL.Scheme != rt.loopback.scheme {
			return "", fmt.Errorf("%w: loopback scheme mismatch", errPolicyViolation)
		}
		if req.URL.Host != rt.loopback.hostPort {
			return "", fmt.Errorf("%w: loopback host mismatch", errPolicyViolation)
		}
		if req.Host != "" && req.Host != rt.loopback.hostPort {
			return "", fmt.Errorf("%w: loopback Host header mismatch", errPolicyViolation)
		}
		prefix := "/" + string(rt.bucket) + "/"
		if !strings.HasPrefix(req.URL.Path, prefix) {
			return "", fmt.Errorf("%w: path outside configured bucket", errPolicyViolation)
		}
		return strings.TrimPrefix(req.URL.Path, prefix), nil
	}

	if req.URL.Scheme != "https" {
		return "", fmt.Errorf("%w: AWS S3 requests must use HTTPS", errPolicyViolation)
	}
	virtualHost := string(rt.bucket) + ".s3." + string(rt.region) + ".amazonaws.com"
	regionalHost := "s3." + string(rt.region) + ".amazonaws.com"
	host := req.URL.Host
	if req.Host != "" && req.Host != host {
		return "", fmt.Errorf("%w: Host header mismatch", errPolicyViolation)
	}
	if host == virtualHost {
		if !strings.HasPrefix(req.URL.Path, "/") || len(req.URL.Path) <= 1 {
			return "", fmt.Errorf("%w: empty object key", errPolicyViolation)
		}
		return strings.TrimPrefix(req.URL.Path, "/"), nil
	}
	if host == regionalHost {
		prefix := "/" + string(rt.bucket) + "/"
		if !strings.HasPrefix(req.URL.Path, prefix) {
			return "", fmt.Errorf("%w: path outside configured bucket", errPolicyViolation)
		}
		return strings.TrimPrefix(req.URL.Path, prefix), nil
	}
	return "", fmt.Errorf("%w: host outside regional S3 endpoint", errPolicyViolation)
}
