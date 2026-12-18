package cloudsplit_test

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/policy"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/publisher"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/router"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/rpc"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/store"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/wire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/cloudauth"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/confidential"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/controlplane"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerclient"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/vaultcatalog"
)

// inProcTestRecipient implements confidential.PooledRecipient in memory for offline tests.
type inProcTestRecipient struct {
	key  *rsa.PrivateKey
	spki []byte
}

func newInProcTestRecipient(t *testing.T) *inProcTestRecipient {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	spki, err := x509.MarshalPKIXPublicKey(&k.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return &inProcTestRecipient{key: k, spki: spki}
}

func (r *inProcTestRecipient) Prepare(context.Context) ([]byte, error) {
	return append([]byte(nil), r.spki...), nil
}

func (r *inProcTestRecipient) Bind(context.Context, string, string) error { return nil }

func (r *inProcTestRecipient) Attest(_ context.Context, nonce [32]byte) ([]byte, []byte, error) {
	doc, err := json.Marshal(map[string]any{
		"nonce":      base64.StdEncoding.EncodeToString(nonce[:]),
		"public_key": base64.StdEncoding.EncodeToString(r.spki),
	})
	return doc, append([]byte(nil), r.spki...), err
}

func (r *inProcTestRecipient) Unwrap(_ context.Context, env []byte) ([32]byte, error) {
	var out [32]byte
	plain, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, r.key, env, nil)
	if err != nil || len(plain) != 32 {
		return out, hosted.ErrDenied
	}
	copy(out[:], plain)
	return out, nil
}

func (r *inProcTestRecipient) Close() error { return nil }

type memEnvelopes struct {
	mu      sync.Mutex
	deks    map[string][32]byte
	pubKeys map[string]*rsa.PublicKey
}

func newMemEnvelopes() *memEnvelopes {
	return &memEnvelopes{
		deks:    make(map[string][32]byte),
		pubKeys: make(map[string]*rsa.PublicKey),
	}
}

func (m *memEnvelopes) RegisterRevision(_ context.Context, vault, revision string, dek [32]byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.deks[vault+"|"+revision] = dek
	return nil
}

func (m *memEnvelopes) Attest(_ context.Context, vault, revision string, attestNonce, document, publicKey []byte) error {
	var parsed struct {
		Nonce     string `json:"nonce"`
		PublicKey string `json:"public_key"`
	}
	if err := json.Unmarshal(document, &parsed); err != nil {
		return hosted.ErrDenied
	}
	gotNonce, err := base64.StdEncoding.DecodeString(parsed.Nonce)
	if err != nil || !bytes.Equal(gotNonce, attestNonce) {
		return hosted.ErrDenied
	}
	pub, err := x509.ParsePKIXPublicKey(publicKey)
	if err != nil {
		return hosted.ErrDenied
	}
	rsaPub, ok := pub.(*rsa.PublicKey)
	if !ok {
		return hosted.ErrDenied
	}
	m.mu.Lock()
	m.pubKeys[vault+"|"+revision] = rsaPub
	m.mu.Unlock()
	return nil
}

func (m *memEnvelopes) Wrap(_ context.Context, vault, revision string, _ []byte, secret []byte) ([]byte, error) {
	m.mu.Lock()
	pub := m.pubKeys[vault+"|"+revision]
	dek, ok := m.deks[vault+"|"+revision]
	m.mu.Unlock()
	if pub == nil || !ok {
		return nil, hosted.ErrDenied
	}
	plain := secret
	if len(plain) == 0 {
		plain = dek[:]
	}
	return rsa.EncryptOAEP(sha256.New(), rand.Reader, pub, plain, nil)
}

type memObjects struct {
	mu   sync.RWMutex
	data map[string][]byte
}

func (m *memObjects) PutCiphertext(_ context.Context, key string, ct []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.data[key] = append([]byte(nil), ct...)
	return nil
}

func (m *memObjects) GetCiphertext(_ context.Context, key string) ([]byte, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	b, ok := m.data[key]
	if !ok {
		return nil, store.ErrNotFound
	}
	return append([]byte(nil), b...), nil
}

type fakeAccounts struct {
	mu      sync.Mutex
	session cloudauth.Session
	cancel  context.CancelFunc
	active  bool
}

func newFakeAccounts(subject, email, login string) *fakeAccounts {
	ctx, cancel := context.WithCancel(context.Background())
	return &fakeAccounts{
		active: true,
		cancel: cancel,
		session: cloudauth.Session{
			Subject:  subject,
			ID:       "sess-1",
			Email:    email,
			Login:    login,
			GitHubID: 42,
			Expires:  time.Now().Add(time.Hour),
			Done:     ctx.Done(),
		},
	}
}

func (f *fakeAccounts) Session(_ *http.Request) (cloudauth.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.active {
		return cloudauth.Session{}, hosted.ErrDenied
	}
	return f.session, nil
}

func (f *fakeAccounts) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/auth/logout" && r.Method == http.MethodPost {
		f.mu.Lock()
		f.active = false
		f.cancel()
		f.mu.Unlock()
		w.WriteHeader(http.StatusSeeOther)
		return
	}
	w.WriteHeader(http.StatusNotFound)
}

type fakeCatalog struct {
	vault vaultcatalog.Vault
}

func (f fakeCatalog) Repositories(context.Context, string) ([]vaultcatalog.Repository, error) {
	return nil, nil
}
func (f fakeCatalog) Branches(context.Context, string, int64) ([]string, error) { return nil, nil }
func (f fakeCatalog) List(context.Context, string) ([]vaultcatalog.Vault, error) {
	return []vaultcatalog.Vault{f.vault}, nil
}
func (f fakeCatalog) Add(context.Context, string, int64, string, string) (vaultcatalog.Vault, error) {
	return f.vault, nil
}
func (f fakeCatalog) Get(_ context.Context, _ string, id string) (vaultcatalog.Vault, error) {
	if id != f.vault.ID {
		return vaultcatalog.Vault{}, hosted.ErrRemoved
	}
	return f.vault, nil
}
func (f fakeCatalog) Consent(context.Context, string, string, bool) (vaultcatalog.Vault, error) {
	return f.vault, nil
}
func (f fakeCatalog) Remove(context.Context, string, string) error { return nil }

type toggleAccess struct {
	mu          sync.Mutex
	allowed     bool
	deniedRev   string
	checkedRevs []string
}

func (a *toggleAccess) CheckAccess(_ context.Context, _ string, _ vaultcatalog.Vault, revision string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.checkedRevs = append(a.checkedRevs, revision)
	if !a.allowed || (a.deniedRev != "" && revision == a.deniedRev) {
		return hosted.ErrDenied
	}
	return nil
}

type singleGuestPool struct {
	t         *testing.T
	issuerPub ed25519.PublicKey
	policyPub ed25519.PublicKey
	gatePub   *ecdh.PublicKey
	bundle    string
	remote    readerclient.TranscriptSigner
}

type singleClaim struct {
	guest  hosted.Guest
	cancel context.CancelFunc
	done   chan struct{}
}

func (c *singleClaim) Guest() hosted.Guest { return c.guest }
func (c *singleClaim) HostID() string      { return "host-test-1" }
func (c *singleClaim) Healthy() bool       { return c.guest.Alive() }
func (c *singleClaim) Activate(commit func() error) error {
	if commit != nil {
		return commit()
	}
	return nil
}
func (c *singleClaim) Release() error {
	err := c.guest.Close()
	c.cancel()
	<-c.done
	return err
}

func (p *singleGuestPool) Acquire(ctx context.Context, _ string, _ bool) (hosted.Claim, error) {
	cConn, gConn := net.Pipe()
	rec := newInProcTestRecipient(p.t)
	pg, err := confidential.NewPooledGuest(confidential.PooledGuestConfig{
		Issuer:             p.issuerPub,
		PolicySigner:       p.policyPub,
		DeliveryGatePubKey: p.gatePub,
		BundleDigest:       p.bundle,
		Recipient:          rec,
		TmpDir:             p.t.TempDir(),
		VerifyScratch:      func(string) error { return nil },
	})
	if err != nil {
		return nil, err
	}
	gCtx, gCancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = pg.ServeStdio(gCtx, gConn, gConn)
		_ = gConn.Close()
		_ = pg.Close()
	}()
	client, err := readerclient.NewWithRemoteIssuer(ctx, cConn, p.remote)
	if err != nil {
		gCancel()
		_ = cConn.Close()
		_ = gConn.Close()
		<-done
		return nil, err
	}
	return &singleClaim{guest: client, cancel: gCancel, done: done}, nil
}

func (p *singleGuestPool) Maintain(context.Context) ([]string, error) {
	return nil, nil
}
func (p *singleGuestPool) Close() error { return nil }

func resolveRootCLI(t *testing.T) string {
	t.Helper()
	if p := strings.TrimSpace(os.Getenv("RZM_CLOUDPROTO_CLI")); p != "" {
		return p
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "rzm-cli")
	cmd := exec.Command("go", "build", "-mod=vendor", "-tags", "fts5", "-o", out, ".")
	cmd.Dir = repoRoot
	if raw, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build root rzm-cli: %v\n%s", err, string(raw))
	}
	return out
}

func TestSplitAuthoritiesE2EConfidentialityAndAtomicRevocation(t *testing.T) {
	const (
		origin         = "https://d123456.cloudfront.net"
		originSecret   = "cf-origin-verify-secret-32-chars-minimum"
		internalSecret = "internal-vpc-rpc-secret-32-chars-minimum"
		runID          = "rzm-0123456789ab"
		vaultID        = "vault-ao-1"
		revision       = "rev-1"
		bundleDigest   = "sha256:abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	)

	// Separate cryptographic authorities (each service receives only its own keys).
	issuerPub, issuerPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	policyPub, policyPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	manifestPriv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	gatePriv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	assignments := store.NewMemoryAssignmentStore()
	objects := &memObjects{data: make(map[string][]byte)}
	envelopes := newMemEnvelopes()

	// 1. Start cloudpublisher (Key Issuer + Publisher).
	pubSrv, err := publisher.New(publisher.Config{
		Run:                runID,
		BundleDigest:       bundleDigest,
		InternalAuthSecret: internalSecret,
		IssuerPriv:         issuerPriv,
		Assignments:        assignments,
		Envelopes:          envelopes,
		Objects:            objects,
	})
	if err != nil {
		t.Fatal(err)
	}
	pubHTTP := httptest.NewServer(pubSrv)
	defer pubHTTP.Close()

	// Build and publish a real sealed SQLite snapshot.
	cli := resolveRootCLI(t)
	snapKey, snapCT, err := snapshot.Build(context.Background(), cli, vaultID, revision, 4)
	if err != nil {
		t.Fatalf("snapshot.Build: %v", err)
	}
	probeQuery, expectedBody := snapshot.Fixture(vaultID, revision, 0)
	if _, err := pubSrv.PublishRevision(context.Background(), vaultID, revision, 1, snapKey, snapCT); err != nil {
		t.Fatalf("PublishRevision: %v", err)
	}

	// 2. Start cloudrouter (Untrusted Router — holds ONLY policyPub + HTTP RPC to cloudpublisher).
	issuerClient := &rpc.IssuerClient{BaseURL: pubHTTP.URL, Secret: internalSecret, HTTP: pubHTTP.Client()}
	pool := &singleGuestPool{
		t:         t,
		issuerPub: issuerPub,
		policyPub: policyPub,
		gatePub:   gatePriv.PublicKey(),
		bundle:    bundleDigest,
		remote:    issuerClient,
	}
	routerSrv, err := router.New(router.Config{
		Origin:             origin,
		OriginVerifySecret: originSecret,
		InternalAuthSecret: internalSecret,
		Run:                runID,
		PolicyPub:          policyPub,
		Pool:               pool,
		Assignments:        assignments,
		Objects:            objects,
		Issuer:             issuerClient,
		Limits: controlplane.RouterLimits{
			MaxConcurrentPerParticle:        4,
			MaxCiphertextBytes:              256 << 10,
			MaxBytesPerSecPerParticle:       2 << 20,
			MaxRequestsPerWindowPerParticle: 16,
			RateWindow:                      time.Second,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	routerSrv.EnableObservation()
	defer routerSrv.Close()
	routerHTTP := httptest.NewServer(routerSrv)
	defer routerHTTP.Close()

	// 3. Start cloudpolicy (Auth + Policy + DeliveryGate).
	accounts := newFakeAccounts("google-sub-drew", "drew@atomicobject.com", "dcolthorp")
	access := &toggleAccess{allowed: true}
	policySrv, err := policy.New(policy.Config{
		Origin:             origin,
		OriginVerifySecret: originSecret,
		BundleDigest:       bundleDigest,
		Accounts:           accounts,
		Catalog:            fakeCatalog{vault: vaultcatalog.Vault{ID: vaultID, Name: "AO KB"}},
		Access:             access,
		Assignments:        assignments,
		Ensurer:            &rpc.RouterClient{BaseURL: routerHTTP.URL, Secret: internalSecret, HTTP: routerHTTP.Client()},
		PolicyPriv:         policyPriv,
		ManifestPriv:       manifestPriv,
		GatePriv:           gatePriv,
	})
	if err != nil {
		t.Fatal(err)
	}
	policyHTTP := httptest.NewServer(policySrv)
	defer policyHTTP.Close()

	doCloudFront := func(baseURL, method, path string, body any) *http.Response {
		t.Helper()
		var reader *bytes.Reader
		if body != nil {
			raw, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			reader = bytes.NewReader(raw)
		} else {
			reader = bytes.NewReader(nil)
		}
		req, err := http.NewRequest(method, baseURL+path, reader)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = "d123456.cloudfront.net"
		req.Header.Set("X-Forwarded-Proto", "https")
		req.Header.Set(wire.HeaderOriginVerify, originSecret)
		req.Header.Set("Origin", origin)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		return resp
	}

	// Step A: Fetch status from cloudpolicy -> wakes Nitro VM via cloudrouter -> cloudpublisher Key Issuer.
	resp := doCloudFront(policyHTTP.URL, http.MethodGet, "/api/vaults/"+vaultID+"/status", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status returned %d", resp.StatusCode)
	}
	var statusPayload struct {
		Ready      bool                          `json:"ready"`
		Generation uint64                        `json:"generation"`
		Revision   string                        `json:"revision"`
		Manifest   readerwire.E2EReleaseManifest `json:"manifest"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&statusPayload); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if !statusPayload.Ready || statusPayload.Generation != 1 || statusPayload.Revision != revision {
		t.Fatalf("unexpected status: %+v", statusPayload)
	}
	if err := readerwire.VerifyE2EReleaseManifest(&manifestPriv.PublicKey, statusPayload.Manifest); err != nil {
		t.Fatalf("manifest verification failed: %v", err)
	}

	// Step B: Browser gets handshake OuterPermit from cloudpolicy and performs E2E handshake through cloudrouter.
	const e2eSessID = "browser-e2e-1"
	browserECDH, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var browserNonce [32]byte
	_, _ = rand.Read(browserNonce[:])

	resp = doCloudFront(policyHTTP.URL, http.MethodPost, "/api/vaults/"+vaultID+"/permit", map[string]any{
		"generation":   statusPayload.Generation,
		"e2eSessionId": e2eSessID,
		"op":           wire.OuterOpHandshake,
		"seq":          0,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("handshake permit returned %d", resp.StatusCode)
	}
	var hsPermit struct {
		OuterPermit wire.OuterPermit `json:"outerPermit"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&hsPermit); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	resp = doCloudFront(routerHTTP.URL, http.MethodPost, "/api/vaults/"+vaultID+"/e2e/handshake", map[string]any{
		"outerPermit":    hsPermit.OuterPermit,
		"e2eSessionId":   e2eSessID,
		"browserNonce":   base64.StdEncoding.EncodeToString(browserNonce[:]),
		"browserEcdhPub": base64.StdEncoding.EncodeToString(browserECDH.PublicKey().Bytes()),
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("router handshake returned %d", resp.StatusCode)
	}
	var hsResp struct {
		VMNonce      string `json:"vm_nonce"`
		VMECDHPub    string `json:"vm_ecdh_pub"`
		VMSignPub    string `json:"vm_sign_pub"`
		BundleDigest string `json:"bundle_digest"`
		Signature    string `json:"signature"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&hsResp); err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()

	// Browser verifies VM signature against attested manifest key and derives E2E traffic keys.
	if hsResp.VMSignPub != statusPayload.Manifest.VMSignPub || hsResp.BundleDigest != bundleDigest {
		t.Fatalf("handshake identity mismatch vs signed manifest")
	}
	vmNonceRaw, _ := base64.StdEncoding.DecodeString(hsResp.VMNonce)
	vmECDHRaw, _ := base64.StdEncoding.DecodeString(hsResp.VMECDHPub)
	vmSignRaw, _ := base64.StdEncoding.DecodeString(hsResp.VMSignPub)
	hsSigRaw, _ := base64.StdEncoding.DecodeString(hsResp.Signature)
	var vmNonce [32]byte
	copy(vmNonce[:], vmNonceRaw)
	hsTranscript := readerwire.E2EHandshakeTranscript(readerwire.E2EHandshakeParams{
		Vault:          statusPayload.Manifest.Vault,
		Revision:       statusPayload.Manifest.Revision,
		Lease:          statusPayload.Manifest.Lease,
		Generation:     statusPayload.Manifest.Generation,
		BundleDigest:   bundleDigest,
		E2ESessionID:   e2eSessID,
		BrowserNonce:   browserNonce,
		VMNonce:        vmNonce,
		BrowserECDHPub: browserECDH.PublicKey().Bytes(),
		VMECDHPub:      vmECDHRaw,
		VMSignPub:      vmSignRaw,
	})
	vmSignPub, err := readerwire.ParseP256PublicKeyRaw(vmSignRaw)
	if err != nil || !readerwire.VerifyP256Raw(vmSignPub, hsTranscript, hsSigRaw) {
		t.Fatal("VM handshake signature failed verification")
	}
	vmECDHPub, err := readerwire.ParseP256ECDHPublicKeyRaw(vmECDHRaw)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := browserECDH.ECDH(vmECDHPub)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := readerwire.DeriveE2ESessionKeys(shared, hsTranscript)
	if err != nil {
		t.Fatal(err)
	}

	// Helper to run an E2E encrypted operation through Policy -> Router -> VM -> DeliveryGate.
	runE2EOp := func(seq uint64, op, value string) ([]byte, wire.OuterPermit, string, [32]byte, [16]byte) {
		t.Helper()
		var reqNonce [16]byte
		_, _ = rand.Read(reqNonce[:])
		reqDigest := readerwire.E2ERequestDigest(op, value, reqNonce)

		pResp := doCloudFront(policyHTTP.URL, http.MethodPost, "/api/vaults/"+vaultID+"/permit", map[string]any{
			"generation":    statusPayload.Generation,
			"e2eSessionId":  e2eSessID,
			"op":            op,
			"seq":           seq,
			"requestDigest": base64.StdEncoding.EncodeToString(reqDigest[:]),
			"requestNonce":  base64.StdEncoding.EncodeToString(reqNonce[:]),
		})
		if pResp.StatusCode != http.StatusOK {
			t.Fatalf("permit(%s) returned %d", op, pResp.StatusCode)
		}
		var permits struct {
			OuterPermit wire.OuterPermit     `json:"outerPermit"`
			InnerPermit readerwire.E2EPermit `json:"innerPermit"`
		}
		if err := json.NewDecoder(pResp.Body).Decode(&permits); err != nil {
			t.Fatal(err)
		}
		_ = pResp.Body.Close()

		inner, _ := json.Marshal(map[string]any{
			"permit":        permits.InnerPermit,
			"value":         value,
			"seal_response": true,
		})
		sealedReq, err := readerwire.SealAESGCM(
			keys.B2GKey,
			readerwire.DeriveE2ENonce(keys.B2GIV, readerwire.DirE2EB2G, seq),
			inner,
			readerwire.E2ERequestAAD(vaultID, revision, statusPayload.Manifest.Lease, statusPayload.Generation, e2eSessID, bundleDigest, seq),
		)
		if err != nil {
			t.Fatal(err)
		}

		rResp := doCloudFront(routerHTTP.URL, http.MethodPost, "/api/vaults/"+vaultID+"/e2e/request", map[string]any{
			"outerPermit":  permits.OuterPermit,
			"e2eSessionId": e2eSessID,
			"seq":          seq,
			"ciphertext":   base64.StdEncoding.EncodeToString(sealedReq),
		})
		if rResp.StatusCode != http.StatusOK {
			t.Fatalf("router relay(%s) returned %d", op, rResp.StatusCode)
		}
		var relayOut struct {
			Ciphertext string `json:"ciphertext"`
			WrappedKey string `json:"wrapped_key"`
		}
		if err := json.NewDecoder(rResp.Body).Decode(&relayOut); err != nil {
			t.Fatal(err)
		}
		_ = rResp.Body.Close()

		rawCT, _ := base64.StdEncoding.DecodeString(relayOut.Ciphertext)
		rawGateWK, _ := base64.StdEncoding.DecodeString(relayOut.WrappedKey)
		respAAD := readerwire.E2EResponseAAD(vaultID, revision, statusPayload.Manifest.Lease, statusPayload.Generation, e2eSessID, bundleDigest, seq, reqDigest, reqNonce)
		keyAAD := readerwire.E2EResponseKeyAAD(vaultID, revision, statusPayload.Manifest.Lease, statusPayload.Generation, e2eSessID, bundleDigest, seq, reqDigest, reqNonce)

		// Direct decryption before DeliveryGate unwrap MUST fail.
		if _, err := readerwire.OpenE2EResponse(keys.G2BKey, keys.G2BIV, seq, respAAD, keyAAD, rawCT, rawGateWK); err == nil {
			t.Fatalf("bypassed DeliveryGate on %s", op)
		}

		// Atomic DeliveryGate unwrap at cloudpolicy.
		dResp := doCloudFront(policyHTTP.URL, http.MethodPost, "/api/vaults/"+vaultID+"/deliver", map[string]any{
			"permitId":      permits.OuterPermit.PermitID,
			"generation":    statusPayload.Generation,
			"e2eSessionId":  e2eSessID,
			"seq":           seq,
			"requestDigest": base64.StdEncoding.EncodeToString(reqDigest[:]),
			"requestNonce":  base64.StdEncoding.EncodeToString(reqNonce[:]),
			"wrappedKey":    relayOut.WrappedKey,
		})
		if dResp.StatusCode != http.StatusOK {
			t.Fatalf("deliver(%s) returned %d", op, dResp.StatusCode)
		}
		var delivered struct {
			WrappedKey string `json:"wrappedKey"`
		}
		if err := json.NewDecoder(dResp.Body).Decode(&delivered); err != nil {
			t.Fatal(err)
		}
		_ = dResp.Body.Close()

		browserWK, _ := base64.StdEncoding.DecodeString(delivered.WrappedKey)
		plain, err := readerwire.OpenE2EResponse(keys.G2BKey, keys.G2BIV, seq, respAAD, keyAAD, rawCT, browserWK)
		if err != nil {
			t.Fatalf("browser decrypt(%s): %v", op, err)
		}
		return plain, permits.OuterPermit, relayOut.WrappedKey, reqDigest, reqNonce
	}

	// Step C: E2E Search + Read exact fixture note.
	searchPlain, searchPermit, searchGateWK, searchDigest, searchNonce := runE2EOp(1, readerwire.ActionSearch, probeQuery)
	var searchRes struct {
		OK  bool     `json:"ok"`
		IDs []string `json:"ids"`
	}
	if err := json.Unmarshal(searchPlain, &searchRes); err != nil || !searchRes.OK || len(searchRes.IDs) == 0 {
		t.Fatalf("unexpected decrypted search payload: %s (err=%v)", string(searchPlain), err)
	}
	readPlain, _, _, _, _ := runE2EOp(2, readerwire.ActionRead, searchRes.IDs[0])
	var readRes struct {
		Body string `json:"body"`
	}
	if err := json.Unmarshal(readPlain, &readRes); err != nil {
		t.Fatalf("parse decrypted read payload: %v", err)
	}
	gotBody, err := base64.StdEncoding.DecodeString(readRes.Body)
	if err != nil {
		t.Fatalf("decode read body base64: %v", err)
	}
	if !bytes.Equal(gotBody, expectedBody) {
		t.Fatalf("decrypted note mismatch: got %q, want %q", string(gotBody), string(expectedBody))
	}

	// Step D: Router confidentiality check — zero query or note plaintext in any router frame.
	frames := routerSrv.Observed()
	if len(frames) < 4 {
		t.Fatalf("expected at least 4 observed frames, got %d", len(frames))
	}
	snippet := strings.TrimSpace(string(expectedBody))
	if len(snippet) > 32 {
		snippet = snippet[:32]
	}
	for _, f := range frames {
		raw, _ := base64.StdEncoding.DecodeString(f.Ciphertext)
		if strings.Contains(string(raw), probeQuery) || strings.Contains(string(raw), snippet) {
			t.Fatalf("plaintext leaked through router in %s frame", f.Direction)
		}
	}

	// Step E: DeliveryGate rejects permit replay (403).
	replayResp := doCloudFront(policyHTTP.URL, http.MethodPost, "/api/vaults/"+vaultID+"/deliver", map[string]any{
		"permitId":      searchPermit.PermitID,
		"generation":    statusPayload.Generation,
		"e2eSessionId":  e2eSessID,
		"seq":           1,
		"requestDigest": base64.StdEncoding.EncodeToString(searchDigest[:]),
		"requestNonce":  base64.StdEncoding.EncodeToString(searchNonce[:]),
		"wrappedKey":    searchGateWK,
	})
	_ = replayResp.Body.Close()
	if replayResp.StatusCode != http.StatusForbidden {
		t.Fatalf("replayed deliver permit: got %d, want 403", replayResp.StatusCode)
	}

	// Step F: Router rejects replayed OuterPermit (403).
	replayRouter := doCloudFront(routerHTTP.URL, http.MethodPost, "/api/vaults/"+vaultID+"/e2e/request", map[string]any{
		"outerPermit":  searchPermit,
		"e2eSessionId": e2eSessID,
		"seq":          1,
		"ciphertext":   base64.StdEncoding.EncodeToString([]byte("opaque")),
	})
	_ = replayRouter.Body.Close()
	if replayRouter.StatusCode != http.StatusForbidden {
		t.Fatalf("replayed outer permit at router: got %d, want 403", replayRouter.StatusCode)
	}

	// Step G: Revoking GitHub access blocks DeliveryGate unwrap even for an already-completed relay response!
	var reqNonce3 [16]byte
	_, _ = rand.Read(reqNonce3[:])
	reqDigest3 := readerwire.E2ERequestDigest(readerwire.ActionSearch, probeQuery, reqNonce3)
	pResp3 := doCloudFront(policyHTTP.URL, http.MethodPost, "/api/vaults/"+vaultID+"/permit", map[string]any{
		"generation":    statusPayload.Generation,
		"e2eSessionId":  e2eSessID,
		"op":            readerwire.ActionSearch,
		"seq":           3,
		"requestDigest": base64.StdEncoding.EncodeToString(reqDigest3[:]),
		"requestNonce":  base64.StdEncoding.EncodeToString(reqNonce3[:]),
	})
	var permits3 struct {
		OuterPermit wire.OuterPermit     `json:"outerPermit"`
		InnerPermit readerwire.E2EPermit `json:"innerPermit"`
	}
	_ = json.NewDecoder(pResp3.Body).Decode(&permits3)
	_ = pResp3.Body.Close()
	inner3, _ := json.Marshal(map[string]any{"permit": permits3.InnerPermit, "value": probeQuery, "seal_response": true})
	sealedReq3, _ := readerwire.SealAESGCM(
		keys.B2GKey,
		readerwire.DeriveE2ENonce(keys.B2GIV, readerwire.DirE2EB2G, 3),
		inner3,
		readerwire.E2ERequestAAD(vaultID, revision, statusPayload.Manifest.Lease, statusPayload.Generation, e2eSessID, bundleDigest, 3),
	)
	rResp3 := doCloudFront(routerHTTP.URL, http.MethodPost, "/api/vaults/"+vaultID+"/e2e/request", map[string]any{
		"outerPermit":  permits3.OuterPermit,
		"e2eSessionId": e2eSessID,
		"seq":          3,
		"ciphertext":   base64.StdEncoding.EncodeToString(sealedReq3),
	})
	var relayOut3 struct {
		Ciphertext string `json:"ciphertext"`
		WrappedKey string `json:"wrapped_key"`
	}
	_ = json.NewDecoder(rResp3.Body).Decode(&relayOut3)
	_ = rResp3.Body.Close()

	// Now revoke GitHub access BEFORE calling /deliver!
	access.mu.Lock()
	access.allowed = false
	access.mu.Unlock()

	revokedDeliver := doCloudFront(policyHTTP.URL, http.MethodPost, "/api/vaults/"+vaultID+"/deliver", map[string]any{
		"permitId":      permits3.OuterPermit.PermitID,
		"generation":    statusPayload.Generation,
		"e2eSessionId":  e2eSessID,
		"seq":           3,
		"requestDigest": base64.StdEncoding.EncodeToString(reqDigest3[:]),
		"requestNonce":  base64.StdEncoding.EncodeToString(reqNonce3[:]),
		"wrappedKey":    relayOut3.WrappedKey,
	})
	_ = revokedDeliver.Body.Close()
	if revokedDeliver.StatusCode != http.StatusForbidden {
		t.Fatalf("revoked GitHub deliver: got %d, want 403", revokedDeliver.StatusCode)
	}

	// Restore GitHub access, then logout -> /deliver MUST return 401!
	access.mu.Lock()
	access.allowed = true
	access.mu.Unlock()
	logoutResp := doCloudFront(policyHTTP.URL, http.MethodPost, "/auth/logout", nil)
	_ = logoutResp.Body.Close()
	if logoutResp.StatusCode != http.StatusSeeOther {
		t.Fatalf("logout returned %d", logoutResp.StatusCode)
	}
	loggedOutDeliver := doCloudFront(policyHTTP.URL, http.MethodPost, "/api/vaults/"+vaultID+"/deliver", map[string]any{
		"permitId":      permits3.OuterPermit.PermitID,
		"generation":    statusPayload.Generation,
		"e2eSessionId":  e2eSessID,
		"seq":           3,
		"requestDigest": base64.StdEncoding.EncodeToString(reqDigest3[:]),
		"requestNonce":  base64.StdEncoding.EncodeToString(reqNonce3[:]),
		"wrappedKey":    relayOut3.WrappedKey,
	})
	_ = loggedOutDeliver.Body.Close()
	if loggedOutDeliver.StatusCode != http.StatusUnauthorized {
		t.Fatalf("logged-out deliver: got %d, want 401", loggedOutDeliver.StatusCode)
	}
	_ = errors.New
}
