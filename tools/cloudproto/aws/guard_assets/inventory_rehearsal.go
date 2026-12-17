package guard

import (
	"context"

	"github.com/aws/aws-sdk-go-v2/aws"
)

func (c *RunCleaner) CollectRehearsalInventory(ctx context.Context, rehearsalID string) (*InventoryReport, error) {
	if _, err := c.Verify(ctx); err != nil {
		return nil, err
	}
	if _, err := ValidateRehearsalID(rehearsalID); err != nil {
		return nil, err
	}
	residual := []ResidualResource{}
	pending := []PendingDeletion{}

	stacks, err := c.listRehearsalStacks(ctx, rehearsalID)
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

	buckets, err := c.listOwnedBuckets(ctx, true, rehearsalID)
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

	keys, aliases, err := c.listOwnedKMSKeysAndAliases(ctx, true, rehearsalID)
	if err != nil {
		return nil, err
	}
	appendKMSInventory(keys, aliases, &residual, &pending)

	netRes, err := c.listRehearsalNetworkResources(ctx, rehearsalID)
	if err != nil {
		return nil, err
	}
	for _, eni := range netRes.NetworkInterfaces {
		residual = append(residual, ResidualResource{
			Service:    "ec2",
			Kind:       "network-interface",
			Identifier: aws.ToString(eni.NetworkInterfaceId),
			State:      string(eni.Status),
		})
	}
	for _, sub := range netRes.Subnets {
		residual = append(residual, ResidualResource{
			Service:    "ec2",
			Kind:       "subnet",
			Identifier: aws.ToString(sub.SubnetId),
			State:      string(sub.State),
		})
	}
	for _, sg := range netRes.SecurityGroups {
		residual = append(residual, ResidualResource{
			Service:    "ec2",
			Kind:       "security-group",
			Identifier: aws.ToString(sg.GroupId),
		})
	}
	for _, vpc := range netRes.Vpcs {
		residual = append(residual, ResidualResource{
			Service:    "ec2",
			Kind:       "vpc",
			Identifier: aws.ToString(vpc.VpcId),
			State:      string(vpc.State),
		})
	}

	rsched := RehearsalScheduleName(c.run)
	schedStatus, schedCfg, schedReason, err := c.InspectScheduleOwnership(ctx, rsched, ScheduleOwnershipOptions{
		ExpectedReason:      "rehearsal",
		ExpectedRehearsalID: rehearsalID,
	})
	if err != nil {
		return nil, err
	}
	if schedStatus == OwnershipOwned && schedCfg != nil {
		residual = append(residual, ResidualResource{
			Service:    "scheduler",
			Kind:       "schedule",
			Identifier: rsched,
			State:      string(schedCfg.State),
		})
	} else if schedStatus == OwnershipAmbiguous {
		baseStatus, _, _, err := c.InspectScheduleOwnership(ctx, rsched, ScheduleOwnershipOptions{
			ExpectedReason: "rehearsal",
		})
		if err != nil {
			return nil, err
		}
		if baseStatus != OwnershipOwned && schedCfg != nil && schedCfg.Target != nil {
			if payload, ok := ParseJSONObject([]byte(aws.ToString(schedCfg.Target.Input))); ok {
				if id, _ := payload["rehearsal_id"].(string); id == rehearsalID {
					residual = append(residual, ResidualResource{
						Service:    "scheduler",
						Kind:       "schedule",
						Identifier: rsched,
						State:      "ambiguous-ownership",
						Detail:     schedReason,
					})
				}
			}
		}
	}

	return &InventoryReport{
		Run:              c.run,
		Account:          c.account,
		Region:           Region,
		CheckedAt:        FormatUTC(c.clock()),
		ExcludeGuard:     true,
		Residual:         residual,
		PendingDeletions: pending,
	}, nil
}
