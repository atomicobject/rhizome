//go:build !windows

package loginpath

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestLookFindsLocalBinUnderBarePath(t *testing.T) {
	home := t.TempDir()
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "fake-agent-cli"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	shell := filepath.Join(home, "shell")
	if err := os.WriteFile(shell, []byte("#!/bin/sh\nprintf '__RZM_LOGIN_PATH__%s' \"$PATH\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", shell)
	t.Setenv("PATH", "/usr/bin:/bin:/usr/sbin:/sbin")
	Refresh()
	got, err := Look("fake-agent-cli")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(bin, "fake-agent-cli"); got != want {
		t.Fatalf("Look = %q, want %q", got, want)
	}
}

func TestShellPathReturnsWhenAProfileLeavesOutputOpen(t *testing.T) {
	shell := filepath.Join(t.TempDir(), "profile-shell")
	script := "#!/bin/sh\nsleep 30 &\nprintf '__RZM_LOGIN_PATH__/from/login'\n"
	if err := os.WriteFile(shell, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", shell)
	start := time.Now()
	got := shellPath()
	if elapsed := time.Since(start); elapsed > 3*time.Second {
		t.Fatalf("shellPath waited %s for a background child's output", elapsed)
	}
	if got != "/from/login" {
		t.Fatalf("shellPath = %q, want %q", got, "/from/login")
	}
}

func TestConcurrentLoginPathRetriesFailureAndCachesSuccess(t *testing.T) {
	home := t.TempDir()
	shell := filepath.Join(home, "shell")
	if err := os.WriteFile(shell, []byte(`#!/bin/sh
echo probe >> "$HOME/probes"
test -n "$REPLY_PATH" || exit 1
printf '__RZM_LOGIN_PATH__%s' "$REPLY_PATH"
`), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("SHELL", shell)
	t.Setenv("PATH", "/process")
	t.Setenv("REPLY_PATH", "")

	var cache pathCache
	read := func(want string, probes int) {
		t.Helper()
		var wg sync.WaitGroup
		for range 16 {
			wg.Go(func() {
				if got := cache.path(); got != withFallbacks(want) {
					t.Errorf("PATH = %q, want %q first", got, want)
				}
			})
		}
		wg.Wait()
		log, err := os.ReadFile(filepath.Join(home, "probes"))
		if err != nil || string(log) != strings.Repeat("probe\n", probes) {
			t.Fatalf("shell log = %q, %v, want %d probes", log, err, probes)
		}
	}
	read("/process", 1)
	t.Setenv("REPLY_PATH", "/login")
	read("/process", 1)
	cache.refresh(time.Now())
	read("/login", 2)
	t.Setenv("REPLY_PATH", "/changed")
	read("/login", 2)
	requested := time.Now()
	var refreshes sync.WaitGroup
	for range 16 {
		refreshes.Go(func() { cache.refresh(requested) })
	}
	refreshes.Wait()
	read("/changed", 3)
	t.Setenv("REPLY_PATH", "")
	cache.refresh(time.Now())
	read("/changed", 4)
}
