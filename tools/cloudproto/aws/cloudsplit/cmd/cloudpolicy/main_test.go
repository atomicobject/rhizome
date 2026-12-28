package main

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/policy"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/store"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/wire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/cloudauth"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/modelcall"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/vaultcatalog"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

type failingDynamo struct{}

func (failingDynamo) PutItem(context.Context, *dynamodb.PutItemInput, ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	return nil, errors.New("dynamodb write unavailable")
}
func (failingDynamo) GetItem(context.Context, *dynamodb.GetItemInput, ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	return &dynamodb.GetItemOutput{}, nil
}
func (failingDynamo) DeleteItem(context.Context, *dynamodb.DeleteItemInput, ...func(*dynamodb.Options)) (*dynamodb.DeleteItemOutput, error) {
	return &dynamodb.DeleteItemOutput{}, nil
}

type okDynamo struct {
	mu    sync.Mutex
	items map[string]map[string]types.AttributeValue
}

func (o *okDynamo) PutItem(_ context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.items == nil {
		o.items = make(map[string]map[string]types.AttributeValue)
	}
	pk := in.Item["pk"].(*types.AttributeValueMemberS).Value
	o.items[pk] = in.Item
	return &dynamodb.PutItemOutput{}, nil
}
func (o *okDynamo) GetItem(_ context.Context, in *dynamodb.GetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	pk := in.Key["pk"].(*types.AttributeValueMemberS).Value
	return &dynamodb.GetItemOutput{Item: o.items[pk]}, nil
}
func (o *okDynamo) DeleteItem(_ context.Context, in *dynamodb.DeleteItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.DeleteItemOutput, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	pk := in.Key["pk"].(*types.AttributeValueMemberS).Value
	delete(o.items, pk)
	return &dynamodb.DeleteItemOutput{}, nil
}

func TestSyncingHandlerQuarantinesTaskOnPersistenceFailure(t *testing.T) {
	dir := t.TempDir()
	catPath := filepath.Join(dir, "vaults", "catalog.sqlite")
	if err := os.MkdirAll(filepath.Dir(catPath), 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := store.NewPolicyStateStore(failingDynamo{}, "policy-state")
	if err != nil {
		t.Fatal(err)
	}
	inner := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = os.WriteFile(catPath, []byte("mutated-catalog"), 0o600)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	fatalCalled := false
	h := newStateSyncGuard(st, dir, func(error) { fatalCalled = true }).Wrap(inner)

	readReq := httptest.NewRequest(http.MethodGet, "https://d1.cloudfront.net/api/me", nil)
	readRec := httptest.NewRecorder()
	h.ServeHTTP(readRec, readReq)
	if readRec.Code != http.StatusOK {
		t.Fatalf("read route before failure returned %d, want 200", readRec.Code)
	}

	req := httptest.NewRequest(http.MethodPost, "https://d1.cloudfront.net/api/vaults", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable || !fatalCalled {
		t.Fatalf("S9 violated: mutating request returned %d (fatal=%v), want 503 + fatal quarantine", rec.Code, fatalCalled)
	}

	for _, path := range []string{"/healthz", "/api/me", "/api/vaults"} {
		method := http.MethodGet
		if path == "/api/vaults" {
			method = http.MethodPost
		}
		qReq := httptest.NewRequest(method, "https://d1.cloudfront.net"+path, nil)
		qRec := httptest.NewRecorder()
		h.ServeHTTP(qRec, qReq)
		if qRec.Code != http.StatusServiceUnavailable {
			t.Fatalf("S9 violated: quarantined handler served %d on %s %s, want 503", qRec.Code, method, path)
		}
	}
}

// TestSyncingHandlerPanicDoesNotLeakReadLock verifies S43.
func TestSyncingHandlerPanicDoesNotLeakReadLock(t *testing.T) {
	dir := t.TempDir()
	st, _ := store.NewPolicyStateStore(&okDynamo{}, "policy-state")
	inner := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/me" {
			panic("simulated read handler panic")
		}
		w.WriteHeader(http.StatusOK)
	})
	h := newStateSyncGuard(st, dir, nil).Wrap(inner)

	// Mimic net/http.Server recovering a handler panic on a local-read route.
	func() {
		defer func() { _ = recover() }()
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "https://d1.cloudfront.net/api/me", nil))
	}()

	// A subsequent mutation and health check must NOT deadlock.
	done := make(chan struct{})
	go func() {
		defer close(done)
		mRec := httptest.NewRecorder()
		h.ServeHTTP(mRec, httptest.NewRequest(http.MethodPost, "https://d1.cloudfront.net/api/vaults", nil))
		if mRec.Code != http.StatusOK {
			t.Errorf("mutation after recovered read panic got %d, want 200", mRec.Code)
		}
		hRec := httptest.NewRecorder()
		h.ServeHTTP(hRec, httptest.NewRequest(http.MethodGet, "https://d1.cloudfront.net/healthz", nil))
		if hRec.Code != http.StatusOK {
			t.Errorf("healthz after recovered read panic got %d, want 200", hRec.Code)
		}
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("S43 violated: recovered read-handler panic leaked RLock and deadlocked subsequent mutation")
	}
}

// S42 test fixtures for in-flight /chat revocation through the real production middleware.
type s42Accounts struct {
	sess cloudauth.Session
}

func (a *s42Accounts) ServeHTTP(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }
func (a *s42Accounts) Session(*http.Request) (cloudauth.Session, error) { return a.sess, nil }

type s42Catalog struct {
	mu      sync.Mutex
	vault   vaultcatalog.Vault
	removed bool
}

func (c *s42Catalog) Repositories(context.Context, string) ([]vaultcatalog.Repository, error) {
	return nil, nil
}
func (c *s42Catalog) Branches(context.Context, string, int64) ([]string, error) { return nil, nil }
func (c *s42Catalog) List(context.Context, string) ([]vaultcatalog.Vault, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.removed {
		return nil, nil
	}
	return []vaultcatalog.Vault{c.vault}, nil
}
func (c *s42Catalog) Add(context.Context, string, int64, string, string) (vaultcatalog.Vault, error) {
	return c.vault, nil
}
func (c *s42Catalog) Get(context.Context, string, string) (vaultcatalog.Vault, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.removed {
		return vaultcatalog.Vault{}, hosted.ErrRemoved
	}
	return c.vault, nil
}
func (c *s42Catalog) Consent(_ context.Context, _, _ string, enabled bool) (vaultcatalog.Vault, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.removed {
		return vaultcatalog.Vault{}, hosted.ErrRemoved
	}
	c.vault.Chat = enabled
	c.vault.Epoch++
	return c.vault, nil
}
func (c *s42Catalog) Remove(context.Context, string, string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.removed = true
	return nil
}

type s42Access struct{}

func (s42Access) CheckAccess(context.Context, string, vaultcatalog.Vault, string) error { return nil }

type s42PausedRouter struct {
	vmSignPriv   *ecdsa.PrivateKey
	gatePub      *ecdh.PublicKey
	bundleDigest string
	assign       wire.ActiveAssignment
	pausedCh     chan struct{}
	releaseCh    chan struct{}
	vmKeys       readerwire.E2ESessionKeys
	e2eSessID    string
}

func (r *s42PausedRouter) E2EPost(_ context.Context, path string, body any, out any) error {
	rawBody, _ := json.Marshal(body)
	if filepath.Base(path) == "handshake" {
		var req struct {
			E2ESessionID   string `json:"e2eSessionId"`
			BrowserNonce   string `json:"browserNonce"`
			BrowserECDHPub string `json:"browserEcdhPub"`
		}
		_ = json.Unmarshal(rawBody, &req)
		bNonceRaw, _ := base64.StdEncoding.DecodeString(req.BrowserNonce)
		bECDH, _ := base64.StdEncoding.DecodeString(req.BrowserECDHPub)
		var bNonce, vmNonce [32]byte
		copy(bNonce[:], bNonceRaw)
		_, _ = rand.Read(vmNonce[:])
		vmECDH, _ := ecdh.P256().GenerateKey(rand.Reader)
		vmSignRaw, _ := readerwire.MarshalP256PublicKeyRaw(&r.vmSignPriv.PublicKey)
		tr := readerwire.E2EHandshakeTranscript(readerwire.E2EHandshakeParams{
			Vault: r.assign.Vault, Revision: r.assign.Revision, Lease: r.assign.Lease,
			Generation: r.assign.Generation, BundleDigest: r.bundleDigest, E2ESessionID: req.E2ESessionID,
			BrowserNonce: bNonce, VMNonce: vmNonce, BrowserECDHPub: bECDH,
			VMECDHPub: vmECDH.PublicKey().Bytes(), VMSignPub: vmSignRaw,
		})
		sig, _ := readerwire.SignP256Raw(r.vmSignPriv, tr)
		bPub, _ := readerwire.ParseP256ECDHPublicKeyRaw(bECDH)
		sh, _ := vmECDH.ECDH(bPub)
		r.vmKeys, _ = readerwire.DeriveE2ESessionKeys(sh, tr)
		r.e2eSessID = req.E2ESessionID
		respRaw, _ := json.Marshal(map[string]any{
			"ok": true, "lease": r.assign.Lease, "session_id": "s1", "e2e_session_id": req.E2ESessionID,
			"vm_nonce":      base64.StdEncoding.EncodeToString(vmNonce[:]),
			"vm_ecdh_pub":   base64.StdEncoding.EncodeToString(vmECDH.PublicKey().Bytes()),
			"vm_sign_pub":   base64.StdEncoding.EncodeToString(vmSignRaw),
			"bundle_digest": r.bundleDigest, "signature": base64.StdEncoding.EncodeToString(sig[:]),
		})
		return json.Unmarshal(respRaw, out)
	}
	// Pause the VM /e2e/request response so consent withdrawal runs concurrently!
	close(r.pausedCh)
	<-r.releaseCh

	var req struct {
		Seq        uint64 `json:"seq"`
		Ciphertext string `json:"ciphertext"`
	}
	_ = json.Unmarshal(rawBody, &req)
	ctRaw, _ := base64.StdEncoding.DecodeString(req.Ciphertext)
	reqAAD := readerwire.E2ERequestAAD(r.assign.Vault, r.assign.Revision, r.assign.Lease, r.assign.Generation, r.e2eSessID, r.bundleDigest, req.Seq)
	plainReq, _ := readerwire.OpenAESGCM(r.vmKeys.B2GKey, readerwire.DeriveE2ENonce(r.vmKeys.B2GIV, readerwire.DirE2EB2G, req.Seq), ctRaw, reqAAD)
	var inner struct {
		Permit readerwire.E2EPermit `json:"permit"`
		Value  string               `json:"value"`
	}
	_ = json.Unmarshal(plainReq, &inner)
	rnRaw, _ := base64.StdEncoding.DecodeString(inner.Permit.RequestNonce)
	var rn [16]byte
	copy(rn[:], rnRaw)
	rd := readerwire.E2ERequestDigest(readerwire.ActionRead, inner.Value, rn)
	respAAD := readerwire.E2EResponseAAD(r.assign.Vault, r.assign.Revision, r.assign.Lease, r.assign.Generation, r.e2eSessID, r.bundleDigest, req.Seq, rd, rn)
	keyAAD := readerwire.E2EResponseKeyAAD(r.assign.Vault, r.assign.Revision, r.assign.Lease, r.assign.Generation, r.e2eSessID, r.bundleDigest, req.Seq, rd, rn)
	bodyJSON, _ := json.Marshal(map[string]any{"ok": true, "body": base64.StdEncoding.EncodeToString([]byte("secret note"))})
	respCT, bwk, _ := readerwire.SealE2EResponseWithWrappedKey(r.vmKeys.G2BKey, r.vmKeys.G2BIV, req.Seq, respAAD, keyAAD, bodyJSON)
	gwk, _ := readerwire.SealForDeliveryGate(r.gatePub, keyAAD, bwk)
	respRaw, _ := json.Marshal(map[string]any{
		"ok": true, "lease": r.assign.Lease, "session_id": "s1", "e2e_session_id": r.e2eSessID,
		"seq": req.Seq, "ciphertext": base64.StdEncoding.EncodeToString(respCT), "wrapped_key": base64.StdEncoding.EncodeToString(gwk),
	})
	return json.Unmarshal(respRaw, out)
}

func (r *s42PausedRouter) SignModelTurn(context.Context, wire.SignModelTurnRequest) ([]byte, error) {
	return nil, errors.New("must not reach SignModelTurn")
}

type s42SpyBroker struct{ calls atomic.Int32 }

func (b *s42SpyBroker) Ask(context.Context, modelcall.Turn, modelcall.SignGuest, func(context.Context) error) (string, error) {
	b.calls.Add(1)
	return "leaked", nil
}

// TestSyncingMiddlewareAllowsConsentWithdrawalDuringInFlightChat verifies S42.
func TestSyncingMiddlewareAllowsConsentWithdrawalDuringInFlightChat(t *testing.T) {
	const (
		origin       = "https://d1.cloudfront.net"
		originSecret = "origin-verify-secret-32chars!!!!!"
		bundleDigest = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
		vaultID      = "v-s42"
	)
	_, policyPriv, _ := ed25519.GenerateKey(rand.Reader)
	modelPub, _, _ := ed25519.GenerateKey(rand.Reader)
	manifestPriv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	vmSignPriv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	gatePriv, _ := ecdh.P256().GenerateKey(rand.Reader)
	vmSignRaw, _ := readerwire.MarshalP256PublicKeyRaw(&vmSignPriv.PublicKey)

	assigns := store.NewMemoryAssignmentStore()
	assign := wire.ActiveAssignment{
		Vault: vaultID, Revision: "rev-1", Lease: "lease-1", Generation: 1, BundleDigest: bundleDigest,
		VMSignPub: base64.StdEncoding.EncodeToString(vmSignRaw), ModelPublicKey: base64.StdEncoding.EncodeToString(modelPub),
	}
	_ = assigns.PutAssignment(context.Background(), assign)

	pausedRtr := &s42PausedRouter{
		vmSignPriv: vmSignPriv, gatePub: gatePriv.PublicKey(), bundleDigest: bundleDigest,
		assign: assign, pausedCh: make(chan struct{}), releaseCh: make(chan struct{}),
	}
	spyBroker := &s42SpyBroker{}
	cat := &s42Catalog{vault: vaultcatalog.Vault{
		ID: vaultID, Name: "S42", Path: "ao/s42", Branch: "main", Chat: true, Epoch: 3, Binding: hosted.Binding{RepoID: 1},
	}}
	sess := cloudauth.Session{
		ID: "sess-1", Subject: "sub-1", Email: "u@atomicobject.com", GitHubID: 9,
		Expires: time.Now().Add(time.Hour), Done: make(chan struct{}),
	}

	st, _ := store.NewPolicyStateStore(&okDynamo{}, "policy-state")
	guard := newStateSyncGuard(st, t.TempDir(), nil)
	polSrv, err := policy.New(policy.Config{
		Origin: origin, OriginVerifySecret: originSecret, BundleDigest: bundleDigest,
		Accounts: &s42Accounts{sess: sess}, Catalog: cat, Access: s42Access{}, Assignments: assigns,
		Model: spyBroker, ModelRouter: pausedRtr,
		BeforeGate: guard.BeforeGate, IsQuarantined: guard.IsQuarantined,
		PolicyPriv: policyPriv, ManifestPriv: manifestPriv, GatePriv: gatePriv,
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(guard.Wrap(polSrv))
	defer ts.Close()

	post := func(path string, body any) *http.Response {
		b, _ := json.Marshal(body)
		req, _ := http.NewRequest(http.MethodPost, ts.URL+path, bytes.NewReader(b))
		req.Host = "d1.cloudfront.net"
		req.Header.Set("CloudFront-Forwarded-Proto", "https")
		req.Header.Set(wire.HeaderOriginVerify, originSecret)
		req.Header.Set("Origin", origin)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Content-Type", "application/json")
		resp, err := ts.Client().Do(req)
		if err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		return resp
	}

	chatStatusCh := make(chan int, 1)
	go func() {
		resp := post("/api/vaults/"+vaultID+"/chat", map[string]any{
			"generation": 1, "handle": "s_0123456789abcdef0123456789abcdef", "question": "Secret?",
		})
		resp.Body.Close()
		chatStatusCh <- resp.StatusCode
	}()

	// Wait until /chat is paused mid-VM-request.
	<-pausedRtr.pausedCh

	// Withdraw consent through the SAME syncing middleware while /chat is paused!
	consentDone := make(chan int, 1)
	go func() {
		resp := post("/api/vaults/"+vaultID+"/consent", map[string]any{"enabled": false})
		resp.Body.Close()
		consentDone <- resp.StatusCode
	}()
	select {
	case code := <-consentDone:
		if code != http.StatusOK {
			t.Fatalf("consent withdrawal returned %d, want 200", code)
		}
	case <-time.After(3 * time.Second):
		close(pausedRtr.releaseCh)
		t.Fatal("S42 violated: consent withdrawal blocked behind in-flight /chat RLock")
	}

	// Now release the VM response -> /chat MUST fail closed with 403 and NEVER invoke broker!
	close(pausedRtr.releaseCh)
	if got := <-chatStatusCh; got != http.StatusForbidden {
		t.Fatalf("S42 violated: /chat after concurrent consent withdrawal returned %d, want 403", got)
	}
	if spyBroker.calls.Load() != 0 {
		t.Fatalf("S42 violated: broker invoked %d times despite consent withdrawal", spyBroker.calls.Load())
	}
}

type pausedAccess struct {
	pausedCh  chan struct{}
	releaseCh chan struct{}
}

func (p *pausedAccess) CheckAccess(context.Context, string, vaultcatalog.Vault, string) error {
	close(p.pausedCh)
	<-p.releaseCh
	return nil
}

// TestPermitIssuanceDeniedWhenVaultRemovedDuringGitHubAuth verifies S46.
func TestPermitIssuanceDeniedWhenVaultRemovedDuringGitHubAuth(t *testing.T) {
	const (
		origin       = "https://d1.cloudfront.net"
		originSecret = "origin-verify-secret-32chars!!!!!"
		bundleDigest = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
		vaultID      = "v-s46"
	)
	_, policyPriv, _ := ed25519.GenerateKey(rand.Reader)
	manifestPriv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	gatePriv, _ := ecdh.P256().GenerateKey(rand.Reader)

	assigns := store.NewMemoryAssignmentStore()
	_ = assigns.PutAssignment(context.Background(), wire.ActiveAssignment{
		Vault: vaultID, Revision: "rev-1", Lease: "lease-1", Generation: 1, BundleDigest: bundleDigest,
	})
	cat := &s42Catalog{vault: vaultcatalog.Vault{
		ID: vaultID, Name: "S46", Path: "ao/s46", Branch: "main", Epoch: 5, Binding: hosted.Binding{RepoID: 2},
	}}
	sess := cloudauth.Session{
		ID: "sess-46", Subject: "sub-46", Email: "u@atomicobject.com", GitHubID: 9,
		Expires: time.Now().Add(time.Hour), Done: make(chan struct{}),
	}

	for _, tc := range []struct {
		name string
		body map[string]any
	}{
		{
			name: "handshake",
			body: map[string]any{"generation": 1, "e2eSessionId": "s46-hs", "op": wire.OuterOpHandshake, "seq": 0},
		},
		{
			name: "request",
			body: map[string]any{
				"generation": 1, "e2eSessionId": "s46-req", "op": readerwire.ActionSearch, "seq": 1,
				"requestDigest": base64.StdEncoding.EncodeToString(make([]byte, 32)),
				"requestNonce":  base64.StdEncoding.EncodeToString(make([]byte, 16)),
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cat.mu.Lock()
			cat.removed = false
			cat.mu.Unlock()
			acc := &pausedAccess{pausedCh: make(chan struct{}), releaseCh: make(chan struct{})}
			st, _ := store.NewPolicyStateStore(&okDynamo{}, "policy-state")
			guard := newStateSyncGuard(st, t.TempDir(), nil)
			polSrv, err := policy.New(policy.Config{
				Origin: origin, OriginVerifySecret: originSecret, BundleDigest: bundleDigest,
				Accounts: &s42Accounts{sess: sess}, Catalog: cat, Access: acc, Assignments: assigns,
				BeforeGate: guard.BeforeGate, IsQuarantined: guard.IsQuarantined,
				PolicyPriv: policyPriv, ManifestPriv: manifestPriv, GatePriv: gatePriv,
			})
			if err != nil {
				t.Fatal(err)
			}
			ts := httptest.NewServer(guard.Wrap(polSrv))
			defer ts.Close()

			post := func(path string, body any) *http.Response {
				b, _ := json.Marshal(body)
				req, _ := http.NewRequest(http.MethodPost, ts.URL+path, bytes.NewReader(b))
				req.Host = "d1.cloudfront.net"
				req.Header.Set("CloudFront-Forwarded-Proto", "https")
				req.Header.Set(wire.HeaderOriginVerify, originSecret)
				req.Header.Set("Origin", origin)
				req.Header.Set("Sec-Fetch-Site", "same-origin")
				req.Header.Set("Content-Type", "application/json")
				resp, err := ts.Client().Do(req)
				if err != nil {
					t.Fatalf("POST %s: %v", path, err)
				}
				return resp
			}

			permCode := make(chan int, 1)
			go func() {
				resp := post("/api/vaults/"+vaultID+"/permit", tc.body)
				resp.Body.Close()
				permCode <- resp.StatusCode
			}()

			<-acc.pausedCh
			remResp := post("/api/vaults/"+vaultID+"/remove", map[string]any{})
			remResp.Body.Close()
			if remResp.StatusCode != http.StatusOK {
				close(acc.releaseCh)
				t.Fatalf("remove returned %d, want 200", remResp.StatusCode)
			}
			close(acc.releaseCh)

			if code := <-permCode; code != http.StatusNotFound && code != http.StatusForbidden {
				t.Fatalf("S46 violated: %s permit issued (%d) after completed vault removal", tc.name, code)
			}
		})
	}
}

func testValidP256PEM(t *testing.T) string {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}))
}

// TestLoadConfigRejectsAllInlineSecretsInDeployedSSMConfig verifies S38 & S45.
func TestLoadConfigRejectsAllInlineSecretsInDeployedSSMConfig(t *testing.T) {
	seed := base64.StdEncoding.EncodeToString(make([]byte, 32))
	pemKey := testValidP256PEM(t)

	// Valid baseline: secrets supplied ONLY via env vars, non-secret config in RHIZOME_CLOUD_POLICY_CONFIG.
	baseCfg := map[string]any{
		"origin":            "https://d1.cloudfront.net",
		"assignments_table": "assignments",
		"bundle_digest":     "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
	}
	t.Setenv("MASTER_KEY_B64", seed)
	t.Setenv("POLICY_SEED_B64", seed)
	t.Setenv("MANIFEST_KEY_PEM", pemKey)
	t.Setenv("DELIVERY_GATE_KEY_PEM", pemKey)
	t.Setenv("ORIGIN_VERIFY_SECRET", "env-ov")
	t.Setenv("INTERNAL_AUTH_SECRET", "env-internal")

	idp := newTestIDP(t)
	t.Setenv("GOOGLE_CLIENT_SECRET", "")
	t.Setenv("WORKSPACE_AUTH", "saml")
	t.Setenv("RHIZOME_CLOUD_SAML_METADATA_XML", idp.metadata)
	t.Run("legacy OIDC and no fallback", func(t *testing.T) {
		if err := os.Unsetenv("RHIZOME_CLOUD_SAML_METADATA_XML"); err != nil {
			t.Fatal(err)
		}
		defer os.Setenv("RHIZOME_CLOUD_SAML_METADATA_XML", idp.metadata)
		t.Setenv("GOOGLE_CLIENT_SECRET", "fixture")
		t.Setenv("RHIZOME_CLOUD_POLICY_CONFIG", `{"origin":"https://d1.cloudfront.net","assignments_table":"assignments","bundle_digest":"digest","google_client_id":"legacy"}`)
		if _, err := loadConfig(""); err == nil {
			t.Fatal("SAML fell back to OIDC")
		}
		for _, mode := range []string{"", "oidc"} {
			t.Setenv("WORKSPACE_AUTH", mode)
			if cfg, err := loadConfig(""); err != nil || cfg.saml != nil {
				t.Fatalf("legacy OIDC mode %q failed: %v", mode, err)
			}
		}
	})
	baseRaw, _ := json.Marshal(baseCfg)
	t.Setenv("RHIZOME_CLOUD_POLICY_CONFIG", string(baseRaw))
	if _, err := loadConfig(""); err != nil {
		t.Fatalf("baseline valid env config failed: %v", err)
	}

	for _, metadata := range []string{"", "not XML", "<EntityDescriptor/>",
		strings.ReplaceAll(idp.metadata, "accounts.google.com", "other.example"),
		strings.ReplaceAll(idp.metadata, "HTTP-Redirect", "HTTP-POST"),
		strings.ReplaceAll(idp.metadata, "signing", "encryption"),
	} {
		t.Setenv("RHIZOME_CLOUD_SAML_METADATA_XML", metadata)
		if _, err := loadConfig(""); !errors.Is(err, errMetadata) {
			t.Fatalf("expected closed SAML configuration, got %v", err)
		}
	}
	t.Setenv("RHIZOME_CLOUD_SAML_METADATA_XML", idp.metadata)

	prohibited := map[string]string{
		"saml_metadata_xml":     idp.metadata,
		"google_client_id":      "old-oidc-client",
		"broker_seed_b64":       seed,
		"policy_seed_b64":       seed,
		"master_key_b64":        seed,
		"manifest_key_pem":      pemKey,
		"delivery_gate_key_pem": pemKey,
		"github_app_key_pem":    pemKey,
		"google_client_secret":  "secret",
		"github_client_secret":  "secret",
		"internal_auth_secret":  "shared-internal",
		"origin_verify_secret":  "shared-ov",
	}
	for field, val := range prohibited {
		bad := map[string]any{
			"origin":            "https://d1.cloudfront.net",
			"assignments_table": "assignments",
			"bundle_digest":     "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
			field:               val,
		}
		raw, _ := json.Marshal(bad)
		t.Setenv("RHIZOME_CLOUD_POLICY_CONFIG", string(raw))
		if _, err := loadConfig(""); err == nil {
			t.Fatalf("S45 violated: loadConfig accepted prohibited inline field %q in RHIZOME_CLOUD_POLICY_CONFIG", field)
		}
	}
}
