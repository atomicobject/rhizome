package guard

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/aws/aws-sdk-go-v2/service/scheduler"
	schedtypes "github.com/aws/aws-sdk-go-v2/service/scheduler/types"
)

func (g *Guard) requireInstalledGuard(ctx context.Context) (*GuardInstallation, error) {
	gstack := GuardStackName(g.run)
	fnName := CleanupLambdaName(g.run)
	schedName := ExpiryScheduleName(g.run)

	stack, err := g.describeStack(ctx, gstack)
	if err != nil {
		return nil, err
	}
	if stack == nil || stack.StackStatus != cfntypes.StackStatusCreateComplete {
		return nil, newTypedError(ErrGuardState, fmt.Sprintf("expiry guard stack %s is not installed; call guard.Install() first", gstack))
	}
	stackTags := tagsFromCFN(stack.Tags)
	if stackTags[RunTagKey] != g.run {
		return nil, newTypedError(ErrGuardState, fmt.Sprintf("expiry guard stack %s is not owned by %s", gstack, g.run))
	}
	if mb, ok := stackTags[ManagedByTagKey]; ok && mb != ManagedByTagValue {
		return nil, newTypedError(ErrGuardState, fmt.Sprintf("expiry guard stack %s has conflicting %s", gstack, ManagedByTagKey))
	}
	outputs := stackOutputs(stack)
	if err := g.verifyGuardStackOutputs(outputs); err != nil {
		return nil, err
	}

	cleaner := g.Cleaner()
	for _, roleName := range []string{CleanupRoleName(g.run), SchedulerRoleName(g.run)} {
		rStatus, _, rReason, err := cleaner.InspectGuardRoleOwnership(ctx, roleName)
		if err != nil {
			return nil, err
		}
		if rStatus != OwnershipOwned {
			return nil, newTypedError(ErrGuardState, fmt.Sprintf("expiry guard role %s ownership check failed: %s", roleName, rReason))
		}
	}

	fnStatus, fnCfg, fnReason, err := cleaner.InspectCleanupLambdaOwnership(ctx, OwnershipOwned)
	if err != nil {
		return nil, err
	}
	if fnStatus != OwnershipOwned || fnCfg == nil {
		return nil, newTypedError(ErrGuardState, fmt.Sprintf("expiry cleanup Lambda %s is not validly installed (%s); call guard.Install() first", fnName, fnReason))
	}
	if fnCfg.State != "" && fnCfg.State != lambdatypes.StateActive {
		return nil, newTypedError(ErrGuardState, fmt.Sprintf("expiry cleanup Lambda %s is not Active (state=%s)", fnName, fnCfg.State))
	}

	var envVars map[string]string
	if fnCfg.Environment != nil {
		envVars = fnCfg.Environment.Variables
	}
	deadlineUTC := envVars["DEADLINE_UTC"]
	if _, err := ParseUTC(deadlineUTC, "DEADLINE_UTC"); err != nil {
		return nil, wrapGuardError(ErrGuardState, fmt.Sprintf("expiry cleanup Lambda %s has invalid DEADLINE_UTC", fnName), err)
	}
	authSecret, err := ValidateEventAuthSecret(envVars[EventAuthSecretEnv])
	if err != nil {
		return nil, err
	}

	schedStatus, schedCfg, schedReason, err := cleaner.InspectScheduleOwnership(ctx, schedName, ScheduleOwnershipOptions{
		ExpectedReason:      "expiry",
		LambdaStatus:        OwnershipOwned,
		SchedulerRoleStatus: OwnershipOwned,
	})
	if err != nil {
		return nil, err
	}
	if schedStatus != OwnershipOwned || schedCfg == nil {
		return nil, newTypedError(ErrGuardState, fmt.Sprintf("expiry schedule %s is not validly installed (%s); call guard.Install() first", schedName, schedReason))
	}
	if schedCfg.State != schedtypes.ScheduleStateEnabled {
		return nil, newTypedError(ErrGuardState, fmt.Sprintf("expiry schedule %s is not ENABLED (state=%s)", schedName, schedCfg.State))
	}

	var rawInput string
	if schedCfg.Target != nil {
		rawInput = aws.ToString(schedCfg.Target.Input)
	}
	schedPayload, ok := ParseJSONObject([]byte(rawInput))
	if !ok {
		return nil, newTypedError(ErrGuardState, fmt.Sprintf("expiry schedule %s payload must be a valid JSON object", schedName))
	}
	if gotDeadline, _ := schedPayload["deadline_utc"].(string); gotDeadline != deadlineUTC {
		return nil, newTypedError(ErrGuardState, fmt.Sprintf("expiry schedule %s deadline_utc %q does not match Lambda DEADLINE_UTC %q", schedName, gotDeadline, deadlineUTC))
	}
	macValid, err := VerifyEventAuthMAC(authSecret, schedPayload)
	if err != nil || !macValid {
		return nil, newTypedError(ErrGuardState, fmt.Sprintf("expiry schedule %s payload failed event authentication verification", schedName))
	}

	g.eventAuthSecret = authSecret
	info := &GuardInstallation{
		Run:                g.run,
		Account:            g.account,
		Region:             Region,
		StackName:          gstack,
		LambdaName:         fnName,
		LambdaARN:          aws.ToString(fnCfg.FunctionArn),
		ScheduleName:       schedName,
		ScheduleExpression: aws.ToString(schedCfg.ScheduleExpression),
		DeadlineUTC:        deadlineUTC,
		CleanupRoleARN:     outputs["CleanupRoleArn"],
		SchedulerRoleARN:   outputs["SchedulerRoleArn"],
		BoundaryARN:        outputs["BoundaryArn"],
		LogGroupName:       outputs["LogGroupName"],
	}
	g.guardInfo = info
	return info, nil
}

func (g *Guard) Install(ctx context.Context, bootstrapPath string) error {
	zipBytes, err := PackageCleanupLambda(bootstrapPath)
	if err != nil {
		return err
	}
	_, err = g.InstallWithZip(ctx, zipBytes, nil)
	return err
}

func (g *Guard) InstallWithDeadline(ctx context.Context, bootstrapPath string, deadline time.Time) (*GuardInstallation, error) {
	zipBytes, err := PackageCleanupLambda(bootstrapPath)
	if err != nil {
		return nil, err
	}
	return g.InstallWithZip(ctx, zipBytes, &deadline)
}

func (g *Guard) InstallWithZip(ctx context.Context, zipBytes []byte, deadline *time.Time) (*GuardInstallation, error) {
	if _, err := g.VerifyAccount(ctx); err != nil {
		return nil, err
	}
	if len(zipBytes) == 0 {
		return nil, newGuardError("cleanup Lambda deployment zip must not be empty")
	}
	resolvedDeadline, err := g.resolveDeadline(deadline)
	if err != nil {
		return nil, err
	}
	expiresAt := FormatUTC(resolvedDeadline)

	gstack := GuardStackName(g.run)
	cleaner := g.Cleaner()
	existingGstack, err := g.describeStack(ctx, gstack)
	if err != nil {
		return nil, err
	}
	needsFreshStack := existingGstack == nil ||
		existingGstack.StackStatus == cfntypes.StackStatusRollbackComplete ||
		existingGstack.StackStatus == cfntypes.StackStatusCreateFailed ||
		existingGstack.StackStatus == cfntypes.StackStatusRollbackFailed ||
		existingGstack.StackStatus == cfntypes.StackStatusDeleteInProgress
	if needsFreshStack {
		for _, roleName := range []string{CleanupRoleName(g.run), SchedulerRoleName(g.run)} {
			rStatus, _, rReason, err := cleaner.InspectGuardRoleOwnership(ctx, roleName)
			if err != nil {
				return nil, err
			}
			if rStatus != OwnershipMissing {
				return nil, newTypedError(ErrGuardState, fmt.Sprintf("refusing to install guard stack %s: conflicting pre-existing role %s (%s)", gstack, roleName, firstNonEmpty(rReason, string(rStatus))))
			}
		}
	}

	outputs, err := g.ensureStack(
		ctx,
		gstack,
		"guard_stack.json",
		map[string]string{"RunId": g.run, "ExpiresAt": expiresAt},
		baseCFNTags(g.run, gstack, expiresAt, "", ""),
		[]cfntypes.Capability{cfntypes.CapabilityCapabilityNamedIam},
	)
	if err != nil {
		return nil, err
	}
	if err := g.verifyGuardStackOutputs(outputs); err != nil {
		return nil, err
	}
	for _, roleName := range []string{CleanupRoleName(g.run), SchedulerRoleName(g.run)} {
		rStatus, _, rReason, err := cleaner.InspectGuardRoleOwnership(ctx, roleName)
		if err != nil {
			return nil, err
		}
		if rStatus != OwnershipOwned {
			return nil, newTypedError(ErrGuardState, fmt.Sprintf("guard role %s failed ownership verification after stack ensure: %s", roleName, rReason))
		}
	}

	cleanupRoleARN := outputs["CleanupRoleArn"]
	schedulerRoleARN := outputs["SchedulerRoleArn"]
	boundaryARN := outputs["BoundaryArn"]
	logGroupName := outputs["LogGroupName"]

	fnName := CleanupLambdaName(g.run)
	authSecret, err := randomHex(32)
	if err != nil {
		return nil, err
	}
	envVars := map[string]string{
		"RUN_ID":           g.run,
		"EXPECTED_ACCOUNT": g.account,
		"EXPECTED_REGION":  Region,
		"DEADLINE_UTC":     expiresAt,
		EventAuthSecretEnv: authSecret,
	}
	fnTags := map[string]string{
		RunTagKey:       g.run,
		"Name":          fnName,
		ManagedByTagKey: ManagedByTagValue,
		ExpiresAtTagKey: expiresAt,
	}

	createErr := g.retryRolePropagation(ctx, func() error {
		_, err := g.clients.Lambda.CreateFunction(ctx, &lambda.CreateFunctionInput{
			FunctionName:  aws.String(fnName),
			Runtime:       lambdatypes.RuntimeProvidedal2023,
			Architectures: []lambdatypes.Architecture{lambdatypes.ArchitectureArm64},
			Role:          aws.String(cleanupRoleARN),
			Handler:       aws.String(LambdaHandler),
			Code:          &lambdatypes.FunctionCode{ZipFile: zipBytes},
			Description:   aws.String("Run-scoped independent expiry cleanup for " + g.run),
			Timeout:       aws.Int32(LambdaTimeoutSeconds),
			MemorySize:    aws.Int32(LambdaMemoryMB),
			Environment:   &lambdatypes.Environment{Variables: envVars},
			Tags:          fnTags,
		})
		return err
	})
	if createErr != nil {
		if ErrorCode(createErr) != "ResourceConflictException" {
			return nil, createErr
		}
		fnStatus, _, fnReason, err := cleaner.InspectCleanupLambdaOwnership(ctx, OwnershipOwned)
		if err != nil {
			return nil, err
		}
		if fnStatus != OwnershipOwned {
			return nil, wrapGuardError(ErrGuardState, fmt.Sprintf("refusing to replace an unowned or ambiguous cleanup function: %s", fnReason), createErr)
		}
		if _, err := g.clients.Lambda.UpdateFunctionCode(ctx, &lambda.UpdateFunctionCodeInput{
			FunctionName:  aws.String(fnName),
			ZipFile:       zipBytes,
			Architectures: []lambdatypes.Architecture{lambdatypes.ArchitectureArm64},
		}); err != nil {
			return nil, err
		}
		if _, err := g.waitLambdaReady(ctx, fnName); err != nil {
			return nil, err
		}
		if _, err := g.clients.Lambda.UpdateFunctionConfiguration(ctx, &lambda.UpdateFunctionConfigurationInput{
			FunctionName: aws.String(fnName),
			Role:         aws.String(cleanupRoleARN),
			Runtime:      lambdatypes.RuntimeProvidedal2023,
			Handler:      aws.String(LambdaHandler),
			Timeout:      aws.Int32(LambdaTimeoutSeconds),
			MemorySize:   aws.Int32(LambdaMemoryMB),
			Environment:  &lambdatypes.Environment{Variables: envVars},
		}); err != nil {
			return nil, err
		}
		cfg, err := g.waitLambdaReady(ctx, fnName)
		if err != nil {
			return nil, err
		}
		if _, err := g.clients.Lambda.TagResource(ctx, &lambda.TagResourceInput{
			Resource: cfg.FunctionArn,
			Tags:     fnTags,
		}); err != nil {
			return nil, err
		}
	}

	fnCfg, err := g.waitLambdaReady(ctx, fnName)
	if err != nil {
		return nil, err
	}
	lambdaARN := aws.ToString(fnCfg.FunctionArn)
	if lambdaARN != ExpectedCleanupLambdaARN(g.account, g.run) {
		return nil, newTypedError(ErrGuardState, fmt.Sprintf("cleanup Lambda ARN %q does not match expected run ARN", lambdaARN))
	}

	schedName := ExpiryScheduleName(g.run)
	signedPayload, err := SignEventPayload(authSecret, map[string]any{
		"run":          g.run,
		"account":      g.account,
		"region":       Region,
		"deadline_utc": expiresAt,
		"keep_guard":   false,
		"reason":       "expiry",
	})
	if err != nil {
		return nil, err
	}
	schedPayloadBytes, err := MarshalCanonicalJSON(signedPayload)
	if err != nil {
		return nil, wrapGuardError(ErrGuard, "marshal expiry schedule payload", err)
	}
	target := &schedtypes.Target{
		Arn:     aws.String(lambdaARN),
		RoleArn: aws.String(schedulerRoleARN),
		Input:   aws.String(string(schedPayloadBytes)),
		RetryPolicy: &schedtypes.RetryPolicy{
			MaximumEventAgeInSeconds: aws.Int32(3600),
			MaximumRetryAttempts:     aws.Int32(3),
		},
	}

	schedErr := g.retryRolePropagation(ctx, func() error {
		_, err := g.clients.Sched.CreateSchedule(ctx, &scheduler.CreateScheduleInput{
			Name:                       aws.String(schedName),
			GroupName:                  aws.String(DefaultScheduleGroup),
			ScheduleExpression:         aws.String(ExpiryScheduleExpression),
			StartDate:                  aws.Time(resolvedDeadline),
			ScheduleExpressionTimezone: aws.String("UTC"),
			FlexibleTimeWindow:         &schedtypes.FlexibleTimeWindow{Mode: schedtypes.FlexibleTimeWindowModeOff},
			ActionAfterCompletion:      schedtypes.ActionAfterCompletionNone,
			State:                      schedtypes.ScheduleStateEnabled,
			Description:                aws.String("Independent expiry cleanup schedule for " + g.run),
			Target:                     target,
		})
		return err
	})
	if schedErr != nil {
		if ErrorCode(schedErr) != "ConflictException" {
			return nil, schedErr
		}
		schedStatus, _, schedReason, err := cleaner.InspectScheduleOwnership(ctx, schedName, ScheduleOwnershipOptions{
			ExpectedReason:      "expiry",
			LambdaStatus:        OwnershipOwned,
			SchedulerRoleStatus: OwnershipOwned,
		})
		if err != nil {
			return nil, err
		}
		if schedStatus != OwnershipOwned {
			return nil, wrapGuardError(ErrGuardState, fmt.Sprintf("refusing to replace an unowned or ambiguous expiry schedule: %s", schedReason), schedErr)
		}
		if _, err := g.clients.Sched.UpdateSchedule(ctx, &scheduler.UpdateScheduleInput{
			Name:                       aws.String(schedName),
			GroupName:                  aws.String(DefaultScheduleGroup),
			ScheduleExpression:         aws.String(ExpiryScheduleExpression),
			StartDate:                  aws.Time(resolvedDeadline),
			ScheduleExpressionTimezone: aws.String("UTC"),
			FlexibleTimeWindow:         &schedtypes.FlexibleTimeWindow{Mode: schedtypes.FlexibleTimeWindowModeOff},
			ActionAfterCompletion:      schedtypes.ActionAfterCompletionNone,
			State:                      schedtypes.ScheduleStateEnabled,
			Description:                aws.String("Independent expiry cleanup schedule for " + g.run),
			Target:                     target,
		}); err != nil {
			return nil, err
		}
	}

	g.eventAuthSecret = authSecret
	g.deadline = resolvedDeadline
	info := &GuardInstallation{
		Run:                g.run,
		Account:            g.account,
		Region:             Region,
		StackName:          gstack,
		LambdaName:         fnName,
		LambdaARN:          lambdaARN,
		ScheduleName:       schedName,
		ScheduleExpression: ExpiryScheduleExpression,
		DeadlineUTC:        expiresAt,
		CleanupRoleARN:     cleanupRoleARN,
		SchedulerRoleARN:   schedulerRoleARN,
		BoundaryARN:        boundaryARN,
		LogGroupName:       logGroupName,
	}
	g.guardInfo = info
	return info, nil
}
