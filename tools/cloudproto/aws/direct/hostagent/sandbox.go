package hostagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"syscall"
	"time"
)

var (
	handleRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{2,96}$`)
	sha256Re = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func ValidateHandle(handle string) error {
	if !handleRe.MatchString(handle) {
		return fmt.Errorf("invalid sandbox handle %q", handle)
	}
	return nil
}

func ValidateSHA256(digest string) error {
	if !sha256Re.MatchString(digest) {
		return errors.New("invalid sha256 digest")
	}
	return nil
}

type managedProc struct {
	pid  int
	done chan struct{}
}

func (p *managedProc) exited() bool {
	select {
	case <-p.done:
		return true
	default:
		return false
	}
}

func spawnDetached(name string, args ...string) (*managedProc, error) {
	devNullIn, err := os.Open(os.DevNull)
	if err != nil {
		return nil, err
	}
	devNullOut, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		_ = devNullIn.Close()
		return nil, err
	}
	cmd := exec.Command(name, args...)
	cmd.Stdin = devNullIn
	cmd.Stdout = devNullOut
	cmd.Stderr = devNullOut
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	err = cmd.Start()
	_ = devNullIn.Close()
	_ = devNullOut.Close()
	if err != nil {
		return nil, err
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	return &managedProc{pid: cmd.Process.Pid, done: done}, nil
}

func pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func killPID(pid int, grace time.Duration) {
	if !pidAlive(pid) {
		return
	}
	if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
		return
	}
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		if !pidAlive(pid) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = syscall.Kill(pid, syscall.SIGKILL)
}

func (r *Runtime) runDir() string {
	if r.RunDir != "" {
		return r.RunDir
	}
	return DefaultRunDir
}

func (r *Runtime) stateDir() string {
	if r.StateDir != "" {
		return r.StateDir
	}
	return DefaultStateDir
}

func (r *Runtime) preflightForStart(ctx context.Context, hostConfigPath string, memMiB, vcpuCount int, cpuOvercommit bool) error {
	if hostConfigPath == "" {
		hostConfigPath = DefaultHostConfigPath
	}
	rawCfg, err := os.ReadFile(hostConfigPath)
	if err != nil {
		return err
	}
	var hostCfg HostConfig
	if err := json.Unmarshal(rawCfg, &hostCfg); err != nil {
		return err
	}
	hostCfg.RequireCPUOvercommit = cpuOvercommit
	pre := r.RunPreflight(ctx, hostCfg, true)
	if !pre.OK {
		errMsg := "unknown preflight failure"
		if pre.Error != nil {
			errMsg = *pre.Error
		}
		return fmt.Errorf("preflight failed: %s", errMsg)
	}
	neededBytes := int64(memMiB+ControlPageMiB+VsockDMBMiB) * 1024 * 1024
	if pre.MempoolFreeBytes < neededBytes {
		return fmt.Errorf("insufficient mempool free bytes: free=%d needed=%d", pre.MempoolFreeBytes, neededBytes)
	}
	if !cpuOvercommit && pre.CPUPoolFree < vcpuCount {
		return fmt.Errorf("insufficient dedicated CPUs in pool: free=%d needed=%d", pre.CPUPoolFree, vcpuCount)
	}
	return nil
}

func (r *Runtime) downloadEIF(ctx context.Context, bucket, key, expectedSHA256, region string) (string, error) {
	dl := r.S3Downloader
	if dl == nil {
		dl = NewAWSS3Downloader()
	}
	dest := filepath.Join(r.stateDir(), "images", expectedSHA256+".eif")
	return DownloadVerifiedS3(ctx, dl, bucket, key, region, dest, expectedSHA256, 0o600)
}

func waitForGuestHealth(ctx context.Context, fc *managedProc, vsockUDS string, timeout time.Duration, requirePooled bool) error {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if fc.exited() {
			return &StartError{Stage: "firecracker_exit"}
		}
		if _, err := os.Stat(vsockUDS); err == nil {
			health, err := ProbeGuestHealth(ctx, vsockUDS, VsockHealthPort, time.Second)
			if err == nil && health != nil && health.Status == "ok" && health.NSM && health.CloudguestAlive && (!requirePooled || health.Pooled) {
				return nil
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return &StartError{Stage: "guest_readiness_timeout"}
}

func cleanupStarted(pids []int, sbDir string, files ...string) {
	for i := len(pids) - 1; i >= 0; i-- {
		killPID(pids[i], 3*time.Second)
	}
	for _, f := range files {
		if f != "" {
			_ = os.Remove(f)
		}
	}
	_ = os.Remove(sbDir)
}

func (r *Runtime) StopSandbox(handle string) (StopResult, error) {
	if err := ValidateHandle(handle); err != nil {
		return StopResult{}, err
	}
	sbDir := filepath.Join(r.runDir(), handle)
	statePath := filepath.Join(sbDir, "state.json")
	if raw, err := os.ReadFile(statePath); err == nil {
		var st SandboxState
		if json.Unmarshal(raw, &st) == nil {
			for _, pid := range []int{st.RelayPID, st.BridgePID, st.FirecrackerPID} {
				if pid > 0 {
					killPID(pid, 3*time.Second)
				}
			}
		}
	}
	if entries, err := os.ReadDir(sbDir); err == nil {
		for _, entry := range entries {
			_ = os.Remove(filepath.Join(sbDir, entry.Name()))
		}
		_ = os.Remove(sbDir)
	}
	return StopResult{OK: true, Handle: handle}, nil
}

func (r *Runtime) HealthSandbox(ctx context.Context, handle string) (HealthResult, error) {
	if err := ValidateHandle(handle); err != nil {
		return HealthResult{}, err
	}
	statePath := filepath.Join(r.runDir(), handle, "state.json")
	raw, err := os.ReadFile(statePath)
	if err != nil {
		return HealthResult{Healthy: false, Reason: "unknown handle"}, nil
	}
	var st SandboxState
	if err := json.Unmarshal(raw, &st); err != nil {
		return HealthResult{Healthy: false, Reason: "corrupt state"}, nil
	}
	if st.Pooled {
		if !pidAlive(st.FirecrackerPID) {
			return HealthResult{Healthy: false, Reason: "firecracker_pid not alive"}, nil
		}
		guest, err := ProbeGuestHealth(ctx, st.VsockUDS, VsockHealthPort, 2*time.Second)
		if err != nil || guest == nil || guest.Status != "ok" || !guest.NSM || !guest.CloudguestAlive || !guest.Pooled {
			return HealthResult{Healthy: false, Reason: "guest health probe failed", Guest: guest}, nil
		}
		claimed := guest.Claimed
		return HealthResult{Healthy: true, Handle: handle, Pooled: true, Claimed: &claimed}, nil
	}
	for _, check := range []struct {
		name string
		pid  int
	}{
		{"firecracker_pid", st.FirecrackerPID},
		{"bridge_pid", st.BridgePID},
		{"relay_pid", st.RelayPID},
	} {
		if !pidAlive(check.pid) {
			return HealthResult{Healthy: false, Reason: check.name + " not alive"}, nil
		}
	}
	guest, err := ProbeGuestHealth(ctx, st.VsockUDS, VsockHealthPort, 2*time.Second)
	if err != nil || guest == nil || guest.Status != "ok" || !guest.NSM || !guest.CloudguestAlive {
		return HealthResult{Healthy: false, Reason: "guest health probe failed", Guest: guest}, nil
	}
	return HealthResult{Healthy: true, Handle: handle}, nil
}
