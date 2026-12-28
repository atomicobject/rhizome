package testcli

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestResolveHonorsExplicitEnvVar(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("executable permission bits require Unix")
	}
	dir := t.TempDir()
	fakeCLI := filepath.Join(dir, "custom-rzm-cli")
	if err := os.WriteFile(fakeCLI, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatalf("write fake cli: %v", err)
	}

	builtCalled := false
	got, createdTmp, err := resolveWithEnvName(EnvVar, "  "+fakeCLI+"  ", func() (string, error) {
		t.Fatal("findRoot should not be called when RZM_CLOUDPROTO_CLI is set")
		return "", nil
	}, func(_, _ string) error {
		builtCalled = true
		return nil
	})
	if err != nil {
		t.Fatalf("resolve failed: %v", err)
	}
	if builtCalled {
		t.Fatal("expected explicit env var to bypass source build")
	}
	if createdTmp != "" {
		t.Fatalf("expected no temp dir for explicit env var, got %q", createdTmp)
	}
	if got != fakeCLI {
		t.Fatalf("got %q, want %q", got, fakeCLI)
	}
}

func TestResolveRejectsInvalidEnvVar(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("executable permission bits require Unix")
	}
	dir := t.TempDir()
	nonExec := filepath.Join(dir, "not-exec")
	if err := os.WriteFile(nonExec, []byte("data"), 0o600); err != nil {
		t.Fatalf("write non-exec: %v", err)
	}

	for _, tc := range []struct {
		name   string
		envVal string
	}{
		{"missing", filepath.Join(dir, "missing")},
		{"directory", dir},
		{"non-executable", nonExec},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, createdTmp, err := resolveWithEnvName(EnvVar, tc.envVal, FindRepoRoot, func(_, _ string) error {
				t.Fatal("build should not run when RZM_CLOUDPROTO_CLI is invalid")
				return nil
			})
			if err == nil || !strings.Contains(err.Error(), EnvVar) {
				t.Fatalf("expected error mentioning %s, got %v", EnvVar, err)
			}
			if createdTmp != "" {
				t.Fatalf("expected no temp dir on error, got %q", createdTmp)
			}
		})
	}
}

func TestResolveBuildsFreshEvenWhenBinExists(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("executable permission bits require Unix")
	}
	fakeRoot := t.TempDir()
	staleBinDir := filepath.Join(fakeRoot, "bin", runtime.GOOS)
	if err := os.MkdirAll(staleBinDir, 0o700); err != nil {
		t.Fatalf("mkdir stale bin dir: %v", err)
	}
	staleBin := filepath.Join(staleBinDir, "rzm-cli")
	if err := os.WriteFile(staleBin, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatalf("write stale bin: %v", err)
	}

	var builtRoot, builtOut string
	got, createdTmp, err := resolveWithEnvName(EnvVar, "", func() (string, error) {
		return fakeRoot, nil
	}, func(repoRoot, outPath string) error {
		builtRoot = repoRoot
		builtOut = outPath
		return os.WriteFile(outPath, []byte("#!/bin/sh\nexit 0\n"), 0o700)
	})
	if err != nil {
		t.Fatalf("resolve failed: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(createdTmp) })

	if builtRoot != fakeRoot {
		t.Fatalf("built from %q, want %q", builtRoot, fakeRoot)
	}
	if got == staleBin {
		t.Fatalf("resolve reused stale %q instead of building fresh binary", staleBin)
	}
	if got != builtOut || createdTmp == "" {
		t.Fatalf("got (%q, %q), want built output %q in temp dir", got, createdTmp, builtOut)
	}
}

func TestResolveCleansTempDirOnBuildError(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("executable permission bits require Unix")
	}
	var seenDir string
	_, createdTmp, err := resolveWithEnvName(EnvVar, "", func() (string, error) {
		return t.TempDir(), nil
	}, func(_, outPath string) error {
		seenDir = filepath.Dir(outPath)
		return errors.New("simulated build failure")
	})
	if err == nil || !strings.Contains(err.Error(), "simulated build failure") {
		t.Fatalf("expected simulated build failure, got %v", err)
	}
	if createdTmp != "" {
		t.Fatalf("expected empty temp dir on build failure, got %q", createdTmp)
	}
	if seenDir != "" {
		if _, statErr := os.Stat(seenDir); !os.IsNotExist(statErr) {
			t.Fatalf("expected failed build temp dir %q to be removed, stat err=%v", seenDir, statErr)
		}
	}
}

func TestSelectEnvOverridePrecedence(t *testing.T) {
	t.Parallel()
	if name, val := selectEnvOverride(" /a ", " /b "); name != EnvVar || val != "/a" {
		t.Fatalf("primary precedence: got (%q, %q), want (%q, %q)", name, val, EnvVar, "/a")
	}
	if name, val := selectEnvOverride("   ", " /b "); name != FallbackEnvVar || val != "/b" {
		t.Fatalf("fallback selection: got (%q, %q), want (%q, %q)", name, val, FallbackEnvVar, "/b")
	}
	if name, val := selectEnvOverride("", ""); name != EnvVar || val != "" {
		t.Fatalf("empty selection: got (%q, %q), want (%q, %q)", name, val, EnvVar, "")
	}
}
