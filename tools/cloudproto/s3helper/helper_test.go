package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var testHexKey = strings.Repeat("ab", 32)

func generateTestCAAndCert(t *testing.T, ip net.IP) (caPEM []byte, serverCert tls.Certificate) {
	t.Helper()

	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate CA key: %v", err)
	}
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test-emulator-ca"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create CA cert: %v", err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatalf("parse CA cert: %v", err)
	}

	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate leaf key: %v", err)
	}
	leafTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: ip.String()},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{ip},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("create leaf cert: %v", err)
	}

	caPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	leafPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER})
	keyDER, err := x509.MarshalECPrivateKey(leafKey)
	if err != nil {
		t.Fatalf("marshal leaf key: %v", err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	serverCert, err = tls.X509KeyPair(leafPEM, keyPEM)
	if err != nil {
		t.Fatalf("load server cert: %v", err)
	}
	return caPEM, serverCert
}

func startLoopbackTLSServer(t *testing.T, handler http.Handler) (string, []byte, func()) {
	t.Helper()
	caPEM, cert := generateTestCAAndCert(t, net.ParseIP("127.0.0.1"))
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen loopback: %v", err)
	}
	srv := &httptest.Server{
		Listener: ln,
		Config:   &http.Server{Handler: handler},
		TLS: &tls.Config{
			Certificates: []tls.Certificate{cert},
			MinVersion:   tls.VersionTLS12,
		},
	}
	srv.StartTLS()
	return "https://" + ln.Addr().String(), caPEM, srv.Close
}

type fakeS3State struct {
	mu          sync.Mutex
	buckets     map[string]bool
	objects     map[string][]byte
	lastAuth    string
	lastHost    string
	lastPath    string
	putCount    int
	getCount    int
	createCount int
}

func newFakeS3Handler() (*fakeS3State, http.Handler) {
	st := &fakeS3State{
		buckets: make(map[string]bool),
		objects: make(map[string][]byte),
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		st.mu.Lock()
		st.lastAuth = r.Header.Get("Authorization")
		st.lastHost = r.Host
		st.lastPath = r.URL.Path
		st.mu.Unlock()

		trimmed := strings.TrimPrefix(r.URL.Path, "/")
		bucket, key, hasKey := strings.Cut(trimmed, "/")

		switch {
		case r.Method == http.MethodPut && !hasKey:
			st.mu.Lock()
			st.buckets[bucket] = true
			st.createCount++
			st.mu.Unlock()
			w.WriteHeader(http.StatusOK)

		case r.Method == http.MethodPut && hasKey:
			body, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			st.mu.Lock()
			st.objects[bucket+"/"+key] = body
			st.putCount++
			st.mu.Unlock()
			w.Header().Set("ETag", `"fake-etag"`)
			w.WriteHeader(http.StatusOK)

		case r.Method == http.MethodGet && hasKey:
			st.mu.Lock()
			data, ok := st.objects[bucket+"/"+key]
			st.getCount++
			st.mu.Unlock()
			if !ok {
				w.Header().Set("Content-Type", "application/xml")
				w.WriteHeader(http.StatusNotFound)
				_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Code>NoSuchKey</Code><Message>not found</Message></Error>`)
				return
			}
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)

		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
	return st, h
}

func runPipeRPC(t *testing.T, w io.Writer, r io.Reader, req requestMeta, payload []byte) (responseMeta, []byte) {
	t.Helper()
	metaBytes, err := json.Marshal(req)
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	if err := writeFrame(w, metaBytes, payload); err != nil {
		t.Fatalf("write request frame: %v", err)
	}
	respBytes, respPayload, err := readFrame(r, maxCiphertextBytes)
	if err != nil {
		t.Fatalf("read response frame: %v", err)
	}
	var resp responseMeta
	if err := json.Unmarshal(respBytes, &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}
	return resp, respPayload
}

func startInProcessServe(t *testing.T) (*io.PipeWriter, *io.PipeReader, func()) {
	t.Helper()
	reqR, reqW := io.Pipe()
	respR, respW := io.Pipe()

	errCh := make(chan error, 1)
	go func() {
		errCh <- serve(context.Background(), reqR, respW)
		_ = respW.Close()
	}()

	cleanup := func() {
		_ = reqW.Close()
		_ = respR.Close()
		if err := <-errCh; err != nil {
			t.Errorf("serve returned unexpected error: %v", err)
		}
	}
	return reqW, respR, cleanup
}

func TestParseLoopbackEndpointPolicy(t *testing.T) {
	valid := []string{
		"https://127.0.0.1:1024",
		"https://127.0.0.1:9297",
		"https://127.0.0.1:65535",
	}
	for _, raw := range valid {
		ep, err := parseLoopbackEndpoint(raw)
		if err != nil {
			t.Fatalf("expected %q to be valid, got %v", raw, err)
		}
		if ep.raw != raw {
			t.Fatalf("canonical URL mismatch: got %q want %q", ep.raw, raw)
		}
	}

	invalid := []string{
		"",
		"http://127.0.0.1:9297",
		"https://localhost:9297",
		"https://[::1]:9297",
		"https://127.0.0.2:9297",
		"https://0.0.0.0:9297",
		"https://169.254.169.254:80",
		"https://s3.us-east-1.amazonaws.com",
		"https://s3.us-east-1.amazonaws.com:443",
		"https://example.com:9297",
		"https://bucket.127.0.0.1:9297",
		"https://127.0.0.1:443",
		"https://127.0.0.1:0",
		"https://127.0.0.1:09297",
		"https://127.0.0.1:9297/",
		"https://127.0.0.1:9297/path",
		"https://127.0.0.1:9297?a=1",
		"https://user:pass@127.0.0.1:9297",
	}
	for _, raw := range invalid {
		if _, err := parseLoopbackEndpoint(raw); err == nil {
			t.Fatalf("expected endpoint %q to fail policy", raw)
		}
	}
}

func TestParseObjectKeyValidation(t *testing.T) {
	if _, err := parseObjectKey(testHexKey); err != nil {
		t.Fatalf("expected valid key, got %v", err)
	}
	bad := []string{
		"",
		strings.Repeat("a", 63),
		strings.Repeat("a", 65),
		strings.ToUpper(testHexKey),
		strings.Repeat("g", 64),
		"../" + strings.Repeat("a", 61),
		strings.Repeat("0", 63) + "\x00",
	}
	for _, k := range bad {
		if _, err := parseObjectKey(k); err == nil {
			t.Fatalf("expected key %q to be rejected", k)
		}
	}
}

func TestTransportBlocksNonLocalRedirectsAndProxy(t *testing.T) {
	var proxyHits atomic.Int64
	proxyLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen trap proxy: %v", err)
	}
	defer proxyLn.Close()
	go func() {
		for {
			conn, err := proxyLn.Accept()
			if err != nil {
				return
			}
			proxyHits.Add(1)
			_ = conn.Close()
		}
	}()

	proxyURL := "http://" + proxyLn.Addr().String()
	t.Setenv("HTTP_PROXY", proxyURL)
	t.Setenv("HTTPS_PROXY", proxyURL)
	t.Setenv("ALL_PROXY", proxyURL)

	var redirectTargetHits atomic.Int64
	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		redirectTargetHits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer targetSrv.Close()

	epURL, caPEM, closeSrv := startLoopbackTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/redirect") {
			http.Redirect(w, r, targetSrv.URL, http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer closeSrv()

	ep, err := parseLoopbackEndpoint(epURL)
	if err != nil {
		t.Fatalf("parse endpoint: %v", err)
	}
	locked, err := newLockedHTTPClient(ep, bucketName("test-bucket"), caPEM)
	if err != nil {
		t.Fatalf("create locked client: %v", err)
	}
	defer locked.close()

	req, _ := http.NewRequest(http.MethodGet, epURL+"/test-bucket/ok", nil)
	resp, err := locked.client.Do(req)
	if err != nil {
		t.Fatalf("valid loopback request failed: %v", err)
	}
	_ = resp.Body.Close()
	if proxyHits.Load() != 0 {
		t.Fatalf("expected zero proxy connections, got %d", proxyHits.Load())
	}

	redirectReq, _ := http.NewRequest(http.MethodGet, epURL+"/test-bucket/redirect", nil)
	_, err = locked.client.Do(redirectReq)
	var hpErr *hostPolicyError
	if !errors.As(err, &hpErr) {
		t.Fatalf("expected hostPolicyError on redirect, got %v", err)
	}
	if redirectTargetHits.Load() != 0 {
		t.Fatalf("redirect target should not be contacted, got %d hits", redirectTargetHits.Load())
	}

	blockedURLs := []string{
		"http://" + ep.hostPort + "/test-bucket/" + testHexKey,
		"https://s3.us-east-1.amazonaws.com/test-bucket/" + testHexKey,
		"https://localhost:" + strconv.Itoa(int(ep.port)) + "/test-bucket/" + testHexKey,
		"https://test-bucket." + ep.hostPort + "/" + testHexKey,
		"https://" + ep.hostPort + "/other-bucket/" + testHexKey,
	}
	for _, rawURL := range blockedURLs {
		badReq, err := http.NewRequest(http.MethodGet, rawURL, nil)
		if err != nil {
			t.Fatalf("build request for %q: %v", rawURL, err)
		}
		_, err = locked.client.Do(badReq)
		if !errors.As(err, &hpErr) {
			t.Fatalf("expected hostPolicyError for %q, got %v", rawURL, err)
		}
	}

	spoofHostReq, _ := http.NewRequest(http.MethodGet, epURL+"/test-bucket/"+testHexKey, nil)
	spoofHostReq.Host = "s3.us-east-1.amazonaws.com"
	if _, err := locked.client.Do(spoofHostReq); !errors.As(err, &hpErr) {
		t.Fatalf("expected hostPolicyError for spoofed Host header, got %v", err)
	}

	if _, err := locked.transport.DialContext(context.Background(), "tcp", "169.254.169.254:80"); !errors.As(err, &hpErr) {
		t.Fatalf("expected hostPolicyError from DialContext for IMDS, got %v", err)
	}
	if _, err := locked.transport.DialContext(context.Background(), "tcp", "127.0.0.1:1"); !errors.As(err, &hpErr) {
		t.Fatalf("expected hostPolicyError from DialContext for wrong port, got %v", err)
	}
}

func TestServeRoundTripIgnoresAmbientAWSAndCountsTransport(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "SYNTHETIC_AMBIENT_KEY")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "ambient-host-secret-sentinel")
	t.Setenv("AWS_SESSION_TOKEN", "ambient-session-sentinel")
	t.Setenv("AWS_ENDPOINT_URL", "https://s3.us-east-1.amazonaws.com")
	t.Setenv("AWS_PROFILE", "nonexistent-ambient-profile")
	t.Setenv("AWS_CONFIG_FILE", "/nonexistent/aws/config")
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", "/nonexistent/aws/credentials")
	t.Setenv("AWS_CA_BUNDLE", "/nonexistent/ca.pem")
	t.Setenv("AWS_EC2_METADATA_DISABLED", "false")

	st, handler := newFakeS3Handler()
	epURL, caPEM, closeSrv := startLoopbackTLSServer(t, handler)
	defer closeSrv()

	reqW, respR, cleanup := startInProcessServe(t)
	defer cleanup()

	initResp, _ := runPipeRPC(t, reqW, respR, requestMeta{
		Version:         protocolVersion,
		ID:              1,
		Op:              opInit,
		Endpoint:        epURL,
		Region:          "us-east-1",
		Bucket:          "proto-bucket-1",
		AccessKeyID:     "EMULATOR001122334455",
		SecretAccessKey: strings.Repeat("ab", 20),
		CreateBucket:    true,
	}, caPEM)
	if !initResp.OK {
		t.Fatalf("init failed: code=%s err=%s", initResp.Code, initResp.Error)
	}
	if initResp.TotalPuts != 0 || initResp.TotalGets != 0 {
		t.Fatalf("CreateBucket must not count as PutObject/GetObject, got puts=%d gets=%d", initResp.TotalPuts, initResp.TotalGets)
	}

	payload := []byte("opaque-ciphertext-bytes-\x00\xff")
	putResp, _ := runPipeRPC(t, reqW, respR, requestMeta{
		Version: protocolVersion,
		ID:      2,
		Op:      opPut,
		Key:     testHexKey,
	}, payload)
	if !putResp.OK {
		t.Fatalf("put failed: code=%s err=%s", putResp.Code, putResp.Error)
	}
	if putResp.ReqPuts != 1 || putResp.ReqGets != 0 || putResp.TotalPuts != 1 || putResp.TotalGets != 0 {
		t.Fatalf("unexpected put counts: %+v", putResp)
	}

	st.mu.Lock()
	authHeader := st.lastAuth
	lastPath := st.lastPath
	st.mu.Unlock()
	if !strings.Contains(authHeader, "EMULATOR001122334455") {
		t.Fatalf("request was not signed with explicit pipe credentials: %q", authHeader)
	}
	if strings.Contains(authHeader, "SYNTHETIC_AMBIENT_KEY") {
		t.Fatalf("ambient AWS credential leaked into SigV4 header")
	}
	if lastPath != "/proto-bucket-1/"+testHexKey {
		t.Fatalf("expected path-style S3 path, got %q", lastPath)
	}

	getResp, gotPayload := runPipeRPC(t, reqW, respR, requestMeta{
		Version: protocolVersion,
		ID:      3,
		Op:      opGet,
		Key:     testHexKey,
	}, nil)
	if !getResp.OK {
		t.Fatalf("get failed: code=%s err=%s", getResp.Code, getResp.Error)
	}
	if !bytes.Equal(gotPayload, payload) {
		t.Fatalf("payload mismatch: got %x want %x", gotPayload, payload)
	}
	if getResp.ReqPuts != 0 || getResp.ReqGets != 1 || getResp.TotalPuts != 1 || getResp.TotalGets != 1 {
		t.Fatalf("unexpected get counts: %+v", getResp)
	}

	missingKey := strings.Repeat("f", 64)
	missResp, missPayload := runPipeRPC(t, reqW, respR, requestMeta{
		Version: protocolVersion,
		ID:      4,
		Op:      opGet,
		Key:     missingKey,
	}, nil)
	if missResp.OK || missResp.Code != errCodeNotFound || len(missPayload) != 0 {
		t.Fatalf("expected not_found error, got %+v payloadLen=%d", missResp, len(missPayload))
	}
	if missResp.ReqGets != 1 || missResp.TotalGets != 2 {
		t.Fatalf("missing GetObject must still count at transport, got %+v", missResp)
	}
}

func TestServeRejectsInvalidCertificateAndNonLocalEndpoint(t *testing.T) {
	_, handler := newFakeS3Handler()
	epURL, _, closeSrv := startLoopbackTLSServer(t, handler)
	defer closeSrv()

	wrongCAPEM, _ := generateTestCAAndCert(t, net.ParseIP("127.0.0.1"))

	reqW, respR, cleanup := startInProcessServe(t)
	defer cleanup()

	badCertResp, _ := runPipeRPC(t, reqW, respR, requestMeta{
		Version:         protocolVersion,
		ID:              1,
		Op:              opInit,
		Endpoint:        epURL,
		Region:          "us-east-1",
		Bucket:          "proto-bucket-tls",
		AccessKeyID:     "EMULATOR111111111111",
		SecretAccessKey: "SECRET1111111111111111111111111111111111",
		CreateBucket:    true,
	}, wrongCAPEM)
	if badCertResp.OK || badCertResp.Code != errCodeTLS {
		t.Fatalf("expected tls_error for wrong CA, got %+v", badCertResp)
	}
	if strings.Contains(badCertResp.Error, "SECRET1111111111111111111111111111111111") {
		t.Fatalf("error leaked secret access key")
	}

	nonLocalResp, _ := runPipeRPC(t, reqW, respR, requestMeta{
		Version:         protocolVersion,
		ID:              2,
		Op:              opInit,
		Endpoint:        "https://s3.us-east-1.amazonaws.com",
		Region:          "us-east-1",
		Bucket:          "proto-bucket-nonlocal",
		AccessKeyID:     "EMULATOR111111111111",
		SecretAccessKey: "SECRET1111111111111111111111111111111111",
		CreateBucket:    true,
	}, wrongCAPEM)
	if nonLocalResp.OK || nonLocalResp.Code != errCodeHostPolicy {
		t.Fatalf("expected host_policy error for non-local endpoint, got %+v", nonLocalResp)
	}
}

func TestReadFrameRejectsOversizedBeforeAllocation(t *testing.T) {
	var hdr [frameHeaderBytes]byte
	binary.BigEndian.PutUint32(hdr[0:4], 16)
	binary.BigEndian.PutUint32(hdr[4:8], maxCiphertextBytes+1)

	_, _, err := readFrame(bytes.NewReader(hdr[:]), maxCiphertextBytes)
	if !errors.Is(err, errFrameOversized) {
		t.Fatalf("expected errFrameOversized, got %v", err)
	}
}

func TestGetObjectRejectsOversizedResponse(t *testing.T) {
	epURL, caPEM, closeSrv := startLoopbackTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.Header().Set("Content-Length", strconv.FormatInt(maxCiphertextBytes+1, 10))
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer closeSrv()

	ep, err := parseLoopbackEndpoint(epURL)
	if err != nil {
		t.Fatalf("parse endpoint: %v", err)
	}
	store, err := newS3Store(ep, regionName("us-east-1"), bucketName("proto-oversize"), "EMULATOR222222222222", "SECRET2222222222222222222222222222222222", caPEM)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	defer store.close()

	_, err = store.getObject(context.Background(), objectKey(testHexKey))
	if !errors.Is(err, errObjectOversized) {
		t.Fatalf("expected errObjectOversized, got %v", err)
	}
}

func TestStateMachineAndProtocolChecks(t *testing.T) {
	reqW, respR, cleanup := startInProcessServe(t)
	defer cleanup()

	r1, _ := runPipeRPC(t, reqW, respR, requestMeta{
		Version: protocolVersion,
		ID:      1,
		Op:      opGet,
		Key:     testHexKey,
	}, nil)
	if r1.OK || r1.Code != errCodeInvalidInput {
		t.Fatalf("expected invalid_input before init, got %+v", r1)
	}

	r2, _ := runPipeRPC(t, reqW, respR, requestMeta{
		Version: 99,
		ID:      2,
		Op:      opGet,
		Key:     testHexKey,
	}, nil)
	if r2.OK || r2.Code != errCodeInvalidInput {
		t.Fatalf("expected invalid_input for bad version, got %+v", r2)
	}

	r3, _ := runPipeRPC(t, reqW, respR, requestMeta{
		Version: protocolVersion,
		ID:      1,
		Op:      opGet,
		Key:     testHexKey,
	}, nil)
	if r3.OK || r3.Code != errCodeInvalidInput {
		t.Fatalf("expected invalid_input for non-increasing ID, got %+v", r3)
	}
}

func TestHelperBinaryRejectsArgsAndHasNoForbiddenImports(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps failed: %v\n%s", err, out)
	}
	for _, dep := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if strings.HasPrefix(dep, "github.com/atomicobject/rhizome/pkg") ||
			strings.HasPrefix(dep, "github.com/atomicobject/rhizome/cmd") ||
			strings.HasPrefix(dep, "github.com/atomicobject/rhizome/internal") ||
			strings.Contains(dep, "feature/ec2/imds") ||
			dep == "github.com/aws/aws-sdk-go-v2/config" {
			t.Fatalf("forbidden dependency in s3helper: %s", dep)
		}
	}

	binPath := filepath.Join(t.TempDir(), "s3helper")
	buildOut, err := exec.Command("go", "build", "-o", binPath, ".").CombinedOutput()
	if err != nil {
		t.Fatalf("build s3helper failed: %v\n%s", err, buildOut)
	}

	cmd := exec.Command(binPath, "--unexpected-flag")
	argOut, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected s3helper with CLI args to fail, output: %s", argOut)
	}
	if !strings.Contains(string(argOut), "no command-line arguments") {
		t.Fatalf("unexpected error output: %s", fmt.Sprintf("%s", argOut))
	}
}

func TestMultipartUploadAbortsOnPartFailure(t *testing.T) {
	var abortCount atomic.Int64
	var partUploads atomic.Int64

	epURL, caPEM, closeSrv := startLoopbackTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch {
		case r.Method == http.MethodPost && q.Has("uploads"):
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><InitiateMultipartUploadResult><Bucket>mp-bucket</Bucket><Key>`+testHexKey+`</Key><UploadId>up-123</UploadId></InitiateMultipartUploadResult>`)

		case r.Method == http.MethodPut && q.Get("uploadId") == "up-123":
			n := partUploads.Add(1)
			_, _ = io.Copy(io.Discard, r.Body)
			if n == 2 {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			w.Header().Set("ETag", `"etag-part-1"`)
			w.WriteHeader(http.StatusOK)

		case r.Method == http.MethodDelete && q.Get("uploadId") == "up-123":
			abortCount.Add(1)
			w.WriteHeader(http.StatusNoContent)

		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer closeSrv()

	ep, err := parseLoopbackEndpoint(epURL)
	if err != nil {
		t.Fatalf("parse endpoint: %v", err)
	}
	store, err := newS3Store(ep, regionName("us-east-1"), bucketName("mp-bucket"), "EMULATOR333333333333", "SECRET3333333333333333333333333333333333", caPEM)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}
	defer store.close()

	payload := make([]byte, singlePutMaxBytes+1024)
	if err := store.putObject(context.Background(), objectKey(testHexKey), payload); err == nil {
		t.Fatalf("expected multipart upload failure on part 2")
	}
	if partUploads.Load() != 2 {
		t.Fatalf("expected 2 UploadPart attempts, got %d", partUploads.Load())
	}
	if abortCount.Load() != 1 {
		t.Fatalf("expected AbortMultipartUpload to be called once, got %d", abortCount.Load())
	}
	puts, gets := store.counts()
	if puts != 2 || gets != 0 {
		t.Fatalf("expected transport counts (2,0) after 2 part PUT attempts, got (%d,%d)", puts, gets)
	}
}
