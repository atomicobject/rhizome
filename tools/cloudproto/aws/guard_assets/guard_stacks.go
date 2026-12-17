package guard

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sort"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/aws/aws-sdk-go-v2/service/scheduler"
	schedtypes "github.com/aws/aws-sdk-go-v2/service/scheduler/types"
)

func schedulerAtExpression(t time.Time) string {
	return fmt.Sprintf("at(%s)", t.UTC().Format("2006-01-02T15:04:05"))
}

func randomHex(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", wrapGuardError(ErrGuard, "generate random bytes", err)
	}
	return hex.EncodeToString(buf), nil
}

func (g *Guard) describeStack(ctx context.Context, stackName string) (*cfntypes.Stack, error) {
	out, err := g.clients.CFN.DescribeStacks(ctx, &cloudformation.DescribeStacksInput{
		StackName: aws.String(stackName),
	})
	if err != nil {
		if IsNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	if len(out.Stacks) == 0 {
		return nil, nil
	}
	stack := out.Stacks[0]
	if stack.StackStatus == cfntypes.StackStatusDeleteComplete {
		return nil, nil
	}
	return &stack, nil
}

func stackOutputs(stack *cfntypes.Stack) map[string]string {
	out := make(map[string]string, len(stack.Outputs))
	for _, item := range stack.Outputs {
		if item.OutputKey != nil && item.OutputValue != nil {
			out[*item.OutputKey] = *item.OutputValue
		}
	}
	return out
}

func (g *Guard) ensureStack(
	ctx context.Context,
	stackName string,
	templateFilename string,
	parameters map[string]string,
	tags []cfntypes.Tag,
	capabilities []cfntypes.Capability,
) (map[string]string, error) {
	existing, err := g.describeStack(ctx, stackName)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		existingTags := tagsFromCFN(existing.Tags)
		if existingTags[RunTagKey] != g.run {
			return nil, newTypedError(ErrGuardState, fmt.Sprintf("existing stack %s is not owned by %s", stackName, g.run))
		}
		if mb, ok := existingTags[ManagedByTagKey]; ok && mb != ManagedByTagValue {
			return nil, newTypedError(ErrGuardState, fmt.Sprintf("existing stack %s has conflicting %s=%q", stackName, ManagedByTagKey, mb))
		}
		switch existing.StackStatus {
		case cfntypes.StackStatusCreateComplete, cfntypes.StackStatusUpdateComplete:
			return stackOutputs(existing), nil
		case cfntypes.StackStatusRollbackComplete, cfntypes.StackStatusCreateFailed, cfntypes.StackStatusRollbackFailed:
			if _, err := g.clients.CFN.DeleteStack(ctx, &cloudformation.DeleteStackInput{
				StackName: aws.String(stackName),
			}); err != nil {
				return nil, err
			}
			deleted, err := g.waitUntil(ctx, func() (bool, error) {
				s, err := g.describeStack(ctx, stackName)
				return s == nil, err
			}, g.waitTimeout)
			if err != nil {
				return nil, err
			}
			if !deleted {
				return nil, newGuardError(fmt.Sprintf("timed out deleting failed stack %s before recreate", stackName))
			}
			existing = nil
		case cfntypes.StackStatusDeleteInProgress:
			deleted, err := g.waitUntil(ctx, func() (bool, error) {
				s, err := g.describeStack(ctx, stackName)
				return s == nil, err
			}, g.waitTimeout)
			if err != nil {
				return nil, err
			}
			if !deleted {
				return nil, newGuardError(fmt.Sprintf("timed out waiting for in-progress deletion of stack %s", stackName))
			}
			existing = nil
		case cfntypes.StackStatusCreateInProgress:
		default:
			return nil, newTypedError(ErrGuardState, fmt.Sprintf("stack %s is in unexpected state %s", stackName, existing.StackStatus))
		}
	}

	if existing == nil {
		tplBody, err := LoadTemplate(templateFilename)
		if err != nil {
			return nil, err
		}
		paramKeys := make([]string, 0, len(parameters))
		for k := range parameters {
			paramKeys = append(paramKeys, k)
		}
		sort.Strings(paramKeys)
		cfnParams := make([]cfntypes.Parameter, 0, len(paramKeys))
		for _, k := range paramKeys {
			cfnParams = append(cfnParams, cfntypes.Parameter{
				ParameterKey:   aws.String(k),
				ParameterValue: aws.String(parameters[k]),
			})
		}
		if _, err := g.clients.CFN.CreateStack(ctx, &cloudformation.CreateStackInput{
			StackName:    aws.String(stackName),
			TemplateBody: aws.String(tplBody),
			Parameters:   cfnParams,
			Tags:         tags,
			OnFailure:    cfntypes.OnFailureRollback,
			Capabilities: capabilities,
		}); err != nil {
			return nil, err
		}
	}

	var finalStack *cfntypes.Stack
	completed, err := g.waitUntil(ctx, func() (bool, error) {
		stack, err := g.describeStack(ctx, stackName)
		if err != nil {
			return false, err
		}
		if stack == nil {
			finalStack = nil
			return true, nil
		}
		switch stack.StackStatus {
		case cfntypes.StackStatusCreateComplete,
			cfntypes.StackStatusCreateFailed,
			cfntypes.StackStatusRollbackComplete,
			cfntypes.StackStatusRollbackFailed,
			cfntypes.StackStatusDeleteFailed:
			finalStack = stack
			return true, nil
		default:
			return false, nil
		}
	}, g.waitTimeout)
	if err != nil {
		return nil, err
	}
	if !completed {
		return nil, newGuardError(fmt.Sprintf("timed out waiting for stack %s creation", stackName))
	}
	if finalStack == nil {
		return nil, newGuardError(fmt.Sprintf("stack %s did not reach CREATE_COMPLETE (status=DELETED)", stackName))
	}
	if finalStack.StackStatus != cfntypes.StackStatusCreateComplete {
		return nil, newGuardError(fmt.Sprintf("stack %s did not reach CREATE_COMPLETE (status=%s %s)", stackName, finalStack.StackStatus, aws.ToString(finalStack.StackStatusReason)))
	}
	return stackOutputs(finalStack), nil
}

func (g *Guard) resolveDeadline(deadline *time.Time) (time.Time, error) {
	now := g.clock().UTC()
	if deadline == nil {
		return now.Add(g.ttl).Truncate(time.Second), nil
	}
	dl := deadline.UTC()
	delta := dl.Sub(now)
	if delta <= 0 {
		return time.Time{}, newGuardError(fmt.Sprintf("deadline %s must be in the future (now=%s)", FormatUTC(dl), FormatUTC(now)))
	}
	if delta > MaxTTL {
		return time.Time{}, newGuardError(fmt.Sprintf("deadline %s exceeds maximum %ds runtime bound", FormatUTC(dl), MaxTTLSeconds))
	}
	return dl.Truncate(time.Second), nil
}

func (g *Guard) retryRolePropagation(ctx context.Context, call func() error) error {
	const attempts = 6
	for attempt := 0; attempt < attempts; attempt++ {
		err := call()
		if err == nil {
			return nil
		}
		if IsRolePropagationError(err) && attempt+1 < attempts {
			if sleepErr := g.sleep(ctx, g.pollInterval); sleepErr != nil {
				return sleepErr
			}
			continue
		}
		return err
	}
	return nil
}

func (g *Guard) waitLambdaReady(ctx context.Context, fnName string) (*lambda.GetFunctionConfigurationOutput, error) {
	var latest *lambda.GetFunctionConfigurationOutput
	done, err := g.waitUntil(ctx, func() (bool, error) {
		cfg, err := g.clients.Lambda.GetFunctionConfiguration(ctx, &lambda.GetFunctionConfigurationInput{
			FunctionName: aws.String(fnName),
		})
		if err != nil {
			return false, err
		}
		latest = cfg
		state := cfg.State
		if state == "" {
			state = lambdatypes.StateActive
		}
		upd := cfg.LastUpdateStatus
		if upd == "" {
			upd = lambdatypes.LastUpdateStatusSuccessful
		}
		if state == lambdatypes.StateFailed || upd == lambdatypes.LastUpdateStatusFailed {
			return true, nil
		}
		return state == lambdatypes.StateActive && upd != lambdatypes.LastUpdateStatusInProgress, nil
	}, g.waitTimeout)
	if err != nil {
		return nil, err
	}
	if !done || latest == nil {
		return nil, newGuardError(fmt.Sprintf("timed out waiting for Lambda %s to become Active", fnName))
	}
	if latest.State == lambdatypes.StateFailed || latest.LastUpdateStatus == lambdatypes.LastUpdateStatusFailed {
		reason := aws.ToString(latest.StateReason)
		if reason == "" {
			reason = aws.ToString(latest.LastUpdateStatusReason)
		}
		return nil, newGuardError(fmt.Sprintf("Lambda %s failed activation: %s", fnName, reason))
	}
	return latest, nil
}

func (g *Guard) resolveAvailabilityZone(ctx context.Context) (string, error) {
	if g.availabilityZone != "" {
		return g.availabilityZone, nil
	}
	out, err := g.clients.EC2.DescribeAvailabilityZones(ctx, &ec2.DescribeAvailabilityZonesInput{
		Filters: []ec2types.Filter{
			{Name: aws.String("state"), Values: []string{"available"}},
		},
	})
	if err != nil {
		return "", err
	}
	var names []string
	for _, z := range out.AvailabilityZones {
		name := aws.ToString(z.ZoneName)
		if azRe.MatchString(name) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	if len(names) == 0 {
		return "", newGuardError(fmt.Sprintf("no available Availability Zones found in %s", Region))
	}
	g.availabilityZone = names[0]
	return g.availabilityZone, nil
}

func (g *Guard) verifyGuardStackOutputs(outputs map[string]string) error {
	expected := map[string]string{
		"CleanupRoleArn":   ExpectedCleanupRoleARN(g.account, g.run),
		"SchedulerRoleArn": ExpectedSchedulerRoleARN(g.account, g.run),
		"BoundaryArn":      ExpectedGuardBoundaryARN(g.account, g.run),
		"LogGroupName":     CleanupLogGroupName(g.run),
	}
	for _, key := range []string{"CleanupRoleArn", "SchedulerRoleArn", "BoundaryArn", "LogGroupName"} {
		if actual := outputs[key]; actual != expected[key] {
			return newTypedError(ErrGuardState, fmt.Sprintf("guard stack output %s=%q does not match expected %q", key, actual, expected[key]))
		}
	}
	return nil
}

func (g *Guard) upsertRehearsalSchedule(ctx context.Context, rsched string, fireAt time.Time, target *schedtypes.Target) error {
	_, schedErr := g.clients.Sched.CreateSchedule(ctx, &scheduler.CreateScheduleInput{
		Name:                       aws.String(rsched),
		GroupName:                  aws.String(DefaultScheduleGroup),
		ScheduleExpression:         aws.String(schedulerAtExpression(fireAt)),
		ScheduleExpressionTimezone: aws.String("UTC"),
		FlexibleTimeWindow:         &schedtypes.FlexibleTimeWindow{Mode: schedtypes.FlexibleTimeWindowModeOff},
		ActionAfterCompletion:      schedtypes.ActionAfterCompletionNone,
		State:                      schedtypes.ScheduleStateEnabled,
		Description:                aws.String(fmt.Sprintf("Rehearsal trigger for %s independent cleanup Lambda", g.run)),
		Target:                     target,
	})
	if schedErr == nil {
		return nil
	}
	if ErrorCode(schedErr) != "ConflictException" {
		return schedErr
	}
	conflictStatus, _, conflictReason, err := g.Cleaner().InspectScheduleOwnership(ctx, rsched, ScheduleOwnershipOptions{
		ExpectedReason:      "rehearsal",
		LambdaStatus:        OwnershipOwned,
		SchedulerRoleStatus: OwnershipOwned,
	})
	if err != nil {
		return err
	}
	if conflictStatus != OwnershipOwned {
		return wrapGuardError(ErrGuardState, fmt.Sprintf("refusing to replace an unowned or ambiguous rehearsal schedule: %s", conflictReason), schedErr)
	}
	_, err = g.clients.Sched.UpdateSchedule(ctx, &scheduler.UpdateScheduleInput{
		Name:                       aws.String(rsched),
		GroupName:                  aws.String(DefaultScheduleGroup),
		ScheduleExpression:         aws.String(schedulerAtExpression(fireAt)),
		ScheduleExpressionTimezone: aws.String("UTC"),
		FlexibleTimeWindow:         &schedtypes.FlexibleTimeWindow{Mode: schedtypes.FlexibleTimeWindowModeOff},
		ActionAfterCompletion:      schedtypes.ActionAfterCompletionNone,
		State:                      schedtypes.ScheduleStateEnabled,
		Description:                aws.String(fmt.Sprintf("Rehearsal trigger for %s independent cleanup Lambda", g.run)),
		Target:                     target,
	})
	return err
}
