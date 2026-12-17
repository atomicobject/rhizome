package direct

import "github.com/atomicobject/rhizome/tools/cloudproto/aws/direct/eif"

// AttachPreparedHosts restricts StartPooled and Stop to a provisioned pool.
// The runtime must never launch a host, rerun destructive preflight, or drain the floor.
func (d *Direct) AttachPreparedHosts(ids []string) (map[string]HostRuntimeInfo, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.requireCreated(); err != nil {
		return nil, err
	}
	l := d.ledger
	if l.Run != d.run || l.Region != d.region || l.Bucket != d.bucket || l.StackName != d.stackName ||
		l.PreparedPool == nil || l.PreparedPool.MatchedFlags != eif.MatchedFlagsForSandbox(d.cpuOvercommit) {
		return nil, newErr(ErrInvalid, nil, "prepared pool ledger does not match runtime")
	}
	if d.fixedHosts != nil || len(ids) < 1 || len(ids) > MaxHosts {
		return nil, newErr(ErrInvalid, nil, "invalid prepared host inventory")
	}
	hosts := make(map[string]HostRuntimeInfo, len(ids))
	for _, id := range ids {
		rt, ok := l.HostRuntime[id]
		if !ok || id == "" || rt.InstanceID != id || len(d.activeSandboxesOnHost(id)) != 0 {
			return nil, newErr(ErrInvalid, nil, "host %q must be prepared and empty", id)
		}
		if d.cpuOvercommit {
			if !rt.CPUOvercommitSupported {
				return nil, newErr(ErrInvalid, nil, "host %q lacks CPU overcommit", id)
			}
			rt.CPUPoolTotal = l.HostVCPUs * 5
		}
		hosts[id] = rt
	}
	d.fixedHosts = make(map[string]bool, len(hosts))
	for id := range hosts {
		d.fixedHosts[id] = true
	}
	return hosts, nil
}
