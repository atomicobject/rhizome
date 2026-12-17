package guard

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/scheduler"
)

func (c *RunCleaner) CleanupRehearsal(ctx context.Context, rehearsalID string, invokedInLambda bool) (*CleanupReport, error) {
	_ = invokedInLambda
	identity, err := c.Verify(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := ValidateRehearsalID(rehearsalID); err != nil {
		return nil, err
	}
	actions := []string{}
	errs := []string{}

	buckets, err := c.listOwnedBuckets(ctx, true, rehearsalID)
	if err != nil {
		return nil, err
	}
	for _, b := range buckets {
		c.emptyS3Bucket(ctx, b, &actions, &errs)
	}

	deleteRehearsalENIs := func() error {
		netRes, err := c.listRehearsalNetworkResources(ctx, rehearsalID)
		if err != nil {
			return err
		}
		for _, eni := range netRes.NetworkInterfaces {
			if eni.Status != ec2types.NetworkInterfaceStatusAvailable {
				continue
			}
			eniID := aws.ToString(eni.NetworkInterfaceId)
			_, err := c.clients.EC2.DeleteNetworkInterface(ctx, &ec2.DeleteNetworkInterfaceInput{
				NetworkInterfaceId: aws.String(eniID),
			})
			if err != nil {
				if !IsNotFound(err) {
					errs = append(errs, fmt.Sprintf("ec2:delete_network_interface %s: %v", eniID, err))
				}
				continue
			}
			actions = append(actions, "ec2:delete_network_interface "+eniID)
		}
		return nil
	}

	if err := deleteRehearsalENIs(); err != nil {
		return nil, err
	}

	stacks, err := c.listRehearsalStacks(ctx, rehearsalID)
	if err != nil {
		return nil, err
	}
	for _, stack := range stacks {
		sname := aws.ToString(stack.StackName)
		ok, err := c.deleteStackAndWait(ctx, sname, &actions, &errs)
		if err != nil {
			return nil, err
		}
		if !ok {
			if err := deleteRehearsalENIs(); err != nil {
				return nil, err
			}
			retryBuckets, err := c.listOwnedBuckets(ctx, true, rehearsalID)
			if err != nil {
				return nil, err
			}
			for _, b := range retryBuckets {
				c.emptyS3Bucket(ctx, b, &actions, &errs)
			}
			retryOK, err := c.deleteStackAndWait(ctx, sname, &actions, &errs)
			if err != nil {
				return nil, err
			}
			if !retryOK {
				errs = append(errs, fmt.Sprintf("cloudformation:stack %s failed deletion", sname))
			}
		}
	}

	buckets, err = c.listOwnedBuckets(ctx, true, rehearsalID)
	if err != nil {
		return nil, err
	}
	for _, b := range buckets {
		c.emptyS3Bucket(ctx, b, &actions, &errs)
		_, err := c.clients.S3.DeleteBucket(ctx, &s3.DeleteBucketInput{
			Bucket:              aws.String(b),
			ExpectedBucketOwner: aws.String(c.account),
		})
		if err != nil {
			if !IsNotFound(err) {
				errs = append(errs, fmt.Sprintf("s3:delete_bucket %s: %v", b, err))
			}
			continue
		}
		actions = append(actions, "s3:delete_bucket "+b)
	}

	if err := deleteRehearsalENIs(); err != nil {
		return nil, err
	}
	if err := c.sweepRehearsalNetwork(ctx, rehearsalID, &actions, &errs); err != nil {
		return nil, err
	}
	if err := c.scheduleOwnedKMSDeletions(ctx, &actions, &errs, true, rehearsalID); err != nil {
		return nil, err
	}

	rsched := RehearsalScheduleName(c.run)
	schedStatus, _, _, err := c.InspectScheduleOwnership(ctx, rsched, ScheduleOwnershipOptions{
		ExpectedReason:      "rehearsal",
		ExpectedRehearsalID: rehearsalID,
	})
	if err != nil {
		return nil, err
	}
	if schedStatus == OwnershipOwned {
		_, err := c.clients.Sched.DeleteSchedule(ctx, &scheduler.DeleteScheduleInput{
			Name:      aws.String(rsched),
			GroupName: aws.String(DefaultScheduleGroup),
		})
		if err != nil {
			if !IsNotFound(err) {
				errs = append(errs, fmt.Sprintf("scheduler:delete_schedule %s: %v", rsched, err))
			}
		} else {
			actions = append(actions, "scheduler:delete_schedule "+rsched)
		}
	}

	inv, err := c.CollectRehearsalInventory(ctx, rehearsalID)
	if err != nil {
		return nil, err
	}
	report := &CleanupReport{
		Run:             c.run,
		Account:         c.account,
		Region:          Region,
		VerifiedAccount: identity.Account,
		KeepGuard:       true,
		GuardRemoved:    false,
		Actions:         actions,
		Errors:          errs,
		Inventory:       *inv,
	}
	if !report.IsClean() {
		return report, &ResidualResourcesError{Message: FormatResidualError(report), Report: report}
	}
	return report, nil
}
