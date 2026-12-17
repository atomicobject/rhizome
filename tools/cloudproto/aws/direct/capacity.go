package direct

import (
	"context"
	"sort"
)

func (d *Direct) activeSandboxesOnHost(hostID string) []*SandboxRecord {
	var out []*SandboxRecord
	for _, sb := range d.ledger.Sandboxes {
		if sb.HostID == hostID && (sb.State == string(SandboxStateStarting) || sb.State == string(SandboxStateRunning)) {
			out = append(out, sb)
		}
	}
	return out
}

func (d *Direct) hostCanAdmit(hostID string, memMiB, vcpuCount int) bool {
	rt, ok := d.ledger.HostRuntime[hostID]
	if !ok {
		return false
	}
	current := d.activeSandboxesOnHost(hostID)
	if len(current)+1 > rt.PCIESlots {
		return false
	}
	usedMem := 0
	usedVCPUs := 0
	for _, sb := range current {
		usedMem += sb.MemSizeMiB + ControlPageMiB + VsockDMBMiB
		usedVCPUs += sb.VCPUCount
	}
	neededMem := memMiB + ControlPageMiB + VsockDMBMiB
	if usedMem+neededMem > rt.MempoolMiB {
		return false
	}
	maxVCPUs := rt.CPUPoolTotal
	if d.cpuOvercommit {
		maxVCPUs = d.ledger.HostVCPUs * 5
	}
	return usedVCPUs+vcpuCount <= maxVCPUs
}

func (d *Direct) drainIdleHostsToFloor(ctx context.Context) error {
	reconciled, err := d.reconcileHosts(ctx)
	if err != nil {
		return err
	}
	excess := len(reconciled.ActiveInstances) - d.ledger.FloorCount
	if excess <= 0 {
		return nil
	}
	var toTerm []string
	for i := len(reconciled.ActiveInstances) - 1; i >= 0 && len(toTerm) < excess; i-- {
		iid := reconciled.ActiveInstances[i]
		if len(d.activeSandboxesOnHost(iid)) == 0 {
			toTerm = append(toTerm, iid)
		}
	}
	if len(toTerm) > 0 {
		if err := d.terminateAndWait(ctx, toTerm); err != nil {
			return err
		}
		_, err = d.reconcileHosts(ctx)
		return err
	}
	return nil
}

func (d *Direct) selectOrLaunchHost(ctx context.Context, reconciled reconciledHosts, memMiB, vcpuCount int, packFullest bool) (string, error) {
	running := make([]string, len(reconciled.RunningInstances))
	copy(running, reconciled.RunningInstances)
	if packFullest {
		sort.Slice(running, func(i, j int) bool {
			ci := len(d.activeSandboxesOnHost(running[i]))
			cj := len(d.activeSandboxesOnHost(running[j]))
			if ci != cj {
				return ci > cj
			}
			return running[i] < running[j]
		})
	}
	runningSet := make(map[string]bool, len(running))
	for _, iid := range running {
		runningSet[iid] = true
		if _, ok := d.ledger.HostRuntime[iid]; !ok {
			if _, err := d.waitForHostReady(ctx, iid); err != nil {
				return "", err
			}
		}
		if d.hostCanAdmit(iid, memMiB, vcpuCount) {
			return iid, nil
		}
	}
	for _, iid := range reconciled.ActiveInstances {
		if runningSet[iid] {
			continue
		}
		if _, err := d.waitForHostReady(ctx, iid); err != nil {
			return "", err
		}
		if d.hostCanAdmit(iid, memMiB, vcpuCount) {
			return iid, nil
		}
	}
	launched, err := d.launchOneHost(ctx)
	if err != nil {
		return "", err
	}
	if !d.hostCanAdmit(launched, memMiB, vcpuCount) {
		return "", newErr(ErrCapacity, nil, "newly launched host %s cannot admit sandbox (%d MiB, %d vCPU)", launched, memMiB, vcpuCount)
	}
	return launched, nil
}

func (d *Direct) Hosts(ctx context.Context) ([]string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	reconciled, err := d.reconcileHosts(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(reconciled.ActiveInstances))
	copy(out, reconciled.ActiveInstances)
	return out, nil
}

func (d *Direct) Floor(ctx context.Context, n int) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.requireCreated(); err != nil {
		return err
	}
	if n < 0 || n > MaxHosts {
		return newErr(ErrInvalid, nil, "floor count must be an integer between 0 and %d, got %d", MaxHosts, n)
	}
	d.ledger.FloorCount = n
	if err := d.ledgerStore.Save(d.ledger); err != nil {
		return newErr(ErrDirect, err, "save ledger: %v", err)
	}
	reconciled, err := d.reconcileHosts(ctx)
	if err != nil {
		return err
	}
	for len(reconciled.ActiveInstances) < n {
		if _, err := d.launchOneHost(ctx); err != nil {
			return err
		}
		reconciled, err = d.reconcileHosts(ctx)
		if err != nil {
			return err
		}
	}
	if len(reconciled.ActiveInstances) > n {
		return d.drainIdleHostsToFloor(ctx)
	}
	return nil
}
