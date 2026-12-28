package managed

import (
	"context"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ecs"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
)

func (m *Managed) Prepare(ctx context.Context, vault, issuerHex string) (map[string]string, error) {
	vaultID, err := ValidateVaultID(vault)
	if err != nil {
		return nil, err
	}
	normalizedIssuer, err := ValidateIssuerHex(issuerHex)
	if err != nil {
		return nil, err
	}
	outputs, err := m.ensureStackOutputs(ctx)
	if err != nil {
		return nil, err
	}
	readerImage, err := m.resolveCachedImage(ctx, outputs["RepositoryUri"], &m.readerImageRef, "reader")
	if err != nil {
		return nil, err
	}
	roleName, roleARN, boundaryName, boundaryARN, err := m.ensureVaultTaskRole(ctx, vaultID)
	if err != nil {
		return nil, err
	}

	baseParams := ReaderTaskDefParams{
		Run:              m.run,
		Vault:            vaultID,
		IssuerHex:        normalizedIssuer,
		Bucket:           m.bucket,
		Region:           m.region,
		ImageRef:         readerImage,
		ExecutionRoleARN: outputs["TaskExecutionRoleArn"],
		TaskRoleARN:      roleARN,
		CPU:              m.readerCPU,
		Memory:           m.readerMemory,
		TmpfsSizeMiB:     m.tmpfsSizeMiB,
	}
	unsignedIn := BuildReaderTaskDefinition(baseParams)
	if err := VerifyReaderTaskDefinition(
		registerInputAsTaskDefinition(unsignedIn),
		vaultID, normalizedIssuer, m.bucket, m.region, m.tmpfsSizeMiB, false,
	); err != nil {
		return nil, err
	}
	unsignedJSON, err := marshalTaskDefForGenpolicy(unsignedIn)
	if err != nil {
		return nil, wrapf(ErrLaunch, err, "marshal reader task definition")
	}
	attestationB64, pcr17, err := m.generateAttestation(ctx, unsignedJSON)
	if err != nil {
		return nil, err
	}

	signedParams := baseParams
	signedParams.AttestationPolicyB64 = attestationB64
	signedIn := BuildReaderTaskDefinition(signedParams)
	if err := VerifyReaderTaskDefinition(
		registerInputAsTaskDefinition(signedIn),
		vaultID, normalizedIssuer, m.bucket, m.region, m.tmpfsSizeMiB, true,
	); err != nil {
		return nil, err
	}
	signedIn.Tags = []ecstypes.Tag{
		{Key: aws.String("RunId"), Value: aws.String(m.run)},
		{Key: aws.String("Vault"), Value: aws.String(vaultID)},
		{Key: aws.String("Role"), Value: aws.String("reader")},
	}
	resp, err := m.ecs.RegisterTaskDefinition(ctx, signedIn)
	if err != nil {
		return nil, wrapf(ErrLaunch, err, "register reader task definition")
	}
	if resp == nil || resp.TaskDefinition == nil || aws.ToString(resp.TaskDefinition.TaskDefinitionArn) == "" {
		return nil, errf(ErrLaunch, "RegisterTaskDefinition returned no taskDefinitionArn")
	}
	if err := VerifyReaderTaskDefinition(
		resp.TaskDefinition,
		vaultID, normalizedIssuer, m.bucket, m.region, m.tmpfsSizeMiB, true,
	); err != nil {
		return nil, err
	}

	m.mu.Lock()
	m.prepared[vaultID] = PreparedVault{
		Vault:                vaultID,
		IssuerHex:            normalizedIssuer,
		TaskRoleName:         roleName,
		TaskRoleARN:          roleARN,
		TaskDefinitionFamily: aws.ToString(signedIn.Family),
		TaskDefinitionARN:    aws.ToString(resp.TaskDefinition.TaskDefinitionArn),
		ImageRef:             readerImage,
		PCR17:                pcr17,
		AttestationPolicyB64: attestationB64,
		TaskBoundaryName:     boundaryName,
		TaskBoundaryARN:      boundaryARN,
	}
	m.mu.Unlock()
	return map[string]string{
		"pcr17":             pcr17,
		"pcr8_service_name": ExpectedPCR8ServiceName,
	}, nil
}

func (m *Managed) Start(ctx context.Context, vault string) (string, error) {
	vaultID, err := ValidateVaultID(vault)
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	prepared, ok := m.prepared[vaultID]
	m.mu.Unlock()
	if !ok {
		return "", errf(ErrLaunch, "vault %q must be prepared before Start()", vaultID)
	}
	if err := m.assertHostLimits(ctx); err != nil {
		return "", err
	}
	resp, err := m.ecs.RunTask(ctx, &ecs.RunTaskInput{
		Cluster:        aws.String(m.clusterName),
		TaskDefinition: aws.String(prepared.TaskDefinitionARN),
		Count:          aws.Int32(1),
		CapacityProviderStrategy: []ecstypes.CapacityProviderStrategyItem{
			{CapacityProvider: aws.String(m.capacityProviderName), Weight: 1},
		},
		NetworkConfiguration: &ecstypes.NetworkConfiguration{
			AwsvpcConfiguration: &ecstypes.AwsVpcConfiguration{
				Subnets:        []string{m.network.TaskSubnet},
				SecurityGroups: []string{m.network.SecurityGroup},
				AssignPublicIp: ecstypes.AssignPublicIpDisabled,
			},
		},
		EnableExecuteCommand: false,
		PropagateTags:        ecstypes.PropagateTagsTaskDefinition,
		Group:                aws.String(fmt.Sprintf("%s:reader:%s", m.run, vaultID)),
		StartedBy:            aws.String(m.run),
		Tags: []ecstypes.Tag{
			{Key: aws.String("RunId"), Value: aws.String(m.run)},
			{Key: aws.String("Vault"), Value: aws.String(vaultID)},
			{Key: aws.String("Role"), Value: aws.String("reader")},
		},
	})
	if err != nil {
		return "", wrapf(ErrLaunch, err, "RunTask failed for vault %q", vaultID)
	}
	if len(resp.Failures) > 0 || len(resp.Tasks) != 1 || aws.ToString(resp.Tasks[0].TaskArn) == "" {
		return "", errf(ErrLaunch, "RunTask failed for vault %q: failures=%+v", vaultID, resp.Failures)
	}
	task := resp.Tasks[0]
	taskARN := aws.ToString(task.TaskArn)
	if err := verifyLaunchedTaskConfidential(task); err != nil {
		m.bestEffortStopTask(ctx, taskARN, m.run+" failed confidentiality or host-cap verification")
		return "", err
	}
	if err := m.assertHostLimits(ctx); err != nil {
		m.bestEffortStopTask(ctx, taskARN, m.run+" failed confidentiality or host-cap verification")
		return "", err
	}
	return taskARN, nil
}

func (m *Managed) Stop(ctx context.Context, handle string) error {
	if err := m.validateTaskHandle(handle); err != nil {
		return err
	}
	_, err := m.ecs.StopTask(ctx, &ecs.StopTaskInput{
		Cluster: aws.String(m.clusterName),
		Task:    aws.String(handle),
		Reason:  aws.String(m.run + " stop requested"),
	})
	if err == nil {
		return nil
	}
	code := clientErrorCode(err)
	msg := strings.ToLower(clientErrorMessage(err))
	if code == "TaskNotFoundException" || code == "ClusterNotFoundException" ||
		(code == "ClientException" && (strings.Contains(msg, "not found") || strings.Contains(msg, "already stopped"))) {
		return nil
	}
	return wrapf(ErrManaged, err, "StopTask failed for %s", handle)
}

func (m *Managed) bestEffortStopTask(ctx context.Context, taskARN, reason string) {
	_, _ = m.ecs.StopTask(ctx, &ecs.StopTaskInput{
		Cluster: aws.String(m.clusterName),
		Task:    aws.String(taskARN),
		Reason:  aws.String(reason),
	})
}

func (m *Managed) Floor(ctx context.Context, n int) error {
	if n < 0 {
		return errf(ErrValidation, "floor count cannot be negative: %d", n)
	}
	if n > HostCapMaxHosts {
		return errf(ErrHostCap, "requested host floor %d exceeds R2 host cap of %d", n, HostCapMaxHosts)
	}
	active, err := m.Reservations(ctx)
	if err != nil {
		return err
	}
	if len(active) > n {
		for _, arn := range active[n:] {
			if err := m.Stop(ctx, arn); err != nil {
				return err
			}
		}
		m.mu.Lock()
		m.reservations = append([]string(nil), active[:n]...)
		m.mu.Unlock()
		return nil
	}
	if len(active) < n {
		if err := m.assertHostLimits(ctx); err != nil {
			return err
		}
		tdARN, err := m.ensureReservationTaskDefinition(ctx)
		if err != nil {
			return err
		}
		needed := n - len(active)
		resp, err := m.ecs.RunTask(ctx, &ecs.RunTaskInput{
			Cluster:        aws.String(m.clusterName),
			TaskDefinition: aws.String(tdARN),
			Count:          aws.Int32(int32(needed)),
			CapacityProviderStrategy: []ecstypes.CapacityProviderStrategyItem{
				{CapacityProvider: aws.String(m.capacityProviderName), Weight: 1},
			},
			NetworkConfiguration: &ecstypes.NetworkConfiguration{
				AwsvpcConfiguration: &ecstypes.AwsVpcConfiguration{
					Subnets:        []string{m.network.TaskSubnet},
					SecurityGroups: []string{m.network.SecurityGroup},
					AssignPublicIp: ecstypes.AssignPublicIpDisabled,
				},
			},
			PlacementConstraints: []ecstypes.PlacementConstraint{
				{Type: ecstypes.PlacementConstraintTypeDistinctInstance},
			},
			EnableExecuteCommand: false,
			PropagateTags:        ecstypes.PropagateTagsTaskDefinition,
			Group:                aws.String(m.run + ":reserve"),
			StartedBy:            aws.String(m.run),
			Tags: []ecstypes.Tag{
				{Key: aws.String("RunId"), Value: aws.String(m.run)},
				{Key: aws.String("Role"), Value: aws.String("reservation")},
			},
		})
		if err != nil {
			return wrapf(ErrLaunch, err, "launch %d reservation task(s)", needed)
		}
		var launched []string
		for _, task := range resp.Tasks {
			if arn := aws.ToString(task.TaskArn); arn != "" {
				launched = append(launched, arn)
			}
		}
		rollback := func() {
			for _, arn := range launched {
				m.bestEffortStopTask(ctx, arn, m.run+" reservation launch rollback")
			}
		}
		if len(resp.Failures) > 0 || len(resp.Tasks) != needed {
			rollback()
			return errf(ErrLaunch, "failed to launch %d reservation task(s): failures=%+v", needed, resp.Failures)
		}
		for _, task := range resp.Tasks {
			if err := verifyLaunchedTaskConfidential(task); err != nil {
				rollback()
				return err
			}
		}
		if err := m.assertHostLimits(ctx); err != nil {
			rollback()
			return err
		}
		combined := append(append([]string(nil), active...), launched...)
		m.mu.Lock()
		m.reservations = combined
		m.mu.Unlock()
		return nil
	}
	m.mu.Lock()
	m.reservations = append([]string(nil), active...)
	m.mu.Unlock()
	return nil
}

func (m *Managed) Hosts(ctx context.Context) ([]string, error) {
	arns, err := m.listClusterContainerInstanceARNs(ctx)
	if err != nil {
		return nil, err
	}
	if len(arns) == 0 {
		return []string{}, nil
	}
	ids := make(map[string]struct{})
	for start := 0; start < len(arns); start += 100 {
		end := start + 100
		if end > len(arns) {
			end = len(arns)
		}
		resp, err := m.ecs.DescribeContainerInstances(ctx, &ecs.DescribeContainerInstancesInput{
			Cluster:            aws.String(m.clusterName),
			ContainerInstances: arns[start:end],
		})
		if err != nil {
			return nil, wrapf(ErrManaged, err, "describe container instances")
		}
		for _, ci := range resp.ContainerInstances {
			status := aws.ToString(ci.Status)
			if status == "INACTIVE" || status == "REGISTRATION_FAILED" {
				continue
			}
			ident := aws.ToString(ci.Ec2InstanceId)
			if ident == "" {
				ident = aws.ToString(ci.ContainerInstanceArn)
			}
			if ident != "" {
				ids[ident] = struct{}{}
			}
		}
	}
	return sortedKeys(ids), nil
}

func (m *Managed) Healthy(ctx context.Context, handle string) (bool, error) {
	if err := m.validateTaskHandle(handle); err != nil {
		return false, nil
	}
	resp, err := m.ecs.DescribeTasks(ctx, &ecs.DescribeTasksInput{
		Cluster: aws.String(m.clusterName),
		Tasks:   []string{handle},
	})
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return false, nil
	}
	if len(resp.Failures) > 0 || len(resp.Tasks) != 1 {
		return false, nil
	}
	task := resp.Tasks[0]
	if aws.ToString(task.LastStatus) != "RUNNING" || aws.ToString(task.DesiredStatus) != "RUNNING" {
		return false, nil
	}
	if task.HealthStatus == ecstypes.HealthStatusUnhealthy {
		return false, nil
	}
	if task.TrustedExecutionSummary == nil ||
		task.TrustedExecutionSummary.IsolationMode != ExpectedIsolationMode ||
		task.TrustedExecutionSummary.AttestationPolicyStatus != ExpectedAttestationStatus {
		return false, nil
	}
	if len(task.Containers) == 0 {
		return false, nil
	}
	for _, c := range task.Containers {
		if aws.ToString(c.LastStatus) != "RUNNING" || c.ExitCode != nil {
			return false, nil
		}
	}
	return true, nil
}
