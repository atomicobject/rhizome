package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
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
	idleTimeout      time.Duration
	maxLifetime      time.Duration
	maxFrames        uint64
	maxInFrameBytes  uint32
	maxOutFrameBytes uint32
	logf             func(string, ...any)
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
	if c.maxInFrameBytes == 0 {
		c.maxInFrameBytes = maxPooledSnapshotBytes
	}
	if c.maxOutFrameBytes == 0 {
		c.maxOutFrameBytes = maxPooledControlBytes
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
	if !isLowerHex(name, nonceHexLen) {
		return objectStream{}, errors.New("invalid object digest")
	}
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
	if s == nil || s.root == nil {
		return nil
	}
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
	policy       *pooledObjectPolicyTransport
	bucket       bucketName
	objectPrefix string
	callTimeout  time.Duration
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
		ResponseHeaderTimeout: cfg.callTimeout,
		ExpectContinueTimeout: 1 * time.Second,
	}
	if cfg.loopback != nil {
		pinnedHostPort := cfg.loopback.hostPort
		tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			if (network != "tcp" && network != "tcp4" && network != "tcp6") || addr != pinnedHostPort {
				return nil, fmt.Errorf("%w: dial target mismatch", errPolicyViolation)
			}
			return dialer.DialContext(ctx, network, pinnedHostPort)
		}
	} else {
		tr.DialContext = dialer.DialContext
	}

	policy := &pooledObjectPolicyTransport{
		base:         tr,
		bucket:       cfg.bucket,
		region:       cfg.region,
		objectPrefix: prefix,
		loopback:     cfg.loopback,
		maxRequests:  cfg.maxTotalRequests,
	}
	httpClient := &http.Client{
		Transport: policy,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return fmt.Errorf("%w: HTTP redirects are disabled", errPolicyViolation)
		},
	}

	awsCfg := aws.Config{
		Region:      string(cfg.region),
		Credentials: cfg.creds,
		HTTPClient:  httpClient,
		Retryer: func() aws.Retryer {
			return aws.NopRetryer{}
		},
	}
	client := s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		o.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
		o.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
		if cfg.loopback != nil {
			o.BaseEndpoint = aws.String(cfg.loopback.raw)
			o.UsePathStyle = true
		}
	})

	return &pooledS3ObjectStore{
		client:       client,
		transport:    tr,
		policy:       policy,
		bucket:       cfg.bucket,
		objectPrefix: prefix,
		callTimeout:  cfg.callTimeout,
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
	if s != nil && s.transport != nil {
		s.transport.CloseIdleConnections()
	}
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

func dialPooledGuest(ctx context.Context, socketPath string, vsockPort uint32) (net.Conn, error) {
	if socketPath == "" || strings.ContainsRune(socketPath, '\x00') {
		return nil, errors.New("socket path is required")
	}

	var dialer net.Dialer
	backoff := 20 * time.Millisecond
	var conn net.Conn
	for {
		c, err := dialer.DialContext(ctx, "unix", socketPath)
		if err == nil {
			conn = c
			break
		}
		if ctx.Err() != nil {
			return nil, fmt.Errorf("connect unix socket failed: %w", ctx.Err())
		}
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, fmt.Errorf("connect unix socket failed: %w", ctx.Err())
		case <-timer.C:
		}
		if backoff < 250*time.Millisecond {
			backoff *= 2
			if backoff > 250*time.Millisecond {
				backoff = 250 * time.Millisecond
			}
		}
	}

	if vsockPort == 0 {
		return conn, nil
	}

	if err := performFirecrackerConnect(ctx, conn, vsockPort); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func performFirecrackerConnect(ctx context.Context, conn net.Conn, port uint32) error {
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	defer func() { _ = conn.SetDeadline(time.Time{}) }()

	var active atomic.Bool
	active.Store(true)
	done := make(chan struct{})
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		select {
		case <-ctx.Done():
			if active.Swap(false) {
				_ = conn.SetDeadline(time.Now())
			}
		case <-done:
		}
	}()
	defer func() {
		active.Store(false)
		close(done)
		<-watchDone
	}()

	cmd := fmt.Sprintf("CONNECT %d\n", port)
	if err := writeAll(conn, []byte(cmd)); err != nil {
		return errors.New("firecracker vsock CONNECT write failed")
	}

	// Read byte-by-byte so we never over-read past '\n' into guest frames.
	var line [maxVsockHandshakeBytes]byte
	var one [1]byte
	n := 0
	for n < len(line) {
		readN, err := conn.Read(one[:])
		if readN == 1 {
			line[n] = one[0]
			n++
			if one[0] == '\n' {
				break
			}
		}
		if err != nil {
			return errors.New("firecracker vsock CONNECT response incomplete")
		}
	}
	if n == 0 || line[n-1] != '\n' {
		return errors.New("firecracker vsock CONNECT response exceeded bound")
	}

	reply := string(line[:n-1])
	if !strings.HasPrefix(reply, "OK ") {
		return errors.New("firecracker vsock CONNECT rejected")
	}
	hostPortStr := strings.TrimPrefix(reply, "OK ")
	if len(hostPortStr) == 0 || len(hostPortStr) > 10 {
		return errors.New("firecracker vsock CONNECT malformed OK reply")
	}
	if _, err := strconv.ParseUint(hostPortStr, 10, 32); err != nil {
		return errors.New("firecracker vsock CONNECT malformed OK port")
	}
	return nil
}

func writeAll(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

func readFrameHeader(r io.Reader) (uint32, error) {
	var hdr [4]byte
	n, err := io.ReadFull(r, hdr[:])
	if err != nil {
		if errors.Is(err, io.EOF) && n == 0 {
			return 0, errCleanEOF
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return 0, errors.New("truncated frame header")
		}
		return 0, err
	}
	return binary.BigEndian.Uint32(hdr[:]), nil
}

func readObjectRefBody(r io.Reader) (uint32, [32]byte, error) {
	var body [objectRefBodyBytes]byte
	if _, err := io.ReadFull(r, body[:]); err != nil {
		return 0, [32]byte{}, errors.New("truncated object reference payload")
	}
	if [4]byte(body[0:4]) != objectRefMagic {
		return 0, [32]byte{}, errors.New("invalid object reference magic or version")
	}
	size := binary.BigEndian.Uint32(body[4:8])
	if size == 0 || size > maxPooledSnapshotBytes {
		return 0, [32]byte{}, errors.New("object reference size out of bounds")
	}
	var digest [32]byte
	copy(digest[:], body[8:40])
	return size, digest, nil
}

// streamVerifiedRawFrame transmits [u32-BE expectedSize][raw object bytes] to w
// using O(len(buf)) memory while holding back the final byte until exact byte
// count and SHA-256 digest match. On any mismatch or stream error, the final
// byte is never sent so the guest cannot observe a complete corrupted frame.
func streamVerifiedRawFrame(
	w io.Writer,
	src io.Reader,
	expectedDigest [32]byte,
	expectedSize uint32,
	buf []byte,
	touch func(),
) error {
	if expectedSize == 0 || expectedSize > maxPooledSnapshotBytes {
		return errors.New("referenced object size out of bounds")
	}
	if len(buf) == 0 {
		buf = make([]byte, streamBufBytes)
	}

	hasher := sha256.New()
	limited := io.LimitReader(src, int64(expectedSize)+1)

	var (
		total         int64
		heldByte      byte
		hasHeld       bool
		headerWritten bool
		hdr           [4]byte
	)
	binary.BigEndian.PutUint32(hdr[:], expectedSize)

	for {
		n, readErr := limited.Read(buf)
		if n > 0 {
			if touch != nil {
				touch()
			}
			nextTotal := total + int64(n)
			if nextTotal > int64(expectedSize) {
				return errors.New("referenced object exceeds declared size")
			}
			chunk := buf[:n]
			_, _ = hasher.Write(chunk)

			var toWrite []byte
			if nextTotal == int64(expectedSize) {
				toWrite = chunk[:n-1]
				heldByte = chunk[n-1]
				hasHeld = true
			} else {
				toWrite = chunk
			}

			if len(toWrite) > 0 {
				if !headerWritten {
					if err := writeAll(w, hdr[:]); err != nil {
						return errors.New("write frame header to guest failed")
					}
					headerWritten = true
				}
				if err := writeAll(w, toWrite); err != nil {
					return errors.New("write object bytes to guest failed")
				}
			}
			total = nextTotal
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return errors.New("read referenced object stream failed")
		}
	}

	if total != int64(expectedSize) || !hasHeld {
		return errors.New("referenced object shorter than declared size")
	}
	actualDigest := hasher.Sum(nil)
	if subtle.ConstantTimeCompare(actualDigest, expectedDigest[:]) != 1 {
		return errors.New("referenced object sha256 mismatch")
	}

	if !headerWritten {
		if err := writeAll(w, hdr[:]); err != nil {
			return errors.New("write frame header to guest failed")
		}
	}
	if err := writeAll(w, []byte{heldByte}); err != nil {
		return errors.New("write final verified object byte to guest failed")
	}
	return nil
}

func streamBoundedFrame(
	dst io.Writer,
	src io.Reader,
	length uint32,
	buf []byte,
	touch func(),
) error {
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], length)
	if err := writeAll(dst, hdr[:]); err != nil {
		return err
	}
	remaining := int64(length)
	for remaining > 0 {
		chunkSize := int64(len(buf))
		if remaining < chunkSize {
			chunkSize = remaining
		}
		n, err := src.Read(buf[:chunkSize])
		if n > 0 {
			if touch != nil {
				touch()
			}
			if werr := writeAll(dst, buf[:n]); werr != nil {
				return werr
			}
			remaining -= int64(n)
		}
		if err != nil {
			if errors.Is(err, io.EOF) && remaining == 0 {
				return nil
			}
			if errors.Is(err, io.EOF) {
				return errors.New("truncated frame payload")
			}
			return err
		}
	}
	return nil
}

type closeWriter interface {
	CloseWrite() error
}

func closeWriteConn(conn net.Conn) {
	if cw, ok := conn.(closeWriter); ok {
		_ = cw.CloseWrite()
	}
}

func runPooledRelay(
	ctx context.Context,
	cfg pooledRelayConfig,
	stdin io.Reader,
	stdout io.Writer,
	conn net.Conn,
	store pooledObjectStore,
) error {
	cfg = cfg.withDefaults()

	lifeCtx, cancelLife := context.WithTimeout(ctx, cfg.maxLifetime)
	defer cancelLife()
	runCtx, cancelRun := context.WithCancelCause(lifeCtx)
	defer cancelRun(nil)

	var lastActivity atomic.Int64
	lastActivity.Store(time.Now().UnixNano())
	touch := func() {
		lastActivity.Store(time.Now().UnixNano())
	}

	var closeConnOnce sync.Once
	closeConn := func() {
		closeConnOnce.Do(func() {
			_ = conn.Close()
		})
	}
	defer closeConn()

	watchStop := make(chan struct{})
	defer close(watchStop)

	// Close guest socket immediately on cancellation or timeout.
	go func() {
		select {
		case <-runCtx.Done():
			closeConn()
		case <-watchStop:
		}
	}()

	// Idle watchdog across both directions without busy polling.
	if cfg.idleTimeout > 0 {
		go func() {
			for {
				last := time.Unix(0, lastActivity.Load())
				wait := cfg.idleTimeout - time.Since(last)
				if wait <= 0 {
					cancelRun(errIdleExpired)
					return
				}
				timer := time.NewTimer(wait)
				select {
				case <-runCtx.Done():
					timer.Stop()
					return
				case <-watchStop:
					timer.Stop()
					return
				case <-timer.C:
				}
			}
		}()
	}

	var (
		upFrames   atomic.Uint64
		downFrames atomic.Uint64
		objCount   atomic.Uint64
		downClean  atomic.Bool
		upErrCh    = make(chan error, 1)
		downErrCh  = make(chan error, 1)
	)

	// Upstream (stdin) -> Guest pump.
	go func() {
		inReader := bufio.NewReaderSize(stdin, streamBufBytes)
		guestWriter := bufio.NewWriterSize(conn, streamBufBytes)
		buf := make([]byte, streamBufBytes)

		for {
			hdr, err := readFrameHeader(inReader)
			if err != nil {
				if errors.Is(err, errCleanEOF) {
					closeWriteConn(conn)
					upErrCh <- nil
					return
				}
				if downClean.Load() || runCtx.Err() != nil {
					upErrCh <- nil
					return
				}
				cancelRun(err)
				upErrCh <- err
				return
			}

			nFrames := upFrames.Add(1)
			if nFrames > cfg.maxFrames {
				err := errors.New("upstream frame limit exceeded")
				cancelRun(err)
				upErrCh <- err
				return
			}
			touch()

			if hdr == objectRefHeader {
				if store == nil {
					err := errors.New("object reference received without configured object store")
					cancelRun(err)
					upErrCh <- err
					return
				}
				size, digest, err := readObjectRefBody(inReader)
				if err != nil {
					cancelRun(err)
					upErrCh <- err
					return
				}
				if size > cfg.maxInFrameBytes {
					err := errors.New("object reference size exceeds configured frame limit")
					cancelRun(err)
					upErrCh <- err
					return
				}
				objStream, err := store.Open(runCtx, digest, size)
				if err != nil {
					cancelRun(err)
					upErrCh <- err
					return
				}
				streamErr := streamVerifiedRawFrame(guestWriter, objStream.body, digest, size, buf, touch)
				_ = objStream.body.Close()
				if streamErr != nil {
					cancelRun(streamErr)
					upErrCh <- streamErr
					return
				}
				if err := guestWriter.Flush(); err != nil {
					if downClean.Load() || runCtx.Err() != nil {
						upErrCh <- nil
						return
					}
					err = errors.New("flush resolved object frame to guest failed")
					cancelRun(err)
					upErrCh <- err
					return
				}
				objCount.Add(1)
				continue
			}

			if hdr == 0 || hdr > cfg.maxInFrameBytes {
				err := errors.New("upstream frame length out of bounds")
				cancelRun(err)
				upErrCh <- err
				return
			}

			if err := streamBoundedFrame(guestWriter, inReader, hdr, buf, touch); err != nil {
				if downClean.Load() || runCtx.Err() != nil {
					upErrCh <- nil
					return
				}
				cancelRun(err)
				upErrCh <- err
				return
			}
			if err := guestWriter.Flush(); err != nil {
				if downClean.Load() || runCtx.Err() != nil {
					upErrCh <- nil
					return
				}
				err = errors.New("flush upstream frame to guest failed")
				cancelRun(err)
				upErrCh <- err
				return
			}
		}
	}()

	// Guest -> Upstream (stdout) pump.
	go func() {
		guestReader := bufio.NewReaderSize(conn, streamBufBytes)
		outWriter := bufio.NewWriterSize(stdout, streamBufBytes)
		buf := make([]byte, streamBufBytes)

		for {
			hdr, err := readFrameHeader(guestReader)
			if err != nil {
				if errors.Is(err, errCleanEOF) {
					downClean.Store(true)
					cancelRun(nil)
					downErrCh <- nil
					return
				}
				if runCtx.Err() != nil {
					downErrCh <- nil
					return
				}
				err = fmt.Errorf("guest stream read failed: %w", err)
				cancelRun(err)
				downErrCh <- err
				return
			}

			nFrames := downFrames.Add(1)
			if nFrames > cfg.maxFrames {
				err := errors.New("guest frame limit exceeded")
				cancelRun(err)
				downErrCh <- err
				return
			}
			if hdr == 0 || hdr > cfg.maxOutFrameBytes {
				err := errors.New("guest frame length out of bounds")
				cancelRun(err)
				downErrCh <- err
				return
			}
			touch()

			if err := streamBoundedFrame(outWriter, guestReader, hdr, buf, touch); err != nil {
				cancelRun(err)
				downErrCh <- err
				return
			}
			if err := outWriter.Flush(); err != nil {
				err = errors.New("flush guest frame to stdout failed")
				cancelRun(err)
				downErrCh <- err
				return
			}
		}
	}()

	// Guest stream exit terminates the pooled session (no reconnect).
	downErr := <-downErrCh
	closeConn()

	var upErr error
	select {
	case upErr = <-upErrCh:
	default:
	}

	if ctx.Err() != nil {
		cfg.logf("stopped mode=pooled reason=canceled up=%d down=%d objects=%d", upFrames.Load(), downFrames.Load(), objCount.Load())
		return nil
	}
	if cause := context.Cause(runCtx); cause != nil && !errors.Is(cause, context.Canceled) {
		cfg.logf("stopped mode=pooled reason=error up=%d down=%d objects=%d", upFrames.Load(), downFrames.Load(), objCount.Load())
		return cause
	}
	if downErr != nil {
		return downErr
	}
	if upErr != nil {
		return upErr
	}
	cfg.logf("stopped mode=pooled reason=eof up=%d down=%d objects=%d", upFrames.Load(), downFrames.Load(), objCount.Load())
	return nil
}
