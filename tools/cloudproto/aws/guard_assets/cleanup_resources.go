package guard

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/scheduler"
	"github.com/aws/aws-sdk-go-v2/service/verifiedpermissions"
)

func (c *RunCleaner) scheduleOwnedKMSDeletions(ctx context.Context, actions, errs *[]string, rehearsalOnly bool, rehearsalID string) error {
	ownedKeys, ownedAliases, err := c.listOwnedKMSKeysAndAliases(ctx, rehearsalOnly, rehearsalID)
	if err != nil {
		return err
	}
	ownedKeyIDs := make(map[string]struct{}, len(ownedKeys))
	for _, meta := range ownedKeys {
		ownedKeyIDs[aws.ToString(meta.KeyId)] = struct{}{}
	}
	for _, alias := range ownedAliases {
		aliasName := aws.ToString(alias.AliasName)
		targetKeyID := aws.ToString(alias.TargetKeyId)
		if _, ok := ownedKeyIDs[targetKeyID]; targetKeyID == "" || !ok {
			continue
		}
		_, err := c.clients.KMS.DeleteAlias(ctx, &kms.DeleteAliasInput{AliasName: aws.String(aliasName)})
		if err != nil {
			if !IsNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("kms:delete_alias %s: %v", aliasName, err))
			}
			continue
		}
		*actions = append(*actions, "kms:delete_alias "+aliasName)
	}

	for _, meta := range ownedKeys {
		keyID := aws.ToString(meta.KeyId)
		if meta.KeyState == kmstypes.KeyStatePendingDeletion {
			continue
		}
		if meta.KeyState == kmstypes.KeyStateEnabled {
			_, err := c.clients.KMS.DisableKey(ctx, &kms.DisableKeyInput{KeyId: aws.String(keyID)})
			if err != nil {
				if !IsNotFound(err) {
					*errs = append(*errs, fmt.Sprintf("kms:disable_key %s: %v", keyID, err))
					continue
				}
			} else {
				*actions = append(*actions, "kms:disable_key "+keyID)
			}
		}
		resp, err := c.clients.KMS.ScheduleKeyDeletion(ctx, &kms.ScheduleKeyDeletionInput{
			KeyId:               aws.String(keyID),
			PendingWindowInDays: aws.Int32(KMSPendingWindowDays),
		})
		if err != nil {
			if !IsNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("kms:schedule_key_deletion %s: %v", keyID, err))
			}
			continue
		}
		*actions = append(*actions, fmt.Sprintf("kms:schedule_key_deletion %s pending=%dd deletion_date=%s", keyID, KMSPendingWindowDays, formatDeletionDate(resp.DeletionDate)))
	}
	return nil
}

func (c *RunCleaner) deleteNonGuardLambdasSchedulesLogsIAM(ctx context.Context, actions, errs *[]string, retainManaged bool) error {
	ownedLambdas, ambiguousLambdas, err := c.inspectRunLambdas(ctx, true)
	if err != nil {
		return err
	}
	for _, amb := range ambiguousLambdas {
		*errs = append(*errs, fmt.Sprintf("lambda:refusing to delete function %s with ambiguous ownership: %s", amb.Name, amb.Reason))
	}
	for _, fn := range ownedLambdas {
		name := aws.ToString(fn.FunctionName)
		_, err := c.clients.Lambda.DeleteFunction(ctx, &lambda.DeleteFunctionInput{FunctionName: aws.String(name)})
		if err != nil {
			if !IsNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("lambda:delete_function %s: %v", name, err))
			}
			continue
		}
		*actions = append(*actions, "lambda:delete_function "+name)
	}

	ownedSchedules, ambiguousSchedules, err := c.inspectRunSchedules(ctx, true)
	if err != nil {
		return err
	}
	for _, amb := range ambiguousSchedules {
		*errs = append(*errs, fmt.Sprintf("scheduler:refusing to delete schedule %s with ambiguous ownership: %s", amb.Name, amb.Reason))
	}
	for _, item := range ownedSchedules {
		_, err := c.clients.Sched.DeleteSchedule(ctx, &scheduler.DeleteScheduleInput{
			Name:      aws.String(item.Name),
			GroupName: aws.String(DefaultScheduleGroup),
		})
		if err != nil {
			if !IsNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("scheduler:delete_schedule %s: %v", item.Name, err))
			}
			continue
		}
		*actions = append(*actions, "scheduler:delete_schedule "+item.Name)
	}

	logGroups, err := c.listOwnedLogGroups(ctx, true)
	if err != nil {
		return err
	}
	for _, group := range logGroups {
		name := aws.ToString(group.LogGroupName)
		_, err := c.clients.Logs.DeleteLogGroup(ctx, &cloudwatchlogs.DeleteLogGroupInput{LogGroupName: aws.String(name)})
		if err != nil {
			if !IsNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("logs:delete_log_group %s: %v", name, err))
			}
			continue
		}
		*actions = append(*actions, "logs:delete_log_group "+name)
	}

	if retainManaged {
		// Retain infrastructure roles while ECS finishes retiring managed hosts.
		return nil
	}

	roles, policies, err := c.listOwnedIAMRolesAndPolicies(ctx, true)
	if err != nil {
		return err
	}
	for _, role := range roles {
		rname := aws.ToString(role.RoleName)
		if err := c.deleteIAMRole(ctx, rname); err != nil {
			if !IsNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("iam:delete_role %s: %v", rname, err))
			}
			continue
		}
		*actions = append(*actions, "iam:delete_role "+rname)
	}

	for _, pol := range policies {
		arn := aws.ToString(pol.Arn)
		pname := aws.ToString(pol.PolicyName)
		if err := c.deleteIAMPolicy(ctx, arn); err != nil {
			if !IsNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("iam:delete_policy %s: %v", pname, err))
			}
			continue
		}
		*actions = append(*actions, "iam:delete_policy "+pname)
	}

	pools, err := c.listOwnedCognitoPools(ctx)
	if err != nil {
		return err
	}
	for _, pool := range pools {
		poolID := aws.ToString(pool.Id)
		domain := aws.ToString(pool.Domain)
		if domain != "" {
			_, err := c.clients.Cognito.DeleteUserPoolDomain(ctx, &cognitoidentityprovider.DeleteUserPoolDomainInput{
				Domain:     aws.String(domain),
				UserPoolId: aws.String(poolID),
			})
			if err != nil {
				if !IsNotFound(err) {
					*errs = append(*errs, fmt.Sprintf("cognito-idp:delete_user_pool_domain %s: %v", domain, err))
				}
			} else {
				*actions = append(*actions, "cognito-idp:delete_user_pool_domain "+domain)
			}
		}
		_, err := c.clients.Cognito.DeleteUserPool(ctx, &cognitoidentityprovider.DeleteUserPoolInput{
			UserPoolId: aws.String(poolID),
		})
		if err != nil {
			if !IsNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("cognito-idp:delete_user_pool %s: %v", poolID, err))
			}
			continue
		}
		*actions = append(*actions, "cognito-idp:delete_user_pool "+poolID)
	}

	stores, err := c.listOwnedPolicyStores(ctx)
	if err != nil {
		return err
	}
	for _, store := range stores {
		storeID := aws.ToString(store.PolicyStoreId)
		_, err := c.clients.AVP.DeletePolicyStore(ctx, &verifiedpermissions.DeletePolicyStoreInput{
			PolicyStoreId: aws.String(storeID),
		})
		if err != nil {
			if !IsNotFound(err) {
				*errs = append(*errs, fmt.Sprintf("verifiedpermissions:delete_policy_store %s: %v", storeID, err))
			}
			continue
		}
		*actions = append(*actions, "verifiedpermissions:delete_policy_store "+storeID)
	}
	return nil
}

func (c *RunCleaner) deleteIAMRole(ctx context.Context, rname string) error {
	var marker *string
	for {
		out, err := c.clients.IAM.ListRolePolicies(ctx, &iam.ListRolePoliciesInput{
			RoleName: aws.String(rname),
			Marker:   marker,
		})
		if err != nil {
			return err
		}
		for _, pname := range out.PolicyNames {
			if _, err := c.clients.IAM.DeleteRolePolicy(ctx, &iam.DeleteRolePolicyInput{
				RoleName:   aws.String(rname),
				PolicyName: aws.String(pname),
			}); err != nil {
				return err
			}
		}
		if !out.IsTruncated || out.Marker == nil || *out.Marker == "" {
			break
		}
		marker = out.Marker
	}

	marker = nil
	for {
		out, err := c.clients.IAM.ListAttachedRolePolicies(ctx, &iam.ListAttachedRolePoliciesInput{
			RoleName: aws.String(rname),
			Marker:   marker,
		})
		if err != nil {
			return err
		}
		for _, attached := range out.AttachedPolicies {
			if _, err := c.clients.IAM.DetachRolePolicy(ctx, &iam.DetachRolePolicyInput{
				RoleName:  aws.String(rname),
				PolicyArn: attached.PolicyArn,
			}); err != nil {
				return err
			}
		}
		if !out.IsTruncated || out.Marker == nil || *out.Marker == "" {
			break
		}
		marker = out.Marker
	}

	marker = nil
	for {
		out, err := c.clients.IAM.ListInstanceProfilesForRole(ctx, &iam.ListInstanceProfilesForRoleInput{
			RoleName: aws.String(rname),
			Marker:   marker,
		})
		if err != nil {
			return err
		}
		for _, profile := range out.InstanceProfiles {
			pname := aws.ToString(profile.InstanceProfileName)
			if _, err := c.clients.IAM.RemoveRoleFromInstanceProfile(ctx, &iam.RemoveRoleFromInstanceProfileInput{
				InstanceProfileName: aws.String(pname),
				RoleName:            aws.String(rname),
			}); err != nil {
				return err
			}
			if HasRunPrefix(pname, c.run, false) {
				if _, err := c.clients.IAM.DeleteInstanceProfile(ctx, &iam.DeleteInstanceProfileInput{
					InstanceProfileName: aws.String(pname),
				}); err != nil {
					return err
				}
			}
		}
		if !out.IsTruncated || out.Marker == nil || *out.Marker == "" {
			break
		}
		marker = out.Marker
	}

	_, err := c.clients.IAM.DeleteRole(ctx, &iam.DeleteRoleInput{RoleName: aws.String(rname)})
	return err
}

func (c *RunCleaner) deleteIAMPolicy(ctx context.Context, arn string) error {
	var marker *string
	for {
		out, err := c.clients.IAM.ListPolicyVersions(ctx, &iam.ListPolicyVersionsInput{
			PolicyArn: aws.String(arn),
			Marker:    marker,
		})
		if err != nil {
			return err
		}
		for _, v := range out.Versions {
			if !v.IsDefaultVersion {
				if _, err := c.clients.IAM.DeletePolicyVersion(ctx, &iam.DeletePolicyVersionInput{
					PolicyArn: aws.String(arn),
					VersionId: v.VersionId,
				}); err != nil {
					return err
				}
			}
		}
		if !out.IsTruncated || out.Marker == nil || *out.Marker == "" {
			break
		}
		marker = out.Marker
	}
	_, err := c.clients.IAM.DeletePolicy(ctx, &iam.DeletePolicyInput{PolicyArn: aws.String(arn)})
	return err
}
