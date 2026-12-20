// Package testcli resolves the rzm-cli binary for cloudproto tests.
package testcli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// EnvVar overrides the test CLI path when explicitly set by the caller.
const EnvVar = "RZM_CLOUDPROTO_CLI"

// FallbackEnvVar is honored when EnvVar is unset (for example, CI jobs that
// build a single rzm binary once and export RZM_TEST_BINARY).
const FallbackEnvVar = "RZM_TEST_BINARY"

var (
	once   sync.Once
	path   string
	errRes error
	tmpDir string
)

// Main runs m and cleans up any temporary CLI binary built during the test run.
func Main(m *testing.M) {
	code := m.Run()
	Cleanup()
	os.Exit(code)
}

// Cleanup removes any temporary directory created by Resolve.
func Cleanup() {
	if tmpDir != "" {
		_ = os.RemoveAll(tmpDir)
		tmpDir = ""
	}
}

// Resolve returns an absolute path to an executable rzm-cli binary for tests.
// If RZM_CLOUDPROTO_CLI is set, that executable is validated and returned.
// Otherwise, if RZM_TEST_BINARY is set, that executable is validated and returned.
// Otherwise, Resolve builds a fresh rzm-cli from the current repository source
// once per test binary so stale binaries under bin/ are never reused silently.
func Resolve(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fixture CLI requires Unix permissions")
	}
	once.Do(func() {
		envName, envVal := selectEnvOverride(os.Getenv(EnvVar), os.Getenv(FallbackEnvVar))
		path, tmpDir, errRes = resolveWithEnvName(envName, envVal, FindRepoRoot, buildFromSource)
	})
	if errRes != nil {
		t.Fatalf("resolve rzm-cli: %v", errRes)
	}
	return path
}

func selectEnvOverride(primary, fallback string) (string, string) {
	if v := strings.TrimSpace(primary); v != "" {
		return EnvVar, v
	}
	if v := strings.TrimSpace(fallback); v != "" {
		return FallbackEnvVar, v
	}
	return EnvVar, ""
}

func resolve(envVal string, findRoot func() (string, error), build func(repoRoot, outPath string) error) (string, string, error) {
	return resolveWithEnvName(EnvVar, envVal, findRoot, build)
}

func resolveWithEnvName(envName, envVal string, findRoot func() (string, error), build func(repoRoot, outPath string) error) (string, string, error) {
	if envPath := strings.TrimSpace(envVal); envPath != "" {
		abs, err := filepath.Abs(envPath)
		if err != nil {
			return "", "", fmt.Errorf("%s invalid: %w", envName, err)
		}
		if err := validateExecFile(abs); err != nil {
			return "", "", fmt.Errorf("%s invalid: %w", envName, err)
		}
		return abs, "", nil
	}

	repoRoot, err := findRoot()
	if err != nil {
		return "", "", err
	}
	dir, err := os.MkdirTemp("", "cloudproto-test-cli-*")
	if err != nil {
		return "", "", err
	}
	built := filepath.Join(dir, "rzm-cli")
	if err := build(repoRoot, built); err != nil {
		_ = os.RemoveAll(dir)
		return "", "", err
	}
	if err := validateExecFile(built); err != nil {
		_ = os.RemoveAll(dir)
		return "", "", fmt.Errorf("built rzm-cli invalid: %w", err)
	}
	return built, dir, nil
}

func buildFromSource(repoRoot, outPath string) error {
	cmd := exec.Command("go", "build", "-mod=vendor", "-tags", "fts5", "-ldflags=-w", "-o", outPath, ".")
	cmd.Dir = repoRoot
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("build rzm-cli: %w\n%s", err, string(out))
	}
	return nil
}

func validateExecFile(p string) error {
	if p == "" || !filepath.IsAbs(p) {
		return errors.New("path must be absolute")
	}
	info, err := os.Stat(p)
	if err != nil {
		return err
	}
	if info.IsDir() || info.Mode().Perm()&0o111 == 0 {
		return errors.New("must be an executable file")
	}
	return nil
}

// FindRepoRoot walks up from the current working directory until it finds go.mod.
func FindRepoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("go.mod not found")
		}
		dir = parent
	}
}
