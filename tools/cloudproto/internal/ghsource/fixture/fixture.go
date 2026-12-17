package fixture

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ghsource"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

type Fixture struct {
	binding    hosted.Binding
	appID      int64
	ownerLogin string
	repoName   string
	clock      func() time.Time
	gitBin     string
	rsaPub     *rsa.PublicKey
	appCreds   *ghsource.AppCredentials

	server     *httptest.Server
	gitHomeDir string
	closeOnce  sync.Once

	mu                    sync.Mutex
	currentOwnerID        int64
	installationDeleted   bool
	installationSuspended bool
	installationContents  string
	hasInstContents       bool
	installationRepos     map[int64]bool
	repoDeleted           bool
	repoDisabled          bool

	originDir             string
	gitHTTPBackend        string
	followOrigin          bool
	head                  string
	branchDeleted         bool
	branchDeletedOverride bool
	lineage               []string
	knownCommits          map[string]bool

	users                  map[string]*fixtureUser
	usersByToken           map[string]*fixtureUser
	instTokens             map[string]*mintedInstToken
	mintedPermsOverride    map[string]string
	hasMintedPermsOverride bool
	mintedReposOverride    []map[string]any
	hasMintedReposOverride bool
	extraInstallations     []map[string]any
	installationsPageSize  int
	maliciousNextLink      string
	rateLimitLimit         int
	rateLimitRemaining     int
	rateLimitReset         int64
	outage                 bool
	faults                 []*activeFault
	requestLog             []RequestRecord
	requestHook            func(method, path string)
}

func New(binding hosted.Binding, bareOrigin string) (*Fixture, error) {
	return NewWithOptions(binding, bareOrigin, Options{})
}

func NewWithOptions(binding hosted.Binding, bareOrigin string, opts Options) (*Fixture, error) {
	if err := ghsource.ValidateBinding(binding); err != nil {
		return nil, fmt.Errorf("invalid binding: %w", err)
	}
	appID := opts.AppID
	if appID == 0 {
		appID = 1001
	}
	ownerLogin := opts.OwnerLogin
	if ownerLogin == "" {
		ownerLogin = "acme"
	}
	repoName := opts.RepoName
	if repoName == "" {
		repoName = "vault"
	}
	rateLimit := opts.RateLimit
	if rateLimit == 0 {
		rateLimit = 5000
	}
	clock := opts.Clock
	if clock == nil {
		clock = time.Now
	}
	followOrigin := true
	if opts.FollowOrigin != nil {
		followOrigin = *opts.FollowOrigin
	}

	privKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, fmt.Errorf("generate fixture rsa key: %w", err)
	}
	appCreds, err := ghsource.NewAppCredentialsFromKey(appID, privKey, 0)
	if err != nil {
		return nil, err
	}

	gitHome, err := os.MkdirTemp("", "rzm-ghfix-home-")
	if err != nil {
		return nil, fmt.Errorf("create fixture git home: %w", err)
	}
	_ = os.Chmod(gitHome, 0o700)

	f := &Fixture{
		binding:               binding,
		appID:                 appID,
		ownerLogin:            ownerLogin,
		repoName:              repoName,
		clock:                 clock,
		gitBin:                resolveGitBin(opts.GitBin),
		rsaPub:                &privKey.PublicKey,
		appCreds:              appCreds,
		gitHomeDir:            gitHome,
		currentOwnerID:        binding.OwnerID,
		installationContents:  "read",
		hasInstContents:       true,
		installationRepos:     map[int64]bool{binding.RepoID: true},
		followOrigin:          followOrigin,
		knownCommits:          make(map[string]bool),
		users:                 make(map[string]*fixtureUser),
		usersByToken:          make(map[string]*fixtureUser),
		instTokens:            make(map[string]*mintedInstToken),
		installationsPageSize: 100,
		rateLimitLimit:        rateLimit,
		rateLimitRemaining:    rateLimit,
		rateLimitReset:        clock().Unix() + 3600,
	}

	if bareOrigin != "" {
		if err := f.AttachOrigin(bareOrigin, followOrigin); err != nil {
			_ = os.RemoveAll(gitHome)
			return nil, err
		}
	}
	if opts.Head != "" {
		if err := f.SetHead(opts.Head, true); err != nil {
			_ = os.RemoveAll(gitHome)
			return nil, err
		}
	} else if f.originDir == "" {
		sum := sha1.Sum([]byte(fmt.Sprintf("init:%d:%d:%d:%s",
			binding.InstallationID, binding.OwnerID, binding.RepoID, binding.Branch)))
		initial := hex.EncodeToString(sum[:])
		f.head = initial
		f.lineage = []string{initial}
		f.knownCommits[initial] = true
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		_ = os.RemoveAll(gitHome)
		return nil, fmt.Errorf("listen loopback: %w", err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(f.serveHTTP))
	srv.Listener = ln
	srv.Start()
	f.server = srv
	return f, nil
}

func (f *Fixture) Binding() hosted.Binding                  { return f.binding }
func (f *Fixture) AppCredentials() *ghsource.AppCredentials { return f.appCreds }
func (f *Fixture) FullName() string                         { return f.ownerLogin + "/" + f.repoName }
func (f *Fixture) APIBaseURL() string                       { return f.server.URL }
func (f *Fixture) GitBaseURL() string                       { return f.server.URL + "/git" }

func (f *Fixture) Close() {
	f.closeOnce.Do(func() {
		if f.server != nil {
			f.server.Close()
		}
		if f.gitHomeDir != "" {
			_ = os.RemoveAll(f.gitHomeDir)
		}
	})
}

func (f *Fixture) Client() *ghsource.Client {
	c, err := f.ClientWithConfig(nil)
	if err != nil {
		panic(fmt.Sprintf("fixture.Client: %v", err))
	}
	return c
}

func (f *Fixture) ClientWithConfig(override func(*ghsource.Config)) (*ghsource.Client, error) {
	cfg := ghsource.Config{
		Binding:           f.binding,
		AppCredentials:    f.appCreds,
		UserLinks:         f.UserLinkResolver,
		APIBaseURL:        f.APIBaseURL(),
		GitBaseURL:        f.GitBaseURL(),
		AllowLoopbackHTTP: true,
		GitBin:            f.gitBin,
		Clock:             f.clock,
	}
	if override != nil {
		override(&cfg)
	}
	return ghsource.NewClient(cfg)
}

func (f *Fixture) AddUser(subject string, id int64) {
	token := "rzm-usr-" + randomHex(20)
	u := &fixtureUser{
		subject:            subject,
		linkedGitHubUserID: id,
		actualGitHubUserID: id,
		token:              token,
		pull:               true,
		contentsPermission: "read",
		hasContentsPerm:    true,
		inInstallation:     true,
		appID:              f.appID,
		login:              fmt.Sprintf("user-%d", id),
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if old, ok := f.users[subject]; ok {
		delete(f.usersByToken, old.token)
	}
	f.users[subject] = u
	f.usersByToken[token] = u
}

func (f *Fixture) UserLink(subject string) (ghsource.UserLink, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	u, ok := f.users[subject]
	if !ok {
		return ghsource.UserLink{}, false
	}
	return ghsource.UserLink{
		Subject:      u.subject,
		GitHubUserID: u.linkedGitHubUserID,
		UserToken:    u.token,
		ExpiresAt:    u.localExpiresAt,
		Revoked:      u.localRevoked,
	}, true
}

func (f *Fixture) UserLinkResolver(subject string) (ghsource.UserLink, bool, error) {
	link, ok := f.UserLink(subject)
	return link, ok, nil
}

func (f *Fixture) SetAccess(subject string, allow bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if u, ok := f.users[subject]; ok {
		u.pull = allow
	}
}

func (f *Fixture) Outage(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.outage = on
}

func (f *Fixture) SetRequestHook(fn func(method, path string)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requestHook = fn
}

func (f *Fixture) RequestLog() []RequestRecord {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]RequestRecord, len(f.requestLog))
	copy(out, f.requestLog)
	return out
}

func (f *Fixture) ClearRequestLog() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requestLog = nil
}

func (f *Fixture) MintedInstallationTokens() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.instTokens))
	for tok := range f.instTokens {
		out = append(out, tok)
	}
	return out
}

func randomHex(nBytes int) string {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		panic(err)
	}
	return hex.EncodeToString(buf)
}

func cloneStringMap(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	maps.Copy(out, in)
	return out
}
