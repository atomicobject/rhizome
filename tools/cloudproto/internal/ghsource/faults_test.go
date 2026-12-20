package ghsource_test

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ghsource"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ghsource/fixture"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func TestAuthorizeFailsClosedOnAllDenialAndFaultModes(t *testing.T) {
	t.Parallel()
	now := time.Unix(1_700_000_000, 0).UTC()
	f, err := fixture.NewWithOptions(testBinding("main"), "", fixture.Options{
		Clock: func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("fixture.NewWithOptions: %v", err)
	}
	defer f.Close()

	ctx := context.Background()
	sha := f.Head()
	exp := now.Add(time.Minute)
	f.AddUser("u1", 7001)
	f.SetUserOptions("u1", fixture.UserOptions{LocalExpiresAt: &exp})
	gh := f.Client()

	l1, err := gh.Link("u1")
	if err != nil {
		t.Fatal(err)
	}
	if err := gh.Authorize(ctx, "u1", sha, l1); err != nil {
		t.Fatalf("initial authorize u1: %v", err)
	}

	for _, tc := range []struct {
		subject string
		rev     string
	}{
		{"unknown", sha},
		{"", sha},
		{"u1", "not-a-sha"},
	} {
		if err := gh.Authorize(ctx, tc.subject, tc.rev, l1); !errors.Is(err, hosted.ErrDenied) {
			t.Fatalf("expected ErrDenied for (%q, %q), got %v", tc.subject, tc.rev, err)
		}
	}

	now = now.Add(2 * time.Minute)
	if err := gh.Authorize(ctx, "u1", sha, l1); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied on local expiry, got %v", err)
	}
	now = now.Add(-2 * time.Minute)
	if err := gh.Authorize(ctx, "u1", sha, l1); err != nil {
		t.Fatalf("expected recovery before expiry: %v", err)
	}

	if err := f.RevokeUser("u1", "local"); err != nil {
		t.Fatal(err)
	}
	if err := gh.Authorize(ctx, "u1", sha, l1); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied after local revocation, got %v", err)
	}

	f.AddUser("u2", 7002)
	l2, err := gh.Link("u2")
	if err != nil {
		t.Fatal(err)
	}
	if err := gh.Authorize(ctx, "u2", sha, l2); err != nil {
		t.Fatal(err)
	}

	f.TransferUserIdentity("u2", 9999)
	if err := gh.Authorize(ctx, "u2", sha, l2); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied on user identity transfer, got %v", err)
	}
	f.TransferUserIdentity("u2", 7002)

	f.SetUserOAuthScopes("u2", "repo")
	if err := gh.Authorize(ctx, "u2", sha, l2); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied for classic OAuth token, got %v", err)
	}
	f.SetUserOAuthScopes("u2", "")

	f.SetUserOptions("u2", fixture.UserOptions{ClearContents: true})
	if err := gh.Authorize(ctx, "u2", sha, l2); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied when contents permission missing, got %v", err)
	}
	for _, bad := range []string{"none", "write", "admin"} {
		f.SetUserOptions("u2", fixture.UserOptions{Contents: ptr(bad)})
		if err := gh.Authorize(ctx, "u2", sha, l2); !errors.Is(err, hosted.ErrDenied) {
			t.Fatalf("expected ErrDenied for contents=%q, got %v", bad, err)
		}
	}
	f.SetUserOptions("u2", fixture.UserOptions{Contents: ptr("read")})
	if err := gh.Authorize(ctx, "u2", sha, l2); err != nil {
		t.Fatal(err)
	}

	f.SetUserOptions("u2", fixture.UserOptions{Suspended: ptr(true)})
	if err := gh.Authorize(ctx, "u2", sha, l2); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied for suspended user, got %v", err)
	}
	f.SetUserOptions("u2", fixture.UserOptions{Suspended: ptr(false)})

	if err := f.RevokeUser("u2", "app_auth"); err != nil {
		t.Fatal(err)
	}
	if err := gh.Authorize(ctx, "u2", sha, l2); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied after app_auth revoke, got %v", err)
	}
	f.SetUserOptions("u2", fixture.UserOptions{InInstallation: ptr(true)})

	f.AddUser("u3", 7003)
	l3, _ := gh.Link("u3")
	_ = f.RevokeUser("u3", "token")
	if err := gh.Authorize(ctx, "u3", sha, l3); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied for revoked user token, got %v", err)
	}

	f.AddUser("u4", 7004)
	l4, _ := gh.Link("u4")
	f.ExpireUserToken("u4")
	if err := gh.Authorize(ctx, "u4", sha, l4); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied for expired user token, got %v", err)
	}

	f.SuspendInstallation()
	if err := gh.Authorize(ctx, "u2", sha, l2); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied on suspended installation, got %v", err)
	}
	f.UnsuspendInstallation()

	f.SetInstallationContentsPermission("")
	if err := gh.Authorize(ctx, "u2", sha, l2); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied on missing installation contents, got %v", err)
	}
	f.SetInstallationContentsPermission("read")

	f.RemoveRepoFromInstallation()
	if err := gh.Authorize(ctx, "u2", sha, l2); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied when repo removed from installation, got %v", err)
	}
	f.AddRepoToInstallation()

	f.TransferRepo(8888)
	if err := gh.Authorize(ctx, "u2", sha, l2); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied on repo transfer, got %v", err)
	}
	f.TransferRepo(testBinding("main").OwnerID)

	f.DisableRepo(true)
	if err := gh.Authorize(ctx, "u2", sha, l2); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied on disabled repo, got %v", err)
	}
	f.DisableRepo(false)

	f.DeleteBranch()
	if err := gh.Authorize(ctx, "u2", sha, l2); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied on deleted branch, got %v", err)
	}
	if err := f.RestoreBranch(sha); err != nil {
		t.Fatal(err)
	}
	if err := gh.Authorize(ctx, "u2", sha, l2); err != nil {
		t.Fatal(err)
	}

	f.Outage(true)
	if _, err := gh.Tip(ctx); !errors.Is(err, ghsource.ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable during outage Tip, got %v", err)
	}
	if err := gh.Authorize(ctx, "u2", sha, l2); !errors.Is(err, hosted.ErrDenied) || !errors.Is(err, ghsource.ErrUnavailable) {
		t.Fatalf("expected ErrDenied+ErrUnavailable during outage Authorize, got %v", err)
	}
	f.Outage(false)
	if err := gh.Authorize(ctx, "u2", sha, l2); err != nil {
		t.Fatalf("expected recovery after outage: %v", err)
	}

	f.InjectFault(fixture.FaultRule{EndpointPrefix: "/repositories/", Status: http.StatusInternalServerError, Count: 1})
	if err := gh.Authorize(ctx, "u2", sha, l2); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied on 500 fault, got %v", err)
	}

	f.InjectFault(fixture.FaultRule{
		EndpointPrefix: "/user",
		Status:         http.StatusFound,
		Headers:        map[string]string{"Location": "https://evil.invalid/steal"},
		Count:          1,
	})
	if err := gh.Authorize(ctx, "u2", sha, l2); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied on 302 redirect, got %v", err)
	}

	f.InjectFault(fixture.FaultRule{EndpointPrefix: "/user", Status: http.StatusOK, Body: []byte(`{not-json`), Count: 1})
	if err := gh.Authorize(ctx, "u2", sha, l2); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied on malformed JSON, got %v", err)
	}

	f.InjectFault(fixture.FaultRule{EndpointPrefix: "/user", Status: http.StatusOK, Body: []byte(`{"id":7002,"id":9999}`), Count: 1})
	if err := gh.Authorize(ctx, "u2", sha, l2); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied on duplicate JSON keys, got %v", err)
	}

	smallClient, err := f.ClientWithConfig(func(cfg *ghsource.Config) {
		cfg.MaxResponseBytes = 32
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := smallClient.Authorize(ctx, "u2", sha, l2); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied on oversized response, got %v", err)
	}

	f.InjectFault(fixture.FaultRule{
		EndpointPrefix: "/user",
		Status:         http.StatusForbidden,
		Headers:        map[string]string{"X-RateLimit-Remaining": "0", "Retry-After": "15"},
		Count:          1,
	})
	if err := gh.Authorize(ctx, "u2", sha, l2); !errors.Is(err, hosted.ErrDenied) || !errors.Is(err, ghsource.ErrRateLimit) {
		t.Fatalf("expected ErrDenied+ErrRateLimit on 403 remaining=0, got %v", err)
	}

	f.SetRateLimit(5000, 0, 0)
	if err := gh.Authorize(ctx, "u2", sha, l2); !errors.Is(err, hosted.ErrDenied) || !errors.Is(err, ghsource.ErrRateLimit) {
		t.Fatalf("expected ErrDenied+ErrRateLimit on 429, got %v", err)
	}
	if gh.Metrics().RateLimitHits < 2 {
		t.Fatalf("expected rate limit hits recorded, got %d", gh.Metrics().RateLimitHits)
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	f.SetRateLimit(5000, 5000, 0)
	if err := gh.Authorize(canceled, "u2", sha, l2); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied on canceled context, got %v", err)
	}
}

func TestTipOverprivilegedTokensWrongAppKeyAndResolverErrors(t *testing.T) {
	t.Parallel()
	f, err := fixture.New(testBinding("main"), "")
	if err != nil {
		t.Fatalf("fixture.New: %v", err)
	}
	defer f.Close()

	ctx := context.Background()
	gh := f.Client()
	sha := f.Head()

	if got, err := gh.Tip(ctx); err != nil || got != sha {
		t.Fatalf("initial Tip: %q, %v", got, err)
	}

	gh.InvalidateInstallationToken()
	f.SetMintedTokenOverride(map[string]string{"contents": "write", "metadata": "read"}, nil)
	if _, err := gh.Tip(ctx); !errors.Is(err, ghsource.ErrBinding) {
		t.Fatalf("expected ErrBinding for contents=write token, got %v", err)
	}

	f.SetMintedTokenOverride(map[string]string{"contents": "read", "issues": "write"}, nil)
	if _, err := gh.Tip(ctx); !errors.Is(err, ghsource.ErrBinding) {
		t.Fatalf("expected ErrBinding for elevated token scope, got %v", err)
	}

	f.SetMintedTokenOverride(
		map[string]string{"contents": "read"},
		[]map[string]any{
			{"id": 303, "owner": map[string]any{"id": 202}},
			{"id": 999, "owner": map[string]any{"id": 202}},
		},
	)
	if _, err := gh.Tip(ctx); !errors.Is(err, ghsource.ErrBinding) {
		t.Fatalf("expected ErrBinding for multi-repo installation token, got %v", err)
	}
	f.SetMintedTokenOverride(nil, nil)

	f.TransferRepo(7777)
	if _, err := gh.Tip(ctx); !errors.Is(err, ghsource.ErrBinding) {
		t.Fatalf("expected ErrBinding on repo transfer, got %v", err)
	}
	f.TransferRepo(202)
	if got, err := gh.Tip(ctx); err != nil || got != sha {
		t.Fatalf("expected Tip recovery after owner restored, got %q, %v", got, err)
	}

	f.RevokeInstallationTokens()
	if _, err := gh.Tip(ctx); !errors.Is(err, ghsource.ErrAuthorization) {
		t.Fatalf("expected ErrAuthorization on revoked cached installation token, got %v", err)
	}
	if got, err := gh.Tip(ctx); err != nil || got != sha {
		t.Fatalf("expected automatic re-mint after cache invalidation, got %q, %v", got, err)
	}

	f.SetRateLimit(5000, 0, 1_700_003_600)
	_, err = gh.Tip(ctx)
	var rlErr *ghsource.RateLimitError
	if !errors.As(err, &rlErr) || !errors.Is(err, ghsource.ErrRateLimit) || !errors.Is(err, ghsource.ErrUnavailable) {
		t.Fatalf("expected RateLimitError, got %v", err)
	}
	if !rlErr.HasRetryAfter || rlErr.RetryAfter != 60*time.Second || !rlErr.HasResetEpoch || rlErr.ResetEpoch != 1_700_003_600 {
		t.Fatalf("unexpected RateLimitError fields: %+v", rlErr)
	}
	f.SetRateLimit(5000, 5000, 0)

	other, err := fixture.New(testBinding("main"), "")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()

	f.AddUser("u1", 9101)
	l1, _ := gh.Link("u1")
	badKeyClient, err := f.ClientWithConfig(func(cfg *ghsource.Config) {
		cfg.AppCredentials = other.AppCredentials()
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := badKeyClient.Tip(ctx); !errors.Is(err, ghsource.ErrAuthorization) {
		t.Fatalf("expected ErrAuthorization on forged App JWT, got %v", err)
	}
	if err := badKeyClient.Authorize(ctx, "u1", sha, l1); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied on forged App JWT Authorize, got %v", err)
	}

	noLinksClient, err := f.ClientWithConfig(func(cfg *ghsource.Config) { cfg.UserLinks = nil })
	if err != nil {
		t.Fatal(err)
	}
	if err := noLinksClient.Authorize(ctx, "u1", sha, l1); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied when UserLinks is nil, got %v", err)
	}

	errLinksClient, err := f.ClientWithConfig(func(cfg *ghsource.Config) {
		cfg.UserLinks = func(string) (ghsource.UserLink, bool, error) {
			return ghsource.UserLink{}, false, errors.New("sqlite busy")
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := errLinksClient.Authorize(ctx, "u1", sha, l1); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied when UserLinks errors, got %v", err)
	}
}

func TestUserInstallationsPaginationAndUnsafeLinkRejection(t *testing.T) {
	t.Parallel()
	f, err := fixture.New(testBinding("main"), "")
	if err != nil {
		t.Fatalf("fixture.New: %v", err)
	}
	defer f.Close()

	ctx := context.Background()
	sha := f.Head()
	f.AddUser("u1", 6001)

	extra := make([]map[string]any, 3)
	for i := range extra {
		extra[i] = map[string]any{
			"id":          900 + i,
			"app_id":      1001,
			"account":     map[string]any{"id": 900 + i},
			"permissions": map[string]any{"contents": "read"},
		}
	}
	f.ConfigureInstallationsPagination(extra, 2, "")
	gh := f.Client()
	l1, err := gh.Link("u1")
	if err != nil {
		t.Fatal(err)
	}
	if err := gh.Authorize(ctx, "u1", sha, l1); err != nil {
		t.Fatalf("expected multi-page installations lookup to succeed: %v", err)
	}
	if gh.Calls()["GET /user/installations"] != 2 {
		t.Fatalf("expected 2 paginated calls, got %d", gh.Calls()["GET /user/installations"])
	}

	f.ConfigureInstallationsPagination(extra[:1], 1, "https://attacker.invalid/user/installations?page=2")
	if err := gh.Authorize(ctx, "u1", sha, l1); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected cross-host Link rel=next denied, got %v", err)
	}

	f.ConfigureInstallationsPagination(extra[:1], 1, f.APIBaseURL()+"/wrong/path?page=2")
	if err := gh.Authorize(ctx, "u1", sha, l1); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected wrong-path Link rel=next denied, got %v", err)
	}

	many := make([]map[string]any, 12)
	for i := range many {
		many[i] = map[string]any{
			"id":          1200 + i,
			"app_id":      1001,
			"account":     map[string]any{"id": 1200 + i},
			"permissions": map[string]any{"contents": "read"},
		}
	}
	f.ConfigureInstallationsPagination(many, 1, "")
	if err := gh.Authorize(ctx, "u1", sha, l1); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected pagination limit exceeded denial, got %v", err)
	}
}

func TestConcurrentAuthorizeWithRevocation(t *testing.T) {
	t.Parallel()
	f, err := fixture.New(testBinding("main"), "")
	if err != nil {
		t.Fatalf("fixture.New: %v", err)
	}
	defer f.Close()

	ctx := context.Background()
	sha := f.Head()
	f.AddUser("u1", 8001)
	f.AddUser("u2", 8002)
	gh := f.Client()

	l1, err := gh.Link("u1")
	if err != nil {
		t.Fatal(err)
	}
	l2, err := gh.Link("u2")
	if err != nil {
		t.Fatal(err)
	}

	var errMu sync.Mutex
	var unexpected []error
	recordErr := func(err error) {
		errMu.Lock()
		unexpected = append(unexpected, err)
		errMu.Unlock()
	}

	var wg sync.WaitGroup
	runWorker := func(subject string, link hosted.Link, mustSucceed bool) {
		defer wg.Done()
		for range 15 {
			err := gh.Authorize(ctx, subject, sha, link)
			if err != nil {
				if mustSucceed || !errors.Is(err, hosted.ErrDenied) {
					recordErr(err)
				}
			}
		}
	}

	wg.Add(3)
	go runWorker("u2", l2, true)
	go runWorker("u2", l2, true)
	go runWorker("u1", l1, false)
	f.SetAccess("u1", false)
	wg.Wait()

	if len(unexpected) > 0 {
		t.Fatalf("unexpected concurrent errors: %v", unexpected)
	}
	if err := gh.Authorize(ctx, "u1", sha, l1); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected u1 denied after revocation, got %v", err)
	}
	if err := gh.Authorize(ctx, "u2", sha, l2); err != nil {
		t.Fatalf("expected u2 still allowed: %v", err)
	}
	if strings.Contains(gh.String(), "rzm-usr-") {
		t.Fatal("client string must not contain tokens")
	}
}
