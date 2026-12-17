package guard

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/scheduler"
)

func (c *RunCleaner) removeGuardResources(ctx context.Context, actions, errs *[]string, invokedInLambda bool) error {
	cleanupRoleStatus, _, _, err := c.InspectGuardRoleOwnership(ctx, CleanupRoleName(c.run))
	if err != nil {
		return err
	}
	schedulerRoleStatus, _, _, err := c.InspectGuardRoleOwnership(ctx, SchedulerRoleName(c.run))
	if err != nil {
		return err
	}
	if cleanupRoleStatus == OwnershipAmbiguous || schedulerRoleStatus == OwnershipAmbiguous {
		*errs = append(*errs, "iam:ambiguous guard role ownership, retaining guard stack")
		return nil
	}
	lambdaStatus, _, lambdaReason, err := c.InspectCleanupLambdaOwnership(ctx, cleanupRoleStatus)
	if err != nil {
		return err
	}

	for _, target := range []struct{ name, reason string }{
		{RehearsalScheduleName(c.run), "rehearsal"},
		{ExpiryScheduleName(c.run), "expiry"},
	} {
		status, _, reason, err := c.InspectScheduleOwnership(ctx, target.name, ScheduleOwnershipOptions{
			ExpectedReason:      target.reason,
			LambdaStatus:        lambdaStatus,
			SchedulerRoleStatus: schedulerRoleStatus,
		})
		if err != nil {
			return err
		}
		if status == OwnershipMissing || status == OwnershipForeign {
			continue
		}
		if status != OwnershipOwned {
			*errs = append(*errs, fmt.Sprintf("scheduler:refusing to delete guard schedule %s: %s", target.name, reason))
			continue
		}
		_, err = c.clients.Sched.DeleteSchedule(ctx, &scheduler.DeleteScheduleInput{
			Name:      aws.String(target.name),
			GroupName: aws.String(DefaultScheduleGroup),
		})
		if err != nil {
			if !IsNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("scheduler:delete_schedule %s: %v", target.name, err))
			}
			continue
		}
		*actions = append(*actions, "scheduler:delete_schedule "+target.name)
	}

	fnName := CleanupLambdaName(c.run)
	if lambdaStatus == OwnershipOwned {
		_, err := c.clients.Lambda.DeleteFunction(ctx, &lambda.DeleteFunctionInput{FunctionName: aws.String(fnName)})
		if err != nil {
			if !IsNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("lambda:delete_function %s: %v", fnName, err))
			}
		} else {
			*actions = append(*actions, "lambda:delete_function "+fnName)
		}
	} else if lambdaStatus == OwnershipAmbiguous {
		*errs = append(*errs, fmt.Sprintf("lambda:refusing to delete cleanup function %s: %s", fnName, lambdaReason))
	}

	gstack := GuardStackName(c.run)
	allStacks, err := c.listOwnedStacks(ctx, false)
	if err != nil {
		return err
	}
	for _, s := range allStacks {
		if aws.ToString(s.StackName) != gstack {
			continue
		}
		gtags := tagsFromCFN(s.Tags)
		if mb, hasMB := gtags[ManagedByTagKey]; hasMB && mb != ManagedByTagValue {
			*errs = append(*errs, fmt.Sprintf("cloudformation:refusing to delete guard stack %s with conflicting %s=%q", gstack, ManagedByTagKey, mb))
		} else if !invokedInLambda && len(*errs) == 0 {
			if err := c.deleteStackWave(ctx, []string{gstack}, actions, errs, false); err != nil {
				return err
			}
		}
		break
	}

	if !invokedInLambda {
		lgName := CleanupLogGroupName(c.run)
		groups, err := c.listOwnedLogGroups(ctx, false)
		if err != nil {
			return err
		}
		for _, g := range groups {
			if aws.ToString(g.LogGroupName) != lgName {
				continue
			}
			_, err := c.clients.Logs.DeleteLogGroup(ctx, &cloudwatchlogs.DeleteLogGroupInput{LogGroupName: aws.String(lgName)})
			if err != nil {
				if !IsNotFound(err) {
					*errs = append(*errs, fmt.Sprintf("logs:delete_log_group %s: %v", lgName, err))
				}
			} else {
				*actions = append(*actions, "logs:delete_log_group "+lgName)
			}
			break
		}
	}
	return nil
}
