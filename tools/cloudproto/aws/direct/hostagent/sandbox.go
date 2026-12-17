package hostagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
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

func (r *Runtime) stopGraceTimeout() time.Duration {
	if r.StopGraceTimeout > 0 {
		return r.StopGraceTimeout
	}
	return 3 * time.Second
}

func (r *Runtime) stopKillTimeout() time.Duration {
	if r.StopKillTimeout > 0 {
		return r.StopKillTimeout
	}
	return 2 * time.Second
}

func (r *Runtime) signalPID(pid int, sig syscall.Signal) error {
	if r.signalPIDFn != nil {
		return r.signalPIDFn(pid, sig)
	}
	return syscall.Kill(pid, sig)
}

func (r *Runtime) inspectProcess(pid int) (procInfo, error) {
	if r.inspectPIDFn != nil {
		return r.inspectPIDFn(pid)
	}
	return inspectProcessOS(pid)
}

func (r *Runtime) listLiveProcesses() ([]procInfo, error) {
	if r.listProcsFn != nil {
		return r.listProcsFn()
	}
	return listLiveProcessesOS()
}

func (r *Runtime) killPIDConfirmed(pid int, grace, killWait time.Duration) bool {
	if pid <= 0 {
		return true
	}
	if !pidAlive(pid) {
		return true
	}
	if err := r.signalPID(pid, syscall.SIGTERM); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return true
		}
		return false
	}
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		if info, err := r.inspectProcess(pid); err == nil && !info.Alive {
			return true
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err := r.signalPID(pid, syscall.SIGKILL); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return true
		}
		return false
	}
	killDeadline := time.Now().Add(killWait)
	for time.Now().Before(killDeadline) {
		if info, err := r.inspectProcess(pid); err == nil && !info.Alive {
			return true
		}
		time.Sleep(25 * time.Millisecond)
	}
	info, err := r.inspectProcess(pid)
	return err == nil && !info.Alive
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

func (r *Runtime) cleanupStarted(pids []int, sbDir string, files ...string) {
	allStopped := true
	for i := len(pids) - 1; i >= 0; i-- {
		if !r.killPIDConfirmed(pids[i], r.stopGraceTimeout(), r.stopKillTimeout()) {
			allStopped = false
		}
	}
	if !allStopped {
		return
	}
	for _, f := range files {
		if f != "" {
			_ = os.Remove(f)
		}
	}
	_ = os.Remove(sbDir)
}

func verifyOwnedByCurrentUser(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	return st.Uid == uint32(os.Geteuid())
}

func hasExactArg(args []string, want string) bool {
	for _, a := range args {
		if a == want {
			return true
		}
	}
	return false
}

func hasExactArgPair(args []string, flagName, value string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flagName && args[i+1] == value {
			return true
		}
	}
	return false
}

func cmdlineContainsBounded(cmdline, needle string) bool {
	if needle == "" {
		return false
	}
	start := 0
	for {
		idx := strings.Index(cmdline[start:], needle)
		if idx < 0 {
			return false
		}
		abs := start + idx
		leftOK := abs == 0 || cmdline[abs-1] == ' ' || cmdline[abs-1] == '\t'
		end := abs + len(needle)
		rightOK := end == len(cmdline) || cmdline[end] == ' ' || cmdline[end] == '\t'
		if leftOK && rightOK {
			return true
		}
		start = abs + 1
	}
}

func procHasArg(info procInfo, want string) bool {
	if len(info.Args) > 0 {
		return hasExactArg(info.Args, want)
	}
	return cmdlineContainsBounded(info.Cmdline, want)
}

func procHasArgPair(info procInfo, flagName, value string) bool {
	if len(info.Args) > 0 {
		return hasExactArgPair(info.Args, flagName, value)
	}
	return cmdlineContainsBounded(info.Cmdline, flagName+" "+value)
}

func procMatchesSandboxRole(info procInfo, role, sbDir string) bool {
	if !info.Alive || !info.UIDValid || info.UID != uint32(os.Geteuid()) {
		return false
	}
	switch role {
	case "firecracker":
		return procHasArgPair(info, "--config-file", filepath.Join(sbDir, "sandbox.json"))
	case "bridge":
		return procHasArg(info, "bridge") &&
			procHasArgPair(info, "--vsock-uds", filepath.Join(sbDir, "v.sock")) &&
			procHasArgPair(info, "--listen-sock", filepath.Join(sbDir, "relay.sock"))
	case "relay":
		return procHasArgPair(info, "--socket", filepath.Join(sbDir, "relay.sock"))
	default:
		return false
	}
}

func procReferencesSandbox(info procInfo, sbDir string) bool {
	return procMatchesSandboxRole(info, "firecracker", sbDir) ||
		procMatchesSandboxRole(info, "bridge", sbDir) ||
		procMatchesSandboxRole(info, "relay", sbDir)
}

func validateStopState(handle, sbDir string, st SandboxState) error {
	if st.Handle != handle {
		return &StopError{Stage: StopStageOwnershipMismatch}
	}
	if err := ValidateSHA256(st.EIFSHA256); err != nil {
		return &StopError{Stage: StopStageStateCorrupt}
	}
	wantVsock := filepath.Join(sbDir, "v.sock")
	if st.VsockUDS != wantVsock {
		return &StopError{Stage: StopStageOwnershipMismatch}
	}
	selfPID := os.Getpid()
	if st.FirecrackerPID <= 1 || st.FirecrackerPID == selfPID {
		return &StopError{Stage: StopStageOwnershipMismatch}
	}
	if st.Pooled {
		if st.BridgePID != 0 || st.RelayPID != 0 || st.RelaySock != "" || st.Vault != "" {
			return &StopError{Stage: StopStageStateCorrupt}
		}
		return nil
	}
	wantRelay := filepath.Join(sbDir, "relay.sock")
	if st.RelaySock != wantRelay {
		return &StopError{Stage: StopStageOwnershipMismatch}
	}
	if st.BridgePID <= 1 || st.BridgePID == selfPID || st.RelayPID <= 1 || st.RelayPID == selfPID {
		return &StopError{Stage: StopStageOwnershipMismatch}
	}
	if st.FirecrackerPID == st.BridgePID || st.FirecrackerPID == st.RelayPID || st.BridgePID == st.RelayPID {
		return &StopError{Stage: StopStageStateCorrupt}
	}
	return nil
}

type trackedStopProc struct {
	role    string
	pid     int
	initial procInfo
}

func (r *Runtime) readVerifiedStopState(handle, sbDir, statePath string) (SandboxState, error) {
	sfi, err := os.Lstat(statePath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return SandboxState{}, &StopError{Stage: StopStageStateMissing}
		}
		return SandboxState{}, &StopError{Stage: StopStageStateUnreadable}
	}
	if (sfi.Mode()&os.ModeSymlink) != 0 || !sfi.Mode().IsRegular() || !verifyOwnedByCurrentUser(sfi) {
		return SandboxState{}, &StopError{Stage: StopStageOwnershipMismatch}
	}
	raw, err := os.ReadFile(statePath)
	if err != nil {
		return SandboxState{}, &StopError{Stage: StopStageStateUnreadable}
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return SandboxState{}, &StopError{Stage: StopStageStateCorrupt}
	}
	var st SandboxState
	if err := json.Unmarshal(trimmed, &st); err != nil {
		return SandboxState{}, &StopError{Stage: StopStageStateCorrupt}
	}
	if err := validateStopState(handle, sbDir, st); err != nil {
		return SandboxState{}, err
	}
	return st, nil
}

func sameTrackedProcess(initial, cur procInfo, role, sbDir string) bool {
	if !cur.Alive {
		return false
	}
	if initial.StartTime != "" && cur.StartTime != "" && cur.StartTime != initial.StartTime {
		return false
	}
	return procMatchesSandboxRole(cur, role, sbDir)
}

func (r *Runtime) stopVerifiedProcess(proc trackedStopProc, sbDir string) error {
	if !proc.initial.Alive {
		return nil
	}
	if err := r.signalPID(proc.pid, syscall.SIGTERM); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return &StopError{Stage: StopStageProcessStillRunning}
	}
	graceDeadline := time.Now().Add(r.stopGraceTimeout())
	for time.Now().Before(graceDeadline) {
		cur, err := r.inspectProcess(proc.pid)
		if err == nil && !sameTrackedProcess(proc.initial, cur, proc.role, sbDir) {
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	cur, err := r.inspectProcess(proc.pid)
	if err != nil {
		return &StopError{Stage: StopStageProcessStillRunning}
	}
	if !sameTrackedProcess(proc.initial, cur, proc.role, sbDir) {
		return nil
	}
	if err := r.signalPID(proc.pid, syscall.SIGKILL); err != nil {
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return &StopError{Stage: StopStageProcessStillRunning}
	}
	killDeadline := time.Now().Add(r.stopKillTimeout())
	for time.Now().Before(killDeadline) {
		cur, err := r.inspectProcess(proc.pid)
		if err == nil && !sameTrackedProcess(proc.initial, cur, proc.role, sbDir) {
			return nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	cur, err = r.inspectProcess(proc.pid)
	if err == nil && !sameTrackedProcess(proc.initial, cur, proc.role, sbDir) {
		return nil
	}
	return &StopError{Stage: StopStageProcessStillRunning}
}

func removeSandboxDirVerified(sbDir, statePath string) error {
	entries, err := os.ReadDir(sbDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return &StopError{Stage: StopStageCleanupFailed}
	}
	for _, entry := range entries {
		if entry.Name() == "state.json" {
			continue
		}
		if err := os.Remove(filepath.Join(sbDir, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			return &StopError{Stage: StopStageCleanupFailed}
		}
	}
	if statePath != "" {
		if err := os.Remove(statePath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return &StopError{Stage: StopStageCleanupFailed}
		}
	}
	if err := os.Remove(sbDir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return &StopError{Stage: StopStageCleanupFailed}
	}
	return nil
}

func (r *Runtime) StopSandbox(handle string) (StopResult, error) {
	if err := ValidateHandle(handle); err != nil {
		return StopResult{}, &StopError{Stage: StopStageInvalidRequest}
	}
	sbDir := filepath.Join(r.runDir(), handle)
	fi, err := os.Lstat(sbDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return StopResult{OK: true, Handle: handle}, nil
		}
		return StopResult{}, &StopError{Stage: StopStageStateUnreadable}
	}
	if (fi.Mode()&os.ModeSymlink) != 0 || !fi.IsDir() || !verifyOwnedByCurrentUser(fi) {
		return StopResult{}, &StopError{Stage: StopStageOwnershipMismatch}
	}

	statePath := filepath.Join(sbDir, "state.json")
	st, err := r.readVerifiedStopState(handle, sbDir, statePath)
	if err != nil {
		return StopResult{}, err
	}

	var procs []trackedStopProc
	if st.Pooled {
		procs = []trackedStopProc{
			{role: "firecracker", pid: st.FirecrackerPID},
		}
	} else {
		procs = []trackedStopProc{
			{role: "relay", pid: st.RelayPID},
			{role: "bridge", pid: st.BridgePID},
			{role: "firecracker", pid: st.FirecrackerPID},
		}
	}

	// Verify ownership of every live process before sending any signal.
	for i := range procs {
		info, err := r.inspectProcess(procs[i].pid)
		if err != nil {
			return StopResult{}, &StopError{Stage: StopStageOwnershipMismatch}
		}
		if info.Alive && !procMatchesSandboxRole(info, procs[i].role, sbDir) {
			return StopResult{}, &StopError{Stage: StopStageOwnershipMismatch}
		}
		procs[i].initial = info
	}

	for _, proc := range procs {
		if err := r.stopVerifiedProcess(proc, sbDir); err != nil {
			return StopResult{}, err
		}
	}

	if err := removeSandboxDirVerified(sbDir, statePath); err != nil {
		return StopResult{}, err
	}
	return StopResult{OK: true, Handle: handle}, nil
}

// CleanupSandbox is an explicit operator recovery command that removes an
// orphaned or corrupt sandbox directory only after confirming no live process
// belonging to that sandbox directory is still running.
func (r *Runtime) CleanupSandbox(handle string) (StopResult, error) {
	if err := ValidateHandle(handle); err != nil {
		return StopResult{}, &StopError{Stage: StopStageInvalidRequest}
	}
	sbDir := filepath.Join(r.runDir(), handle)
	fi, err := os.Lstat(sbDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return StopResult{OK: true, Handle: handle}, nil
		}
		return StopResult{}, &StopError{Stage: StopStageStateUnreadable}
	}
	if (fi.Mode()&os.ModeSymlink) != 0 || !fi.IsDir() || !verifyOwnedByCurrentUser(fi) {
		return StopResult{}, &StopError{Stage: StopStageOwnershipMismatch}
	}

	statePath := filepath.Join(sbDir, "state.json")
	if _, err := r.readVerifiedStopState(handle, sbDir, statePath); err == nil {
		res, stopErr := r.StopSandbox(handle)
		if stopErr == nil {
			return res, nil
		}
		var se *StopError
		if !errors.As(stopErr, &se) || se.Stage != StopStageOwnershipMismatch {
			return StopResult{}, stopErr
		}
	}

	liveProcs, err := r.listLiveProcesses()
	if err != nil {
		return StopResult{}, &StopError{Stage: StopStageProcessStillRunning}
	}
	for _, info := range liveProcs {
		if procReferencesSandbox(info, sbDir) {
			return StopResult{}, &StopError{Stage: StopStageProcessStillRunning}
		}
	}

	if err := removeSandboxDirVerified(sbDir, statePath); err != nil {
		return StopResult{}, err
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
