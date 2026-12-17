package direct

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
)

func (d *Direct) Start(ctx context.Context, vault string) (string, error) {
	d.mu.Lock()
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
	res, err := d.runSSMJSON(ctx, targetHost, d.buildStartCommand(handle, prep))
	if err != nil {
		return "", err
	}
	if okVal, _ := res["ok"].(bool); !okVal {
		return "", newErr(ErrDirect, nil, "failed to start Nitro Sandbox on %s: %v", targetHost, res["error"])
	}

	d.ledger.Sandboxes[handle] = &SandboxRecord{
		Handle:     handle,
		Vault:      prep.Vault,
		IssuerHex:  prep.IssuerHex,
		HostID:     targetHost,
		EIFSHA256:  prep.EIFSHA256,
		PCR0:       prep.PCR0,
		MemSizeMiB: prep.MemSizeMiB,
		VCPUCount:  prep.VCPUCount,
		State:      string(SandboxStateRunning),
	}
	if err := d.ledgerStore.Save(d.ledger); err != nil {
		return "", newErr(ErrDirect, err, "save ledger: %v", err)
	}
	return handle, nil
}

func (d *Direct) StartPooled(ctx context.Context, hostID string) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.requireCreated(); err != nil {
		return "", err
	}
	if d.ledger.PreparedPool == nil {
		return "", newErr(ErrDirect, nil, "pooled image must be prepared with PreparePool() before StartPooled()")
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
			return "", newErr(ErrCapacity, nil, "host %q is not an active owned host", hostID)
		}
		if _, ok := d.ledger.HostRuntime[hostID]; !ok {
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
	res, err := d.runSSMJSON(ctx, targetHost, d.buildStartPooledCommand(handle, prep))
	if err != nil {
		return "", err
	}
	if okVal, _ := res["ok"].(bool); !okVal {
		return "", newErr(ErrDirect, nil, "failed to start pooled Nitro Sandbox on %s: %v", targetHost, res["error"])
	}

	d.ledger.Sandboxes[handle] = &SandboxRecord{
		Handle:     handle,
		Vault:      "",
		IssuerHex:  prep.IssuerHex,
		HostID:     targetHost,
		EIFSHA256:  prep.EIFSHA256,
		PCR0:       prep.PCR0,
		MemSizeMiB: prep.MemSizeMiB,
		VCPUCount:  prep.VCPUCount,
		State:      string(SandboxStateRunning),
		Pooled:     true,
	}
	if err := d.ledgerStore.Save(d.ledger); err != nil {
		return "", newErr(ErrDirect, err, "save ledger: %v", err)
	}
	return handle, nil
}

func (d *Direct) Stop(ctx context.Context, handle string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	sb, ok := d.ledger.Sandboxes[handle]
	if !ok || sb.State == string(SandboxStateStopped) || sb.State == string(SandboxStateLost) {
		return nil
	}
	reconciled, err := d.reconcileHosts(ctx)
	if err != nil {
		return err
	}
	for _, iid := range reconciled.RunningInstances {
		if iid == sb.HostID {
			if _, err := d.runSSMJSON(ctx, sb.HostID, buildStopCommand(handle)); err != nil {
				return err
			}
			break
		}
	}
	sb.State = string(SandboxStateStopped)
	if err := d.ledgerStore.Save(d.ledger); err != nil {
		return newErr(ErrDirect, err, "save ledger: %v", err)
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
