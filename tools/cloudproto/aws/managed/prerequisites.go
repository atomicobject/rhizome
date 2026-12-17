package managed

import (
	"context"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/sts"
)

func (m *Managed) getAccountID(ctx context.Context) (string, error) {
	m.mu.Lock()
	if m.verifiedAccount {
		account := m.account
		m.mu.Unlock()
		return account, nil
	}
	m.mu.Unlock()

	ident, err := m.sts.GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return "", wrapf(ErrPrerequisite, err, "STS GetCallerIdentity failed")
	}
	account := aws.ToString(ident.Account)
	if !accountIDRE.MatchString(account) {
		return "", errf(ErrPrerequisite, "unexpected STS Account id: %q", account)
	}
	if account != m.account {
		return "", errf(ErrPrerequisite, "STS Account %q does not match expected account %q", account, m.account)
	}
	if strings.HasSuffix(aws.ToString(ident.Arn), ":root") {
		return "", errf(ErrPrerequisite, "refusing to operate with root AWS credentials")
	}

	m.mu.Lock()
	m.verifiedAccount = true
	m.mu.Unlock()
	return account, nil
}

func CheckServiceLinkedRoles(ctx context.Context, iamClient IAMAPI, allowECSComputeRole bool) error {
	if iamClient == nil {
		return errf(ErrValidation, "IAM client is required")
	}
	var missing []string
	for _, roleName := range RequiredSLRs {
		resp, err := iamClient.GetRole(ctx, &iam.GetRoleInput{
			RoleName: aws.String(roleName),
		})
		if err != nil {
			if clientErrorCode(err) == "NoSuchEntity" {
				if allowECSComputeRole && roleName == "AWSServiceRoleForECSCompute" {
					continue
				}
				missing = append(missing, roleName)
				continue
			}
			return wrapf(ErrPrerequisite, err, "failed checking service-linked role %q", roleName)
		}
		path := ""
		if resp != nil && resp.Role != nil {
			path = aws.ToString(resp.Role.Path)
		}
		if !strings.HasPrefix(path, "/aws-service-role/") {
			return errf(ErrPrerequisite, "role %q exists at unexpected path %q, expected /aws-service-role/", roleName, path)
		}
	}
	if len(missing) > 0 {
		return errf(
			ErrPrerequisite,
			"missing prerequisite AWS service-linked role(s): %s; refusing to create or modify shared IAM roles",
			strings.Join(missing, ", "),
		)
	}
	return nil
}

func (m *Managed) VerifyServiceLinkedRoles(ctx context.Context) error {
	return CheckServiceLinkedRoles(ctx, m.iam, m.allowECSComputeRole)
}

func PhysicalHostCount(ctx context.Context, ec2Client EC2API, subnetID string) (int, error) {
	if ec2Client == nil {
		return 0, errf(ErrValidation, "EC2 client is required")
	}
	if !subnetIDRE.MatchString(subnetID) {
		return 0, errf(ErrValidation, "invalid subnet id: %q", subnetID)
	}
	resp, err := ec2Client.DescribeInstances(ctx, &ec2.DescribeInstancesInput{
		IncludeManagedResources: aws.Bool(true),
		Filters: []ec2types.Filter{
			{Name: aws.String("subnet-id"), Values: []string{subnetID}},
			{
				Name: aws.String("instance-state-name"),
				Values: []string{
					"pending",
					"running",
					"stopping",
					"stopped",
					"shutting-down",
				},
			},
		},
	})
	if err != nil {
		return 0, wrapf(ErrHostCap, err, "describe EC2 instances in subnet %s", subnetID)
	}
	if aws.ToString(resp.NextToken) != "" {
		return 0, errf(ErrHostCap, "unexpected instance inventory size")
	}
	count := 0
	for _, res := range resp.Reservations {
		count += len(res.Instances)
	}
	return count, nil
}

func (m *Managed) selectEligibleInstanceType(ctx context.Context, availabilityZone string) (SelectedInstanceType, error) {
	offered := make(map[string]struct{})
	var nextToken *string
	for {
		resp, err := m.ec2.DescribeInstanceTypeOfferings(ctx, &ec2.DescribeInstanceTypeOfferingsInput{
			LocationType: ec2types.LocationTypeAvailabilityZone,
			Filters: []ec2types.Filter{
				{Name: aws.String("location"), Values: []string{availabilityZone}},
				{Name: aws.String("instance-type"), Values: append([]string(nil), m.preferredInstanceTypes...)},
			},
			NextToken: nextToken,
		})
		if err != nil {
			return SelectedInstanceType{}, wrapf(ErrPrerequisite, err, "describe instance type offerings")
		}
		for _, item := range resp.InstanceTypeOfferings {
			if item.InstanceType != "" {
				offered[string(item.InstanceType)] = struct{}{}
			}
		}
		if aws.ToString(resp.NextToken) == "" {
			break
		}
		nextToken = resp.NextToken
	}

	var candidates []string
	for _, t := range m.preferredInstanceTypes {
		if _, ok := offered[t]; ok {
			candidates = append(candidates, t)
		}
	}
	if len(candidates) == 0 {
		return SelectedInstanceType{}, errf(
			ErrPrerequisite,
			"none of preferred Graviton instance types %v are offered in AZ %s (%s)",
			m.preferredInstanceTypes, availabilityZone, m.region,
		)
	}

	infoByType := make(map[string]ec2types.InstanceTypeInfo, len(candidates))
	for start := 0; start < len(candidates); start += 100 {
		end := start + 100
		if end > len(candidates) {
			end = len(candidates)
		}
		batch := make([]ec2types.InstanceType, 0, end-start)
		for _, name := range candidates[start:end] {
			batch = append(batch, ec2types.InstanceType(name))
		}
		resp, err := m.ec2.DescribeInstanceTypes(ctx, &ec2.DescribeInstanceTypesInput{
			InstanceTypes: batch,
		})
		if err != nil {
			return SelectedInstanceType{}, wrapf(ErrPrerequisite, err, "describe instance types")
		}
		for _, item := range resp.InstanceTypes {
			infoByType[string(item.InstanceType)] = item
		}
	}

	for _, itype := range candidates {
		info, ok := infoByType[itype]
		if !ok {
			continue
		}
		if info.NitroEnclavesSupport != ec2types.NitroEnclavesSupportSupported {
			continue
		}
		if aws.ToBool(info.BareMetal) {
			continue
		}
		if !supportsArm64(info.ProcessorInfo) {
			continue
		}
		var vcpus int32
		if info.VCpuInfo != nil {
			vcpus = aws.ToInt32(info.VCpuInfo.DefaultVCpus)
		}
		var memMiB int64
		if info.MemoryInfo != nil {
			memMiB = aws.ToInt64(info.MemoryInfo.SizeInMiB)
		}
		if vcpus < 2 || memMiB < 4096 {
			continue
		}
		return SelectedInstanceType{InstanceType: itype, VCPUs: vcpus, MemoryMiB: memMiB}, nil
	}

	return SelectedInstanceType{}, errf(
		ErrPrerequisite,
		"no offered instance type in %v supports ARM64 Nitro Enclaves in AZ %s",
		candidates, availabilityZone,
	)
}

func supportsArm64(info *ec2types.ProcessorInfo) bool {
	if info == nil {
		return false
	}
	for _, arch := range info.SupportedArchitectures {
		if arch == ec2types.ArchitectureTypeArm64 {
			return true
		}
	}
	return false
}
