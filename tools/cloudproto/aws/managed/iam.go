package managed

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"sort"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
)

func BuildVaultTaskPolicy(bucket, vault string) map[string]any {
	return map[string]any{
		"Version": "2012-10-17",
		"Statement": []any{
			map[string]any{
				"Sid":    "ReadVaultObjectsAndInbox",
				"Effect": "Allow",
				"Action": []any{"s3:GetObject"},
				"Resource": []any{
					fmt.Sprintf("arn:aws:s3:::%s/objects/%s/*", bucket, vault),
					fmt.Sprintf("arn:aws:s3:::%s/mail/%s/in/*", bucket, vault),
				},
			},
			map[string]any{
				"Sid":    "WriteVaultOutbox",
				"Effect": "Allow",
				"Action": []any{"s3:PutObject"},
				"Resource": []any{
					fmt.Sprintf("arn:aws:s3:::%s/mail/%s/out/*", bucket, vault),
				},
			},
		},
	}
}

func BuildVaultTaskPermissionsBoundary(bucket, vault string) map[string]any {
	return BuildVaultTaskPolicy(bucket, vault)
}

func BuildTaskTrustPolicy(accountID, region string) map[string]any {
	return map[string]any{
		"Version": "2012-10-17",
		"Statement": []any{
			map[string]any{
				"Effect":    "Allow",
				"Principal": map[string]any{"Service": "ecs-tasks.amazonaws.com"},
				"Action":    "sts:AssumeRole",
				"Condition": map[string]any{
					"StringEquals": map[string]any{"aws:SourceAccount": accountID},
					"ArnLike":      map[string]any{"aws:SourceArn": fmt.Sprintf("arn:aws:ecs:%s:%s:*", region, accountID)},
				},
			},
		},
	}
}

func decodeIAMPolicyDocument(raw string) (map[string]any, bool) {
	if raw == "" {
		return nil, false
	}
	unescaped, err := url.PathUnescape(raw)
	if err != nil {
		return nil, false
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(unescaped), &decoded); err != nil || decoded == nil {
		return nil, false
	}
	return decoded, true
}

func (m *Managed) ensureVaultTaskBoundaryPolicy(ctx context.Context, vault string) (string, string, error) {
	accountID, err := m.getAccountID(ctx)
	if err != nil {
		return "", "", err
	}
	policyName := fmt.Sprintf("%s-task-%s-boundary", m.run, VaultSlug(vault))
	expectedDoc := BuildVaultTaskPermissionsBoundary(m.bucket, vault)
	policyBytes, err := json.Marshal(expectedDoc)
	if err != nil {
		return "", "", wrapf(ErrManaged, err, "marshal vault task boundary policy")
	}
	policyDoc := string(policyBytes)
	if len(policyDoc) > IAMManagedPolicyMaxChars {
		return "", "", errf(ErrValidation, "vault task permissions boundary %q exceeds IAM %d char limit", policyName, IAMManagedPolicyMaxChars)
	}
	policyARN := fmt.Sprintf("arn:aws:iam::%s:policy/%s", accountID, policyName)

	resp, err := m.iam.GetPolicy(ctx, &iam.GetPolicyInput{PolicyArn: aws.String(policyARN)})
	if err == nil {
		pol := resp.Policy
		if pol == nil {
			return "", "", errf(ErrManaged, "GetPolicy returned nil policy for %s", policyARN)
		}
		tags := iamTagsToMap(pol.Tags)
		if tags["RunId"] != m.run || tags["Vault"] != vault || tags["Role"] != "reader-task-boundary" {
			return "", "", errf(ErrManaged, "refusing to change a policy outside this run")
		}
		if defaultVer := aws.ToString(pol.DefaultVersionId); defaultVer != "" {
			verResp, err := m.iam.GetPolicyVersion(ctx, &iam.GetPolicyVersionInput{
				PolicyArn: aws.String(policyARN),
				VersionId: aws.String(defaultVer),
			})
			if err != nil {
				return "", "", wrapf(ErrManaged, err, "get policy version %s:%s", policyARN, defaultVer)
			}
			var rawDoc string
			if verResp != nil && verResp.PolicyVersion != nil {
				rawDoc = aws.ToString(verResp.PolicyVersion.Document)
			}
			currentDoc, ok := decodeIAMPolicyDocument(rawDoc)
			if !ok || !reflect.DeepEqual(currentDoc, expectedDoc) {
				if err := m.reconcilePolicyVersion(ctx, policyARN, policyDoc); err != nil {
					return "", "", err
				}
			}
		}
		actualARN := aws.ToString(pol.Arn)
		if actualARN == "" {
			actualARN = policyARN
		}
		return policyName, actualARN, nil
	}
	if clientErrorCode(err) != "NoSuchEntity" {
		return "", "", wrapf(ErrManaged, err, "get policy %s", policyARN)
	}

	created, err := m.iam.CreatePolicy(ctx, &iam.CreatePolicyInput{
		PolicyName:     aws.String(policyName),
		PolicyDocument: aws.String(policyDoc),
		Description:    aws.String(fmt.Sprintf("Scoped permissions boundary for %s vault %s task role", m.run, vault)),
		Tags: []iamtypes.Tag{
			{Key: aws.String("RunId"), Value: aws.String(m.run)},
			{Key: aws.String("Vault"), Value: aws.String(vault)},
			{Key: aws.String("Role"), Value: aws.String("reader-task-boundary")},
		},
	})
	if err != nil {
		return "", "", wrapf(ErrManaged, err, "create boundary policy %s", policyName)
	}
	createdARN := policyARN
	if created != nil && created.Policy != nil && aws.ToString(created.Policy.Arn) != "" {
		createdARN = aws.ToString(created.Policy.Arn)
	}
	return policyName, createdARN, nil
}

func (m *Managed) reconcilePolicyVersion(ctx context.Context, policyARN, policyDoc string) error {
	var versions []iamtypes.PolicyVersion
	var marker *string
	for {
		resp, err := m.iam.ListPolicyVersions(ctx, &iam.ListPolicyVersionsInput{
			PolicyArn: aws.String(policyARN),
			Marker:    marker,
		})
		if err != nil {
			return wrapf(ErrManaged, err, "list policy versions for %s", policyARN)
		}
		versions = append(versions, resp.Versions...)
		if !resp.IsTruncated {
			break
		}
		marker = resp.Marker
	}
	if len(versions) >= 5 {
		var nonDefault []iamtypes.PolicyVersion
		for _, v := range versions {
			if !v.IsDefaultVersion {
				nonDefault = append(nonDefault, v)
			}
		}
		if len(nonDefault) > 0 {
			sort.Slice(nonDefault, func(i, j int) bool {
				return policyVersionTime(nonDefault[i]).Before(policyVersionTime(nonDefault[j]))
			})
			if _, err := m.iam.DeletePolicyVersion(ctx, &iam.DeletePolicyVersionInput{
				PolicyArn: aws.String(policyARN),
				VersionId: nonDefault[0].VersionId,
			}); err != nil {
				return wrapf(ErrManaged, err, "delete oldest policy version for %s", policyARN)
			}
		}
	}
	if _, err := m.iam.CreatePolicyVersion(ctx, &iam.CreatePolicyVersionInput{
		PolicyArn:      aws.String(policyARN),
		PolicyDocument: aws.String(policyDoc),
		SetAsDefault:   true,
	}); err != nil {
		return wrapf(ErrManaged, err, "create policy version for %s", policyARN)
	}
	return nil
}

func policyVersionTime(v iamtypes.PolicyVersion) time.Time {
	if v.CreateDate == nil {
		return time.Time{}
	}
	return *v.CreateDate
}

func (m *Managed) ensureVaultTaskRole(ctx context.Context, vault string) (roleName, roleARN, boundaryName, boundaryARN string, err error) {
	accountID, err := m.getAccountID(ctx)
	if err != nil {
		return "", "", "", "", err
	}
	roleName = fmt.Sprintf("%s-task-%s", m.run, VaultSlug(vault))
	boundaryName, boundaryARN, err = m.ensureVaultTaskBoundaryPolicy(ctx, vault)
	if err != nil {
		return "", "", "", "", err
	}
	trustBytes, err := json.Marshal(BuildTaskTrustPolicy(accountID, m.region))
	if err != nil {
		return "", "", "", "", wrapf(ErrManaged, err, "marshal trust policy")
	}

	resp, err := m.iam.GetRole(ctx, &iam.GetRoleInput{RoleName: aws.String(roleName)})
	if err == nil {
		role := resp.Role
		if role == nil {
			return "", "", "", "", errf(ErrManaged, "GetRole returned nil role for %s", roleName)
		}
		tags := iamTagsToMap(role.Tags)
		if tags["RunId"] != m.run || tags["Vault"] != vault || tags["Role"] != "reader-task" {
			return "", "", "", "", errf(ErrManaged, "refusing to change a role outside this run")
		}
		actualBoundary := ""
		if role.PermissionsBoundary != nil {
			actualBoundary = aws.ToString(role.PermissionsBoundary.PermissionsBoundaryArn)
		}
		if actualBoundary != boundaryARN {
			if _, err := m.iam.PutRolePermissionsBoundary(ctx, &iam.PutRolePermissionsBoundaryInput{
				RoleName:            aws.String(roleName),
				PermissionsBoundary: aws.String(boundaryARN),
			}); err != nil {
				return "", "", "", "", wrapf(ErrManaged, err, "put permissions boundary on role %s", roleName)
			}
		}
		roleARN = aws.ToString(role.Arn)
	} else if clientErrorCode(err) == "NoSuchEntity" {
		created, createErr := m.iam.CreateRole(ctx, &iam.CreateRoleInput{
			RoleName:                 aws.String(roleName),
			AssumeRolePolicyDocument: aws.String(string(trustBytes)),
			PermissionsBoundary:      aws.String(boundaryARN),
			Description:              aws.String(fmt.Sprintf("Scoped read/mailbox task role for %s vault %s", m.run, vault)),
			Tags: []iamtypes.Tag{
				{Key: aws.String("RunId"), Value: aws.String(m.run)},
				{Key: aws.String("Vault"), Value: aws.String(vault)},
				{Key: aws.String("Role"), Value: aws.String("reader-task")},
			},
		})
		if createErr != nil {
			return "", "", "", "", wrapf(ErrManaged, createErr, "create task role %s", roleName)
		}
		roleARN = aws.ToString(created.Role.Arn)
	} else {
		return "", "", "", "", wrapf(ErrManaged, err, "get role %s", roleName)
	}

	policyBytes, err := json.Marshal(BuildVaultTaskPolicy(m.bucket, vault))
	if err != nil {
		return "", "", "", "", wrapf(ErrManaged, err, "marshal task inline policy")
	}
	if _, err := m.iam.PutRolePolicy(ctx, &iam.PutRolePolicyInput{
		RoleName:       aws.String(roleName),
		PolicyName:     aws.String("VaultMailboxReadOnly"),
		PolicyDocument: aws.String(string(policyBytes)),
	}); err != nil {
		return "", "", "", "", wrapf(ErrManaged, err, "put inline policy on role %s", roleName)
	}
	return roleName, roleARN, boundaryName, boundaryARN, nil
}
