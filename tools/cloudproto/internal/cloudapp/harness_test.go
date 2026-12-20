package cloudapp_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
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
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/cloudapp"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/cloudauth"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/cloudauth/authtest"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/confidential"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ghsource"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ghsource/fixture"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/modelcall"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerclient"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/vaultcatalog"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/warmpool"
)

var (
	sharedArtifactsDir string
	stackSem           = make(chan struct{}, 4)
)

func TestMain(m *testing.M) {
	if runtime.GOOS == "windows" {
		os.Exit(m.Run())
	}
	root, err := findRepoRoot()
	if err != nil {
		fmt.Fprintf(os.Stderr, "locate repo root: %v\n", err)
		os.Exit(1)
	}
	dir, err := os.MkdirTemp("", "cloudapp-artifacts-*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "mkdtemp artifacts: %v\n", err)
		os.Exit(1)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		_ = os.RemoveAll(dir)
		fmt.Fprintf(os.Stderr, "chmod artifacts: %v\n", err)
		os.Exit(1)
	}
	var (
		wg       sync.WaitGroup
		errMu    sync.Mutex
		buildErr error
	)
	for _, bin := range []string{"projectionwatch", "cloudseal"} {
		wg.Add(1)
		go func(bin string) {
			defer wg.Done()
			cmd := exec.Command("go", "build", "-mod=vendor", "-tags", "fts5", "-ldflags=-w",
				"-o", filepath.Join(dir, bin),
				"./tools/cloudproto/cmd/"+bin)
			cmd.Dir = root
			cmd.Env = append(os.Environ(), "CGO_ENABLED=1")
			if out, err := cmd.CombinedOutput(); err != nil {
				errMu.Lock()
				if buildErr == nil {
					buildErr = fmt.Errorf("build %s failed: %w\n%s", bin, err, out)
				}
				errMu.Unlock()
			}
		}(bin)
	}
	wg.Wait()
	if buildErr != nil {
		_ = os.RemoveAll(dir)
		fmt.Fprintf(os.Stderr, "%v\n", buildErr)
		os.Exit(1)
	}
	sharedArtifactsDir = dir
	code := m.Run()

	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func findRepoRoot() (string, error) {
	cur, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(cur, "go.mod")); err == nil {
			return cur, nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", errors.New("go.mod not found")
		}
		cur = parent
	}
}

func requirePOSIX(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("cloudapp integration tests require POSIX filesystem semantics")
	}
}

func gitTestEnv(home string) []string {
	return []string{
		"PATH=/usr/bin:/usr/local/bin:/opt/homebrew/bin:/bin",
		"HOME=" + home,
		"LANG=C",
		"LC_ALL=C",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_AUTHOR_NAME=Cloud Test Author",
		"GIT_AUTHOR_EMAIL=cloudtest@atomicobject.com",
		"GIT_COMMITTER_NAME=Cloud Test Committer",
		"GIT_COMMITTER_EMAIL=cloudtest@atomicobject.com",
	}
}

type gitOrigin struct {
	t      *testing.T
	home   string
	bare   string
	work   string
	branch string
}

func newGitOrigin(t *testing.T, branch string, initialFiles map[string][]byte) (*gitOrigin, string) {
	t.Helper()
	root := t.TempDir()
	home := filepath.Join(root, "home")
	bare := filepath.Join(root, "origin.git")
	work := filepath.Join(root, "work")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	g := &gitOrigin{t: t, home: home, bare: bare, work: work, branch: branch}
	g.run(root, "init", "--bare", "--initial-branch="+branch, bare)
	g.run(root, "init", "--initial-branch="+branch, work)
	g.run(work, "remote", "add", "origin", bare)
	sha := g.commit(initialFiles, "initial notes")
	return g, sha
}

func (g *gitOrigin) run(dir string, args ...string) string {
	g.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = gitTestEnv(g.home)
	out, err := cmd.CombinedOutput()
	if err != nil {
		g.t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (g *gitOrigin) commit(files map[string][]byte, message string) string {
	g.t.Helper()
	for rel, content := range files {
		full := filepath.Join(g.work, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			g.t.Fatal(err)
		}
		if err := os.WriteFile(full, content, 0o600); err != nil {
			g.t.Fatal(err)
		}
	}
	g.run(g.work, "add", "-A")
	g.run(g.work, "commit", "-m", message)
	g.run(g.work, "push", "-u", "origin", g.branch)
	return g.run(g.work, "rev-parse", "HEAD")
}

// The browser and fixture issue independent synthetic tokens. Use the Git
// fixture's credential only for the numeric identity verified during linking.
func newTestCatalog(t *testing.T, auth *cloudauth.Auth, fix *fixture.Fixture) *vaultcatalog.Catalog {
	t.Helper()
	links := func(subject string) (ghsource.UserLink, bool, error) {
		authLink, err := auth.Link(subject)
		if err != nil {
			return ghsource.UserLink{}, false, nil
		}
		fixLink, ok := fix.UserLink(subject)
		if !ok {
			return ghsource.UserLink{}, false, nil
		}
		token := authLink.UserToken
		if authLink.GitHubUserID == fixLink.GitHubUserID {
			token = fixLink.UserToken
		}
		return ghsource.UserLink{
			Subject:      authLink.Subject,
			GitHubUserID: authLink.GitHubUserID,
			UserToken:    token,
			ExpiresAt:    authLink.ExpiresAt,
			Revoked:      fixLink.Revoked,
		}, true, nil
	}
	var key [32]byte
	rand.Read(key[:])
	cat, err := vaultcatalog.New(vaultcatalog.Config{
		Dir: filepath.Join(t.TempDir(), "vaults"), Key: key, Prepared: []hosted.Binding{fix.Binding()},
		GitHub: ghsource.Config{AppCredentials: fix.AppCredentials(), UserLinks: links, APIBaseURL: fix.APIBaseURL(), GitBaseURL: fix.GitBaseURL(), AllowLoopbackHTTP: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := cat.Close(); err != nil {
			t.Error(err)
		}
	})
	return cat
}

// inProcessTestRecipient pairs with readerclient.TestEnvelopes and runs inside
// a real confidential.PooledGuest for fast offline integration tests.
type inProcessTestRecipient struct {
	mu         sync.Mutex
	key        *rsa.PrivateKey
	pubDER     []byte
	prepared   bool
	bound      bool
	boundRun   string
	boundVault string
}

func newInProcessTestRecipient() (*inProcessTestRecipient, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return nil, err
	}
	return &inProcessTestRecipient{key: key, pubDER: pubDER}, nil
}

func (r *inProcessTestRecipient) Prepare(context.Context) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.prepared || r.bound {
		return nil, errors.New("already prepared")
	}
	r.prepared = true
	return append([]byte(nil), r.pubDER...), nil
}

func (r *inProcessTestRecipient) Bind(_ context.Context, run, vault string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.prepared || r.bound {
		return errors.New("not bindable")
	}
	r.bound = true
	r.boundRun = run
	r.boundVault = vault
	return nil
}

func (r *inProcessTestRecipient) Attest(_ context.Context, nonce [32]byte) ([]byte, []byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.bound {
		return nil, nil, errors.New("not bound")
	}
	pcr16, err := readerclient.ExpectedTestPCR16(r.boundRun, r.boundVault)
	if err != nil {
		return nil, nil, err
	}
	doc, err := json.Marshal(map[string]any{
		"test_only":    true,
		"pooled":       true,
		"nonce":        base64.StdEncoding.EncodeToString(nonce[:]),
		"public_key":   base64.StdEncoding.EncodeToString(r.pubDER),
		"run":          r.boundRun,
		"vault":        r.boundVault,
		"pcr16":        pcr16,
		"pcr16_locked": true,
	})
	if err != nil {
		return nil, nil, err
	}
	return doc, append([]byte(nil), r.pubDER...), nil
}

func (r *inProcessTestRecipient) Unwrap(_ context.Context, envelope []byte) ([32]byte, error) {
	plain, err := rsa.DecryptOAEP(sha256.New(), rand.Reader, r.key, envelope, []byte("rhizome-cloudproto-test-envelope-v1"))
	if err != nil || len(plain) != 32 {
		return [32]byte{}, errors.New("unwrap failed")
	}
	var out [32]byte
	copy(out[:], plain)
	return out, nil
}

func (r *inProcessTestRecipient) Close() error { return nil }

type inProcessGuestHandle struct {
	hosted.Guest
	cancel func()
	done   chan struct{}
	pg     *confidential.PooledGuest
	conn   net.Conn
	once   sync.Once
}

func (g *inProcessGuestHandle) ModelPublicKey() ed25519.PublicKey {
	if s, ok := g.Guest.(interface{ ModelPublicKey() ed25519.PublicKey }); ok {
		return s.ModelPublicKey()
	}
	return nil
}

func (g *inProcessGuestHandle) SignModelTurn(ctx context.Context, subject string, digest [32]byte, authorize func(context.Context) error) ([]byte, error) {
	s, ok := g.Guest.(interface {
		SignModelTurn(context.Context, string, [32]byte, func(context.Context) error) ([]byte, error)
	})
	if !ok {
		return nil, hosted.ErrDenied
	}
	return s.SignModelTurn(ctx, subject, digest, authorize)
}

func (g *inProcessGuestHandle) Close() error {
	var err error
	g.once.Do(func() {
		err = g.Guest.Close()
		g.cancel()
		_ = g.conn.Close()
		<-g.done
		_ = g.pg.Close()
	})
	return err
}

func newInProcessPool(t *testing.T) *warmpool.Pool {
	t.Helper()
	_, issuerPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	issuerPub := issuerPriv.Public().(ed25519.PublicKey)
	scratchBase := t.TempDir()
	var seq atomic.Int64

	cfg := warmpool.DefaultConfig()
	cfg.Floor = 1
	cfg.MaxHosts = 1
	cfg.SlotsPerHost = 4
	cfg.TargetSpares = 1
	cfg.Background = false
	cfg.Boot = func(ctx context.Context, _ string, _ int) (hosted.Guest, error) {
		rec, err := newInProcessTestRecipient()
		if err != nil {
			return nil, err
		}
		tmp := filepath.Join(scratchBase, fmt.Sprintf("guest-%d", seq.Add(1)))
		if err := os.MkdirAll(tmp, 0o700); err != nil {
			return nil, err
		}
		pg, err := confidential.NewPooledGuest(confidential.PooledGuestConfig{
			Issuer:        issuerPub,
			Recipient:     rec,
			TmpDir:        tmp,
			VerifyScratch: func(string) error { return nil },
		})
		if err != nil {
			return nil, err
		}
		clientConn, guestConn := net.Pipe()
		gctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			_ = pg.ServeStdio(gctx, guestConn, guestConn)
			_ = guestConn.Close()
		}()
		client, err := readerclient.New(ctx, clientConn, issuerPriv)
		if err != nil {
			cancel()
			_ = clientConn.Close()
			_ = guestConn.Close()
			<-done
			_ = pg.Close()
			return nil, err
		}
		return &inProcessGuestHandle{
			Guest:  client,
			cancel: cancel,
			done:   done,
			pg:     pg,
			conn:   guestConn,
		}, nil
	}
	pool, err := warmpool.New(cfg)
	if err != nil {
		t.Fatalf("warmpool.New: %v", err)
	}
	t.Cleanup(func() {
		if err := pool.Close(); err != nil {
			t.Errorf("pool.Close: %v", err)
		}
	})
	return pool
}

// syntheticModel exercises real guest Ed25519 signing and authorization gates
// without contacting any external model provider.
type syntheticModel struct {
	mu             sync.Mutex
	calls          int
	lastTurn       modelcall.Turn
	lastDigest     [32]byte
	lastSig        []byte
	answer         string
	beforeSign     func(context.Context, modelcall.Turn)
	afterSign      func(context.Context, modelcall.Turn)
	beforeResponse func(context.Context, modelcall.Turn)
}

func turnDigest(t modelcall.Turn) [32]byte {
	h := sha256.New()
	writeField := func(s string) {
		var n [4]byte
		binary.BigEndian.PutUint32(n[:], uint32(len(s)))
		h.Write(n[:])
		h.Write([]byte(s))
	}
	writeInt := func(v int64) {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(v))
		h.Write(n[:])
	}
	writeField("synthetic-model-turn-v1")
	writeField(t.Subject)
	writeField(t.Session)
	writeField(t.Vault)
	writeField(t.Revision)
	writeField(t.Lease)
	writeInt(t.RepoID)
	writeInt(t.Generation)
	writeInt(t.Epoch)
	writeField(string(t.GuestKey))
	writeField(t.Question)
	writeField(t.Context)
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum
}

func (m *syntheticModel) Ask(ctx context.Context, t modelcall.Turn, sign modelcall.SignGuest, authorize func(context.Context) error) (string, error) {
	m.mu.Lock()
	m.calls++
	beforeSign := m.beforeSign
	afterSign := m.afterSign
	beforeResp := m.beforeResponse
	ans := m.answer
	m.mu.Unlock()

	if sign == nil || authorize == nil || len(t.GuestKey) != ed25519.PublicKeySize {
		return "", hosted.ErrDenied
	}
	if err := authorize(ctx); err != nil {
		return "", err
	}
	if beforeSign != nil {
		beforeSign(ctx, t)
	}
	digest := turnDigest(t)
	sig, err := sign(ctx, digest)
	if err != nil {
		return "", err
	}
	if !ed25519.Verify(t.GuestKey, readerwire.ModelTurnTranscript(digest), sig) {
		return "", hosted.ErrDenied
	}
	if afterSign != nil {
		afterSign(ctx, t)
	}
	if err := authorize(ctx); err != nil {
		return "", err
	}
	if beforeResp != nil {
		beforeResp(ctx, t)
	}
	if err := authorize(ctx); err != nil {
		return "", err
	}

	m.mu.Lock()
	m.lastTurn = t
	m.lastDigest = digest
	m.lastSig = append([]byte(nil), sig...)
	m.mu.Unlock()

	if ans == "" {
		ans = "Synthetic answer for: " + t.Question
	}
	return ans, nil
}

func (m *syntheticModel) snapshot() (calls int, turn modelcall.Turn, digest [32]byte, sig []byte) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls, m.lastTurn, m.lastDigest, append([]byte(nil), m.lastSig...)
}

func (m *syntheticModel) setHooks(beforeSign, afterSign, beforeResp func(context.Context, modelcall.Turn)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.beforeSign = beforeSign
	m.afterSign = afterSign
	m.beforeResponse = beforeResp
}

type stackOptions struct {
	pool         hosted.Pool
	disableModel bool
	wrapReaders  func(cloudapp.Readers) cloudapp.Readers
	initialNotes map[string][]byte
	branch       string
}

type testStack struct {
	t             *testing.T
	origin        *gitOrigin
	head          string
	binding       hosted.Binding
	fixture       *fixture.Fixture
	auth          *cloudauth.Auth
	provider      *authtest.Provider
	catalog       *vaultcatalog.Catalog
	registry      *cloudapp.Registry
	model         *syntheticModel
	server        *cloudapp.Server
	httpServer    *httptest.Server
	client        *http.Client
	originURL     string
	webhookSecret []byte
}

func testAssetsFS() fstest.MapFS {
	return fstest.MapFS{
		"index.html":        &fstest.MapFile{Data: []byte("<!doctype html><html><body>Rhizome Cloud Alpha</body></html>")},
		"assets/app.js":     &fstest.MapFile{Data: []byte("console.log('cloud-alpha');")},
		"assets/app.js.map": &fstest.MapFile{Data: []byte(`{"version":3}`)},
	}
}

func newTestStack(t *testing.T, opts stackOptions) *testStack {
	t.Helper()
	requirePOSIX(t)
	stackSem <- struct{}{}
	t.Cleanup(func() { <-stackSem })

	branch := opts.branch
	if branch == "" {
		branch = "main"
	}
	notes := opts.initialNotes
	if notes == nil {
		notes = map[string][]byte{
			"alpha.md":          []byte("# Alpha Note\n\nSecret alphaquartz evidence for cloud reader.\n"),
			"sub/beta.md":       []byte("# Beta Note\n\nSecond betacobalt note in nested folder.\n"),
			"CONTEXT.md":        []byte("# Excluded Context\n\ncontextcanary should never index.\n"),
			"vendor/ignored.md": []byte("# Ignored Vendor\n\nvendorcanary should never index.\n"),
		}
	}
	origin, head := newGitOrigin(t, branch, notes)

	binding := hosted.Binding{InstallationID: 11, OwnerID: 12, RepoID: 13, Branch: branch}
	fix, err := fixture.New(binding, origin.bare)
	if err != nil {
		t.Fatalf("fixture.New: %v", err)
	}
	t.Cleanup(fix.Close)

	// Bind listener first so cloudauth and cloudapp share the exact HTTPS origin.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("net.Listen: %v", err)
	}
	originURL := "https://" + ln.Addr().String()

	authCfg := authtest.Config(t)
	authCfg.Origin = originURL
	auth, provider := authtest.New(t, authCfg)

	cat := newTestCatalog(t, auth, fix)

	pool := opts.pool
	if pool == nil {
		pool = newInProcessPool(t)
	}

	var regKey [32]byte
	_, _ = rand.Read(regKey[:])
	webhookSecret := make([]byte, 32)
	_, _ = rand.Read(webhookSecret)

	regRoot := filepath.Join(t.TempDir(), "readers")
	reg, err := cloudapp.NewRegistry(context.Background(), cloudapp.ReaderConfig{
		Directory:     cat,
		Root:          regRoot,
		Artifacts:     sharedArtifactsDir,
		Run:           "cloudapp-test-run",
		Key:           regKey,
		WebhookSecret: webhookSecret,
		Pool:          pool,
		Envelopes: func(_ context.Context, a *hosted.Assignment, key [32]byte) error {
			a.Attest, a.Wrap = readerclient.TestEnvelopes(a.Run, a.Vault, key)
			return nil
		},
		Limit: 8,
	})
	if err != nil {
		_ = ln.Close()
		t.Fatalf("NewRegistry: %v", err)
	}

	var readers cloudapp.Readers = reg
	if opts.wrapReaders != nil {
		readers = opts.wrapReaders(reg)
	}

	var model *syntheticModel
	var modelClient modelcall.Client
	if !opts.disableModel {
		model = &syntheticModel{}
		modelClient = model
	}

	srv, err := cloudapp.New(cloudapp.Config{
		Origin:   originURL,
		Assets:   testAssetsFS(),
		Accounts: auth,
		Catalog:  cat,
		Readers:  readers,
		Model:    modelClient,
	})
	if err != nil {
		_ = reg.Close()
		_ = ln.Close()
		t.Fatalf("cloudapp.New: %v", err)
	}

	hs := httptest.NewUnstartedServer(srv)
	hs.Listener = ln
	hs.StartTLS()
	client := hs.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	t.Cleanup(func() {
		client.CloseIdleConnections()
		hs.Close()
		if err := reg.Close(); err != nil {
			t.Errorf("registry.Close: %v", err)
		}
	})

	return &testStack{
		t:             t,
		origin:        origin,
		head:          head,
		binding:       binding,
		fixture:       fix,
		auth:          auth,
		provider:      provider,
		catalog:       cat,
		registry:      reg,
		model:         model,
		server:        srv,
		httpServer:    hs,
		client:        client,
		originURL:     originURL,
		webhookSecret: webhookSecret,
	}
}

func (s *testStack) signIn(sub, email, login string, ghID int64) *http.Cookie {
	s.t.Helper()
	if ghID != 0 {
		s.provider.Token = fmt.Sprintf("ghu_synth_%s_%d", sub, ghID)
	}
	return s.provider.SignIn(s.t, s.server, sub, email, login, ghID)
}

func (s *testStack) do(method, path string, cookie *http.Cookie, body any, extraHeaders map[string]string) (*http.Response, []byte) {
	s.t.Helper()
	var bodyReader io.Reader
	if body != nil {
		switch v := body.(type) {
		case string:
			bodyReader = strings.NewReader(v)
		case []byte:
			bodyReader = bytes.NewReader(v)
		default:
			raw, err := json.Marshal(v)
			if err != nil {
				s.t.Fatalf("marshal request %s %s: %v", method, path, err)
			}
			bodyReader = bytes.NewReader(raw)
		}
	}
	req, err := http.NewRequest(method, s.originURL+path, bodyReader)
	if err != nil {
		s.t.Fatalf("NewRequest %s %s: %v", method, path, err)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if method == http.MethodPost {
		req.Header.Set("Origin", s.originURL)
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range extraHeaders {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	resp, err := s.client.Do(req)
	if err != nil {
		s.t.Fatalf("%s %s failed: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		s.t.Fatalf("read response %s %s: %v", method, path, err)
	}
	return resp, data
}

func (s *testStack) doJSON(method, path string, cookie *http.Cookie, body any, wantCode int, out any) []byte {
	s.t.Helper()
	resp, data := s.do(method, path, cookie, body, nil)
	if resp.StatusCode != wantCode {
		s.t.Fatalf("%s %s: status=%d want=%d body=%q", method, path, resp.StatusCode, wantCode, string(data))
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			s.t.Fatalf("%s %s: decode json %q: %v", method, path, string(data), err)
		}
	}
	return data
}

func (s *testStack) sendSignedWebhook(event, deliveryID string, payload any, secret []byte) (*http.Response, []byte) {
	s.t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		s.t.Fatalf("marshal webhook: %v", err)
	}
	mac := hmac.New(sha256.New, secret)
	mac.Write(raw)
	sig := "sha256=" + hex.EncodeToString(mac.Sum(nil))

	req, err := http.NewRequest(http.MethodPost, s.originURL+"/webhook", bytes.NewReader(raw))
	if err != nil {
		s.t.Fatalf("webhook request: %v", err)
	}
	// GitHub webhooks have no Origin header.
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GitHub-Event", event)
	req.Header.Set("X-GitHub-Delivery", deliveryID)
	req.Header.Set("X-Hub-Signature-256", sig)

	resp, err := s.client.Do(req)
	if err != nil {
		s.t.Fatalf("send webhook: %v", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		s.t.Fatalf("read webhook response: %v", err)
	}
	return resp, data
}

func (s *testStack) logout(cookie *http.Cookie) int {
	s.t.Helper()
	resp, _ := s.do(http.MethodPost, "/auth/logout", cookie, nil, map[string]string{"Content-Type": ""})
	return resp.StatusCode
}

func (s *testStack) openStatus(cookie *http.Cookie, vaultID string) hosted.Status {
	s.t.Helper()
	var st hosted.Status
	s.doJSON(http.MethodGet, "/api/vaults/"+vaultID+"/status", cookie, nil, http.StatusOK, &st)
	return st
}
