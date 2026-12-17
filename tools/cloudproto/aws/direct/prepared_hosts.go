package direct

import (
	"context"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/direct/eif"
	"github.com/aws/aws-sdk-go-v2/aws"
)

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

// PreparedHostStates reconciles owned EC2 inventory once and returns the present
// state of each attached prepared host without launching or terminating instances.
// Only hosts attached via AttachPreparedHosts are returned.
func (d *Direct) PreparedHostStates(ctx context.Context) (map[string]string, error) {
	if err := d.mu.lockContext(ctx); err != nil {
		return nil, err
	}
	defer d.mu.Unlock()
	if err := d.requireCreated(); err != nil {
		return nil, err
	}
	if d.fixedHosts == nil {
		return nil, newErr(ErrInvalid, nil, "prepared hosts have not been attached")
	}
	reconciled, err := d.reconcileHosts(ctx)
	if err != nil {
		return nil, err
	}
	states := make(map[string]string, len(d.fixedHosts))
	for id := range d.fixedHosts {
		states[id] = d.preparedHostStateLocked(reconciled, id)
	}
	return states, nil
}

func (d *Direct) preparedHostStateLocked(reconciled reconciledHosts, id string) string {
	inst, ok := reconciled.ByID[id]
	if !ok {
		return "unhealthy"
	}
	ec2State := instanceStateName(inst)
	switch ec2State {
	case "terminated":
		return "terminated"
	case "stopping", "stopped", "shutting-down":
		return ec2State
	case "running":
		if _, hasRT := d.ledger.HostRuntime[id]; !hasRT {
			return "unhealthy"
		}
		if aws.ToString(inst.VpcId) != d.network.VpcID || aws.ToString(inst.SubnetId) != d.network.HostSubnet {
			return "unhealthy"
		}
		return "ready"
	default:
		return "unhealthy"
	}
}
