//go:build linux

package confidential

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

const ramfsMagic int64 = 0x858458f6

func VerifyScratch(tmpDir string) error {
	if tmpDir == "" || !filepath.IsAbs(tmpDir) {
		return fmt.Errorf("%w: TMPDIR must be an absolute path", ErrScratchNotMemoryBacked)
	}
	resolved, err := filepath.EvalSymlinks(tmpDir)
	if err != nil {
		return fmt.Errorf("%w: resolve TMPDIR: %w", ErrScratchNotMemoryBacked, err)
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("%w: TMPDIR must be an existing directory", ErrScratchNotMemoryBacked)
	}

	var st unix.Statfs_t
	if err := unix.Statfs(resolved, &st); err != nil {
		return fmt.Errorf("%w: statfs failed: %w", ErrScratchNotMemoryBacked, err)
	}
	fsType := int64(st.Type)
	if fsType != int64(unix.TMPFS_MAGIC) && fsType != ramfsMagic {
		return fmt.Errorf("%w: filesystem type 0x%x is not tmpfs or ramfs", ErrScratchNotMemoryBacked, uint64(st.Type))
	}
	if st.Flags&unix.ST_RDONLY != 0 {
		return fmt.Errorf("%w: filesystem is mounted read-only", ErrScratchUnwritable)
	}
	if st.Bavail == 0 {
		return fmt.Errorf("%w: no available space on tmpfs", ErrScratchUnwritable)
	}

	probe, err := os.CreateTemp(resolved, ".rzm-scratch-*")
	if err != nil {
		return fmt.Errorf("%w: cannot write to scratch directory: %w", ErrScratchUnwritable, err)
	}
	probePath := probe.Name()
	_ = probe.Close()
	if err := os.Remove(probePath); err != nil {
		return fmt.Errorf("%w: cannot clean up scratch probe: %w", ErrScratchUnwritable, err)
	}

	if err := verifyNoSwap(); err != nil {
		return err
	}
	return nil
}

func verifyNoSwap() error {
	swapsRaw, swapsErr := os.ReadFile("/proc/swaps")
	if swapsErr == nil {
		hasSwap, err := parseProcSwapsHasActive(string(swapsRaw))
		if err == nil && !hasSwap {
			return nil
		}
	}

	// Containerized Linux hosts can expose host swap in /proc/swaps while
	// disabling swap for the container via cgroup v2 memory.swap.max=0.
	cgroupRaw, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return fmt.Errorf("%w: host swap active or unreadable and cgroup unavailable", ErrSwapEnabled)
	}
	relPath, err := parseProcSelfCgroupV2Path(string(cgroupRaw))
	if err != nil {
		return err
	}
	trimmed := strings.TrimPrefix(relPath, "/")
	base := "/sys/fs/cgroup"
	if trimmed != "" {
		base = filepath.Join(base, trimmed)
	}
	swapMax, err := os.ReadFile(filepath.Join(base, "memory.swap.max"))
	if err != nil {
		return fmt.Errorf("%w: cgroup memory.swap.max unreadable", ErrSwapEnabled)
	}
	swapCurrent, err := os.ReadFile(filepath.Join(base, "memory.swap.current"))
	if err != nil {
		return fmt.Errorf("%w: cgroup memory.swap.current unreadable", ErrSwapEnabled)
	}
	if !isZeroSwapLimit(string(swapMax), string(swapCurrent)) {
		return fmt.Errorf("%w: cgroup permits swap", ErrSwapEnabled)
	}
	return nil
}

func peakRSSKiB() int64 {
	var usage unix.Rusage
	if unix.Getrusage(unix.RUSAGE_SELF, &usage) != nil {
		return 0
	}
	return int64(usage.Maxrss)
}
