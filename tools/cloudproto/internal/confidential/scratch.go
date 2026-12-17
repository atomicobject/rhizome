package confidential

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const (
	sqliteMmapSizeEnv = "RHIZOME_SQLITE_MMAP_SIZE"
	sqliteTmpDirEnv   = "SQLITE_TMPDIR"
	tmpDirEnv         = "TMPDIR"
)

var (
	ErrScratchNotMemoryBacked = errors.New("confidential: scratch directory is not memory-backed")
	ErrScratchUnwritable      = errors.New("confidential: scratch directory is not writable")
	ErrSwapEnabled            = errors.New("confidential: swap is not disabled")
	ErrUnsupportedPlatform    = errors.New("confidential: scratch verification requires Linux")
)

func ConfigureSQLiteScratchEnv(tmpDir string) error {
	if tmpDir == "" || !filepath.IsAbs(tmpDir) {
		return fmt.Errorf("%w: tmpdir must be absolute", ErrScratchNotMemoryBacked)
	}
	resolved, err := filepath.EvalSymlinks(tmpDir)
	if err != nil {
		return fmt.Errorf("%w: resolve tmpdir: %w", ErrScratchNotMemoryBacked, err)
	}
	if err := os.Setenv(tmpDirEnv, resolved); err != nil {
		return err
	}
	if err := os.Setenv(sqliteTmpDirEnv, resolved); err != nil {
		return err
	}
	return os.Setenv(sqliteMmapSizeEnv, "0")
}

func parseProcSwapsHasActive(content string) (bool, error) {
	lines := strings.Split(strings.TrimSpace(content), "\n")
	if len(lines) == 0 || !strings.HasPrefix(lines[0], "Filename") {
		return true, fmt.Errorf("%w: unexpected /proc/swaps format", ErrSwapEnabled)
	}
	for _, line := range lines[1:] {
		if strings.TrimSpace(line) != "" {
			return true, nil
		}
	}
	return false, nil
}

func parseProcSelfCgroupV2Path(content string) (string, error) {
	for _, rawLine := range strings.Split(content, "\n") {
		line := strings.TrimSpace(rawLine)
		if !strings.HasPrefix(line, "0::") {
			continue
		}
		rel := strings.TrimPrefix(line, "0::")
		if rel == "" || !strings.HasPrefix(rel, "/") {
			return "", fmt.Errorf("%w: invalid cgroup v2 path", ErrSwapEnabled)
		}
		cleaned := path.Clean(rel)
		if !strings.HasPrefix(cleaned, "/") || strings.Contains(cleaned, "..") {
			return "", fmt.Errorf("%w: unsafe cgroup v2 path", ErrSwapEnabled)
		}
		return cleaned, nil
	}
	return "", fmt.Errorf("%w: cgroup v2 entry not found", ErrSwapEnabled)
}

func isZeroSwapLimit(swapMax, swapCurrent string) bool {
	return strings.TrimSpace(swapMax) == "0" && strings.TrimSpace(swapCurrent) == "0"
}
