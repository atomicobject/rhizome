package identity

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
)

func (i *Identity) describeStack(ctx context.Context) (*cfntypes.Stack, error) {
	resp, err := i.clients.cfn.DescribeStacks(ctx, &cloudformation.DescribeStacksInput{
		StackName: aws.String(i.stackName),
	})
	if err != nil {
		if awsErrorCode(err) == "ValidationError" && strings.Contains(awsErrorMessage(err), "does not exist") {
			return nil, nil
		}
		return nil, err
	}
	if resp == nil || len(resp.Stacks) == 0 {
		return nil, nil
	}
	stack := resp.Stacks[0]
	runTag := ""
	for _, tag := range stack.Tags {
		if aws.ToString(tag.Key) == "RunId" {
			runTag = aws.ToString(tag.Value)
			break
		}
	}
	if aws.ToString(stack.StackName) != i.stackName || runTag != i.run {
		return nil, errors.New("identity stack name or RunId mismatch")
	}
	return &stack, nil
}

func (i *Identity) stackFailureSummary(ctx context.Context) string {
	resp, err := i.clients.cfn.DescribeStackEvents(ctx, &cloudformation.DescribeStackEventsInput{
		StackName: aws.String(i.stackName),
	})
	if err != nil || resp == nil {
		return "stack event details unavailable"
	}
	var reasons []string
	for _, ev := range resp.StackEvents {
		status := string(ev.ResourceStatus)
		reason := aws.ToString(ev.ResourceStatusReason)
		if strings.HasSuffix(status, "_FAILED") && reason != "" {
			reasons = append(reasons, fmt.Sprintf("%s: %s", aws.ToString(ev.LogicalResourceId), reason))
			if len(reasons) >= 5 {
				break
			}
		}
	}
	if len(reasons) == 0 {
		return "no failure event reason recorded"
	}
	return strings.Join(reasons, "; ")
}

func (i *Identity) waiterDelays() (time.Duration, time.Duration) {
	delay := i.waiterDelay
	if delay <= 0 {
		delay = time.Millisecond
	}
	return delay, delay
}

func (i *Identity) waitStack(ctx context.Context, waiterName string) error {
	minDelay, maxDelay := i.waiterDelays()
	input := &cloudformation.DescribeStacksInput{StackName: aws.String(i.stackName)}

	var err error
	switch waiterName {
	case "stack_create_complete":
		w := cloudformation.NewStackCreateCompleteWaiter(i.clients.cfn, func(o *cloudformation.StackCreateCompleteWaiterOptions) {
			o.MinDelay = minDelay
			o.MaxDelay = maxDelay
		})
		err = w.Wait(ctx, input, i.waiterMaxWait)
	case "stack_update_complete":
		w := cloudformation.NewStackUpdateCompleteWaiter(i.clients.cfn, func(o *cloudformation.StackUpdateCompleteWaiterOptions) {
			o.MinDelay = minDelay
			o.MaxDelay = maxDelay
		})
		err = w.Wait(ctx, input, i.waiterMaxWait)
	case "stack_delete_complete":
		w := cloudformation.NewStackDeleteCompleteWaiter(i.clients.cfn, func(o *cloudformation.StackDeleteCompleteWaiterOptions) {
			o.MinDelay = minDelay
			o.MaxDelay = maxDelay
		})
		err = w.Wait(ctx, input, i.waiterMaxWait)
	default:
		return fmt.Errorf("unsupported CloudFormation waiter %q", waiterName)
	}
	if err != nil {
		summary := i.stackFailureSummary(ctx)
		return fmt.Errorf("CloudFormation %s failed for %s: %s: %w", waiterName, i.stackName, summary, err)
	}
	return nil
}

func (i *Identity) deleteStackIfPresent(ctx context.Context) error {
	stack, err := i.describeStack(ctx)
	if err != nil || stack == nil {
		return err
	}
	if stack.StackStatus == cfntypes.StackStatusDeleteComplete {
		return nil
	}
	if stack.StackStatus != cfntypes.StackStatusDeleteInProgress {
		if _, err := i.clients.cfn.DeleteStack(ctx, &cloudformation.DeleteStackInput{
			StackName: aws.String(i.stackName),
		}); err != nil {
			return err
		}
	}
	if err := i.waitStack(ctx, "stack_delete_complete"); err != nil {
		if awsErrorCode(err) == "ValidationError" && strings.Contains(awsErrorMessage(err), "does not exist") {
			return nil
		}
		return err
	}
	return nil
}

func (i *Identity) ensureStack(ctx context.Context) (StackOutputs, error) {
	templateBytes, err := os.ReadFile(filepath.Join(i.awsDir, "identity-stack.yaml"))
	if err != nil {
		return StackOutputs{}, fmt.Errorf("read identity-stack.yaml: %w", err)
	}
	templateBody := string(templateBytes)
	parameters := []cfntypes.Parameter{
		{ParameterKey: aws.String("RunId"), ParameterValue: aws.String(i.run)},
		{ParameterKey: aws.String("LambdaBucket"), ParameterValue: aws.String(i.bucket)},
		{ParameterKey: aws.String("NormalZipKey"), ParameterValue: aws.String(i.normalZipKey)},
		{ParameterKey: aws.String("AlwaysAllowZipKey"), ParameterValue: aws.String(i.alwaysAllowZipKey)},
		{ParameterKey: aws.String("LambdaArchitecture"), ParameterValue: aws.String(i.architecture)},
	}
	capabilities := []cfntypes.Capability{cfntypes.CapabilityCapabilityNamedIam}
	tags := []cfntypes.Tag{{Key: aws.String("RunId"), Value: aws.String(i.run)}}

	existing, err := i.describeStack(ctx)
	if err != nil {
		return StackOutputs{}, err
	}
	if existing != nil {
		switch existing.StackStatus {
		case cfntypes.StackStatusRollbackComplete,
			cfntypes.StackStatusCreateFailed,
			cfntypes.StackStatusDeleteFailed,
			cfntypes.StackStatusDeleteInProgress:
			if err := i.deleteStackIfPresent(ctx); err != nil {
				return StackOutputs{}, err
			}
			existing = nil
		case cfntypes.StackStatusCreateComplete, cfntypes.StackStatusUpdateComplete:
			_, err := i.clients.cfn.UpdateStack(ctx, &cloudformation.UpdateStackInput{
				StackName:    aws.String(i.stackName),
				TemplateBody: aws.String(templateBody),
				Parameters:   parameters,
				Capabilities: capabilities,
				Tags:         tags,
			})
			if err != nil {
				if !(awsErrorCode(err) == "ValidationError" && strings.Contains(awsErrorMessage(err), "No updates are to be performed")) {
					return StackOutputs{}, err
				}
			} else if err := i.waitStack(ctx, "stack_update_complete"); err != nil {
				return StackOutputs{}, err
			}
		default:
			return StackOutputs{}, fmt.Errorf("identity stack %s in unexpected status %s", i.stackName, existing.StackStatus)
		}
	}

	if existing == nil {
		if _, err := i.clients.cfn.CreateStack(ctx, &cloudformation.CreateStackInput{
			StackName:    aws.String(i.stackName),
			TemplateBody: aws.String(templateBody),
			Parameters:   parameters,
			Capabilities: capabilities,
			Tags:         tags,
			OnFailure:    cfntypes.OnFailureRollback,
		}); err != nil {
			return StackOutputs{}, err
		}
		if err := i.waitStack(ctx, "stack_create_complete"); err != nil {
			return StackOutputs{}, err
		}
	}

	finalStack, err := i.describeStack(ctx)
	if err != nil {
		return StackOutputs{}, err
	}
	if finalStack == nil {
		return StackOutputs{}, fmt.Errorf("identity stack %s missing after deployment", i.stackName)
	}
	return ParseStackOutputs(finalStack.Outputs, i.run)
}

func (i *Identity) tagBoundaryPolicy(ctx context.Context, outputs StackOutputs) error {
	_, err := i.clients.iam.TagPolicy(ctx, &iam.TagPolicyInput{
		PolicyArn: aws.String(outputs.AuthorizerBoundaryARN),
		Tags:      []iamtypes.Tag{{Key: aws.String("RunId"), Value: aws.String(i.run)}},
	})
	return err
}
