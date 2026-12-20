//go:build unix

package ghsource_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ghsource"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ghsource/fixture"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func TestFetchWithLoopbackGitHTTPBackendAndZeroCredentialLeakage(t *testing.T) {
	t.Parallel()
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git binary unavailable")
	}

	tmpDir := t.TempDir()
	originDir, sha1, err := fixture.CreateBareOrigin(
		filepath.Join(tmpDir, "origin.git"),
		"main",
		map[string][]byte{"note.md": []byte("# First revision\n")},
		"initial",
	)
	if err != nil {
		t.Fatalf("CreateBareOrigin: %v", err)
	}

	binding := testBinding("main")
	f, err := fixture.New(binding, originDir)
	if err != nil {
		t.Fatalf("fixture.New: %v", err)
	}
	defer f.Close()

	f.AddUser("u1", 4001)

	spyLog := filepath.Join(tmpDir, "git-spy.log")
	spyGit := filepath.Join(tmpDir, "git-spy.sh")
	spyBody := fmt.Sprintf("#!/bin/sh\n{\n  printf 'ARGS:%%s\\n' \"$*\"\n  env\n  printf '---\\n'\n} >> %q\nexec %q \"$@\"\n", spyLog, realGit)
	if err := os.WriteFile(spyGit, []byte(spyBody), 0o700); err != nil {
		t.Fatalf("write spy git wrapper: %v", err)
	}

	gh, err := f.ClientWithConfig(func(cfg *ghsource.Config) {
		cfg.GitBin = spyGit
	})
	if err != nil {
		t.Fatalf("ClientWithConfig: %v", err)
	}

	ctx := context.Background()
	if got, err := gh.Tip(ctx); err != nil || got != sha1 {
		t.Fatalf("Tip() = %q, %v; want %q", got, err, sha1)
	}
	l1, err := gh.Link("u1")
	if err != nil {
		t.Fatal(err)
	}
	if err := gh.Authorize(ctx, "u1", sha1, l1); err != nil {
		t.Fatalf("Authorize sha1: %v", err)
	}

	mirrorDir := filepath.Join(tmpDir, "mirror.git")
	res, err := gh.FetchMirror(ctx, mirrorDir, "")
	if err != nil {
		t.Fatalf("FetchMirror: %v", err)
	}
	if res.Revision != sha1 || res.Tip != sha1 || res.Ref != "refs/heads/main" {
		t.Fatalf("unexpected FetchResult: %+v", res)
	}

	info, err := os.Stat(mirrorDir)
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("expected 0700 mirror dir, got %v (err=%v)", info.Mode().Perm(), err)
	}

	var saw401, saw200 bool
	for _, rec := range f.RequestLog() {
		if strings.HasPrefix(rec.Path, "/git/") {
			if rec.Status == http.StatusUnauthorized {
				saw401 = true
			}
			if rec.Status == http.StatusOK {
				saw200 = true
			}
		}
	}
	if !saw401 || !saw200 {
		t.Fatalf("expected git-http-backend 401 challenge followed by 200, log=%v", f.RequestLog())
	}

	minted := f.MintedInstallationTokens()
	if len(minted) != 1 {
		t.Fatalf("expected 1 minted installation token, got %d", len(minted))
	}
	token := minted[0]

	spyBytes, err := os.ReadFile(spyLog)
	if err != nil {
		t.Fatalf("read spy log: %v", err)
	}
	spyText := string(spyBytes)
	if strings.Contains(spyText, token) {
		t.Fatal("installation token leaked into git argv or environment")
	}
	if strings.Contains(spyText, "http.extraHeader") {
		t.Fatal("git fetch must not use http.extraHeader")
	}

	cfgBytes, err := os.ReadFile(filepath.Join(mirrorDir, "config"))
	if err != nil {
		t.Fatalf("read mirror config: %v", err)
	}
	if strings.Contains(string(cfgBytes), token) || strings.Contains(string(cfgBytes), "x-access-token") {
		t.Fatal("credential material leaked into bare mirror config")
	}

	blob, err := exec.Command(realGit, "--git-dir", mirrorDir, "show", sha1+":note.md").Output()
	if err != nil {
		t.Fatalf("git show note.md: %v", err)
	}
	if string(blob) != "# First revision\n" {
		t.Fatalf("unexpected blob: %q", string(blob))
	}

	sha2, err := fixture.CommitToOrigin(
		originDir,
		"main",
		map[string][]byte{"note.md": []byte("# Second revision\n")},
		nil,
		"second",
		false,
		false,
	)
	if err != nil {
		t.Fatalf("CommitToOrigin ff: %v", err)
	}
	if got, err := gh.Tip(ctx); err != nil || got != sha2 {
		t.Fatalf("Tip after ff = %q, %v; want %q", got, err, sha2)
	}
	if err := gh.Authorize(ctx, "u1", sha1, l1); err != nil {
		t.Fatalf("ancestor sha1 should remain authorized: %v", err)
	}
	if err := gh.Authorize(ctx, "u1", sha2, l1); err != nil {
		t.Fatalf("sha2 should be authorized: %v", err)
	}
	if err := gh.Fetch(ctx, mirrorDir, sha1); err != nil {
		t.Fatalf("Fetch with ancestor revision failed: %v", err)
	}

	sha3, err := fixture.CommitToOrigin(
		originDir,
		"main",
		map[string][]byte{"note.md": []byte("# Rewritten lineage\n")},
		nil,
		"rewrite",
		true,
		true,
	)
	if err != nil {
		t.Fatalf("CommitToOrigin rewrite: %v", err)
	}
	if got, err := gh.Tip(ctx); err != nil || got != sha3 {
		t.Fatalf("Tip after rewrite = %q, %v; want %q", got, err, sha3)
	}
	if err := gh.Authorize(ctx, "u1", sha1, l1); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("expected rewritten sha1 denied, got %v", err)
	}
	if err := gh.Authorize(ctx, "u1", sha3, l1); err != nil {
		t.Fatalf("Authorize sha3: %v", err)
	}
	if err := gh.Fetch(ctx, mirrorDir, sha1); !errors.Is(err, ghsource.ErrBinding) {
		t.Fatalf("expected ErrBinding for non-ancestor sha1 after rewrite, got %v", err)
	}
	if err := gh.Fetch(ctx, mirrorDir, sha3); err != nil {
		t.Fatalf("Fetch sha3: %v", err)
	}

	symMirror := filepath.Join(tmpDir, "sym-mirror.git")
	if err := os.Symlink(mirrorDir, symMirror); err != nil {
		t.Fatal(err)
	}
	if err := gh.Fetch(ctx, symMirror, sha3); !errors.Is(err, ghsource.ErrBinding) {
		t.Fatalf("expected ErrBinding for symlink mirror_dir, got %v", err)
	}

	f.Outage(true)
	if err := gh.Fetch(ctx, mirrorDir, sha3); !errors.Is(err, ghsource.ErrUnavailable) {
		t.Fatalf("expected ErrUnavailable during outage Fetch, got %v", err)
	}
	f.Outage(false)

	f.SuspendInstallation()
	if err := gh.Fetch(ctx, mirrorDir, sha3); err == nil {
		t.Fatal("expected error fetching from suspended installation")
	}
	f.UnsuspendInstallation()

	receiveReq, err := http.NewRequestWithContext(ctx, http.MethodGet,
		f.GitBaseURL()+"/"+f.FullName()+".git/info/refs?service=git-receive-pack", nil)
	if err != nil {
		t.Fatal(err)
	}
	receiveReq.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token)))
	resp, err := http.DefaultClient.Do(receiveReq)
	if err != nil {
		t.Fatalf("receive-pack probe: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for git-receive-pack, got %d", resp.StatusCode)
	}
}

func TestSlashBranchFetchAndStaticUserLinks(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary unavailable")
	}

	tmpDir := t.TempDir()
	binding := testBinding("release/v1.0")
	originDir, sha1, err := fixture.CreateBareOrigin(
		filepath.Join(tmpDir, "slash-origin.git"),
		"release/v1.0",
		map[string][]byte{"doc.md": []byte("# Release branch\n")},
		"release",
	)
	if err != nil {
		t.Fatalf("CreateBareOrigin: %v", err)
	}

	f, err := fixture.New(binding, originDir)
	if err != nil {
		t.Fatalf("fixture.New: %v", err)
	}
	defer f.Close()

	f.AddUser("u1", 9101)
	rawLink, ok := f.UserLink("u1")
	if !ok {
		t.Fatal("expected u1 link")
	}

	gh, err := f.ClientWithConfig(func(cfg *ghsource.Config) {
		cfg.UserLinks = ghsource.StaticUserLinks(map[string]ghsource.UserLink{"u1": rawLink})
	})
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	if got, err := gh.Tip(ctx); err != nil || got != sha1 {
		t.Fatalf("Tip() = %q, %v; want %q", got, err, sha1)
	}
	l1, err := gh.Link("u1")
	if err != nil {
		t.Fatal(err)
	}
	if err := gh.Authorize(ctx, "u1", sha1, l1); err != nil {
		t.Fatalf("Authorize slash branch: %v", err)
	}
	res, err := gh.FetchMirror(ctx, filepath.Join(tmpDir, "slash-mirror.git"), sha1)
	if err != nil {
		t.Fatalf("FetchMirror slash branch: %v", err)
	}
	if res.Tip != sha1 || res.Ref != "refs/heads/release/v1.0" {
		t.Fatalf("unexpected slash branch fetch result: %+v", res)
	}
}
