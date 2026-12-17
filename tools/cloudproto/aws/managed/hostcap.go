package managed

import (
	"context"
	"net/netip"
	"sort"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
)

func (m *Managed) reconcileHostSubnetCap(ctx context.Context, allowExistingHosts bool) (HostCapState, error) {
	subResp, err := m.ec2.DescribeSubnets(ctx, &ec2.DescribeSubnetsInput{
		SubnetIds: []string{m.network.HostSubnet, m.network.TaskSubnet},
	})
	if err != nil {
		return HostCapState{}, wrapf(ErrHostCap, err, "describe subnets")
	}
	byID := make(map[string]ec2types.Subnet, len(subResp.Subnets))
	for _, s := range subResp.Subnets {
		byID[aws.ToString(s.SubnetId)] = s
	}
	hostSub, ok := byID[m.network.HostSubnet]
	if !ok {
		return HostCapState{}, errf(ErrHostCap, "HostSubnet %s not found", m.network.HostSubnet)
	}
	taskSub, ok := byID[m.network.TaskSubnet]
	if !ok {
		return HostCapState{}, errf(ErrHostCap, "TaskSubnet %s not found", m.network.TaskSubnet)
	}

	for _, pair := range []struct {
		label string
		sub   ec2types.Subnet
	}{
		{"HostSubnet", hostSub},
		{"TaskSubnet", taskSub},
	} {
		if aws.ToString(pair.sub.VpcId) != m.network.VpcID {
			return HostCapState{}, errf(
				ErrHostCap,
				"%s %s belongs to VPC %q, expected %q",
				pair.label, aws.ToString(pair.sub.SubnetId), aws.ToString(pair.sub.VpcId), m.network.VpcID,
			)
		}
		if pair.sub.State != ec2types.SubnetStateAvailable {
			return HostCapState{}, errf(
				ErrHostCap,
				"%s %s is not available (state=%q)",
				pair.label, aws.ToString(pair.sub.SubnetId), string(pair.sub.State),
			)
		}
	}

	if len(hostSub.Ipv6CidrBlockAssociationSet) > 0 || aws.ToBool(hostSub.AssignIpv6AddressOnCreation) {
		return HostCapState{}, errf(ErrHostCap, "HostSubnet %s must be IPv4-only", m.network.HostSubnet)
	}
	cidr := aws.ToString(hostSub.CidrBlock)
	prefix, err := netip.ParsePrefix(cidr)
	if err != nil || !prefix.Addr().Is4() || prefix.Masked() != prefix {
		return HostCapState{}, errf(ErrHostCap, "HostSubnet has invalid IPv4 CIDR %q", cidr)
	}
	if prefix.Bits() != HostCapPrefixLen {
		return HostCapState{}, errf(ErrHostCap, "HostSubnet must be IPv4 /%d, got %s", HostCapPrefixLen, cidr)
	}

	hostAZ := aws.ToString(hostSub.AvailabilityZone)
	taskAZ := aws.ToString(taskSub.AvailabilityZone)
	if hostAZ == "" || hostAZ != taskAZ {
		return HostCapState{}, errf(
			ErrHostCap,
			"TaskSubnet AZ (%q) must match HostSubnet AZ (%q) for awsvpc ENI attachment",
			taskAZ, hostAZ,
		)
	}
	taskFreeIPs := int(aws.ToInt32(taskSub.AvailableIpAddressCount))
	if taskFreeIPs < MinTaskSubnetIPs {
		return HostCapState{}, errf(
			ErrHostCap,
			"TaskSubnet %s has only %d free IPs; need >= %d",
			m.network.TaskSubnet, taskFreeIPs, MinTaskSubnetIPs,
		)
	}

	sgResp, err := m.ec2.DescribeSecurityGroups(ctx, &ec2.DescribeSecurityGroupsInput{
		GroupIds: []string{m.network.SecurityGroup},
	})
	if err != nil {
		return HostCapState{}, wrapf(ErrHostCap, err, "describe security group %s", m.network.SecurityGroup)
	}
	if len(sgResp.SecurityGroups) != 1 || aws.ToString(sgResp.SecurityGroups[0].VpcId) != m.network.VpcID {
		return HostCapState{}, errf(ErrHostCap, "SecurityGroup %s missing or outside VPC %s", m.network.SecurityGroup, m.network.VpcID)
	}

	liveHosts := make(map[string]struct{})
	if allowExistingHosts {
		hosts, err := m.Hosts(ctx)
		if err != nil {
			return HostCapState{}, err
		}
		for _, id := range hosts {
			liveHosts[id] = struct{}{}
		}
	}
	return m.verifyHostSubnetCapInvariants(ctx, hostAZ, cidr, allowExistingHosts, liveHosts)
}

func (m *Managed) listSubnetENIs(ctx context.Context, subnetID string) ([]ec2types.NetworkInterface, error) {
	var enis []ec2types.NetworkInterface
	var nextToken *string
	for {
		resp, err := m.ec2.DescribeNetworkInterfaces(ctx, &ec2.DescribeNetworkInterfacesInput{
			IncludeManagedResources: aws.Bool(true),
			Filters:                 []ec2types.Filter{{Name: aws.String("subnet-id"), Values: []string{subnetID}}},
			NextToken:               nextToken,
		})
		if err != nil {
			return nil, wrapf(ErrHostCap, err, "describe network interfaces in %s", subnetID)
		}
		enis = append(enis, resp.NetworkInterfaces...)
		if aws.ToString(resp.NextToken) == "" {
			break
		}
		nextToken = resp.NextToken
	}
	return enis, nil
}

func (m *Managed) classifyHostSubnetENIs(
	ctx context.Context,
	allowExistingHosts bool,
	liveHostIDs map[string]struct{},
) ([]ec2types.NetworkInterface, []ec2types.NetworkInterface, error) {
	enis, err := m.listSubnetENIs(ctx, m.network.HostSubnet)
	if err != nil {
		return nil, nil, err
	}
	type attachedEntry struct {
		eni        ec2types.NetworkInterface
		instanceID string
	}
	var reservationENIs []ec2types.NetworkInterface
	var ownedHostENIs []ec2types.NetworkInterface
	var unknownAttached []attachedEntry

	for _, eni := range enis {
		tags := ec2TagsToMap(eni.TagSet)
		eniID := aws.ToString(eni.NetworkInterfaceId)
		if eniID == "" {
			eniID = "<unknown>"
		}
		attachedID := ""
		if eni.Attachment != nil {
			attachedID = aws.ToString(eni.Attachment.InstanceId)
		}
		_, knownHost := liveHostIDs[attachedID]

		switch {
		case tags["RunId"] == m.run && tags["Purpose"] == HostCapPurposeTag:
			if eni.Status != ec2types.NetworkInterfaceStatusAvailable || eni.Attachment != nil {
				return nil, nil, errf(
					ErrHostCap,
					"reservation ENI %s must remain detached/available, got status=%q",
					eniID, string(eni.Status),
				)
			}
			reservationENIs = append(reservationENIs, eni)
		case allowExistingHosts && (tags["RunId"] == m.run || (attachedID != "" && knownHost)):
			ownedHostENIs = append(ownedHostENIs, eni)
		case allowExistingHosts && attachedID != "":
			unknownAttached = append(unknownAttached, attachedEntry{eni: eni, instanceID: attachedID})
		default:
			return nil, nil, errf(
				ErrHostCap,
				"unexpected ENI %s in dedicated HostSubnet %s (tags=%v, status=%q)",
				eniID, m.network.HostSubnet, tags, string(eni.Status),
			)
		}
	}

	if len(unknownAttached) > 0 {
		idSet := make(map[string]struct{}, len(unknownAttached))
		for _, item := range unknownAttached {
			idSet[item.instanceID] = struct{}{}
		}
		instIDs := sortedKeys(idSet)
		ownedInsts, err := m.findRunOwnedEC2Instances(ctx, instIDs)
		if err != nil {
			return nil, nil, err
		}
		for _, item := range unknownAttached {
			if _, ok := ownedInsts[item.instanceID]; ok {
				ownedHostENIs = append(ownedHostENIs, item.eni)
				continue
			}
			eniID := aws.ToString(item.eni.NetworkInterfaceId)
			if eniID == "" {
				eniID = "<unknown>"
			}
			return nil, nil, errf(
				ErrHostCap,
				"unexpected ENI %s attached to non-run instance %s in dedicated HostSubnet %s",
				eniID, item.instanceID, m.network.HostSubnet,
			)
		}
	}

	return reservationENIs, ownedHostENIs, nil
}

func (m *Managed) findRunOwnedEC2Instances(ctx context.Context, instanceIDs []string) (map[string]struct{}, error) {
	owned := make(map[string]struct{})
	if len(instanceIDs) == 0 {
		return owned, nil
	}
	resp, err := m.ec2.DescribeInstances(ctx, &ec2.DescribeInstancesInput{
		InstanceIds:             instanceIDs,
		IncludeManagedResources: aws.Bool(true),
	})
	if err != nil {
		return nil, wrapf(ErrHostCap, err, "describe EC2 instances")
	}
	for _, res := range resp.Reservations {
		for _, inst := range res.Instances {
			tags := ec2TagsToMap(inst.Tags)
			id := aws.ToString(inst.InstanceId)
			if tags["RunId"] == m.run && id != "" {
				owned[id] = struct{}{}
			}
		}
	}
	return owned, nil
}

func (m *Managed) verifyHostSubnetCapInvariants(
	ctx context.Context,
	availabilityZone, cidrBlock string,
	allowExistingHosts bool,
	liveHostIDs map[string]struct{},
) (HostCapState, error) {
	reservationENIs, ownedHostENIs, err := m.classifyHostSubnetENIs(ctx, allowExistingHosts, liveHostIDs)
	if err != nil {
		return HostCapState{}, err
	}
	if len(reservationENIs) != HostCapReservationCount {
		return HostCapState{}, errf(
			ErrHostCap,
			"expected exactly %d detached reservation ENIs in %s, found %d",
			HostCapReservationCount, m.network.HostSubnet, len(reservationENIs),
		)
	}
	if len(ownedHostENIs) > HostCapMaxHosts {
		return HostCapState{}, errf(
			ErrHostCap,
			"found %d host ENIs in %s, exceeding max %d",
			len(ownedHostENIs), m.network.HostSubnet, HostCapMaxHosts,
		)
	}
	subResp, err := m.ec2.DescribeSubnets(ctx, &ec2.DescribeSubnetsInput{
		SubnetIds: []string{m.network.HostSubnet},
	})
	if err != nil {
		return HostCapState{}, wrapf(ErrHostCap, err, "re-describe HostSubnet %s", m.network.HostSubnet)
	}
	if len(subResp.Subnets) != 1 {
		return HostCapState{}, errf(ErrHostCap, "failed to re-describe HostSubnet %s", m.network.HostSubnet)
	}
	avail := -1
	if subResp.Subnets[0].AvailableIpAddressCount != nil {
		avail = int(*subResp.Subnets[0].AvailableIpAddressCount)
	}
	totalSlots := avail + len(ownedHostENIs)
	if avail < 0 || avail > HostCapMaxHosts || totalSlots != HostCapMaxHosts {
		return HostCapState{}, errf(
			ErrHostCap,
			"HostSubnet %s cap invariant unmet: available_ips=%d, owned_host_enis=%d, expected sum %d",
			m.network.HostSubnet, avail, len(ownedHostENIs), HostCapMaxHosts,
		)
	}
	eniIDs := make([]string, 0, len(reservationENIs))
	for _, e := range reservationENIs {
		eniIDs = append(eniIDs, aws.ToString(e.NetworkInterfaceId))
	}
	sort.Strings(eniIDs)
	return HostCapState{
		HostSubnetID:      m.network.HostSubnet,
		AvailabilityZone:  availabilityZone,
		CIDRBlock:         cidrBlock,
		ReservationENIIDs: eniIDs,
		AvailableIPs:      avail,
	}, nil
}

func (m *Managed) assertHostLimits(ctx context.Context) error {
	liveHosts, err := m.Hosts(ctx)
	if err != nil {
		return err
	}
	if len(liveHosts) > HostCapMaxHosts {
		return errf(
			ErrHostCap,
			"observed %d managed hosts in cluster %s (%v), exceeding cap of %d",
			len(liveHosts), m.clusterName, liveHosts, HostCapMaxHosts,
		)
	}
	subResp, err := m.ec2.DescribeSubnets(ctx, &ec2.DescribeSubnetsInput{
		SubnetIds: []string{m.network.HostSubnet},
	})
	if err != nil {
		return wrapf(ErrHostCap, err, "describe HostSubnet %s", m.network.HostSubnet)
	}
	if len(subResp.Subnets) != 1 {
		return errf(ErrHostCap, "HostSubnet %s not found", m.network.HostSubnet)
	}
	liveSet := make(map[string]struct{}, len(liveHosts))
	for _, id := range liveHosts {
		liveSet[id] = struct{}{}
	}
	hostSub := subResp.Subnets[0]
	_, err = m.verifyHostSubnetCapInvariants(
		ctx,
		aws.ToString(hostSub.AvailabilityZone),
		aws.ToString(hostSub.CidrBlock),
		true,
		liveSet,
	)
	return err
}
