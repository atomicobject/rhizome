package hostagent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var kernelVersionRe = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)-(\d+)\.(\d+)\.amzn2023`)

func ParseAL2023KernelVersion(release string) ([5]int, bool) {
	m := kernelVersionRe.FindStringSubmatch(strings.TrimSpace(release))
	if m == nil {
		return [5]int{}, false
	}
	var out [5]int
	for i := 0; i < 5; i++ {
		v, err := strconv.Atoi(m[i+1])
		if err != nil {
			return [5]int{}, false
		}
		out[i] = v
	}
	return out, true
}

func kernelVersionLess(a, b [5]int) bool {
	for i := 0; i < 5; i++ {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

func SHA256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func readInt64File(path string) (int64, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	v, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func atomicWriteJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return ReplaceJSONFile(path, v)
}

// ReplaceJSONFile writes indented JSON via path + ".tmp" in an existing directory.
// Callers must serialize writes to the same path.
func ReplaceJSONFile(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp := path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, wErr := f.Write(data)
	sErr := f.Sync()
	cErr := f.Close()
	if wErr != nil || sErr != nil || cErr != nil {
		_ = os.Remove(tmp)
		if wErr != nil {
			return wErr
		}
		if sErr != nil {
			return sErr
		}
		return cErr
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func BuildFirecrackerConfig(eifPath, udsPath string, memSizeMiB, vcpuCount int, cpuOvercommit bool, guestCID, vsockDMBMiB int) (FirecrackerConfig, error) {
	if memSizeMiB < 64 || memSizeMiB%2 != 0 {
		return FirecrackerConfig{}, fmt.Errorf("mem_size_mib must be an even value >= 64, got %d", memSizeMiB)
	}
	if vcpuCount < 1 {
		return FirecrackerConfig{}, fmt.Errorf("vcpu_count must be >= 1, got %d", vcpuCount)
	}
	if guestCID == 0 {
		guestCID = 3
	}
	if vsockDMBMiB == 0 {
		vsockDMBMiB = VsockDMBMiB
	}
	if vsockDMBMiB < 2 || vsockDMBMiB > 256 || vsockDMBMiB%2 != 0 {
		return FirecrackerConfig{}, fmt.Errorf("vsock_dmb_mib must be even in 2..256, got %d", vsockDMBMiB)
	}
	return FirecrackerConfig{
		BootSource: FirecrackerBootSource{
			KernelImagePath: eifPath,
		},
		Drives: []any{},
		MachineConfig: FirecrackerMachineConfig{
			VCPUCount:  vcpuCount,
			MemSizeMiB: memSizeMiB,
		},
		Vsock: FirecrackerVsockConfig{
			GuestCID:   guestCID,
			UDSPath:    udsPath,
			DMBSizeMiB: vsockDMBMiB,
		},
		Enclave: FirecrackerEnclaveConfig{
			DebugMode:     false,
			DirectMode:    false,
			CPUOvercommit: cpuOvercommit,
		},
	}, nil
}

func (r *Runtime) RunPreflight(ctx context.Context, cfg HostConfig, writeReady bool) PreflightReport {
	if r.PreflightFn != nil {
		return r.PreflightFn(ctx, cfg, writeReady)
	}

	var errs []string
	release := r.KernelRelease
	if release == "" {
		release = HostKernelRelease()
	}
	parsedKernel, ok := ParseAL2023KernelVersion(release)
	if !ok {
		errs = append(errs, fmt.Sprintf("unsupported host kernel %q: requires AL2023 kernel6.18 >= 6.18.51-120.162.amzn2023", release))
	} else if kernelVersionLess(parsedKernel, MinHostKernel) {
		errs = append(errs, fmt.Sprintf("host kernel %s is older than 6.18.51-120.162.amzn2023 required for Nitro Sandboxes", release))
	}

	var cmdline string
	if r.ProcCmdline != nil {
		cmdline = *r.ProcCmdline
	} else {
		cmdlinePath := r.ProcCmdlinePath
		if cmdlinePath == "" {
			cmdlinePath = "/proc/cmdline"
		}
		if raw, err := os.ReadFile(cmdlinePath); err == nil {
			cmdline = string(raw)
		}
	}
	hasMempoolArg := strings.Contains(cmdline, "nitro_enclaves.mempool=")
	if !hasMempoolArg {
		errs = append(errs, "missing boot parameter nitro_enclaves.mempool= in /proc/cmdline")
	}

	devPath := r.DevPath
	if devPath == "" {
		devPath = NEDevPath
	}
	devExists := false
	if st, err := os.Stat(devPath); err == nil {
		mode := st.Mode()
		devExists = (mode&os.ModeDevice) != 0 && (mode&os.ModeCharDevice) != 0
	}
	if !devExists {
		errs = append(errs, fmt.Sprintf("%s character device missing (EnclaveOptions or driver unavailable)", devPath))
	}

	sysfsDir := r.SysfsDir
	if sysfsDir == "" {
		sysfsDir = NESysfsDir
	}
	mempoolTotal, mempoolTotalOK := readInt64File(filepath.Join(sysfsDir, "mem_pool", "total"))
	mempoolFree, _ := readInt64File(filepath.Join(sysfsDir, "mem_pool", "free"))
	cpuPoolTotal, _ := readInt64File(filepath.Join(sysfsDir, "cpu_pool", "total"))
	cpuPoolFree, _ := readInt64File(filepath.Join(sysfsDir, "cpu_pool", "free"))
	pcieSlots, _ := readInt64File(filepath.Join(sysfsDir, "pcie_slots"))
	pcieSlotsTotal, _ := readInt64File(filepath.Join(sysfsDir, "pcie_slots_total"))
	pcieSlotsInUse, _ := readInt64File(filepath.Join(sysfsDir, "pcie_slots_in_use"))

	minMemMiB := cfg.MinMempoolMiB
	if minMemMiB <= 0 {
		minMemMiB = 1042
	}
	minMemBytes := int64(minMemMiB) * 1024 * 1024
	if !mempoolTotalOK || mempoolTotal < minMemBytes {
		errs = append(errs, fmt.Sprintf("nitro_enclaves mem_pool/total=%d bytes is below required %d bytes", mempoolTotal, minMemBytes))
	}

	var supportedFlags uint32
	if devExists {
		querier := r.FlagsQuerier
		if querier == nil {
			querier = QuerySupportedFlags
		}
		flags, err := querier(devPath)
		if err != nil {
			errs = append(errs, fmt.Sprintf("NE_GET_SUPPORTED_FLAGS ioctl failed on %s: %v", devPath, err))
		} else {
			supportedFlags = flags
			missing := RequiredBaseFlags &^ supportedFlags
			if missing != 0 {
				errs = append(errs, fmt.Sprintf("hypervisor missing required Nitro Sandbox flags: missing=0x%04x, supported=0x%04x", missing, supportedFlags))
			}
			if cfg.RequireCPUOvercommit && (supportedFlags&NEFlagCPUOvercommit) == 0 {
				errs = append(errs, fmt.Sprintf("hypervisor does not advertise NE_ENCLAVE_CPU_OVERCOMMIT_MODE (0x0800); supported=0x%04x", supportedFlags))
			}
		}
	}

	fcBin := r.FirecrackerBin
	if fcBin == "" {
		fcBin = DefaultFirecrackerBin
	}
	expectedFCVer := cfg.FirecrackerVersion
	if expectedFCVer == "" {
		expectedFCVer = "v1.18.0"
	}
	var fcVerOut string
	if st, err := os.Stat(fcBin); err != nil || !st.Mode().IsRegular() {
		errs = append(errs, fmt.Sprintf("Firecracker binary missing at %s", fcBin))
	} else {
		if cfg.FirecrackerSHA256 != "" {
			if actual, err := SHA256File(fcBin); err != nil || actual != cfg.FirecrackerSHA256 {
				errs = append(errs, "Firecracker binary SHA-256 mismatch")
			}
		}
		vCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		cmd := exec.CommandContext(vCtx, fcBin, "--version")
		out, err := cmd.CombinedOutput()
		cancel()
		trimmed := strings.TrimSpace(string(out))
		if trimmed != "" {
			fcVerOut = strings.SplitN(trimmed, "\n", 2)[0]
		}
		if err != nil || !strings.Contains(fcVerOut, strings.TrimPrefix(expectedFCVer, "v")) {
			errs = append(errs, fmt.Sprintf("Firecracker version %q does not match pinned %s", fcVerOut, expectedFCVer))
		}
	}

	relayBin := r.RelayBin
	if relayBin == "" {
		relayBin = DefaultRelayBin
	}
	if st, err := os.Stat(relayBin); err != nil || !st.Mode().IsRegular() {
		errs = append(errs, fmt.Sprintf("relay binary missing at %s", relayBin))
	} else if cfg.RelaySHA256 != "" {
		if actual, err := SHA256File(relayBin); err != nil || actual != cfg.RelaySHA256 {
			errs = append(errs, "relay binary SHA-256 mismatch")
		}
	}

	var errStr *string
	if len(errs) > 0 {
		joined := strings.Join(errs, "; ")
		errStr = &joined
	} else {
		errs = []string{}
	}

	report := PreflightReport{
		OK:                     len(errs) == 0,
		Error:                  errStr,
		Errors:                 errs,
		Kernel:                 release,
		MempoolArgPresent:      hasMempoolArg,
		MempoolTotalBytes:      mempoolTotal,
		MempoolFreeBytes:       mempoolFree,
		CPUPoolTotal:           int(cpuPoolTotal),
		CPUPoolFree:            int(cpuPoolFree),
		PCIESlots:              int(pcieSlots),
		PCIESlotsTotal:         int(pcieSlotsTotal),
		PCIESlotsInUse:         int(pcieSlotsInUse),
		SupportedFlags:         supportedFlags,
		CPUOvercommitSupported: (supportedFlags & NEFlagCPUOvercommit) != 0,
		FirecrackerVersion:     fcVerOut,
	}

	markerPath := r.RebootMarkerPath
	if markerPath == "" {
		markerPath = DefaultRebootMarker
	}
	if bootedMS, ok := readInt64File(markerPath); ok {
		elapsed := time.Now().UnixMilli() - bootedMS
		report.RebootToPreflightMS = &elapsed
	}
	if writeReady && r.ReadyPath != "" {
		_ = atomicWriteJSON(r.ReadyPath, report)
	}
	return report
}
