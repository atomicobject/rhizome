package direct

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"math"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/direct/eif"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	ssmtypes "github.com/aws/aws-sdk-go-v2/service/ssm/types"
)

func randomHex(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func jsonInt64(m map[string]any, key string) (int64, bool) {
	v, ok := m[key]
	if !ok || v == nil {
		return 0, false
	}
	switch n := v.(type) {
	case float64:
		if math.Trunc(n) != n {
			return 0, false
		}
		return int64(n), true
	case int64:
		return n, true
	case int:
		return int64(n), true
	default:
		return 0, false
	}
}

func (d *Direct) waitForHostReady(ctx context.Context, instanceID string) (HostRuntimeInfo, error) {
	deadline := time.Now().Add(d.hostReadyTimeout)
	visibilityDelay := d.pollInterval
	for {
		if time.Now().After(deadline) {
			d.terminateFailedHost(ctx, instanceID)
			return HostRuntimeInfo{}, newErr(ErrPreflight, nil, "host %s timed out waiting for Nitro Sandbox boot-time mempool and readiness", instanceID)
		}
		descOut, err := d.ec2Client.DescribeInstances(ctx, &ec2.DescribeInstancesInput{
			InstanceIds: []string{instanceID},
		})
		if err != nil {
			if awsErrorCode(err) != "InvalidInstanceID.NotFound" {
				return HostRuntimeInfo{}, newErr(ErrDirect, err, "DescribeInstances(%s) failed: %v", instanceID, err)
			}
			rem := time.Until(deadline)
			delay := visibilityDelay
			if rem < delay {
				delay = rem
			}
			if sErr := sleepContext(ctx, delay); sErr != nil {
				return HostRuntimeInfo{}, sErr
			}
			visibilityDelay *= 2
			if visibilityDelay > 10*time.Second {
				visibilityDelay = 10 * time.Second
			}
			continue
		}

		state := ""
		for _, res := range descOut.Reservations {
			for _, inst := range res.Instances {
				if aws.ToString(inst.InstanceId) == instanceID {
					state = instanceStateName(inst)
				}
			}
		}
		if state == "shutting-down" || state == "terminated" || state == "stopping" || state == "stopped" {
			return HostRuntimeInfo{}, newErr(ErrPreflight, nil, "host %s entered unexpected state %q during bootstrap", instanceID, state)
		}
		if state != "running" {
			if sErr := sleepContext(ctx, d.pollInterval); sErr != nil {
				return HostRuntimeInfo{}, sErr
			}
			continue
		}

		infoOut, err := d.ssmClient.DescribeInstanceInformation(ctx, &ssm.DescribeInstanceInformationInput{
			Filters: []ssmtypes.InstanceInformationStringFilter{
				{Key: aws.String("InstanceIds"), Values: []string{instanceID}},
			},
		})
		if err != nil {
			return HostRuntimeInfo{}, newErr(ErrDirect, err, "DescribeInstanceInformation failed: %v", err)
		}
		online := false
		for _, item := range infoOut.InstanceInformationList {
			if aws.ToString(item.InstanceId) == instanceID && string(item.PingStatus) == "Online" {
				online = true
				break
			}
		}
		if !online {
			if sErr := sleepContext(ctx, d.pollInterval); sErr != nil {
				return HostRuntimeInfo{}, sErr
			}
			continue
		}

		ready, err := d.runSSMJSON(
			ctx,
			instanceID,
			`if [ -f /run/rhizome-direct/ready.json ]; then cat /run/rhizome-direct/ready.json; else echo '{"pending":true}'; fi`,
		)
		if err != nil {
			if ctx.Err() != nil {
				return HostRuntimeInfo{}, ctx.Err()
			}
			if sErr := sleepContext(ctx, d.pollInterval); sErr != nil {
				return HostRuntimeInfo{}, sErr
			}
			continue
		}
		if pending, _ := ready["pending"].(bool); pending {
			if sErr := sleepContext(ctx, d.pollInterval); sErr != nil {
				return HostRuntimeInfo{}, sErr
			}
			continue
		}
		if okVal, _ := ready["ok"].(bool); !okVal {
			limitation, _ := ready["error"].(string)
			if limitation == "" {
				limitation = "unknown Nitro Sandbox host preflight failure"
			}
			d.terminateFailedHost(ctx, instanceID)
			return HostRuntimeInfo{}, newErr(ErrPreflight, nil, "host %s failed Nitro Sandbox runtime preflight: %s", instanceID, limitation)
		}

		if elapsed, ok := jsonInt64(ready, "reboot_to_preflight_ms"); ok && d.emit != nil && elapsed >= 0 && elapsed <= int64(d.hostReadyTimeout/time.Millisecond) {
			d.emit("host_report", map[string]any{"reboot_to_preflight_ms": elapsed})
		}
		sfRaw, _ := jsonInt64(ready, "supported_flags")
		supportedFlags := uint32(sfRaw)
		baseRequired := uint32(eif.SandboxBaseMatchedFlags)
		if (supportedFlags & baseRequired) != baseRequired {
			d.terminateFailedHost(ctx, instanceID)
			return HostRuntimeInfo{}, newErr(ErrPreflight, nil, "host %s hypervisor flags 0x%04x lack Nitro Sandbox PCIe+Virtio support", instanceID, supportedFlags)
		}
		cpuOCSupported, _ := ready["cpu_overcommit_supported"].(bool)
		if d.cpuOvercommit && !cpuOCSupported {
			d.terminateFailedHost(ctx, instanceID)
			return HostRuntimeInfo{}, newErr(ErrPreflight, nil, "host %s hypervisor does not support NE_ENCLAVE_CPU_OVERCOMMIT_MODE (0x0800)", instanceID)
		}

		mempoolBytes, _ := jsonInt64(ready, "mempool_total_bytes")
		mempoolMiB := int(mempoolBytes / (1024 * 1024))
		minNeeded := d.guestMemMiB + ControlPageMiB + VsockDMBMiB
		if mempoolMiB < minNeeded {
			d.terminateFailedHost(ctx, instanceID)
			return HostRuntimeInfo{}, newErr(ErrPreflight, nil, "host %s active mempool %d MiB is below required %d MiB", instanceID, mempoolMiB, minNeeded)
		}

		cpuTotal := d.ledger.HostVCPUs - 1
		if cpuTotal < 1 {
			cpuTotal = 1
		}
		if v, ok := jsonInt64(ready, "cpu_pool_total"); ok {
			cpuTotal = int(v)
		}
		pcieSlots := BasePCIESlots
		if v, ok := jsonInt64(ready, "pcie_slots"); ok {
			pcieSlots = int(v)
		}
		if pcieSlots < 1 {
			pcieSlots = 1
		}

		rt := HostRuntimeInfo{
			InstanceID:             instanceID,
			MempoolMiB:             mempoolMiB,
			CPUPoolTotal:           cpuTotal,
			PCIESlots:              pcieSlots,
			SupportedFlags:         supportedFlags,
			CPUOvercommitSupported: cpuOCSupported,
		}
		d.ledger.HostRuntime[instanceID] = rt
		if err := d.ledgerStore.Save(d.ledger); err != nil {
			return HostRuntimeInfo{}, newErr(ErrDirect, err, "save ledger: %v", err)
		}
		return rt, nil
	}
}

func (d *Direct) launchOneHost(ctx context.Context) (string, error) {
	if err := d.requireCreated(); err != nil {
		return "", err
	}
	reconciled, err := d.reconcileHosts(ctx)
	if err != nil {
		return "", err
	}
	var record *PendingLaunchRecord
	if len(reconciled.UnresolvedDispatched) > 0 {
		record = reconciled.UnresolvedDispatched[0]
		if len(reconciled.CapInstances) >= MaxHosts {
			return "", newErr(ErrCapacity, nil, "direct host launch cap (%d) already occupied by %v", MaxHosts, reconciled.CapInstances)
		}
	} else {
		if len(reconciled.CapInstances) >= MaxHosts {
			return "", newErr(ErrCapacity, nil, "direct host launch cap (%d) reached; active or shutting-down hosts: %v", MaxHosts, reconciled.CapInstances)
		}
		d.ledger.LaunchSeq++
		suffix, err := randomHex(6)
		if err != nil {
			return "", newErr(ErrDirect, err, "generate launch token: %v", err)
		}
		token := fmt.Sprintf("%s-h%03d-%s", d.run, d.ledger.LaunchSeq, suffix)
		record = &PendingLaunchRecord{
			ClientToken:           token,
			AvailabilityZone:      d.ledger.AvailabilityZone,
			SubnetID:              d.network.HostSubnet,
			InstanceType:          d.ledger.InstanceType,
			ImageID:               d.ledger.HostAMIID,
			LaunchTemplateID:      d.ledger.LaunchTemplateID,
			LaunchTemplateVersion: d.ledger.LaunchTemplateVersion,
			CreatedAtUTC:          time.Now().UTC().Format(time.RFC3339Nano),
			InstanceID:            nil,
			Status:                "dispatched",
		}
		d.ledger.Launches[token] = record
		if err := d.ledgerStore.Save(d.ledger); err != nil {
			return "", newErr(ErrDirect, err, "persist launch token: %v", err)
		}
	}

	runOut, err := d.ec2Client.RunInstances(ctx, &ec2.RunInstancesInput{
		ClientToken: aws.String(record.ClientToken),
		MinCount:    aws.Int32(1),
		MaxCount:    aws.Int32(1),
		LaunchTemplate: &ec2types.LaunchTemplateSpecification{
			LaunchTemplateId: aws.String(record.LaunchTemplateID),
			Version:          aws.String(record.LaunchTemplateVersion),
		},
		Placement: &ec2types.Placement{
			AvailabilityZone: aws.String(record.AvailabilityZone),
		},
	})
	if err != nil {
		code := awsErrorCode(err)
		status := awsHTTPStatus(err)
		if terminalLaunchErrorCodes[code] || (status >= 400 && status < 500 && code != "RequestExpired") {
			_, _ = d.reconcileHosts(ctx)
			if record.InstanceID == nil {
				record.Status = "failed"
				_ = d.ledgerStore.Save(d.ledger)
			} else {
				if _, wErr := d.waitForHostReady(ctx, *record.InstanceID); wErr != nil {
					return "", wErr
				}
				return *record.InstanceID, nil
			}
			if capacityLaunchErrorCodes[code] {
				return "", newErr(ErrCapacity, err, "EC2 RunInstances refused (%s): %v", code, err)
			}
			return "", newErr(ErrPreflight, err, "EC2 RunInstances refused (%s): %v", code, err)
		}
		return "", newErr(ErrDirect, err, "EC2 RunInstances response lost for persisted ClientToken %s: %v", record.ClientToken, err)
	}
	if len(runOut.Instances) == 0 {
		return "", newErr(ErrDirect, nil, "EC2 RunInstances returned no instances for ClientToken %s", record.ClientToken)
	}
	iid := aws.ToString(runOut.Instances[0].InstanceId)
	idCopy := iid
	record.InstanceID = &idCopy
	record.Status = "confirmed"
	if err := d.ledgerStore.Save(d.ledger); err != nil {
		return "", newErr(ErrDirect, err, "save ledger: %v", err)
	}
	if _, err := d.waitForHostReady(ctx, iid); err != nil {
		return "", err
	}
	return iid, nil
}
