package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
)

const (
	testVault  = "vault-alpha_1"
	testBucket = "rhizome-test-mailbox"
	testRegion = "us-east-1"
	testIssuer = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

func buildFakeGuestScript(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "fake-cloudguest")
	src := `package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--crash" {
		os.Exit(2)
	}
	fmt.Fprintln(os.Stderr, "GUEST_STDERR_CANARY_DO_NOT_LOG")
	env := append([]string(nil), os.Environ()...)
	sort.Strings(env)
	args := append([]string(nil), os.Args[1:]...)

	reader := bufio.NewReaderSize(os.Stdin, 64<<10)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) == 0 && err != nil {
			return
		}
		if err != nil {
			os.Exit(3)
		}
		trimmed := strings.TrimRight(string(line), "\r\n")
		var frame map[string]any
		if err := json.Unmarshal([]byte(trimmed), &frame); err != nil {
			os.Exit(4)
		}
		sum := sha256.Sum256([]byte(trimmed))
		reply := map[string]any{
			"ok":          true,
			"frame_sha":   hex.EncodeToString(sum[:]),
			"frame_bytes": len(trimmed),
			"args":        args,
			"env":         env,
			"op":          frame["op"],
		}
		if snap, ok := frame["snapshot"].(string); ok {
			snapSum := sha256.Sum256([]byte(snap))
			reply["snapshot_b64_sha"] = hex.EncodeToString(snapSum[:])
			reply["snapshot_b64_len"] = len(snap)
		}
		enc, _ := json.Marshal(reply)
		_, _ = os.Stdout.Write(append(enc, '\n'))
	}
}
`
	srcPath := filepath.Join(t.TempDir(), "main.go")
	if err := os.WriteFile(srcPath, []byte(src), 0o600); err != nil {
		t.Fatalf("write fake guest source: %v", err)
	}
	cmd := exec.Command("go", "build", "-o", bin, srcPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build fake guest failed: %v\n%s", err, out)
	}
	return bin
}

func buildCrashingGuestBinary(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "crash-cloudguest")
	src := `package main
import "os"
func main() { os.Exit(2) }
`
	srcPath := filepath.Join(t.TempDir(), "main.go")
	if err := os.WriteFile(srcPath, []byte(src), 0o600); err != nil {
		t.Fatalf("write crashing guest source: %v", err)
	}
	cmd := exec.Command("go", "build", "-o", bin, srcPath)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build crashing guest failed: %v\n%s", err, out)
	}
	return bin
}

type mockS3Server struct {
	mu                sync.Mutex
	objects           map[string][]byte
	vault             string
	bucket            string
	enforceRelayIAM   bool
	accessDenied404   bool
	forbiddenAttempts atomic.Int64
	getCount          atomic.Int64
	putCount          atomic.Int64
	server            *httptest.Server
}

func newMockS3Server(t *testing.T, bucket, vault string) *mockS3Server {
	t.Helper()
	m := &mockS3Server{
		objects:         make(map[string][]byte),
		vault:           vault,
		bucket:          bucket,
		enforceRelayIAM: true,
		accessDenied404: true,
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen loopback mock s3: %v", err)
	}
	m.server = &httptest.Server{
		Listener: ln,
		Config:   &http.Server{Handler: http.HandlerFunc(m.serveHTTP)},
	}
	m.server.Start()
	t.Cleanup(m.server.Close)
	return m
}

func (m *mockS3Server) URL() string {
	return m.server.URL
}

func (m *mockS3Server) PutDirect(key string, data []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.objects[key] = append([]byte(nil), data...)
}

func (m *mockS3Server) GetDirect(key string) ([]byte, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.objects[key]
	if !ok {
		return nil, false
	}
	return append([]byte(nil), v...), true
}

func (m *mockS3Server) WaitForKey(t *testing.T, key string, timeout time.Duration) []byte {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if data, ok := m.GetDirect(key); ok {
			return data
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for mock S3 key %s", key)
	return nil
}

func (m *mockS3Server) serveHTTP(w http.ResponseWriter, r *http.Request) {
	trimmed := strings.TrimPrefix(r.URL.Path, "/")
	bucket, key, hasKey := strings.Cut(trimmed, "/")
	if !hasKey || bucket != m.bucket || r.Method == http.MethodDelete || r.Method == http.MethodPost || r.URL.Query().Has("list-type") || r.URL.Query().Has("prefix") {
		m.forbiddenAttempts.Add(1)
		writeS3XMLError(w, http.StatusForbidden, "AccessDenied")
		return
	}

	switch r.Method {
	case http.MethodGet:
		m.getCount.Add(1)
		if m.enforceRelayIAM {
			allowed := strings.HasPrefix(key, "objects/"+m.vault+"/") || strings.HasPrefix(key, "mail/"+m.vault+"/in/")
			if !allowed {
				m.forbiddenAttempts.Add(1)
				writeS3XMLError(w, http.StatusForbidden, "AccessDenied")
				return
			}
		}
		m.mu.Lock()
		data, ok := m.objects[key]
		m.mu.Unlock()
		if !ok {
			if m.accessDenied404 {
				writeS3XMLError(w, http.StatusForbidden, "AccessDenied")
			} else {
				writeS3XMLError(w, http.StatusNotFound, "NoSuchKey")
			}
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(data)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)

	case http.MethodPut:
		m.putCount.Add(1)
		if m.enforceRelayIAM && !strings.HasPrefix(key, "mail/"+m.vault+"/out/") {
			m.forbiddenAttempts.Add(1)
			writeS3XMLError(w, http.StatusForbidden, "AccessDenied")
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		m.mu.Lock()
		m.objects[key] = body
		m.mu.Unlock()
		w.Header().Set("ETag", `"mock-etag"`)
		w.WriteHeader(http.StatusOK)

	default:
		m.forbiddenAttempts.Add(1)
		writeS3XMLError(w, http.StatusForbidden, "AccessDenied")
	}
}

func writeS3XMLError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Code>%s</Code><Message>%s</Message></Error>`, code, code)
}

func TestPlanFramePiecesExactRestorationAndRejections(t *testing.T) {
	blobA := []byte("sealed-snapshot-A-\x00\xff\xfe")
	blobB := []byte("sealed-snapshot-B-0123456789")
	sumA := sha256.Sum256(blobA)
	sumB := sha256.Sum256(blobB)
	digA := objectDigest(hex.EncodeToString(sumA[:]))
	digB := objectDigest(hex.EncodeToString(sumB[:]))

	frame := json.RawMessage(`{"op":"open","big_int":9007199254740993,"keep_null":null,"tag":"a<b&c>d","nested":{"items":[1,null,{"blob":null}]},"top":null}`)
	refs := []objectRef{
		{path: []pathStep{{key: "nested"}, {key: "items"}, {isIndex: true, index: 2}, {key: "blob"}}, digest: digA, size: int64(len(blobA))},
		{path: []pathStep{{key: "top"}}, digest: digB, size: int64(len(blobB))},
	}

	pieces, err := planFramePieces(frame, refs)
	if err != nil {
		t.Fatalf("planFramePieces failed: %v", err)
	}

	var out bytes.Buffer
	streams := map[objectDigest][]byte{digA: blobA, digB: blobB}
	buf := make([]byte, 16)
	for _, p := range pieces {
		if p.ref == nil {
			out.Write(p.literal)
			continue
		}
		out.WriteByte('"')
		if _, _, err := streamVerifiedBase64(&out, bytes.NewReader(streams[p.ref.digest]), p.ref.digest, p.ref.size, buf); err != nil {
			t.Fatalf("streamVerifiedBase64 failed: %v", err)
		}
		out.WriteByte('"')
	}

	want := fmt.Sprintf(
		`{"op":"open","big_int":9007199254740993,"keep_null":null,"tag":"a<b&c>d","nested":{"items":[1,null,{"blob":%q}]},"top":%q}`,
		base64.StdEncoding.EncodeToString(blobA),
		base64.StdEncoding.EncodeToString(blobB),
	)
	if out.String() != want {
		t.Fatalf("restored JSON mismatch:\n got: %s\nwant: %s", out.String(), want)
	}

	badCases := []struct {
		name  string
		frame string
		refs  []objectRef
	}{
		{"non-object array", `[1,2,3]`, nil},
		{"non-object null", `null`, nil},
		{"missing path", `{"a":null}`, []objectRef{{path: []pathStep{{key: "b"}}, digest: digA, size: 1}}},
		{"non-null slot", `{"a":"already-set"}`, []objectRef{{path: []pathStep{{key: "a"}}, digest: digA, size: 1}}},
		{"duplicate path", `{"a":null}`, []objectRef{{path: []pathStep{{key: "a"}}, digest: digA, size: 1}, {path: []pathStep{{key: "a"}}, digest: digA, size: 1}}},
		{"overlapping path", `{"a":{"b":null}}`, []objectRef{{path: []pathStep{{key: "a"}}, digest: digA, size: 1}, {path: []pathStep{{key: "a"}, {key: "b"}}, digest: digB, size: 1}}},
		{"duplicate object key", `{"a":null,"a":null}`, []objectRef{{path: []pathStep{{key: "a"}}, digest: digA, size: 1}}},
		{"index out of bounds", `{"a":[null]}`, []objectRef{{path: []pathStep{{key: "a"}, {isIndex: true, index: 5}}, digest: digA, size: 1}}},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := planFramePieces(json.RawMessage(tc.frame), tc.refs); err == nil {
				t.Fatalf("expected error for %s", tc.name)
			}
		})
	}
}

func TestParseInboundEnvelopeRejectsArbitraryRefsAndTampering(t *testing.T) {
	c := hexNonce(strings.Repeat("a", 64))
	r := hexNonce(strings.Repeat("b", 64))
	goodDigest := strings.Repeat("c", 64)

	badPayloads := []string{
		fmt.Sprintf(`{"v":2,"vault":%q,"challenge":%q,"relay_nonce":%q,"seq":1,"frame":{}}`, testVault, c, r),
		fmt.Sprintf(`{"v":1,"vault":"other","challenge":%q,"relay_nonce":%q,"seq":1,"frame":{}}`, c, r),
		fmt.Sprintf(`{"v":1,"vault":%q,"challenge":%q,"relay_nonce":%q,"seq":2,"frame":{}}`, testVault, c, r),
		fmt.Sprintf(`{"v":1,"vault":%q,"challenge":%q,"relay_nonce":%q,"seq":1,"frame":{},"extra":true}`, testVault, c, r),
		fmt.Sprintf(`{"v":1,"vault":%q,"challenge":%q,"relay_nonce":%q,"seq":1,"frame":{"a":null},"refs":[{"path":["a"],"sha256":"../other/key","size":10}]}`, testVault, c, r),
		fmt.Sprintf(`{"v":1,"vault":%q,"challenge":%q,"relay_nonce":%q,"seq":1,"frame":{"a":null},"refs":[{"path":["a"],"sha256":"objects/other/%s","size":10}]}`, testVault, c, r, goodDigest[:10]),
		fmt.Sprintf(`{"v":1,"vault":%q,"challenge":%q,"relay_nonce":%q,"seq":1,"frame":{"a":null},"refs":[{"path":["a"],"sha256":%q,"size":0}]}`, testVault, c, r, goodDigest),
		fmt.Sprintf(`{"v":1,"vault":%q,"challenge":%q,"relay_nonce":%q,"seq":1,"frame":{"a":null},"refs":[{"path":["a"],"sha256":%q,"size":%d}]}`, testVault, c, r, goodDigest, maxObjectBytes+1),
		fmt.Sprintf(`{"v":1,"vault":%q,"challenge":%q,"relay_nonce":%q,"seq":1,"frame":{"a":null},"refs":[{"path":[1.5],"sha256":%q,"size":10}]}`, testVault, c, r, goodDigest),
		fmt.Sprintf(`{"v":1,"vault":%q,"challenge":%q,"relay_nonce":%q,"seq":1,"frame":{"a":null},"refs":[{"path":[-1],"sha256":%q,"size":10}]}`, testVault, c, r, goodDigest),
	}
	for i, raw := range badPayloads {
		if _, err := parseInboundEnvelope([]byte(raw), testVault, c, r, 1); err == nil {
			t.Fatalf("case %d: expected envelope rejection", i)
		}
	}
}

func TestStreamVerifiedBase64FailsClosedOnCorruptedOrWrongSizeStream(t *testing.T) {
	payload := []byte("exact-ciphertext-bytes")
	sum := sha256.Sum256(payload)
	digest := objectDigest(hex.EncodeToString(sum[:]))

	var out bytes.Buffer
	if _, _, err := streamVerifiedBase64(&out, bytes.NewReader([]byte("tampered-ciphertext-bb")), digest, int64(len(payload)), make([]byte, 8)); err == nil {
		t.Fatal("expected sha256 mismatch error")
	}
	if _, _, err := streamVerifiedBase64(&out, bytes.NewReader(payload[:5]), digest, int64(len(payload)), make([]byte, 8)); err == nil {
		t.Fatal("expected short stream error")
	}
	if _, _, err := streamVerifiedBase64(&out, bytes.NewReader(append(append([]byte(nil), payload...), 'x')), digest, int64(len(payload)), make([]byte, 8)); err == nil {
		t.Fatal("expected oversized stream error")
	}
}

func TestS3PolicyTransportAndAWSRegionalEndpoints(t *testing.T) {
	c := hexNonce(strings.Repeat("1", 64))
	r := hexNonce(strings.Repeat("2", 64))
	d := objectDigest(strings.Repeat("3", 64))

	okTransport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     make(http.Header),
			Body:       io.NopCloser(strings.NewReader("")),
			Request:    req,
		}, nil
	})

	for _, region := range []regionName{"us-east-1", "us-west-2"} {
		pt := &policyTransport{
			base:        okTransport,
			bucket:      testBucket,
			region:      region,
			vault:       testVault,
			maxRequests: 10,
		}
		vHost := fmt.Sprintf("https://%s.s3.%s.amazonaws.com", testBucket, region)

		allowedReqs := []struct {
			method string
			url    string
		}{
			{http.MethodGet, vHost + "/" + bootKey(testVault) + "?x-id=GetObject"},
			{http.MethodGet, vHost + "/" + inboundKey(testVault, c, r, 1) + "?x-id=GetObject"},
			{http.MethodGet, vHost + "/" + objectKeyForVault(testVault, d) + "?x-id=GetObject"},
			{http.MethodPut, vHost + "/" + helloKey(testVault, c) + "?x-id=PutObject"},
			{http.MethodPut, vHost + "/" + outboundKey(testVault, c, r, 1) + "?x-id=PutObject"},
		}
		for _, tc := range allowedReqs {
			req, _ := http.NewRequest(tc.method, tc.url, nil)
			resp, err := pt.RoundTrip(req)
			if err != nil {
				t.Fatalf("region %s expected allowed %s %s, got %v", region, tc.method, tc.url, err)
			}
			_ = resp.Body.Close()
		}

		blockedReqs := []struct {
			method string
			url    string
		}{
			{http.MethodGet, vHost + "/?list-type=2"},
			{http.MethodGet, vHost + "/?prefix=mail/"},
			{http.MethodDelete, vHost + "/" + inboundKey(testVault, c, r, 1)},
			{http.MethodPut, vHost + "/" + inboundKey(testVault, c, r, 1)},
			{http.MethodPut, vHost + "/" + objectKeyForVault(testVault, d)},
			{http.MethodGet, vHost + "/" + outboundKey(testVault, c, r, 1)},
			{http.MethodGet, vHost + "/objects/other-vault/" + string(d)},
			{http.MethodGet, vHost + "/objects/" + testVault + "/../other"},
			{http.MethodGet, "http://" + testBucket + ".s3." + string(region) + ".amazonaws.com/" + bootKey(testVault)},
			{http.MethodGet, "https://other-bucket.s3." + string(region) + ".amazonaws.com/" + bootKey(testVault)},
		}
		for _, tc := range blockedReqs {
			req, _ := http.NewRequest(tc.method, tc.url, nil)
			if _, err := pt.RoundTrip(req); !errors.Is(err, errPolicyViolation) {
				t.Fatalf("region %s expected policy violation for %s %s, got %v", region, tc.method, tc.url, err)
			}
		}
	}

	budgetPT := &policyTransport{
		base:        okTransport,
		bucket:      testBucket,
		region:      testRegion,
		vault:       testVault,
		maxRequests: 2,
	}
	validURL := fmt.Sprintf("https://%s.s3.%s.amazonaws.com/%s", testBucket, testRegion, bootKey(testVault))
	for i := 0; i < 2; i++ {
		req, _ := http.NewRequest(http.MethodGet, validURL, nil)
		resp, err := budgetPT.RoundTrip(req)
		if err != nil {
			t.Fatalf("request %d unexpectedly failed: %v", i, err)
		}
		_ = resp.Body.Close()
	}
	req, _ := http.NewRequest(http.MethodGet, validURL, nil)
	if _, err := budgetPT.RoundTrip(req); !errors.Is(err, errRequestBudgetReached) {
		t.Fatalf("expected errRequestBudgetReached on 3rd request, got %v", err)
	}

	for _, region := range []regionName{"us-east-1", "us-west-2"} {
		store, err := newS3MailboxStore(s3StoreConfig{
			bucket:           testBucket,
			region:           region,
			vault:            testVault,
			creds:            credentials.NewStaticCredentialsProvider("TESTKEY", "TESTSECRET", ""),
			maxTotalRequests: 10,
			callTimeout:      5 * time.Second,
		})
		if err != nil {
			t.Fatalf("newS3MailboxStore(%s): %v", region, err)
		}
		store.policy.base = roundTripFunc(func(req *http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Etag": []string{`"ok"`}},
				Body:       io.NopCloser(strings.NewReader(`{"v":1}`)),
				Request:    req,
			}, nil
		})
		if _, err := store.GetBoot(t.Context()); err != nil {
			t.Fatalf("SDK GetBoot for region %s failed policyTransport: %v", region, err)
		}
		if err := store.PutHello(t.Context(), c, []byte(`{"v":1}`)); err != nil {
			t.Fatalf("SDK PutHello for region %s failed policyTransport: %v", region, err)
		}
		store.Close()
	}
}

func TestS3StoreDistinguishesMissingAccessDeniedFromAuthAndObjectErrors(t *testing.T) {
	var mode atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load() {
		case 0:
			writeS3XMLError(w, http.StatusForbidden, "AccessDenied")
		case 1:
			writeS3XMLError(w, http.StatusForbidden, "InvalidAccessKeyId")
		case 2:
			http.Redirect(w, r, "http://127.0.0.1:1/escape", http.StatusFound)
		}
	}))
	defer srv.Close()

	ep, err := parseLoopbackEndpoint(srv.URL)
	if err != nil {
		t.Fatalf("parse loopback endpoint: %v", err)
	}
	store, err := newS3MailboxStore(s3StoreConfig{
		bucket:           testBucket,
		region:           testRegion,
		vault:            testVault,
		creds:            credentials.NewStaticCredentialsProvider("TESTKEY", "TESTSECRET", ""),
		loopback:         &ep,
		maxTotalRequests: 20,
		callTimeout:      5 * time.Second,
	})
	defer store.Close()
	if err != nil {
		t.Fatalf("newS3MailboxStore: %v", err)
	}

	c := hexNonce(strings.Repeat("a", 64))
	r := hexNonce(strings.Repeat("b", 64))
	d := objectDigest(strings.Repeat("c", 64))

	mode.Store(0)
	if _, err := store.GetBoot(t.Context()); !errors.Is(err, errNotFound) {
		t.Fatalf("expected errNotFound for 403 AccessDenied on GetBoot, got %v", err)
	}
	if _, err := store.GetInbound(t.Context(), c, r, 1); !errors.Is(err, errNotFound) {
		t.Fatalf("expected errNotFound for 403 AccessDenied on GetInbound, got %v", err)
	}
	if _, err := store.OpenObject(t.Context(), d); err == nil || errors.Is(err, errNotFound) {
		t.Fatalf("expected fatal AccessDenied on OpenObject, got %v", err)
	}
	if err := store.PutHello(t.Context(), c, []byte(`{"v":1}`)); err == nil || errors.Is(err, errNotFound) {
		t.Fatalf("expected fatal AccessDenied on PutHello, got %v", err)
	}

	mode.Store(1)
	if _, err := store.GetBoot(t.Context()); err == nil || errors.Is(err, errNotFound) {
		t.Fatalf("expected fatal InvalidAccessKeyId on GetBoot, got %v", err)
	}

	mode.Store(2)
	if _, err := store.GetBoot(t.Context()); !errors.Is(err, errPolicyViolation) {
		t.Fatalf("expected errPolicyViolation on redirect, got %v", err)
	}
}

func TestCredentialsProvidersECSAndIMDSv2(t *testing.T) {
	ecsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/credentials/abc" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Authorization") != "Bearer ecs-secret-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = io.WriteString(w, `{"AccessKeyId":"ASIAECS","SecretAccessKey":"SEC_ECS","Token":"TOK_ECS","Expiration":"2099-01-01T00:00:00Z"}`)
	}))
	defer ecsSrv.Close()

	tokenFile := filepath.Join(t.TempDir(), "ecs.tok")
	if err := os.WriteFile(tokenFile, []byte("Bearer ecs-secret-token\n"), 0o600); err != nil {
		t.Fatalf("write token file: %v", err)
	}
	ecsProvider, err := buildCredentialsProvider(credentialOptions{
		ecsBaseURL: ecsSrv.URL,
		getenv: func(k string) string {
			switch k {
			case "AWS_CONTAINER_CREDENTIALS_RELATIVE_URI":
				return "/v2/credentials/abc"
			case "AWS_CONTAINER_AUTHORIZATION_TOKEN_FILE":
				return tokenFile
			default:
				return ""
			}
		},
	})
	if err != nil {
		t.Fatalf("build ECS provider: %v", err)
	}
	creds, err := ecsProvider.Retrieve(t.Context())
	if err != nil || creds.AccessKeyID != "ASIAECS" || creds.SecretAccessKey != "SEC_ECS" || creds.SessionToken != "TOK_ECS" {
		t.Fatalf("unexpected ECS credentials: %+v err=%v", creds, err)
	}

	if _, err := resolveECSCredentialsURL(defaultECSBaseURL, "", "http://example.com/creds"); err == nil {
		t.Fatal("expected non-loopback HTTP full URI rejection")
	}

	imdsSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPut && r.URL.Path == "/latest/api/token":
			if r.Header.Get("X-aws-ec2-metadata-token-ttl-seconds") == "" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = io.WriteString(w, "imds-v2-session-tok")
		case r.Method == http.MethodGet && r.URL.Path == "/latest/meta-data/iam/security-credentials/":
			if r.Header.Get("X-aws-ec2-metadata-token") != "imds-v2-session-tok" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = io.WriteString(w, "rhizome-direct-role\n")
		case r.Method == http.MethodGet && r.URL.Path == "/latest/meta-data/iam/security-credentials/rhizome-direct-role":
			if r.Header.Get("X-aws-ec2-metadata-token") != "imds-v2-session-tok" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = io.WriteString(w, `{"Code":"Success","AccessKeyId":"ASIAIMDS","SecretAccessKey":"SEC_IMDS","Token":"TOK_IMDS","Expiration":"2099-01-01T00:00:00Z"}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer imdsSrv.Close()

	imdsProvider, err := buildCredentialsProvider(credentialOptions{
		imdsBaseURL: imdsSrv.URL,
		getenv:      func(string) string { return "" },
	})
	if err != nil {
		t.Fatalf("build IMDS provider: %v", err)
	}
	imdsCreds, err := imdsProvider.Retrieve(t.Context())
	if err != nil || imdsCreds.AccessKeyID != "ASIAIMDS" || imdsCreds.SecretAccessKey != "SEC_IMDS" || imdsCreds.SessionToken != "TOK_IMDS" {
		t.Fatalf("unexpected IMDS credentials: %+v err=%v", imdsCreds, err)
	}

	if _, err := buildCredentialsProvider(credentialOptions{
		getenv: func(k string) string {
			if k == "AWS_ACCESS_KEY_ID" {
				return "ONLY_ACCESS_KEY"
			}
			return ""
		},
	}); err == nil {
		t.Fatal("expected error for incomplete static AWS credentials")
	}
}

func TestRelayEndToEndChildProcessIsolationAndSnapshotRestoration(t *testing.T) {
	guestBin := buildFakeGuestScript(t)
	tmpDir := t.TempDir()
	mockS3 := newMockS3Server(t, testBucket, testVault)

	t.Setenv("AWS_ACCESS_KEY_ID", "MOCK_RELAY_KEY_CANARY")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "MOCK_RELAY_SECRET_CANARY")
	t.Setenv("AWS_SESSION_TOKEN", "MOCK_RELAY_TOKEN_CANARY")
	t.Setenv("PARENT_HOST_SECRET_CANARY", "DO_NOT_INHERIT_ME")

	challenge := strings.Repeat("a", 64)
	bootJSON, _ := json.Marshal(bootDoc{V: 1, Vault: testVault, Challenge: challenge})
	mockS3.PutDirect(bootKey(testVault), bootJSON)

	snapshotBytes := bytes.Repeat([]byte("RCSP\x01sealed-canary-payload-"), 4096)
	snapSum := sha256.Sum256(snapshotBytes)
	snapDigest := hex.EncodeToString(snapSum[:])
	mockS3.PutDirect(objectKeyForVault(testVault, objectDigest(snapDigest)), snapshotBytes)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	var logBuf bytes.Buffer
	errCh := make(chan error, 1)
	go func() {
		errCh <- runCLI(ctx, []string{
			"--vault", testVault,
			"--issuer", testIssuer,
			"--bucket", testBucket,
			"--region", testRegion,
			"--guest-bin", guestBin,
			"--tmp-dir", tmpDir,
			"--mmap-cap", "16777216",
			"--s3-endpoint", mockS3.URL(),
			"--poll-initial", "10ms",
			"--poll-max", "25ms",
			"--bind-timeout", "5s",
			"--idle-timeout", "5s",
		}, &logBuf)
	}()

	helloRaw := mockS3.WaitForKey(t, helloKey(testVault, hexNonce(challenge)), 5*time.Second)
	var hello helloDoc
	if err := json.Unmarshal(helloRaw, &hello); err != nil {
		t.Fatalf("unmarshal hello: %v", err)
	}
	if hello.Vault != testVault || hello.Challenge != challenge || !isLowerHex(hello.RelayNonce, 64) {
		t.Fatalf("invalid hello: %+v", hello)
	}

	payloadCanary := "synthetic-frame-canary-alpha"
	inEnv := fmt.Sprintf(
		`{"v":1,"vault":%q,"challenge":%q,"relay_nonce":%q,"seq":1,"frame":{"op":"open","canary":%q,"snapshot":null},"refs":[{"path":["snapshot"],"sha256":%q,"size":%d}]}`,
		testVault, challenge, hello.RelayNonce, payloadCanary, snapDigest, len(snapshotBytes),
	)
	mockS3.PutDirect(inboundKey(testVault, hexNonce(challenge), hexNonce(hello.RelayNonce), 1), []byte(inEnv))

	outRaw := mockS3.WaitForKey(t, outboundKey(testVault, hexNonce(challenge), hexNonce(hello.RelayNonce), 1), 5*time.Second)
	var out outEnvelope
	if err := json.Unmarshal(outRaw, &out); err != nil {
		t.Fatalf("unmarshal out envelope: %v", err)
	}
	if out.Seq != 1 || out.Metrics == nil || out.Metrics.ObjectCount != 1 || out.Metrics.ObjectBytes != int64(len(snapshotBytes)) {
		t.Fatalf("unexpected out envelope or metrics: %+v", out)
	}

	var reply struct {
		OK             bool     `json:"ok"`
		SnapshotB64SHA string   `json:"snapshot_b64_sha"`
		SnapshotB64Len int      `json:"snapshot_b64_len"`
		Args           []string `json:"args"`
		Env            []string `json:"env"`
	}
	if err := json.Unmarshal(out.Frame, &reply); err != nil {
		t.Fatalf("unmarshal reply frame: %v", err)
	}
	expectedB64 := base64.StdEncoding.EncodeToString(snapshotBytes)
	expectedB64Sum := sha256.Sum256([]byte(expectedB64))
	if !reply.OK || reply.SnapshotB64Len != len(expectedB64) || reply.SnapshotB64SHA != hex.EncodeToString(expectedB64Sum[:]) {
		t.Fatalf("snapshot was not restored byte-for-byte: %+v", reply)
	}

	wantArgs := []string{"--vault", testVault, "--issuer", testIssuer}
	if strings.Join(reply.Args, "|") != strings.Join(wantArgs, "|") {
		t.Fatalf("unexpected child args: got %v want %v", reply.Args, wantArgs)
	}
	wantEnv := []string{
		"RHIZOME_SQLITE_MMAP_SIZE=16777216",
		"SQLITE_TMPDIR=" + tmpDir,
		"TMPDIR=" + tmpDir,
	}
	if strings.Join(reply.Env, "|") != strings.Join(wantEnv, "|") {
		t.Fatalf("child env not isolated: got %v want %v", reply.Env, wantEnv)
	}

	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("relay exited with error on clean cancel: %v", err)
	}
	if mockS3.forbiddenAttempts.Load() != 0 {
		t.Fatalf("relay attempted %d forbidden S3 operations", mockS3.forbiddenAttempts.Load())
	}

	logs := logBuf.String()
	for _, forbidden := range []string{payloadCanary, "GUEST_STDERR_CANARY_DO_NOT_LOG", "MOCK_RELAY_KEY_CANARY", "MOCK_RELAY_SECRET_CANARY", "sealed-canary-payload"} {
		if strings.Contains(logs, forbidden) {
			t.Fatalf("relay logs leaked sensitive string %q", forbidden)
		}
	}
}

func TestRelayEndToEndUnixSocketMode(t *testing.T) {
	sockDir, err := os.MkdirTemp("/tmp", "rzm-sock-*")
	if err != nil {
		t.Fatalf("create socket temp dir: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sockPath := filepath.Join(sockDir, "guest.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix socket: %v", err)
	}
	defer ln.Close()

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		reader := bufio.NewReader(conn)
		for {
			line, err := reader.ReadBytes('\n')
			if err != nil {
				return
			}
			var req map[string]any
			if err := json.Unmarshal(bytes.TrimSpace(line), &req); err != nil {
				return
			}
			resp, _ := json.Marshal(map[string]any{"mode": "unix-socket", "echo_op": req["op"]})
			_, _ = conn.Write(append(resp, '\n'))
		}
	}()

	mockS3 := newMockS3Server(t, testBucket, testVault)
	t.Setenv("AWS_ACCESS_KEY_ID", "MOCKKEY")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "MOCKSECRET")

	challenge := strings.Repeat("d", 64)
	bootJSON, _ := json.Marshal(bootDoc{V: 1, Vault: testVault, Challenge: challenge})
	mockS3.PutDirect(bootKey(testVault), bootJSON)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		errCh <- runCLI(ctx, []string{
			"--vault", testVault,
			"--issuer", testIssuer,
			"--bucket", testBucket,
			"--region", testRegion,
			"--socket", sockPath,
			"--s3-endpoint", mockS3.URL(),
			"--poll-initial", "10ms",
			"--poll-max", "25ms",
			"--bind-timeout", "5s",
			"--idle-timeout", "5s",
		}, io.Discard)
	}()

	helloRaw := mockS3.WaitForKey(t, helloKey(testVault, hexNonce(challenge)), 5*time.Second)
	var hello helloDoc
	if err := json.Unmarshal(helloRaw, &hello); err != nil {
		t.Fatalf("unmarshal hello: %v", err)
	}
	inEnv := fmt.Sprintf(
		`{"v":1,"vault":%q,"challenge":%q,"relay_nonce":%q,"seq":1,"frame":{"op":"search"}}`,
		testVault, challenge, hello.RelayNonce,
	)
	mockS3.PutDirect(inboundKey(testVault, hexNonce(challenge), hexNonce(hello.RelayNonce), 1), []byte(inEnv))

	outRaw := mockS3.WaitForKey(t, outboundKey(testVault, hexNonce(challenge), hexNonce(hello.RelayNonce), 1), 5*time.Second)
	var out outEnvelope
	if err := json.Unmarshal(outRaw, &out); err != nil {
		t.Fatalf("unmarshal out: %v", err)
	}
	if string(out.Frame) != `{"echo_op":"search","mode":"unix-socket"}` && string(out.Frame) != `{"mode":"unix-socket","echo_op":"search"}` {
		t.Fatalf("unexpected socket reply frame: %s", string(out.Frame))
	}

	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("socket relay returned error on cancel: %v", err)
	}
}

func TestRelayAvoidsStaleMailboxReplayOnRestart(t *testing.T) {
	mockS3 := newMockS3Server(t, testBucket, testVault)
	t.Setenv("AWS_ACCESS_KEY_ID", "MOCKKEY")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "MOCKSECRET")

	staleChallenge := strings.Repeat("e", 64)
	staleRelay := strings.Repeat("f", 64)
	boot1, _ := json.Marshal(bootDoc{V: 1, Vault: testVault, Challenge: staleChallenge})
	mockS3.PutDirect(bootKey(testVault), boot1)
	staleIn := fmt.Sprintf(
		`{"v":1,"vault":%q,"challenge":%q,"relay_nonce":%q,"seq":1,"frame":{"op":"stale-must-not-replay"}}`,
		testVault, staleChallenge, staleRelay,
	)
	mockS3.PutDirect(inboundKey(testVault, hexNonce(staleChallenge), hexNonce(staleRelay), 1), []byte(staleIn))

	var executed atomic.Int64
	backend := &recordingBackend{
		onExchange: func(line []byte) ([]byte, error) {
			executed.Add(1)
			return []byte(`{"replied":true}`), nil
		},
	}

	ep, _ := parseLoopbackEndpoint(mockS3.URL())
	store, err := newS3MailboxStore(s3StoreConfig{
		bucket:           testBucket,
		region:           testRegion,
		vault:            testVault,
		creds:            credentials.NewStaticCredentialsProvider("MOCKKEY", "MOCKSECRET", ""),
		loopback:         &ep,
		maxTotalRequests: 500,
		callTimeout:      5 * time.Second,
	})
	if err != nil {
		t.Fatalf("newS3MailboxStore: %v", err)
	}
	defer store.Close()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	runner := newRelayRunner(relayConfig{
		vault:       testVault,
		bindTimeout: 5 * time.Second,
		idleTimeout: 5 * time.Second,
		pollInitial: 10 * time.Millisecond,
		pollMax:     25 * time.Millisecond,
		bindPollMax: 25 * time.Millisecond,
	}, store, backend)

	errCh := make(chan error, 1)
	go func() {
		errCh <- runner.Run(ctx)
	}()

	staleHelloRaw := mockS3.WaitForKey(t, helloKey(testVault, hexNonce(staleChallenge)), 3*time.Second)
	var staleHello helloDoc
	_ = json.Unmarshal(staleHelloRaw, &staleHello)
	if staleHello.RelayNonce == staleRelay {
		t.Fatal("restarted relay reused stale relay nonce")
	}

	time.Sleep(100 * time.Millisecond)
	if executed.Load() != 0 {
		t.Fatalf("restarted relay replayed %d stale frame(s)", executed.Load())
	}

	freshChallenge := strings.Repeat("9", 64)
	boot2, _ := json.Marshal(bootDoc{V: 1, Vault: testVault, Challenge: freshChallenge})
	mockS3.PutDirect(bootKey(testVault), boot2)

	freshHelloRaw := mockS3.WaitForKey(t, helloKey(testVault, hexNonce(freshChallenge)), 3*time.Second)
	var freshHello helloDoc
	if err := json.Unmarshal(freshHelloRaw, &freshHello); err != nil {
		t.Fatalf("unmarshal fresh hello: %v", err)
	}

	freshIn := fmt.Sprintf(
		`{"v":1,"vault":%q,"challenge":%q,"relay_nonce":%q,"seq":1,"frame":{"op":"fresh"}}`,
		testVault, freshChallenge, freshHello.RelayNonce,
	)
	mockS3.PutDirect(inboundKey(testVault, hexNonce(freshChallenge), hexNonce(freshHello.RelayNonce), 1), []byte(freshIn))

	_ = mockS3.WaitForKey(t, outboundKey(testVault, hexNonce(freshChallenge), hexNonce(freshHello.RelayNonce), 1), 3*time.Second)
	if executed.Load() != 1 {
		t.Fatalf("expected exactly 1 fresh frame execution, got %d", executed.Load())
	}

	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("runner returned error on cancel: %v", err)
	}
}

func TestRelayFailsClosedOnCorruptedObjectAndEarlyChildExit(t *testing.T) {
	mockS3 := newMockS3Server(t, testBucket, testVault)
	challenge := strings.Repeat("5", 64)
	bootJSON, _ := json.Marshal(bootDoc{V: 1, Vault: testVault, Challenge: challenge})
	mockS3.PutDirect(bootKey(testVault), bootJSON)

	expectedPayload := []byte("real-sealed-snapshot-payload")
	tamperedPayload := []byte("evil-sealed-snapshot-payload")
	sum := sha256.Sum256(expectedPayload)
	digest := hex.EncodeToString(sum[:])
	mockS3.PutDirect(objectKeyForVault(testVault, objectDigest(digest)), tamperedPayload)

	var gotCompleteLine atomic.Bool
	backend := &recordingBackend{
		onExchange: func(line []byte) ([]byte, error) {
			if bytes.HasSuffix(line, []byte("\n")) {
				gotCompleteLine.Store(true)
			}
			return []byte(`{"ok":true}`), nil
		},
	}

	ep, _ := parseLoopbackEndpoint(mockS3.URL())
	store, _ := newS3MailboxStore(s3StoreConfig{
		bucket:           testBucket,
		region:           testRegion,
		vault:            testVault,
		creds:            credentials.NewStaticCredentialsProvider("MOCKKEY", "MOCKSECRET", ""),
		loopback:         &ep,
		maxTotalRequests: 200,
		callTimeout:      5 * time.Second,
	})
	defer store.Close()

	runner := newRelayRunner(relayConfig{
		vault:       testVault,
		bindTimeout: 5 * time.Second,
		idleTimeout: 5 * time.Second,
		pollInitial: 10 * time.Millisecond,
		pollMax:     25 * time.Millisecond,
		bindPollMax: 25 * time.Millisecond,
	}, store, backend)

	errCh := make(chan error, 1)
	go func() {
		errCh <- runner.Run(t.Context())
	}()

	helloRaw := mockS3.WaitForKey(t, helloKey(testVault, hexNonce(challenge)), 3*time.Second)
	var hello helloDoc
	_ = json.Unmarshal(helloRaw, &hello)

	inEnv := fmt.Sprintf(
		`{"v":1,"vault":%q,"challenge":%q,"relay_nonce":%q,"seq":1,"frame":{"blob":null},"refs":[{"path":["blob"],"sha256":%q,"size":%d}]}`,
		testVault, challenge, hello.RelayNonce, digest, len(expectedPayload),
	)
	mockS3.PutDirect(inboundKey(testVault, hexNonce(challenge), hexNonce(hello.RelayNonce), 1), []byte(inEnv))

	err := <-errCh
	if err == nil || !strings.Contains(err.Error(), "sha256 mismatch") {
		t.Fatalf("expected sha256 mismatch failure, got %v", err)
	}
	if gotCompleteLine.Load() {
		t.Fatal("corrupted object delivered a complete newline-terminated frame to backend")
	}
	if _, exists := mockS3.GetDirect(outboundKey(testVault, hexNonce(challenge), hexNonce(hello.RelayNonce), 1)); exists {
		t.Fatal("failed exchange wrote an outbound reply")
	}

	crashBin := buildCrashingGuestBinary(t)
	t.Setenv("AWS_ACCESS_KEY_ID", "MOCKKEY")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "MOCKSECRET")
	start := time.Now()
	crashErr := runCLI(t.Context(), []string{
		"--vault", testVault,
		"--issuer", testIssuer,
		"--bucket", testBucket,
		"--region", testRegion,
		"--guest-bin", crashBin,
		"--tmp-dir", t.TempDir(),
		"--s3-endpoint", mockS3.URL(),
		"--bind-timeout", "30s",
		"--idle-timeout", "30s",
	}, io.Discard)
	if crashErr == nil {
		t.Fatal("expected error when child process exits unexpectedly")
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("early child crash took too long to fail closed: %v", time.Since(start))
	}
}

func TestStreamingMemoryBoundedForLargeSnapshot(t *testing.T) {
	const objectSize = 55 << 20
	pattern := make([]byte, 4096)
	for i := range pattern {
		pattern[i] = byte((i*31 + 7) & 0xff)
	}

	hasher := sha256.New()
	for written := 0; written < objectSize; written += len(pattern) {
		n := min(len(pattern), objectSize-written)
		hasher.Write(pattern[:n])
	}
	digest := objectDigest(hex.EncodeToString(hasher.Sum(nil)))

	streamReader := &repeatingReader{pattern: pattern, remaining: objectSize}
	var streamedBytes int64
	sink := countWriter{n: &streamedBytes}

	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)

	n, _, err := streamVerifiedBase64(sink, streamReader, digest, objectSize, make([]byte, streamBufBytes))
	if err != nil {
		t.Fatalf("streamVerifiedBase64 55 MiB failed: %v", err)
	}
	if n != objectSize {
		t.Fatalf("streamed byte count mismatch: got %d want %d", n, objectSize)
	}
	wantB64Len := int64(base64.StdEncoding.EncodedLen(objectSize))
	if streamedBytes != wantB64Len {
		t.Fatalf("base64 output length mismatch: got %d want %d", streamedBytes, wantB64Len)
	}

	runtime.GC()
	runtime.ReadMemStats(&after)
	allocDelta := after.TotalAlloc - before.TotalAlloc
	t.Logf("55 MiB stream: out=%d bytes total_alloc_delta=%d bytes heap_inuse=%d bytes", streamedBytes, allocDelta, after.HeapInuse)
	if allocDelta > 4<<20 {
		t.Fatalf("streaming allocated %d bytes for %d-byte object (expected < 4 MiB)", allocDelta, objectSize)
	}
}

func TestRelayModuleIsolationAndStaticLinuxArm64Build(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go list -deps failed: %v\n%s", err, out)
	}
	for _, dep := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if strings.HasPrefix(dep, "github.com/atomicobject/rhizome/pkg") ||
			strings.HasPrefix(dep, "github.com/atomicobject/rhizome/cmd") ||
			strings.HasPrefix(dep, "github.com/atomicobject/rhizome/internal") {
			t.Fatalf("forbidden root-repo dependency in relay: %s", dep)
		}
	}

	binPath := filepath.Join(t.TempDir(), "relay-linux-arm64")
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags=-s -w", "-o", binPath, ".")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH=arm64", "GOPROXY=off")
	if buildOut, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("linux/arm64 static build failed: %v\n%s", err, buildOut)
	}
	hdr, err := os.ReadFile(binPath)
	if err != nil || len(hdr) < 20 {
		t.Fatalf("read built binary failed: %v", err)
	}
	if string(hdr[0:4]) != "\x7fELF" || hdr[4] != 2 || binary.LittleEndian.Uint16(hdr[18:20]) != 183 {
		t.Fatalf("built binary is not 64-bit little-endian ARM64 ELF")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

type recordingBackend struct {
	onExchange func(line []byte) ([]byte, error)
}

func (b *recordingBackend) Exchange(_ context.Context, writeReq func(io.Writer) error) ([]byte, error) {
	var buf bytes.Buffer
	if err := writeReq(&buf); err != nil {
		return nil, err
	}
	return b.onExchange(buf.Bytes())
}

func (b *recordingBackend) Close() error {
	return nil
}

type repeatingReader struct {
	pattern   []byte
	offset    int
	remaining int
}

func (r *repeatingReader) Read(p []byte) (int, error) {
	if r.remaining <= 0 {
		return 0, io.EOF
	}
	n := min(len(p), r.remaining)
	copied := 0
	for copied < n {
		chunk := copy(p[copied:n], r.pattern[r.offset:])
		copied += chunk
		r.offset = (r.offset + chunk) % len(r.pattern)
	}
	r.remaining -= copied
	return copied, nil
}

type countWriter struct {
	n *int64
}

func (w countWriter) Write(p []byte) (int, error) {
	*w.n += int64(len(p))
	return len(p), nil
}

var _ aws.CredentialsProvider
