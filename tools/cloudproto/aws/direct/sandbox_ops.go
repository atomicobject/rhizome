package direct

import (
	"context"
	"errors"

	"github.com/aws/aws-sdk-go-v2/aws"
)

func (d *Direct) startReservedSandbox(ctx context.Context, targetHost, handle, command string, pending *SandboxRecord) (_ string, resultErr error) {
	if _, used := d.ledger.Sandboxes[handle]; used {
		return "", newErr(ErrDirect, nil, "sandbox handle already used")
	}
	// Durably reserve capacity before SSM I/O so an ambiguous outcome
	// (timeout, lost reply, post-spawn failure) remains accounted for
	// across retries and restarts until reconciled or explicitly stopped.
	d.ledger.Sandboxes[handle] = pending
	if err := d.ledgerStore.Save(d.ledger); err != nil {
		delete(d.ledger.Sandboxes, handle)
		return "", newErr(ErrDirect, err, "record pending sandbox: %v", err)
	}
	// Mirror any reservation retained by the ledger in the caller error, even
	// when the launch succeeded but the final ledger write failed.
	defer func() {
		if resultErr != nil && d.ledger.Sandboxes[handle] != nil {
			resultErr = errors.Join(ErrUnconfirmedBoot, resultErr)
		}
	}()

	inv, err := d.runSSMCommand(ctx, targetHost, command)
	if err != nil {
		return "", err
	}
	if inv.Status != "Success" {
		startErr := ssmFailureError(targetHost, inv)
		if confirmedPreBootStartFailure(inv, handle) {
			delete(d.ledger.Sandboxes, handle)
			if saveErr := d.ledgerStore.Save(d.ledger); saveErr != nil {
				d.ledger.Sandboxes[handle] = pending
				return "", newErr(ErrDirect, errors.Join(startErr, saveErr), "release pre-boot failed sandbox %s: %v", handle, saveErr)
			}
		}
		return "", startErr
	}
	if inv.ResponseCode != 0 {
		return "", newErr(ErrDirect, nil, "unexpected non-zero response code %d starting sandbox on %s", inv.ResponseCode, targetHost)
	}
	if okVal, _ := inv.Parsed["ok"].(bool); !okVal {
		kind := "Nitro Sandbox"
		if pending.Pooled {
			kind = "pooled Nitro Sandbox"
		}
		return "", newErr(ErrDirect, nil, "failed to start %s on %s: %v", kind, targetHost, inv.Parsed["error"])
	}

	running := *pending
	running.State = string(SandboxStateRunning)
	d.ledger.Sandboxes[handle] = &running
	if err := d.ledgerStore.Save(d.ledger); err != nil {
		d.ledger.Sandboxes[handle] = pending
		return "", newErr(ErrDirect, err, "save ledger: %v", err)
	}
	return handle, nil
}

func (d *Direct) Start(ctx context.Context, vault string) (string, error) {
	if err := d.mu.lockContext(ctx); err != nil {
		return "", err
	}
	defer d.mu.Unlock()
	if err := d.requireCreated(); err != nil {
		return "", err
	}
	vault, err := ValidateVaultID(vault)
	if err != nil {
		return "", err
	}
	prep, ok := d.ledger.Prepared[vault]
	if !ok {
		return "", newErr(ErrDirect, nil, "vault %q must be prepared with Prepare() before Start()", vault)
	}
	reconciled, err := d.reconcileHosts(ctx)
	if err != nil {
		return "", err
	}
	targetHost, err := d.selectOrLaunchHost(ctx, reconciled, prep.MemSizeMiB, prep.VCPUCount, false)
	if err != nil {
		return "", err
	}

	suffix, err := randomHex(6)
	if err != nil {
		return "", newErr(ErrDirect, err, "generate handle: %v", err)
	}
	handle := d.run + "-" + suffix
	pending := &SandboxRecord{
		Handle:     handle,
		Vault:      prep.Vault,
		IssuerHex:  prep.IssuerHex,
		HostID:     targetHost,
		EIFSHA256:  prep.EIFSHA256,
		PCR0:       prep.PCR0,
		MemSizeMiB: prep.MemSizeMiB,
		VCPUCount:  prep.VCPUCount,
		State:      string(SandboxStateStarting),
	}
	return d.startReservedSandbox(ctx, targetHost, handle, d.buildStartCommand(handle, prep), pending)
}

func (d *Direct) StartPooled(ctx context.Context, hostID string) (string, error) {
	if err := d.mu.lockContext(ctx); err != nil {
		return "", err
	}
	defer d.mu.Unlock()
	if err := d.requireCreated(); err != nil {
		return "", err
	}
	if d.ledger.PreparedPool == nil {
		return "", newErr(ErrDirect, nil, "pooled image must be prepared with PreparePool() before StartPooled()")
	}
	if d.fixedHosts != nil && !d.fixedHosts[hostID] {
		return "", newErr(ErrInvalid, nil, "host is outside prepared inventory")
	}
	prep := *d.ledger.PreparedPool
	reconciled, err := d.reconcileHosts(ctx)
	if err != nil {
		return "", err
	}

	var targetHost string
	if hostID != "" {
		found := false
		for _, iid := range reconciled.ActiveInstances {
			if iid == hostID {
				found = true
				break
			}
		}
		if !found {
			return "", newErr(ErrCapacity, ErrHostUnavailable, "host %q is not an active owned host", hostID)
		}
		if d.fixedHosts != nil {
			inst := reconciled.ByID[hostID]
			if instanceStateName(inst) != "running" || aws.ToString(inst.VpcId) != d.network.VpcID || aws.ToString(inst.SubnetId) != d.network.HostSubnet {
				return "", newErr(ErrInvalid, ErrHostUnavailable, "prepared host must be running in the configured network")
			}
		}
		if _, ok := d.ledger.HostRuntime[hostID]; !ok {
			if d.fixedHosts != nil {
				return "", newErr(ErrCapacity, ErrHostUnavailable, "host %q lost prepared state", hostID)
			}
			if _, err := d.waitForHostReady(ctx, hostID); err != nil {
				return "", err
			}
		}
		if !d.hostCanAdmit(hostID, prep.MemSizeMiB, prep.VCPUCount) {
			return "", newErr(ErrCapacity, nil, "host %s cannot admit pooled sandbox (%d MiB, %d vCPU)", hostID, prep.MemSizeMiB, prep.VCPUCount)
		}
		targetHost = hostID
	} else {
		targetHost, err = d.selectOrLaunchHost(ctx, reconciled, prep.MemSizeMiB, prep.VCPUCount, true)
		if err != nil {
			return "", err
		}
	}

	suffix, err := randomHex(6)
	if err != nil {
		return "", newErr(ErrDirect, err, "generate pooled handle: %v", err)
	}
	handle := d.run + "-p-" + suffix
	pending := &SandboxRecord{
		Handle:     handle,
		Vault:      "",
		IssuerHex:  prep.IssuerHex,
		HostID:     targetHost,
		EIFSHA256:  prep.EIFSHA256,
		PCR0:       prep.PCR0,
		MemSizeMiB: prep.MemSizeMiB,
		VCPUCount:  prep.VCPUCount,
		State:      string(SandboxStateStarting),
		Pooled:     true,
	}
	return d.startReservedSandbox(ctx, targetHost, handle, d.buildStartPooledCommand(handle, prep), pending)
}

func (d *Direct) Stop(ctx context.Context, handle string) error {
	if err := d.mu.lockContext(ctx); err != nil {
		return err
	}
	defer d.mu.Unlock()
	sb, ok := d.ledger.Sandboxes[handle]
	if !ok || sb.State == string(SandboxStateStopped) || sb.State == string(SandboxStateLost) {
		return nil
	}
	reconciled, err := d.reconcileHosts(ctx)
	if err != nil {
		return err
	}
	if d.fixedHosts != nil {
		if !sb.Pooled || !d.fixedHosts[sb.HostID] {
			return newErr(ErrInvalid, nil, "sandbox outside prepared inventory")
		}
		if sb.State == string(SandboxStateLost) {
			return nil
		}
		if d.preparedHostStateLocked(reconciled, sb.HostID) != "ready" {
			return newErr(ErrDirect, nil, "unconfirmed sandbox stop")
		}
	} else if sb.State == string(SandboxStateLost) {
		return d.drainIdleHostsToFloor(ctx)
	}
	hostRunning := false
	for _, iid := range reconciled.RunningInstances {
		if iid == sb.HostID {
			hostRunning = true
			break
		}
	}
	if !hostRunning {
		return newErr(ErrDirect, nil, "unconfirmed sandbox stop")
	}
	command := buildStopCommand(handle)
	if sb.State == string(SandboxStateStarting) {
		// A delayed SSM start can still create the guest. Both start modes
		// write state.json atomically only after the final process starts.
		command += " --require-state"
	}
	inv, err := d.runSSMCommand(ctx, sb.HostID, command)
	if err != nil {
		return err
	}
	if inv.Status != "Success" {
		return ssmFailureError(sb.HostID, inv)
	}
	if !confirmedStopSuccess(inv, handle) {
		return newErr(ErrDirect, nil, "unconfirmed sandbox stop")
	}
	prevState := sb.State
	sb.State = string(SandboxStateStopped)
	if err := d.ledgerStore.Save(d.ledger); err != nil {
		sb.State = prevState
		return newErr(ErrDirect, err, "save ledger: %v", err)
	}
	if d.fixedHosts != nil {
		return nil
	}
	return d.drainIdleHostsToFloor(ctx)
}

func (d *Direct) Healthy(ctx context.Context, handle string) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	sb, ok := d.ledger.Sandboxes[handle]
	if !ok || sb.State != string(SandboxStateRunning) {
		return false, nil
	}
	reconciled, err := d.reconcileHosts(ctx)
	if err != nil {
		return false, err
	}
	running := false
	for _, iid := range reconciled.RunningInstances {
		if iid == sb.HostID {
			running = true
			break
		}
	}
	if !running {
		sb.State = string(SandboxStateLost)
		_ = d.ledgerStore.Save(d.ledger)
		return false, nil
	}
	res, err := d.runSSMJSON(ctx, sb.HostID, buildHealthCommand(handle))
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return false, nil
	}
	healthy, _ := res["healthy"].(bool)
	return healthy, nil
}

func (d *Direct) Lose(ctx context.Context, handle string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	sb, ok := d.ledger.Sandboxes[handle]
	if !ok {
		return newErr(ErrNotFound, nil, "unknown sandbox handle: %q", handle)
	}
	hostID := sb.HostID
	for _, other := range d.ledger.Sandboxes {
		if other.HostID == hostID && (other.State == string(SandboxStateStarting) || other.State == string(SandboxStateRunning)) {
			other.State = string(SandboxStateLost)
		}
	}
	delete(d.ledger.HostRuntime, hostID)
	if err := d.ledgerStore.Save(d.ledger); err != nil {
		return newErr(ErrDirect, err, "save ledger: %v", err)
	}

	owned, err := d.describeOwnedInstances(ctx)
	if err != nil {
		return err
	}
	for _, inst := range owned {
		if aws.ToString(inst.InstanceId) == hostID && instanceStateName(inst) != "terminated" {
			if err := d.terminateAndWait(ctx, []string{hostID}); err != nil {
				return err
			}
			break
		}
	}
	_, err = d.reconcileHosts(ctx)
	return err
}
