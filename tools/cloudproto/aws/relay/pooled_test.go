package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/credentials"
)

func encodeTestFrame(payload []byte) []byte {
	out := make([]byte, 4+len(payload))
	binary.BigEndian.PutUint32(out[:4], uint32(len(payload)))
	copy(out[4:], payload)
	return out
}

func encodeTestObjectRef(digest [32]byte, size uint32) []byte {
	out := make([]byte, 4+objectRefBodyBytes)
	binary.BigEndian.PutUint32(out[0:4], objectRefHeader)
	copy(out[4:8], objectRefMagic[:])
	binary.BigEndian.PutUint32(out[8:12], size)
	copy(out[12:44], digest[:])
	return out
}

func readTestFrame(r io.Reader) ([]byte, error) {
	var hdr [4]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(hdr[:])
	buf := make([]byte, n)
	if _, err := io.ReadFull(r, buf); err != nil {
		return nil, err
	}
	return buf, nil
}

func newTempUnixSocket(t *testing.T) (string, net.Listener) {
	t.Helper()
	sockDir, err := os.MkdirTemp("/tmp", "rzm-pool-*")
	if err != nil {
		t.Fatalf("create socket temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sockPath := filepath.Join(sockDir, "guest.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix socket: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return sockPath, ln
}

func TestParseCLIArgsPooledAndV1Separation(t *testing.T) {
	okCases := [][]string{
		{"--pooled", "--socket", "/tmp/g.sock"},
		{"--pooled", "--socket", "/tmp/g.sock", "--objects", "/tmp/objs"},
		{"--pooled", "--socket", "/tmp/g.sock", "--vsock-port", "5000", "--objects", "/tmp/objs"},
		{"--pooled", "--socket", "/tmp/g.sock", "--bucket", testBucket, "--region", testRegion},
		{"--pooled", "--socket", "/tmp/g.sock", "--bucket", testBucket, "--region", testRegion, "--object-prefix", "objects/run-1", "--s3-endpoint", "http://127.0.0.1:9000"},
	}
	for i, args := range okCases {
		cfg, err := parseCLIArgs(args)
		if err != nil {
			t.Fatalf("case %d (%v): expected valid args, got %v", i, args, err)
		}
		if !cfg.pooled {
			t.Fatalf("case %d: expected pooled=true", i)
		}
	}

	badCases := []struct {
		name string
		args []string
	}{
		{"missing socket", []string{"--pooled"}},
		{"vault forbidden in pooled", []string{"--pooled", "--socket", "/tmp/g.sock", "--vault", testVault}},
		{"issuer forbidden in pooled", []string{"--pooled", "--socket", "/tmp/g.sock", "--issuer", testIssuer}},
		{"guest-bin forbidden in pooled", []string{"--pooled", "--socket", "/tmp/g.sock", "--guest-bin", "/bin/true"}},
		{"objects and bucket conflict", []string{"--pooled", "--socket", "/tmp/g.sock", "--objects", "/tmp/objs", "--bucket", testBucket, "--region", testRegion}},
		{"bucket without region", []string{"--pooled", "--socket", "/tmp/g.sock", "--bucket", testBucket}},
		{"empty objects", []string{"--pooled", "--socket", "/tmp/g.sock", "--objects", ""}},
		{"zero vsock port", []string{"--pooled", "--socket", "/tmp/g.sock", "--vsock-port", "0"}},
		{"bad object prefix traversal", []string{"--pooled", "--socket", "/tmp/g.sock", "--bucket", testBucket, "--region", testRegion, "--object-prefix", "objects/../secret"}},
		{"bad object prefix slash", []string{"--pooled", "--socket", "/tmp/g.sock", "--bucket", testBucket, "--region", testRegion, "--object-prefix", "/objects"}},
		{"v1 rejects objects flag", []string{"--vault", testVault, "--issuer", testIssuer, "--bucket", testBucket, "--region", testRegion, "--objects", "/tmp/objs"}},
		{"v1 rejects vsock-port flag", []string{"--vault", testVault, "--issuer", testIssuer, "--bucket", testBucket, "--region", testRegion, "--vsock-port", "5000"}},
		{"v1 rejects object-prefix flag", []string{"--vault", testVault, "--issuer", testIssuer, "--bucket", testBucket, "--region", testRegion, "--object-prefix", "objects"}},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseCLIArgs(tc.args); err == nil {
				t.Fatalf("expected error for %s (%v)", tc.name, tc.args)
			}
		})
	}
}

func TestPooledRelayBidirectionalMultiplexAndLocalObjectSubstitution(t *testing.T) {
	sockPath, ln := newTempUnixSocket(t)
	objDir := t.TempDir()

	snapshotBytes := bytes.Repeat([]byte("RCSP\x01sealed-pooled-snapshot-payload-"), 2048)
	snapSum := sha256.Sum256(snapshotBytes)
	snapHex := hex.EncodeToString(snapSum[:])
	if err := os.WriteFile(filepath.Join(objDir, snapHex), snapshotBytes, 0o600); err != nil {
		t.Fatalf("stage snapshot: %v", err)
	}

	oneByte := []byte{0x42}
	oneSum := sha256.Sum256(oneByte)
	if err := os.WriteFile(filepath.Join(objDir, hex.EncodeToString(oneSum[:])), oneByte, 0o600); err != nil {
		t.Fatalf("stage 1-byte object: %v", err)
	}

	var guestErrCh = make(chan error, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			guestErrCh <- err
			return
		}
		defer conn.Close()

		// Read 10 frames before replying in reverse order to verify full-duplex multiplexing.
		var received [][]byte
		for i := 0; i < 10; i++ {
			frame, err := readTestFrame(conn)
			if err != nil {
				guestErrCh <- fmt.Errorf("guest read frame %d: %w", i, err)
				return
			}
			received = append(received, frame)
		}
		// Frame 0 is the substituted large raw snapshot; frame 1 is the 1-byte object.
		if !bytes.Equal(received[0], snapshotBytes) {
			guestErrCh <- fmt.Errorf("guest received modified snapshot (len=%d want=%d)", len(received[0]), len(snapshotBytes))
			return
		}
		if !bytes.Equal(received[1], oneByte) {
			guestErrCh <- fmt.Errorf("guest received modified 1-byte object: %x", received[1])
			return
		}
		for i := len(received) - 1; i >= 0; i-- {
			sum := sha256.Sum256(received[i])
			reply := fmt.Sprintf(`{"idx":%d,"len":%d,"sha":"%s"}`, i, len(received[i]), hex.EncodeToString(sum[:8]))
			if err := writeAll(conn, encodeTestFrame([]byte(reply))); err != nil {
				guestErrCh <- fmt.Errorf("guest write reply %d: %w", i, err)
				return
			}
		}
		// Expect clean EOF once upstream closes stdin.
		var trailing [1]byte
		if n, err := conn.Read(trailing[:]); n != 0 || err != io.EOF {
			guestErrCh <- fmt.Errorf("expected guest EOF after upstream close, got n=%d err=%v", n, err)
			return
		}
		guestErrCh <- nil
	}()

	stdinR, stdinW := io.Pipe()
	stdoutR, stdoutW := io.Pipe()
	var logBuf bytes.Buffer

	relayErrCh := make(chan error, 1)
	go func() {
		defer stdoutW.Close()
		relayErrCh <- runCLIWithIO(t.Context(), []string{
			"--pooled",
			"--socket", sockPath,
			"--objects", objDir,
			"--idle-timeout", "5s",
		}, stdinR, stdoutW, &logBuf)
	}()

	// Write opaque ref frames and 8 concurrent control frames before reading any reply.
	writeErrCh := make(chan error, 1)
	go func() {
		defer stdinW.Close()
		if err := writeAll(stdinW, encodeTestObjectRef(snapSum, uint32(len(snapshotBytes)))); err != nil {
			writeErrCh <- err
			return
		}
		if err := writeAll(stdinW, encodeTestObjectRef(oneSum, 1)); err != nil {
			writeErrCh <- err
			return
		}
		for i := 2; i < 10; i++ {
			payload := fmt.Sprintf(`{"op":"query","req":%d,"canary":"SENSITIVE_CTRL_CANARY"}`, i)
			if err := writeAll(stdinW, encodeTestFrame([]byte(payload))); err != nil {
				writeErrCh <- err
				return
			}
		}
		writeErrCh <- nil
	}()

	for i := 9; i >= 0; i-- {
		reply, err := readTestFrame(stdoutR)
		if err != nil {
			t.Fatalf("read reply %d: %v", i, err)
		}
		wantPrefix := fmt.Sprintf(`{"idx":%d,`, i)
		if !strings.HasPrefix(string(reply), wantPrefix) {
			t.Fatalf("reply %d mismatch: got %s", i, string(reply))
		}
	}
	if _, err := readTestFrame(stdoutR); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF on stdout after guest closed, got %v", err)
	}
	if err := <-writeErrCh; err != nil {
		t.Fatalf("stdin writer error: %v", err)
	}
	if err := <-guestErrCh; err != nil {
		t.Fatalf("mock guest error: %v", err)
	}
	if err := <-relayErrCh; err != nil {
		t.Fatalf("pooled relay returned error: %v", err)
	}
	if strings.Contains(logBuf.String(), "SENSITIVE_CTRL_CANARY") || strings.Contains(logBuf.String(), "sealed-pooled-snapshot") {
		t.Fatalf("relay stderr leaked payload bytes: %s", logBuf.String())
	}
}

func TestPooledRelayFirecrackerConnectHandshake(t *testing.T) {
	sockPath, ln := newTempUnixSocket(t)
	var seenConnect atomic.Value

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var line bytes.Buffer
		var b [1]byte
		for {
			n, err := conn.Read(b[:])
			if err != nil || n == 0 {
				return
			}
			line.WriteByte(b[0])
			if b[0] == '\n' {
				break
			}
		}
		seenConnect.Store(line.String())
		// Send OK line AND an immediate guest greeting frame in a single write to test zero over-read.
		combined := append([]byte("OK 1073741824\n"), encodeTestFrame([]byte(`{"hello":"from-guest"}`))...)
		if err := writeAll(conn, combined); err != nil {
			return
		}
		req, err := readTestFrame(conn)
		if err != nil {
			return
		}
		_ = writeAll(conn, encodeTestFrame(append([]byte("ack:"), req...)))
	}()

	stdinR, stdinW := io.Pipe()
	stdoutR, stdoutW := io.Pipe()

	relayErrCh := make(chan error, 1)
	go func() {
		defer stdoutW.Close()
		relayErrCh <- runCLIWithIO(t.Context(), []string{
			"--pooled",
			"--socket", sockPath,
			"--vsock-port", "5000",
			"--idle-timeout", "5s",
		}, stdinR, stdoutW, io.Discard)
	}()

	greeting, err := readTestFrame(stdoutR)
	if err != nil || string(greeting) != `{"hello":"from-guest"}` {
		t.Fatalf("unexpected greeting frame: %q err=%v", greeting, err)
	}
	if err := writeAll(stdinW, encodeTestFrame([]byte(`{"assign":1}`))); err != nil {
		t.Fatalf("write assign frame: %v", err)
	}
	ack, err := readTestFrame(stdoutR)
	if err != nil || string(ack) != `ack:{"assign":1}` {
		t.Fatalf("unexpected ack frame: %q err=%v", ack, err)
	}
	_ = stdinW.Close()
	if err := <-relayErrCh; err != nil {
		t.Fatalf("firecracker pooled relay failed: %v", err)
	}
	if got := seenConnect.Load(); got != "CONNECT 5000\n" {
		t.Fatalf("expected CONNECT 5000 handshake, got %v", got)
	}

	// Verify malformed/rejected Firecracker CONNECT replies fail closed.
	badReplies := []string{
		"ERR denied\n",
		"OK \n",
		"OK notaport\n",
		strings.Repeat("O", 200) + "\n",
		"",
	}
	for i, reply := range badReplies {
		t.Run(fmt.Sprintf("bad_connect_%d", i), func(t *testing.T) {
			badSock, badLn := newTempUnixSocket(t)
			go func() {
				conn, err := badLn.Accept()
				if err != nil {
					return
				}
				defer conn.Close()
				buf := make([]byte, 64)
				_, _ = conn.Read(buf)
				if reply != "" {
					_, _ = conn.Write([]byte(reply))
				}
			}()
			dialCtx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			if c, err := dialPooledGuest(dialCtx, badSock, 5000); err == nil {
				_ = c.Close()
				t.Fatalf("expected CONNECT failure for reply %q", reply)
			}
		})
	}
}

func TestPooledLocalObjectStorePathRestrictionAndTamperFailClosed(t *testing.T) {
	// 1. Symlink as objects directory is rejected.
	realDir := t.TempDir()
	linkParent := t.TempDir()
	symDir := filepath.Join(linkParent, "sym-objs")
	if err := os.Symlink(realDir, symDir); err != nil {
		t.Fatalf("create symlink dir: %v", err)
	}
	if _, err := newLocalObjectStore(symDir); err == nil {
		t.Fatal("expected symlink objects directory to be rejected")
	}

	// 2. Symlink object inside objects directory pointing outside is rejected by os.OpenRoot.
	outsideFile := filepath.Join(t.TempDir(), "secret.bin")
	secretData := []byte("outside-secret-data")
	if err := os.WriteFile(outsideFile, secretData, 0o600); err != nil {
		t.Fatalf("write outside file: %v", err)
	}
	secretSum := sha256.Sum256(secretData)
	secretHex := hex.EncodeToString(secretSum[:])
	if err := os.Symlink(outsideFile, filepath.Join(realDir, secretHex)); err != nil {
		t.Fatalf("create symlink object: %v", err)
	}
	// 3. Directory named like a sha256 digest is rejected as non-regular file.
	dirDigest := sha256.Sum256([]byte("dir-case"))
	if err := os.Mkdir(filepath.Join(realDir, hex.EncodeToString(dirDigest[:])), 0o700); err != nil {
		t.Fatalf("create dir named like digest: %v", err)
	}

	store, err := newLocalObjectStore(realDir)
	if err != nil {
		t.Fatalf("newLocalObjectStore: %v", err)
	}
	defer store.Close()

	if _, err := store.Open(t.Context(), secretSum, uint32(len(secretData))); err == nil {
		t.Fatal("expected symlink object escape to be rejected")
	}
	if _, err := store.Open(t.Context(), dirDigest, 10); err == nil {
		t.Fatal("expected directory object to be rejected")
	}
	missingSum := sha256.Sum256([]byte("missing"))
	if _, err := store.Open(t.Context(), missingSum, 7); err == nil {
		t.Fatal("expected missing object to be rejected")
	}

	// 4. Tampered bytes on disk (same size, wrong digest): guest NEVER sees complete frame.
	goodPayload := []byte("genuine-sealed-snapshot-bytes-123456")
	badPayload := []byte("forged!-sealed-snapshot-bytes-123456")
	goodSum := sha256.Sum256(goodPayload)
	if err := os.WriteFile(filepath.Join(realDir, hex.EncodeToString(goodSum[:])), badPayload, 0o600); err != nil {
		t.Fatalf("write tampered object: %v", err)
	}

	sockPath, ln := newTempUnixSocket(t)
	var guestGotCompleteFrame atomic.Bool
	guestDone := make(chan struct{})
	go func() {
		defer close(guestDone)
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		if _, err := readTestFrame(conn); err == nil {
			guestGotCompleteFrame.Store(true)
		}
	}()

	stdinR, stdinW := io.Pipe()
	stdoutR, stdoutW := io.Pipe()
	t.Cleanup(func() {
		_ = stdinW.Close()
		_ = stdoutR.Close()
	})

	relayErrCh := make(chan error, 1)
	go func() {
		defer stdoutW.Close()
		relayErrCh <- runCLIWithIO(t.Context(), []string{
			"--pooled",
			"--socket", sockPath,
			"--objects", realDir,
			"--idle-timeout", "5s",
		}, stdinR, stdoutW, io.Discard)
	}()

	go func() {
		_ = writeAll(stdinW, encodeTestObjectRef(goodSum, uint32(len(goodPayload))))
		_ = stdinW.Close()
	}()

	err = <-relayErrCh
	<-guestDone
	if err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatalf("expected sha256 mismatch failure, got %v", err)
	}
	if guestGotCompleteFrame.Load() {
		t.Fatal("corrupted object delivered a complete frame to guest")
	}
}

func TestPooledRelayS3RegionalStoreAndPolicyTransport(t *testing.T) {
	// Test AWS regional policy transport for us-east-1 and us-west-2 (GET-only under configured prefix).
	okTransport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("ok")),
			Request:    req,
		}, nil
	})
	d := strings.Repeat("a", 64)
	for _, region := range []regionName{"us-east-1", "us-west-2"} {
		pt := &pooledObjectPolicyTransport{
			base:         okTransport,
			bucket:       testBucket,
			region:       region,
			objectPrefix: "objects/run-1",
			maxRequests:  10,
		}
		vHost := fmt.Sprintf("https://%s.s3.%s.amazonaws.com", testBucket, region)

		req, _ := http.NewRequest(http.MethodGet, vHost+"/objects/run-1/"+d+"?x-id=GetObject", nil)
		resp, err := pt.RoundTrip(req)
		if err != nil {
			t.Fatalf("region %s expected allowed GET, got %v", region, err)
		}
		_ = resp.Body.Close()

		blocked := []struct {
			method string
			url    string
		}{
			{http.MethodPut, vHost + "/objects/run-1/" + d},
			{http.MethodDelete, vHost + "/objects/run-1/" + d},
			{http.MethodGet, vHost + "/?list-type=2"},
			{http.MethodGet, vHost + "/objects/other/" + d},
			{http.MethodGet, vHost + "/objects/run-1/not-a-sha256"},
			{http.MethodGet, vHost + "/objects/run-1/../other/" + d},
			{http.MethodGet, vHost + "/mail/vault-a/in/boot"},
			{http.MethodGet, "http://" + testBucket + ".s3." + string(region) + ".amazonaws.com/objects/run-1/" + d},
			{http.MethodGet, "https://other-bucket.s3." + string(region) + ".amazonaws.com/objects/run-1/" + d},
		}
		for _, tc := range blocked {
			r, _ := http.NewRequest(tc.method, tc.url, nil)
			if _, err := pt.RoundTrip(r); !errors.Is(err, errPolicyViolation) {
				t.Fatalf("region %s expected policy violation for %s %s, got %v", region, tc.method, tc.url, err)
			}
		}
	}

	// End-to-end pooled relay using local loopback mock S3 regional store.
	snapBytes := bytes.Repeat([]byte("RCSP\x01regional-s3-object-"), 1024)
	snapSum := sha256.Sum256(snapBytes)
	snapHex := hex.EncodeToString(snapSum[:])

	var mu sync.Mutex
	objects := map[string][]byte{
		"objects/pool-a/" + snapHex: snapBytes,
	}
	var forbidden atomic.Int64
	lnTCP, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen loopback s3: %v", err)
	}
	srv := &httptest.Server{
		Listener: lnTCP,
		Config: &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				forbidden.Add(1)
				writeS3XMLError(w, http.StatusForbidden, "AccessDenied")
				return
			}
			trimmed := strings.TrimPrefix(r.URL.Path, "/")
			bucket, key, ok := strings.Cut(trimmed, "/")
			if !ok || bucket != testBucket {
				forbidden.Add(1)
				writeS3XMLError(w, http.StatusForbidden, "AccessDenied")
				return
			}
			mu.Lock()
			data, exists := objects[key]
			mu.Unlock()
			if !exists {
				writeS3XMLError(w, http.StatusNotFound, "NoSuchKey")
				return
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		})},
	}
	srv.Start()
	defer srv.Close()

	t.Setenv("AWS_ACCESS_KEY_ID", "MOCKKEY")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "MOCKSECRET")

	sockPath, sockLn := newTempUnixSocket(t)
	guestErrCh := make(chan error, 1)
	go func() {
		conn, err := sockLn.Accept()
		if err != nil {
			guestErrCh <- err
			return
		}
		defer conn.Close()
		got, err := readTestFrame(conn)
		if err != nil {
			guestErrCh <- err
			return
		}
		if !bytes.Equal(got, snapBytes) {
			guestErrCh <- errors.New("s3 snapshot mismatch")
			return
		}
		_ = writeAll(conn, encodeTestFrame([]byte(`{"s3_ok":true}`)))
		guestErrCh <- nil
	}()

	stdinR, stdinW := io.Pipe()
	stdoutR, stdoutW := io.Pipe()
	relayErrCh := make(chan error, 1)
	go func() {
		defer stdoutW.Close()
		relayErrCh <- runCLIWithIO(t.Context(), []string{
			"--pooled",
			"--socket", sockPath,
			"--bucket", testBucket,
			"--region", testRegion,
			"--object-prefix", "objects/pool-a",
			"--s3-endpoint", srv.URL,
			"--idle-timeout", "5s",
		}, stdinR, stdoutW, io.Discard)
	}()

	go func() {
		_ = writeAll(stdinW, encodeTestObjectRef(snapSum, uint32(len(snapBytes))))
		_ = stdinW.Close()
	}()

	reply, err := readTestFrame(stdoutR)
	if err != nil || string(reply) != `{"s3_ok":true}` {
		t.Fatalf("unexpected reply from s3 pooled relay: %q err=%v", reply, err)
	}
	if err := <-guestErrCh; err != nil {
		t.Fatalf("guest error: %v", err)
	}
	if err := <-relayErrCh; err != nil {
		t.Fatalf("relay error: %v", err)
	}
	if forbidden.Load() != 0 {
		t.Fatalf("unexpected forbidden S3 attempts: %d", forbidden.Load())
	}

	// Verify S3 store rejects redirects and wrong content length.
	ep, _ := parseLoopbackEndpoint(srv.URL)
	s3Store, err := newPooledS3ObjectStore(pooledS3StoreConfig{
		bucket:           testBucket,
		region:           testRegion,
		objectPrefix:     "objects/pool-a",
		creds:            credentials.NewStaticCredentialsProvider("MOCKKEY", "MOCKSECRET", ""),
		loopback:         &ep,
		maxTotalRequests: 10,
		callTimeout:      5 * time.Second,
	})
	if err != nil {
		t.Fatalf("newPooledS3ObjectStore: %v", err)
	}
	defer s3Store.Close()
	if _, err := s3Store.Open(t.Context(), snapSum, uint32(len(snapBytes)+1)); err == nil {
		t.Fatal("expected size mismatch error from S3 ContentLength check")
	}
}

func TestPooledRelayMalformedFramesBoundsAndIdleTimeout(t *testing.T) {
	badUpstream := []struct {
		name  string
		bytes []byte
		store pooledObjectStore
	}{
		{"zero_length", []byte{0, 0, 0, 0}, nil},
		{"oversized_frame", func() []byte {
			var b [4]byte
			binary.BigEndian.PutUint32(b[:], maxPooledSnapshotBytes+1)
			return b[:]
		}(), nil},
		{"ref_without_store", encodeTestObjectRef(sha256.Sum256([]byte("x")), 1), nil},
		{"bad_ref_magic", func() []byte {
			b := encodeTestObjectRef(sha256.Sum256([]byte("x")), 1)
			b[4] = 'X'
			return b
		}(), &localObjectStore{}},
		{"bad_ref_size_zero", func() []byte {
			b := encodeTestObjectRef(sha256.Sum256([]byte("x")), 1)
			binary.BigEndian.PutUint32(b[8:12], 0)
			return b
		}(), &localObjectStore{}},
		{"truncated_header", []byte{0, 0, 1}, nil},
		{"truncated_payload", []byte{0, 0, 0, 10, 'a', 'b'}, nil},
	}
	for _, tc := range badUpstream {
		t.Run("upstream_"+tc.name, func(t *testing.T) {
			clientConn, guestConn := net.Pipe()
			defer guestConn.Close()
			go func() {
				_, _ = io.Copy(io.Discard, guestConn)
			}()
			err := runPooledRelay(t.Context(), pooledRelayConfig{
				idleTimeout: 2 * time.Second,
				maxLifetime: 5 * time.Second,
			}, bytes.NewReader(tc.bytes), io.Discard, clientConn, tc.store)
			if err == nil {
				t.Fatalf("case %s: expected error, got nil", tc.name)
			}
		})
	}

	badGuest := []struct {
		name  string
		bytes []byte
	}{
		{"zero_length", []byte{0, 0, 0, 0}},
		{"oversized_control", func() []byte {
			var b [4]byte
			binary.BigEndian.PutUint32(b[:], maxPooledControlBytes+1)
			return b[:]
		}()},
		{"reserved_ref_header_from_guest", encodeTestObjectRef(sha256.Sum256([]byte("x")), 1)},
		{"truncated_header", []byte{0, 0}},
		{"truncated_payload", []byte{0, 0, 0, 8, '1', '2'}},
	}
	for _, tc := range badGuest {
		t.Run("guest_"+tc.name, func(t *testing.T) {
			clientConn, guestConn := net.Pipe()
			stdinR, stdinW := io.Pipe()
			t.Cleanup(func() { _ = stdinW.Close() })
			go func() {
				_, _ = guestConn.Write(tc.bytes)
				_ = guestConn.Close()
			}()
			err := runPooledRelay(t.Context(), pooledRelayConfig{
				idleTimeout: 2 * time.Second,
				maxLifetime: 5 * time.Second,
			}, stdinR, io.Discard, clientConn, nil)
			if err == nil {
				t.Fatalf("case %s: expected error from malformed guest stream, got nil", tc.name)
			}
		})
	}

	t.Run("idle_timeout", func(t *testing.T) {
		clientConn, guestConn := net.Pipe()
		defer guestConn.Close()
		stdinR, stdinW := io.Pipe()
		t.Cleanup(func() { _ = stdinW.Close() })
		err := runPooledRelay(t.Context(), pooledRelayConfig{
			idleTimeout: 60 * time.Millisecond,
			maxLifetime: 5 * time.Second,
		}, stdinR, io.Discard, clientConn, nil)
		if !errors.Is(err, errIdleExpired) {
			t.Fatalf("expected errIdleExpired, got %v", err)
		}
	})
}

func TestStreamVerifiedRawFrameMemoryBoundedForLargeSnapshot(t *testing.T) {
	const objectSize = 55 << 20
	pattern := make([]byte, 4096)
	for i := range pattern {
		pattern[i] = byte((i*29 + 13) & 0xff)
	}
	hasher := sha256.New()
	for written := 0; written < objectSize; written += len(pattern) {
		n := min(len(pattern), objectSize-written)
		hasher.Write(pattern[:n])
	}
	var digest [32]byte
	copy(digest[:], hasher.Sum(nil))

	streamReader := &repeatingReader{pattern: pattern, remaining: objectSize}
	var streamedBytes int64
	sink := countWriter{n: &streamedBytes}

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)

	err := streamVerifiedRawFrame(sink, streamReader, digest, objectSize, make([]byte, streamBufBytes), nil)
	if err != nil {
		t.Fatalf("streamVerifiedRawFrame 55 MiB failed: %v", err)
	}
	if streamedBytes != 4+objectSize {
		t.Fatalf("streamed byte count mismatch: got %d want %d", streamedBytes, 4+objectSize)
	}

	runtime.GC()
	runtime.ReadMemStats(&after)
	allocDelta := after.TotalAlloc - before.TotalAlloc
	if allocDelta > 4<<20 {
		t.Fatalf("streaming allocated %d bytes for %d-byte object (expected < 4 MiB)", allocDelta, objectSize)
	}
}
