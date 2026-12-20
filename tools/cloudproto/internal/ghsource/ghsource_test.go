package ghsource_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ghsource"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ghsource/fixture"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func testBinding(branch string) hosted.Binding {
	if branch == "" {
		branch = "main"
	}
	return hosted.Binding{InstallationID: 101, OwnerID: 202, RepoID: 303, Branch: branch}
}

func ptr[T any](v T) *T { return &v }

func TestBindingValidationAndOpaqueKey(t *testing.T) {
	t.Parallel()
	b := testBinding("release/v1.2")
	if err := ghsource.ValidateBinding(b); err != nil {
		t.Fatalf("expected valid binding: %v", err)
	}
	if got := ghsource.BindingRef(b); got != "refs/heads/release/v1.2" {
		t.Fatalf("unexpected ref: %q", got)
	}
	key := ghsource.BindingOpaqueKey(b)
	if len(key) != 32 {
		t.Fatalf("expected 32 hex chars, got %d", len(key))
	}
	if strings.Contains(key, "release") || strings.Contains(key, "303") {
		t.Fatalf("opaque key leaked binding data: %q", key)
	}
	if key != ghsource.BindingOpaqueKey(testBinding("release/v1.2")) {
		t.Fatal("opaque key must be deterministic")
	}
	if key == ghsource.BindingOpaqueKey(testBinding("main")) {
		t.Fatal("opaque key must differ across branches")
	}

	invalid := []hosted.Binding{
		{InstallationID: 0, OwnerID: 2, RepoID: 3, Branch: "main"},
		{InstallationID: -1, OwnerID: 2, RepoID: 3, Branch: "main"},
		{InstallationID: 1, OwnerID: 0, RepoID: 3, Branch: "main"},
		{InstallationID: 1, OwnerID: 2, RepoID: 0, Branch: "main"},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: ""},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: "refs/heads/main"},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: "../main"},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: "main..other"},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: "main@{1}"},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: "main.lock"},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: "/main"},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: "main/"},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: "a//b"},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: "-bad"},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: "has space"},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: "bad\x00null"},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: "@"},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: ".hidden"},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: "a/.hidden"},
		{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: strings.Repeat("a", 256)},
	}
	for _, bad := range invalid {
		if err := ghsource.ValidateBinding(bad); err == nil {
			t.Errorf("expected invalid binding %+v", bad)
		}
	}
}

func TestCredentialsAndTokensRedactedInFormatting(t *testing.T) {
	t.Parallel()
	f, err := fixture.New(testBinding("main"), "")
	if err != nil {
		t.Fatalf("fixture.New: %v", err)
	}
	defer f.Close()

	f.AddUser("u1", 9001)
	link, ok := f.UserLink("u1")
	if !ok {
		t.Fatal("expected user link")
	}
	for _, formatted := range []string{
		link.String(),
		fmt.Sprint(link),
		fmt.Sprintf("%#v", link),
		f.AppCredentials().String(),
		fmt.Sprintf("%#v", f.AppCredentials()),
		f.Client().String(),
		fmt.Sprintf("%#v", f.Client()),
	} {
		if strings.Contains(formatted, link.UserToken) {
			t.Fatalf("formatted output leaked user token: %s", formatted)
		}
		if strings.Contains(formatted, "BEGIN") {
			t.Fatalf("formatted output leaked private key marker: %s", formatted)
		}
	}
}

func TestClientRejectsNonHTTPSAndInvalidCredentials(t *testing.T) {
	t.Parallel()
	f, err := fixture.New(testBinding("main"), "")
	if err != nil {
		t.Fatalf("fixture.New: %v", err)
	}
	defer f.Close()

	badConfigs := []ghsource.Config{
		{
			Binding:           testBinding("main"),
			AppCredentials:    f.AppCredentials(),
			APIBaseURL:        "http://127.0.0.1:8080",
			AllowLoopbackHTTP: false,
		},
		{
			Binding:           testBinding("main"),
			AppCredentials:    f.AppCredentials(),
			APIBaseURL:        "http://example.invalid",
			AllowLoopbackHTTP: true,
		},
		{
			Binding:        testBinding("main"),
			AppCredentials: f.AppCredentials(),
			APIBaseURL:     "https://user:pass@api.github.com",
		},
		{
			Binding:        testBinding("main"),
			AppCredentials: f.AppCredentials(),
			GitBaseURL:     "https://github.com?foo=bar",
		},
		{
			Binding:        testBinding("main"),
			AppCredentials: nil,
		},
	}
	for i, cfg := range badConfigs {
		if _, err := ghsource.NewClient(cfg); err == nil {
			t.Errorf("case %d: expected NewClient error, got nil", i)
		}
	}

	if _, err := ghsource.NewAppCredentials(1001, []byte("not-a-valid-pem"), 0); err == nil {
		t.Fatal("expected error for invalid PEM")
	}
	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ecDER, err := x509.MarshalPKCS8PrivateKey(ecKey)
	if err != nil {
		t.Fatal(err)
	}
	ecPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: ecDER})
	if _, err := ghsource.NewAppCredentials(1001, ecPEM, 0); err == nil {
		t.Fatal("expected error for non-RSA key")
	}
	if _, err := ghsource.NewAppCredentials(1001, nil, 0); err == nil {
		t.Fatal("expected error for empty PEM")
	}
}

func TestLinkLocalChecksAndStableFingerprint(t *testing.T) {
	t.Parallel()
	now := time.Unix(1_700_000_000, 0).UTC()
	f, err := fixture.NewWithOptions(testBinding("main"), "", fixture.Options{
		Clock: func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("fixture.NewWithOptions: %v", err)
	}
	defer f.Close()

	exp := now.Add(time.Hour)
	f.AddUser("u1", 5001)
	f.SetUserOptions("u1", fixture.UserOptions{LocalExpiresAt: &exp})
	gh := f.Client()

	link1, err := gh.Link("u1")
	if err != nil {
		t.Fatalf("Link(u1): %v", err)
	}
	link2, err := gh.Link("u1")
	if err != nil {
		t.Fatalf("Link(u1) second call: %v", err)
	}
	if len(gh.Calls()) != 0 {
		t.Fatalf("Link must not make HTTP calls, got %v", gh.Calls())
	}
	if link1 != link2 {
		t.Fatalf("Link must be stable and comparable: %+v vs %+v", link1, link2)
	}
	if link1.UserID != 5001 || !link1.Expires.Equal(exp) {
		t.Fatalf("unexpected Link values: %+v", link1)
	}

	rawLink, _ := f.UserLink("u1")
	if strings.Contains(string(link1.Fingerprint[:]), rawLink.UserToken) {
		t.Fatal("fingerprint must not contain raw token")
	}

	f.RotateUserToken("u1")
	link3, err := gh.Link("u1")
	if err != nil {
		t.Fatalf("Link after rotate: %v", err)
	}
	if link3.Fingerprint == link1.Fingerprint {
		t.Fatal("fingerprint must change when user token rotates")
	}

	now = exp
	if _, err := gh.Link("u1"); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied at expiry boundary, got %v", err)
	}
	now = exp.Add(-time.Minute)
	if _, err := gh.Link("u1"); err != nil {
		t.Fatalf("expected valid Link before expiry, got %v", err)
	}

	if err := f.RevokeUser("u1", "local"); err != nil {
		t.Fatal(err)
	}
	if _, err := gh.Link("u1"); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied after local revocation, got %v", err)
	}
	if _, err := gh.Link("unknown"); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied for unknown subject, got %v", err)
	}
	if _, err := gh.Link("   "); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected ErrDenied for blank subject, got %v", err)
	}
}

func TestAuthorizeChecksExactSameLinkBeforeAndAfterIO(t *testing.T) {
	t.Parallel()
	now := time.Unix(1_700_000_000, 0).UTC()
	var clockMu sync.Mutex
	getNow := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	setNow := func(ts time.Time) {
		clockMu.Lock()
		defer clockMu.Unlock()
		now = ts
	}

	f, err := fixture.NewWithOptions(testBinding("main"), "", fixture.Options{
		Clock: getNow,
	})
	if err != nil {
		t.Fatalf("fixture.NewWithOptions: %v", err)
	}
	defer f.Close()

	sha := f.Head()
	exp := now.Add(time.Minute)
	f.AddUser("u1", 6001)
	f.SetUserOptions("u1", fixture.UserOptions{LocalExpiresAt: &exp})
	gh := f.Client()

	link, err := gh.Link("u1")
	if err != nil {
		t.Fatal(err)
	}

	if err := gh.Authorize(context.Background(), "u1", sha, hosted.Link{}); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected zero link denied, got %v", err)
	}
	wrongFP := link
	wrongFP.Fingerprint[0] ^= 0xff
	if err := gh.Authorize(context.Background(), "u1", sha, wrongFP); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected mismatched fingerprint denied, got %v", err)
	}
	if len(gh.Calls()) != 0 {
		t.Fatalf("pre-IO link mismatch must fail before network I/O, got %v", gh.Calls())
	}

	cases := []struct {
		name   string
		mutate func()
		reset  func()
	}{
		{
			name:   "local_revocation_during_io",
			mutate: func() { _ = f.RevokeUser("u1", "local") },
			reset:  func() { f.SetUserOptions("u1", fixture.UserOptions{LocalRevoked: ptr(false)}) },
		},
		{
			name:   "token_rotation_during_io",
			mutate: func() { f.RotateUserToken("u1") },
			reset:  func() {},
		},
		{
			name:   "local_expiry_during_io",
			mutate: func() { setNow(exp.Add(time.Second)) },
			reset:  func() { setNow(exp.Add(-time.Minute)) },
		},
		{
			name:   "linked_user_id_change_during_io",
			mutate: func() { f.SetLinkedUserID("u1", 9999) },
			reset:  func() { f.SetLinkedUserID("u1", 6001) },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			curLink, err := gh.Link("u1")
			if err != nil {
				t.Fatalf("Link before subtest: %v", err)
			}
			var fired atomic.Bool
			f.SetRequestHook(func(_ string, path string) {
				if strings.HasPrefix(path, "/repositories/") && fired.CompareAndSwap(false, true) {
					tc.mutate()
				}
			})
			err = gh.Authorize(context.Background(), "u1", sha, curLink)
			f.SetRequestHook(nil)
			tc.reset()
			if !fired.Load() {
				t.Fatal("expected mid-flight hook to trigger during GitHub I/O")
			}
			if !errors.Is(err, hosted.ErrDenied) {
				t.Fatalf("expected post-IO denial, got %v", err)
			}
		})
	}
}

func TestTipAuthorizeHappyPathFastForwardRewriteAndMetrics(t *testing.T) {
	t.Parallel()
	f, err := fixture.New(testBinding("main"), "")
	if err != nil {
		t.Fatalf("fixture.New: %v", err)
	}
	defer f.Close()

	sha1 := f.Head()
	f.AddUser("u1", 5001)
	f.AddUser("u2", 5002)
	gh := f.Client()
	ctx := context.Background()

	l1, err := gh.Link("u1")
	if err != nil {
		t.Fatal(err)
	}
	l2, err := gh.Link("u2")
	if err != nil {
		t.Fatal(err)
	}

	if got, err := gh.Tip(ctx); err != nil || got != sha1 {
		t.Fatalf("Tip() = %q, %v; want %q", got, err, sha1)
	}
	if err := gh.Authorize(ctx, "u1", sha1, l1); err != nil {
		t.Fatalf("Authorize u1 sha1: %v", err)
	}
	if err := gh.Authorize(ctx, "u2", sha1, l2); err != nil {
		t.Fatalf("Authorize u2 sha1: %v", err)
	}

	sha2 := strings.Repeat("b", 40)
	if err := f.SetHead(sha2, false); err != nil {
		t.Fatal(err)
	}
	if got, err := gh.Tip(ctx); err != nil || got != sha2 {
		t.Fatalf("Tip() after ff = %q, %v; want %q", got, err, sha2)
	}
	if err := gh.Authorize(ctx, "u1", sha1, l1); err != nil {
		t.Fatalf("ancestor sha1 should remain authorized during ff: %v", err)
	}
	if err := gh.Authorize(ctx, "u1", sha2, l1); err != nil {
		t.Fatalf("Authorize u1 sha2: %v", err)
	}

	f.SetAccess("u1", false)
	if err := gh.Authorize(ctx, "u1", sha2, l1); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected u1 denied after SetAccess(false), got %v", err)
	}
	if err := gh.Authorize(ctx, "u2", sha2, l2); err != nil {
		t.Fatalf("u2 must remain unaffected: %v", err)
	}

	sha3 := strings.Repeat("c", 40)
	if err := f.SetHead(sha3, true); err != nil {
		t.Fatal(err)
	}
	if got, err := gh.Tip(ctx); err != nil || got != sha3 {
		t.Fatalf("Tip() after rewrite = %q, %v; want %q", got, err, sha3)
	}
	if err := gh.Authorize(ctx, "u2", sha1, l2); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("rewritten sha1 must be denied even for u2, got %v", err)
	}
	if err := gh.Authorize(ctx, "u2", sha3, l2); err != nil {
		t.Fatalf("Authorize u2 sha3: %v", err)
	}

	calls := gh.Calls()
	if calls["GET /user"] == 0 || calls["GET /app/installations/:id"] == 0 || calls["GET /repositories/:id/compare/:base...:head"] == 0 {
		t.Fatalf("missing expected endpoint metrics: %v", calls)
	}
	m := gh.Metrics()
	if m.TipChecks != 3 || m.AuthorizeChecks != 8 || m.AuthorizeAllowed != 6 || m.AuthorizeDenied != 2 {
		t.Fatalf("unexpected metrics counters: %+v", m)
	}
	if !m.HasRateLimitLimit || m.LastRateLimitLimit != 5000 || !m.HasLastCheckLatency {
		t.Fatalf("missing rate-limit or latency metrics: %+v", m)
	}

	gh.ResetMetrics()
	if len(gh.Calls()) != 0 || gh.Metrics().CallsTotal != 0 || gh.Metrics().AuthorizeChecks != 0 {
		t.Fatalf("ResetMetrics did not clear metrics: calls=%v metrics=%+v", gh.Calls(), gh.Metrics())
	}
}
