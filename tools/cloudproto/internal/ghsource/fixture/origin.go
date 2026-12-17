package fixture

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ghsource"
)

func CreateBareOrigin(originDir, branch string, files map[string][]byte, message string) (string, string, error) {
	if branch == "" {
		branch = "main"
	}
	if err := ghsource.ValidateBranch(branch); err != nil {
		return "", "", err
	}
	if message == "" {
		message = "initial commit"
	}
	gitBin := resolveGitBin("")
	if err := os.MkdirAll(originDir, 0o700); err != nil {
		return "", "", fmt.Errorf("create bare origin dir: %w", err)
	}
	_ = os.Chmod(originDir, 0o700)

	tmpDir, err := os.MkdirTemp("", "rzm-origin-build-")
	if err != nil {
		return "", "", err
	}
	defer os.RemoveAll(tmpDir)

	homeDir := filepath.Join(tmpDir, "home")
	workDir := filepath.Join(tmpDir, "work")
	if err := os.MkdirAll(homeDir, 0o700); err != nil {
		return "", "", err
	}
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		return "", "", err
	}
	env := cleanGitEnv(homeDir)

	if _, err := runOriginGit(gitBin, env, "init", "--bare", "--quiet", originDir); err != nil {
		return "", "", err
	}
	if _, err := runOriginGit(gitBin, env, "init", "--quiet", workDir); err != nil {
		return "", "", err
	}
	if _, err := runOriginGit(gitBin, env, "-C", workDir, "checkout", "-q", "-b", branch); err != nil {
		return "", "", err
	}

	if files == nil {
		files = map[string][]byte{"README.md": []byte("# Synthetic Vault\n")}
	}
	if err := writeWorkTreeFiles(workDir, files); err != nil {
		return "", "", err
	}
	if _, err := runOriginGit(gitBin, env, "-C", workDir, "add", "-A"); err != nil {
		return "", "", err
	}
	if _, err := runOriginGit(gitBin, env, "-C", workDir, "commit", "-q", "-m", message); err != nil {
		return "", "", err
	}
	shaOut, err := runOriginGit(gitBin, env, "-C", workDir, "rev-parse", "HEAD")
	if err != nil {
		return "", "", err
	}
	sha := strings.TrimSpace(shaOut)
	ref := "refs/heads/" + branch
	if _, err := runOriginGit(gitBin, env, "-C", workDir, "push", "-q", originDir, "HEAD:"+ref); err != nil {
		return "", "", err
	}
	if _, err := runOriginGit(gitBin, env, "--git-dir", originDir, "symbolic-ref", "HEAD", ref); err != nil {
		return "", "", err
	}

	resolved, err := resolveOriginDir(originDir)
	if err != nil {
		return "", "", err
	}
	return resolved, sha, nil
}

func CommitToOrigin(
	originDir string,
	branch string,
	files map[string][]byte,
	deleteFiles []string,
	message string,
	force bool,
	orphan bool,
) (string, error) {
	if branch == "" {
		branch = "main"
	}
	if err := ghsource.ValidateBranch(branch); err != nil {
		return "", err
	}
	if message == "" {
		message = "update"
	}
	bareDir, err := resolveOriginDir(originDir)
	if err != nil {
		return "", err
	}
	gitBin := resolveGitBin("")

	tmpDir, err := os.MkdirTemp("", "rzm-origin-push-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)

	homeDir := filepath.Join(tmpDir, "home")
	workDir := filepath.Join(tmpDir, "work")
	if err := os.MkdirAll(homeDir, 0o700); err != nil {
		return "", err
	}
	env := cleanGitEnv(homeDir)

	if orphan {
		if err := os.MkdirAll(workDir, 0o700); err != nil {
			return "", err
		}
		if _, err := runOriginGit(gitBin, env, "init", "--quiet", workDir); err != nil {
			return "", err
		}
		if _, err := runOriginGit(gitBin, env, "-C", workDir, "checkout", "-q", "-b", branch); err != nil {
			return "", err
		}
	} else {
		if _, err := runOriginGit(gitBin, env, "clone", "--quiet", "--branch", branch, bareDir, workDir); err != nil {
			return "", err
		}
	}

	for _, rel := range deleteFiles {
		target := filepath.Join(workDir, filepath.FromSlash(rel))
		if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
			return "", err
		}
	}
	if err := writeWorkTreeFiles(workDir, files); err != nil {
		return "", err
	}
	if _, err := runOriginGit(gitBin, env, "-C", workDir, "add", "-A"); err != nil {
		return "", err
	}
	if _, err := runOriginGit(gitBin, env, "-C", workDir, "commit", "-q", "--allow-empty", "-m", message); err != nil {
		return "", err
	}
	shaOut, err := runOriginGit(gitBin, env, "-C", workDir, "rev-parse", "HEAD")
	if err != nil {
		return "", err
	}
	sha := strings.TrimSpace(shaOut)

	pushArgs := []string{"-C", workDir, "push", "-q"}
	if force || orphan {
		pushArgs = append(pushArgs, "--force")
	}
	pushArgs = append(pushArgs, bareDir, "HEAD:refs/heads/"+branch)
	if _, err := runOriginGit(gitBin, env, pushArgs...); err != nil {
		return "", err
	}
	return sha, nil
}

func writeWorkTreeFiles(workDir string, files map[string][]byte) error {
	for rel, content := range files {
		dest := filepath.Join(workDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(dest, content, 0o600); err != nil {
			return err
		}
	}
	return nil
}

func cleanGitEnv(homeDir string) []string {
	pathVal := os.Getenv("PATH")
	if pathVal == "" {
		pathVal = "/usr/bin:/bin"
	}
	return []string{
		"PATH=" + pathVal,
		"HOME=" + homeDir,
		"XDG_CONFIG_HOME=" + homeDir,
		"LC_ALL=C",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=Rhizome Fixture",
		"GIT_AUTHOR_EMAIL=fixture@example.invalid",
		"GIT_COMMITTER_NAME=Rhizome Fixture",
		"GIT_COMMITTER_EMAIL=fixture@example.invalid",
	}
}

func resolveGitBin(configured string) string {
	if configured != "" {
		return configured
	}
	if resolved, err := exec.LookPath("git"); err == nil {
		return resolved
	}
	return "git"
}

func resolveOriginDir(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved, nil
	}
	return abs, nil
}

func runOriginGit(gitBin string, env []string, args ...string) (string, error) {
	cmd := exec.Command(gitBin, args...)
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}
