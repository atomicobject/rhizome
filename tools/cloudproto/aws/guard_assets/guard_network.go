package guard

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

func (g *Guard) Create(ctx context.Context) error {
	_, err := g.CreateWithReport(ctx)
	return err
}

func (g *Guard) CreateWithReport(ctx context.Context) (*CreatedInfrastructure, error) {
	if _, err := g.VerifyAccount(ctx); err != nil {
		return nil, err
	}
	info, err := g.requireInstalledGuard(ctx)
	if err != nil {
		return nil, err
	}
	az, err := g.resolveAvailabilityZone(ctx)
	if err != nil {
		return nil, err
	}
	expiresAt := info.DeadlineUTC
	if expiresAt == "" {
		expiresAt = FormatUTC(g.clock().UTC().Add(g.ttl))
	}
	nstack := NetworkStackName(g.run)
	outputs, err := g.ensureStack(
		ctx,
		nstack,
		"network_stack.json",
		map[string]string{
			"RunId":            g.run,
			"AccountId":        g.account,
			"AvailabilityZone": az,
			"ExpiresAt":        expiresAt,
		},
		baseCFNTags(g.run, nstack, expiresAt, "", ""),
		nil,
	)
	if err != nil {
		return nil, err
	}

	bucketName := outputs["BucketName"]
	if err := g.verifyBucketInvariants(ctx, bucketName); err != nil {
		return nil, err
	}
	networkMap, details, err := g.verifyNetworkInvariants(ctx, outputs)
	if err != nil {
		return nil, err
	}

	g.bucket = bucketName
	g.network = networkMap
	g.networkDetails = &details
	created := &CreatedInfrastructure{
		Bucket:  bucketName,
		Network: cloneStringMap(networkMap),
		Details: details,
	}
	g.created = created
	return g.Created(), nil
}

func (g *Guard) verifyBucketInvariants(ctx context.Context, bucketName string) error {
	pabOut, err := g.clients.S3.GetPublicAccessBlock(ctx, &s3.GetPublicAccessBlockInput{
		Bucket:              aws.String(bucketName),
		ExpectedBucketOwner: aws.String(g.account),
	})
	if err != nil {
		return wrapGuardError(ErrNetworkInvariant, fmt.Sprintf("failed to verify PublicAccessBlock on bucket %s", bucketName), err)
	}
	cfg := pabOut.PublicAccessBlockConfiguration
	var missing []string
	if cfg == nil || !aws.ToBool(cfg.BlockPublicAcls) {
		missing = append(missing, "BlockPublicAcls")
	}
	if cfg == nil || !aws.ToBool(cfg.IgnorePublicAcls) {
		missing = append(missing, "IgnorePublicAcls")
	}
	if cfg == nil || !aws.ToBool(cfg.BlockPublicPolicy) {
		missing = append(missing, "BlockPublicPolicy")
	}
	if cfg == nil || !aws.ToBool(cfg.RestrictPublicBuckets) {
		missing = append(missing, "RestrictPublicBuckets")
	}
	if len(missing) > 0 {
		return newTypedError(ErrNetworkInvariant, fmt.Sprintf("bucket %s must block all public access; disabled: %s", bucketName, strings.Join(missing, ", ")))
	}

	tagOut, err := g.clients.S3.GetBucketTagging(ctx, &s3.GetBucketTaggingInput{
		Bucket:              aws.String(bucketName),
		ExpectedBucketOwner: aws.String(g.account),
	})
	if err != nil {
		return wrapGuardError(ErrNetworkInvariant, fmt.Sprintf("failed to verify tags on bucket %s", bucketName), err)
	}
	if tagsFromS3(tagOut.TagSet)[RunTagKey] != g.run {
		return newTypedError(ErrNetworkInvariant, fmt.Sprintf("bucket %s missing tag %s=%s", bucketName, RunTagKey, g.run))
	}
	return nil
}

func (g *Guard) verifyNetworkInvariants(ctx context.Context, outputs map[string]string) (map[string]string, NetworkDetails, error) {
	vpcID := outputs["VpcId"]
	hostSubnetID := outputs["HostSubnet"]
	taskSubnetID := outputs["TaskSubnet"]
	publicSubnetID := outputs["PublicSubnet"]
	sgID := outputs["SecurityGroup"]
	natGWID := outputs["NatGatewayId"]
	natEIPID := outputs["NatEipAllocationId"]
	s3EPID := outputs["S3EndpointId"]
	az := outputs["AvailabilityZone"]

	if hostSubnetID == taskSubnetID {
		return nil, NetworkDetails{}, newTypedError(ErrNetworkInvariant, "HostSubnet and TaskSubnet must be distinct private subnets")
	}

	vpcOut, err := g.clients.EC2.DescribeVpcs(ctx, &ec2.DescribeVpcsInput{VpcIds: []string{vpcID}})
	if err != nil {
		return nil, NetworkDetails{}, err
	}
	if len(vpcOut.Vpcs) == 0 {
		return nil, NetworkDetails{}, newTypedError(ErrNetworkInvariant, fmt.Sprintf("VPC %s not found", vpcID))
	}
	if tagsFromEC2(vpcOut.Vpcs[0].Tags)[RunTagKey] != g.run {
		return nil, NetworkDetails{}, newTypedError(ErrNetworkInvariant, fmt.Sprintf("VPC %s missing tag %s=%s", vpcID, RunTagKey, g.run))
	}

	subOut, err := g.clients.EC2.DescribeSubnets(ctx, &ec2.DescribeSubnetsInput{
		Filters: []ec2types.Filter{{Name: aws.String("vpc-id"), Values: []string{vpcID}}},
	})
	if err != nil {
		return nil, NetworkDetails{}, err
	}
	expectedSubnets := map[string]struct{}{hostSubnetID: {}, taskSubnetID: {}, publicSubnetID: {}}
	subnetsByID := make(map[string]ec2types.Subnet, len(subOut.Subnets))
	for _, s := range subOut.Subnets {
		subnetsByID[aws.ToString(s.SubnetId)] = s
	}
	if len(subnetsByID) != len(expectedSubnets) {
		return nil, NetworkDetails{}, newTypedError(ErrNetworkInvariant, fmt.Sprintf("VPC %s must contain only HostSubnet, TaskSubnet, and PublicSubnet", vpcID))
	}
	for id := range expectedSubnets {
		if _, ok := subnetsByID[id]; !ok {
			return nil, NetworkDetails{}, newTypedError(ErrNetworkInvariant, fmt.Sprintf("VPC %s missing expected subnet %s", vpcID, id))
		}
	}

	hostSub := subnetsByID[hostSubnetID]
	taskSub := subnetsByID[taskSubnetID]
	pubSub := subnetsByID[publicSubnetID]
	for _, entry := range []struct {
		label string
		sub   ec2types.Subnet
	}{
		{"HostSubnet", hostSub},
		{"TaskSubnet", taskSub},
		{"PublicSubnet", pubSub},
	} {
		if aws.ToString(entry.sub.AvailabilityZone) != az {
			return nil, NetworkDetails{}, newTypedError(ErrNetworkInvariant, fmt.Sprintf("%s AZ %q does not match single AZ %q", entry.label, aws.ToString(entry.sub.AvailabilityZone), az))
		}
		if aws.ToBool(entry.sub.MapPublicIpOnLaunch) {
			return nil, NetworkDetails{}, newTypedError(ErrNetworkInvariant, fmt.Sprintf("%s must have MapPublicIpOnLaunch=false", entry.label))
		}
	}

	hostCIDR := aws.ToString(hostSub.CidrBlock)
	if !strings.HasSuffix(hostCIDR, "/28") {
		return nil, NetworkDetails{}, newTypedError(ErrNetworkInvariant, fmt.Sprintf("HostSubnet CIDR must be /28, got %q", hostCIDR))
	}
	if aws.ToBool(hostSub.AssignIpv6AddressOnCreation) || len(hostSub.Ipv6CidrBlockAssociationSet) > 0 {
		return nil, NetworkDetails{}, newTypedError(ErrNetworkInvariant, "HostSubnet must be IPv4-only")
	}

	eniOut, err := g.clients.EC2.DescribeNetworkInterfaces(ctx, &ec2.DescribeNetworkInterfacesInput{
		IncludeManagedResources: aws.Bool(true),
		Filters:                 []ec2types.Filter{{Name: aws.String("subnet-id"), Values: []string{hostSubnetID}}},
	})
	if err != nil {
		return nil, NetworkDetails{}, err
	}
	var reservedENIIDs []string
	for _, eni := range eniOut.NetworkInterfaces {
		eniID := aws.ToString(eni.NetworkInterfaceId)
		if !IsHostReservationENI(tagsFromEC2(eni.TagSet), g.run) {
			return nil, NetworkDetails{}, newTypedError(ErrNetworkInvariant, fmt.Sprintf("unexpected non-reservation ENI %s in HostSubnet", eniID))
		}
		if eni.Status != ec2types.NetworkInterfaceStatusAvailable {
			return nil, NetworkDetails{}, newTypedError(ErrNetworkInvariant, fmt.Sprintf("reservation ENI %s must be detached (available), got %q", eniID, eni.Status))
		}
		reservedENIIDs = append(reservedENIIDs, eniID)
	}
	if len(reservedENIIDs) != HostSubnetReservedIPs {
		return nil, NetworkDetails{}, newTypedError(ErrNetworkInvariant, fmt.Sprintf("HostSubnet must hold exactly %d detached reservation ENIs, found %d", HostSubnetReservedIPs, len(reservedENIIDs)))
	}
	freeIPs := -1
	if hostSub.AvailableIpAddressCount != nil {
		freeIPs = int(*hostSub.AvailableIpAddressCount)
	}
	if freeIPs != HostSubnetFreeIPs {
		return nil, NetworkDetails{}, newTypedError(ErrNetworkInvariant, fmt.Sprintf("HostSubnet must leave exactly %d free IPv4 addresses, found %d", HostSubnetFreeIPs, freeIPs))
	}

	sgOut, err := g.clients.EC2.DescribeSecurityGroups(ctx, &ec2.DescribeSecurityGroupsInput{GroupIds: []string{sgID}})
	if err != nil {
		return nil, NetworkDetails{}, err
	}
	if len(sgOut.SecurityGroups) == 0 {
		return nil, NetworkDetails{}, newTypedError(ErrNetworkInvariant, fmt.Sprintf("SecurityGroup %s not found", sgID))
	}
	sg := sgOut.SecurityGroups[0]
	if aws.ToString(sg.VpcId) != vpcID {
		return nil, NetworkDetails{}, newTypedError(ErrNetworkInvariant, fmt.Sprintf("SecurityGroup %s belongs to VPC %s, expected %s", sgID, aws.ToString(sg.VpcId), vpcID))
	}
	if len(sg.IpPermissions) > 0 {
		return nil, NetworkDetails{}, newTypedError(ErrNetworkInvariant, fmt.Sprintf("SecurityGroup %s must allow no incoming traffic, found %d ingress rule(s)", sgID, len(sg.IpPermissions)))
	}

	natOut, err := g.clients.EC2.DescribeNatGateways(ctx, &ec2.DescribeNatGatewaysInput{NatGatewayIds: []string{natGWID}})
	if err != nil {
		return nil, NetworkDetails{}, err
	}
	if len(natOut.NatGateways) == 0 || natOut.NatGateways[0].State != ec2types.NatGatewayStateAvailable {
		return nil, NetworkDetails{}, newTypedError(ErrNetworkInvariant, fmt.Sprintf("NAT Gateway %s is not available", natGWID))
	}
	if aws.ToString(natOut.NatGateways[0].SubnetId) != publicSubnetID {
		return nil, NetworkDetails{}, newTypedError(ErrNetworkInvariant, fmt.Sprintf("NAT Gateway %s must reside in PublicSubnet %s, not HostSubnet or TaskSubnet", natGWID, publicSubnetID))
	}

	epOut, err := g.clients.EC2.DescribeVpcEndpoints(ctx, &ec2.DescribeVpcEndpointsInput{VpcEndpointIds: []string{s3EPID}})
	if err != nil {
		return nil, NetworkDetails{}, err
	}
	if len(epOut.VpcEndpoints) == 0 {
		return nil, NetworkDetails{}, newTypedError(ErrNetworkInvariant, fmt.Sprintf("S3 Gateway Endpoint %s not found", s3EPID))
	}
	ep := epOut.VpcEndpoints[0]
	if ep.VpcEndpointType != ec2types.VpcEndpointTypeGateway ||
		aws.ToString(ep.ServiceName) != fmt.Sprintf("com.amazonaws.%s.s3", Region) ||
		aws.ToString(ep.VpcId) != vpcID {
		return nil, NetworkDetails{}, newTypedError(ErrNetworkInvariant, fmt.Sprintf("VPC endpoint %s is not an S3 Gateway endpoint in %s", s3EPID, vpcID))
	}
	epRTIDs := make(map[string]struct{}, len(ep.RouteTableIds))
	for _, rtID := range ep.RouteTableIds {
		epRTIDs[rtID] = struct{}{}
	}
	if len(epRTIDs) == 0 {
		return nil, NetworkDetails{}, newTypedError(ErrNetworkInvariant, fmt.Sprintf("S3 Gateway Endpoint %s is not attached to any route table", s3EPID))
	}

	rtOut, err := g.clients.EC2.DescribeRouteTables(ctx, &ec2.DescribeRouteTablesInput{
		Filters: []ec2types.Filter{{Name: aws.String("vpc-id"), Values: []string{vpcID}}},
	})
	if err != nil {
		return nil, NetworkDetails{}, err
	}
	rtBySubnet := make(map[string]ec2types.RouteTable)
	for _, rt := range rtOut.RouteTables {
		for _, assoc := range rt.Associations {
			if subID := aws.ToString(assoc.SubnetId); subID != "" {
				rtBySubnet[subID] = rt
			}
		}
	}
	for _, target := range []struct{ label, subID string }{
		{"HostSubnet", hostSubnetID},
		{"TaskSubnet", taskSubnetID},
	} {
		rt, ok := rtBySubnet[target.subID]
		if !ok {
			return nil, NetworkDetails{}, newTypedError(ErrNetworkInvariant, fmt.Sprintf("%s %s has no explicit private route table association", target.label, target.subID))
		}
		rtID := aws.ToString(rt.RouteTableId)
		if _, attached := epRTIDs[rtID]; !attached {
			return nil, NetworkDetails{}, newTypedError(ErrNetworkInvariant, fmt.Sprintf("%s route table %s is not attached to S3 Gateway Endpoint %s", target.label, rtID, s3EPID))
		}
		hasNATRoute := false
		for _, route := range rt.Routes {
			if aws.ToString(route.DestinationCidrBlock) == "0.0.0.0/0" && aws.ToString(route.NatGatewayId) == natGWID {
				hasNATRoute = true
				break
			}
		}
		if !hasNATRoute {
			return nil, NetworkDetails{}, newTypedError(ErrNetworkInvariant, fmt.Sprintf("%s route table %s does not route 0.0.0.0/0 through NAT Gateway %s", target.label, rtID, natGWID))
		}
	}

	sort.Strings(reservedENIIDs)
	vpcCIDR := aws.ToString(vpcOut.Vpcs[0].CidrBlock)
	if vpcCIDR == "" {
		vpcCIDR = VPCCIDR
	}
	taskCIDR := aws.ToString(taskSub.CidrBlock)
	if taskCIDR == "" {
		taskCIDR = TaskSubnetCIDR
	}

	netMap := map[string]string{
		"HostSubnet":    hostSubnetID,
		"TaskSubnet":    taskSubnetID,
		"SecurityGroup": sgID,
		"VpcId":         vpcID,
	}
	details := NetworkDetails{
		StackName:          NetworkStackName(g.run),
		AvailabilityZone:   az,
		VPCCIDR:            vpcCIDR,
		HostSubnetCIDR:     hostCIDR,
		TaskSubnetCIDR:     taskCIDR,
		PublicSubnetID:     publicSubnetID,
		NatGatewayID:       natGWID,
		NatEIPAllocationID: natEIPID,
		S3EndpointID:       s3EPID,
		ReservedENIIDs:     reservedENIIDs,
		HostSubnetFreeIPs:  freeIPs,
	}
	return netMap, details, nil
}
