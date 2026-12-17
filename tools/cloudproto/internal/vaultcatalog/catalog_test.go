//go:build unix

package vaultcatalog

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ghsource"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ghsource/fixture"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

const subject = "private-ao-subject"

func setup(t *testing.T) (*fixture.Fixture, Config) {
	t.Helper()
	f, err := fixture.New(hosted.Binding{InstallationID: 11, OwnerID: 12, RepoID: 13, Branch: "project/private"}, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.Close)
	f.AddUser(subject, 17)
	f.AddUser("peer", 18)
	cfg := Config{Dir: filepath.Join(t.TempDir(), "catalog"), Key: [32]byte{42}, Prepared: []hosted.Binding{f.Binding()}, GitHub: ghsource.Config{UserLinks: f.UserLinkResolver, AppCredentials: f.AppCredentials(), APIBaseURL: f.APIBaseURL(), GitBaseURL: f.GitBaseURL(), AllowLoopbackHTTP: true}}
	return f, cfg
}

func mustOpen(t *testing.T, cfg Config) *Catalog {
	t.Helper()
	c, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	})
	return c
}

func TestPrivateMembership(t *testing.T) {
	f, cfg := setup(t)
	ctx := t.Context()
	c := mustOpen(t, cfg)
	b := f.Binding()
	repos, err := c.Repositories(ctx, subject)
	if err != nil || !slices.Equal(repos, []Repository{{ID: 13, Path: f.FullName(), Private: true, DefaultBranch: b.Branch}}) {
		t.Fatal(repos, err)
	}
	names, err := c.Branches(ctx, subject, 13)
	if err != nil || !slices.Equal(names, []string{b.Branch}) {
		t.Fatal(names, err)
	}
	f.ClearRequestLog()
	v, err := c.Add(ctx, subject, 13, b.Branch, "Hidden project")
	if err != nil || v.Epoch <= 0 || v.Chat || v.Binding != b || v.ID != ghsource.BindingOpaqueKey(b) || v.Name != "Hidden project" || v.Path != f.FullName() {
		t.Fatal(v, err)
	}
	for _, auth := range []string{"installation", "user"} {
		if !slices.ContainsFunc(f.RequestLog(), func(r fixture.RequestRecord) bool {
			return r.AuthKind == auth && r.Path == "/repositories/13/branches/"+b.Branch && r.Status == 200
		}) {
			t.Errorf("missing %s proof", auth)
		}
	}
	wire, err := json.Marshal(v)
	if err != nil || strings.Contains(string(wire), "Epoch") || strings.Contains(string(wire), "Binding") {
		t.Fatal(string(wire), err)
	}
	if rows, err := c.List(ctx, "peer"); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	if err = c.Remove(ctx, "peer", v.ID); err != hosted.ErrRemoved {
		t.Fatal(err)
	}
	if _, err = c.Consent(ctx, "peer", v.ID, true); err != hosted.ErrRemoved {
		t.Fatal(err)
	}
	peer, err := c.Add(ctx, "peer", 13, b.Branch, "")
	if err != nil || peer.ID != v.ID || peer.Name != f.FullName() || peer.Epoch <= v.Epoch {
		t.Fatal(peer, err)
	}
	on, err := c.Consent(ctx, subject, v.ID, true)
	if err != nil || !on.Chat || on.Epoch <= peer.Epoch {
		t.Fatal(on, err)
	}
	duplicate, err := c.Add(ctx, subject, 13, b.Branch, "different")
	if err != nil || duplicate != on {
		t.Fatal(duplicate, err)
	}
	if rows, err := c.List(ctx, subject); err != nil || !slices.Equal(rows, []Vault{on}) {
		t.Fatal(rows, err)
	}
	if err = c.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(cfg.Dir, "catalog.sqlite"))
	if err != nil || !bytes.HasPrefix(data, []byte("SQLite format 3")) {
		t.Fatal("missing SQLite catalog", err)
	}
	link, _ := f.UserLink(subject)
	for _, value := range []string{subject, v.Name, v.ID, v.Path, b.Branch, link.UserToken} {
		if bytes.Contains(data, []byte(value)) {
			t.Error("plaintext catalog field on disk")
		}
	}
	wrong := cfg
	wrong.Key[1] = 1
	if _, err = New(wrong); err != hosted.ErrDenied {
		t.Fatal("wrong key", err)
	}
	c = mustOpen(t, cfg)
	f.ClearRequestLog()
	f.RotateUserToken(subject)
	if got, err := c.Get(ctx, subject, v.ID); err != nil || got != on {
		t.Fatal(got, err)
	}
	f.SetLinkedUserID(subject, 18)
	if _, err = c.Get(ctx, subject, v.ID); err != hosted.ErrRemoved {
		t.Fatal("relink exposed another membership", err)
	}
	f.SetLinkedUserID(subject, 17)
	if len(f.RequestLog()) != 0 {
		t.Fatal("warm Get called GitHub")
	}
	off, err := c.Consent(ctx, subject, v.ID, false)
	if err != nil || off.Chat || off.Epoch <= on.Epoch {
		t.Fatal(off, err)
	}
	if err = c.Remove(ctx, subject, v.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Get(ctx, subject, v.ID); err != hosted.ErrRemoved {
		t.Fatal(err)
	}
	again, err := c.Add(ctx, subject, 13, b.Branch, "new")
	if err != nil || again.ID != v.ID || again.Chat || again.Epoch <= off.Epoch+1 {
		t.Fatal(again, err)
	}
	if got, err := c.Get(ctx, "peer", v.ID); err != nil || got != peer {
		t.Fatal(got, err)
	}
}

func TestFailClosed(t *testing.T) {
	f, cfg := setup(t)
	ctx := t.Context()
	b := f.Binding()
	empty := cfg
	empty.Prepared = nil
	if _, err := New(empty); err != hosted.ErrDenied {
		t.Fatal("empty enrollment", err)
	}
	c := mustOpen(t, cfg)
	cfg.Prepared[0].RepoID = 999
	if _, err := c.Repositories(ctx, "unlinked"); err != hosted.ErrDenied {
		t.Fatal(err)
	}
	if _, err := c.Branches(ctx, subject, 999); err != hosted.ErrDenied {
		t.Fatal(err)
	}
	if _, err := c.Add(ctx, subject, 999, b.Branch, ""); err != hosted.ErrDenied {
		t.Fatal(err)
	}
	if _, err := c.Add(ctx, subject, 13, "https://example.com/a/b", ""); err != hosted.ErrDenied {
		t.Fatal(err)
	}
	if _, err := c.Source(hosted.Binding{InstallationID: 11, OwnerID: 12, RepoID: 999, Branch: "main"}); err != hosted.ErrDenied {
		t.Fatal(err)
	}
	if len(f.RequestLog()) != 0 {
		t.Fatal("probed invalid input")
	}
	if _, err := c.Add(ctx, subject, 13, "absent", ""); err != hosted.ErrDenied {
		t.Fatal(err)
	}
	f.SetRequestHook(func(_, path string) {
		if strings.Contains(path, "/commits/") {
			f.SetLinkedUserID(subject, 27)
		}
	})
	if _, err := c.Add(ctx, subject, 13, b.Branch, ""); err != hosted.ErrDenied {
		t.Fatal("accepted relink", err)
	}
	f.SetRequestHook(nil)
	f.SetLinkedUserID(subject, 17)
	if rows, err := c.List(ctx, subject); err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	v, err := c.Add(ctx, subject, 13, b.Branch, "")
	if err != nil {
		t.Fatal(err)
	}
	f.Outage(true)
	if _, err = c.Add(ctx, subject, 13, b.Branch, ""); err != hosted.ErrStale {
		t.Fatal("stale proof", err)
	}
	f.Outage(false)
	deny := func() {
		t.Helper()
		if rows, _ := c.List(ctx, subject); len(rows) > 0 {
			t.Fatal("listed revoked vault")
		}
		if _, err = c.Add(ctx, subject, 13, b.Branch, ""); err != hosted.ErrDenied {
			t.Fatal("duplicate bypass", err)
		}
		if _, err = c.Consent(ctx, subject, v.ID, true); err != hosted.ErrDenied {
			t.Fatal("consent bypass", err)
		}
	}
	f.TransferRepo(99)
	deny()
	f.TransferRepo(12)
	f.SetAccess(subject, false)
	deny()
	f.SetAccess(subject, true)
	f.DeleteBranch()
	deny()
	if err = f.RevokeUser(subject, "local"); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Get(ctx, subject, v.ID); err != hosted.ErrDenied {
		t.Fatal(err)
	}
}

func TestConsentCannotCrossRemoval(t *testing.T) {
	f, cfg := setup(t)
	c := mustOpen(t, cfg)
	ctx := t.Context()
	v, err := c.Add(ctx, subject, 13, f.Binding().Branch, "")
	if err != nil {
		t.Fatal(err)
	}
	started, resume := make(chan struct{}), make(chan struct{})
	f.SetRequestHook(func(_, path string) {
		if strings.Contains(path, "/commits/") {
			close(started)
			<-resume
		}
	})
	result := make(chan error, 1)
	go func() { _, err := c.Consent(ctx, subject, v.ID, true); result <- err }()
	select {
	case <-started:
	case err := <-result:
		t.Fatal("no user proof", err)
	}
	release := sync.OnceFunc(func() { close(resume) })
	defer release()
	f.SetRequestHook(nil)
	if err = c.Remove(ctx, subject, v.ID); err != nil {
		t.Fatal(err)
	}
	added, err := c.Add(ctx, subject, 13, v.Branch, "again")
	if err != nil {
		t.Fatal(err)
	}
	release()

	if err = <-result; err != hosted.ErrStale {
		t.Fatal(err)
	}
	if got, err := c.Get(ctx, subject, v.ID); err != nil || got != added || got.Chat {
		t.Fatal(got, err)
	}
}

func TestTamperingAndFilePermissions(t *testing.T) {
	f, cfg := setup(t)
	c := mustOpen(t, cfg)
	ctx := t.Context()
	v, err := c.Add(ctx, subject, 13, f.Binding().Branch, "private")
	if err != nil {
		t.Fatal(err)
	}
	link, err := c.github.Link("peer")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.db.Exec("UPDATE memberships SET principal=?", c.principal("peer", link)); err != nil {
		t.Fatal(err)
	}
	if _, err = c.Get(ctx, "peer", v.ID); err != hosted.ErrDenied {
		t.Fatal("accepted ciphertext from another account", err)
	}
	if err = c.Close(); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(filepath.Join(cfg.Dir, "catalog.sqlite"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err = New(cfg); err != hosted.ErrDenied {
		t.Fatal("accepted shared database", err)
	}
}

func TestTransferToAnotherInstallation(t *testing.T) {
	f, cfg := setup(t)
	c := mustOpen(t, cfg)
	ctx := t.Context()
	if _, err := c.Add(ctx, subject, 13, f.Binding().Branch, "private"); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	b := f.Binding()
	b.OwnerID++
	b.InstallationID++
	next, err := fixture.New(b, "")
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	next.AddUser("peer", 18)
	cfg.GitHub.AppCredentials = next.AppCredentials()
	cfg.GitHub.UserLinks = next.UserLinkResolver
	cfg.GitHub.APIBaseURL = next.APIBaseURL()
	cfg.GitHub.GitBaseURL = next.GitBaseURL()
	c = mustOpen(t, cfg)
	if repos, _ := c.Repositories(ctx, "peer"); len(repos) > 0 {
		t.Error("rediscovered transferred repository")
	}
	if names, _ := c.Branches(ctx, "peer", 13); len(names) > 0 {
		t.Error("listed branches after transfer")
	}
	if _, err = c.Add(ctx, "peer", 13, b.Branch, ""); err != hosted.ErrDenied {
		t.Error("rebound transferred repository", err)
	}
}

func TestConcurrentAddsAcrossConnections(t *testing.T) {
	f, cfg := setup(t)
	ctx := t.Context()
	first, second := mustOpen(t, cfg), mustOpen(t, cfg)
	type result struct {
		v   Vault
		err error
	}
	results := make(chan result, 2)
	for _, c := range []*Catalog{first, second} {
		go func() {
			v, err := c.Add(ctx, subject, 13, f.Binding().Branch, "project")
			results <- result{v, err}
		}()
	}
	a, b := <-results, <-results
	if a.err != nil || b.err != nil || a.v != b.v || a.v.Epoch <= 0 {
		t.Fatal(a, b)
	}
	if rows, err := first.List(ctx, subject); err != nil || !slices.Equal(rows, []Vault{a.v}) {
		t.Fatal(rows, err)
	}
}

func TestPreparedBindingRequiredBeforeFirstAdd(t *testing.T) {
	f, cfg := setup(t)
	b := f.Binding()
	cfg.Prepared[0].Branch = "another"
	c := mustOpen(t, cfg)
	branches, err := c.Branches(t.Context(), subject, b.RepoID)
	if err != nil || len(branches) > 0 {
		t.Fatal(branches, err)
	}
	if _, err = c.Add(t.Context(), subject, b.RepoID, b.Branch, "project"); err != hosted.ErrDenied {
		t.Fatal("unenrolled branch", err)
	}
	if _, err = c.Source(b); err != hosted.ErrDenied {
		t.Fatal("unenrolled source", err)
	}
	cfg.Prepared[0] = b
	cfg.Prepared[0].OwnerID++
	cfg.Dir = filepath.Join(t.TempDir(), "other")
	other := mustOpen(t, cfg)
	if repos, err := other.Repositories(t.Context(), subject); err != nil || len(repos) > 0 {
		t.Fatal("different owner", repos, err)
	}
}
