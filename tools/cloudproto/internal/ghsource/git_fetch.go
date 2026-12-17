package ghsource

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func (c *Client) Fetch(ctx context.Context, mirror, revision string) error {
	_, err := c.FetchMirror(ctx, mirror, revision)
	return err
}

func (c *Client) FetchMirror(ctx context.Context, mirror, expectedRevision string) (FetchResult, error) {
	if ctx == nil {
		return FetchResult{}, fmt.Errorf("%w: nil context", ErrUnavailable)
	}
	if mirror == "" || strings.ContainsRune(mirror, '\x00') {
		return FetchResult{}, fmt.Errorf("%w: mirror path must be non-empty", ErrBinding)
	}
	if expectedRevision != "" {
		if err := ValidateSHA(expectedRevision); err != nil {
			return FetchResult{}, fmt.Errorf("%w: %v", ErrBinding, err)
		}
	}

	c.mu.Lock()
	c.fetchCalls++
	c.mu.Unlock()

	mirrorPath, err := c.prepareBareMirror(ctx, mirror)
	if err != nil {
		return FetchResult{}, err
	}
	if _, err := c.verifyInstallation(ctx, "fetch"); err != nil {
		return FetchResult{}, err
	}
	instToken, err := c.acquireInstallationToken(ctx, "fetch")
	if err != nil {
		return FetchResult{}, err
	}

	res, err := c.fetchMirrorWithToken(ctx, mirrorPath, expectedRevision, instToken)
	if err != nil {
		c.InvalidateInstallationToken()
		return FetchResult{}, err
	}
	return res, nil
}

func (c *Client) fetchMirrorWithToken(
	ctx context.Context,
	mirrorPath string,
	expectedRevision string,
	instToken string,
) (FetchResult, error) {
	repoData, err := c.fetchAndVerifyRepo(ctx, instToken, "fetch", false)
	if err != nil {
		return FetchResult{}, err
	}
	fullName, ok := asString(repoData["full_name"])
	if !ok {
		return FetchResult{}, fmt.Errorf("%w: repository full_name missing or non-string", ErrBinding)
	}
	if err := validateFullName(fullName); err != nil {
		return FetchResult{}, err
	}
	tipSHA, err := c.fetchAndVerifyBranch(ctx, instToken, "fetch")
	if err != nil {
		return FetchResult{}, err
	}

	fetchURL, hostMarker := c.buildPinnedGitURL(fullName)
	if err := c.runAuthenticatedGitFetch(ctx, mirrorPath, fetchURL, hostMarker, instToken); err != nil {
		return FetchResult{}, err
	}

	ref := BindingRef(c.binding)
	fetchedSHA, err := c.gitRevParseCommit(ctx, mirrorPath, ref)
	if err != nil {
		return FetchResult{}, err
	}
	if fetchedSHA != tipSHA {
		// Re-verify once against GitHub in case a push landed during fetch.
		latestTip, err := c.fetchAndVerifyBranch(ctx, instToken, "fetch")
		if err != nil {
			return FetchResult{}, err
		}
		if fetchedSHA != latestTip {
			return FetchResult{}, fmt.Errorf("%w: fetched mirror tip does not match authoritative github branch tip", ErrBinding)
		}
	}

	resolvedRev := fetchedSHA
	if expectedRevision != "" {
		if err := c.verifyCommitInMirrorLineage(ctx, mirrorPath, expectedRevision, fetchedSHA); err != nil {
			return FetchResult{}, err
		}
		resolvedRev = expectedRevision
	}

	if err := assertMirrorHasNoSecret(mirrorPath, instToken); err != nil {
		return FetchResult{}, err
	}
	return FetchResult{
		Revision:  resolvedRev,
		Tip:       fetchedSHA,
		MirrorDir: mirrorPath,
		Ref:       ref,
	}, nil
}

func (c *Client) buildPinnedGitURL(fullName string) (string, string) {
	scheme := c.gitURL.Scheme
	host := c.gitURL.Host
	basePath := strings.TrimRight(c.gitURL.Path, "/")
	fetchURL := fmt.Sprintf("%s://x-access-token@%s%s/%s.git", scheme, host, basePath, fullName)
	hostMarker := fmt.Sprintf("%s://x-access-token@%s", scheme, host)
	return fetchURL, hostMarker
}

func (c *Client) hardenedGitEnv(homeDir, askpassScript string) []string {
	allowedProtocol := "https"
	if c.allowLoopbackHTTP {
		allowedProtocol = "http:https"
	}
	pathVal := os.Getenv("PATH")
	if pathVal == "" {
		pathVal = "/usr/bin:/bin"
	}
	env := []string{
		"PATH=" + pathVal,
		"HOME=" + homeDir,
		"XDG_CONFIG_HOME=" + homeDir,
		"LC_ALL=C",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_SSH_COMMAND=" + gitSSHFalseCommand(),
		"GIT_ALLOW_PROTOCOL=" + allowedProtocol,
	}
	if askpassScript != "" {
		env = append(env, "GIT_ASKPASS="+askpassScript)
	}
	return env
}

func hardenedGitConfigArgs() []string {
	return []string{
		"-c", "core.hooksPath=" + os.DevNull,
		"-c", "core.symlinks=false",
		"-c", "core.fsmonitor=false",
		"-c", "credential.helper=",
		"-c", "submodule.recurse=false",
		"-c", "fetch.recurseSubmodules=false",
		"-c", "filter.lfs.process=",
		"-c", "filter.lfs.smudge=",
		"-c", "filter.lfs.clean=",
		"-c", "gc.auto=0",
		"-c", "maintenance.auto=false",
		"-c", "transfer.fsckObjects=true",
		"-c", "fetch.fsckObjects=true",
		"-c", "receive.fsckObjects=true",
		"-c", "http.followRedirects=false",
		"-c", "protocol.ext.allow=never",
		"-c", "protocol.file.allow=never",
		"-c", "protocol.ssh.allow=never",
		"-c", "uploadpack.allowFilter=false",
	}
}

func (c *Client) prepareBareMirror(ctx context.Context, mirror string) (string, error) {
	absMirror, err := filepath.Abs(mirror)
	if err != nil {
		return "", fmt.Errorf("%w: resolve mirror path failed: %v", ErrUnavailable, err)
	}
	info, err := os.Lstat(absMirror)
	if err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("%w: mirror_dir must not be a symlink", ErrBinding)
		}
		if !info.IsDir() {
			return "", fmt.Errorf("%w: mirror_dir exists and is not a directory", ErrBinding)
		}
		if err := ensurePrivateDir(absMirror); err != nil {
			return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		headInfo, err := os.Lstat(filepath.Join(absMirror, "HEAD"))
		if err != nil || !headInfo.Mode().IsRegular() {
			return "", fmt.Errorf("%w: existing mirror_dir is not a bare git repository", ErrBinding)
		}
		out, err := c.runLocalGit(ctx, absMirror, "rev-parse", "--is-bare-repository")
		if err != nil {
			return "", err
		}
		if strings.TrimSpace(out) != "true" {
			return "", fmt.Errorf("%w: mirror_dir must be a bare git repository", ErrBinding)
		}
		return resolveMirrorPath(absMirror)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("%w: stat mirror_dir failed: %v", ErrUnavailable, err)
	}

	if err := os.MkdirAll(filepath.Dir(absMirror), 0o700); err != nil {
		return "", fmt.Errorf("%w: create mirror parent failed: %v", ErrUnavailable, err)
	}
	if err := os.Mkdir(absMirror, 0o700); err != nil {
		return "", fmt.Errorf("%w: create mirror_dir failed: %v", ErrUnavailable, err)
	}
	if err := ensurePrivateDir(absMirror); err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}

	homeDir, err := os.MkdirTemp("", "rzm-git-home-")
	if err != nil {
		return "", fmt.Errorf("%w: create git home failed: %v", ErrUnavailable, err)
	}
	defer os.RemoveAll(homeDir)
	_ = ensurePrivateDir(homeDir)

	args := append(hardenedGitConfigArgs(), "init", "--bare", "--quiet", "--", absMirror)
	if _, stderr, err := c.execGit(ctx, c.hardenedGitEnv(homeDir, ""), args...); err != nil {
		return "", fmt.Errorf("%w: git init --bare failed: %s", ErrUnavailable, strings.TrimSpace(stderr))
	}
	return resolveMirrorPath(absMirror)
}

func (c *Client) runAuthenticatedGitFetch(
	ctx context.Context,
	mirrorPath string,
	fetchURL string,
	hostMarker string,
	instToken string,
) error {
	homeDir, err := os.MkdirTemp("", "rzm-git-home-")
	if err != nil {
		return fmt.Errorf("%w: create git home failed: %v", ErrUnavailable, err)
	}
	defer os.RemoveAll(homeDir)
	_ = ensurePrivateDir(homeDir)

	askpass, err := startAskPass(instToken, hostMarker, 4)
	if err != nil {
		return err
	}
	defer askpass.Close()

	ref := BindingRef(c.binding)
	refspec := "+" + ref + ":" + ref
	args := []string{"--git-dir", mirrorPath}
	args = append(args, hardenedGitConfigArgs()...)
	args = append(args, "fetch", "--no-tags", "--quiet", fetchURL, refspec)

	_, stderr, err := c.execGit(ctx, c.hardenedGitEnv(homeDir, askpass.ScriptPath()), args...)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("%w: git fetch into bare mirror timed out", ErrUnavailable)
		}
		cleaned := redactSecret(strings.TrimSpace(stderr), instToken)
		return fmt.Errorf("%w: git fetch into bare mirror failed: %s", ErrUnavailable, cleaned)
	}
	return nil
}

func (c *Client) runLocalGit(ctx context.Context, mirrorPath string, gitArgs ...string) (string, error) {
	homeDir, err := os.MkdirTemp("", "rzm-git-home-")
	if err != nil {
		return "", fmt.Errorf("%w: create git home failed: %v", ErrUnavailable, err)
	}
	defer os.RemoveAll(homeDir)
	_ = ensurePrivateDir(homeDir)

	args := []string{"--git-dir", mirrorPath}
	args = append(args, hardenedGitConfigArgs()...)
	args = append(args, gitArgs...)

	stdout, stderr, err := c.execGit(ctx, c.hardenedGitEnv(homeDir, ""), args...)
	if err != nil {
		return "", fmt.Errorf("%w: git command failed: %s", ErrUnavailable, strings.TrimSpace(stderr))
	}
	return stdout, nil
}

func (c *Client) execGit(ctx context.Context, env []string, args ...string) (string, string, error) {
	cmdCtx, cancel := withBoundedTimeout(ctx, c.fetchTimeout)
	defer cancel()

	cmd := exec.CommandContext(cmdCtx, c.gitBin, args...)
	cmd.Env = env
	cmd.WaitDelay = 2 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil && cmdCtx.Err() != nil {
		return stdout.String(), stderr.String(), cmdCtx.Err()
	}
	return stdout.String(), stderr.String(), err
}

func (c *Client) gitRevParseCommit(ctx context.Context, mirrorPath, ref string) (string, error) {
	out, err := c.runLocalGit(ctx, mirrorPath, "rev-parse", "--verify", ref+"^{commit}")
	if err != nil {
		return "", err
	}
	sha := strings.TrimSpace(out)
	if err := ValidateSHA(sha); err != nil {
		return "", fmt.Errorf("%w: %v", ErrBinding, err)
	}
	return sha, nil
}

func (c *Client) verifyCommitInMirrorLineage(ctx context.Context, mirrorPath, expectedRevision, fetchedTip string) error {
	objType, err := c.runLocalGit(ctx, mirrorPath, "cat-file", "-t", expectedRevision)
	if err != nil {
		return fmt.Errorf("%w: expected revision is not a commit object in mirror", ErrBinding)
	}
	if strings.TrimSpace(objType) != "commit" {
		return fmt.Errorf("%w: expected revision is not a commit object in mirror", ErrBinding)
	}
	if _, err := c.runLocalGit(ctx, mirrorPath, "merge-base", "--is-ancestor", expectedRevision, fetchedTip); err != nil {
		return fmt.Errorf("%w: expected revision is not an ancestor of fetched tip", ErrBinding)
	}
	return nil
}

func assertMirrorHasNoSecret(mirrorPath, secret string) error {
	cfgPath := filepath.Join(mirrorPath, "config")
	raw, err := os.ReadFile(cfgPath)
	if err == nil && secret != "" && bytes.Contains(raw, []byte(secret)) {
		return fmt.Errorf("%w: credential leakage detected in mirror config", ErrUnavailable)
	}
	if err := ensurePrivateDir(mirrorPath); err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return nil
}

func resolveMirrorPath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", fmt.Errorf("%w: resolve mirror path failed: %v", ErrUnavailable, err)
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved, nil
	}
	return abs, nil
}
