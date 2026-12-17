package guard

import (
	"context"
	"sort"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
)

type ownedCapacityProvider struct {
	Provider        ecstypes.CapacityProvider
	InferredCluster string
}

type ownedTaskDefinition struct {
	ARN    string
	Status string
}

func (c *RunCleaner) listOwnedECSClusters(ctx context.Context) ([]ecstypes.Cluster, error) {
	var clusterARNs []string
	var nextToken *string
	for {
		out, err := c.clients.ECS.ListClusters(ctx, &ecs.ListClustersInput{NextToken: nextToken})
		if err != nil {
			return nil, err
		}
		for _, arn := range out.ClusterArns {
			if HasRunPrefix(clusterNameFromARN(arn), c.run, false) {
				clusterARNs = append(clusterARNs, arn)
			}
		}
		if out.NextToken == nil || *out.NextToken == "" {
			break
		}
		nextToken = out.NextToken
	}
	if len(clusterARNs) == 0 {
		return nil, nil
	}

	var owned []ecstypes.Cluster
	for start := 0; start < len(clusterARNs); start += 100 {
		end := min(start+100, len(clusterARNs))
		out, err := c.clients.ECS.DescribeClusters(ctx, &ecs.DescribeClustersInput{
			Clusters: clusterARNs[start:end],
			Include:  []ecstypes.ClusterField{ecstypes.ClusterFieldTags},
		})
		if err != nil {
			return nil, err
		}
		for _, cluster := range out.Clusters {
			if aws.ToString(cluster.Status) == "INACTIVE" {
				continue
			}
			name := aws.ToString(cluster.ClusterName)
			tags := tagsFromECS(cluster.Tags)
			if IsOwnedNamed(name, tags, c.run, false) {
				owned = append(owned, cluster)
			}
		}
	}
	return owned, nil
}

func (c *RunCleaner) listOwnedCapacityProviders(ctx context.Context, clusterNames []string) ([]ownedCapacityProvider, error) {
	found := make(map[string]ownedCapacityProvider)
	var order []string
	for _, clusterName := range clusterNames {
		var nextToken *string
		for {
			out, err := c.clients.ECS.DescribeCapacityProviders(ctx, &ecs.DescribeCapacityProvidersInput{
				Cluster:   aws.String(clusterName),
				Include:   []ecstypes.CapacityProviderField{ecstypes.CapacityProviderFieldTags},
				NextToken: nextToken,
			})
			if err != nil {
				if IsNotFound(err) {
					break
				}
				return nil, err
			}
			for _, cp := range out.CapacityProviders {
				name := aws.ToString(cp.Name)
				if _, reserved := ReservedECSCapacityProviders[name]; reserved {
					continue
				}
				if cp.Status == ecstypes.CapacityProviderStatusInactive {
					continue
				}
				tags := tagsFromECS(cp.Tags)
				if HasRunPrefix(name, c.run, false) && (tags[RunTagKey] == c.run ||
					aws.ToString(cp.Cluster) == clusterName ||
					cp.ManagedInstancesProvider != nil) {
					if _, exists := found[name]; !exists {
						order = append(order, name)
					}
					found[name] = ownedCapacityProvider{Provider: cp, InferredCluster: clusterName}
				}
			}
			if out.NextToken == nil || *out.NextToken == "" {
				break
			}
			nextToken = out.NextToken
		}
	}

	var nextToken *string
	for {
		out, err := c.clients.ECS.DescribeCapacityProviders(ctx, &ecs.DescribeCapacityProvidersInput{
			Include:   []ecstypes.CapacityProviderField{ecstypes.CapacityProviderFieldTags},
			NextToken: nextToken,
		})
		if err != nil {
			if IsNotFound(err) {
				break
			}
			return nil, err
		}
		for _, cp := range out.CapacityProviders {
			name := aws.ToString(cp.Name)
			if _, reserved := ReservedECSCapacityProviders[name]; reserved {
				continue
			}
			if _, exists := found[name]; exists {
				continue
			}
			if cp.Status == ecstypes.CapacityProviderStatusInactive {
				continue
			}
			tags := tagsFromECS(cp.Tags)
			if IsOwnedNamed(name, tags, c.run, false) {
				order = append(order, name)
				found[name] = ownedCapacityProvider{Provider: cp}
			}
		}
		if out.NextToken == nil || *out.NextToken == "" {
			break
		}
		nextToken = out.NextToken
	}

	result := make([]ownedCapacityProvider, 0, len(order))
	for _, name := range order {
		result = append(result, found[name])
	}
	return result, nil
}

func (c *RunCleaner) listOwnedTaskDefinitionFamilies(ctx context.Context) ([]string, error) {
	seen := make(map[string]struct{})
	var nextToken *string
	for {
		out, err := c.clients.ECS.ListTaskDefinitionFamilies(ctx, &ecs.ListTaskDefinitionFamiliesInput{
			FamilyPrefix: aws.String(c.run),
			Status:       ecstypes.TaskDefinitionFamilyStatusAll,
			NextToken:    nextToken,
		})
		if err != nil {
			return nil, err
		}
		for _, fam := range out.Families {
			if HasRunPrefix(fam, c.run, false) {
				seen[fam] = struct{}{}
			}
		}
		if out.NextToken == nil || *out.NextToken == "" {
			break
		}
		nextToken = out.NextToken
	}
	families := make([]string, 0, len(seen))
	for fam := range seen {
		families = append(families, fam)
	}
	sort.Strings(families)
	return families, nil
}

func (c *RunCleaner) listOwnedTaskDefinitions(ctx context.Context, statuses ...ecstypes.TaskDefinitionStatus) ([]ownedTaskDefinition, error) {
	if len(statuses) == 0 {
		statuses = []ecstypes.TaskDefinitionStatus{
			ecstypes.TaskDefinitionStatusActive,
			ecstypes.TaskDefinitionStatusInactive,
			ecstypes.TaskDefinitionStatusDeleteInProgress,
		}
	}
	families, err := c.listOwnedTaskDefinitionFamilies(ctx)
	if err != nil {
		return nil, err
	}
	var candidates []ownedTaskDefinition
	seen := make(map[string]struct{})

	for _, status := range statuses {
		for _, family := range families {
			var nextToken *string
			for {
				out, err := c.clients.ECS.ListTaskDefinitions(ctx, &ecs.ListTaskDefinitionsInput{
					FamilyPrefix: aws.String(family),
					Status:       status,
					NextToken:    nextToken,
				})
				if err != nil {
					return nil, err
				}
				for _, arn := range out.TaskDefinitionArns {
					if _, dup := seen[arn]; !dup && IsOwnedTaskDefinitionARN(arn, c.account, c.run) {
						seen[arn] = struct{}{}
						candidates = append(candidates, ownedTaskDefinition{ARN: arn, Status: string(status)})
					}
				}
				if out.NextToken == nil || *out.NextToken == "" {
					break
				}
				nextToken = out.NextToken
			}
		}
		if status == ecstypes.TaskDefinitionStatusDeleteInProgress {
			var nextToken *string
			for {
				out, err := c.clients.ECS.ListTaskDefinitions(ctx, &ecs.ListTaskDefinitionsInput{
					Status:    ecstypes.TaskDefinitionStatusDeleteInProgress,
					NextToken: nextToken,
				})
				if err != nil {
					return nil, err
				}
				for _, arn := range out.TaskDefinitionArns {
					if _, dup := seen[arn]; !dup && IsOwnedTaskDefinitionARN(arn, c.account, c.run) {
						seen[arn] = struct{}{}
						candidates = append(candidates, ownedTaskDefinition{ARN: arn, Status: string(status)})
					}
				}
				if out.NextToken == nil || *out.NextToken == "" {
					break
				}
				nextToken = out.NextToken
			}
		}
	}

	var owned []ownedTaskDefinition
	for _, cand := range candidates {
		tagOut, err := c.clients.ECS.ListTagsForResource(ctx, &ecs.ListTagsForResourceInput{
			ResourceArn: aws.String(cand.ARN),
		})
		if err != nil {
			if IsTaskDefinitionNotFound(err) {
				continue
			}
			return nil, err
		}
		if tagsFromECS(tagOut.Tags)[RunTagKey] == c.run {
			owned = append(owned, cand)
		}
	}
	return owned, nil
}

func (c *RunCleaner) remainingFleets(ctx context.Context) ([]ResidualResource, error) {
	// DescribeFleets with filters can omit instant fleets visible by explicit ID.
	seen := make(map[string]struct{})
	var nextToken *string
	for {
		out, err := c.clients.EC2.DescribeTags(ctx, &ec2.DescribeTagsInput{
			Filters: []ec2types.Filter{
				{Name: aws.String("resource-type"), Values: []string{"fleet"}},
				{Name: aws.String("key"), Values: []string{RunTagKey}},
				{Name: aws.String("value"), Values: []string{c.run}},
			},
			NextToken: nextToken,
		})
		if err != nil {
			return nil, err
		}
		for _, tag := range out.Tags {
			if id := aws.ToString(tag.ResourceId); id != "" {
				seen[id] = struct{}{}
			}
		}
		if out.NextToken == nil || *out.NextToken == "" {
			break
		}
		nextToken = out.NextToken
	}
	fleetIDs := make([]string, 0, len(seen))
	for id := range seen {
		fleetIDs = append(fleetIDs, id)
	}
	sort.Strings(fleetIDs)

	var remaining []ResidualResource
	for _, fleetID := range fleetIDs {
		out, err := c.clients.EC2.DescribeFleets(ctx, &ec2.DescribeFleetsInput{
			FleetIds: []string{fleetID},
		})
		if err != nil {
			if ErrorCode(err) == "InvalidFleetID.NotFound" {
				continue
			}
			return nil, err
		}
		for _, fleet := range out.Fleets {
			if aws.ToString(fleet.FleetId) != fleetID || fleet.FleetState == ec2types.FleetStateCodeDeleted {
				continue
			}
			if tagsFromEC2(fleet.Tags)[RunTagKey] == c.run {
				remaining = append(remaining, ResidualResource{
					Service:    "ec2",
					Kind:       "fleet",
					Identifier: fleetID,
					State:      string(fleet.FleetState),
					Detail:     string(fleet.Type),
				})
			}
		}
	}
	return remaining, nil
}

func (c *RunCleaner) listOwnedEC2Instances(ctx context.Context) (direct, ecsManaged []ec2types.Instance, err error) {
	byID := make(map[string]ec2types.Instance)
	var order []string
	queries := [][]ec2types.Filter{
		{{Name: aws.String("tag:" + RunTagKey), Values: []string{c.run}}},
		{{Name: aws.String("tag:aws:ecs:clusterName"), Values: []string{c.run, c.run + "-*"}}},
	}
	for _, filters := range queries {
		var nextToken *string
		for {
			out, err := c.clients.EC2.DescribeInstances(ctx, &ec2.DescribeInstancesInput{
				Filters:                 filters,
				IncludeManagedResources: aws.Bool(true),
				NextToken:               nextToken,
			})
			if err != nil {
				return nil, nil, err
			}
			for _, res := range out.Reservations {
				for _, inst := range res.Instances {
					if inst.State != nil && inst.State.Name == ec2types.InstanceStateNameTerminated {
						continue
					}
					id := aws.ToString(inst.InstanceId)
					if _, exists := byID[id]; !exists {
						order = append(order, id)
					}
					byID[id] = inst
				}
			}
			if out.NextToken == nil || *out.NextToken == "" {
				break
			}
			nextToken = out.NextToken
		}
	}
	for _, id := range order {
		inst := byID[id]
		tags := tagsFromEC2(inst.Tags)
		if IsOwnedECSManagedInstance(tags, c.run) {
			ecsManaged = append(ecsManaged, inst)
		} else if IsOwnedDirectInstance(tags, c.run) {
			direct = append(direct, inst)
		}
	}
	return direct, ecsManaged, nil
}

func instanceStateName(state *ec2types.InstanceState) string {
	if state == nil {
		return ""
	}
	return string(state.Name)
}
