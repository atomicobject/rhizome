package publisher

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/testcli"
)

var (
	sharedArtifactsDir string
	harnessSem         = make(chan struct{}, 4)
	harnessHeld        sync.Map
)

func acquireHarnessSlot(t *testing.T) {
	t.Helper()
	if _, loaded := harnessHeld.LoadOrStore(t, struct{}{}); loaded {
		return
	}
	harnessSem <- struct{}{}
	t.Cleanup(func() {
		harnessHeld.Delete(t)
		<-harnessSem
	})
}

func TestMain(m *testing.M) {
	if runtime.GOOS == "windows" {
		os.Exit(m.Run())
	}
	repoRoot, err := testcli.FindRepoRoot()
	if err != nil {
		fmt.Fprintf(os.Stderr, "locate repo root: %v\n", err)
		os.Exit(1)
	}
	dir, err := os.MkdirTemp("", "publisher-artifacts-*")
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
				"-o", filepath.Join(dir, exeName(bin)),
				"./tools/cloudproto/cmd/"+bin)
			cmd.Dir = repoRoot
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

func gitTestEnv(home string) []string {
	return []string{
		"PATH=/usr/bin:/usr/local/bin:/opt/homebrew/bin:/bin",
		"HOME=" + home,
		"LANG=C",
		"LC_ALL=C",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_AUTHOR_NAME=Test Author",
		"GIT_AUTHOR_EMAIL=test@example.invalid",
		"GIT_COMMITTER_NAME=Test Committer",
		"GIT_COMMITTER_EMAIL=test@example.invalid",
	}
}

func runGitRepo(t *testing.T, repo string, input []byte, check bool, args ...string) ([]byte, int) {
	t.Helper()
	return runGit(t, "git", []string{"-C", repo}, filepath.Dir(repo), input, check, args)
}

func runGitBare(t *testing.T, bare string, input []byte, check bool, args ...string) ([]byte, int) {
	t.Helper()
	return runGit(t, "git bare", []string{"--git-dir=" + bare}, filepath.Dir(bare), input, check, args)
}

func runGit(t *testing.T, label string, target []string, home string, input []byte, check bool, args []string) ([]byte, int) {
	t.Helper()
	cmd := exec.Command("git", append(target, args...)...)
	cmd.Env = gitTestEnv(home)
	if input != nil {
		cmd.Stdin = bytes.NewReader(input)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			code = exitErr.ExitCode()
		} else {
			t.Fatalf("%s %v: %v", label, args, err)
		}
	}
	if check && code != 0 {
		t.Fatalf("%s %v failed (exit %d): %s", label, args, code, stderr.String())
	}
	return stdout.Bytes(), code
}

type localOriginHarness struct {
	t      *testing.T
	tmp    string
	branch string
	origin string
	pusher string
	root   string
}

func newHarness(t *testing.T) *localOriginHarness {
	t.Helper()
	acquireHarnessSlot(t)
	tmp := t.TempDir()
	h := &localOriginHarness{
		t:      t,
		tmp:    tmp,
		branch: "main",
		origin: filepath.Join(tmp, "origin.git"),
		pusher: filepath.Join(tmp, "pusher"),
		root:   filepath.Join(tmp, "pub-root"),
	}
	cmd := exec.Command("git", "init", "--bare", "-q", "-b", h.branch, h.origin)
	cmd.Env = gitTestEnv(tmp)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init --bare: %v\n%s", err, out)
	}
	cmd = exec.Command("git", "init", "-q", "-b", h.branch, h.pusher)
	cmd.Env = gitTestEnv(tmp)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init pusher: %v\n%s", err, out)
	}
	runGitRepo(t, h.pusher, nil, true, "remote", "add", "origin", h.origin)
	runGitRepo(t, h.pusher, nil, true, "config", "core.autocrlf", "false")
	return h
}

func (h *localOriginHarness) newPublisher(opts ...Options) *Publisher {
	h.t.Helper()
	var opt Options
	if len(opts) > 0 {
		opt = opts[0]
	}
	p, err := NewWithOptions(h.root, h.origin, h.branch, sharedArtifactsDir, "vault-alpha", opt)
	if err != nil {
		h.t.Fatalf("NewWithOptions: %v", err)
	}
	h.t.Cleanup(func() { _ = p.Close() })
	return p
}

type commitOpts struct {
	forceAdd bool
}

func (h *localOriginHarness) commitFiles(files map[string][]byte, opts ...commitOpts) string {
	h.t.Helper()
	var opt commitOpts
	if len(opts) > 0 {
		opt = opts[0]
	}
	for rel, content := range files {
		target := filepath.Join(h.pusher, filepath.FromSlash(rel))
		if content == nil {
			_ = os.Remove(target)
			runGitRepo(h.t, h.pusher, nil, true, "rm", "-q", "--ignore-unmatch", "--", rel)
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			h.t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(target, content, 0o600); err != nil {
			h.t.Fatalf("write %s: %v", rel, err)
		}
		if opt.forceAdd {
			runGitRepo(h.t, h.pusher, nil, true, "add", "-f", "--", rel)
		} else {
			runGitRepo(h.t, h.pusher, nil, true, "add", "--", rel)
		}
	}
	runGitRepo(h.t, h.pusher, nil, true, "commit", "-q", "-m", "update")
	out, _ := runGitRepo(h.t, h.pusher, nil, true, "rev-parse", "HEAD")
	sha := strings.TrimSpace(string(out))
	runGitRepo(h.t, h.pusher, nil, true, "push", "-q", "origin", h.branch)
	return sha
}

func (h *localOriginHarness) rewriteBranch(files map[string][]byte) string {
	h.t.Helper()
	tok, err := randomHex(4)
	if err != nil {
		h.t.Fatal(err)
	}
	runGitRepo(h.t, h.pusher, nil, true, "checkout", "--orphan", "rewrite-"+tok)
	runGitRepo(h.t, h.pusher, nil, true, "rm", "-rf", "-q", "--ignore-unmatch", ".")
	entries, err := os.ReadDir(h.pusher)
	if err != nil {
		h.t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.Name() == ".git" {
			continue
		}
		_ = os.RemoveAll(filepath.Join(h.pusher, entry.Name()))
	}
	for rel, content := range files {
		target := filepath.Join(h.pusher, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			h.t.Fatal(err)
		}
		if err := os.WriteFile(target, content, 0o600); err != nil {
			h.t.Fatal(err)
		}
		runGitRepo(h.t, h.pusher, nil, true, "add", "--", rel)
	}
	runGitRepo(h.t, h.pusher, nil, true, "commit", "-q", "--allow-empty", "-m", "rewrite")
	runGitRepo(h.t, h.pusher, nil, true, "branch", "-M", h.branch)
	out, _ := runGitRepo(h.t, h.pusher, nil, true, "rev-parse", "HEAD")
	sha := strings.TrimSpace(string(out))
	runGitRepo(h.t, h.pusher, nil, true, "push", "-q", "--force", "origin", h.branch)
	return sha
}

type rawTreeItem struct {
	mode    string
	objType string
	data    []byte
	name    string
}

func (h *localOriginHarness) craftCommitInOrigin(items []rawTreeItem, parent string) string {
	h.t.Helper()
	treeOID := h.buildTree(items)
	args := []string{"commit-tree", treeOID}
	if parent != "" {
		args = append(args, "-p", parent)
	}
	out, _ := runGitBare(h.t, h.origin, []byte("crafted commit\n"), true, args...)
	return strings.TrimSpace(string(out))
}

func (h *localOriginHarness) buildTree(items []rawTreeItem) string {
	h.t.Helper()
	var buf bytes.Buffer
	subdirs := make(map[string][]rawTreeItem)
	for _, it := range items {
		if head, rest, ok := strings.Cut(it.name, "/"); ok {
			subdirs[head] = append(subdirs[head], rawTreeItem{
				mode: it.mode, objType: it.objType, data: it.data, name: rest,
			})
			continue
		}
		var oid string
		if it.objType == "commit" {
			oid = string(it.data)
		} else {
			out, _ := runGitBare(h.t, h.origin, it.data, true, "hash-object", "-w", "--stdin")
			oid = strings.TrimSpace(string(out))
		}
		fmt.Fprintf(&buf, "%s %s %s\t%s\x00", it.mode, it.objType, oid, it.name)
	}
	for dirName, subItems := range subdirs {
		subOID := h.buildTree(subItems)
		fmt.Fprintf(&buf, "040000 tree %s\t%s\x00", subOID, dirName)
	}
	out, _ := runGitBare(h.t, h.origin, buf.Bytes(), true, "mktree", "-z")
	return strings.TrimSpace(string(out))
}

type workingTreeSnapshot struct {
	files map[string][]byte
	head  string
	stage []byte
	flags []byte
}

func snapshotWorkingTree(t *testing.T, tree string) workingTreeSnapshot {
	t.Helper()
	files := make(map[string][]byte)
	var walk func(cur, prefix string)
	walk = func(cur, prefix string) {
		entries, err := os.ReadDir(cur)
		if err != nil {
			t.Fatalf("readdir %s: %v", cur, err)
		}
		for _, entry := range entries {
			name := entry.Name()
			if prefix == "" && name == ".git" {
				continue
			}
			rel := name
			if prefix != "" {
				rel = prefix + "/" + name
			}
			full := filepath.Join(cur, name)
			info, err := os.Lstat(full)
			if err != nil {
				t.Fatalf("lstat %s: %v", full, err)
			}
			if info.Mode()&os.ModeSymlink != 0 {
				target, err := os.Readlink(full)
				if err != nil {
					t.Fatalf("readlink %s: %v", full, err)
				}
				files[rel] = append([]byte("SYMLINK:"), []byte(target)...)
			} else if info.IsDir() {
				walk(full, rel)
			} else {
				data, err := os.ReadFile(full)
				if err != nil {
					t.Fatalf("read %s: %v", full, err)
				}
				files[rel] = data
			}
		}
	}
	walk(tree, "")

	headOut, code := runGitRepo(t, tree, nil, false, "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	head := ""
	if code == 0 {
		head = strings.TrimSpace(string(headOut))
	}
	stage, _ := runGitRepo(t, tree, nil, true, "ls-files", "--stage", "-z")
	flags, _ := runGitRepo(t, tree, nil, true, "ls-files", "-v", "-z")
	return workingTreeSnapshot{files: files, head: head, stage: stage, flags: flags}
}

func assertTreeUnchanged(t *testing.T, tree string, before workingTreeSnapshot) {
	t.Helper()
	after := snapshotWorkingTree(t, tree)
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("working tree mutated!\nbefore head=%q files=%v\nafter  head=%q files=%v",
			before.head, mapKeys(before.files), after.head, mapKeys(after.files))
	}
}

func mapKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
