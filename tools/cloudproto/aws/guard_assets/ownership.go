package guard

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/scheduler"
	schedtypes "github.com/aws/aws-sdk-go-v2/service/scheduler/types"
)

type ScheduleOwnershipOptions struct {
	ExpectedReason      string
	ExpectedRehearsalID string
	LambdaStatus        OwnershipStatus
	SchedulerRoleStatus OwnershipStatus
}

type ambiguousResource struct {
	Name   string
	Reason string
}

type scheduleInfo struct {
	Name  string
	State string
}

func (c *RunCleaner) InspectGuardRoleOwnership(ctx context.Context, roleName string) (OwnershipStatus, *iamtypes.Role, string, error) {
	var expectedARN string
	switch roleName {
	case CleanupRoleName(c.run):
		expectedARN = ExpectedCleanupRoleARN(c.account, c.run)
	case SchedulerRoleName(c.run):
		expectedARN = ExpectedSchedulerRoleARN(c.account, c.run)
	default:
		return OwnershipAmbiguous, nil, fmt.Sprintf("unexpected guard role name %q", roleName), nil
	}

	out, err := c.clients.IAM.GetRole(ctx, &iam.GetRoleInput{RoleName: aws.String(roleName)})
	if err != nil {
		if IsNotFound(err) {
			return OwnershipMissing, nil, fmt.Sprintf("role %s does not exist", roleName), nil
		}
		if IsAccessDenied(err) {
			return OwnershipAmbiguous, nil, fmt.Sprintf("access denied reading role %s", roleName), nil
		}
		return OwnershipAmbiguous, nil, "", err
	}
	role := out.Role
	if role == nil {
		return OwnershipAmbiguous, nil, fmt.Sprintf("role %s missing from GetRole response", roleName), nil
	}
	if aws.ToString(role.Arn) != expectedARN {
		return OwnershipAmbiguous, role, fmt.Sprintf("role %s ARN %q does not match expected %q", roleName, aws.ToString(role.Arn), expectedARN), nil
	}
	if role.PermissionsBoundary == nil || aws.ToString(role.PermissionsBoundary.PermissionsBoundaryArn) != ExpectedGuardBoundaryARN(c.account, c.run) {
		return OwnershipAmbiguous, role, fmt.Sprintf("role %s has a missing or mismatched boundary", roleName), nil
	}

	rawTags, err := c.listIAMRoleTags(ctx, roleName)
	if err != nil {
		if IsNotFound(err) {
			return OwnershipMissing, nil, fmt.Sprintf("role %s disappeared", roleName), nil
		}
		if IsAccessDenied(err) {
			return OwnershipAmbiguous, role, fmt.Sprintf("access denied reading tags for role %s", roleName), nil
		}
		return OwnershipAmbiguous, role, "", err
	}
	tags := tagsFromIAM(rawTags)
	if tags[RunTagKey] != c.run {
		return OwnershipAmbiguous, role, fmt.Sprintf("role %s missing tag %s=%s", roleName, RunTagKey, c.run), nil
	}
	if tags[ManagedByTagKey] != ManagedByTagValue {
		return OwnershipAmbiguous, role, fmt.Sprintf("role %s missing tag %s=%s", roleName, ManagedByTagKey, ManagedByTagValue), nil
	}
	return OwnershipOwned, role, "", nil
}

func (c *RunCleaner) InspectCleanupLambdaOwnership(ctx context.Context, cleanupRoleStatus OwnershipStatus) (OwnershipStatus, *lambda.GetFunctionConfigurationOutput, string, error) {
	fnName := CleanupLambdaName(c.run)
	expectedARN := ExpectedCleanupLambdaARN(c.account, c.run)
	expectedRole := ExpectedCleanupRoleARN(c.account, c.run)

	cfg, err := c.clients.Lambda.GetFunctionConfiguration(ctx, &lambda.GetFunctionConfigurationInput{
		FunctionName: aws.String(fnName),
	})
	if err != nil {
		if IsNotFound(err) {
			return OwnershipMissing, nil, fmt.Sprintf("function %s does not exist", fnName), nil
		}
		if IsAccessDenied(err) {
			return OwnershipAmbiguous, nil, fmt.Sprintf("access denied reading function %s", fnName), nil
		}
		return OwnershipAmbiguous, nil, "", err
	}
	if aws.ToString(cfg.FunctionArn) != expectedARN {
		return OwnershipAmbiguous, cfg, fmt.Sprintf("function %s ARN %q does not match expected %q", fnName, aws.ToString(cfg.FunctionArn), expectedARN), nil
	}
	if aws.ToString(cfg.Role) != expectedRole {
		return OwnershipAmbiguous, cfg, fmt.Sprintf("function %s role %q does not match expected %q", fnName, aws.ToString(cfg.Role), expectedRole), nil
	}
	var envVars map[string]string
	if cfg.Environment != nil {
		envVars = cfg.Environment.Variables
	}
	if envVars["RUN_ID"] != c.run || envVars["EXPECTED_ACCOUNT"] != c.account || envVars["EXPECTED_REGION"] != Region {
		return OwnershipAmbiguous, cfg, fmt.Sprintf("function %s environment does not match pinned run/account/region", fnName), nil
	}

	tagOut, err := c.clients.Lambda.ListTags(ctx, &lambda.ListTagsInput{Resource: aws.String(expectedARN)})
	if err != nil {
		if IsNotFound(err) {
			return OwnershipMissing, nil, fmt.Sprintf("function %s disappeared", fnName), nil
		}
		if IsAccessDenied(err) {
			return OwnershipAmbiguous, cfg, fmt.Sprintf("access denied reading tags for function %s", fnName), nil
		}
		return OwnershipAmbiguous, cfg, "", err
	}
	if tagOut.Tags[RunTagKey] != c.run {
		return OwnershipAmbiguous, cfg, fmt.Sprintf("function %s missing tag %s=%s", fnName, RunTagKey, c.run), nil
	}
	if tagOut.Tags[ManagedByTagKey] != ManagedByTagValue {
		return OwnershipAmbiguous, cfg, fmt.Sprintf("function %s missing tag %s=%s", fnName, ManagedByTagKey, ManagedByTagValue), nil
	}

	roleStatus, roleReason := cleanupRoleStatus, ""
	if roleStatus == "" {
		var err error
		if roleStatus, _, roleReason, err = c.InspectGuardRoleOwnership(ctx, CleanupRoleName(c.run)); err != nil {
			return OwnershipAmbiguous, cfg, "", err
		}
	}
	if roleStatus != OwnershipOwned {
		return OwnershipAmbiguous, cfg, fmt.Sprintf("cleanup execution role ownership unverified (%s)", firstNonEmpty(roleReason, string(roleStatus))), nil
	}
	return OwnershipOwned, cfg, "", nil
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func (c *RunCleaner) InspectScheduleOwnership(ctx context.Context, scheduleName string, opts ScheduleOwnershipOptions) (OwnershipStatus, *scheduler.GetScheduleOutput, string, error) {
	cfg, err := c.clients.Sched.GetSchedule(ctx, &scheduler.GetScheduleInput{
		Name:      aws.String(scheduleName),
		GroupName: aws.String(DefaultScheduleGroup),
	})
	if err != nil {
		if IsNotFound(err) {
			return OwnershipMissing, nil, fmt.Sprintf("schedule %s does not exist", scheduleName), nil
		}
		if IsAccessDenied(err) {
			return OwnershipAmbiguous, nil, fmt.Sprintf("access denied reading schedule %s", scheduleName), nil
		}
		return OwnershipAmbiguous, nil, "", err
	}

	groupName := aws.ToString(cfg.GroupName)
	if groupName == "" {
		groupName = DefaultScheduleGroup
	}
	var targetARN, roleARN, rawInput string
	if cfg.Target != nil {
		targetARN = aws.ToString(cfg.Target.Arn)
		roleARN = aws.ToString(cfg.Target.RoleArn)
		rawInput = aws.ToString(cfg.Target.Input)
	}
	payload, hasPayload := ParseJSONObject([]byte(rawInput))

	expLambdaARN := ExpectedCleanupLambdaARN(c.account, c.run)
	expRoleARN := ExpectedSchedulerRoleARN(c.account, c.run)
	isGuardSchedName := scheduleName == ExpiryScheduleName(c.run) || scheduleName == RehearsalScheduleName(c.run)
	payloadRun, _ := payload["run"].(string)
	claimsOurRun := isGuardSchedName || targetARN == expLambdaARN || roleARN == expRoleARN || (hasPayload && payloadRun == c.run)
	if !claimsOurRun {
		return OwnershipForeign, cfg, "schedule targets unrelated resources", nil
	}

	if groupName != DefaultScheduleGroup {
		return OwnershipAmbiguous, cfg, fmt.Sprintf("schedule %s group %q != %q", scheduleName, groupName, DefaultScheduleGroup), nil
	}
	if targetARN != expLambdaARN {
		return OwnershipAmbiguous, cfg, fmt.Sprintf("schedule %s target %q != %q", scheduleName, targetARN, expLambdaARN), nil
	}
	if roleARN != expRoleARN {
		return OwnershipAmbiguous, cfg, fmt.Sprintf("schedule %s role %q != %q", scheduleName, roleARN, expRoleARN), nil
	}
	if !hasPayload {
		return OwnershipAmbiguous, cfg, fmt.Sprintf("schedule %s target Input is missing or invalid JSON", scheduleName), nil
	}
	payloadAccount, _ := payload["account"].(string)
	payloadRegion, _ := payload["region"].(string)
	if payloadRun != c.run || payloadAccount != c.account || payloadRegion != Region {
		return OwnershipAmbiguous, cfg, fmt.Sprintf("schedule %s payload run/account/region mismatch", scheduleName), nil
	}

	payloadReason, _ := payload["reason"].(string)
	keepGuard, keepGuardIsBool := payload["keep_guard"].(bool)
	switch scheduleName {
	case ExpiryScheduleName(c.run):
		if payloadReason != "expiry" || !keepGuardIsBool || keepGuard {
			return OwnershipAmbiguous, cfg, fmt.Sprintf("expiry schedule %s payload must have reason='expiry' and keep_guard=false", scheduleName), nil
		}
	case RehearsalScheduleName(c.run):
		if payloadReason != "rehearsal" || !keepGuardIsBool || !keepGuard {
			return OwnershipAmbiguous, cfg, fmt.Sprintf("rehearsal schedule %s payload must have reason='rehearsal' and keep_guard=true", scheduleName), nil
		}
	default:
		if payloadReason != "expiry" && payloadReason != "rehearsal" {
			return OwnershipAmbiguous, cfg, fmt.Sprintf("schedule %s has unexpected reason %q", scheduleName, payloadReason), nil
		}
	}

	if opts.ExpectedReason != "" && payloadReason != opts.ExpectedReason {
		return OwnershipAmbiguous, cfg, fmt.Sprintf("schedule %s reason %q != expected %q", scheduleName, payloadReason, opts.ExpectedReason), nil
	}
	if opts.ExpectedRehearsalID != "" {
		gotRehID, _ := payload["rehearsal_id"].(string)
		if gotRehID != opts.ExpectedRehearsalID {
			return OwnershipAmbiguous, cfg, fmt.Sprintf("schedule %s rehearsal_id %q != expected %q", scheduleName, gotRehID, opts.ExpectedRehearsalID), nil
		}
	}

	schedRoleStatus, schedRoleReason := opts.SchedulerRoleStatus, ""
	if schedRoleStatus == "" {
		var err error
		if schedRoleStatus, _, schedRoleReason, err = c.InspectGuardRoleOwnership(ctx, SchedulerRoleName(c.run)); err != nil {
			return OwnershipAmbiguous, cfg, "", err
		}
	}
	if schedRoleStatus != OwnershipOwned {
		return OwnershipAmbiguous, cfg, fmt.Sprintf("scheduler execution role ownership unverified (%s)", firstNonEmpty(schedRoleReason, string(schedRoleStatus))), nil
	}

	lambdaStatus, lambdaReason := opts.LambdaStatus, ""
	if lambdaStatus == "" {
		var err error
		if lambdaStatus, _, lambdaReason, err = c.InspectCleanupLambdaOwnership(ctx, ""); err != nil {
			return OwnershipAmbiguous, cfg, "", err
		}
	}
	if lambdaStatus != OwnershipOwned {
		return OwnershipAmbiguous, cfg, fmt.Sprintf("target cleanup function ownership unverified (%s)", firstNonEmpty(lambdaReason, string(lambdaStatus))), nil
	}

	return OwnershipOwned, cfg, "", nil
}

func (c *RunCleaner) inspectRunLambdas(ctx context.Context, excludeGuard bool) ([]*lambda.GetFunctionConfigurationOutput, []ambiguousResource, error) {
	var owned []*lambda.GetFunctionConfigurationOutput
	var ambiguous []ambiguousResource

	if !excludeGuard {
		status, cfg, reason, err := c.InspectCleanupLambdaOwnership(ctx, "")
		if err != nil {
			return nil, nil, err
		}
		if status == OwnershipOwned && cfg != nil {
			owned = append(owned, cfg)
		} else if status == OwnershipAmbiguous {
			ambiguous = append(ambiguous, ambiguousResource{Name: CleanupLambdaName(c.run), Reason: reason})
		}
	}

	for _, name := range []string{c.run + "-authorizer", c.run + "-authorizer-always-allow"} {
		fn, err := c.clients.Lambda.GetFunctionConfiguration(ctx, &lambda.GetFunctionConfigurationInput{
			FunctionName: aws.String(name),
		})
		if err != nil {
			if IsNotFound(err) {
				continue
			}
			return nil, nil, err
		}
		expectedARN := fmt.Sprintf("arn:aws:lambda:%s:%s:function:%s", Region, c.account, name)
		if aws.ToString(fn.FunctionArn) != expectedARN || aws.ToString(fn.FunctionName) != name {
			ambiguous = append(ambiguous, ambiguousResource{Name: name, Reason: "function ARN mismatch"})
			continue
		}
		tagOut, err := c.clients.Lambda.ListTags(ctx, &lambda.ListTagsInput{Resource: aws.String(expectedARN)})
		if err != nil {
			if IsNotFound(err) {
				continue
			}
			return nil, nil, err
		}
		if tagOut.Tags[RunTagKey] != c.run {
			continue
		}
		roleARN := aws.ToString(fn.Role)
		roleAcct, roleName, ok := ParseIAMRoleARN(roleARN)
		if !ok || roleAcct != c.account || !HasRunPrefix(roleName, c.run, false) {
			ambiguous = append(ambiguous, ambiguousResource{
				Name:   name,
				Reason: fmt.Sprintf("function role %q is not owned by %s in account %s", roleARN, c.run, c.account),
			})
			continue
		}
		owned = append(owned, fn)
	}
	return owned, ambiguous, nil
}

func (c *RunCleaner) inspectRunSchedules(ctx context.Context, excludeGuard bool) ([]scheduleInfo, []ambiguousResource, error) {
	var candidates []schedtypes.ScheduleSummary
	var nextToken *string
	prefix := c.run + "-"
	for {
		out, err := c.clients.Sched.ListSchedules(ctx, &scheduler.ListSchedulesInput{
			GroupName:  aws.String(DefaultScheduleGroup),
			NamePrefix: aws.String(prefix),
			NextToken:  nextToken,
		})
		if err != nil {
			return nil, nil, err
		}
		for _, item := range out.Schedules {
			name := aws.ToString(item.Name)
			if len(name) >= len(prefix) && name[:len(prefix)] == prefix {
				candidates = append(candidates, item)
			}
		}
		if out.NextToken == nil || *out.NextToken == "" {
			break
		}
		nextToken = out.NextToken
	}
	if len(candidates) == 0 {
		return nil, nil, nil
	}

	cleanupRoleStatus, _, _, err := c.InspectGuardRoleOwnership(ctx, CleanupRoleName(c.run))
	if err != nil {
		return nil, nil, err
	}
	schedulerRoleStatus, _, _, err := c.InspectGuardRoleOwnership(ctx, SchedulerRoleName(c.run))
	if err != nil {
		return nil, nil, err
	}
	lambdaStatus, _, _, err := c.InspectCleanupLambdaOwnership(ctx, cleanupRoleStatus)
	if err != nil {
		return nil, nil, err
	}

	var owned []scheduleInfo
	var ambiguous []ambiguousResource
	expiryName := ExpiryScheduleName(c.run)
	for _, item := range candidates {
		name := aws.ToString(item.Name)
		status, cfg, reason, err := c.InspectScheduleOwnership(ctx, name, ScheduleOwnershipOptions{
			LambdaStatus:        lambdaStatus,
			SchedulerRoleStatus: schedulerRoleStatus,
		})
		if err != nil {
			return nil, nil, err
		}
		switch status {
		case OwnershipMissing, OwnershipForeign:
			continue
		case OwnershipOwned:
			if excludeGuard && name == expiryName {
				continue
			}
			state := string(item.State)
			if cfg != nil && cfg.State != "" {
				state = string(cfg.State)
			}
			owned = append(owned, scheduleInfo{Name: name, State: state})
		case OwnershipAmbiguous:
			ambiguous = append(ambiguous, ambiguousResource{Name: name, Reason: reason})
		}
	}
	return owned, ambiguous, nil
}
