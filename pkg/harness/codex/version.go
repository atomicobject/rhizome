package codex

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/harness/internal/command"
)

var versionPattern = regexp.MustCompile(`\b(\d+)\.(\d+)\.(\d+)\b`)

func (d *Driver) checkedVersion(ctx context.Context, path string) (string, error) {
	return d.versions.Check(ctx, func() (string, error) {
		result, err := d.runner.Run(ctx, command.Spec{Path: path, Args: []string{"--version"}})
		return codexVersionResult(ctx, result, err)
	})
}

// ForgetVersion makes the next status check probe the CLI again after an upgrade.
func (d *Driver) ForgetVersion() {
	d.versions.Forget()
}

func codexVersionResult(ctx context.Context, result command.Result, err error) (string, error) {
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", harness.Phase(harness.ErrTimeout, ctx.Err())
		}
		if isNotFound(err) {
			return "", harness.Phase(harness.ErrNotInstalled, err)
		}
		return "", harness.Phase(harness.ErrSpawn, err)
	}
	if result.ExitCode != 0 {
		return "", harness.Phase(harness.ErrCommandFailed, fmt.Errorf("exit %d: %s", result.ExitCode, strings.TrimSpace(result.Stderr)))
	}
	match := versionPattern.FindStringSubmatch(result.Stdout)
	if match == nil {
		return "", harness.Phase(harness.ErrDecode, fmt.Errorf("invalid codex version %q", strings.TrimSpace(result.Stdout)))
	}
	version := strings.Join(match[1:], ".")
	return version, checkMinimumVersion(version)
}

func checkMinimumVersion(version string) error {
	parts := strings.Split(version, ".")
	if len(parts) != 3 {
		return harness.Phase(harness.ErrDecode, fmt.Errorf("invalid codex version %q", version))
	}
	major, _ := strconv.Atoi(parts[0])
	minor, _ := strconv.Atoi(parts[1])
	if major == 0 && minor < 150 {
		return harness.Phase(harness.ErrInitialize, fmt.Errorf("codex %s is older than minimum 0.150.0", version))
	}
	return nil
}

// The default-mode feature flag is verified on this version and newer
// versions can retain it without raising the session's minimum version.
func supportsDefaultUserInput(version string) bool {
	parts := strings.Split(version, ".")
	if len(parts) != 3 {
		return false
	}
	major, _ := strconv.Atoi(parts[0])
	minor, _ := strconv.Atoi(parts[1])
	return major > 0 || minor >= 172
}
