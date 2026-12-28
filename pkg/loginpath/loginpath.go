// Package loginpath finds commands the way the person's login shell would.
// A process started by the desktop app or launchd has a bare PATH, and
// version-manager shims fail without their environment.
package loginpath

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var login pathCache

type pathCache struct {
	mu      sync.Mutex
	started time.Time
	value   atomic.Pointer[string]
}

// Path returns the login PATH plus well-known install directories for shells
// that set PATH only in an interactive rc file. Windows uses the process PATH.
func Path() string {
	if runtime.GOOS == "windows" {
		return os.Getenv("PATH")
	}
	return login.path()
}

// Refresh rereads the login PATH, keeping the last good value on failure.
func Refresh() {
	if runtime.GOOS != "windows" {
		login.refresh(time.Now())
	}
}

func (c *pathCache) path() string {
	// A running refresh must not spend another command's timeout.
	if value := c.value.Load(); value != nil {
		return *value
	}
	return c.refresh(time.Time{})
}

func (c *pathCache) refresh(requested time.Time) string {
	c.mu.Lock()
	defer c.mu.Unlock()

	// Share a probe only if it started after the requested change.
	previous := c.value.Load()
	if previous != nil && !c.started.Before(requested) {
		return *previous
	}
	c.started = time.Now()
	path := shellPath()
	if path == "" {
		if previous != nil {
			return *previous
		}
		path = os.Getenv("PATH")
	}
	value := withFallbacks(path)
	c.value.Store(&value)
	return value
}

func shellPath() string {
	shell := os.Getenv("SHELL")
	if shell == "" {
		shell = "/bin/sh"
		if _, err := os.Stat("/bin/zsh"); err == nil && runtime.GOOS == "darwin" {
			shell = "/bin/zsh"
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// A profile may print to stdout; the marker finds PATH after it.
	const marker = "__RZM_LOGIN_PATH__"
	cmd := exec.CommandContext(ctx, shell, "-lc", `printf '`+marker+`%s' "$PATH"`)
	// A profile may leave a background child holding stdout; stop waiting
	// for it once the shell is gone and keep what the shell printed.
	cmd.WaitDelay = 500 * time.Millisecond
	out, err := cmd.Output()
	if errors.Is(err, exec.ErrWaitDelay) {
		err = nil
	}
	i := strings.LastIndex(string(out), marker)
	if err != nil || i < 0 {
		return ""
	}
	return strings.TrimSpace(string(out[i+len(marker):]))
}

func withFallbacks(path string) string {
	dirs := filepath.SplitList(path)
	var fallbacks []string
	if runtime.GOOS == "darwin" {
		fallbacks = append(fallbacks, "/opt/homebrew/bin", "/usr/local/bin")
	}
	if home, err := os.UserHomeDir(); err == nil {
		fallbacks = append(fallbacks, filepath.Join(home, ".local", "bin"))
	}
	for _, dir := range fallbacks {
		// Listed even before they exist, so a CLI installed into a new
		// ~/.local/bin is found without restarting the runtime.
		if !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	return strings.Join(dirs, string(os.PathListSeparator))
}

// Look finds a command on Path. Names with a path separator are left for exec
// to resolve against the command's Dir.
func Look(name string) (string, error) {
	return look(name, false)
}

// LookAbsolute skips relative login PATH entries when looking for a tool
// that must not be supplied by the current repository.
func LookAbsolute(name string) (string, error) {
	return look(name, true)
}

func look(name string, absoluteOnly bool) (string, error) {
	if strings.ContainsRune(name, '/') || strings.ContainsRune(name, filepath.Separator) {
		if absoluteOnly && !filepath.IsAbs(name) {
			return "", fmt.Errorf("command %q is relative", name)
		}
		return name, nil
	}
	if runtime.GOOS == "windows" {
		// Path is the process PATH there, and LookPath adds PATHEXT.
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
		return "", fmt.Errorf("command %q is not on PATH", name)
	}
	for _, dir := range filepath.SplitList(Path()) {
		if absoluteOnly && !filepath.IsAbs(dir) {
			continue
		}
		candidate := filepath.Join(dir, name)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("command %q is not on the login shell's PATH", name)
}

// Extend appends missing absolute login directories to the child PATH.
// Keep explicit entries first and never add a directory relative to the vault.
func Extend(path string) string {
	dirs := filepath.SplitList(path)
	for _, dir := range filepath.SplitList(Path()) {
		if filepath.IsAbs(dir) && !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	return strings.Join(dirs, string(os.PathListSeparator))
}

// WithPath returns env with PATH replaced by path.
func WithPath(env []string, path string) []string {
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		if !strings.HasPrefix(kv, "PATH=") {
			out = append(out, kv)
		}
	}
	return append(out, "PATH="+path)
}
