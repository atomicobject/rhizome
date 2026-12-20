package cloudapp_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/cloudapp"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/controller"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ingress"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/modelcall"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/vaultcatalog"
)

func TestEndToEndAuthCatalogReaderAndModelTurn(t *testing.T) {
	t.Parallel()
	s := newTestStack(t, stackOptions{})
	const (
		aliceSub   = "ao-alice-101"
		aliceEmail = "alice@atomicobject.com"
		aliceLogin = "alice-gh"
		aliceGHID  = int64(4201)
	)
	s.fixture.AddUser(aliceSub, aliceGHID)

	// Static root serves index.html with hardening headers; API requires auth.
	rootResp, rootBody := s.do(http.MethodGet, "/", nil, nil, nil)
	if rootResp.StatusCode != http.StatusOK || !bytes.Contains(rootBody, []byte("Rhizome Cloud Alpha")) {
		t.Fatalf("GET /: status=%d body=%q", rootResp.StatusCode, string(rootBody))
	}
	for hdr, wantSubstr := range map[string]string{
		"Content-Security-Policy":   "default-src 'none'",
		"X-Content-Type-Options":    "nosniff",
		"Referrer-Policy":           "no-referrer",
		"Cache-Control":             "no-store",
		"Strict-Transport-Security": "max-age=31536000",
		"X-Frame-Options":           "DENY",
	} {
		if got := rootResp.Header.Get(hdr); !strings.Contains(got, wantSubstr) {
			t.Errorf("header %s = %q, want substring %q", hdr, got, wantSubstr)
		}
	}
	if resp, _ := s.do(http.MethodGet, "/api/me", nil, nil, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /api/me = %d, want 401", resp.StatusCode)
	}

	// Step 1: Google OIDC sign-in alone (unlinked GitHub) fails closed on repo/vault APIs.
	unlinkedCookie := s.signIn(aliceSub, aliceEmail, "", 0)
	var me struct {
		Email         string `json:"email"`
		Login         string `json:"login"`
		Linked        bool   `json:"linked"`
		ChatAvailable bool   `json:"chatAvailable"`
	}
	s.doJSON(http.MethodGet, "/api/me", unlinkedCookie, nil, http.StatusOK, &me)
	if me.Email != aliceEmail || me.Linked || !me.ChatAvailable || me.Login != "" {
		t.Fatalf("unlinked /api/me = %+v", me)
	}
	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/api/repositories", nil},
		{http.MethodGet, "/api/vaults", nil},
		{http.MethodPost, "/api/vaults", map[string]any{"repoId": 13, "branch": "main", "name": "Alpha"}},
	} {
		if resp, _ := s.do(tc.method, tc.path, unlinkedCookie, tc.body, nil); resp.StatusCode != http.StatusForbidden {
			t.Fatalf("unlinked %s %s = %d, want 403", tc.method, tc.path, resp.StatusCode)
		}
	}

	// Step 2: Link GitHub via synthetic OAuth callback through cloudapp.Server.
	s.provider.Subject, s.provider.Email, s.provider.Login, s.provider.GitHubID = aliceSub, aliceEmail, aliceLogin, aliceGHID
	s.provider.Token = fmt.Sprintf("ghu_synth_%s_%d", aliceSub, aliceGHID)
	cb := s.provider.Start(t, s.server, "github", unlinkedCookie)
	aliceCookie := s.provider.Complete(t, s.server, cb)

	// Old pre-link cookie must be revoked after link rotation.
	if resp, _ := s.do(http.MethodGet, "/api/me", unlinkedCookie, nil, nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("old cookie after link = %d, want 401", resp.StatusCode)
	}
	s.doJSON(http.MethodGet, "/api/me", aliceCookie, nil, http.StatusOK, &me)
	if me.Email != aliceEmail || !me.Linked || me.Login != aliceLogin || !me.ChatAvailable {
		t.Fatalf("linked /api/me = %+v", me)
	}

	// Step 3: Discover repositories and branches, then add and list vault.
	var reposResp struct {
		Repositories []vaultcatalog.Repository `json:"repositories"`
	}
	s.doJSON(http.MethodGet, "/api/repositories", aliceCookie, nil, http.StatusOK, &reposResp)
	if len(reposResp.Repositories) != 1 || reposResp.Repositories[0].ID != s.binding.RepoID || reposResp.Repositories[0].Path != s.fixture.FullName() {
		t.Fatalf("repositories = %+v", reposResp.Repositories)
	}
	var branchesResp struct {
		Branches []string `json:"branches"`
	}
	s.doJSON(http.MethodGet, fmt.Sprintf("/api/repositories/%d/branches", s.binding.RepoID), aliceCookie, nil, http.StatusOK, &branchesResp)
	if len(branchesResp.Branches) != 1 || branchesResp.Branches[0] != s.binding.Branch {
		t.Fatalf("branches = %+v", branchesResp.Branches)
	}

	var added vaultcatalog.Vault
	addRaw := s.doJSON(http.MethodPost, "/api/vaults", aliceCookie, map[string]any{
		"repoId": s.binding.RepoID, "branch": s.binding.Branch, "name": "Alpha Vault",
	}, http.StatusOK, &added)
	if added.ID == "" || added.Name != "Alpha Vault" || added.Branch != s.binding.Branch || added.Chat {
		t.Fatalf("added vault = %+v", added)
	}
	if strings.Contains(string(addRaw), "Binding") || strings.Contains(string(addRaw), "Epoch") {
		t.Fatalf("vault wire JSON leaked internal fields: %s", string(addRaw))
	}

	var listResp struct {
		Vaults []vaultcatalog.Vault `json:"vaults"`
	}
	s.doJSON(http.MethodGet, "/api/vaults", aliceCookie, nil, http.StatusOK, &listResp)
	if len(listResp.Vaults) != 1 || listResp.Vaults[0].ID != added.ID {
		t.Fatalf("list vaults = %+v", listResp.Vaults)
	}

	// Step 4: Status opens the real Registry -> git fetch -> publisher -> controller -> pooled guest.
	st := s.openStatus(aliceCookie, added.ID)
	if st.Generation < 1 || st.Revision != s.head || st.Stale {
		t.Fatalf("status = %+v, want gen>=1 rev=%s", st, s.head)
	}

	// Step 5: Search and read real projected notes; verify excluded files are absent.
	var searchResp struct {
		Generation int64 `json:"generation"`
		Results    []struct {
			Handle string `json:"handle"`
			Path   string `json:"path"`
		} `json:"results"`
	}
	s.doJSON(http.MethodPost, "/api/vaults/"+added.ID+"/search", aliceCookie, map[string]any{
		"generation": st.Generation, "query": "alphaquartz",
	}, http.StatusOK, &searchResp)
	if searchResp.Generation != st.Generation || len(searchResp.Results) != 1 || searchResp.Results[0].Path != "alpha.md" {
		t.Fatalf("search alphaquartz = %+v", searchResp)
	}
	alphaHandle := searchResp.Results[0].Handle
	var page readerwire.BrowsePage
	s.doJSON(http.MethodPost, "/api/vaults/"+added.ID+"/browse", aliceCookie, map[string]any{"generation": st.Generation, "offset": 0}, http.StatusOK, &page)
	if len(page.Results) != 2 || page.Results[0].Path != "alpha.md" || page.Results[1].Path != "sub/beta.md" || page.Results[0].Handle != "s_"+alphaHandle[35:] || page.Next != 0 {
		t.Fatalf("browse: %+v", page)
	}

	for _, excluded := range []string{"contextcanary", "vendorcanary"} {
		var emptySearch struct {
			Results []map[string]string `json:"results"`
		}
		s.doJSON(http.MethodPost, "/api/vaults/"+added.ID+"/search", aliceCookie, map[string]any{
			"generation": st.Generation, "query": excluded,
		}, http.StatusOK, &emptySearch)
		if len(emptySearch.Results) != 0 {
			t.Fatalf("excluded term %q leaked into projection search: %+v", excluded, emptySearch.Results)
		}
	}

	var readResp struct {
		Generation int64  `json:"generation"`
		Content    string `json:"content"`
	}
	s.doJSON(http.MethodPost, "/api/vaults/"+added.ID+"/read", aliceCookie, map[string]any{
		"generation": st.Generation, "handle": alphaHandle,
	}, http.StatusOK, &readResp)
	wantAlphaBody := "# Alpha Note\n\nSecret alphaquartz evidence for cloud reader.\n"
	if readResp.Generation != st.Generation || readResp.Content != wantAlphaBody {
		t.Fatalf("read = %+v, want %q", readResp, wantAlphaBody)
	}

	// Step 6: Chat requires explicit per-vault consent.
	chatPayload := map[string]any{
		"generation": st.Generation, "handle": alphaHandle, "question": "Summarize the alpha evidence.",
	}
	if resp, _ := s.do(http.MethodPost, "/api/vaults/"+added.ID+"/chat", aliceCookie, chatPayload, nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("chat before consent = %d, want 403", resp.StatusCode)
	}
	if calls, _, _, _ := s.model.snapshot(); calls != 0 {
		t.Fatalf("model called %d times before consent, want 0", calls)
	}

	var consented vaultcatalog.Vault
	s.doJSON(http.MethodPost, "/api/vaults/"+added.ID+"/consent", aliceCookie, map[string]any{"enabled": true}, http.StatusOK, &consented)
	if !consented.Chat {
		t.Fatalf("consent enable returned chat=false: %+v", consented)
	}

	// Step 7: Chat succeeds and asserts exact context + real attested guest Ed25519 signature.
	var chatResp struct {
		Generation int64  `json:"generation"`
		Answer     string `json:"answer"`
	}
	s.doJSON(http.MethodPost, "/api/vaults/"+added.ID+"/chat", aliceCookie, chatPayload, http.StatusOK, &chatResp)
	if chatResp.Generation != st.Generation || chatResp.Answer != "Synthetic answer for: Summarize the alpha evidence." {
		t.Fatalf("chat response = %+v", chatResp)
	}
	calls, gotTurn, gotDigest, gotSig := s.model.snapshot()
	if calls != 1 {
		t.Fatalf("model calls = %d, want 1", calls)
	}
	if gotTurn.Subject != aliceSub || gotTurn.Session == "" || gotTurn.Vault != added.ID || gotTurn.RepoID != s.binding.RepoID ||
		gotTurn.Generation != st.Generation || gotTurn.Revision != s.head || gotTurn.Lease == "" ||
		gotTurn.Question != "Summarize the alpha evidence." || gotTurn.Context != wantAlphaBody {
		t.Fatalf("unexpected modelcall.Turn: %+v", gotTurn)
	}
	if len(gotTurn.GuestKey) != ed25519.PublicKeySize || !ed25519.Verify(gotTurn.GuestKey, readerwire.ModelTurnTranscript(gotDigest), gotSig) {
		t.Fatalf("guest model turn signature failed verification: keyLen=%d sigLen=%d", len(gotTurn.GuestKey), len(gotSig))
	}

	// Step 8: Revoke consent -> chat denied without contacting model.
	var revoked vaultcatalog.Vault
	s.doJSON(http.MethodPost, "/api/vaults/"+added.ID+"/consent", aliceCookie, map[string]any{"enabled": false}, http.StatusOK, &revoked)
	if revoked.Chat {
		t.Fatalf("consent disable returned chat=true")
	}
	if resp, _ := s.do(http.MethodPost, "/api/vaults/"+added.ID+"/chat", aliceCookie, chatPayload, nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("chat after consent disabled = %d, want 403", resp.StatusCode)
	}
	if callsAfter, _, _, _ := s.model.snapshot(); callsAfter != 1 {
		t.Fatalf("model called after consent disabled: calls=%d want 1", callsAfter)
	}

	// Step 9: Re-enable consent, then revoke consent mid-flight right before guest signing.
	s.doJSON(http.MethodPost, "/api/vaults/"+added.ID+"/consent", aliceCookie, map[string]any{"enabled": true}, http.StatusOK, &consented)
	s.model.setHooks(func(context.Context, modelcall.Turn) {
		_, _ = s.catalog.Consent(context.Background(), aliceSub, added.ID, false)
	}, nil, nil)
	if resp, body := s.do(http.MethodPost, "/api/vaults/"+added.ID+"/chat", aliceCookie, chatPayload, nil); resp.StatusCode != http.StatusForbidden || strings.Contains(string(body), "Synthetic answer") {
		t.Fatalf("chat with mid-flight consent revoke = %d %q, want 403 without answer", resp.StatusCode, string(body))
	}
	s.model.setHooks(nil, nil, nil)

	// Step 10: Re-enable consent, then revoke GitHub repo access while read grant is still warm.
	// Model turns require fresh GitHub proof and must deny without contacting the model client.
	s.doJSON(http.MethodPost, "/api/vaults/"+added.ID+"/consent", aliceCookie, map[string]any{"enabled": true}, http.StatusOK, &consented)
	callsBeforeAccessRevoke, _, _, _ := s.model.snapshot()
	s.fixture.SetAccess(aliceSub, false)
	if resp, body := s.do(http.MethodPost, "/api/vaults/"+added.ID+"/chat", aliceCookie, chatPayload, nil); resp.StatusCode != http.StatusForbidden || strings.Contains(string(body), "Synthetic answer") {
		t.Fatalf("chat after GitHub access revoked = %d %q, want 403", resp.StatusCode, string(body))
	}
	if callsNow, _, _, _ := s.model.snapshot(); callsNow != callsBeforeAccessRevoke {
		t.Fatalf("model contacted after GitHub access revoked: got %d want %d", callsNow, callsBeforeAccessRevoke)
	}

	// Step 11: Restore access, confirm chat works again, then remove vault.
	s.fixture.SetAccess(aliceSub, true)
	s.doJSON(http.MethodPost, "/api/vaults/"+added.ID+"/chat", aliceCookie, chatPayload, http.StatusOK, &chatResp)
	var removed map[string]bool
	s.doJSON(http.MethodPost, "/api/vaults/"+added.ID+"/remove", aliceCookie, map[string]any{}, http.StatusOK, &removed)
	if !removed["ok"] {
		t.Fatalf("remove response = %+v", removed)
	}
	s.doJSON(http.MethodGet, "/api/vaults", aliceCookie, nil, http.StatusOK, &listResp)
	if len(listResp.Vaults) != 0 {
		t.Fatalf("vaults after remove = %+v, want empty", listResp.Vaults)
	}
	if resp, _ := s.do(http.MethodGet, "/api/vaults/"+added.ID+"/status", aliceCookie, nil, nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status after remove = %d, want 404", resp.StatusCode)
	}
}

func TestChatDisabledWhenModelAbsent(t *testing.T) {
	t.Parallel()
	s := newTestStack(t, stackOptions{disableModel: true})
	const sub = "ao-nochat-102"
	s.fixture.AddUser(sub, 4202)
	cookie := s.signIn(sub, "nochat@atomicobject.com", "nochat-gh", 4202)

	var me struct {
		Linked        bool `json:"linked"`
		ChatAvailable bool `json:"chatAvailable"`
	}
	s.doJSON(http.MethodGet, "/api/me", cookie, nil, http.StatusOK, &me)
	if !me.Linked || me.ChatAvailable {
		t.Fatalf("/api/me = %+v, want linked=true chatAvailable=false", me)
	}

	var v vaultcatalog.Vault
	s.doJSON(http.MethodPost, "/api/vaults", cookie, map[string]any{
		"repoId": s.binding.RepoID, "branch": s.binding.Branch, "name": "Read Only",
	}, http.StatusOK, &v)
	st := s.openStatus(cookie, v.ID)
	var sr struct {
		Results []struct{ Handle string } `json:"results"`
	}
	s.doJSON(http.MethodPost, "/api/vaults/"+v.ID+"/search", cookie, map[string]any{
		"generation": st.Generation, "query": "alphaquartz",
	}, http.StatusOK, &sr)
	if len(sr.Results) != 1 {
		t.Fatalf("search results = %+v", sr.Results)
	}
	if resp, _ := s.do(http.MethodPost, "/api/vaults/"+v.ID+"/consent", cookie, map[string]any{"enabled": true}, nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("consent enable without model = %d, want 403", resp.StatusCode)
	}
	if resp, _ := s.do(http.MethodPost, "/api/vaults/"+v.ID+"/chat", cookie, map[string]any{
		"generation": st.Generation, "handle": sr.Results[0].Handle, "question": "Hello?",
	}, nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("chat without model = %d, want 403", resp.StatusCode)
	}
}

func TestWrongUserAndPeerIsolation(t *testing.T) {
	t.Parallel()
	s := newTestStack(t, stackOptions{})
	const (
		aliceSub   = "ao-alice-201"
		bobSub     = "ao-bob-202"
		mallorySub = "ao-mallory-203"
	)
	s.fixture.AddUser(aliceSub, 5101)
	s.fixture.AddUser(bobSub, 5102)
	s.fixture.AddUser(mallorySub, 5103)
	s.fixture.SetAccess(mallorySub, false)

	aliceCookie := s.signIn(aliceSub, "alice@atomicobject.com", "alice-gh", 5101)
	bobCookie := s.signIn(bobSub, "bob@atomicobject.com", "bob-gh", 5102)
	malloryCookie := s.signIn(mallorySub, "mallory@atomicobject.com", "mallory-gh", 5103)

	// Alice adds vault, opens it, searches, and enables chat consent.
	var v vaultcatalog.Vault
	s.doJSON(http.MethodPost, "/api/vaults", aliceCookie, map[string]any{
		"repoId": s.binding.RepoID, "branch": s.binding.Branch, "name": "Alice Vault",
	}, http.StatusOK, &v)
	s.doJSON(http.MethodPost, "/api/vaults/"+v.ID+"/consent", aliceCookie, map[string]any{"enabled": true}, http.StatusOK, &v)
	st := s.openStatus(aliceCookie, v.ID)
	var sr struct {
		Results []struct{ Handle string } `json:"results"`
	}
	s.doJSON(http.MethodPost, "/api/vaults/"+v.ID+"/search", aliceCookie, map[string]any{
		"generation": st.Generation, "query": "alphaquartz",
	}, http.StatusOK, &sr)
	handle := sr.Results[0].Handle

	// Knowing the exact opaque vault ID grants Bob (who has not added it) zero access.
	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/api/vaults/" + v.ID + "/status", nil},
		{http.MethodPost, "/api/vaults/" + v.ID + "/browse", map[string]any{"generation": st.Generation, "offset": 0}},
		{http.MethodPost, "/api/vaults/" + v.ID + "/search", map[string]any{"generation": st.Generation, "query": "alphaquartz"}},
		{http.MethodPost, "/api/vaults/" + v.ID + "/read", map[string]any{"generation": st.Generation, "handle": handle}},
		{http.MethodPost, "/api/vaults/" + v.ID + "/chat", map[string]any{"generation": st.Generation, "handle": handle, "question": "leak?"}},
		{http.MethodPost, "/api/vaults/" + v.ID + "/consent", map[string]any{"enabled": true}},
		{http.MethodPost, "/api/vaults/" + v.ID + "/remove", map[string]any{}},
	} {
		resp, body := s.do(tc.method, tc.path, bobCookie, tc.body, nil)
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("bob %s %s = %d %q, want 404", tc.method, tc.path, resp.StatusCode, string(body))
		}
	}

	// Unauthorized user Mallory sees no repos, cannot add the repo, and cannot touch Alice's vault.
	var malRepos struct {
		Repositories []vaultcatalog.Repository `json:"repositories"`
	}
	s.doJSON(http.MethodGet, "/api/repositories", malloryCookie, nil, http.StatusOK, &malRepos)
	if len(malRepos.Repositories) != 0 {
		t.Fatalf("mallory saw unauthorized repositories: %+v", malRepos.Repositories)
	}
	if resp, _ := s.do(http.MethodPost, "/api/vaults", malloryCookie, map[string]any{
		"repoId": s.binding.RepoID, "branch": s.binding.Branch, "name": "Stolen",
	}, nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("mallory add unauthorized repo = %d, want 403", resp.StatusCode)
	}
	if resp, _ := s.do(http.MethodPost, "/api/vaults/"+v.ID+"/read", malloryCookie, map[string]any{
		"generation": st.Generation, "handle": handle,
	}, nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("mallory read alice vault = %d, want 404", resp.StatusCode)
	}

	// Bob adds the same repo+branch independently: Bob has chat=false even though Alice consented.
	var bobVault vaultcatalog.Vault
	s.doJSON(http.MethodPost, "/api/vaults", bobCookie, map[string]any{
		"repoId": s.binding.RepoID, "branch": s.binding.Branch, "name": "Bob Vault",
	}, http.StatusOK, &bobVault)
	if bobVault.ID != v.ID || bobVault.Chat {
		t.Fatalf("bob vault = %+v, want same opaque ID with chat=false", bobVault)
	}
	if resp, _ := s.do(http.MethodPost, "/api/vaults/"+bobVault.ID+"/chat", bobCookie, map[string]any{
		"generation": st.Generation, "handle": handle, "question": "hi",
	}, nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("bob chat without own consent = %d, want 403", resp.StatusCode)
	}

	// Alice disabling consent and removing her entry cannot affect Bob's membership or reads.
	s.doJSON(http.MethodPost, "/api/vaults/"+v.ID+"/consent", aliceCookie, map[string]any{"enabled": false}, http.StatusOK, nil)
	s.doJSON(http.MethodPost, "/api/vaults/"+v.ID+"/remove", aliceCookie, map[string]any{}, http.StatusOK, nil)
	var bobRead struct {
		Content string `json:"content"`
	}
	s.doJSON(http.MethodPost, "/api/vaults/"+bobVault.ID+"/read", bobCookie, map[string]any{
		"generation": st.Generation, "handle": handle,
	}, http.StatusOK, &bobRead)
	if !strings.Contains(bobRead.Content, "alphaquartz") {
		t.Fatalf("bob read after alice removed vault = %q", bobRead.Content)
	}
	if calls, _, _, _ := s.model.snapshot(); calls != 0 {
		t.Fatalf("model should not have been called in isolation test: %d", calls)
	}
}

func TestForgedInputOriginAndTransportGuards(t *testing.T) {
	t.Parallel()
	// Constructor validation for cloudapp.New and cloudapp.NewRegistry.
	t.Run("constructor_guards", func(t *testing.T) {
		validAssets := testAssetsFS()
		missingIndex := fstest.MapFS{"assets/app.js": &fstest.MapFile{Data: []byte("x")}}
		if _, err := cloudapp.New(cloudapp.Config{Origin: "http://127.0.0.1", Assets: validAssets}); err == nil {
			t.Fatal("accepted non-https origin")
		}
		if _, err := cloudapp.New(cloudapp.Config{Origin: "https://127.0.0.1/path", Assets: validAssets}); err == nil {
			t.Fatal("accepted origin with path")
		}
		if _, err := cloudapp.New(cloudapp.Config{Origin: "https://127.0.0.1", Assets: missingIndex}); err == nil {
			t.Fatal("accepted missing index.html")
		}
		worldDir := filepath.Join(t.TempDir(), "public")
		if err := os.MkdirAll(worldDir, 0o755); err != nil {
			t.Fatal(err)
		}
		_ = os.Chmod(worldDir, 0o755)
		if _, err := cloudapp.NewRegistry(context.Background(), cloudapp.ReaderConfig{
			Root: worldDir, Artifacts: sharedArtifactsDir, Run: "run-1",
			Key: [32]byte{1}, WebhookSecret: bytes.Repeat([]byte("s"), 32), Limit: 1,
		}); err == nil {
			t.Fatal("accepted invalid or non-private registry config")
		}
	})

	s := newTestStack(t, stackOptions{})
	const sub = "ao-forged-301"
	s.fixture.AddUser(sub, 6101)
	cookie := s.signIn(sub, "forged@atomicobject.com", "forged-gh", 6101)

	var v vaultcatalog.Vault
	s.doJSON(http.MethodPost, "/api/vaults", cookie, map[string]any{
		"repoId": s.binding.RepoID, "branch": s.binding.Branch, "name": "Forged Test",
	}, http.StatusOK, &v)
	st := s.openStatus(cookie, v.ID)
	var sr struct {
		Results []struct{ Handle string } `json:"results"`
	}
	s.doJSON(http.MethodPost, "/api/vaults/"+v.ID+"/search", cookie, map[string]any{
		"generation": st.Generation, "query": "alphaquartz",
	}, http.StatusOK, &sr)
	validHandle := sr.Results[0].Handle

	// Direct ServeHTTP transport / Host / clean-path / RawPath checks.
	t.Run("transport_host_and_path", func(t *testing.T) {
		nonTLS := httptest.NewRequest(http.MethodGet, "http://"+strings.TrimPrefix(s.originURL, "https://")+"/api/me", nil)
		nonTLS.AddCookie(cookie)
		w := httptest.NewRecorder()
		s.server.ServeHTTP(w, nonTLS)
		if w.Code != http.StatusForbidden {
			t.Fatalf("non-TLS = %d, want 403", w.Code)
		}

		wrongHost := httptest.NewRequest(http.MethodGet, s.originURL+"/api/me", nil)
		wrongHost.Host = "evil.example"
		wrongHost.AddCookie(cookie)
		w = httptest.NewRecorder()
		s.server.ServeHTTP(w, wrongHost)
		if w.Code != http.StatusForbidden {
			t.Fatalf("wrong host = %d, want 403", w.Code)
		}

		for _, dirty := range []string{"/api//me", "/api/../api/me", "/assets/../index.html"} {
			req := httptest.NewRequest(http.MethodGet, s.originURL+dirty, nil)
			req.AddCookie(cookie)
			w = httptest.NewRecorder()
			s.server.ServeHTTP(w, req)
			if w.Code != http.StatusForbidden {
				t.Fatalf("dirty path %q = %d, want 403", dirty, w.Code)
			}
		}

		rawPathReq := httptest.NewRequest(http.MethodGet, s.originURL+"/api/me", nil)
		rawPathReq.URL.RawPath = "/api/%6de"
		rawPathReq.AddCookie(cookie)
		w = httptest.NewRecorder()
		s.server.ServeHTTP(w, rawPathReq)
		if w.Code != http.StatusForbidden {
			t.Fatalf("RawPath = %d, want 403", w.Code)
		}
	})

	// Origin and Sec-Fetch-Site checks.
	t.Run("origin_and_fetch_metadata", func(t *testing.T) {
		validBody := map[string]any{"repoId": s.binding.RepoID, "branch": s.binding.Branch, "name": "Test"}
		for _, tc := range []struct {
			name    string
			method  string
			path    string
			body    any
			origins []string
			sites   []string
			want    int
		}{
			{"post_missing_origin", http.MethodPost, "/api/vaults", validBody, nil, nil, http.StatusForbidden},
			{"post_evil_origin", http.MethodPost, "/api/vaults", validBody, []string{"https://evil.example"}, nil, http.StatusForbidden},
			{"post_null_origin", http.MethodPost, "/api/vaults", validBody, []string{"null"}, nil, http.StatusForbidden},
			{"post_prefix_origin", http.MethodPost, "/api/vaults", validBody, []string{s.originURL + ".evil"}, nil, http.StatusForbidden},
			{"post_duplicate_origin", http.MethodPost, "/api/vaults", validBody, []string{s.originURL, s.originURL}, nil, http.StatusForbidden},
			{"post_cross_site", http.MethodPost, "/api/vaults", validBody, []string{s.originURL}, []string{"cross-site"}, http.StatusForbidden},
			{"get_evil_origin", http.MethodGet, "/api/me", nil, []string{"https://evil.example"}, nil, http.StatusForbidden},
			{"get_cross_site", http.MethodGet, "/api/me", nil, nil, []string{"cross-site"}, http.StatusForbidden},
			{"get_duplicate_site_header", http.MethodGet, "/api/me", nil, nil, []string{"same-origin", "cross-site"}, http.StatusForbidden},
			{"logout_missing_origin", http.MethodPost, "/auth/logout", nil, nil, nil, http.StatusForbidden},
			{"logout_evil_origin", http.MethodPost, "/auth/logout", nil, []string{"https://evil.example"}, nil, http.StatusForbidden},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var rdr *bytes.Reader
				if tc.body != nil {
					b, _ := json.Marshal(tc.body)
					rdr = bytes.NewReader(b)
				} else {
					rdr = bytes.NewReader(nil)
				}
				req, err := http.NewRequest(tc.method, s.originURL+tc.path, rdr)
				if err != nil {
					t.Fatal(err)
				}
				req.AddCookie(cookie)
				if tc.method == http.MethodPost && strings.HasPrefix(tc.path, "/api/") {
					req.Header.Set("Content-Type", "application/json")
				}
				for _, o := range tc.origins {
					req.Header.Add("Origin", o)
				}
				for _, site := range tc.sites {
					req.Header.Add("Sec-Fetch-Site", site)
				}
				resp, err := s.client.Do(req)
				if err != nil {
					t.Fatal(err)
				}
				resp.Body.Close()
				if resp.StatusCode != tc.want {
					t.Fatalf("%s: status=%d want=%d", tc.name, resp.StatusCode, tc.want)
				}
			})
		}
		// Session must still be alive after forged logout attempts.
		if resp, _ := s.do(http.MethodGet, "/api/me", cookie, nil, nil); resp.StatusCode != http.StatusOK {
			t.Fatalf("forged logout revoked session: %d", resp.StatusCode)
		}
	})

	// Methods, content types, query strings, and static assets.
	t.Run("methods_content_type_and_assets", func(t *testing.T) {
		if resp, _ := s.do(http.MethodGet, "/assets/app.js", nil, nil, nil); resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /assets/app.js = %d, want 200", resp.StatusCode)
		}
		if resp, _ := s.do(http.MethodGet, "/assets/app.js.map", nil, nil, nil); resp.StatusCode != http.StatusNotFound {
			t.Fatalf("GET source map = %d, want 404", resp.StatusCode)
		}
		if resp, _ := s.do(http.MethodPost, "/", cookie, "{}", nil); resp.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("POST / = %d, want 405", resp.StatusCode)
		}
		if resp, _ := s.do(http.MethodPut, "/api/me", cookie, nil, nil); resp.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("PUT /api/me = %d, want 405", resp.StatusCode)
		}
		if resp, _ := s.do(http.MethodGet, "/api/me?extra=1", cookie, nil, nil); resp.StatusCode != http.StatusNotFound {
			t.Fatalf("GET /api/me?extra=1 = %d, want 404", resp.StatusCode)
		}
		if resp, _ := s.do(http.MethodGet, "/api/unknown", cookie, nil, nil); resp.StatusCode != http.StatusNotFound {
			t.Fatalf("GET /api/unknown = %d, want 404", resp.StatusCode)
		}
		if resp, _ := s.do(http.MethodPost, "/api/vaults", cookie, `{"repoId":13,"branch":"main","name":"x"}`, map[string]string{
			"Content-Type": "text/plain",
		}); resp.StatusCode != http.StatusUnsupportedMediaType {
			t.Fatalf("wrong Content-Type = %d, want 415", resp.StatusCode)
		}
		if resp, _ := s.do(http.MethodPost, "/api/vaults", cookie, `{"repoId":13,"branch":"main","name":"x"}`, map[string]string{
			"Content-Type": "",
		}); resp.StatusCode != http.StatusUnsupportedMediaType {
			t.Fatalf("missing Content-Type = %d, want 415", resp.StatusCode)
		}
	})

	// Strict JSON decoder and forged input rejection.
	t.Run("forged_json_and_params", func(t *testing.T) {
		longName := strings.Repeat("a", 257)
		longQuestion := strings.Repeat("q", 4097)
		cases := []struct {
			name   string
			method string
			path   string
			body   any
			want   int
		}{
			{"add_extra_field", http.MethodPost, "/api/vaults", `{"repoId":13,"branch":"main","name":"ok","extra":1}`, http.StatusBadRequest},
			{"add_duplicate_key", http.MethodPost, "/api/vaults", `{"repoId":13,"repoId":13,"branch":"main","name":"ok"}`, http.StatusBadRequest},
			{"add_missing_field", http.MethodPost, "/api/vaults", `{"repoId":13,"branch":"main"}`, http.StatusBadRequest},
			{"add_null_field", http.MethodPost, "/api/vaults", `{"repoId":13,"branch":null,"name":"ok"}`, http.StatusBadRequest},
			{"add_trailing_token", http.MethodPost, "/api/vaults", `{"repoId":13,"branch":"main","name":"ok"}{}`, http.StatusBadRequest},
			{"add_array", http.MethodPost, "/api/vaults", `[]`, http.StatusBadRequest},
			{"add_zero_repo", http.MethodPost, "/api/vaults", `{"repoId":0,"branch":"main","name":"ok"}`, http.StatusBadRequest},
			{"add_blank_name", http.MethodPost, "/api/vaults", `{"repoId":13,"branch":"main","name":"   "}`, http.StatusBadRequest},
			{"add_long_name", http.MethodPost, "/api/vaults", fmt.Sprintf(`{"repoId":13,"branch":"main","name":%q}`, longName), http.StatusBadRequest},
			{"post_repositories", http.MethodPost, "/api/repositories", `{}`, http.StatusBadRequest},
			{"branches_non_numeric", http.MethodGet, "/api/repositories/abc/branches", nil, http.StatusBadRequest},
			{"branches_zero", http.MethodGet, "/api/repositories/0/branches", nil, http.StatusBadRequest},
			{"invalid_vault_label", http.MethodGet, "/api/vaults/bad$label/status", nil, http.StatusNotFound},
			{"remove_with_extra_field", http.MethodPost, "/api/vaults/" + v.ID + "/remove", `{"force":true}`, http.StatusBadRequest},
			{"consent_null", http.MethodPost, "/api/vaults/" + v.ID + "/consent", `{"enabled":null}`, http.StatusBadRequest},
			{"consent_trailing", http.MethodPost, "/api/vaults/" + v.ID + "/consent", `{"enabled":true}{}`, http.StatusBadRequest},
			{"search_zero_gen", http.MethodPost, "/api/vaults/" + v.ID + "/search", `{"generation":0,"query":"alpha"}`, http.StatusBadRequest},
			{"search_blank_query", http.MethodPost, "/api/vaults/" + v.ID + "/search", `{"generation":1,"query":"   "}`, http.StatusBadRequest},
			{"search_stale_gen", http.MethodPost, "/api/vaults/" + v.ID + "/search", `{"generation":999,"query":"alpha"}`, http.StatusConflict},
			{"read_forged_handle", http.MethodPost, "/api/vaults/" + v.ID + "/read", `{"generation":1,"handle":"../etc/passwd"}`, http.StatusBadRequest},
			{"read_stale_gen", http.MethodPost, "/api/vaults/" + v.ID + "/read", fmt.Sprintf(`{"generation":999,"handle":%q}`, validHandle), http.StatusConflict},
			{"chat_empty_question", http.MethodPost, "/api/vaults/" + v.ID + "/chat", fmt.Sprintf(`{"generation":1,"handle":%q,"question":"   "}`, validHandle), http.StatusBadRequest},
			{"chat_long_question", http.MethodPost, "/api/vaults/" + v.ID + "/chat", fmt.Sprintf(`{"generation":1,"handle":%q,"question":%q}`, validHandle, longQuestion), http.StatusBadRequest},
			{"chat_missing_question", http.MethodPost, "/api/vaults/" + v.ID + "/chat", fmt.Sprintf(`{"generation":1,"handle":%q}`, validHandle), http.StatusBadRequest},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				resp, body := s.do(tc.method, tc.path, cookie, tc.body, nil)
				if resp.StatusCode != tc.want {
					t.Fatalf("%s: status=%d want=%d body=%q", tc.name, resp.StatusCode, tc.want, string(body))
				}
			})
		}
	})
}

// hookReaders wraps a real cloudapp.Registry so tests can pause immediately
// after the reader produces a queued result, allowing logout to race delivery.
type hookReaders struct {
	base cloudapp.Readers
	mu   sync.Mutex
	hook func(op string)
}

func (h *hookReaders) setHook(fn func(op string)) {
	h.mu.Lock()
	h.hook = fn
	h.mu.Unlock()
}

func (h *hookReaders) runHook(op string) {
	h.mu.Lock()
	fn := h.hook
	h.mu.Unlock()
	if fn != nil {
		fn(op)
	}
}

func (h *hookReaders) Open(ctx context.Context, subject string, v vaultcatalog.Vault) (cloudapp.Reader, error) {
	r, err := h.base.Open(ctx, subject, v)
	if err != nil {
		return nil, err
	}
	return &hookReader{Reader: r, parent: h}, nil
}

func (h *hookReaders) Webhook(w http.ResponseWriter, r *http.Request) {
	h.base.Webhook(w, r)
}

type hookReader struct {
	cloudapp.Reader
	parent *hookReaders
}

func (r *hookReader) Status(ctx context.Context, subject string) (hosted.Status, error) {
	st, err := r.Reader.Status(ctx, subject)
	if err == nil {
		r.parent.runHook("status")
	}
	return st, err
}

func (r *hookReader) Search(ctx context.Context, subject string, generation int64, query string) ([]string, error) {
	handles, err := r.Reader.Search(ctx, subject, generation, query)
	if err == nil {
		r.parent.runHook("search")
	}
	return handles, err
}

func (r *hookReader) Read(ctx context.Context, subject string, generation int64, handle string) ([]byte, error) {
	body, err := r.Reader.Read(ctx, subject, generation, handle)
	if err == nil {
		r.parent.runHook("read")
	}
	return body, err
}

func (r *hookReader) Turn(ctx context.Context, subject string, generation int64, session func(context.Context) error) (controller.TurnLease, error) {
	return r.Reader.Turn(ctx, subject, generation, session)
}

func TestLogoutRacingQueuedResult(t *testing.T) {
	t.Parallel()
	var hooks *hookReaders
	s := newTestStack(t, stackOptions{
		wrapReaders: func(base cloudapp.Readers) cloudapp.Readers {
			hooks = &hookReaders{base: base}
			return hooks
		},
	})

	const (
		sub   = "ao-race-401"
		email = "race@atomicobject.com"
		login = "race-gh"
		ghID  = int64(7101)
	)
	s.fixture.AddUser(sub, ghID)

	// Establish initial vault and a second independent browser session for the same user.
	setupCookie := s.signIn(sub, email, login, ghID)
	peerCookie := s.signIn(sub, email, "", 0) // Inherits active GitHub link with separate session ID.

	var v vaultcatalog.Vault
	s.doJSON(http.MethodPost, "/api/vaults", setupCookie, map[string]any{
		"repoId": s.binding.RepoID, "branch": s.binding.Branch, "name": "Race Vault",
	}, http.StatusOK, &v)
	s.doJSON(http.MethodPost, "/api/vaults/"+v.ID+"/consent", setupCookie, map[string]any{"enabled": true}, http.StatusOK, &v)

	st := s.openStatus(setupCookie, v.ID)
	var sr struct {
		Results []struct{ Handle string } `json:"results"`
	}
	s.doJSON(http.MethodPost, "/api/vaults/"+v.ID+"/search", setupCookie, map[string]any{
		"generation": st.Generation, "query": "alphaquartz",
	}, http.StatusOK, &sr)
	handle := sr.Results[0].Handle

	// Deterministic queued-result race: pause right after backend produces result,
	// complete POST /auth/logout, then release the queued result.
	for _, tc := range []struct {
		name     string
		hookOp   string
		method   string
		path     string
		body     any
		canary   string
		useModel bool
	}{
		{"status", "status", http.MethodGet, "/api/vaults/" + v.ID + "/status", nil, s.head, false},
		{"search", "search", http.MethodPost, "/api/vaults/" + v.ID + "/search", map[string]any{"generation": st.Generation, "query": "alphaquartz"}, handle, false},
		{"read", "read", http.MethodPost, "/api/vaults/" + v.ID + "/read", map[string]any{"generation": st.Generation, "handle": handle}, "alphaquartz", false},
		{"chat", "chat", http.MethodPost, "/api/vaults/" + v.ID + "/chat", map[string]any{"generation": st.Generation, "handle": handle, "question": "secret?"}, "Synthetic answer", true},
	} {
		t.Run("deterministic_"+tc.name, func(t *testing.T) {
			victimCookie := s.signIn(sub, email, "", 0)

			paused := make(chan struct{})
			release := make(chan struct{})
			var once sync.Once
			triggerPause := func() {
				once.Do(func() {
					close(paused)
					<-release
				})
			}

			if tc.useModel {
				s.model.setHooks(nil, nil, func(context.Context, modelcall.Turn) {
					triggerPause()
				})
				defer s.model.setHooks(nil, nil, nil)
			} else {
				hooks.setHook(func(op string) {
					if op == tc.hookOp {
						triggerPause()
					}
				})
				defer hooks.setHook(nil)
			}

			type result struct {
				code int
				body string
			}
			done := make(chan result, 1)
			go func() {
				resp, body := s.do(tc.method, tc.path, victimCookie, tc.body, nil)
				done <- result{resp.StatusCode, string(body)}
			}()

			select {
			case <-paused:
			case <-time.After(5 * time.Second):
				close(release)
				t.Fatalf("%s never reached queued-result barrier", tc.name)
			}

			if code := s.logout(victimCookie); code != http.StatusSeeOther {
				close(release)
				t.Fatalf("logout = %d, want 303", code)
			}
			close(release)

			res := <-done
			if strings.Contains(res.body, tc.canary) {
				t.Fatalf("%s leaked queued result %q after logout: code=%d body=%q", tc.name, tc.canary, res.code, res.body)
			}
			if res.code == http.StatusOK {
				t.Fatalf("%s returned 200 after logout: %q", tc.name, res.body)
			}
			if res.code != http.StatusUnauthorized || res.body != "" {
				t.Fatalf("%s queued result after logout = %d %q, want empty 401", tc.name, res.code, res.body)
			}
			// Subsequent request on the logged-out cookie must fail with 401.
			if resp, _ := s.do(http.MethodGet, "/api/me", victimCookie, nil, nil); resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("post-logout /api/me = %d, want 401", resp.StatusCode)
			}
			// Independent peer browser session for the same user must remain live.
			var peerRead struct {
				Content string `json:"content"`
			}
			s.doJSON(http.MethodPost, "/api/vaults/"+v.ID+"/read", peerCookie, map[string]any{
				"generation": st.Generation, "handle": handle,
			}, http.StatusOK, &peerRead)
			if !strings.Contains(peerRead.Content, "alphaquartz") {
				t.Fatalf("peer session broken by victim logout: %q", peerRead.Content)
			}
		})
	}

	// Concurrent race stress under -race: parallel reads/searches vs live POST /auth/logout.
	t.Run("concurrent_stress", func(t *testing.T) {
		victimCookie := s.signIn(sub, email, "", 0)
		var wg sync.WaitGroup
		start := make(chan struct{})
		errCh := make(chan error, 16)
		for i := range 8 {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				<-start
				for range 5 {
					var resp *http.Response
					var body []byte
					if idx%2 == 0 {
						resp, body = s.do(http.MethodPost, "/api/vaults/"+v.ID+"/read", victimCookie, map[string]any{
							"generation": st.Generation, "handle": handle,
						}, nil)
					} else {
						resp, body = s.do(http.MethodPost, "/api/vaults/"+v.ID+"/search", victimCookie, map[string]any{
							"generation": st.Generation, "query": "alphaquartz",
						}, nil)
					}
					if resp.StatusCode != http.StatusOK && bytes.Contains(body, []byte("alphaquartz")) {
						errCh <- fmt.Errorf("non-200 response (%d) leaked note body", resp.StatusCode)
						return
					}
				}
			}(i)
		}
		close(start)
		time.Sleep(5 * time.Millisecond)
		if code := s.logout(victimCookie); code != http.StatusSeeOther {
			t.Fatalf("stress logout = %d, want 303", code)
		}
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Fatal(err)
		}
		if resp, _ := s.do(http.MethodPost, "/api/vaults/"+v.ID+"/read", victimCookie, map[string]any{
			"generation": st.Generation, "handle": handle,
		}, nil); resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("read after stress logout = %d, want 401", resp.StatusCode)
		}
	})
}

func TestWebhookInvalidationAndRefresh(t *testing.T) {
	t.Parallel()
	s := newTestStack(t, stackOptions{})
	const (
		aliceSub  = "ao-hook-alice"
		bobSub    = "ao-hook-bob"
		aliceGHID = int64(8101)
		bobGHID   = int64(8102)
	)
	s.fixture.AddUser(aliceSub, aliceGHID)
	s.fixture.AddUser(bobSub, bobGHID)
	aliceCookie := s.signIn(aliceSub, "alice@atomicobject.com", "alice-gh", aliceGHID)
	bobCookie := s.signIn(bobSub, "bob@atomicobject.com", "bob-gh", bobGHID)

	// Method, signature, and body size guards on /webhook.
	if resp, _ := s.do(http.MethodGet, "/webhook", nil, nil, nil); resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("GET /webhook = %d, want 405", resp.StatusCode)
	}
	pushPayload := map[string]any{
		"installation": map[string]any{"id": s.binding.InstallationID},
		"repository": map[string]any{
			"id":    s.binding.RepoID,
			"owner": map[string]any{"id": s.binding.OwnerID},
		},
		"ref":   "refs/heads/" + s.binding.Branch,
		"after": s.head,
	}
	badSecret := bytes.Repeat([]byte("x"), 32)
	if resp, _ := s.sendSignedWebhook("push", "deliv-bad-sig", pushPayload, badSecret); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("webhook with bad signature = %d, want 401", resp.StatusCode)
	}
	oversized := bytes.Repeat([]byte("a"), ingress.DefaultMaxBodyBytes+64)
	if resp, _ := s.do(http.MethodPost, "/webhook", nil, oversized, map[string]string{
		"Origin":              "",
		"X-GitHub-Event":      "push",
		"X-GitHub-Delivery":   "deliv-too-big",
		"X-Hub-Signature-256": "sha256=" + strings.Repeat("0", 64),
	}); resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized webhook = %d, want 413", resp.StatusCode)
	}

	// Signed webhook before any vault is active returns 204.
	if resp, _ := s.sendSignedWebhook("push", "deliv-inactive", pushPayload, s.webhookSecret); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("webhook for inactive vault = %d, want 204", resp.StatusCode)
	}

	// Both Alice and Bob add and open the vault at generation 1 (populating warm read grants).
	var v vaultcatalog.Vault
	s.doJSON(http.MethodPost, "/api/vaults", aliceCookie, map[string]any{
		"repoId": s.binding.RepoID, "branch": s.binding.Branch, "name": "Hook Vault",
	}, http.StatusOK, &v)
	s.doJSON(http.MethodPost, "/api/vaults", bobCookie, map[string]any{
		"repoId": s.binding.RepoID, "branch": s.binding.Branch, "name": "Hook Vault",
	}, http.StatusOK, nil)

	st1 := s.openStatus(aliceCookie, v.ID)
	_ = s.openStatus(bobCookie, v.ID)
	var sr1 struct {
		Results []struct{ Handle string } `json:"results"`
	}
	s.doJSON(http.MethodPost, "/api/vaults/"+v.ID+"/search", aliceCookie, map[string]any{
		"generation": st1.Generation, "query": "alphaquartz",
	}, http.StatusOK, &sr1)
	handle1 := sr1.Results[0].Handle
	s.doJSON(http.MethodPost, "/api/vaults/"+v.ID+"/read", aliceCookie, map[string]any{
		"generation": st1.Generation, "handle": handle1,
	}, http.StatusOK, nil)
	s.doJSON(http.MethodPost, "/api/vaults/"+v.ID+"/read", bobCookie, map[string]any{
		"generation": st1.Generation, "handle": handle1,
	}, http.StatusOK, nil)

	// Revoke Alice in GitHub and deliver a signed member.removed webhook (no Origin header).
	s.fixture.SetAccess(aliceSub, false)
	memberRemoved := map[string]any{
		"action":       "removed",
		"installation": map[string]any{"id": s.binding.InstallationID},
		"repository": map[string]any{
			"id":    s.binding.RepoID,
			"owner": map[string]any{"id": s.binding.OwnerID},
		},
		"member": map[string]any{"id": aliceGHID},
	}
	if resp, body := s.sendSignedWebhook("member", "deliv-alice-removed", memberRemoved, s.webhookSecret); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("member removed webhook = %d %q, want 202", resp.StatusCode, string(body))
	}

	// Alice's warm 1-hour read permission must be invalidated immediately; Bob stays allowed.
	if resp, _ := s.do(http.MethodPost, "/api/vaults/"+v.ID+"/read", aliceCookie, map[string]any{
		"generation": st1.Generation, "handle": handle1,
	}, nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("alice read after member.removed webhook = %d, want 403", resp.StatusCode)
	}
	if resp, _ := s.do(http.MethodGet, "/api/vaults/"+v.ID+"/status", aliceCookie, nil, nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("alice status after member.removed webhook = %d, want 403", resp.StatusCode)
	}
	var bobRead struct {
		Content string `json:"content"`
	}
	s.doJSON(http.MethodPost, "/api/vaults/"+v.ID+"/read", bobCookie, map[string]any{
		"generation": st1.Generation, "handle": handle1,
	}, http.StatusOK, &bobRead)
	if !strings.Contains(bobRead.Content, "alphaquartz") {
		t.Fatalf("bob read disrupted by alice removal: %q", bobRead.Content)
	}

	// Push a new real git commit to the bare origin and deliver a signed push webhook.
	newSHA := s.origin.commit(map[string][]byte{
		"gamma.md": []byte("# Gamma Update\n\nFresh gammazircon note from pushed commit.\n"),
	}, "add gamma note")
	pushPayload["after"] = newSHA
	if resp, body := s.sendSignedWebhook("push", "deliv-push-gamma", pushPayload, s.webhookSecret); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("push webhook = %d %q, want 202", resp.StatusCode, string(body))
	}

	// Wait for the background controller worker to publish generation 2 for the new commit.
	// A transient 409 Conflict is expected if the generation swaps mid-status delivery.
	var st2 hosted.Status
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		resp, body := s.do(http.MethodGet, "/api/vaults/"+v.ID+"/status", bobCookie, nil, nil)
		if resp.StatusCode == http.StatusConflict {
			time.Sleep(25 * time.Millisecond)
			continue
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("poll status = %d %q, want 200 or 409", resp.StatusCode, string(body))
		}
		if err := json.Unmarshal(body, &st2); err != nil {
			t.Fatalf("decode status %q: %v", string(body), err)
		}
		if st2.Generation > st1.Generation && st2.Revision == newSHA && !st2.Stale {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if st2.Generation <= st1.Generation || st2.Revision != newSHA {
		t.Fatalf("vault did not advance after push webhook: got %+v, want rev=%s gen>%d", st2, newSHA, st1.Generation)
	}

	// Stale generation 1 requests now fail with 409 Conflict; generation 2 serves the new note.
	if resp, _ := s.do(http.MethodPost, "/api/vaults/"+v.ID+"/read", bobCookie, map[string]any{
		"generation": st1.Generation, "handle": handle1,
	}, nil); resp.StatusCode != http.StatusConflict {
		t.Fatalf("stale generation read = %d, want 409", resp.StatusCode)
	}
	var sr2 struct {
		Results []struct {
			Handle string `json:"handle"`
			Path   string `json:"path"`
		} `json:"results"`
	}
	s.doJSON(http.MethodPost, "/api/vaults/"+v.ID+"/search", bobCookie, map[string]any{
		"generation": st2.Generation, "query": "gammazircon",
	}, http.StatusOK, &sr2)
	if len(sr2.Results) != 1 || sr2.Results[0].Path != "gamma.md" {
		t.Fatalf("generation 2 search gammazircon = %+v", sr2.Results)
	}
	var read2 struct {
		Content string `json:"content"`
	}
	s.doJSON(http.MethodPost, "/api/vaults/"+v.ID+"/read", bobCookie, map[string]any{
		"generation": st2.Generation, "handle": sr2.Results[0].Handle,
	}, http.StatusOK, &read2)
	wantGamma := "# Gamma Update\n\nFresh gammazircon note from pushed commit.\n"
	if read2.Content != wantGamma {
		t.Fatalf("generation 2 read = %q, want %q", read2.Content, wantGamma)
	}
}

func TestRelinkSameVaultDifferentGitHubAccount(t *testing.T) {
	t.Parallel()
	s := newTestStack(t, stackOptions{})
	const sub = "ao-relink"
	const email = "relink@atomicobject.com"
	add := map[string]any{"repoId": s.binding.RepoID, "branch": s.binding.Branch, "name": "Project"}
	s.fixture.AddUser(sub, 801)
	a := s.signIn(sub, email, "first", 801)
	var v vaultcatalog.Vault
	s.doJSON(http.MethodPost, "/api/vaults", a, add, http.StatusOK, &v)
	first := s.openStatus(a, v.ID)
	path := "/api/vaults/" + v.ID
	s.doJSON(http.MethodPost, path+"/consent", a, map[string]bool{"enabled": true}, http.StatusOK, nil)
	s.fixture.AddUser(sub, 802)
	b := s.signIn(sub, email, "second", 802)
	s.doJSON(http.MethodGet, path+"/status", a, nil, http.StatusUnauthorized, nil)
	s.doJSON(http.MethodGet, path+"/status", b, nil, http.StatusNotFound, nil)
	var linked vaultcatalog.Vault
	s.doJSON(http.MethodPost, "/api/vaults", b, add, http.StatusOK, &linked)
	if linked.ID != v.ID || linked.Chat {
		t.Fatal("catalog or consent crossed identities")
	}
	if now := s.openStatus(b, linked.ID); now.Generation != first.Generation {
		t.Fatal("relink displaced shared reader")
	}
}
