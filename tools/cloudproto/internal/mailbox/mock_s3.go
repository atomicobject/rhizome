package mailbox

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	MockBucket      = "rhizome-mailbox-mock"
	MockRegion      = "us-east-1"
	DriverAccessKey = "DRIVERACCESSKEY00001"
	DriverSecretKey = "driver-secret-key-not-real-00001"
	RelayAccessKey  = "RELAYACCESSKEY000002"
	RelaySecretKey  = "relay-secret-key-not-real-000002"
)

type ForbiddenOp struct {
	Role   string
	Method string
	Key    string
}

type StrictMockS3 struct {
	bucket      string
	vault       string
	listener    net.Listener
	server      *http.Server
	port        int
	endpointURL string

	mu             sync.Mutex
	objects        map[string][]byte
	putCounts      map[string]int
	getCounts      map[string]int
	forbiddenOps   []ForbiddenOp
	forceErrorCode string
	closed         bool
}

func NewStrictMockS3(bucket, vault string) (*StrictMockS3, error) {
	if err := ValidateBucket(bucket); err != nil {
		return nil, err
	}
	if err := ValidateVault(vault); err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("mailbox: listen mock S3: %w", err)
	}
	tcpAddr := ln.Addr().(*net.TCPAddr)
	m := &StrictMockS3{
		bucket:      bucket,
		vault:       vault,
		listener:    ln,
		port:        tcpAddr.Port,
		endpointURL: fmt.Sprintf("http://127.0.0.1:%d", tcpAddr.Port),
		objects:     make(map[string][]byte),
		putCounts:   make(map[string]int),
		getCounts:   make(map[string]int),
	}
	m.server = &http.Server{
		Handler:           http.HandlerFunc(m.serveHTTP),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		_ = m.server.Serve(ln)
	}()
	return m, nil
}

func (m *StrictMockS3) Bucket() string      { return m.bucket }
func (m *StrictMockS3) Vault() string       { return m.vault }
func (m *StrictMockS3) Port() int           { return m.port }
func (m *StrictMockS3) EndpointURL() string { return m.endpointURL }

func (m *StrictMockS3) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	m.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := m.server.Shutdown(ctx)
	if err != nil {
		_ = m.server.Close()
	}
	return err
}

func (m *StrictMockS3) PutDirect(key string, data []byte) {
	cp := append([]byte(nil), data...)
	m.mu.Lock()
	m.objects[key] = cp
	m.mu.Unlock()
}

func (m *StrictMockS3) GetDirect(key string) ([]byte, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	val, ok := m.objects[key]
	if !ok {
		return nil, false
	}
	return append([]byte(nil), val...), true
}

func (m *StrictMockS3) SnapshotKeys() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	keys := make([]string, 0, len(m.objects))
	for k := range m.objects {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (m *StrictMockS3) PutCount(key string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.putCounts[key]
}

func (m *StrictMockS3) GetCount(key string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.getCounts[key]
}

func (m *StrictMockS3) ForbiddenOps() []ForbiddenOp {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ForbiddenOp, len(m.forbiddenOps))
	copy(out, m.forbiddenOps)
	return out
}

func (m *StrictMockS3) SetForcedErrorCode(code string) {
	m.mu.Lock()
	m.forceErrorCode = code
	m.mu.Unlock()
}

func (m *StrictMockS3) serveHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		m.handleGet(w, r)
	case http.MethodPut:
		m.handlePut(w, r)
	default:
		m.reject(w, callerRole(r), r.Method, r.URL.RequestURI(), http.StatusForbidden, "AccessDenied")
	}
}

func (m *StrictMockS3) handleGet(w http.ResponseWriter, r *http.Request) {
	role := callerRole(r)
	bucket, key := parseBucketKey(r.URL.Path)

	m.mu.Lock()
	forced := m.forceErrorCode
	m.mu.Unlock()
	if forced != "" {
		writeXMLResponse(w, http.StatusForbidden, forced)
		return
	}
	if role == "unknown" {
		m.reject(w, role, r.Method, key, http.StatusForbidden, "InvalidAccessKeyId")
		return
	}
	if bucket != m.bucket || key == "" || !queryAllowed(r, "GetObject") {
		target := key
		if target == "" {
			target = r.URL.RequestURI()
		}
		m.reject(w, role, r.Method, target, http.StatusForbidden, "AccessDenied")
		return
	}

	if role == "relay" {
		allowed := strings.HasPrefix(key, "objects/"+m.vault+"/") ||
			strings.HasPrefix(key, "mail/"+m.vault+"/in/")
		if !allowed {
			m.reject(w, role, r.Method, key, http.StatusForbidden, "AccessDenied")
			return
		}
	} else {
		if !strings.HasPrefix(key, "mail/"+m.vault+"/out/") {
			m.reject(w, role, r.Method, key, http.StatusForbidden, "AccessDenied")
			return
		}
	}

	m.mu.Lock()
	m.getCounts[key]++
	data, ok := m.objects[key]
	m.mu.Unlock()

	if !ok {
		if role == "relay" {
			// Relay role lacks s3:ListBucket, so S3 returns 403 AccessDenied for absent keys.
			writeXMLResponse(w, http.StatusForbidden, "AccessDenied")
			return
		}
		writeXMLResponse(w, http.StatusNotFound, "NoSuchKey")
		return
	}
	writeRawResponse(w, http.StatusOK, "application/octet-stream", data, false)
}

func (m *StrictMockS3) handlePut(w http.ResponseWriter, r *http.Request) {
	role := callerRole(r)
	bucket, key := parseBucketKey(r.URL.Path)

	body, err := io.ReadAll(io.LimitReader(r.Body, MaxObjectBytes+1))
	if err != nil {
		writeXMLResponse(w, http.StatusBadRequest, "IncompleteBody")
		return
	}
	if len(body) > MaxObjectBytes {
		writeXMLResponse(w, http.StatusBadRequest, "EntityTooLarge")
		return
	}

	m.mu.Lock()
	forced := m.forceErrorCode
	m.mu.Unlock()
	if forced != "" {
		writeXMLResponse(w, http.StatusForbidden, forced)
		return
	}
	if role == "unknown" {
		m.reject(w, role, r.Method, key, http.StatusForbidden, "InvalidAccessKeyId")
		return
	}
	if bucket != m.bucket || key == "" || !queryAllowed(r, "PutObject") {
		target := key
		if target == "" {
			target = r.URL.RequestURI()
		}
		m.reject(w, role, r.Method, target, http.StatusForbidden, "AccessDenied")
		return
	}

	if role == "relay" {
		if !strings.HasPrefix(key, "mail/"+m.vault+"/out/") {
			m.reject(w, role, r.Method, key, http.StatusForbidden, "AccessDenied")
			return
		}
	} else {
		allowed := strings.HasPrefix(key, "objects/"+m.vault+"/") ||
			strings.HasPrefix(key, "mail/"+m.vault+"/in/")
		if !allowed {
			m.reject(w, role, r.Method, key, http.StatusForbidden, "AccessDenied")
			return
		}
	}

	m.mu.Lock()
	m.putCounts[key]++
	m.objects[key] = body
	m.mu.Unlock()
	writeRawResponse(w, http.StatusOK, "application/octet-stream", nil, true)
}

func (m *StrictMockS3) reject(w http.ResponseWriter, role, method, key string, status int, code string) {
	m.mu.Lock()
	m.forbiddenOps = append(m.forbiddenOps, ForbiddenOp{
		Role:   role,
		Method: method,
		Key:    key,
	})
	m.mu.Unlock()
	writeXMLResponse(w, status, code)
}

func callerRole(r *http.Request) string {
	auth := r.Header.Get("Authorization")
	if strings.Contains(auth, "Credential="+RelayAccessKey+"/") {
		return "relay"
	}
	if strings.Contains(auth, "Credential="+DriverAccessKey+"/") {
		return "driver"
	}
	return "unknown"
}

func parseBucketKey(rawPath string) (string, string) {
	trimmed := strings.TrimPrefix(rawPath, "/")
	idx := strings.IndexByte(trimmed, '/')
	if idx < 0 {
		return trimmed, ""
	}
	return trimmed[:idx], trimmed[idx+1:]
}

func queryAllowed(r *http.Request, allowedXID string) bool {
	if r.URL.RawQuery == "" {
		return true
	}
	q := r.URL.Query()
	if len(q) != 1 {
		return false
	}
	vals, ok := q["x-id"]
	return ok && len(vals) == 1 && vals[0] == allowedXID
}

func writeXMLResponse(w http.ResponseWriter, status int, code string) {
	body := fmt.Sprintf(
		`<?xml version="1.0" encoding="UTF-8"?><Error><Code>%s</Code><Message>%s</Message></Error>`,
		code,
		code,
	)
	writeRawResponse(w, status, "application/xml", []byte(body), false)
}

func writeRawResponse(w http.ResponseWriter, status int, contentType string, body []byte, withETag bool) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	if withETag && status == http.StatusOK {
		w.Header().Set("ETag", `"mock-etag"`)
	}
	w.WriteHeader(status)
	if len(body) > 0 {
		_, _ = w.Write(body)
	}
}
