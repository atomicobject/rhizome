package hostagent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

func (r *Runtime) StartSandbox(ctx context.Context, req StartRequest) (StartResult, error) {
	if err := ValidateHandle(req.Handle); err != nil {
		return StartResult{}, &StartError{Stage: StageInvalidRequest, PreBoot: true}
	}
	if err := ValidateSHA256(req.EIFSHA256); err != nil {
		return StartResult{}, &StartError{Stage: StageInvalidRequest, PreBoot: true}
	}
	if err := r.preflightForStart(ctx, req.HostConfigPath, req.MemMiB, req.VCPUCount, req.CPUOvercommit); err != nil {
		return StartResult{}, &StartError{Stage: StagePreflight, PreBoot: true}
	}
	eifPath, err := r.downloadEIF(ctx, req.Bucket, req.EIFS3Key, req.EIFSHA256, req.Region)
	if err != nil {
		return StartResult{}, preBootStartError(err, StageImageFetch)
	}

	sbDir := filepath.Join(r.runDir(), req.Handle)
	if err := os.MkdirAll(sbDir, 0o700); err != nil {
		return StartResult{}, &StartError{Stage: StageSandboxPrepare, PreBoot: true}
	}
	_ = os.Chmod(sbDir, 0o700)
	vsockUDS := filepath.Join(sbDir, "v.sock")
	relaySock := filepath.Join(sbDir, "relay.sock")
	fcCfgPath := filepath.Join(sbDir, "sandbox.json")
	statePath := filepath.Join(sbDir, "state.json")
	_ = os.Remove(vsockUDS)
	_ = os.Remove(relaySock)

	var startedPIDs []int
	failCleanup := func(err error) (StartResult, error) {
		r.cleanupStarted(startedPIDs, sbDir, relaySock, vsockUDS, fcCfgPath, statePath)
		return StartResult{}, err
	}

	fcCfg, err := BuildFirecrackerConfig(eifPath, vsockUDS, req.MemMiB, req.VCPUCount, req.CPUOvercommit, 3, VsockDMBMiB)
	if err != nil {
		return failCleanup(&StartError{Stage: StageSandboxPrepare, PreBoot: true})
	}
	if err := atomicWriteJSON(fcCfgPath, fcCfg); err != nil {
		return failCleanup(&StartError{Stage: StageSandboxPrepare, PreBoot: true})
	}

	fcBin := r.FirecrackerBin
	if fcBin == "" {
		fcBin = DefaultFirecrackerBin
	}
	relayBin := r.RelayBin
	if relayBin == "" {
		relayBin = DefaultRelayBin
	}
	selfBin := r.SelfBin
	if selfBin == "" {
		selfBin, _ = os.Executable()
	}

	fcProc, err := spawnDetached(fcBin, "--no-api", "--config-file", fcCfgPath)
	if err != nil {
		return failCleanup(&StartError{Stage: StageFirecrackerSpawn, PreBoot: true})
	}
	startedPIDs = append(startedPIDs, fcProc.pid)

	if err := waitForGuestHealth(ctx, fcProc, vsockUDS, req.BootTimeout, false); err != nil {
		return failCleanup(err)
	}

	bridgeProc, err := spawnDetached(
		selfBin,
		"bridge",
		"--vsock-uds", vsockUDS,
		"--vsock-port", strconv.Itoa(VsockDataPort),
		"--listen-sock", relaySock,
	)
	if err != nil {
		return failCleanup(err)
	}
	startedPIDs = append(startedPIDs, bridgeProc.pid)

	sockDeadline := time.Now().Add(5 * time.Second)
	sockReady := false
	for time.Now().Before(sockDeadline) {
		if bridgeProc.exited() {
			return failCleanup(errors.New("host bridge exited early"))
		}
		if _, err := os.Stat(relaySock); err == nil {
			sockReady = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !sockReady {
		return failCleanup(&StartError{Stage: "bridge_timeout"})
	}

	relayProc, err := spawnDetached(
		relayBin,
		"--vault", req.Vault,
		"--issuer", req.Issuer,
		"--bucket", req.Bucket,
		"--region", req.Region,
		"--socket", relaySock,
	)
	if err != nil {
		return failCleanup(err)
	}
	startedPIDs = append(startedPIDs, relayProc.pid)
	time.Sleep(200 * time.Millisecond)
	if relayProc.exited() {
		return failCleanup(&StartError{Stage: "relay_exit"})
	}

	state := SandboxState{
		Handle:         req.Handle,
		Vault:          req.Vault,
		EIFSHA256:      req.EIFSHA256,
		FirecrackerPID: fcProc.pid,
		BridgePID:      bridgeProc.pid,
		RelayPID:       relayProc.pid,
		VsockUDS:       vsockUDS,
		RelaySock:      relaySock,
		MemMiB:         req.MemMiB,
		VCPUCount:      req.VCPUCount,
		CPUOvercommit:  req.CPUOvercommit,
	}
	if err := atomicWriteJSON(statePath, state); err != nil {
		return failCleanup(err)
	}
	return StartResult{OK: true, State: state}, nil
}

func preBootStartError(err error, fallbackStage string) error {
	var startErr *StartError
	if errors.As(err, &startErr) && IsPreBootStartStage(startErr.Stage) {
		return &StartError{Stage: startErr.Stage, PreBoot: true}
	}
	return &StartError{Stage: fallbackStage, PreBoot: true}
}

func (r *Runtime) StartPooledSandbox(ctx context.Context, req StartPooledRequest) (StartResult, error) {
	if err := ValidateHandle(req.Handle); err != nil {
		return StartResult{}, &StartError{Stage: StageInvalidRequest, PreBoot: true}
	}
	if err := ValidateSHA256(req.EIFSHA256); err != nil {
		return StartResult{}, &StartError{Stage: StageInvalidRequest, PreBoot: true}
	}
	if err := r.preflightForStart(ctx, req.HostConfigPath, req.MemMiB, req.VCPUCount, req.CPUOvercommit); err != nil {
		return StartResult{}, &StartError{Stage: StagePreflight, PreBoot: true}
	}
	if req.EIFPath != "" && req.EIFS3Key != "" {
		return StartResult{}, &StartError{Stage: StageInvalidRequest, PreBoot: true}
	}

	var eifPath string
	var err error
	if req.EIFPath != "" {
		eifPath, err = VerifyLocalEIF(req.EIFPath, req.EIFSHA256)
	} else {
		if req.Bucket == "" || req.Region == "" || req.EIFS3Key == "" {
			return StartResult{}, &StartError{Stage: StageInvalidRequest, PreBoot: true}
		}
		eifPath, err = r.downloadEIF(ctx, req.Bucket, req.EIFS3Key, req.EIFSHA256, req.Region)
	}
	if err != nil {
		return StartResult{}, preBootStartError(err, StageImageFetch)
	}

	sbDir := filepath.Join(r.runDir(), req.Handle)
	if err := os.MkdirAll(sbDir, 0o700); err != nil {
		return StartResult{}, &StartError{Stage: StageSandboxPrepare, PreBoot: true}
	}
	_ = os.Chmod(sbDir, 0o700)
	vsockUDS := filepath.Join(sbDir, "v.sock")
	fcCfgPath := filepath.Join(sbDir, "sandbox.json")
	statePath := filepath.Join(sbDir, "state.json")
	_ = os.Remove(vsockUDS)

	var startedPIDs []int
	failCleanup := func(err error) (StartResult, error) {
		r.cleanupStarted(startedPIDs, sbDir, vsockUDS, fcCfgPath, statePath)
		return StartResult{}, err
	}

	fcCfg, err := BuildFirecrackerConfig(eifPath, vsockUDS, req.MemMiB, req.VCPUCount, req.CPUOvercommit, 3, VsockDMBMiB)
	if err != nil {
		return failCleanup(&StartError{Stage: StageSandboxPrepare, PreBoot: true})
	}
	if err := atomicWriteJSON(fcCfgPath, fcCfg); err != nil {
		return failCleanup(&StartError{Stage: StageSandboxPrepare, PreBoot: true})
	}

	fcBin := r.FirecrackerBin
	if fcBin == "" {
		fcBin = DefaultFirecrackerBin
	}

	fcProc, err := spawnDetached(fcBin, "--no-api", "--config-file", fcCfgPath)
	if err != nil {
		return failCleanup(&StartError{Stage: StageFirecrackerSpawn, PreBoot: true})
	}
	startedPIDs = append(startedPIDs, fcProc.pid)

	if err := waitForGuestHealth(ctx, fcProc, vsockUDS, req.BootTimeout, true); err != nil {
		return failCleanup(err)
	}

	state := SandboxState{
		Handle:         req.Handle,
		Pooled:         true,
		EIFSHA256:      req.EIFSHA256,
		FirecrackerPID: fcProc.pid,
		VsockUDS:       vsockUDS,
		VsockPort:      VsockDataPort,
		MemMiB:         req.MemMiB,
		VCPUCount:      req.VCPUCount,
		CPUOvercommit:  req.CPUOvercommit,
	}
	if err := atomicWriteJSON(statePath, state); err != nil {
		return failCleanup(err)
	}
	return StartResult{OK: true, State: state}, nil
}
