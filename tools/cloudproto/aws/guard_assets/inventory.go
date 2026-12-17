package guard

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"
)

func (c *RunCleaner) CollectInventory(ctx context.Context, excludeGuard bool) (*InventoryReport, error) {
	if _, err := c.Verify(ctx); err != nil {
		return nil, err
	}
	residual := []ResidualResource{}
	pending := []PendingDeletion{}

	stacks, err := c.listOwnedStacks(ctx, excludeGuard)
	if err != nil {
		return nil, err
	}
	for _, stack := range stacks {
		residual = append(residual, ResidualResource{
			Service:    "cloudformation",
			Kind:       "stack",
			Identifier: aws.ToString(stack.StackName),
			State:      string(stack.StackStatus),
		})
	}

	clusters, err := c.listOwnedECSClusters(ctx)
	if err != nil {
		return nil, err
	}
	clusterNames := make([]string, 0, len(clusters))
	for _, cluster := range clusters {
		cname := aws.ToString(cluster.ClusterName)
		clusterNames = append(clusterNames, cname)
		residual = append(residual, ResidualResource{
			Service:    "ecs",
			Kind:       "cluster",
			Identifier: cname,
			State:      aws.ToString(cluster.Status),
		})
		svcs, err := c.listClusterServices(ctx, cname)
		if err != nil {
			return nil, err
		}
		for _, svcARN := range svcs {
			residual = append(residual, ResidualResource{
				Service:    "ecs",
				Kind:       "service",
				Identifier: svcARN,
				Detail:     "cluster=" + cname,
			})
		}
		tasks, err := c.listClusterTasks(ctx, cname)
		if err != nil {
			return nil, err
		}
		for _, taskARN := range tasks {
			residual = append(residual, ResidualResource{
				Service:    "ecs",
				Kind:       "task",
				Identifier: taskARN,
				Detail:     "cluster=" + cname,
			})
		}
	}

	cps, err := c.listOwnedCapacityProviders(ctx, clusterNames)
	if err != nil {
		return nil, err
	}
	for _, cp := range cps {
		residual = append(residual, ResidualResource{
			Service:    "ecs",
			Kind:       "capacity-provider",
			Identifier: aws.ToString(cp.Provider.Name),
			State:      string(cp.Provider.Status),
		})
	}

	tds, err := c.listOwnedTaskDefinitions(ctx)
	if err != nil {
		return nil, err
	}
	for _, td := range tds {
		detail := ""
		if td.Status == "DELETE_IN_PROGRESS" {
			detail = "delete-in-progress"
		}
		residual = append(residual, ResidualResource{
			Service:    "ecs",
			Kind:       "task-definition",
			Identifier: td.ARN,
			State:      td.Status,
			Detail:     detail,
		})
	}

	fleets, err := c.remainingFleets(ctx)
	if err != nil {
		return nil, err
	}
	residual = append(residual, fleets...)

	directInsts, ecsManagedInsts, err := c.listOwnedEC2Instances(ctx)
	if err != nil {
		return nil, err
	}
	for _, inst := range directInsts {
		residual = append(residual, ResidualResource{Service: "ec2", Kind: "direct-instance", Identifier: aws.ToString(inst.InstanceId), State: instanceStateName(inst.State)})
	}
	for _, inst := range ecsManagedInsts {
		residual = append(residual, ResidualResource{Service: "ec2", Kind: "ecs-managed-instance", Identifier: aws.ToString(inst.InstanceId), State: instanceStateName(inst.State), Detail: "managed-by-ecs"})
	}

	repos, err := c.listOwnedECRRepositories(ctx)
	if err != nil {
		return nil, err
	}
	for _, repo := range repos {
		residual = append(residual, ResidualResource{
			Service:    "ecr",
			Kind:       "repository",
			Identifier: aws.ToString(repo.RepositoryName),
		})
	}

	buckets, err := c.listOwnedBuckets(ctx, false, "")
	if err != nil {
		return nil, err
	}
	for _, b := range buckets {
		residual = append(residual, ResidualResource{
			Service:    "s3",
			Kind:       "bucket",
			Identifier: b,
		})
	}

	keys, aliases, err := c.listOwnedKMSKeysAndAliases(ctx, false, "")
	if err != nil {
		return nil, err
	}
	appendKMSInventory(keys, aliases, &residual, &pending)

	netRes, err := c.listOwnedNetworkResources(ctx)
	if err != nil {
		return nil, err
	}
	appendOwnedNetworkInventory(netRes, &residual)

	ownedLambdas, ambiguousLambdas, err := c.inspectRunLambdas(ctx, excludeGuard)
	if err != nil {
		return nil, err
	}
	for _, fn := range ownedLambdas {
		residual = append(residual, ResidualResource{
			Service:    "lambda",
			Kind:       "function",
			Identifier: aws.ToString(fn.FunctionName),
		})
	}
	for _, amb := range ambiguousLambdas {
		residual = append(residual, ResidualResource{
			Service:    "lambda",
			Kind:       "function",
			Identifier: amb.Name,
			State:      "ambiguous-ownership",
			Detail:     amb.Reason,
		})
	}

	ownedSchedules, ambiguousSchedules, err := c.inspectRunSchedules(ctx, excludeGuard)
	if err != nil {
		return nil, err
	}
	for _, sched := range ownedSchedules {
		residual = append(residual, ResidualResource{
			Service:    "scheduler",
			Kind:       "schedule",
			Identifier: sched.Name,
			State:      sched.State,
		})
	}
	for _, amb := range ambiguousSchedules {
		residual = append(residual, ResidualResource{
			Service:    "scheduler",
			Kind:       "schedule",
			Identifier: amb.Name,
			State:      "ambiguous-ownership",
			Detail:     amb.Reason,
		})
	}

	logGroups, err := c.listOwnedLogGroups(ctx, excludeGuard)
	if err != nil {
		return nil, err
	}
	for _, lg := range logGroups {
		residual = append(residual, ResidualResource{
			Service:    "logs",
			Kind:       "log-group",
			Identifier: aws.ToString(lg.LogGroupName),
		})
	}

	roles, policies, err := c.listOwnedIAMRolesAndPolicies(ctx, excludeGuard)
	if err != nil {
		return nil, err
	}
	for _, role := range roles {
		residual = append(residual, ResidualResource{
			Service:    "iam",
			Kind:       "role",
			Identifier: aws.ToString(role.RoleName),
		})
	}
	for _, pol := range policies {
		residual = append(residual, ResidualResource{
			Service:    "iam",
			Kind:       "policy",
			Identifier: aws.ToString(pol.PolicyName),
		})
	}

	pools, err := c.listOwnedCognitoPools(ctx)
	if err != nil {
		return nil, err
	}
	for _, pool := range pools {
		residual = append(residual, ResidualResource{
			Service:    "cognito-idp",
			Kind:       "user-pool",
			Identifier: aws.ToString(pool.Id),
			Detail:     aws.ToString(pool.Name),
		})
	}

	stores, err := c.listOwnedPolicyStores(ctx)
	if err != nil {
		return nil, err
	}
	for _, store := range stores {
		residual = append(residual, ResidualResource{
			Service:    "verifiedpermissions",
			Kind:       "policy-store",
			Identifier: aws.ToString(store.PolicyStoreId),
		})
	}

	return &InventoryReport{
		Run:              c.run,
		Account:          c.account,
		Region:           Region,
		CheckedAt:        FormatUTC(c.clock()),
		ExcludeGuard:     excludeGuard,
		Residual:         residual,
		PendingDeletions: pending,
	}, nil
}

func appendKMSInventory(keys []kmstypes.KeyMetadata, aliases []kmstypes.AliasListEntry, residual *[]ResidualResource, pending *[]PendingDeletion) {
	for _, meta := range keys {
		keyID := aws.ToString(meta.KeyId)
		keyARN := aws.ToString(meta.Arn)
		if meta.KeyState == kmstypes.KeyStatePendingDeletion {
			*pending = append(*pending, PendingDeletion{
				Service:      "kms",
				Kind:         "key",
				Identifier:   keyID,
				ARN:          keyARN,
				State:        string(meta.KeyState),
				DeletionDate: formatDeletionDate(meta.DeletionDate),
			})
		} else {
			*residual = append(*residual, ResidualResource{
				Service:    "kms",
				Kind:       "key",
				Identifier: keyID,
				State:      string(meta.KeyState),
				Detail:     keyARN,
			})
		}
	}
	for _, alias := range aliases {
		*residual = append(*residual, ResidualResource{
			Service:    "kms",
			Kind:       "alias",
			Identifier: aws.ToString(alias.AliasName),
		})
	}
}

func appendOwnedNetworkInventory(netRes ownedNetworkResources, residual *[]ResidualResource) {
	for _, nat := range netRes.NatGateways {
		*residual = append(*residual, ResidualResource{Service: "ec2", Kind: "nat-gateway", Identifier: aws.ToString(nat.NatGatewayId), State: string(nat.State)})
	}
	for _, ep := range netRes.VpcEndpoints {
		*residual = append(*residual, ResidualResource{Service: "ec2", Kind: "vpc-endpoint", Identifier: aws.ToString(ep.VpcEndpointId), State: string(ep.State)})
	}
	for _, eni := range netRes.NetworkInterfaces {
		*residual = append(*residual, ResidualResource{Service: "ec2", Kind: "network-interface", Identifier: aws.ToString(eni.NetworkInterfaceId), State: string(eni.Status)})
	}
	for _, eip := range netRes.Addresses {
		*residual = append(*residual, ResidualResource{Service: "ec2", Kind: "elastic-ip", Identifier: aws.ToString(eip.AllocationId)})
	}
	for _, igw := range netRes.InternetGateways {
		*residual = append(*residual, ResidualResource{Service: "ec2", Kind: "internet-gateway", Identifier: aws.ToString(igw.InternetGatewayId)})
	}
	for _, rt := range netRes.RouteTables {
		*residual = append(*residual, ResidualResource{Service: "ec2", Kind: "route-table", Identifier: aws.ToString(rt.RouteTableId)})
	}
	for _, sub := range netRes.Subnets {
		*residual = append(*residual, ResidualResource{Service: "ec2", Kind: "subnet", Identifier: aws.ToString(sub.SubnetId), State: string(sub.State)})
	}
	for _, sg := range netRes.SecurityGroups {
		*residual = append(*residual, ResidualResource{Service: "ec2", Kind: "security-group", Identifier: aws.ToString(sg.GroupId)})
	}
	for _, vpc := range netRes.Vpcs {
		*residual = append(*residual, ResidualResource{Service: "ec2", Kind: "vpc", Identifier: aws.ToString(vpc.VpcId), State: string(vpc.State)})
	}
	for _, lt := range netRes.LaunchTemplates {
		*residual = append(*residual, ResidualResource{Service: "ec2", Kind: "launch-template", Identifier: aws.ToString(lt.LaunchTemplateId)})
	}
	for _, kp := range netRes.KeyPairs {
		*residual = append(*residual, ResidualResource{Service: "ec2", Kind: "key-pair", Identifier: aws.ToString(kp.KeyName)})
	}
}

func (c *RunCleaner) listClusterServices(ctx context.Context, clusterName string) ([]string, error) {
	var arns []string
	var nextToken *string
	for {
		out, err := c.clients.ECS.ListServices(ctx, &ecs.ListServicesInput{
			Cluster:   aws.String(clusterName),
			NextToken: nextToken,
		})
		if err != nil {
			return nil, fmt.Errorf("ecs:list_services %s: %w", clusterName, err)
		}
		arns = append(arns, out.ServiceArns...)
		if out.NextToken == nil || *out.NextToken == "" {
			break
		}
		nextToken = out.NextToken
	}
	return arns, nil
}

func (c *RunCleaner) listClusterTasks(ctx context.Context, clusterName string) ([]string, error) {
	var arns []string
	var nextToken *string
	for {
		out, err := c.clients.ECS.ListTasks(ctx, &ecs.ListTasksInput{
			Cluster:   aws.String(clusterName),
			NextToken: nextToken,
		})
		if err != nil {
			return nil, fmt.Errorf("ecs:list_tasks %s: %w", clusterName, err)
		}
		arns = append(arns, out.TaskArns...)
		if out.NextToken == nil || *out.NextToken == "" {
			break
		}
		nextToken = out.NextToken
	}
	return arns, nil
}
