//go:build unix && cgo

package controller

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

var revA = strings.Repeat("a", 40)
var revB = strings.Repeat("b", 40)
var rewrite = strings.Repeat("0", 40)

type fake struct {
	now                                                              time.Time
	tip                                                              string
	offline, denied, failBuild, failFetch, noChecks, lose, contested bool
	generation                                                       byte
	calls, boots, builds, policies                                   atomic.Int32
	afterRequest, onCheck, onBuild, onOpen                           func()
	links                                                            map[string]hosted.Link
}

func (f *fake) Binding() hosted.Binding {
	return hosted.Binding{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: "main"}
}
func (f *fake) InvalidateInstallationToken()        {}
func (f *fake) Link(s string) (hosted.Link, error)  { return f.links[s], nil }
func (f *fake) Tip(context.Context) (string, error) { return f.tip, nil }
func (f *fake) Authorize(_ context.Context, subject, revision string, link hosted.Link) error {
	f.calls.Add(1)
	if f.onCheck != nil {
		f.onCheck()
	}
	if f.offline || f.denied && subject == "alice" || f.tip == "" || revision > f.tip || f.links[subject] != link {
		return hosted.ErrDenied
	}
	return nil
}
func (f *fake) Fetch(context.Context, string, string) error {
	if f.failFetch {
		return hosted.ErrDenied
	}
	return nil
}
func (f *fake) Ancestor(_ context.Context, older, newer string) (bool, error) {
	return older < newer, nil
}
func (f *fake) Build(_ context.Context, s string, prev []hosted.Entry) (hosted.Snapshot, error) {
	f.builds.Add(1)
	if f.onBuild != nil {
		f.onBuild()
	}
	if f.failBuild {
		return hosted.Snapshot{}, hosted.ErrDenied
	}
	f.generation++
	id := fmt.Sprint(f.generation)
	if len(prev) > 0 {
		id = prev[0].ID
	}
	return hosted.Snapshot{Revision: s, Key: [32]byte{1}, Ciphertext: []byte(s), Manifest: []hosted.Entry{{Path: "notes/" + s + ".md", ID: id}}}, nil
}
func (f *fake) Close() error { return nil }
func (f *fake) Acquire(context.Context, string, bool) (hosted.Claim, error) {
	if f.contested {
		return nil, hosted.ErrCapacity
	}
	return &reader{f: f, id: f.boots.Add(1)}, nil
}
func (f *fake) Maintain(context.Context) ([]string, error) { return nil, nil }

type reader struct {
	f      *fake
	id     int32
	closed atomic.Bool
	rev    string
}

func (r *reader) HostID() string { return "host" }
func (r *reader) Activate(commit func() error) error {
	if r.f.lose {
		return hosted.ErrDisconnected
	}
	return commit()
}
func (r *reader) Guest() hosted.Guest     { return r }
func (r *reader) Release() error          { return r.Close() }
func (r *reader) Healthy() bool           { return r.Alive() }
func (r *reader) Alive() bool             { return !r.closed.Load() }
func (r *reader) Close() error            { r.closed.Store(true); return nil }
func (r *reader) Metrics() hosted.Metrics { return hosted.Metrics{} }
func (r *reader) Recipient() (string, string) {
	return fmt.Sprintf("%064x", r.id), fmt.Sprintf("%064x", r.id+100)
}
func (r *reader) Open(ctx context.Context, a hosted.Assignment, auth hosted.Authorize) error {
	if err := auth(ctx); err != nil {
		return err
	}
	r.rev = a.Revision
	if string(a.Ciphertext) != r.rev {
		return hosted.ErrDenied
	}
	if r.f.onOpen != nil {
		r.f.onOpen()
	}
	return auth(ctx)
}
func (r *reader) Request(ctx context.Context, _, _, _ string, auth hosted.Authorize) (hosted.Reply, error) {
	if r.f.noChecks {
		return hosted.Reply{Body: []byte("forged")}, nil
	}
	if err := auth(ctx); err != nil {
		return hosted.Reply{}, err
	}
	if r.f.afterRequest != nil {
		r.f.afterRequest()
	}
	if err := auth(ctx); err != nil {
		return hosted.Reply{}, err
	}
	return hosted.Reply{Body: []byte(r.rev), Handles: []string{"id"}}, nil
}
func setup(t *testing.T) (*Controller, *fake, Config) {
	t.Helper()
	f := &fake{tip: revA, now: time.Unix(100, 0), links: map[string]hosted.Link{"alice": {UserID: 1, Fingerprint: [32]byte{1}}, "bob": {UserID: 2, Fingerprint: [32]byte{2}}}}
	cfg := Config{Root: filepath.Join(t.TempDir(), "state"), Run: "trial", Vault: "alpha", Binding: hosted.Binding{InstallationID: 1, OwnerID: 2, RepoID: 3, Branch: "main"}, Source: f, Publisher: f, Pool: f,
		Now:    func() time.Time { return f.now },
		Policy: func(context.Context, string, string, string) error { f.policies.Add(1); return nil },
		Envelopes: func(_ context.Context, a *hosted.Assignment, k [32]byte) error {
			if k[0] != 1 {
				return hosted.ErrDenied
			}
			a.Attest = func(context.Context, []byte, []byte, []byte) error { return nil }
			a.Wrap = func(context.Context, []byte, []byte) ([]byte, error) { return nil, nil }
			return nil
		}}
	c, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	})
	return c, f, cfg
}
func openA(t *testing.T, c *Controller) {
	t.Helper()
	st, err := c.Status(t.Context(), "alice")
	if err != nil || st.Generation != 1 || st.Revision != revA {
		t.Fatalf("open: %+v %v", st, err)
	}
}
func read(t *testing.T, c *Controller, s string, g int64, want string) {
	t.Helper()
	got, err := c.Read(t.Context(), s, g, "id")
	if want == "" {
		if err == nil || len(got) != 0 {
			t.Fatal("unexpected permission")
		}
		return
	}
	if err != nil || string(got) != want {
		t.Fatalf("read %s %d = %q %v", s, g, got, err)
	}
}
func TestPermissionDeadlineAndIndependentChecks(t *testing.T) {
	c, f, _ := setup(t)
	openA(t, c)
	f.calls.Store(0)
	f.policies.Store(0)
	for range 59 {
		f.now = f.now.Add(time.Minute)
		read(t, c, "alice", 1, revA)
	}
	if f.calls.Load() != 0 || f.policies.Load() != 118 {
		t.Fatal("warm checks")
	}
	f.now = f.now.Add(time.Minute)
	f.offline = true
	read(t, c, "alice", 1, "")
	f.offline = false
	read(t, c, "alice", 1, revA)
	if f.calls.Load() != 2 {
		t.Fatal(f.calls.Load())
	}
	f.noChecks = true
	read(t, c, "alice", 1, "")
}
func TestStaleCredentialAndRevokedLink(t *testing.T) {
	c, f, _ := setup(t)
	openA(t, c)
	f.calls.Store(0)
	link := f.links["alice"]
	link.Fingerprint[0]++
	link.Expires = f.now.Add(time.Minute)
	f.links["alice"] = link
	read(t, c, "alice", 1, revA)
	if f.calls.Load() != 1 {
		t.Fatal("replacement credential reused old permission")
	}
	f.now = f.now.Add(time.Minute)
	read(t, c, "alice", 1, "")
	delete(f.links, "alice")
	read(t, c, "alice", 1, "")
	link.UserID = 3
	link.Expires = time.Time{}
	f.links["alice"] = link
	read(t, c, "alice", 1, "")
}
func TestDuplicateAndAmbiguousWebhooks(t *testing.T) {
	c, f, _ := setup(t)
	openA(t, c)
	read(t, c, "bob", 1, revA)
	f.calls.Store(0)
	event := hosted.Delivery{ID: "one", Kind: "member.removed", UserID: 1, Scope: hosted.InvalidateUsers}
	if err := c.Enqueue(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	read(t, c, "alice", 1, revA)
	if err := c.Enqueue(t.Context(), event); err != nil {
		t.Fatal(err)
	}
	read(t, c, "alice", 1, revA)
	read(t, c, "bob", 1, revA)
	if f.calls.Load() != 1 || f.boots.Load() != 1 {
		t.Fatal("invalidated peer or accepted duplicate")
	}
	event.Kind = "other"
	if err := c.Enqueue(t.Context(), event); err == nil {
		t.Fatal("accepted conflicting id")
	}
	if err := c.Enqueue(t.Context(), hosted.Delivery{ID: "two", Kind: "membership.removed", UserID: 0, Scope: hosted.InvalidateUsers}); err != nil {
		t.Fatal(err)
	}
	read(t, c, "alice", 1, revA)
	read(t, c, "bob", 1, revA)
	if f.calls.Load() != 3 {
		t.Fatal("ambiguous signal did not fence all")
	}
}
func TestInvalidationDuringCheckAndAnswer(t *testing.T) {
	for _, stage := range []string{"check", "answer"} {
		t.Run(stage, func(t *testing.T) {
			c, f, _ := setup(t)
			openA(t, c)
			invalidate := func() {
				if err := c.Enqueue(t.Context(), hosted.Delivery{ID: "remove", Kind: "member.removed", UserID: 2, Scope: hosted.InvalidateUsers}); err != nil {
					t.Fatal(err)
				}
			}
			if stage == "check" {
				f.onCheck = invalidate
			} else {
				f.afterRequest = invalidate
			}
			read(t, c, "bob", 1, "")
			f.afterRequest = nil
			f.onCheck = nil
			read(t, c, "alice", 1, revA)
			read(t, c, "bob", 1, revA)
		})
	}
}
func TestCoalescedOpenAndPermissionMiss(t *testing.T) {
	c, f, _ := setup(t)
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			st, err := c.Status(t.Context(), "alice")
			if err != nil || st.Generation != 1 {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if f.boots.Load() != 1 {
		t.Fatal("duplicate open")
	}
	f.calls.Store(0)
	for range 12 {
		wg.Go(func() {
			_, err := c.Search(t.Context(), "bob", 1, "q")
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if f.calls.Load() != 1 {
		t.Fatal("duplicate remote validation", f.calls.Load())
	}
}
func TestRefreshFailureAndRewrite(t *testing.T) {
	c, f, _ := setup(t)
	openA(t, c)
	f.tip = revB
	for _, flag := range []*bool{&f.failFetch, &f.failBuild, &f.contested, &f.lose} {
		*flag = true
		if c.Refresh(t.Context(), "alice") == nil {
			t.Fatal("failure accepted")
		}
		*flag = false
		st, err := c.Status(t.Context(), "alice")
		if err != nil || !st.Stale {
			t.Fatalf("missing stale status: %+v %v", st, err)
		}
		read(t, c, "alice", 1, revA)
	}
	if err := c.Refresh(t.Context(), "alice"); err != nil {
		t.Fatal(err)
	}
	read(t, c, "alice", 1, "")
	read(t, c, "alice", 2, revB)
	if c.Label(2, "s_1") != revB+".md" {
		t.Fatal("lost identity")
	}
	f.tip = rewrite
	f.failBuild = true
	if c.Refresh(t.Context(), "alice") == nil {
		t.Fatal("failure accepted")
	}
	read(t, c, "alice", 2, "")
	f.failBuild = false
	st, err := c.Status(t.Context(), "alice")
	if err != nil || st.Revision != rewrite || c.Label(st.Generation, "s_1") != "" {
		t.Fatal(st, err)
	}
}
func TestDurableOwnerAndRecovery(t *testing.T) {
	c, f, cfg := setup(t)
	openA(t, c)
	if other, err := New(cfg); err == nil {
		_ = other.Close()
		t.Fatal("second controller acquired journal")
	}
	if err := c.Revoke("bob"); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	next, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if _, err = next.Status(t.Context(), "bob"); !errors.Is(err, hosted.ErrDenied) {
		t.Fatal("revocation lost")
	}
	st, err := next.Status(t.Context(), "alice")
	if err != nil || st.Generation != 2 || f.builds.Load() != 1 {
		t.Fatal(st, err)
	}
	if err = os.WriteFile(filepath.Join(cfg.Root, next.current.digest), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = next.refresh(t.Context(), "alice", relocate); err == nil {
		t.Fatal("corrupt object accepted")
	}
	read(t, next, "alice", 2, revA)
}
