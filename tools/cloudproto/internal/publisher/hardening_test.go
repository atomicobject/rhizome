package publisher

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRecoverRetainsOldCheckoutAndCreatesCleanTree(t *testing.T) {
	t.Parallel()
	requirePOSIX(t)
	ctx := context.Background()
	h := newHarness(t)
	c1 := h.commitFiles(map[string][]byte{".gitignore": []byte("draft.md\n"), "a.md": []byte("v1\n")})
	p := h.newPublisher()
	if _, err := p.Build(ctx, c1, nil); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(p.Tree(), "a.md"), []byte("LOCAL COMMIT\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitRepo(t, p.Tree(), nil, true, "add", "a.md")
	runGitRepo(t, p.Tree(), nil, true, "commit", "-q", "-m", "local")
	localHeadOut, _ := runGitRepo(t, p.Tree(), nil, true, "rev-parse", "HEAD")
	localHead := strings.TrimSpace(string(localHeadOut))
	if err := os.WriteFile(filepath.Join(p.Tree(), "a.md"), []byte("LOCAL UNSTAGED ON TOP\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.Tree(), "draft.md"), []byte("IGNORED DRAFT\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := snapshotWorkingTree(t, p.Tree())

	cNew := h.rewriteBranch(map[string][]byte{"fresh.md": []byte("rewritten tip\n")})
	if st, err := p.Status(ctx); err != nil || st != StatusDirty {
		t.Fatalf("status = (%q, %v), want dirty", st, err)
	}

	badSHA := h.craftCommitInOrigin([]rawTreeItem{
		{mode: "120000", objType: "blob", data: []byte("/etc/passwd"), name: "evil.md"},
	}, "")
	if _, err := p.Recover(ctx, badSHA); !errors.Is(err, ErrUnsafeTree) {
		t.Fatalf("Recover(unsafe) = %v, want ErrUnsafeTree", err)
	}
	assertTreeUnchanged(t, p.Tree(), before)
	if retained, err := p.RetainedTrees(); err != nil || len(retained) != 0 {
		t.Fatalf("unsafe Recover created retained trees: %v, %v", retained, err)
	}

	retained1, err := p.Recover(ctx, "")
	if err != nil {
		t.Fatalf("Recover: %v", err)
	}
	assertTreeUnchanged(t, retained1, before)
	if got, _ := runGitRepo(t, retained1, nil, true, "rev-parse", "HEAD"); strings.TrimSpace(string(got)) != localHead {
		t.Fatalf("retained1 HEAD = %q, want %q", got, localHead)
	}
	if obs, err := p.Observe(ctx); err != nil || obs.Status != StatusClean || obs.Head != cNew {
		t.Fatalf("post-recover observe = (%+v, %v), want clean at %s", obs, err, cNew)
	}
	if got, _ := os.ReadFile(filepath.Join(p.Tree(), "fresh.md")); string(got) != "rewritten tip\n" {
		t.Fatalf("recovered fresh.md = %q", got)
	}
	if _, err := os.Stat(filepath.Join(p.Tree(), "draft.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("recovered tree unexpectedly kept draft.md")
	}

	if err := os.WriteFile(filepath.Join(p.Tree(), "second.md"), []byte("second edit\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	retained2, err := p.Recover(ctx, cNew)
	if err != nil {
		t.Fatalf("second Recover: %v", err)
	}
	if retained2 == retained1 {
		t.Fatalf("second Recover overwrote first retained path")
	}
	if got, _ := os.ReadFile(filepath.Join(retained1, "draft.md")); string(got) != "IGNORED DRAFT\n" {
		t.Fatalf("retained1 lost draft.md")
	}
	if got, _ := os.ReadFile(filepath.Join(retained2, "second.md")); string(got) != "second edit\n" {
		t.Fatalf("retained2 lost second.md")
	}
	allRetained, err := p.RetainedTrees()
	if err != nil || len(allRetained) != 2 {
		t.Fatalf("RetainedTrees = (%v, %v), want 2", allRetained, err)
	}
}

func TestAncestorValidationAndEdgeCases(t *testing.T) {
	t.Parallel()
	requirePOSIX(t)
	ctx := context.Background()
	h := newHarness(t)
	c1 := h.commitFiles(map[string][]byte{"a.md": []byte("1\n")})
	p := h.newPublisher()
	c2 := h.commitFiles(map[string][]byte{"a.md": []byte("2\n")})
	c3 := h.rewriteBranch(map[string][]byte{"a.md": []byte("3\n")})

	for _, tc := range []struct {
		old, new string
		want     bool
	}{
		{c1, c1, true},
		{c1, c2, true},
		{c2, c1, false},
		{c1, c3, false},
		{strings.Repeat("0", 40), c1, false},
	} {
		got, err := p.Ancestor(ctx, tc.old, tc.new)
		if err != nil || got != tc.want {
			t.Fatalf("Ancestor(%s, %s) = (%v, %v), want %v", tc.old, tc.new, got, err, tc.want)
		}
	}

	for _, bad := range []string{"", "HEAD", "main", "--all", c1[:7], strings.Repeat("g", 40), c1 + ".." + c2} {
		if _, err := p.Ancestor(ctx, bad, c1); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("Ancestor(%q, c1) = %v, want ErrInvalidInput", bad, err)
		}
		if _, err := p.Ancestor(ctx, c1, bad); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("Ancestor(c1, %q) = %v, want ErrInvalidInput", bad, err)
		}
	}
}

func TestHooksFiltersUntrustedConfigAndRecoveryAfterUnsafeTree(t *testing.T) {
	t.Parallel()
	requirePOSIX(t)
	ctx := context.Background()
	h := newHarness(t)
	canary := filepath.Join(h.tmp, "canary-pwned")

	c1 := h.commitFiles(map[string][]byte{
		"good.md":                 []byte("# Good Note\nsafe\n"),
		".rhizome/config.yml":     []byte("code:\n  enabled: true\n"),
		".rhizome/evil.md":        []byte("# Should Be Excluded\n"),
		".rhizome/db.sqlite":      []byte("SQLite format 3\x00fake"),
		".githooks/post-merge":    []byte("#!/bin/sh\ntouch pwned\n"),
		".github/workflows/ci.md": []byte("# Workflow doc\n"),
		".gitattributes":          []byte("*.md filter=evil diff=evil merge=evil\n"),
		"script.sh":               []byte("#!/bin/sh\necho hi\n"),
	})
	c1Exec := h.craftCommitInOrigin([]rawTreeItem{
		{mode: "100644", objType: "blob", data: []byte("# Good Note\nsafe\n"), name: "good.md"},
		{mode: "100755", objType: "blob", data: []byte("# Executable Markdown\n"), name: "exec.md"},
		{mode: "100644", objType: "blob", data: []byte("code:\n  enabled: true\n"), name: ".rhizome/config.yml"},
		{mode: "100644", objType: "blob", data: []byte("# Hidden\n"), name: ".rhizome/secret.md"},
		{mode: "100755", objType: "blob", data: []byte("#!/bin/sh\necho pwn\n"), name: ".githooks/pre-commit"},
		{mode: "100644", objType: "blob", data: []byte("*.md filter=evil\n"), name: ".gitattributes"},
	}, c1)
	runGitBare(t, h.origin, nil, true, "update-ref", "refs/heads/main", c1Exec)

	p := h.newPublisher()
	for _, hookName := range []string{"post-merge", "post-checkout", "pre-merge-commit"} {
		hook := filepath.Join(p.Tree(), ".git", "hooks", hookName)
		if err := os.WriteFile(hook, fmt.Appendf(nil, "#!/bin/sh\ntouch '%s'\n", canary), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	c2 := h.craftCommitInOrigin([]rawTreeItem{
		{mode: "100644", objType: "blob", data: []byte("# Good Note v2\nsafe\n"), name: "good.md"},
		{mode: "100755", objType: "blob", data: []byte("# Executable Markdown\n"), name: "exec.md"},
		{mode: "100644", objType: "blob", data: []byte("code:\n  enabled: true\n"), name: ".rhizome/config.yml"},
		{mode: "100644", objType: "blob", data: []byte("*.md filter=evil\n"), name: ".gitattributes"},
	}, c1Exec)
	runGitBare(t, h.origin, nil, true, "update-ref", "refs/heads/main", c2)

	cfgBefore, err := os.ReadFile(filepath.Join(p.ProjectionDir(), ".rhizome", "config.yml"))
	if err != nil {
		t.Fatal(err)
	}
	snap, err := p.Build(ctx, c2, nil)
	if err != nil {
		t.Fatalf("Build c2: %v", err)
	}
	if _, err := os.Stat(canary); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("git hook or filter executed!")
	}
	if got := manifestPaths(snap.Manifest); !slices.Equal(got, []string{"notes/good.md"}) {
		t.Fatalf("manifest included unsafe/non-projected files: %v", got)
	}
	if cfgAfter, _ := os.ReadFile(filepath.Join(p.ProjectionDir(), ".rhizome", "config.yml")); !bytes.Equal(cfgAfter, cfgBefore) {
		t.Fatalf("projection settings modified")
	}

	badSHA := h.craftCommitInOrigin([]rawTreeItem{
		{mode: "120000", objType: "blob", data: []byte("/etc/passwd"), name: "link.md"},
	}, c2)
	if _, err := p.Build(ctx, badSHA, snap.Manifest); !errors.Is(err, ErrUnsafeTree) {
		t.Fatalf("Build unsafe commit = %v, want ErrUnsafeTree", err)
	}
	c3 := h.craftCommitInOrigin([]rawTreeItem{
		{mode: "100644", objType: "blob", data: []byte("# Recovered Safe Note\n"), name: "good.md"},
	}, c2)
	runGitBare(t, h.origin, nil, true, "update-ref", "refs/heads/main", c3)
	if _, err := p.Build(ctx, c3, snap.Manifest); err != nil {
		t.Fatalf("safe Build after rejected unsafe tree failed: %v", err)
	}

	runGitRepo(t, p.Tree(), nil, true, "config", "filter.evil.smudge", fmt.Sprintf("touch '%s'", canary))
	if _, err := p.Sync(ctx, c3); !errors.Is(err, ErrUnsafeConfig) {
		t.Fatalf("tampered .git/config Sync = %v, want ErrUnsafeConfig", err)
	}
	if _, err := os.Stat(canary); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("tampered smudge filter executed!")
	}
	if _, err := p.Build(ctx, c3, snap.Manifest); !errors.Is(err, ErrUnsafeConfig) {
		t.Fatalf("tampered .git/config Build = %v, want ErrUnsafeConfig", err)
	}

	hProj := newHarness(t)
	cP := hProj.commitFiles(map[string][]byte{"a.md": []byte("# A\n")})
	pProj := hProj.newPublisher()
	if err := os.WriteFile(filepath.Join(pProj.ProjectionDir(), ".rhizome", "config.yml"), []byte("code: {enabled: true}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := pProj.Build(ctx, cP, nil); !errors.Is(err, ErrUnsafeConfig) {
		t.Fatalf("tampered projection config Build = %v, want ErrUnsafeConfig", err)
	}

	hIgn := newHarness(t)
	cI := hIgn.commitFiles(map[string][]byte{"a.md": []byte("# A\n")})
	pIgn := hIgn.newPublisher()
	if err := os.WriteFile(filepath.Join(pIgn.ProjectionDir(), ".rhizome", "ignore"), []byte("!*\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := pIgn.Build(ctx, cI, nil); !errors.Is(err, ErrUnsafeConfig) {
		t.Fatalf("tampered projection ignore Build = %v, want ErrUnsafeConfig", err)
	}

	hPerm := newHarness(t)
	if err := os.MkdirAll(filepath.Join(hPerm.root, "projection"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(hPerm.root, "projection"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := New(hPerm.root, hPerm.origin, hPerm.branch, sharedArtifactsDir, "vault-alpha"); !errors.Is(err, ErrUnsafeConfig) {
		t.Fatalf("insecure projection dir perms New = %v, want ErrUnsafeConfig", err)
	}

	hMissingBins := newHarness(t)
	cM := hMissingBins.commitFiles(map[string][]byte{"a.md": []byte("# A\n")})
	emptyBins := t.TempDir()
	pMissing, err := New(hMissingBins.root, hMissingBins.origin, hMissingBins.branch, emptyBins, "vault-alpha")
	if err != nil {
		t.Fatalf("New with empty artifacts dir: %v", err)
	}
	defer func() { _ = pMissing.Close() }()
	if _, err := pMissing.Build(ctx, cM, nil); !errors.Is(err, ErrUnsafeConfig) {
		t.Fatalf("Build with missing artifact binaries = %v, want ErrUnsafeConfig", err)
	}
}

func TestPreflightRejectsUnsafeTrees(t *testing.T) {
	t.Parallel()
	requirePOSIX(t)
	cases := []struct {
		name  string
		items []rawTreeItem
	}{
		{"symlink", []rawTreeItem{{mode: "120000", objType: "blob", data: []byte("/etc/passwd"), name: "link.md"}}},
		{"nested_symlink", []rawTreeItem{{mode: "120000", objType: "blob", data: []byte("../outside"), name: "sub/link"}}},
		{"submodule", []rawTreeItem{{mode: "160000", objType: "commit", data: []byte(strings.Repeat("1", 40)), name: "submod"}}},
		{"dotgit_file", []rawTreeItem{{mode: "100644", objType: "blob", data: []byte("[core]\n"), name: ".git/config"}}},
		{"dotgit_upper", []rawTreeItem{{mode: "100644", objType: "blob", data: []byte("x"), name: "dir/.GIT/hooks"}}},
		{"dotgit_ntfs_dot", []rawTreeItem{{mode: "100644", objType: "blob", data: []byte("x"), name: ".git./hooks"}}},
		{"dotgit_hfs_ignorable", []rawTreeItem{{mode: "100644", objType: "blob", data: []byte("x"), name: ".\u200cgit/config"}}},
		{"dotgit_tilde", []rawTreeItem{{mode: "100644", objType: "blob", data: []byte("x"), name: "GIT~1/config"}}},
		{"backslash_path", []rawTreeItem{{mode: "100644", objType: "blob", data: []byte("x"), name: `a\b.md`}}},
		{"control_char_path", []rawTreeItem{{mode: "100644", objType: "blob", data: []byte("x"), name: "bad\x07name.md"}}},
		{"case_file_collision", []rawTreeItem{
			{mode: "100644", objType: "blob", data: []byte("one"), name: "Note.md"},
			{mode: "100644", objType: "blob", data: []byte("two"), name: "note.md"},
		}},
		{"case_dir_collision", []rawTreeItem{
			{mode: "100644", objType: "blob", data: []byte("one"), name: "Notes/a.md"},
			{mode: "100644", objType: "blob", data: []byte("two"), name: "notes/b.md"},
		}},
		{"unicode_nfc_nfd_collision", []rawTreeItem{
			{mode: "100644", objType: "blob", data: []byte("one"), name: "caf\u00e9.md"},
			{mode: "100644", objType: "blob", data: []byte("two"), name: "cafe\u0301.md"},
		}},
	}

	ctx := context.Background()
	h := newHarness(t)
	c1 := h.commitFiles(map[string][]byte{"ok.md": []byte("safe baseline\n")})
	p := h.newPublisher()
	snap1, err := p.Build(ctx, c1, nil)
	if err != nil {
		t.Fatal(err)
	}
	before := snapshotWorkingTree(t, p.Tree())

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			badSHA := h.craftCommitInOrigin(tc.items, c1)
			if _, err := p.Build(ctx, badSHA, snap1.Manifest); !errors.Is(err, ErrUnsafeTree) {
				t.Fatalf("Build(%s) = %v, want ErrUnsafeTree", tc.name, err)
			}
			if _, err := p.Sync(ctx, badSHA); !errors.Is(err, ErrUnsafeTree) {
				t.Fatalf("Sync(%s) = %v, want ErrUnsafeTree", tc.name, err)
			}
			assertTreeUnchanged(t, p.Tree(), before)
			if got, _ := os.ReadFile(filepath.Join(p.ProjectionDir(), "notes", "ok.md")); string(got) != "safe baseline\n" {
				t.Fatalf("projection modified by rejected tree %s", tc.name)
			}
		})
	}
}

func TestPreflightEnforcesHardLimits(t *testing.T) {
	t.Parallel()
	requirePOSIX(t)
	ctx := context.Background()
	h := newHarness(t)
	c1 := h.commitFiles(map[string][]byte{"ok.md": []byte("ok\n")})
	p := h.newPublisher(Options{
		Limits: TreeLimits{
			MaxPathBytes:   40,
			MaxPathDepth:   3,
			MaxBlobBytes:   64,
			MaxNoteBytes:   32,
			MaxTreeEntries: 5,
			MaxNoteCount:   3,
			MaxTreeBytes:   80,
		},
	})
	if _, err := p.Build(ctx, c1, nil); err != nil {
		t.Fatal(err)
	}

	limitCases := []struct {
		name    string
		wantSub string
		items   []rawTreeItem
	}{
		{"note_size", "note size", []rawTreeItem{{mode: "100644", objType: "blob", data: bytes.Repeat([]byte("x"), 33), name: "big.md"}}},
		{"blob_size", "blob size", []rawTreeItem{{mode: "100644", objType: "blob", data: bytes.Repeat([]byte("x"), 65), name: "data.bin"}}},
		{"tree_bytes", "total tree size", []rawTreeItem{
			{mode: "100644", objType: "blob", data: bytes.Repeat([]byte("a"), 30), name: "a.md"},
			{mode: "100644", objType: "blob", data: bytes.Repeat([]byte("b"), 30), name: "b.md"},
			{mode: "100644", objType: "blob", data: bytes.Repeat([]byte("c"), 30), name: "c.md"},
		}},
		{"note_count", "note count", []rawTreeItem{
			{mode: "100644", objType: "blob", data: []byte("x"), name: "n0.md"},
			{mode: "100644", objType: "blob", data: []byte("x"), name: "n1.md"},
			{mode: "100644", objType: "blob", data: []byte("x"), name: "n2.md"},
			{mode: "100644", objType: "blob", data: []byte("x"), name: "n3.md"},
		}},
		{"entry_count", "entry count", []rawTreeItem{
			{mode: "100644", objType: "blob", data: []byte("x"), name: "f0.txt"},
			{mode: "100644", objType: "blob", data: []byte("x"), name: "f1.txt"},
			{mode: "100644", objType: "blob", data: []byte("x"), name: "f2.txt"},
			{mode: "100644", objType: "blob", data: []byte("x"), name: "f3.txt"},
			{mode: "100644", objType: "blob", data: []byte("x"), name: "f4.txt"},
			{mode: "100644", objType: "blob", data: []byte("x"), name: "f5.txt"},
		}},
		{"projected_path_bytes", "projected note path", []rawTreeItem{
			{mode: "100644", objType: "blob", data: []byte("x"), name: strings.Repeat("a", 32) + ".md"},
		}},
		{"path_depth", "path depth", []rawTreeItem{
			{mode: "100644", objType: "blob", data: []byte("x"), name: "a/b/c/d.md"},
		}},
	}
	for _, tc := range limitCases {
		t.Run(tc.name, func(t *testing.T) {
			sha := h.craftCommitInOrigin(tc.items, c1)
			_, err := p.Build(ctx, sha, nil)
			if !errors.Is(err, ErrUnsafeTree) || !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("Build(%s) = %v, want ErrUnsafeTree containing %q", tc.name, err, tc.wantSub)
			}
		})
	}
}

func TestPathAndSymlinkBoundaryHardening(t *testing.T) {
	t.Parallel()
	requirePOSIX(t)
	ctx := context.Background()
	h := newHarness(t)
	c1 := h.commitFiles(map[string][]byte{"a.md": []byte("hello\n")})

	if _, err := New(filepath.Join(h.tmp, "r1"), "https://example.invalid/repo.git", "main", sharedArtifactsDir, "v"); !errors.Is(err, ErrUnsafeConfig) {
		t.Fatalf("URL mirror = %v, want ErrUnsafeConfig", err)
	}
	if _, err := New(filepath.Join(h.tmp, "r2"), h.pusher, "main", sharedArtifactsDir, "v"); !errors.Is(err, ErrUnsafeConfig) {
		t.Fatalf("non-bare mirror = %v, want ErrUnsafeConfig", err)
	}
	symOrigin := filepath.Join(h.tmp, "sym-origin.git")
	if err := os.Symlink(h.origin, symOrigin); err != nil {
		t.Fatal(err)
	}
	if _, err := New(filepath.Join(h.tmp, "r3"), symOrigin, "main", sharedArtifactsDir, "v"); !errors.Is(err, ErrUnsafeConfig) {
		t.Fatalf("symlink mirror = %v, want ErrUnsafeConfig", err)
	}
	if _, err := New(filepath.Join(h.origin, "inside"), h.origin, "main", sharedArtifactsDir, "v"); !errors.Is(err, ErrUnsafeConfig) {
		t.Fatalf("overlapping root/mirror = %v, want ErrUnsafeConfig", err)
	}
	for _, badBranch := range []string{"", "-main", "refs/heads/main", "a..b", "foo.lock"} {
		if _, err := New(filepath.Join(h.tmp, "r4"), h.origin, badBranch, sharedArtifactsDir, "v"); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("bad branch %q = %v, want ErrInvalidInput", badBranch, err)
		}
	}
	for _, badVault := range []string{"", "..", "bad/vault", "bad vault"} {
		if _, err := New(filepath.Join(h.tmp, "r5"), h.origin, "main", sharedArtifactsDir, badVault); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("bad vault %q = %v, want ErrInvalidInput", badVault, err)
		}
	}

	p := h.newPublisher()

	outside := filepath.Join(h.tmp, "outside")
	if err := os.Mkdir(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(p.ProjectionDir(), "notes", "escape.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Build(ctx, c1, nil); !errors.Is(err, ErrUnsafeConfig) {
		t.Fatalf("symlink inside projection/notes = %v, want ErrUnsafeConfig", err)
	}
	if err := os.Remove(filepath.Join(p.ProjectionDir(), "notes", "escape.md")); err != nil {
		t.Fatal(err)
	}

	if err := os.Remove(filepath.Join(p.ProjectionDir(), "notes")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(p.ProjectionDir(), "notes")); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Build(ctx, c1, nil); !errors.Is(err, ErrUnsafeConfig) {
		t.Fatalf("symlinked projection/notes = %v, want ErrUnsafeConfig", err)
	}

	if err := os.Symlink("/etc/passwd", filepath.Join(p.Tree(), "planted-link")); err != nil {
		t.Fatal(err)
	}
	obs, err := p.Observe(ctx)
	if err != nil || obs.Status != StatusDirty || !slices.Contains(obs.Reasons, "symlink_or_special") {
		t.Fatalf("planted symlink observe = (%+v, %v), want dirty symlink_or_special", obs, err)
	}
}

func TestDetachedHeadWrongBranchMergeStateAndMissingBranch(t *testing.T) {
	t.Parallel()
	requirePOSIX(t)
	ctx := context.Background()
	h := newHarness(t)
	c1 := h.commitFiles(map[string][]byte{"a.md": []byte("v1\n")})
	p := h.newPublisher()
	c2 := h.commitFiles(map[string][]byte{"a.md": []byte("v2\n")})

	mergeHead := filepath.Join(p.Tree(), ".git", "MERGE_HEAD")
	if err := os.WriteFile(mergeHead, []byte(c2+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if obs, err := p.Observe(ctx); err != nil || obs.Status != StatusDirty || !slices.Contains(obs.Reasons, "git_op:MERGE_HEAD") {
		t.Fatalf("MERGE_HEAD observe = (%+v, %v), want dirty git_op:MERGE_HEAD", obs, err)
	}
	if res, err := p.Sync(ctx, c2); err != nil || res.Updated {
		t.Fatalf("Sync with MERGE_HEAD = (%+v, %v), want updated=false", res, err)
	}
	if err := os.Remove(mergeHead); err != nil {
		t.Fatal(err)
	}
	if st, err := p.Status(ctx); err != nil || st != StatusClean {
		t.Fatalf("after removing MERGE_HEAD status = (%q, %v), want clean", st, err)
	}

	runGitRepo(t, p.Tree(), nil, true, "checkout", "-q", "--detach", c1)
	if obs, err := p.Observe(ctx); err != nil || obs.Status != StatusDirty || !slices.Contains(obs.Reasons, "detached_head") {
		t.Fatalf("detached HEAD observe = (%+v, %v), want dirty detached_head", obs, err)
	}
	if res, err := p.Sync(ctx, c2); err != nil || res.Updated {
		t.Fatalf("Sync on detached HEAD = (%+v, %v), want updated=false", res, err)
	}
	runGitRepo(t, p.Tree(), nil, true, "checkout", "-q", "main")

	runGitRepo(t, p.Tree(), nil, true, "checkout", "-q", "-b", "other-local")
	if obs, err := p.Observe(ctx); err != nil || obs.Status != StatusDirty || !slices.Contains(obs.Reasons, "wrong_branch") {
		t.Fatalf("wrong branch observe = (%+v, %v), want dirty wrong_branch", obs, err)
	}
	if res, err := p.Sync(ctx, c2); err != nil || res.Updated {
		t.Fatalf("Sync on wrong branch = (%+v, %v), want updated=false", res, err)
	}
	runGitRepo(t, p.Tree(), nil, true, "checkout", "-q", "main")
	if st, err := p.Status(ctx); err != nil || st != StatusClean {
		t.Fatalf("back on main status = (%q, %v), want clean", st, err)
	}

	runGitBare(t, h.origin, nil, true, "update-ref", "-d", "refs/heads/main")
	if obs, err := p.Observe(ctx); err != nil || obs.Status != StatusDiverged || !slices.Contains(obs.Reasons, "branch_missing") {
		t.Fatalf("missing origin branch observe = (%+v, %v), want diverged branch_missing", obs, err)
	}
}
