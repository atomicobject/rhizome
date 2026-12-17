package hostagent

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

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
	// Stopping a prior process may take seconds. Recheck the next PID
	// before signalling in case its original owner has already exited.
	current, err := r.inspectProcess(proc.pid)
	if err != nil || current.Alive && !sameTrackedProcess(proc.initial, current, proc.role, sbDir) {
		return &StopError{Stage: StopStageOwnershipMismatch}
	}
	if !current.Alive {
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
	return r.stopSandbox(handle, false)
}

func (r *Runtime) stopSandbox(handle string, requireState bool) (StopResult, error) {
	if err := ValidateHandle(handle); err != nil {
		return StopResult{}, &StopError{Stage: StopStageInvalidRequest}
	}
	sbDir := filepath.Join(r.runDir(), handle)
	fi, err := os.Lstat(sbDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			if requireState && !r.hasStopReceipt(handle) {
				return StopResult{}, &StopError{Stage: StopStageStateMissing}
			}
			return StopResult{OK: true, Handle: handle}, nil
		}
		return StopResult{}, &StopError{Stage: StopStageStateUnreadable}
	}
	if (fi.Mode()&os.ModeSymlink) != 0 || !fi.IsDir() || !verifyOwnedByCurrentUser(fi) {
		return StopResult{}, &StopError{Stage: StopStageOwnershipMismatch}
	}

	statePath := filepath.Join(sbDir, "state.json")
	if requireState && r.hasStopReceipt(handle) {
		// Removal may have been interrupted after the verified stop. The
		// handle is single-use, so never signal its old PIDs again.
		if err := removeSandboxDirVerified(sbDir, statePath); err != nil {
			return StopResult{}, err
		}
		return StopResult{OK: true, Handle: handle}, nil
	}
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

	if requireState && r.recordStop(handle) != nil {
		return StopResult{}, &StopError{Stage: StopStageCleanupFailed}
	}
	if err := removeSandboxDirVerified(sbDir, statePath); err != nil {
		return StopResult{}, err
	}
	return StopResult{OK: true, Handle: handle}, nil
}
