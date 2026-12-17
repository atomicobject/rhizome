package publisher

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

const (
	gitTimeout       = 60 * time.Second
	blobBatchMaxOIDs = 512
	blobBatchMaxSize = 16 << 20
)

type gitRunOpts struct {
	repoDir    string
	gitDir     string
	readOnly   bool
	alternates string
	input      []byte
	check      bool
}

type gitResult struct {
	stdout   []byte
	stderr   []byte
	exitCode int
}

func resolveGitBin(explicit string, forbiddenRoots []string) (string, error) {
	var cand string
	if explicit != "" {
		if strings.ContainsRune(explicit, 0) || strings.HasPrefix(explicit, "-") {
			return "", fmt.Errorf("%w: invalid git binary path", ErrUnsafeConfig)
		}
		if !filepath.IsAbs(explicit) {
			return "", fmt.Errorf("%w: git binary path must be absolute", ErrUnsafeConfig)
		}
		cand = explicit
	} else {
		found, ok := lookupTrustedBin("git", trustedGitSearchDirs())
		if !ok {
			return "", fmt.Errorf("%w: trusted git binary not found in standard system paths", ErrUnsafeConfig)
		}
		cand = found
	}
	resolved, err := filepath.EvalSymlinks(cand)
	if err != nil {
		return "", fmt.Errorf("%w: resolve git binary: %v", ErrUnsafeConfig, err)
	}
	if err := checkExecutableRegular(resolved); err != nil {
		return "", err
	}
	for _, root := range forbiddenRoots {
		if pathsOverlap(resolved, root) {
			return "", fmt.Errorf("%w: git binary must not reside inside managed paths", ErrUnsafeConfig)
		}
	}
	return resolved, nil
}

func (p *Publisher) hardenedConfigArgs() []string {
	return []string{
		"-c", "core.hooksPath=" + p.emptyHooks,
		"-c", "core.symlinks=false",
		"-c", "core.fsmonitor=false",
		"-c", "core.untrackedCache=false",
		"-c", "core.autocrlf=false",
		"-c", "core.quotePath=false",
		"-c", "core.attributesFile=" + os.DevNull,
		"-c", "core.excludesFile=" + os.DevNull,
		"-c", "core.sshCommand=" + p.falseBin,
		"-c", "core.askPass=" + p.falseBin,
		"-c", "core.editor=" + p.falseBin,
		"-c", "core.pager=cat",
		"-c", "credential.helper=",
		"-c", "protocol.allow=never",
		"-c", "protocol.file.allow=always",
		"-c", "submodule.recurse=false",
		"-c", "fetch.recurseSubmodules=false",
		"-c", "transfer.fsckObjects=true",
		"-c", "fetch.fsckObjects=true",
		"-c", "receive.fsckObjects=true",
		"-c", "gc.auto=0",
		"-c", "maintenance.auto=false",
		"-c", "diff.external=",
		"-c", "filter.lfs.process=",
		"-c", "filter.lfs.clean=",
		"-c", "filter.lfs.smudge=",
		"-c", "filter.lfs.required=false",
	}
}

func (p *Publisher) gitEnv(readOnly bool, alternates string) []string {
	env := []string{
		"PATH=/usr/bin:/bin",
		"HOME=" + p.envHome,
		"XDG_CONFIG_HOME=" + p.envXDG,
		"TMPDIR=" + p.envTmp,
		"LANG=C",
		"LC_ALL=C",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_CONFIG_SYSTEM=" + os.DevNull,
		"GIT_ATTR_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_ASKPASS=" + p.falseBin,
		"GIT_SSH_COMMAND=" + p.falseBin,
		"GIT_EDITOR=" + p.falseBin,
		"GIT_PAGER=cat",
		"GIT_ALLOW_PROTOCOL=file",
	}
	if readOnly {
		env = append(env, "GIT_OPTIONAL_LOCKS=0")
	}
	if alternates != "" {
		altStr := alternates
		if strings.ContainsAny(altStr, `:"`) {
			escaped := strings.ReplaceAll(altStr, `\`, `\\`)
			escaped = strings.ReplaceAll(escaped, `"`, `\"`)
			altStr = `"` + escaped + `"`
		}
		env = append(env, "GIT_ALTERNATE_OBJECT_DIRECTORIES="+altStr)
	}
	return env
}

func (p *Publisher) ensureEmptyHooksDir() error {
	info, err := os.Lstat(p.emptyHooks)
	if err != nil {
		return fmt.Errorf("%w: empty hooks directory unavailable: %v", ErrUnsafeConfig, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("%w: empty hooks directory compromised", ErrUnsafeConfig)
	}
	entries, err := os.ReadDir(p.emptyHooks)
	if err != nil {
		return fmt.Errorf("%w: read empty hooks directory: %v", ErrUnsafeConfig, err)
	}
	if len(entries) != 0 {
		return fmt.Errorf("%w: empty hooks directory is not empty", ErrUnsafeConfig)
	}
	return nil
}

func (p *Publisher) runGit(ctx context.Context, opts gitRunOpts, args ...string) (gitResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := p.ensureEmptyHooksDir(); err != nil {
		return gitResult{}, err
	}
	runCtx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()

	cmdArgs := make([]string, 0, len(args)+60)
	cmdArgs = append(cmdArgs, p.hardenedConfigArgs()...)
	if opts.repoDir != "" {
		cmdArgs = append(cmdArgs, "-C", opts.repoDir)
	}
	if opts.gitDir != "" {
		cmdArgs = append(cmdArgs, "--git-dir="+opts.gitDir)
	}
	cmdArgs = append(cmdArgs, args...)

	cmd := exec.CommandContext(runCtx, p.gitBin, cmdArgs...)
	cmd.Env = p.gitEnv(opts.readOnly, opts.alternates)
	if opts.input != nil {
		cmd.Stdin = bytes.NewReader(opts.input)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	res := gitResult{stdout: stdout.Bytes(), stderr: stderr.Bytes()}
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			res.exitCode = exitErr.ExitCode()
		} else {
			return res, fmt.Errorf("publisher: git %s: %w", strings.Join(args, " "), err)
		}
	}
	if opts.check && res.exitCode != 0 {
		msg := strings.TrimSpace(string(res.stderr))
		return res, fmt.Errorf("publisher: git %s failed (exit %d): %s", strings.Join(args, " "), res.exitCode, msg)
	}
	return res, nil
}

func (p *Publisher) verifyOriginBare(ctx context.Context) error {
	res, err := p.runGit(ctx, gitRunOpts{gitDir: p.mirror, readOnly: true}, "rev-parse", "--is-bare-repository")
	if err != nil {
		return fmt.Errorf("%w: verify bare mirror: %v", ErrUnsafeConfig, err)
	}
	if res.exitCode != 0 || string(bytes.TrimSpace(res.stdout)) != "true" {
		return fmt.Errorf("%w: mirror must be a local bare Git repository", ErrUnsafeConfig)
	}
	return nil
}

func (p *Publisher) auditTreeConfig(ctx context.Context, treeDir string, force bool) error {
	gitSubdir := filepath.Join(treeDir, ".git")
	info, err := os.Lstat(gitSubdir)
	if err != nil {
		return fmt.Errorf("%w: working tree missing .git directory", ErrUnsafeConfig)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("%w: working tree .git must be a real directory", ErrUnsafeConfig)
	}
	cfgFile := filepath.Join(gitSubdir, "config")
	cfgSHA, _, err := sha256FileNoFollow(cfgFile, 0)
	if err != nil {
		if errors.Is(err, ErrUnsafeConfig) {
			return err
		}
		return fmt.Errorf("%w: inspect working tree .git/config: %v", ErrUnsafeConfig, err)
	}
	if !force {
		p.cacheMu.Lock()
		cached := p.auditedConfigSHA[treeDir]
		p.cacheMu.Unlock()
		if cached == cfgSHA {
			return nil
		}
	}
	res, err := p.runGit(ctx, gitRunOpts{repoDir: treeDir, readOnly: true, check: true},
		"config", "--local", "--no-includes", "--list", "-z")
	if err != nil {
		return err
	}
	if err := validateLocalGitConfig(res.stdout, p.mirror, p.emptyHooks); err != nil {
		return err
	}
	p.cacheMu.Lock()
	p.auditedConfigSHA[treeDir] = cfgSHA
	p.cacheMu.Unlock()
	return nil
}

func escapeGitConfigValue(value string) string {
	s := strings.ReplaceAll(value, `\`, `\\`)
	return strings.ReplaceAll(s, `"`, `\"`)
}

func (p *Publisher) configureHardenedRepo(treeDir string) error {
	cfgPath := filepath.Join(treeDir, ".git", "config")
	existing, err := readFileNoFollow(cfgPath, 0)
	if err != nil {
		return err
	}
	hooksEsc := escapeGitConfigValue(p.emptyHooks)
	originEsc := escapeGitConfigValue(p.mirror)
	branchEsc := escapeGitConfigValue(p.branch)
	block := fmt.Sprintf("\n"+
		"[core]\n"+
		"\thooksPath = \"%s\"\n"+
		"\tsymlinks = false\n"+
		"\tfsmonitor = false\n"+
		"\tuntrackedCache = false\n"+
		"\tautocrlf = false\n"+
		"\tquotePath = false\n"+
		"\tattributesFile = %s\n"+
		"\texcludesFile = %s\n"+
		"[credential]\n"+
		"\thelper =\n"+
		"[protocol]\n"+
		"\tallow = never\n"+
		"[protocol \"file\"]\n"+
		"\tallow = always\n"+
		"[submodule]\n"+
		"\trecurse = false\n"+
		"[fetch]\n"+
		"\trecurseSubmodules = false\n"+
		"\tfsckObjects = true\n"+
		"[transfer]\n"+
		"\tfsckObjects = true\n"+
		"[gc]\n"+
		"\tauto = 0\n"+
		"[maintenance]\n"+
		"\tauto = false\n"+
		"[remote \"origin\"]\n"+
		"\turl = \"%s\"\n"+
		"\tfetch = +refs/heads/%s:refs/remotes/origin/%s\n",
		hooksEsc, os.DevNull, os.DevNull, originEsc, branchEsc, branchEsc)
	return atomicWriteBytes(cfgPath, append(existing, []byte(block)...), 0o600)
}
