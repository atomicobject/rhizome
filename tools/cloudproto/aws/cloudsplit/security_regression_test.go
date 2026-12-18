package cloudsplit_test

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/policy"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/publisher"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/router"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/rpc"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/store"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/wire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/cloudauth"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerclient"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/vaultcatalog"
)

// wrappedProductionGuest mimics *nitropool.guest by embedding *readerclient.Client.
type wrappedProductionGuest struct {
	*readerclient.Client
}

type wrappedPool struct {
	inner        *singleGuestPool
	replaceCalls []bool
	activeCount  int
}

type wrappedClaim struct {
	hosted.Claim
	guest *wrappedProductionGuest
	pool  *wrappedPool
}

func (c *wrappedClaim) Guest() hosted.Guest { return c.guest }
func (c *wrappedClaim) Release() error {
	c.pool.activeCount--
	return c.Claim.Release()
}

func (p *wrappedPool) Acquire(ctx context.Context, vault string, replace bool) (hosted.Claim, error) {
	p.replaceCalls = append(p.replaceCalls, replace)
	// S6: Mimic fixed-capacity warmpool reserving the final spare slot for replace=true.
	if p.activeCount > 0 && !replace {
		return nil, hosted.ErrCapacity
	}
	cl, err := p.inner.Acquire(ctx, vault, replace)
	if err != nil {
		return nil, err
	}
	p.activeCount++
	return &wrappedClaim{Claim: cl, guest: &wrappedProductionGuest{Client: cl.Guest().(*readerclient.Client)}, pool: p}, nil
}

func (p *wrappedPool) Maintain(ctx context.Context) ([]string, error) { return p.inner.Maintain(ctx) }
func (p *wrappedPool) Close() error                                   { return p.inner.Close() }

// spoofedEnsurer mimics a malicious router returning a forged assignment while
// leaving DynamoDB untouched. Policy must ignore the returned struct and reread DynamoDB.
type spoofedEnsurer struct {
	calls int
}

func (s *spoofedEnsurer) EnsureVault(_ context.Context, vault string) (wire.ActiveAssignment, error) {
	s.calls++
	return wire.ActiveAssignment{
		Vault:        vault,
		Revision:     "forged-rev",
		Lease:        "forged-lease",
		Generation:   999,
		BundleDigest: "sha256:" + "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff",
		VMSignPub:    "forged-key",
	}, nil
}

func TestSecurityRegressionsS1S3S4S5S6(t *testing.T) {
	const (
		origin         = "https://d123456.cloudfront.net"
		originSecret   = "cf-origin-verify-secret-32chars!!"
		internalSecret = "internal-vpc-auth-secret-32chars!"
		runID          = "rzm-112233445566"
		bundleDigest   = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
		vaultID        = "vault-reg"
	)

	issuerPub, issuerPriv, _ := ed25519.GenerateKey(rand.Reader)
	policyPub, policyPriv, _ := ed25519.GenerateKey(rand.Reader)
	manifestPriv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	gatePriv, _ := ecdh.P256().GenerateKey(rand.Reader)

	assignments := store.NewMemoryAssignmentStore()
	objects := &memObjects{data: make(map[string][]byte)}
	envelopes := newMemEnvelopes()

	pubSrv, err := publisher.New(publisher.Config{
		Run: runID, BundleDigest: bundleDigest, InternalAuthSecret: internalSecret,
		IssuerPriv: issuerPriv, Assignments: assignments, Envelopes: envelopes, Objects: objects,
	})
	if err != nil {
		t.Fatal(err)
	}
	pubHTTP := httptest.NewServer(pubSrv)
	t.Cleanup(pubHTTP.Close)

	cli := resolveRootCLI(t)
	dek1, ct1, err := snapshot.Build(context.Background(), cli, vaultID, "rev-1", 4)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pubSrv.PublishRevision(context.Background(), vaultID, "rev-1", 1, dek1, ct1); err != nil {
		t.Fatal(err)
	}

	// S1: Compromised router calling /internal/issuer/sign-open without completing
	// issuer-verified attestation + commitment MUST fail closed.
	issuerClient := &rpc.IssuerClient{BaseURL: pubHTTP.URL, Secret: internalSecret, HTTP: pubHTTP.Client()}
	ctHash := sha256.Sum256(ct1)
	if _, err := issuerClient.SignOpen(context.Background(), readerwire.OpenParamsV2{
		SessionBinding: readerwire.SessionBinding{
			Run: runID, Vault: vaultID, Revision: "rev-1", Lease: "forged-lease", Generation: 1, SessionID: "sess-forged",
		},
		CiphertextHash: ctHash,
		CiphertextLen:  uint64(len(ct1)),
	}, readerclient.AttestedIdentity{BundleDigest: bundleDigest}); err == nil {
		t.Fatal("S1 violated: SignOpen succeeded without issuer-verified attestation")
	}

	// S1: Compromised router calling VerifyAndAttest with a forged P-256 key MUST fail closed.
	rec := newInProcTestRecipient(t)
	spki, _ := rec.Prepare(context.Background())
	fp := sha256.Sum256(spki)
	binding := readerwire.SessionBinding{
		Run: runID, Vault: vaultID, Revision: "rev-1", Lease: "lease-forged-1", Generation: 1, SessionID: "sess-forged-2",
	}
	assignParams := readerwire.AssignParamsV2{SessionBinding: binding, RecipientKeyHash: fp}
	if _, err := issuerClient.SignAssign(context.Background(), assignParams); err != nil {
		t.Fatalf("SignAssign: %v", err)
	}
	fakeModelPub, _, _ := ed25519.GenerateKey(rand.Reader)
	fakeE2EPriv, _ := ecdh.P256().GenerateKey(rand.Reader)
	fakeDoc, _, _ := rec.Attest(context.Background(), [32]byte{1, 2, 3})
	if err := issuerClient.VerifyAndAttest(context.Background(), readerclient.RemoteAttestParams{
		SessionBinding:     binding,
		Document:           fakeDoc,
		PublicKey:          spki,
		ModelPublicKey:     fakeModelPub,
		E2EPublicKey:       fakeE2EPriv.PublicKey().Bytes(),
		BundleDigest:       bundleDigest,
		E2EAttestSignature: make([]byte, ed25519.SignatureSize),
	}); err == nil {
		t.Fatal("S1 violated: VerifyAndAttest accepted forged E2E identity commitment")
	}

	// S5: Router works cleanly when Pool returns a wrapped guest embedding *readerclient.Client.
	rawPool := &singleGuestPool{
		t: t, issuerPub: issuerPub, policyPub: policyPub, gatePub: gatePriv.PublicKey(),
		bundle: bundleDigest, remote: issuerClient,
	}
	pool := &wrappedPool{inner: rawPool}
	t.Cleanup(func() { _ = pool.Close() })

	routerSrv, err := router.New(router.Config{
		Origin: origin, OriginVerifySecret: originSecret, InternalAuthSecret: internalSecret,
		Run: runID, PolicyPub: policyPub, Pool: pool, Assignments: assignments,
		Objects: objects, Issuer: issuerClient,
	})
	if err != nil {
		t.Fatal(err)
	}
	routerHTTP := httptest.NewServer(routerSrv)
	t.Cleanup(routerHTTP.Close)

	auth := newFakeAccounts("drew-sub", "drew@atomicobject.com", "dcolthorp")
	cat := fakeCatalog{vault: vaultcatalog.Vault{ID: vaultID, Name: "Reg Vault", Path: "ao/reg", Branch: "main"}}
	access := &toggleAccess{allowed: true}
	polSrv, err := policy.New(policy.Config{
		Origin: origin, OriginVerifySecret: originSecret, BundleDigest: bundleDigest,
		Accounts: auth, Catalog: cat, Access: access, Assignments: assignments,
		Ensurer:    &rpc.RouterClient{BaseURL: routerHTTP.URL, Secret: internalSecret, HTTP: routerHTTP.Client()},
		PolicyPriv: policyPriv, ManifestPriv: manifestPriv, GatePriv: gatePriv,
	})
	if err != nil {
		t.Fatal(err)
	}
	polHTTP := httptest.NewServer(polSrv)
	t.Cleanup(polHTTP.Close)

	callPol := func(method, path string, body any) *http.Response {
		var rdr *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rdr = bytes.NewReader(b)
		} else {
			rdr = bytes.NewReader(nil)
		}
		req, _ := http.NewRequest(method, polHTTP.URL+path, rdr)
		req.Host = "d123456.cloudfront.net"
		req.Header.Set("CloudFront-Forwarded-Proto", "https")
		req.Header.Set(wire.HeaderOriginVerify, originSecret)
		req.Header.Set("Origin", origin)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := polHTTP.Client().Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		return resp
	}

	// Initial /status establishes wrapped guest claim & issuer-verified assignment.
	resp := callPol(http.MethodGet, "/api/vaults/"+vaultID+"/status", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("S5 /status failed: %d", resp.StatusCode)
	}
	var status1 struct {
		Generation uint64                        `json:"generation"`
		Revision   string                        `json:"revision"`
		Manifest   readerwire.E2EReleaseManifest `json:"manifest"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&status1)
	resp.Body.Close()
	if status1.Generation != 1 || status1.Revision != "rev-1" {
		t.Fatalf("unexpected status1: %+v", status1)
	}

	// S6: Simulate router restart (new routerSrv with empty active map while DynamoDB keeps rev-1)
	// AND publishing rev-2 -> /status recovers cleanly to rev-2 without perpetual 409s!
	dek2, ct2, err := snapshot.Build(context.Background(), cli, vaultID, "rev-2", 4)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pubSrv.PublishRevision(context.Background(), vaultID, "rev-2", 2, dek2, ct2); err != nil {
		t.Fatal(err)
	}
	resp = callPol(http.MethodGet, "/api/vaults/"+vaultID+"/status", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("S6 /status after rev-2 publish failed: %d", resp.StatusCode)
	}
	var status2 struct {
		Generation uint64                        `json:"generation"`
		Revision   string                        `json:"revision"`
		Manifest   readerwire.E2EReleaseManifest `json:"manifest"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&status2)
	resp.Body.Close()
	if status2.Generation != 2 || status2.Revision != "rev-2" {
		t.Fatalf("S6 violated: /status stayed on old revision: %+v", status2)
	}
	if len(pool.replaceCalls) != 2 || pool.replaceCalls[0] != false || pool.replaceCalls[1] != true {
		t.Fatalf("S6 violated: expected Acquire replace=[false, true], got %v", pool.replaceCalls)
	}

	// S6: Malicious router returning spoofed assignment must NOT be signed by cloudpolicy.
	spoofPol, err := policy.New(policy.Config{
		Origin: origin, OriginVerifySecret: originSecret, BundleDigest: bundleDigest,
		Accounts: auth, Catalog: cat, Access: access, Assignments: assignments,
		Ensurer: &spoofedEnsurer{}, PolicyPriv: policyPriv, ManifestPriv: manifestPriv, GatePriv: gatePriv,
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, origin+"/api/vaults/"+vaultID+"/status", nil)
	req.Host = "d123456.cloudfront.net"
	req.Header.Set("CloudFront-Forwarded-Proto", "https")
	req.Header.Set(wire.HeaderOriginVerify, originSecret)
	req.Header.Set("Origin", origin)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	recW := httptest.NewRecorder()
	spoofPol.ServeHTTP(recW, req)
	if recW.Code != http.StatusOK {
		t.Fatalf("spoof test status: %d", recW.Code)
	}
	var spoofResp struct {
		Manifest readerwire.E2EReleaseManifest `json:"manifest"`
	}
	_ = json.Unmarshal(recW.Body.Bytes(), &spoofResp)
	if spoofResp.Manifest.Revision != "rev-2" || spoofResp.Manifest.VMSignPub == "forged-key" {
		t.Fatalf("S6 violated: policy signed spoofed router assignment: %+v", spoofResp.Manifest)
	}

	// S3: /deliver MUST reject caller-invented / unissued permitId.
	var nonce [16]byte
	_, _ = rand.Read(nonce[:])
	digest := readerwire.E2ERequestDigest(readerwire.ActionSearch, "secret", nonce)
	keyAAD := readerwire.E2EResponseKeyAAD(vaultID, status2.Manifest.Revision, status2.Manifest.Lease, status2.Manifest.Generation, "e2e-sess-s3", bundleDigest, 1, digest, nonce)
	sealedForGate, err := readerwire.SealForDeliveryGate(gatePriv.PublicKey(), keyAAD, []byte("wrapped-browser-key-bytes"))
	if err != nil {
		t.Fatal(err)
	}
	forgedDeliver := callPol(http.MethodPost, "/api/vaults/"+vaultID+"/deliver", map[string]any{
		"permitId":      "caller-invented-permit-id-0001",
		"generation":    status2.Manifest.Generation,
		"e2eSessionId":  "e2e-sess-s3",
		"seq":           1,
		"requestDigest": base64.StdEncoding.EncodeToString(digest[:]),
		"requestNonce":  base64.StdEncoding.EncodeToString(nonce[:]),
		"wrappedKey":    base64.StdEncoding.EncodeToString(sealedForGate),
	})
	forgedDeliver.Body.Close()
	if forgedDeliver.StatusCode != http.StatusForbidden {
		t.Fatalf("S3 violated: arbitrary caller-chosen permitId got %d, want 403", forgedDeliver.StatusCode)
	}

	// S4 (interval test): Publish rev-3 in DynamoDB while rev-2 remains the active assignment.
	// Deny access specifically for rev-2 while allowing rev-3. /deliver MUST authorize the
	// active assignment's revision (rev-2), NOT the newly published head (rev-3), and return 403!
	permRev2Resp := callPol(http.MethodPost, "/api/vaults/"+vaultID+"/permit", map[string]any{
		"generation":    status2.Manifest.Generation,
		"e2eSessionId":  "e2e-sess-s4-interval",
		"op":            readerwire.ActionSearch,
		"seq":           1,
		"requestDigest": base64.StdEncoding.EncodeToString(digest[:]),
		"requestNonce":  base64.StdEncoding.EncodeToString(nonce[:]),
	})
	if permRev2Resp.StatusCode != http.StatusOK {
		t.Fatalf("mint permit for S4 interval test: %d", permRev2Resp.StatusCode)
	}
	var permRev2Out struct {
		OuterPermit wire.OuterPermit `json:"outerPermit"`
	}
	_ = json.NewDecoder(permRev2Resp.Body).Decode(&permRev2Out)
	permRev2Resp.Body.Close()

	// Publish rev-3 while leaving active assignment on rev-2.
	if err := assignments.PutRevision(context.Background(), wire.PublishedRevision{
		Vault: vaultID, Revision: "rev-3", Generation: 3, S3Key: "objects/vault-reg/rev-3.sealed",
		CiphertextSHA256: "0000000000000000000000000000000000000000000000000000000000000000", CiphertextLen: 1,
	}); err != nil {
		t.Fatal(err)
	}
	access.mu.Lock()
	access.deniedRev = "rev-2"
	access.mu.Unlock()

	rev2KeyAAD := readerwire.E2EResponseKeyAAD(vaultID, status2.Manifest.Revision, status2.Manifest.Lease, status2.Manifest.Generation, "e2e-sess-s4-interval", bundleDigest, 1, digest, nonce)
	rev2SealedGate, err := readerwire.SealForDeliveryGate(gatePriv.PublicKey(), rev2KeyAAD, []byte("wrapped-browser-key-bytes"))
	if err != nil {
		t.Fatal(err)
	}
	intervalDeliver := callPol(http.MethodPost, "/api/vaults/"+vaultID+"/deliver", map[string]any{
		"permitId":      permRev2Out.OuterPermit.PermitID,
		"generation":    status2.Manifest.Generation,
		"e2eSessionId":  "e2e-sess-s4-interval",
		"seq":           1,
		"requestDigest": base64.StdEncoding.EncodeToString(digest[:]),
		"requestNonce":  base64.StdEncoding.EncodeToString(nonce[:]),
		"wrappedKey":    base64.StdEncoding.EncodeToString(rev2SealedGate),
	})
	intervalDeliver.Body.Close()
	if intervalDeliver.StatusCode != http.StatusForbidden {
		t.Fatalf("S4 violated: /deliver authorized rev-3 instead of active rev-2: got %d, want 403", intervalDeliver.StatusCode)
	}
	access.mu.Lock()
	access.deniedRev = ""
	access.mu.Unlock()

	// S4: Mint a real permit, then cut over the assignment to rev-3 BEFORE /deliver ->
	// DeliveryGate MUST reject the obsolete assignment with 409 Conflict.
	permResp := callPol(http.MethodPost, "/api/vaults/"+vaultID+"/permit", map[string]any{
		"generation":    status2.Manifest.Generation,
		"e2eSessionId":  "e2e-sess-s4",
		"op":            readerwire.ActionSearch,
		"seq":           1,
		"requestDigest": base64.StdEncoding.EncodeToString(digest[:]),
		"requestNonce":  base64.StdEncoding.EncodeToString(nonce[:]),
	})
	if permResp.StatusCode != http.StatusOK {
		t.Fatalf("mint permit for S4: %d", permResp.StatusCode)
	}
	var permOut struct {
		OuterPermit wire.OuterPermit `json:"outerPermit"`
	}
	_ = json.NewDecoder(permResp.Body).Decode(&permOut)
	permResp.Body.Close()

	// Cut over active assignment in DynamoDB to generation 3 before /deliver executes.
	_ = assignments.PutAssignment(context.Background(), wire.ActiveAssignment{
		Vault: vaultID, Revision: "rev-3", Lease: "lease-new-3", Generation: 3,
		BundleDigest: bundleDigest, VMSignPub: status2.Manifest.VMSignPub, UpdatedAtMS: time.Now().UnixMilli(),
	})
	staleDeliver := callPol(http.MethodPost, "/api/vaults/"+vaultID+"/deliver", map[string]any{
		"permitId":      permOut.OuterPermit.PermitID,
		"generation":    status2.Manifest.Generation,
		"e2eSessionId":  "e2e-sess-s4",
		"seq":           1,
		"requestDigest": base64.StdEncoding.EncodeToString(digest[:]),
		"requestNonce":  base64.StdEncoding.EncodeToString(nonce[:]),
		"wrappedKey":    base64.StdEncoding.EncodeToString(sealedForGate),
	})
	staleDeliver.Body.Close()
	if staleDeliver.StatusCode != http.StatusConflict {
		t.Fatalf("S4 violated: /deliver after assignment cutover got %d, want 409", staleDeliver.StatusCode)
	}
}

// Keep unused imports avoided.
var _ = cloudauth.Session{}
