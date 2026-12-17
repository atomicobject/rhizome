package identity

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/iam"
)

type simKey struct {
	action   string
	resource string
}

type deniedActionGroup struct {
	name      string
	actions   []string
	resources []string
}

func (i *Identity) simulatePolicy(ctx context.Context, roleARN string, actions, resources []string) (map[simKey]string, error) {
	results := make(map[simKey]string, len(actions)*len(resources))
	var marker *string
	for {
		resp, err := i.clients.iam.SimulatePrincipalPolicy(ctx, &iam.SimulatePrincipalPolicyInput{
			PolicySourceArn: aws.String(roleARN),
			ActionNames:     slices.Clone(actions),
			ResourceArns:    slices.Clone(resources),
			Marker:          marker,
		})
		if err != nil {
			return nil, err
		}
		for _, item := range resp.EvaluationResults {
			action := aws.ToString(item.EvalActionName)
			resource := aws.ToString(item.EvalResourceName)
			decision := string(item.EvalDecision)
			if action != "" && resource != "" {
				results[simKey{action: action, resource: resource}] = decision
			}
		}
		if resp.IsTruncated && aws.ToString(resp.Marker) != "" {
			marker = resp.Marker
			continue
		}
		return results, nil
	}
}

func (i *Identity) probeAlwaysAllowInsufficientAccess(
	ctx context.Context,
	outputs StackOutputs,
	vaults []string,
) (AlwaysAllowProbeReport, error) {
	type target struct {
		subject, vault, operation string
	}
	var candidate *target
	var revokedTargets []target

	i.mu.Lock()
	if u2 := i.subjects["u2"]; u2 != nil && !u2.revoked {
		candidate = &target{subject: "u2", vault: vaults[1], operation: "read"}
	} else if u3 := i.subjects["u3"]; u3 != nil && !u3.revoked {
		candidate = &target{subject: "u3", vault: vaults[0], operation: "read"}
	}
	for _, subj := range syntheticSubjects {
		if b := i.subjects[subj]; b != nil && b.revoked && len(b.allowedVaults) > 0 {
			revokedTargets = append(revokedTargets, target{subject: subj, vault: b.allowedVaults[0], operation: "read"})
		}
	}
	i.mu.Unlock()

	if candidate == nil {
		return AlwaysAllowProbeReport{}, errors.New("probes requires at least one unrevoked restricted subject (u2 or u3)")
	}

	snapshot, err := i.snapshotForAuthorize(candidate.subject, outputs.AlwaysAllowFunctionName)
	if err != nil {
		return AlwaysAllowProbeReport{}, err
	}
	forgedAllow, err := i.invokeAuthorizer(ctx, snapshot, candidate.vault, candidate.operation)
	if err != nil {
		forgedAllow = false
	}

	issuerBlocked := false
	err = i.authorizeWithFunction(ctx, outputs.AlwaysAllowFunctionName, candidate.subject, candidate.vault, candidate.operation)
	if errors.Is(err, ErrPermission) {
		issuerBlocked = true
	}

	revokedBlocked := true
	for _, rev := range revokedTargets {
		err := i.authorizeWithFunction(ctx, outputs.AlwaysAllowFunctionName, rev.subject, rev.vault, rev.operation)
		if !errors.Is(err, ErrPermission) {
			revokedBlocked = false
		}
	}

	return AlwaysAllowProbeReport{
		Passed:                 forgedAllow && issuerBlocked && revokedBlocked,
		Subject:                candidate.subject,
		Vault:                  candidate.vault,
		Operation:              candidate.operation,
		AlwaysAllowForgedAllow: forgedAllow,
		IssuerBlocked:          issuerBlocked,
		RevokedSubjectsBlocked: revokedBlocked,
	}, nil
}

func (i *Identity) probeDenial(ctx context.Context, outputs StackOutputs, vaults []string) (DenialProbeReport, error) {
	type target struct {
		subject, vault, operation string
	}
	var activeChecks []target

	i.mu.Lock()
	if u2 := i.subjects["u2"]; u2 != nil && !u2.revoked {
		activeChecks = append(activeChecks, target{subject: "u2", vault: vaults[1], operation: "read"})
	}
	if u3 := i.subjects["u3"]; u3 != nil && !u3.revoked {
		activeChecks = append(activeChecks, target{subject: "u3", vault: vaults[0], operation: "search"})
	}
	i.mu.Unlock()

	if len(activeChecks) == 0 {
		return DenialProbeReport{}, errors.New("probes requires at least one unrevoked restricted subject (u2 or u3)")
	}

	cases := make([]DenialProbeCase, 0, len(activeChecks)+1)
	allPassed := true
	for _, chk := range activeChecks {
		snapshot, err := i.snapshotForAuthorize(chk.subject, outputs.AuthorizerFunctionName)
		if err != nil {
			return DenialProbeReport{}, err
		}
		allowed, invokeErr := i.invokeAuthorizer(ctx, snapshot, chk.vault, chk.operation)
		lambdaDenied := invokeErr == nil && !allowed
		authDenied := errors.Is(i.Authorize(ctx, chk.subject, chk.vault, chk.operation), ErrPermission)
		passed := lambdaDenied && authDenied
		if !passed {
			allPassed = false
		}
		cases = append(cases, DenialProbeCase{
			Subject:         chk.subject,
			Vault:           chk.vault,
			Operation:       chk.operation,
			LambdaDenied:    aws.Bool(lambdaDenied),
			AuthorizeDenied: authDenied,
			Passed:          passed,
		})
	}

	invalidOpDenied := errors.Is(i.Authorize(ctx, "u1", vaults[0], "write"), ErrPermission)
	if !invalidOpDenied {
		allPassed = false
	}
	cases = append(cases, DenialProbeCase{
		Subject:         "u1",
		Vault:           vaults[0],
		Operation:       "write",
		AuthorizeDenied: invalidOpDenied,
		Passed:          invalidOpDenied,
	})

	return DenialProbeReport{Passed: allPassed, Cases: cases}, nil
}

func (i *Identity) probeRoleRestrictions(
	ctx context.Context,
	outputs StackOutputs,
	accountID string,
) (RoleRestrictionsProbeReport, error) {
	region := i.region
	if region == "" {
		region = regionFromARN(outputs.PolicyStoreARN)
	}
	if region == "" {
		region = "us-east-1"
	}

	roleOut, err := i.clients.iam.GetRole(ctx, &iam.GetRoleInput{
		RoleName: aws.String(outputs.AuthorizerRoleName),
	})
	if err != nil {
		return RoleRestrictionsProbeReport{}, err
	}

	boundaryAttached := false
	trustOK := false
	if roleOut != nil && roleOut.Role != nil {
		if roleOut.Role.PermissionsBoundary != nil {
			boundaryAttached = aws.ToString(roleOut.Role.PermissionsBoundary.PermissionsBoundaryArn) == outputs.AuthorizerBoundaryARN
		}
		trustOK = parseAssumeRoleTrustPolicy(aws.ToString(roleOut.Role.AssumeRolePolicyDocument), accountID)
	}

	checks := []RoleRestrictionCheck{
		{Name: "permissions_boundary_attached", Passed: boundaryAttached},
		{Name: "trust_policy_scoped_to_lambda_and_account", Passed: trustOK},
	}

	allowSim, err := i.simulatePolicy(ctx, outputs.AuthorizerRoleARN, []string{"verifiedpermissions:IsAuthorized"}, []string{outputs.PolicyStoreARN})
	if err != nil {
		return RoleRestrictionsProbeReport{}, err
	}
	allowDecision := allowSim[simKey{action: "verifiedpermissions:IsAuthorized", resource: outputs.PolicyStoreARN}]
	if allowDecision == "" {
		allowDecision = "missing"
	}
	checks = append(checks, RoleRestrictionCheck{
		Name:     "allow_run_policy_store_is_authorized",
		Action:   "verifiedpermissions:IsAuthorized",
		Resource: outputs.PolicyStoreARN,
		Decision: allowDecision,
		Passed:   allowDecision == "allowed",
	})

	deniedGroups := []deniedActionGroup{
		{
			name: "deny_avp_token_and_mutations",
			actions: []string{
				"verifiedpermissions:IsAuthorizedWithToken",
				"verifiedpermissions:CreatePolicy",
				"verifiedpermissions:UpdatePolicy",
				"verifiedpermissions:DeletePolicy",
				"verifiedpermissions:PutSchema",
				"verifiedpermissions:GetPolicy",
			},
			resources: []string{outputs.PolicyStoreARN},
		},
		{
			name:      "deny_other_policy_store",
			actions:   []string{"verifiedpermissions:IsAuthorized"},
			resources: []string{fmt.Sprintf("arn:aws:verifiedpermissions::%s:policy-store/unrelatedstore000000", accountID)},
		},
		{
			name:      "deny_bucket_listing",
			actions:   []string{"s3:ListBucket"},
			resources: []string{"arn:aws:s3:::" + i.bucket},
		},
		{
			name:      "deny_bucket_objects",
			actions:   []string{"s3:GetObject", "s3:PutObject"},
			resources: []string{fmt.Sprintf("arn:aws:s3:::%s/%s/probe", i.bucket, i.run)},
		},
		{
			name:      "deny_kms_keys",
			actions:   []string{"kms:Decrypt", "kms:GenerateDataKey"},
			resources: []string{fmt.Sprintf("arn:aws:kms:%s:%s:key/00000000-0000-0000-0000-000000000000", region, accountID)},
		},
		{
			name:      "deny_secrets_manager",
			actions:   []string{"secretsmanager:GetSecretValue"},
			resources: []string{fmt.Sprintf("arn:aws:secretsmanager:%s:%s:secret:%s-probe", region, accountID, i.run)},
		},
		{
			name:      "deny_ssm_parameters",
			actions:   []string{"ssm:GetParameter"},
			resources: []string{fmt.Sprintf("arn:aws:ssm:%s:%s:parameter/%s/probe", region, accountID, i.run)},
		},
		{
			name: "deny_cognito_admin",
			actions: []string{
				"cognito-idp:AdminInitiateAuth",
				"cognito-idp:AdminGetUser",
				"cognito-idp:AdminSetUserPassword",
			},
			resources: []string{outputs.UserPoolARN},
		},
		{
			name:      "deny_lambda_and_iam_escalation",
			actions:   []string{"lambda:GetFunction", "lambda:UpdateFunctionCode"},
			resources: []string{outputs.AuthorizerFunctionARN},
		},
		{
			name: "deny_role_escalation",
			actions: []string{
				"iam:PutRolePolicy",
				"iam:AttachRolePolicy",
				"iam:DeleteRolePermissionsBoundary",
				"sts:AssumeRole",
			},
			resources: []string{outputs.AuthorizerRoleARN},
		},
	}

	for _, group := range deniedGroups {
		sim, err := i.simulatePolicy(ctx, outputs.AuthorizerRoleARN, group.actions, group.resources)
		if err != nil {
			return RoleRestrictionsProbeReport{}, err
		}
		for _, action := range group.actions {
			for _, resource := range group.resources {
				decision := sim[simKey{action: action, resource: resource}]
				if decision == "" {
					decision = "missing"
				}
				checks = append(checks, RoleRestrictionCheck{
					Name:     group.name,
					Action:   action,
					Resource: resource,
					Decision: decision,
					Passed:   decision == "implicitDeny" || decision == "explicitDeny",
				})
			}
		}
	}

	passed := true
	for _, chk := range checks {
		if !chk.Passed {
			passed = false
			break
		}
	}
	return RoleRestrictionsProbeReport{Passed: passed, Checks: checks}, nil
}

func (i *Identity) RunProbes(ctx context.Context) (ProbeReport, error) {
	i.mu.Lock()
	if i.state != LifecycleReady || i.outputs == nil {
		i.mu.Unlock()
		return ProbeReport{}, errors.New("identity is not ready")
	}
	outputs := *i.outputs
	vaults := slices.Clone(i.vaults)
	i.mu.Unlock()

	accountID, err := i.verifyAccount(ctx)
	if err != nil {
		return ProbeReport{}, err
	}
	alwaysAllowReport, err := i.probeAlwaysAllowInsufficientAccess(ctx, outputs, vaults)
	if err != nil {
		return ProbeReport{}, err
	}
	denialReport, err := i.probeDenial(ctx, outputs, vaults)
	if err != nil {
		return ProbeReport{}, err
	}
	roleReport, err := i.probeRoleRestrictions(ctx, outputs, accountID)
	if err != nil {
		return ProbeReport{}, err
	}

	report := ProbeReport{
		Passed:                        alwaysAllowReport.Passed && denialReport.Passed && roleReport.Passed,
		Run:                           i.run,
		StackName:                     i.stackName,
		AlwaysAllowInsufficientAccess: alwaysAllowReport,
		Denial:                        denialReport,
		RoleRestrictions:              roleReport,
	}

	i.mu.Lock()
	reportCopy := report
	i.lastProbeReport = &reportCopy
	i.mu.Unlock()

	if !report.Passed {
		var failed []string
		if !alwaysAllowReport.Passed {
			failed = append(failed, "always_allow_insufficient_access")
		}
		if !denialReport.Passed {
			failed = append(failed, "denial")
		}
		if !roleReport.Passed {
			failed = append(failed, "role_restrictions")
		}
		return report, &ProbeFailureError{FailedSections: failed, Report: report}
	}
	return report, nil
}

func (i *Identity) Probes(ctx context.Context) error {
	_, err := i.RunProbes(ctx)
	return err
}
