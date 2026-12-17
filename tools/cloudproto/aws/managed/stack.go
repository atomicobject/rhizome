package managed

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
)

var requiredStackOutputs = []string{
	"ClusterName",
	"CapacityProviderName",
	"RepositoryUri",
	"TaskExecutionRoleArn",
}

func (m *Managed) describeStackIfExists(ctx context.Context) (*cfntypes.Stack, error) {
	resp, err := m.cfn.DescribeStacks(ctx, &cloudformation.DescribeStacksInput{
		StackName: aws.String(m.stackName),
	})
	if err != nil {
		if isStackNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	if len(resp.Stacks) == 0 {
		return nil, nil
	}
	st := resp.Stacks[0]
	if st.StackStatus == cfntypes.StackStatusDeleteComplete {
		return nil, nil
	}
	if aws.ToString(st.StackName) != m.stackName || cfnTagsToMap(st.Tags)["RunId"] != m.run {
		return nil, errf(ErrCleanup, "managed stack ownership mismatch")
	}
	return &st, nil
}

func (m *Managed) ensureStack(
	ctx context.Context,
	existing *cfntypes.Stack,
	selected SelectedInstanceType,
) (map[string]string, error) {
	var stack *cfntypes.Stack
	var err error
	if existing == nil {
		_, err = m.cfn.CreateStack(ctx, &cloudformation.CreateStackInput{
			StackName:    aws.String(m.stackName),
			TemplateBody: aws.String(StackTemplate()),
			Capabilities: []cfntypes.Capability{cfntypes.CapabilityCapabilityNamedIam},
			Parameters: []cfntypes.Parameter{
				{ParameterKey: aws.String("RunId"), ParameterValue: aws.String(m.run)},
				{ParameterKey: aws.String("HostSubnet"), ParameterValue: aws.String(m.network.HostSubnet)},
				{ParameterKey: aws.String("SecurityGroup"), ParameterValue: aws.String(m.network.SecurityGroup)},
				{ParameterKey: aws.String("InstanceType"), ParameterValue: aws.String(selected.InstanceType)},
				{ParameterKey: aws.String("InstanceVCpu"), ParameterValue: aws.String(strconv.FormatInt(int64(selected.VCPUs), 10))},
				{ParameterKey: aws.String("InstanceMemoryMiB"), ParameterValue: aws.String(strconv.FormatInt(selected.MemoryMiB, 10))},
				{ParameterKey: aws.String("ScaleInAfter"), ParameterValue: aws.String(strconv.Itoa(m.scaleInAfter))},
			},
			Tags: []cfntypes.Tag{
				{Key: aws.String("RunId"), Value: aws.String(m.run)},
				{Key: aws.String("Component"), Value: aws.String("managed")},
			},
			OnFailure: cfntypes.OnFailureRollback,
		})
		if err != nil {
			return nil, wrapf(ErrManaged, err, "create stack %s", m.stackName)
		}
		stack, err = m.waitForStackTerminal(ctx, cfntypes.StackStatusCreateComplete)
		if err != nil {
			return nil, err
		}
	} else {
		switch existing.StackStatus {
		case cfntypes.StackStatusCreateInProgress, cfntypes.StackStatusUpdateInProgress:
			stack, err = m.waitForStackTerminal(ctx, cfntypes.StackStatusCreateComplete, cfntypes.StackStatusUpdateComplete)
			if err != nil {
				return nil, err
			}
		case cfntypes.StackStatusCreateComplete, cfntypes.StackStatusUpdateComplete:
			stack = existing
		default:
			return nil, errf(ErrManaged, "existing stack %s is in unhealthy state %q", m.stackName, string(existing.StackStatus))
		}
	}

	outputs, err := m.extractStackOutputs(stack)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	m.stackOutputs = cloneStringMap(outputs)
	m.mu.Unlock()
	return outputs, nil
}

func (m *Managed) ensureStackOutputs(ctx context.Context) (map[string]string, error) {
	m.mu.Lock()
	if m.stackOutputs != nil {
		cached := cloneStringMap(m.stackOutputs)
		m.mu.Unlock()
		return cached, nil
	}
	m.mu.Unlock()

	stack, err := m.describeStackIfExists(ctx)
	if err != nil {
		return nil, err
	}
	if stack == nil || (stack.StackStatus != cfntypes.StackStatusCreateComplete && stack.StackStatus != cfntypes.StackStatusUpdateComplete) {
		return nil, errf(ErrManaged, "stack %s is not active; call Create() first", m.stackName)
	}
	outputs, err := m.extractStackOutputs(stack)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	m.stackOutputs = cloneStringMap(outputs)
	m.mu.Unlock()
	return outputs, nil
}

func (m *Managed) extractStackOutputs(stack *cfntypes.Stack) (map[string]string, error) {
	outputs := make(map[string]string, len(stack.Outputs))
	for _, o := range stack.Outputs {
		outputs[aws.ToString(o.OutputKey)] = aws.ToString(o.OutputValue)
	}
	for _, key := range requiredStackOutputs {
		if outputs[key] == "" {
			return nil, errf(ErrManaged, "stack %s missing required output %q", m.stackName, key)
		}
	}
	return outputs, nil
}

func (m *Managed) waitForStackTerminal(ctx context.Context, successStatuses ...cfntypes.StackStatus) (*cfntypes.Stack, error) {
	deadline := m.now().Add(m.stackTimeout)
	for {
		stack, err := m.describeStackIfExists(ctx)
		if err != nil {
			return nil, err
		}
		if stack == nil {
			return nil, errf(ErrManaged, "stack %s disappeared while waiting", m.stackName)
		}
		for _, want := range successStatuses {
			if stack.StackStatus == want {
				return stack, nil
			}
		}
		status := string(stack.StackStatus)
		if !strings.HasSuffix(status, "_IN_PROGRESS") {
			return nil, errf(ErrManaged, "stack %s entered terminal state %q: %s", m.stackName, status, aws.ToString(stack.StackStatusReason))
		}
		if !m.now().Before(deadline) {
			return nil, errf(ErrManaged, "timed out waiting for stack %s (last status %q)", m.stackName, status)
		}
		if err := m.sleep(ctx, m.pollInterval); err != nil {
			return nil, wrapf(ErrManaged, err, "wait for stack %s", m.stackName)
		}
	}
}

func (m *Managed) deleteStackAndWait(ctx context.Context) error {
	stack, err := m.describeStackIfExists(ctx)
	if err != nil {
		return err
	}
	if stack == nil {
		return nil
	}
	if stack.StackStatus != cfntypes.StackStatusDeleteInProgress {
		if _, err := m.cfn.DeleteStack(ctx, &cloudformation.DeleteStackInput{
			StackName: aws.String(m.stackName),
		}); err != nil {
			return wrapf(ErrCleanup, err, "delete stack %s", m.stackName)
		}
	}

	deadline := m.now().Add(m.stackTimeout)
	for {
		current, err := m.describeStackIfExists(ctx)
		if err != nil {
			return err
		}
		if current == nil || current.StackStatus == cfntypes.StackStatusDeleteComplete {
			return nil
		}
		status := string(current.StackStatus)
		if !strings.HasSuffix(status, "_IN_PROGRESS") {
			return errf(ErrCleanup, "stack %s delete failed with %q: %s", m.stackName, status, aws.ToString(current.StackStatusReason))
		}
		if !m.now().Before(deadline) {
			return errf(ErrCleanup, "timed out deleting stack %s (status=%q)", m.stackName, status)
		}
		if err := m.sleep(ctx, m.pollInterval); err != nil {
			return wrapf(ErrCleanup, err, "wait deleting stack %s", m.stackName)
		}
	}
}

func (m *Managed) verifyCapacityProvider(ctx context.Context) error {
	// ECS rejects a cluster selector combined with a provider list.
	resp, err := m.ecs.DescribeCapacityProviders(ctx, &ecs.DescribeCapacityProvidersInput{
		Cluster: aws.String(m.clusterName),
	})
	if err != nil {
		return wrapf(ErrHostCap, err, "describe capacity providers")
	}
	var cps []ecstypes.CapacityProvider
	for _, cp := range resp.CapacityProviders {
		if aws.ToString(cp.Name) == m.capacityProviderName {
			cps = append(cps, cp)
		}
	}
	if len(resp.Failures) > 0 || aws.ToString(resp.NextToken) != "" || len(cps) != 1 {
		return errf(ErrHostCap, "capacity provider %q not found", m.capacityProviderName)
	}
	cp := cps[0]
	if cp.Status != ecstypes.CapacityProviderStatusActive {
		return errf(ErrHostCap, "capacity provider %q status is %q", m.capacityProviderName, string(cp.Status))
	}
	if cp.ManagedInstancesProvider == nil || cp.ManagedInstancesProvider.InstanceLaunchTemplate == nil {
		return errf(ErrHostCap, "capacity provider must have nitroEnclavesEnabled=True")
	}
	lt := cp.ManagedInstancesProvider.InstanceLaunchTemplate
	if !aws.ToBool(lt.NitroEnclavesEnabled) {
		return errf(ErrHostCap, "capacity provider must have nitroEnclavesEnabled=True")
	}
	var subnets []string
	if lt.NetworkConfiguration != nil {
		subnets = lt.NetworkConfiguration.Subnets
	}
	if len(subnets) != 1 || subnets[0] != m.network.HostSubnet {
		return errf(ErrHostCap, "capacity provider subnets must be exactly [%q], got %v", m.network.HostSubnet, subnets)
	}
	if lt.LocalStorageConfiguration != nil && lt.LocalStorageConfiguration.UseLocalStorage {
		return errf(ErrHostCap, "capacity provider cannot enable useLocalStorage alongside Nitro Sandboxes")
	}
	return nil
}

func (m *Managed) verifyStackRoleBoundaries(ctx context.Context, outputs map[string]string) error {
	accountID, err := m.getAccountID(ctx)
	if err != nil {
		return err
	}
	type roleBoundary struct {
		roleName    string
		boundaryARN string
	}
	fallback := func(outputKey, suffix string) string {
		if v := outputs[outputKey]; v != "" {
			return v
		}
		return fmt.Sprintf("arn:aws:iam::%s:policy/%s-%s", accountID, m.run, suffix)
	}
	expectedRoles := []roleBoundary{
		{m.run + "-ecs-instance-role", fallback("InstancePermissionsBoundaryArn", "ecs-instance-boundary")},
		{m.run + "-ecs-infra-role", fallback("InfrastructurePermissionsBoundaryArn", "ecs-infra-boundary")},
		{m.run + "-ecs-exec-role", fallback("TaskExecutionPermissionsBoundaryArn", "ecs-exec-boundary")},
	}
	for _, rb := range expectedRoles {
		resp, err := m.iam.GetRole(ctx, &iam.GetRoleInput{RoleName: aws.String(rb.roleName)})
		if err != nil {
			return wrapf(ErrValidation, err, "managed stack role %q could not be verified", rb.roleName)
		}
		actualBoundary := ""
		if resp != nil && resp.Role != nil && resp.Role.PermissionsBoundary != nil {
			actualBoundary = aws.ToString(resp.Role.PermissionsBoundary.PermissionsBoundaryArn)
		}
		if actualBoundary != rb.boundaryARN {
			return errf(
				ErrValidation,
				"managed stack role %q permissions boundary mismatch: expected %q, got %q",
				rb.roleName, rb.boundaryARN, actualBoundary,
			)
		}
	}
	return nil
}

func cloneStringMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
