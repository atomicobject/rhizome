package ghsource

import (
	"context"
	"crypto/subtle"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

var _ hosted.Source = (*Client)(nil)

type Config struct {
	Binding           hosted.Binding
	AppCredentials    *AppCredentials
	UserLinks         UserLinkFunc
	APIBaseURL        string
	GitBaseURL        string
	AllowLoopbackHTTP bool
	HTTPClient        *http.Client
	Timeout           time.Duration
	FetchTimeout      time.Duration
	MaxResponseBytes  int64
	MaxInstallPages   int
	GitBin            string
	Clock             func() time.Time
}

type Client struct {
	binding           hosted.Binding
	appCreds          *AppCredentials
	userLinks         UserLinkFunc
	apiURL            *url.URL
	gitURL            *url.URL
	apiBase           string
	gitBase           string
	allowLoopbackHTTP bool
	httpClient        *http.Client
	timeout           time.Duration
	fetchTimeout      time.Duration
	maxResponseBytes  int64
	maxInstallPages   int
	gitBin            string
	clock             func() time.Time

	mu                sync.Mutex
	cachedInstToken   string
	cachedInstExpires time.Time

	callsTotal        int
	callsByKind       map[string]int
	callsByEndpoint   map[string]int
	authorizeChecks   int
	authorizeAllowed  int
	authorizeDenied   int
	authorizeErrors   int
	tipChecks         int
	fetchCalls        int
	rateLimitHits     int
	lastRLLimit       int
	hasRLLimit        bool
	lastRLRemain      int
	hasRLRemain       bool
	lastRLReset       int64
	hasRLReset        bool
	lastCheckLatency  time.Duration
	hasCheckLatency   bool
	totalCheckLatency time.Duration
}

func NewClient(cfg Config) (*Client, error) {
	if err := ValidateBinding(cfg.Binding); err != nil {
		return nil, fmt.Errorf("invalid binding: %w", err)
	}
	return newClient(cfg)
}

func newClient(cfg Config) (*Client, error) {
	if cfg.AppCredentials == nil {
		return nil, errors.New("app credentials are required")
	}

	apiBaseURL := cfg.APIBaseURL
	if apiBaseURL == "" {
		apiBaseURL = DefaultAPIBaseURL
	}
	gitBaseURL := cfg.GitBaseURL
	if gitBaseURL == "" {
		gitBaseURL = DefaultGitBaseURL
	}
	apiURL, err := validateBaseURL(apiBaseURL, "api_base_url", cfg.AllowLoopbackHTTP)
	if err != nil {
		return nil, err
	}
	gitURL, err := validateBaseURL(gitBaseURL, "git_base_url", cfg.AllowLoopbackHTTP)
	if err != nil {
		return nil, err
	}

	timeout, err := defaultPositiveDuration(cfg.Timeout, DefaultHTTPTimeout, "timeout")
	if err != nil {
		return nil, err
	}
	fetchTimeout, err := defaultPositiveDuration(cfg.FetchTimeout, DefaultFetchTimeout, "fetch timeout")
	if err != nil {
		return nil, err
	}
	maxResp := cfg.MaxResponseBytes
	if maxResp == 0 {
		maxResp = DefaultMaxResponseBytes
	}
	if maxResp < 0 {
		return nil, errors.New("max response bytes must be positive")
	}
	maxPages := cfg.MaxInstallPages
	if maxPages == 0 {
		maxPages = DefaultMaxInstallationsPages
	}
	if maxPages < 0 {
		return nil, errors.New("max install pages must be positive")
	}

	clock := cfg.Clock
	if clock == nil {
		clock = time.Now
	}
	gitBin := cfg.GitBin
	if gitBin == "" {
		if resolved, err := exec.LookPath("git"); err == nil {
			gitBin = resolved
		} else {
			gitBin = "git"
		}
	}

	var hc http.Client
	if cfg.HTTPClient != nil {
		hc = *cfg.HTTPClient
	} else {
		hc.Transport = &http.Transport{
			Proxy: nil,
			DialContext: (&net.Dialer{
				Timeout:   timeout,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
			TLSHandshakeTimeout:   timeout,
			ResponseHeaderTimeout: timeout,
			IdleConnTimeout:       30 * time.Second,
			MaxIdleConnsPerHost:   8,
		}
	}
	// Never follow redirects so credentials and API requests stay pinned to the validated host.
	hc.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}

	return &Client{
		binding:           cfg.Binding,
		appCreds:          cfg.AppCredentials,
		userLinks:         cfg.UserLinks,
		apiURL:            apiURL,
		gitURL:            gitURL,
		apiBase:           strings.TrimRight(apiBaseURL, "/"),
		gitBase:           strings.TrimRight(gitBaseURL, "/"),
		allowLoopbackHTTP: cfg.AllowLoopbackHTTP,
		httpClient:        &hc,
		timeout:           timeout,
		fetchTimeout:      fetchTimeout,
		maxResponseBytes:  maxResp,
		maxInstallPages:   maxPages,
		gitBin:            gitBin,
		clock:             clock,
		callsByKind:       make(map[string]int),
		callsByEndpoint:   make(map[string]int),
	}, nil
}

func defaultPositiveDuration(v, fallback time.Duration, name string) (time.Duration, error) {
	if v == 0 {
		return fallback, nil
	}
	if v < 0 {
		return 0, fmt.Errorf("%s must be positive", name)
	}
	return v, nil
}

func (c *Client) Binding() hosted.Binding { return c.binding }

func (c *Client) String() string {
	if c == nil {
		return "ghsource.Client(<nil>)"
	}
	return fmt.Sprintf("ghsource.Client(installation=%d, owner=%d, repo=%d, branch=%q, app_id=%d, api=%q)",
		c.binding.InstallationID, c.binding.OwnerID, c.binding.RepoID, c.binding.Branch,
		c.appCreds.AppID(), c.apiBase)
}

func (c *Client) GoString() string { return c.String() }

func (c *Client) InvalidateInstallationToken() {
	c.mu.Lock()
	c.cachedInstToken = ""
	c.cachedInstExpires = time.Time{}
	c.mu.Unlock()
}

func (c *Client) Link(subject string) (hosted.Link, error) {
	u, err := c.resolveActiveUserLink(subject)
	if err != nil {
		return hosted.Link{}, err
	}
	return u.ToHostedLink(), nil
}

func (c *Client) Tip(ctx context.Context) (string, error) {
	if ctx == nil {
		return "", fmt.Errorf("%w: nil context", ErrUnavailable)
	}
	c.mu.Lock()
	c.tipChecks++
	c.mu.Unlock()

	if _, err := c.verifyInstallation(ctx, "tip"); err != nil {
		return "", err
	}
	instToken, err := c.acquireInstallationToken(ctx, "tip")
	if err != nil {
		return "", err
	}
	if _, err := c.fetchAndVerifyRepo(ctx, instToken, "tip", false); err != nil {
		c.InvalidateInstallationToken()
		return "", err
	}
	sha, err := c.fetchAndVerifyBranch(ctx, instToken, "tip")
	if err != nil {
		c.InvalidateInstallationToken()
		return "", err
	}
	return sha, nil
}

func (c *Client) Authorize(ctx context.Context, subject, revision string, link hosted.Link) error {
	started := time.Now()
	c.mu.Lock()
	c.authorizeChecks++
	c.mu.Unlock()

	err := c.authorizeInner(ctx, subject, revision, link)
	c.recordAuthorizeOutcome(time.Since(started), err, errors.Is(err, ErrUnavailable))

	if err == nil {
		return nil
	}
	if errors.Is(err, hosted.ErrDenied) && errors.Is(err, ErrAuthorization) {
		return err
	}
	return deny("github authorization unavailable", err)
}

func (c *Client) authorizeInner(ctx context.Context, subject, revision string, expected hosted.Link) error {
	if ctx == nil {
		return deny("nil context", nil)
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if err := ValidateSHA(revision); err != nil {
		return deny(err.Error(), nil)
	}
	userLink, err := c.resolveAndMatchLink(subject, expected)
	if err != nil {
		return err
	}

	if _, err := c.verifyInstallation(ctx, "authorize"); err != nil {
		return deny("installation check failed", err)
	}
	if err := c.verifyUserIdentity(ctx, userLink); err != nil {
		return err
	}
	if err := c.verifyUserInstallationPermission(ctx, userLink.UserToken); err != nil {
		return err
	}
	if _, err := c.fetchAndVerifyRepo(ctx, userLink.UserToken, "authorize", true); err != nil {
		return deny("repository check failed", err)
	}
	branchSHA, err := c.fetchAndVerifyBranch(ctx, userLink.UserToken, "authorize")
	if err != nil {
		return deny("branch check failed", err)
	}
	if err := c.verifyRevisionLineage(ctx, userLink.UserToken, revision, branchSHA); err != nil {
		return err
	}

	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if _, err := c.resolveAndMatchLink(subject, expected); err != nil {
		return err
	}
	return nil
}

func (c *Client) resolveActiveUserLink(subject string) (UserLink, error) {
	if strings.TrimSpace(subject) == "" {
		return UserLink{}, deny("invalid subject", nil)
	}
	if c.userLinks == nil {
		return UserLink{}, deny("no user link resolver configured", nil)
	}
	link, ok, err := c.userLinks(subject)
	if err != nil {
		return UserLink{}, deny("user link lookup failed", nil)
	}
	if !ok || link.Subject != subject {
		return UserLink{}, deny("subject has no valid linked github identity", nil)
	}
	if err := link.Validate(); err != nil {
		return UserLink{}, deny("subject has invalid linked github identity", nil)
	}
	if link.Revoked {
		return UserLink{}, deny("linked github identity is revoked", nil)
	}
	now := c.clock()
	if !link.ExpiresAt.IsZero() && !now.Before(link.ExpiresAt) {
		return UserLink{}, deny("linked github user token is expired", nil)
	}
	return link, nil
}

func (c *Client) resolveAndMatchLink(subject string, expected hosted.Link) (UserLink, error) {
	var zeroFP [32]byte
	if expected.UserID <= 0 || subtle.ConstantTimeCompare(expected.Fingerprint[:], zeroFP[:]) == 1 {
		return UserLink{}, deny("expected link is missing or invalid", nil)
	}
	current, err := c.resolveActiveUserLink(subject)
	if err != nil {
		return UserLink{}, err
	}
	actual := current.ToHostedLink()
	if actual.UserID != expected.UserID ||
		subtle.ConstantTimeCompare(actual.Fingerprint[:], expected.Fingerprint[:]) != 1 ||
		!sameLinkExpiry(actual.Expires, expected.Expires) {
		return UserLink{}, deny("linked github identity changed", nil)
	}
	return current, nil
}

func sameLinkExpiry(a, b time.Time) bool {
	if a.IsZero() && b.IsZero() {
		return true
	}
	if a.IsZero() || b.IsZero() {
		return false
	}
	return a.Equal(b)
}
