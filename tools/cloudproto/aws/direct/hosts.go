package direct

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

type reconciledHosts struct {
	ByID                 map[string]ec2types.Instance
	ActiveInstances      []string
	RunningInstances     []string
	CapInstances         []string
	UnresolvedDispatched []*PendingLaunchRecord
}

func instanceTags(inst ec2types.Instance) map[string]string {
	tags := make(map[string]string, len(inst.Tags))
	for _, t := range inst.Tags {
		tags[aws.ToString(t.Key)] = aws.ToString(t.Value)
	}
	return tags
}

func instanceStateName(inst ec2types.Instance) string {
	if inst.State == nil {
		return ""
	}
	return string(inst.State.Name)
}

func (d *Direct) describeOwnedInstances(ctx context.Context) ([]ec2types.Instance, error) {
	var instances []ec2types.Instance
	var nextToken *string
	for {
		out, err := d.ec2Client.DescribeInstances(ctx, &ec2.DescribeInstancesInput{
			Filters: []ec2types.Filter{
				{Name: aws.String("tag:RunId"), Values: []string{d.run}},
			},
			NextToken: nextToken,
		})
		if err != nil {
			return nil, newErr(ErrDirect, err, "DescribeInstances failed: %v", err)
		}
		for _, res := range out.Reservations {
			for _, inst := range res.Instances {
				tags := instanceTags(inst)
				if tags["RunId"] != d.run {
					continue
				}
				token := aws.ToString(inst.ClientToken)
				_, knownToken := d.ledger.Launches[token]
				isDirect := tags["RhizomeComponent"] == "direct-host" ||
					strings.HasPrefix(tags["Name"], d.run+"-direct") ||
					knownToken
				if isDirect {
					instances = append(instances, inst)
				}
			}
		}
		if out.NextToken == nil || *out.NextToken == "" {
			break
		}
		nextToken = out.NextToken
	}
	return instances, nil
}

func (d *Direct) reconcileHosts(ctx context.Context) (reconciledHosts, error) {
	owned, err := d.describeOwnedInstances(ctx)
	if err != nil {
		return reconciledHosts{}, err
	}
	byID := make(map[string]ec2types.Instance, len(owned))
	seenTokens := make(map[string]bool)
	dirty := false
	for _, inst := range owned {
		iid := aws.ToString(inst.InstanceId)
		byID[iid] = inst
		state := instanceStateName(inst)
		token := aws.ToString(inst.ClientToken)
		if token != "" {
			seenTokens[token] = true
		}
		if rec, ok := d.ledger.Launches[token]; ok {
			newStatus := "confirmed"
			if state == "terminated" {
				newStatus = "terminated"
			}
			if rec.InstanceID == nil || *rec.InstanceID != iid || rec.Status != newStatus {
				idCopy := iid
				rec.InstanceID = &idCopy
				rec.Status = newStatus
				dirty = true
			}
		} else if state != "terminated" && (d.fixedHosts == nil || d.fixedHosts[iid]) {
			adoptedToken := token
			if adoptedToken == "" {
				adoptedToken = "adopted-" + iid
			}
			if _, exists := d.ledger.Launches[adoptedToken]; !exists {
				az := d.ledger.AvailabilityZone
				if inst.Placement != nil && aws.ToString(inst.Placement.AvailabilityZone) != "" {
					az = aws.ToString(inst.Placement.AvailabilityZone)
				}
				subnet := aws.ToString(inst.SubnetId)
				if subnet == "" {
					subnet = d.network.HostSubnet
				}
				instType := string(inst.InstanceType)
				if instType == "" {
					instType = d.ledger.InstanceType
				}
				imgID := aws.ToString(inst.ImageId)
				if imgID == "" {
					imgID = d.ledger.HostAMIID
				}
				idCopy := iid
				d.ledger.Launches[adoptedToken] = &PendingLaunchRecord{
					ClientToken:           adoptedToken,
					AvailabilityZone:      az,
					SubnetID:              subnet,
					InstanceType:          instType,
					ImageID:               imgID,
					LaunchTemplateID:      d.ledger.LaunchTemplateID,
					LaunchTemplateVersion: d.ledger.LaunchTemplateVersion,
					CreatedAtUTC:          time.Now().UTC().Format(time.RFC3339Nano),
					InstanceID:            &idCopy,
					Status:                "confirmed",
				}
				dirty = true
			}
		}
	}

	for _, rec := range d.ledger.Launches {
		if rec.InstanceID != nil {
			if inst, ok := byID[*rec.InstanceID]; ok && instanceStateName(inst) == "terminated" && rec.Status != "terminated" {
				rec.Status = "terminated"
				dirty = true
			}
		}
	}

	var activeIDs, runningIDs, capIDs []string
	for iid, inst := range byID {
		st := instanceStateName(inst)
		if activeEC2States[st] {
			activeIDs = append(activeIDs, iid)
		}
		if st == "running" {
			runningIDs = append(runningIDs, iid)
		}
		if capEC2States[st] {
			capIDs = append(capIDs, iid)
		}
	}
	sort.Strings(activeIDs)
	sort.Strings(runningIDs)
	sort.Strings(capIDs)

	var unresolved []*PendingLaunchRecord
	launchKeys := make([]string, 0, len(d.ledger.Launches))
	for k := range d.ledger.Launches {
		launchKeys = append(launchKeys, k)
	}
	sort.Strings(launchKeys)
	for _, k := range launchKeys {
		rec := d.ledger.Launches[k]
		if rec.Status == "dispatched" && rec.InstanceID == nil && !seenTokens[rec.ClientToken] {
			unresolved = append(unresolved, rec)
		}
	}

	if len(capIDs) > MaxHosts {
		_ = d.ledgerStore.Save(d.ledger)
		return reconciledHosts{}, newErr(ErrCapacity, nil, "unexpected owned direct host count %d exceeds cap %d: %v", len(capIDs), MaxHosts, capIDs)
	}

	for _, sb := range d.ledger.Sandboxes {
		if sb.State == string(SandboxStateStarting) || sb.State == string(SandboxStateRunning) {
			inst, ok := byID[sb.HostID]
			st := "terminated"
			if ok {
				st = instanceStateName(inst)
			}
			// A missing tag match cannot prove a VM stopped. A delayed
			// command can still run after an instance restarts.
			if sb.State == string(SandboxStateStarting) && (!ok || st != "terminated") {
				continue
			}
			if d.fixedHosts[sb.HostID] && (!ok || (st != "terminated" && st != "stopped")) {
				continue
			}
			if !activeEC2States[st] {
				sb.State = string(SandboxStateLost)
				dirty = true
			}
		}
	}

	for iid := range d.ledger.HostRuntime {
		// The ledger records the original provisioned capacity.
		// Keep the original attachment across restarts. PreparedHostStates
		// and StartPooled both require fresh EC2 evidence before admission.
		if d.fixedHosts[iid] {
			continue
		}
		inst, ok := byID[iid]
		if !ok || !activeEC2States[instanceStateName(inst)] {
			delete(d.ledger.HostRuntime, iid)
			dirty = true
		}
	}

	shouldSave := dirty
	if d.fixedHosts == nil {
		shouldSave = d.ledger.Created || len(d.ledger.Launches) > 0 || len(d.ledger.Sandboxes) > 0
	}
	if shouldSave {
		if err := d.ledgerStore.Save(d.ledger); err != nil {
			return reconciledHosts{}, newErr(ErrDirect, err, "save ledger: %v", err)
		}
	}

	return reconciledHosts{
		ByID:                 byID,
		ActiveInstances:      activeIDs,
		RunningInstances:     runningIDs,
		CapInstances:         capIDs,
		UnresolvedDispatched: unresolved,
	}, nil
}

func (d *Direct) terminateFailedHost(ctx context.Context, instanceID string) {
	_ = d.terminateAndWait(ctx, []string{instanceID})
	_, _ = d.reconcileHosts(ctx)
}

func (d *Direct) terminateAndWait(ctx context.Context, instanceIDs []string) error {
	if len(instanceIDs) == 0 {
		return nil
	}
	ownedList, err := d.describeOwnedInstances(ctx)
	if err != nil {
		return err
	}
	ownedSet := make(map[string]bool, len(ownedList))
	for _, inst := range ownedList {
		ownedSet[aws.ToString(inst.InstanceId)] = true
	}
	var unauthorized []string
	for _, iid := range instanceIDs {
		if !ownedSet[iid] {
			unauthorized = append(unauthorized, iid)
		}
	}
	if len(unauthorized) > 0 {
		return newErr(ErrDirect, nil, "refusing to terminate non-owned instances: %v", unauthorized)
	}
	if _, err := d.ec2Client.TerminateInstances(ctx, &ec2.TerminateInstancesInput{
		InstanceIds: instanceIDs,
	}); err != nil {
		return newErr(ErrDirect, err, "TerminateInstances failed: %v", err)
	}

	deadline := time.Now().Add(d.terminateTimeout)
	pending := make(map[string]bool, len(instanceIDs))
	for _, iid := range instanceIDs {
		pending[iid] = true
	}
	for len(pending) > 0 {
		ownedNow, err := d.describeOwnedInstances(ctx)
		if err != nil {
			return err
		}
		stateByID := make(map[string]string, len(ownedNow))
		for _, inst := range ownedNow {
			stateByID[aws.ToString(inst.InstanceId)] = instanceStateName(inst)
		}
		for iid := range pending {
			st, exists := stateByID[iid]
			if !exists || st == "terminated" {
				delete(pending, iid)
			}
		}
		if len(pending) == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			rem := make([]string, 0, len(pending))
			for iid := range pending {
				rem = append(rem, iid)
			}
			sort.Strings(rem)
			return newErr(ErrCleanup, nil, "timed out waiting for EC2 termination of %v", rem)
		}
		if err := sleepContext(ctx, d.pollInterval); err != nil {
			return err
		}
	}
	return nil
}
