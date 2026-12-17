package experiment

import (
	"context"
	"slices"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/trials"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/sts"
)

type inventoryClient struct {
	cfg     aws.Config
	account string
}

func (c inventoryClient) Region() string      { return c.cfg.Region }
func (c inventoryClient) STSEndpoint() string { return "https://sts." + Region + ".amazonaws.com" }
func (c inventoryClient) CallerIdentity(ctx context.Context) (trials.CallerIdentity, error) {
	cfg := c.cfg
	if cfg.BaseEndpoint != nil || cfg.EndpointResolver != nil || cfg.EndpointResolverWithOptions != nil {
		return trials.CallerIdentity{}, ErrSafety
	}
	id, err := sts.NewFromConfig(cfg, func(o *sts.Options) { o.BaseEndpoint = aws.String(c.STSEndpoint()) }).GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		return trials.CallerIdentity{}, err
	}
	caller := trials.CallerIdentity{Account: aws.ToString(id.Account), ARN: aws.ToString(id.Arn)}
	return caller, VerifyPrincipal(c.account, caller.Account, caller.ARN, c.Region(), c.STSEndpoint())
}

func (c inventoryClient) CheckRole(ctx context.Context, role string) error {
	service := map[string]string{"AWSServiceRoleForECS": "ecs", "AWSServiceRoleForECSCompute": "ecs-compute"}[role]
	if service == "" {
		return ErrSafety
	}
	r, err := iam.NewFromConfig(c.cfg).GetRole(ctx, &iam.GetRoleInput{RoleName: aws.String(role)})
	if err != nil {
		return err
	}
	if r.Role == nil || aws.ToString(r.Role.Arn) != "arn:aws:iam::"+c.account+":role/aws-service-role/"+service+".amazonaws.com/"+role {
		return ErrSafety
	}
	return nil
}

func (c inventoryClient) DescribeInstanceTypes(ctx context.Context, names []string) ([]trials.InstanceTypeInfo, error) {
	var expected []ec2types.InstanceType
	for _, name := range names {
		expected = append(expected, ec2types.InstanceType(name))
	}
	types, err := ec2.NewFromConfig(c.cfg).DescribeInstanceTypes(ctx, &ec2.DescribeInstanceTypesInput{InstanceTypes: expected})
	if err != nil {
		return nil, err
	}
	var out []trials.InstanceTypeInfo
	for _, t := range types.InstanceTypes {
		if slices.Contains(expected, t.InstanceType) && t.ProcessorInfo != nil {
			info := trials.InstanceTypeInfo{InstanceType: string(t.InstanceType), NitroEnclavesSupport: string(t.NitroEnclavesSupport)}
			for _, arch := range t.ProcessorInfo.SupportedArchitectures {
				info.Architectures = append(info.Architectures, string(arch))
			}
			out = append(out, info)
		}
	}
	return out, nil
}

func Preflight(ctx context.Context, cfg aws.Config, o Options) (string, error) {
	if err := o.Validate(); err != nil {
		return "", err
	}
	return trials.Preflight(ctx, inventoryClient{cfg, o.Account}, o.Account, o.Runtime, o.AllowComputeRole)
}
func (c inventoryClient) DescribeSubnetInstances(ctx context.Context, subnet string, states []string) (trials.HostInventory, error) {
	r, err := ec2.NewFromConfig(c.cfg).DescribeInstances(ctx, &ec2.DescribeInstancesInput{
		IncludeManagedResources: aws.Bool(true), Filters: []ec2types.Filter{
			{Name: aws.String("subnet-id"), Values: []string{subnet}},
			{Name: aws.String("instance-state-name"), Values: states}}})
	if err != nil {
		return trials.HostInventory{}, err
	}
	inv := trials.HostInventory{HasMore: aws.ToString(r.NextToken) != ""}
	for _, res := range r.Reservations {
		inv.Instances += len(res.Instances)
	}
	if inv.Instances > trials.MaxFleetHosts {
		return inv, ErrSafety
	}
	return inv, nil
}

func PhysicalHosts(ctx context.Context, cfg aws.Config, subnet string) (int, error) {
	return trials.PhysicalHostCount(ctx, inventoryClient{cfg: cfg}, subnet)
}
