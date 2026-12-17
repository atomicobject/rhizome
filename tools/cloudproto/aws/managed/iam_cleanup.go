package managed

import (
	"context"
	"sort"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
)

func (m *Managed) cleanupVaultTaskRoles(ctx context.Context) error {
	roleNames := make(map[string]struct{})
	boundaryARNs := make(map[string]struct{})
	m.mu.Lock()
	for _, p := range m.prepared {
		if p.TaskRoleName != "" {
			roleNames[p.TaskRoleName] = struct{}{}
		}
		if p.TaskBoundaryARN != "" {
			boundaryARNs[p.TaskBoundaryARN] = struct{}{}
		}
	}
	m.mu.Unlock()

	prefix := m.run + "-task-"
	var marker *string
	for {
		resp, err := m.iam.ListRoles(ctx, &iam.ListRolesInput{Marker: marker})
		if err != nil {
			return wrapf(ErrCleanup, err, "list IAM roles")
		}
		for _, role := range resp.Roles {
			if name := aws.ToString(role.RoleName); strings.HasPrefix(name, prefix) {
				roleNames[name] = struct{}{}
			}
		}
		if !resp.IsTruncated {
			break
		}
		marker = resp.Marker
	}

	for _, roleName := range sortedKeys(roleNames) {
		if err := m.deleteOwnedTaskRole(ctx, roleName, prefix, boundaryARNs); err != nil {
			return err
		}
	}

	var polMarker *string
	for {
		resp, err := m.iam.ListPolicies(ctx, &iam.ListPoliciesInput{
			Scope:  iamtypes.PolicyScopeTypeLocal,
			Marker: polMarker,
		})
		if err != nil {
			return wrapf(ErrCleanup, err, "list IAM policies")
		}
		for _, pol := range resp.Policies {
			name := aws.ToString(pol.PolicyName)
			arn := aws.ToString(pol.Arn)
			if strings.HasPrefix(name, prefix) && strings.HasSuffix(name, "-boundary") && arn != "" {
				boundaryARNs[arn] = struct{}{}
			}
		}
		if !resp.IsTruncated {
			break
		}
		polMarker = resp.Marker
	}

	for _, policyARN := range sortedKeys(boundaryARNs) {
		if err := m.deleteOwnedBoundaryPolicy(ctx, policyARN); err != nil {
			return err
		}
	}
	return nil
}

func (m *Managed) deleteOwnedTaskRole(ctx context.Context, roleName, prefix string, boundaryARNs map[string]struct{}) error {
	resp, err := m.iam.GetRole(ctx, &iam.GetRoleInput{RoleName: aws.String(roleName)})
	if err != nil {
		if clientErrorCode(err) == "NoSuchEntity" {
			return nil
		}
		return wrapf(ErrCleanup, err, "get role %s", roleName)
	}
	if resp == nil || resp.Role == nil {
		return nil
	}
	tags := iamTagsToMap(resp.Role.Tags)
	if tags["RunId"] != m.run || tags["Role"] != "reader-task" {
		return nil
	}
	if resp.Role.PermissionsBoundary != nil {
		pbARN := aws.ToString(resp.Role.PermissionsBoundary.PermissionsBoundaryArn)
		if strings.HasSuffix(pbARN, "-boundary") {
			polName := pbARN[strings.LastIndex(pbARN, "/")+1:]
			if strings.HasPrefix(polName, prefix) {
				boundaryARNs[pbARN] = struct{}{}
			}
		}
	}
	var polMarker *string
	for {
		polResp, err := m.iam.ListRolePolicies(ctx, &iam.ListRolePoliciesInput{
			RoleName: aws.String(roleName),
			Marker:   polMarker,
		})
		if err != nil {
			if clientErrorCode(err) == "NoSuchEntity" {
				return nil
			}
			return wrapf(ErrCleanup, err, "list role policies for %s", roleName)
		}
		for _, pname := range polResp.PolicyNames {
			if _, err := m.iam.DeleteRolePolicy(ctx, &iam.DeleteRolePolicyInput{
				RoleName:   aws.String(roleName),
				PolicyName: aws.String(pname),
			}); err != nil && clientErrorCode(err) != "NoSuchEntity" {
				return wrapf(ErrCleanup, err, "delete role policy %s/%s", roleName, pname)
			}
		}
		if !polResp.IsTruncated {
			break
		}
		polMarker = polResp.Marker
	}
	var attMarker *string
	for {
		attResp, err := m.iam.ListAttachedRolePolicies(ctx, &iam.ListAttachedRolePoliciesInput{
			RoleName: aws.String(roleName),
			Marker:   attMarker,
		})
		if err != nil {
			if clientErrorCode(err) == "NoSuchEntity" {
				return nil
			}
			return wrapf(ErrCleanup, err, "list attached policies for %s", roleName)
		}
		for _, att := range attResp.AttachedPolicies {
			if _, err := m.iam.DetachRolePolicy(ctx, &iam.DetachRolePolicyInput{
				RoleName:  aws.String(roleName),
				PolicyArn: att.PolicyArn,
			}); err != nil && clientErrorCode(err) != "NoSuchEntity" {
				return wrapf(ErrCleanup, err, "detach policy %s from %s", aws.ToString(att.PolicyArn), roleName)
			}
		}
		if !attResp.IsTruncated {
			break
		}
		attMarker = attResp.Marker
	}
	if _, err := m.iam.DeleteRole(ctx, &iam.DeleteRoleInput{RoleName: aws.String(roleName)}); err != nil && clientErrorCode(err) != "NoSuchEntity" {
		return wrapf(ErrCleanup, err, "delete role %s", roleName)
	}
	return nil
}

func (m *Managed) deleteOwnedBoundaryPolicy(ctx context.Context, policyARN string) error {
	resp, err := m.iam.GetPolicy(ctx, &iam.GetPolicyInput{PolicyArn: aws.String(policyARN)})
	if err != nil {
		if clientErrorCode(err) == "NoSuchEntity" {
			return nil
		}
		return wrapf(ErrCleanup, err, "get boundary policy %s", policyARN)
	}
	if resp == nil || resp.Policy == nil {
		return nil
	}
	tags := iamTagsToMap(resp.Policy.Tags)
	if tags["RunId"] != m.run || tags["Role"] != "reader-task-boundary" {
		return nil
	}
	var verMarker *string
	for {
		verResp, err := m.iam.ListPolicyVersions(ctx, &iam.ListPolicyVersionsInput{
			PolicyArn: aws.String(policyARN),
			Marker:    verMarker,
		})
		if err != nil {
			if clientErrorCode(err) == "NoSuchEntity" {
				return nil
			}
			return wrapf(ErrCleanup, err, "list policy versions for %s", policyARN)
		}
		for _, ver := range verResp.Versions {
			if !ver.IsDefaultVersion && aws.ToString(ver.VersionId) != "" {
				if _, err := m.iam.DeletePolicyVersion(ctx, &iam.DeletePolicyVersionInput{
					PolicyArn: aws.String(policyARN),
					VersionId: ver.VersionId,
				}); err != nil && clientErrorCode(err) != "NoSuchEntity" {
					return wrapf(ErrCleanup, err, "delete policy version %s:%s", policyARN, aws.ToString(ver.VersionId))
				}
			}
		}
		if !verResp.IsTruncated {
			break
		}
		verMarker = verResp.Marker
	}
	if _, err := m.iam.DeletePolicy(ctx, &iam.DeletePolicyInput{PolicyArn: aws.String(policyARN)}); err != nil && clientErrorCode(err) != "NoSuchEntity" {
		return wrapf(ErrCleanup, err, "delete boundary policy %s", policyARN)
	}
	return nil
}

func sortedKeys(set map[string]struct{}) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
