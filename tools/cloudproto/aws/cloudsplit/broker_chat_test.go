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
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/policy"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/publisher"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/router"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/rpc"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/store"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/cloudsplit/internal/wire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/modelcall"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/vaultcatalog"
)

type verifyingModelBroker struct {
	gotTurn modelcall.Turn
	gotSig  []byte
}

func (b *verifyingModelBroker) Ask(ctx context.Context, turn modelcall.Turn, sign modelcall.SignGuest, authorize func(context.Context) error) (string, error) {
	if err := authorize(ctx); err != nil {
		return "", err
	}
	digest := sha256.Sum256([]byte(turn.Vault + "|" + turn.Revision + "|" + turn.Question + "|" + turn.Context))
	sig, err := sign(ctx, digest)
	if err != nil {
		return "", err
	}
	if !ed25519.Verify(turn.GuestKey, readerwire.ModelTurnTranscript(digest), sig) {
		return "", hosted.ErrDenied
	}
	b.gotTurn = turn
	b.gotSig = sig
	return "Verified broker answer for " + turn.Vault, nil
}

type statefulCatalog struct {
	vault vaultcatalog.Vault
}

func (f *statefulCatalog) Repositories(context.Context, string) ([]vaultcatalog.Repository, error) {
	return nil, nil
}
func (f *statefulCatalog) Branches(context.Context, string, int64) ([]string, error) {
	return nil, nil
}
func (f *statefulCatalog) List(context.Context, string) ([]vaultcatalog.Vault, error) {
	return []vaultcatalog.Vault{f.vault}, nil
}
func (f *statefulCatalog) Add(context.Context, string, int64, string, string) (vaultcatalog.Vault, error) {
	return f.vault, nil
}
func (f *statefulCatalog) Get(context.Context, string, string) (vaultcatalog.Vault, error) {
	return f.vault, nil
}
func (f *statefulCatalog) Consent(_ context.Context, _, _ string, enabled bool) (vaultcatalog.Vault, error) {
	f.vault.Chat = enabled
	f.vault.Epoch++
	return f.vault, nil
}
func (f *statefulCatalog) Remove(context.Context, string, string) error { return nil }

// TestModelBrokerChatEndToEnd verifies S20 & S37: configuring Model + ModelRouter
// advertises chatAvailable=true, enables consent through HTTP /consent, reads
// authoritative note evidence from the attested Nitro VM over P-256 E2E (zero
// plaintext in router frames), verifies atomic DeliveryGate unwrap + epoch binding,
// verifies the VM's SignModelTurn signature against the issuer-attested ModelPublicKey,
// and denies chat once consent is disabled.
func TestModelBrokerChatEndToEnd(t *testing.T) {
	const (
		origin         = "https://d123456.cloudfront.net"
		originSecret   = "cf-origin-verify-secret-32chars!!"
		internalSecret = "internal-vpc-auth-secret-32chars!"
		runID          = "rzm-abcdef012345"
		bundleDigest   = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
		vaultID        = "vault-chat"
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
	dek, ct, err := snapshot.Build(context.Background(), cli, vaultID, "rev-chat-1", 4)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pubSrv.PublishRevision(context.Background(), vaultID, "rev-chat-1", 1, dek, ct); err != nil {
		t.Fatal(err)
	}
	probeQuery, _ := snapshot.Fixture(vaultID, "rev-chat-1", 0)

	issuerClient := &rpc.IssuerClient{BaseURL: pubHTTP.URL, Secret: internalSecret, HTTP: pubHTTP.Client()}
	pool := &singleGuestPool{
		t: t, issuerPub: issuerPub, policyPub: policyPub, gatePub: gatePriv.PublicKey(),
		bundle: bundleDigest, remote: issuerClient,
	}
	t.Cleanup(func() { _ = pool.Close() })

	routerSrv, err := router.New(router.Config{
		Origin: origin, OriginVerifySecret: originSecret, InternalAuthSecret: internalSecret,
		Run: runID, PolicyPub: policyPub, Pool: pool, Assignments: assignments,
		Objects: objects, Issuer: issuerClient,
	})
	if err != nil {
		t.Fatal(err)
	}
	routerSrv.EnableObservation()
	routerHTTP := httptest.NewServer(routerSrv)
	t.Cleanup(routerHTTP.Close)

	routerClient := &rpc.RouterClient{
		BaseURL:            routerHTTP.URL,
		Secret:             internalSecret,
		Origin:             origin,
		OriginVerifySecret: originSecret,
		HTTP:               routerHTTP.Client(),
	}
	broker := &verifyingModelBroker{}
	auth := newFakeAccounts("drew-sub", "drew@atomicobject.com", "dcolthorp")
	// Start with Chat=false and Epoch=7 to exercise HTTP /consent (S20) and epoch binding (S37).
	cat := &statefulCatalog{vault: vaultcatalog.Vault{
		ID: vaultID, Name: "Chat Vault", Path: "ao/chat", Branch: "main", Chat: false, Epoch: 7,
		Binding: hosted.Binding{RepoID: 42},
	}}
	polSrv, err := policy.New(policy.Config{
		Origin: origin, OriginVerifySecret: originSecret, BundleDigest: bundleDigest,
		Accounts: auth, Catalog: cat, Access: &toggleAccess{allowed: true}, Assignments: assignments,
		Ensurer: routerClient, Model: broker, ModelRouter: routerClient,
		PolicyPriv: policyPriv, ManifestPriv: manifestPriv, GatePriv: gatePriv,
	})
	if err != nil {
		t.Fatal(err)
	}
	polHTTP := httptest.NewServer(polSrv)
	t.Cleanup(polHTTP.Close)

	doReq := func(method, path string, body any) *http.Response {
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

	// /api/me must advertise chatAvailable=true when Model + ModelRouter are wired.
	meResp := doReq(http.MethodGet, "/api/me", nil)
	var meOut struct {
		ChatAvailable bool `json:"chatAvailable"`
	}
	_ = json.NewDecoder(meResp.Body).Decode(&meOut)
	meResp.Body.Close()
	if !meOut.ChatAvailable {
		t.Fatal("S20 violated: chatAvailable=false despite configured Model + ModelRouter")
	}

	// S20: Enable chat consent through HTTP /api/vaults/{id}/consent (with Model+ModelRouter only, no cfg.Chat).
	consentResp := doReq(http.MethodPost, "/api/vaults/"+vaultID+"/consent", map[string]any{"enabled": true})
	consentResp.Body.Close()
	if consentResp.StatusCode != http.StatusOK {
		t.Fatalf("S20 violated: /consent returned %d, want 200", consentResp.StatusCode)
	}
	wantEpoch := cat.vault.Epoch

	// Wake vault via /status, then discover a valid handle from the snapshot.
	stResp := doReq(http.MethodGet, "/api/vaults/"+vaultID+"/status", nil)
	stResp.Body.Close()
	if stResp.StatusCode != http.StatusOK {
		t.Fatalf("/status: %d", stResp.StatusCode)
	}

	// Search via E2E to obtain a valid note handle from the fixture snapshot.
	var browseHandle string
	{
		var nonce [32]byte
		_, _ = rand.Read(nonce[:])
		eph, _ := ecdh.P256().GenerateKey(rand.Reader)
		pResp := doReq(http.MethodPost, "/api/vaults/"+vaultID+"/permit", map[string]any{
			"generation": 1, "e2eSessionId": "browse-chat-1", "op": wire.OuterOpHandshake, "seq": 0,
		})
		var hp struct {
			OuterPermit wire.OuterPermit `json:"outerPermit"`
		}
		_ = json.NewDecoder(pResp.Body).Decode(&hp)
		pResp.Body.Close()
		var hsOut struct {
			OK           bool   `json:"ok"`
			Lease        string `json:"lease"`
			SessionID    string `json:"session_id"`
			E2ESessionID string `json:"e2e_session_id"`
			VMNonce      string `json:"vm_nonce"`
			VMECDHPub    string `json:"vm_ecdh_pub"`
			VMSignPub    string `json:"vm_sign_pub"`
			BundleDigest string `json:"bundle_digest"`
			Signature    string `json:"signature"`
		}
		if err := routerClient.E2EPost(context.Background(), "/api/vaults/"+vaultID+"/e2e/handshake", map[string]any{
			"outerPermit": hp.OuterPermit, "e2eSessionId": "browse-chat-1",
			"browserNonce": base64.StdEncoding.EncodeToString(nonce[:]), "browserEcdhPub": base64.StdEncoding.EncodeToString(eph.PublicKey().Bytes()),
		}, &hsOut); err != nil {
			t.Fatal(err)
		}
		assign, _ := assignments.GetAssignment(context.Background(), vaultID)
		vmN, _ := base64.StdEncoding.DecodeString(hsOut.VMNonce)
		vmE, _ := base64.StdEncoding.DecodeString(hsOut.VMECDHPub)
		vmS, _ := base64.StdEncoding.DecodeString(hsOut.VMSignPub)
		var vn [32]byte
		copy(vn[:], vmN)
		tr := readerwire.E2EHandshakeTranscript(readerwire.E2EHandshakeParams{
			Vault: vaultID, Revision: assign.Revision, Lease: assign.Lease, Generation: 1, BundleDigest: bundleDigest,
			E2ESessionID: "browse-chat-1", BrowserNonce: nonce, VMNonce: vn,
			BrowserECDHPub: eph.PublicKey().Bytes(), VMECDHPub: vmE, VMSignPub: vmS,
		})
		vmPub, _ := readerwire.ParseP256ECDHPublicKeyRaw(vmE)
		sh, _ := eph.ECDH(vmPub)
		keys, _ := readerwire.DeriveE2ESessionKeys(sh, tr)
		var rn [16]byte
		_, _ = rand.Read(rn[:])
		rd := readerwire.E2ERequestDigest(readerwire.ActionSearch, probeQuery, rn)
		pr := doReq(http.MethodPost, "/api/vaults/"+vaultID+"/permit", map[string]any{
			"generation": 1, "e2eSessionId": "browse-chat-1", "op": readerwire.ActionSearch, "seq": 1,
			"requestDigest": base64.StdEncoding.EncodeToString(rd[:]), "requestNonce": base64.StdEncoding.EncodeToString(rn[:]),
		})
		var bp struct {
			OuterPermit wire.OuterPermit     `json:"outerPermit"`
			InnerPermit readerwire.E2EPermit `json:"innerPermit"`
		}
		_ = json.NewDecoder(pr.Body).Decode(&bp)
		pr.Body.Close()
		inRaw, _ := json.Marshal(map[string]any{"permit": bp.InnerPermit, "value": probeQuery, "seal_response": true})
		ctReq, _ := readerwire.SealAESGCM(keys.B2GKey, readerwire.DeriveE2ENonce(keys.B2GIV, readerwire.DirE2EB2G, 1), inRaw,
			readerwire.E2ERequestAAD(vaultID, assign.Revision, assign.Lease, 1, "browse-chat-1", bundleDigest, 1))
		var ro struct {
			OK           bool   `json:"ok"`
			Lease        string `json:"lease"`
			SessionID    string `json:"session_id"`
			E2ESessionID string `json:"e2e_session_id"`
			Seq          uint64 `json:"seq"`
			Ciphertext   string `json:"ciphertext"`
			WrappedKey   string `json:"wrapped_key"`
		}
		if err := routerClient.E2EPost(context.Background(), "/api/vaults/"+vaultID+"/e2e/request", map[string]any{
			"outerPermit": bp.OuterPermit, "e2eSessionId": "browse-chat-1", "seq": 1, "ciphertext": base64.StdEncoding.EncodeToString(ctReq),
		}, &ro); err != nil {
			t.Fatal(err)
		}
		kAAD := readerwire.E2EResponseKeyAAD(vaultID, assign.Revision, assign.Lease, 1, "browse-chat-1", bundleDigest, 1, rd, rn)
		rAAD := readerwire.E2EResponseAAD(vaultID, assign.Revision, assign.Lease, 1, "browse-chat-1", bundleDigest, 1, rd, rn)
		gwk, _ := base64.StdEncoding.DecodeString(ro.WrappedKey)
		bwk, _ := readerwire.OpenForDeliveryGate(gatePriv, kAAD, gwk)
		rct, _ := base64.StdEncoding.DecodeString(ro.Ciphertext)
		pl, err := readerwire.OpenE2EResponse(keys.G2BKey, keys.G2BIV, 1, rAAD, kAAD, rct, bwk)
		if err != nil {
			t.Fatal(err)
		}
		var sOut struct {
			OK  bool     `json:"ok"`
			IDs []string `json:"ids"`
		}
		if err := json.Unmarshal(pl, &sOut); err != nil || !sOut.OK || len(sOut.IDs) == 0 {
			t.Fatalf("no notes returned by search: %s", string(pl))
		}
		browseHandle = sOut.IDs[0]
	}

	const question = "Summarize this confidential fixture note."
	chatResp := doReq(http.MethodPost, "/api/vaults/"+vaultID+"/chat", map[string]any{
		"generation": 1,
		"handle":     browseHandle,
		"question":   question,
	})
	defer chatResp.Body.Close()
	if chatResp.StatusCode != http.StatusOK {
		t.Fatalf("S20 /chat returned %d, want 200", chatResp.StatusCode)
	}
	var chatOut struct {
		Generation uint64 `json:"generation"`
		Answer     string `json:"answer"`
	}
	_ = json.NewDecoder(chatResp.Body).Decode(&chatOut)
	if chatOut.Generation != 1 || chatOut.Answer != "Verified broker answer for "+vaultID {
		t.Fatalf("unexpected /chat response: %+v", chatOut)
	}
	if broker.gotTurn.Context == "" || broker.gotTurn.Question != question || len(broker.gotSig) != ed25519.SignatureSize || broker.gotTurn.Epoch != wantEpoch {
		t.Fatalf("broker did not receive VM-sourced evidence, epoch=%d, and valid guest signature: %+v", wantEpoch, broker.gotTurn)
	}
	// Disable chat consent via HTTP and verify subsequent /chat fails closed with 403.
	disableResp := doReq(http.MethodPost, "/api/vaults/"+vaultID+"/consent", map[string]any{"enabled": false})
	disableResp.Body.Close()
	if disableResp.StatusCode != http.StatusOK {
		t.Fatalf("disable /consent returned %d", disableResp.StatusCode)
	}
	deniedChat := doReq(http.MethodPost, "/api/vaults/"+vaultID+"/chat", map[string]any{
		"generation": 1, "handle": browseHandle, "question": question,
	})
	deniedChat.Body.Close()
	if deniedChat.StatusCode != http.StatusForbidden {
		t.Fatalf("S37 violated: /chat after disabling consent returned %d, want 403", deniedChat.StatusCode)
	}
	// Router must never observe plaintext question or note content.
	snippet := strings.TrimSpace(broker.gotTurn.Context)
	if len(snippet) > 24 {
		snippet = snippet[:24]
	}
	for _, f := range routerSrv.Observed() {
		raw, _ := base64.StdEncoding.DecodeString(f.Ciphertext)
		if strings.Contains(string(raw), question) || (snippet != "" && strings.Contains(string(raw), snippet)) {
			t.Fatalf("plaintext leaked through router during /chat in %s frame", f.Direction)
		}
	}
}
