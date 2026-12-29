//go:build cloudproto_docker

package cloudapp_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerclient"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/testcli"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/vaultcatalog"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/warmpool"
)

type dockerGuestFixture struct {
	artifactsDir string
	imageTag     string
}

func buildDockerGuestFixture(t *testing.T) *dockerGuestFixture {
	t.Helper()
	root, err := testcli.FindRepoRoot()
	if err != nil {
		t.Fatal(err)
	}
	build := func(dir, name string, args ...string) {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", name, err, out)
		}
	}
	dir := t.TempDir()
	build(filepath.Join(root, "tools/cloudproto/aws/relay"), "go", "build", "-mod=readonly", "-o", filepath.Join(dir, "relay"), ".")
	imageDir := t.TempDir()
	build(root, filepath.Join(root, "tools/cloudproto/cmd/cloudguest/build.sh"), "--test-recipient", filepath.Join(imageDir, "recipient"), filepath.Join(imageDir, "cloudguest"))
	const dockerfile = `FROM scratch
COPY --chmod=0555 cloudguest recipient /
USER 65532:65532
ENTRYPOINT ["/cloudguest"]
`
	if err := os.WriteFile(filepath.Join(imageDir, "Dockerfile"), []byte(dockerfile), 0600); err != nil {
		t.Fatal(err)
	}
	tag := fmt.Sprintf("rhizome-cloudproto-cloudapp-test:%d", time.Now().UnixNano())
	build(root, "docker", "build", "--pull=false", "--platform", "linux/arm64", "-q", "-t", tag, imageDir)
	t.Cleanup(func() {
		if out, err := exec.Command("docker", "image", "rm", tag).CombinedOutput(); err != nil {
			t.Errorf("remove fixture image: %v %s", err, out)
		}
	})
	return &dockerGuestFixture{artifactsDir: dir, imageTag: tag}
}

func TestCloudAppRealDockerScratchGuestEndToEnd(t *testing.T) {
	requirePOSIX(t)
	fx := buildDockerGuestFixture(t)

	_, issuerPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	poolCfg := warmpool.DefaultConfig()
	poolCfg.Floor = 1
	poolCfg.MaxHosts = 1
	poolCfg.SlotsPerHost = 2
	poolCfg.TargetSpares = 0
	poolCfg.Background = false
	poolCfg.Boot = func(ctx context.Context, _ string, _ int) (hosted.Guest, error) {
		return readerclient.StartDocker(ctx, fx.artifactsDir, fx.imageTag, issuerPriv)
	}
	pool, err := warmpool.New(poolCfg)
	if err != nil {
		t.Fatalf("warmpool.New: %v", err)
	}

	// Register pool cleanup after stack/registry cleanup finishes (LIFO order:
	// pool.Close runs AFTER stack's hs.Close + reg.Close), then assert zero leaks.
	t.Cleanup(func() {
		if err := pool.Close(); err != nil {
			t.Errorf("docker pool.Close: %v", err)
		}
		out, err := exec.Command("docker", "ps", "-a", "--filter", "ancestor="+fx.imageTag, "--quiet").Output()
		if err != nil || strings.TrimSpace(string(out)) != "" {
			t.Errorf("fixture containers remain: %v %s", err, out)
		}
	})

	s := newTestStack(t, stackOptions{pool: pool})
	const (
		aliceSub   = "ao-docker-alice"
		aliceEmail = "docker-alice@atomicobject.com"
		aliceLogin = "docker-alice-gh"
		aliceGHID  = int64(9101)
	)
	s.fixture.AddUser(aliceSub, aliceGHID)
	cookie := s.signIn(aliceSub, aliceEmail, aliceLogin, aliceGHID)

	// Add vault, open real scratch Docker guest via Registry, search, and read.
	var v vaultcatalog.Vault
	s.doJSON(http.MethodPost, "/api/vaults", cookie, map[string]any{
		"repoId": s.binding.RepoID, "branch": s.binding.Branch, "name": "Docker Alpha",
	}, http.StatusOK, &v)

	st := s.openStatus(cookie, v.ID)
	if st.Generation < 1 || st.Revision != s.head || st.Stale {
		t.Fatalf("docker status = %+v, want gen>=1 rev=%s", st, s.head)
	}

	var sr struct {
		Results []struct {
			Handle string `json:"handle"`
			Path   string `json:"path"`
		} `json:"results"`
	}
	s.doJSON(http.MethodPost, "/api/vaults/"+v.ID+"/search", cookie, map[string]any{
		"generation": st.Generation, "query": "alphaquartz",
	}, http.StatusOK, &sr)
	if len(sr.Results) != 1 || sr.Results[0].Path != "alpha.md" {
		t.Fatalf("docker search = %+v", sr.Results)
	}
	handle := sr.Results[0].Handle

	var rr struct {
		Content string `json:"content"`
	}
	s.doJSON(http.MethodPost, "/api/vaults/"+v.ID+"/read", cookie, map[string]any{
		"generation": st.Generation, "handle": handle,
	}, http.StatusOK, &rr)
	wantBody := "# Alpha Note\n\nSecret alphaquartz evidence for cloud reader.\n"
	if rr.Content != wantBody {
		t.Fatalf("docker read = %q, want %q", rr.Content, wantBody)
	}

	// Consent + chat signed by the real scratch Docker cloudguest container.
	s.doJSON(http.MethodPost, "/api/vaults/"+v.ID+"/consent", cookie, map[string]any{"enabled": true}, http.StatusOK, nil)
	var chatResp struct {
		Generation int64  `json:"generation"`
		Answer     string `json:"answer"`
	}
	chatReq := map[string]any{
		"generation": st.Generation, "handle": handle, "question": "What does alpha say?",
	}
	s.doJSON(http.MethodPost, "/api/vaults/"+v.ID+"/chat", cookie, chatReq, http.StatusOK, &chatResp)
	if chatResp.Generation != st.Generation || chatResp.Answer != "Synthetic answer for: What does alpha say?" {
		t.Fatalf("docker chat = %+v", chatResp)
	}

	calls, turn, digest, sig := s.model.snapshot()
	if calls != 1 || turn.Context != wantBody || turn.Revision != s.head || turn.Subject != aliceSub || turn.Vault != v.ID || turn.Lease == "" {
		t.Fatalf("docker model turn mismatch: calls=%d turn=%+v", calls, turn)
	}
	if len(turn.GuestKey) != ed25519.PublicKeySize || !ed25519.Verify(turn.GuestKey, readerwire.ModelTurnTranscript(digest), sig) {
		t.Fatalf("real Docker guest Ed25519 signature verification failed")
	}

	// Revoking consent blocks chat without contacting the synthetic model.
	s.doJSON(http.MethodPost, "/api/vaults/"+v.ID+"/consent", cookie, map[string]any{"enabled": false}, http.StatusOK, nil)
	if resp, _ := s.do(http.MethodPost, "/api/vaults/"+v.ID+"/chat", cookie, chatReq, nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("docker chat after consent revoke = %d, want 403", resp.StatusCode)
	}
	if callsNow, _, _, _ := s.model.snapshot(); callsNow != 1 {
		t.Fatalf("model contacted after consent revoke: %d", callsNow)
	}

	// Re-enable consent, revoke GitHub access and deliver signed member.removed webhook:
	// both read and chat must fail closed without contacting the model.
	s.doJSON(http.MethodPost, "/api/vaults/"+v.ID+"/consent", cookie, map[string]any{"enabled": true}, http.StatusOK, nil)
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
	if resp, body := s.sendSignedWebhook("member", "deliv-docker-revoke", memberRemoved, s.webhookSecret); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("docker member.removed webhook = %d %q, want 202", resp.StatusCode, string(body))
	}
	if resp, _ := s.do(http.MethodPost, "/api/vaults/"+v.ID+"/read", cookie, map[string]any{
		"generation": st.Generation, "handle": handle,
	}, nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("docker read after revocation = %d, want 403", resp.StatusCode)
	}
	if resp, _ := s.do(http.MethodPost, "/api/vaults/"+v.ID+"/chat", cookie, chatReq, nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("docker chat after revocation = %d, want 403", resp.StatusCode)
	}
	if callsNow, _, _, _ := s.model.snapshot(); callsNow != 1 {
		t.Fatalf("model contacted after access revocation: %d", callsNow)
	}
}
