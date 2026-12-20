//go:build unix

package ghsource

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestAskPassPromptAllowlistAndBounds(t *testing.T) {
	t.Parallel()
	marker := "https://x-access-token@github.com"
	for _, allowed := range []string{
		"Password for 'https://x-access-token@github.com': ",
		"Password for 'https://x-access-token@github.com/acme/vault.git': ",
	} {
		if !promptAllowed(allowed, marker) {
			t.Errorf("expected allowed prompt %q", allowed)
		}
	}
	for _, denied := range []string{
		"Username for 'https://x-access-token@github.com': ",
		"Password for 'https://x-access-token@github.com.evil.invalid': ",
		"Password for 'https://x-access-token@github.com:8443': ",
		"Password for 'https://x-access-token@github.com@evil.invalid': ",
		"Password for 'https://x-access-token@github.com/ok@evil.invalid': ",
		"Password for 'http://x-access-token@github.com': ",
		"",
	} {
		if promptAllowed(denied, marker) {
			t.Errorf("expected denied prompt %q", denied)
		}
	}

	secret := "rzm-inst-secret-token-value"
	srv, err := startAskPass(secret, marker, 2)
	if err != nil {
		t.Fatalf("startAskPass: %v", err)
	}
	scriptPath := srv.ScriptPath()
	tmpDir := filepath.Dir(scriptPath)

	info, err := os.Stat(tmpDir)
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("expected 0700 askpass dir, got %v (err=%v)", info.Mode().Perm(), err)
	}
	scriptBytes, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatalf("read script: %v", err)
	}
	if strings.Contains(string(scriptBytes), secret) {
		t.Fatal("askpass script on disk leaked secret")
	}

	runPrompt := func(prompt string) string {
		out, err := exec.Command(scriptPath, prompt).Output()
		if err != nil {
			t.Fatalf("exec askpass(%q): %v", prompt, err)
		}
		return string(out)
	}

	if got := runPrompt("Password for 'https://x-access-token@github.com.evil.invalid': "); got != "" {
		t.Fatalf("expected empty output for mismatched host, got %q", got)
	}
	if got := runPrompt("Password for 'https://x-access-token@github.com': "); got != secret+"\n" {
		t.Fatalf("first allowed read mismatch: %q", got)
	}
	if got := runPrompt("Password for 'https://x-access-token@github.com/acme/vault.git': "); got != secret+"\n" {
		t.Fatalf("second allowed read mismatch: %q", got)
	}
	if got := runPrompt("Password for 'https://x-access-token@github.com': "); got != "" {
		t.Fatalf("expected empty output after maxReads exceeded, got %q", got)
	}

	srv.Close()
	if _, err := os.Stat(tmpDir); !os.IsNotExist(err) {
		t.Fatalf("expected askpass temp dir removed on Close, stat err=%v", err)
	}

	unused, err := startAskPass(secret, marker, 2)
	if err != nil {
		t.Fatalf("startAskPass unused: %v", err)
	}
	unusedDir := filepath.Dir(unused.ScriptPath())
	unused.Close()
	if _, err := os.Stat(unusedDir); !os.IsNotExist(err) {
		t.Fatalf("expected unused askpass temp dir removed on Close, stat err=%v", err)
	}
}
