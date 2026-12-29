package main

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

const (
	maxPooledControlBytes  = 10 << 20
	maxPooledSnapshotBytes = 128 << 20
	objectRefHeader        = uint32(0xFFFFFFFF)
	objectRefBodyBytes     = 4 + 4 + 32
	maxVsockHandshakeBytes = 128
	defaultObjectPrefix    = "objects"
)

var (
	objectRefMagic = [4]byte{'R', 'Z', 'O', 0x01}
	errCleanEOF    = errors.New("clean frame boundary EOF")
)

type pooledRelayConfig struct {
	idleTimeout time.Duration
	maxLifetime time.Duration
	maxFrames   uint64
	logf        func(string, ...any)
}

func (c pooledRelayConfig) withDefaults() pooledRelayConfig {
	if c.idleTimeout <= 0 {
		c.idleTimeout = 15 * time.Minute
	}
	if c.maxLifetime <= 0 {
		c.maxLifetime = 2 * time.Hour
	}
	if c.maxFrames == 0 {
		c.maxFrames = 10000
	}
	if c.logf == nil {
		c.logf = func(string, ...any) {}
	}
	return c
}

type pooledObjectStore interface {
	Open(ctx context.Context, digest [32]byte, expectedSize uint32) (objectStream, error)
	Close() error
}

func parseObjectPrefix(raw string) (string, error) {
	if raw == "" {
		return defaultObjectPrefix, nil
	}
	if len(raw) > 128 || strings.HasPrefix(raw, "/") || strings.HasSuffix(raw, "/") {
		return "", errors.New("object-prefix must be 1 to 128 characters without leading or trailing slashes")
	}
	parts := strings.Split(raw, "/")
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return "", errors.New("object-prefix contains invalid path segment")
		}
		for i := 0; i < len(part); i++ {
			c := part[i]
			isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
			isDigit := c >= '0' && c <= '9'
			if !isAlpha && !isDigit && c != '-' && c != '_' && c != '.' {
				return "", errors.New("object-prefix contains invalid characters")
			}
		}
	}
	return raw, nil
}

type localObjectStore struct {
	root *os.Root
}

func newLocalObjectStore(dir string) (*localObjectStore, error) {
	if dir == "" || strings.ContainsRune(dir, '\x00') {
		return nil, errors.New("objects directory path is invalid")
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return nil, errors.New("objects directory is inaccessible")
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("objects directory must not be a symlink")
	}
	if !fi.IsDir() {
		return nil, errors.New("objects path is not a directory")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, errors.New("open confined objects directory failed")
	}
	return &localObjectStore{root: root}, nil
}

func (s *localObjectStore) Open(ctx context.Context, digest [32]byte, expectedSize uint32) (objectStream, error) {
	if err := ctx.Err(); err != nil {
		return objectStream{}, err
	}
	if expectedSize == 0 || expectedSize > maxPooledSnapshotBytes {
		return objectStream{}, errors.New("referenced object size out of bounds")
	}
	name := hex.EncodeToString(digest[:])
	f, err := s.root.Open(name)
	if err != nil {
		return objectStream{}, errors.New("referenced local object unavailable")
	}
	st, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return objectStream{}, errors.New("stat referenced local object failed")
	}
	if !st.Mode().IsRegular() {
		_ = f.Close()
		return objectStream{}, errors.New("referenced local object is not a regular file")
	}
	if st.Size() != int64(expectedSize) {
		_ = f.Close()
		return objectStream{}, errors.New("referenced object size mismatch")
	}
	return objectStream{
		body:          f,
		contentLength: st.Size(),
		hasLength:     true,
	}, nil
}

func (s *localObjectStore) Close() error {
	return s.root.Close()
}

type pooledS3StoreConfig struct {
	bucket           bucketName
	region           regionName
	objectPrefix     string
	creds            aws.CredentialsProvider
	loopback         *loopbackEndpoint
	maxTotalRequests int64
	callTimeout      time.Duration
}

type pooledS3ObjectStore struct {
	client       *s3.Client
	transport    *http.Transport
	bucket       bucketName
	objectPrefix string
}

func newPooledS3ObjectStore(cfg pooledS3StoreConfig) (*pooledS3ObjectStore, error) {
	if cfg.creds == nil {
		return nil, errors.New("credentials provider is required")
	}
	prefix, err := parseObjectPrefix(cfg.objectPrefix)
	if err != nil {
		return nil, err
	}
	if cfg.maxTotalRequests <= 0 {
		return nil, errors.New("max total S3 requests must be positive")
	}
	if cfg.callTimeout <= 0 {
		cfg.callTimeout = 30 * time.Second
	}

	tr := newS3Transport(cfg.loopback, cfg.callTimeout)
	policy := &pooledObjectPolicyTransport{
		base:         tr,
		bucket:       cfg.bucket,
		region:       cfg.region,
		objectPrefix: prefix,
		loopback:     cfg.loopback,
		maxRequests:  cfg.maxTotalRequests,
	}
	client := newS3Client(cfg.region, cfg.creds, cfg.loopback, policy)

	return &pooledS3ObjectStore{
		client:       client,
		transport:    tr,
		bucket:       cfg.bucket,
		objectPrefix: prefix,
	}, nil
}

func (s *pooledS3ObjectStore) Open(ctx context.Context, digest [32]byte, expectedSize uint32) (objectStream, error) {
	if expectedSize == 0 || expectedSize > maxPooledSnapshotBytes {
		return objectStream{}, errors.New("referenced object size out of bounds")
	}
	digestHex := hex.EncodeToString(digest[:])
	key := s.objectPrefix + "/" + digestHex

	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(string(s.bucket)),
		Key:    aws.String(key),
	})
	if err != nil {
		return objectStream{}, sanitizeS3Error("open_pooled_object", err, false)
	}
	stream := objectStream{body: out.Body}
	if out.ContentLength != nil {
		if *out.ContentLength < 1 || *out.ContentLength > maxPooledSnapshotBytes {
			_ = out.Body.Close()
			return objectStream{}, errObjectOversized
		}
		if *out.ContentLength != int64(expectedSize) {
			_ = out.Body.Close()
			return objectStream{}, errors.New("referenced object size mismatch")
		}
		stream.contentLength = *out.ContentLength
		stream.hasLength = true
	}
	return stream, nil
}

func (s *pooledS3ObjectStore) Close() error {
	s.transport.CloseIdleConnections()
	return nil
}

type pooledObjectPolicyTransport struct {
	base         http.RoundTripper
	bucket       bucketName
	region       regionName
	objectPrefix string
	loopback     *loopbackEndpoint
	maxRequests  int64
	requests     atomic.Int64
}

func (rt *pooledObjectPolicyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := rt.validateRequest(req); err != nil {
		return nil, err
	}
	if rt.requests.Add(1) > rt.maxRequests {
		return nil, errRequestBudgetReached
	}
	return rt.base.RoundTrip(req)
}

func (rt *pooledObjectPolicyTransport) validateRequest(req *http.Request) error {
	if req == nil || req.URL == nil {
		return fmt.Errorf("%w: missing URL", errPolicyViolation)
	}
	if req.URL.User != nil {
		return fmt.Errorf("%w: URL userinfo forbidden", errPolicyViolation)
	}
	if req.Method != http.MethodGet {
		return fmt.Errorf("%w: pooled relay permits GET object requests only", errPolicyViolation)
	}
	if req.URL.RawQuery != "" && req.URL.RawQuery != "x-id=GetObject" {
		return fmt.Errorf("%w: unsupported GET query", errPolicyViolation)
	}
	helper := policyTransport{
		bucket:   rt.bucket,
		region:   rt.region,
		loopback: rt.loopback,
	}
	key, err := helper.extractBucketKey(req)
	if err != nil {
		return err
	}
	wantPrefix := rt.objectPrefix + "/"
	if !strings.HasPrefix(key, wantPrefix) {
		return fmt.Errorf("%w: GET key outside configured object prefix", errPolicyViolation)
	}
	if !isLowerHex(strings.TrimPrefix(key, wantPrefix), nonceHexLen) {
		return fmt.Errorf("%w: GET object key must be 64 lowercase hex sha256", errPolicyViolation)
	}
	return nil
}
