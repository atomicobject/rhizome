package direct

import (
	"context"
	"strings"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/direct/eif"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/aws/aws-sdk-go-v2/service/sts"
)

func (d *Direct) preflightAWS(ctx context.Context, occupiedHostCount int) (PreflightResult, error) {
	identity, err := d.stsClient.GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return PreflightResult{}, newErr(ErrPreflight, err, "STS identity check failed: %v", err)
	}
	accountID := aws.ToString(identity.Account)
	if accountID == "" {
		return PreflightResult{}, newErr(ErrPreflight, nil, "STS GetCallerIdentity returned no Account")
	}
	if accountID != d.account {
		return PreflightResult{}, newErr(ErrPreflight, nil, "STS account %s does not match configured account %s", accountID, d.account)
	}
	if strings.HasSuffix(aws.ToString(identity.Arn), ":root") {
		return PreflightResult{}, newErr(ErrPreflight, nil, "refusing to run with root AWS credentials")
	}

	if _, err := d.s3Client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(d.bucket)}); err != nil {
		return PreflightResult{}, newErr(ErrPreflight, err, "S3 bucket %q is inaccessible: %v", d.bucket, err)
	}

	subnetsOut, err := d.ec2Client.DescribeSubnets(ctx, &ec2.DescribeSubnetsInput{
		SubnetIds: []string{d.network.HostSubnet, d.network.TaskSubnet},
	})
	if err != nil {
		return PreflightResult{}, newErr(ErrPreflight, err, "DescribeSubnets failed: %v", err)
	}
	byID := make(map[string]ec2types.Subnet, len(subnetsOut.Subnets))
	for _, sub := range subnetsOut.Subnets {
		byID[aws.ToString(sub.SubnetId)] = sub
	}
	hostSub, ok := byID[d.network.HostSubnet]
	if !ok {
		return PreflightResult{}, newErr(ErrPreflight, nil, "HostSubnet %s not found", d.network.HostSubnet)
	}
	taskSub, ok := byID[d.network.TaskSubnet]
	if !ok {
		return PreflightResult{}, newErr(ErrPreflight, nil, "TaskSubnet %s not found", d.network.TaskSubnet)
	}
	if aws.ToString(hostSub.VpcId) != d.network.VpcID {
		return PreflightResult{}, newErr(ErrPreflight, nil, "HostSubnet %s belongs to %s, expected %s", d.network.HostSubnet, aws.ToString(hostSub.VpcId), d.network.VpcID)
	}
	if aws.ToString(taskSub.VpcId) != d.network.VpcID {
		return PreflightResult{}, newErr(ErrPreflight, nil, "TaskSubnet %s belongs to %s, expected %s", d.network.TaskSubnet, aws.ToString(taskSub.VpcId), d.network.VpcID)
	}

	cidr := aws.ToString(hostSub.CidrBlock)
	if !strings.HasSuffix(cidr, "/28") {
		return PreflightResult{}, newErr(ErrPreflight, nil, "HostSubnet %s CIDR %q must be an IPv4 /28", d.network.HostSubnet, cidr)
	}
	for _, assoc := range hostSub.Ipv6CidrBlockAssociationSet {
		st := ""
		if assoc.Ipv6CidrBlockState != nil {
			st = string(assoc.Ipv6CidrBlockState.State)
		}
		if st == "" || st == "associated" || st == "associating" {
			return PreflightResult{}, newErr(ErrPreflight, nil, "HostSubnet %s must be IPv4-only (found IPv6 CIDR association)", d.network.HostSubnet)
		}
	}
	if aws.ToBool(hostSub.MapPublicIpOnLaunch) {
		return PreflightResult{}, newErr(ErrPreflight, nil, "HostSubnet %s must not map public IPs on launch", d.network.HostSubnet)
	}
	freeIPs := -1
	if hostSub.AvailableIpAddressCount != nil {
		freeIPs = int(*hostSub.AvailableIpAddressCount)
	}
	expectedFree := MaxHosts - occupiedHostCount
	if freeIPs != expectedFree {
		return PreflightResult{}, newErr(
			ErrPreflight,
			nil,
			"HostSubnet %s has %d free IPs; expected exactly %d free IPs (%d capacity minus %d owned hosts)",
			d.network.HostSubnet,
			freeIPs,
			expectedFree,
			MaxHosts,
			occupiedHostCount,
		)
	}

	az := aws.ToString(hostSub.AvailabilityZone)
	if az == "" {
		return PreflightResult{}, newErr(ErrPreflight, nil, "HostSubnet %s missing AvailabilityZone", d.network.HostSubnet)
	}
	if err := d.preflightRoutesAndSG(ctx); err != nil {
		return PreflightResult{}, err
	}
	amiID, err := d.preflightAMI(ctx)
	if err != nil {
		return PreflightResult{}, err
	}
	instType, vcpus, memMiB, err := d.preflightInstanceType(ctx, az)
	if err != nil {
		return PreflightResult{}, err
	}
	mempoolMiB, err := ComputeMempoolMiB(memMiB, d.guestMemMiB)
	if err != nil {
		return PreflightResult{}, err
	}

	return PreflightResult{
		AccountID:          accountID,
		Region:             d.region,
		AvailabilityZone:   az,
		HostSubnetCIDR:     cidr,
		InstanceType:       instType,
		HostAMIID:          amiID,
		HostVCPUs:          vcpus,
		HostMemoryMiB:      memMiB,
		MempoolMiB:         mempoolMiB,
		MempoolSpec:        formatMempoolSpec(mempoolMiB),
		FirecrackerVersion: eif.FirecrackerVersion,
		GuestKernelVersion: d.kernelAssets.KernelVersion,
	}, nil
}

func (d *Direct) preflightRoutesAndSG(ctx context.Context) error {
	rtsOut, err := d.ec2Client.DescribeRouteTables(ctx, &ec2.DescribeRouteTablesInput{
		Filters: []ec2types.Filter{
			{Name: aws.String("vpc-id"), Values: []string{d.network.VpcID}},
		},
	})
	if err != nil {
		return newErr(ErrPreflight, err, "DescribeRouteTables failed: %v", err)
	}
	var explicitRT, mainRT *ec2types.RouteTable
	for i := range rtsOut.RouteTables {
		rt := &rtsOut.RouteTables[i]
		for _, assoc := range rt.Associations {
			if aws.ToString(assoc.SubnetId) == d.network.HostSubnet {
				explicitRT = rt
			} else if aws.ToBool(assoc.Main) {
				mainRT = rt
			}
		}
	}
	effectiveRT := explicitRT
	if effectiveRT == nil {
		effectiveRT = mainRT
	}
	if effectiveRT == nil {
		return newErr(ErrPreflight, nil, "no route table associated with HostSubnet %s", d.network.HostSubnet)
	}

	hasNATDefault := false
	for _, route := range effectiveRT.Routes {
		if route.State != "" && route.State != ec2types.RouteStateActive {
			continue
		}
		dest := aws.ToString(route.DestinationCidrBlock)
		gw := aws.ToString(route.GatewayId)
		nat := aws.ToString(route.NatGatewayId)
		if dest == "0.0.0.0/0" && strings.HasPrefix(gw, "igw-") {
			return newErr(ErrPreflight, nil, "HostSubnet %s routes 0.0.0.0/0 to Internet Gateway %s; private subnet with NAT is required", d.network.HostSubnet, gw)
		}
		if dest == "0.0.0.0/0" && strings.HasPrefix(nat, "nat-") {
			hasNATDefault = true
		}
	}
	if !hasNATDefault {
		return newErr(ErrPreflight, nil, "HostSubnet %s lacks an active 0.0.0.0/0 NAT gateway route", d.network.HostSubnet)
	}

	sgsOut, err := d.ec2Client.DescribeSecurityGroups(ctx, &ec2.DescribeSecurityGroupsInput{
		GroupIds: []string{d.network.SecurityGroup},
	})
	if err != nil {
		return newErr(ErrPreflight, err, "DescribeSecurityGroups failed: %v", err)
	}
	if len(sgsOut.SecurityGroups) == 0 {
		return newErr(ErrPreflight, nil, "SecurityGroup %s not found", d.network.SecurityGroup)
	}
	sg := sgsOut.SecurityGroups[0]
	if aws.ToString(sg.VpcId) != d.network.VpcID {
		return newErr(ErrPreflight, nil, "SecurityGroup %s belongs to %s, expected %s", d.network.SecurityGroup, aws.ToString(sg.VpcId), d.network.VpcID)
	}
	for _, perm := range sg.IpPermissions {
		for _, r := range perm.IpRanges {
			if aws.ToString(r.CidrIp) == "0.0.0.0/0" {
				return newErr(ErrPreflight, nil, "SecurityGroup %s allows public 0.0.0.0/0 ingress", d.network.SecurityGroup)
			}
		}
		for _, r := range perm.Ipv6Ranges {
			if aws.ToString(r.CidrIpv6) == "::/0" {
				return newErr(ErrPreflight, nil, "SecurityGroup %s allows public ::/0 ingress", d.network.SecurityGroup)
			}
		}
	}
	return nil
}

func (d *Direct) preflightAMI(ctx context.Context) (string, error) {
	paramOut, err := d.ssmClient.GetParameter(ctx, &ssm.GetParameterInput{
		Name: aws.String(eif.AL2023AMISSMParameter),
	})
	if err != nil || paramOut.Parameter == nil || strings.TrimSpace(aws.ToString(paramOut.Parameter.Value)) == "" {
		return "", newErr(ErrPreflight, err, "compatible AL2023 kernel 6.18 ARM64 AMI parameter %s unavailable in %s: %v", eif.AL2023AMISSMParameter, d.region, err)
	}
	amiID := strings.TrimSpace(aws.ToString(paramOut.Parameter.Value))
	imgsOut, err := d.ec2Client.DescribeImages(ctx, &ec2.DescribeImagesInput{
		ImageIds: []string{amiID},
	})
	if err != nil {
		return "", newErr(ErrPreflight, err, "DescribeImages(%s) failed: %v", amiID, err)
	}
	if len(imgsOut.Images) == 0 {
		return "", newErr(ErrPreflight, nil, "AMI %s does not exist in %s", amiID, d.region)
	}
	img := imgsOut.Images[0]
	if img.State != ec2types.ImageStateAvailable {
		return "", newErr(ErrPreflight, nil, "AMI %s state is %q, expected 'available'", amiID, img.State)
	}
	if img.Architecture != ec2types.ArchitectureValuesArm64 {
		return "", newErr(ErrPreflight, nil, "AMI %s architecture is %q, expected 'arm64'", amiID, img.Architecture)
	}
	if img.VirtualizationType != "" && img.VirtualizationType != ec2types.VirtualizationTypeHvm {
		return "", newErr(ErrPreflight, nil, "AMI %s must be HVM", amiID)
	}
	nameAndDesc := strings.ToLower(aws.ToString(img.Name) + " " + aws.ToString(img.Description))
	if !strings.Contains(nameAndDesc, "6.18") {
		return "", newErr(ErrPreflight, nil, "AMI %s (%q) does not advertise AL2023 kernel 6.18 required for Nitro Sandboxes", amiID, aws.ToString(img.Name))
	}
	return amiID, nil
}

func (d *Direct) preflightInstanceType(ctx context.Context, az string) (string, int, int, error) {
	offerOut, err := d.ec2Client.DescribeInstanceTypeOfferings(ctx, &ec2.DescribeInstanceTypeOfferingsInput{
		LocationType: ec2types.LocationTypeAvailabilityZone,
		Filters: []ec2types.Filter{
			{Name: aws.String("location"), Values: []string{az}},
			{Name: aws.String("instance-type"), Values: d.candidateInstanceTypes},
		},
	})
	if err != nil {
		return "", 0, 0, newErr(ErrPreflight, err, "DescribeInstanceTypeOfferings(%s) failed: %v", az, err)
	}
	offered := make(map[string]bool, len(offerOut.InstanceTypeOfferings))
	for _, o := range offerOut.InstanceTypeOfferings {
		offered[string(o.InstanceType)] = true
	}

	reqTypes := make([]ec2types.InstanceType, len(d.candidateInstanceTypes))
	for i, name := range d.candidateInstanceTypes {
		reqTypes[i] = ec2types.InstanceType(name)
	}
	typesOut, err := d.ec2Client.DescribeInstanceTypes(ctx, &ec2.DescribeInstanceTypesInput{
		InstanceTypes: reqTypes,
	})
	if err != nil {
		return "", 0, 0, newErr(ErrPreflight, err, "DescribeInstanceTypes failed: %v", err)
	}
	byType := make(map[string]ec2types.InstanceTypeInfo, len(typesOut.InstanceTypes))
	for _, info := range typesOut.InstanceTypes {
		byType[string(info.InstanceType)] = info
	}

	var reasons []string
	for _, candidate := range d.candidateInstanceTypes {
		if !offered[candidate] {
			reasons = append(reasons, candidate+": not offered in "+az)
			continue
		}
		info, ok := byType[candidate]
		if !ok {
			reasons = append(reasons, candidate+": metadata unavailable")
			continue
		}
		if info.NitroEnclavesSupport != ec2types.NitroEnclavesSupportSupported {
			reasons = append(reasons, candidate+": NitroEnclavesSupport="+string(info.NitroEnclavesSupport))
			continue
		}
		if aws.ToBool(info.BareMetal) {
			reasons = append(reasons, candidate+": bare metal does not support Nitro Sandboxes")
			continue
		}
		hasARM64 := false
		if info.ProcessorInfo != nil {
			for _, arch := range info.ProcessorInfo.SupportedArchitectures {
				if arch == ec2types.ArchitectureTypeArm64 {
					hasARM64 = true
					break
				}
			}
		}
		if !hasARM64 {
			reasons = append(reasons, candidate+": lacks arm64 architecture")
			continue
		}
		vcpus := 0
		if info.VCpuInfo != nil {
			vcpus = int(aws.ToInt32(info.VCpuInfo.DefaultVCpus))
		}
		memMiB := 0
		if info.MemoryInfo != nil {
			memMiB = int(aws.ToInt64(info.MemoryInfo.SizeInMiB))
		}
		if vcpus < 2 {
			reasons = append(reasons, candidate+": vCPUs < 2")
			continue
		}
		if memMiB < 4096 {
			reasons = append(reasons, candidate+": memory < 4096 MiB")
			continue
		}
		if !d.cpuOvercommit && (vcpus-1) < d.guestVCPUCount {
			reasons = append(reasons, candidate+": dedicated CPU pool insufficient")
			continue
		}
		return candidate, vcpus, memMiB, nil
	}
	return "", 0, 0, newErr(
		ErrPreflight,
		nil,
		"no compatible ARM64 Nitro Sandbox instance type available in %s (checked %s: %s)",
		az,
		strings.Join(d.candidateInstanceTypes, ", "),
		strings.Join(reasons, "; "),
	)
}
