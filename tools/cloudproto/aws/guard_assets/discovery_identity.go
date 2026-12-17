package guard

import (
	"context"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
	logstypes "github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs/types"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	cognitotypes "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
	"github.com/aws/aws-sdk-go-v2/service/iam"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/aws-sdk-go-v2/service/kms"
	kmstypes "github.com/aws/aws-sdk-go-v2/service/kms/types"
	"github.com/aws/aws-sdk-go-v2/service/verifiedpermissions"
	avptypes "github.com/aws/aws-sdk-go-v2/service/verifiedpermissions/types"
)

func (c *RunCleaner) listOwnedKMSKeysAndAliases(ctx context.Context, rehearsalOnly bool, rehearsalID string) ([]kmstypes.KeyMetadata, []kmstypes.AliasListEntry, error) {
	var keyEntries []kmstypes.KeyListEntry
	var marker *string
	for {
		out, err := c.clients.KMS.ListKeys(ctx, &kms.ListKeysInput{Marker: marker})
		if err != nil {
			return nil, nil, err
		}
		keyEntries = append(keyEntries, out.Keys...)
		if !out.Truncated || out.NextMarker == nil || *out.NextMarker == "" {
			break
		}
		marker = out.NextMarker
	}

	var ownedKeys []kmstypes.KeyMetadata
	ownedKeyIDs := make(map[string]struct{})
	for _, entry := range keyEntries {
		keyID := aws.ToString(entry.KeyId)
		desc, err := c.clients.KMS.DescribeKey(ctx, &kms.DescribeKeyInput{KeyId: aws.String(keyID)})
		if err != nil {
			if IsNotFound(err) || IsAccessDenied(err) {
				continue
			}
			return nil, nil, err
		}
		if desc.KeyMetadata == nil || desc.KeyMetadata.KeyManager != kmstypes.KeyManagerTypeCustomer {
			continue
		}
		rawTags, err := c.listKMSKeyTags(ctx, keyID)
		if err != nil {
			if IsNotFound(err) || IsAccessDenied(err) {
				continue
			}
			return nil, nil, err
		}
		tags := tagsFromKMS(rawTags)
		if tags[RunTagKey] != c.run {
			continue
		}
		if rehearsalOnly {
			if tags[PurposeTagKey] != RehearsalPurpose {
				continue
			}
			if rehearsalID != "" && tags[RehearsalIDTagKey] != rehearsalID {
				continue
			}
		}
		ownedKeys = append(ownedKeys, *desc.KeyMetadata)
		ownedKeyIDs[aws.ToString(desc.KeyMetadata.KeyId)] = struct{}{}
	}

	var aliases []kmstypes.AliasListEntry
	marker = nil
	for {
		out, err := c.clients.KMS.ListAliases(ctx, &kms.ListAliasesInput{Marker: marker})
		if err != nil {
			return nil, nil, err
		}
		aliases = append(aliases, out.Aliases...)
		if !out.Truncated || out.NextMarker == nil || *out.NextMarker == "" {
			break
		}
		marker = out.NextMarker
	}

	expectedRehearsalAlias := RehearsalAliasName(c.run)
	var ownedAliases []kmstypes.AliasListEntry
	for _, alias := range aliases {
		aliasName := aws.ToString(alias.AliasName)
		if !strings.HasPrefix(aliasName, "alias/") {
			continue
		}
		if rehearsalOnly {
			if aliasName != expectedRehearsalAlias {
				continue
			}
		} else {
			shortName := strings.TrimPrefix(aliasName, "alias/")
			if !HasRunPrefix(shortName, c.run, true) {
				continue
			}
		}
		targetKeyID := aws.ToString(alias.TargetKeyId)
		if _, ok := ownedKeyIDs[targetKeyID]; targetKeyID == "" || !ok {
			continue
		}
		ownedAliases = append(ownedAliases, alias)
	}
	return ownedKeys, ownedAliases, nil
}

func (c *RunCleaner) listKMSKeyTags(ctx context.Context, keyID string) ([]kmstypes.Tag, error) {
	var tags []kmstypes.Tag
	var marker *string
	for {
		out, err := c.clients.KMS.ListResourceTags(ctx, &kms.ListResourceTagsInput{
			KeyId:  aws.String(keyID),
			Marker: marker,
		})
		if err != nil {
			return nil, err
		}
		tags = append(tags, out.Tags...)
		if !out.Truncated || out.NextMarker == nil || *out.NextMarker == "" {
			break
		}
		marker = out.NextMarker
	}
	return tags, nil
}

func (c *RunCleaner) listOwnedCognitoPools(ctx context.Context) ([]cognitotypes.UserPoolType, error) {
	var pools []cognitotypes.UserPoolDescriptionType
	var nextToken *string
	for {
		out, err := c.clients.Cognito.ListUserPools(ctx, &cognitoidentityprovider.ListUserPoolsInput{
			MaxResults: aws.Int32(60),
			NextToken:  nextToken,
		})
		if err != nil {
			if IsNotFound(err) {
				return nil, nil
			}
			return nil, err
		}
		pools = append(pools, out.UserPools...)
		if out.NextToken == nil || *out.NextToken == "" {
			break
		}
		nextToken = out.NextToken
	}

	var owned []cognitotypes.UserPoolType
	for _, pool := range pools {
		if !HasRunPrefix(aws.ToString(pool.Name), c.run, false) {
			continue
		}
		desc, err := c.clients.Cognito.DescribeUserPool(ctx, &cognitoidentityprovider.DescribeUserPoolInput{
			UserPoolId: pool.Id,
		})
		if err != nil {
			if IsNotFound(err) {
				continue
			}
			return nil, err
		}
		if desc.UserPool != nil && desc.UserPool.UserPoolTags[RunTagKey] == c.run {
			owned = append(owned, *desc.UserPool)
		}
	}
	return owned, nil
}

func (c *RunCleaner) listOwnedPolicyStores(ctx context.Context) ([]avptypes.PolicyStoreItem, error) {
	var stores []avptypes.PolicyStoreItem
	var nextToken *string
	for {
		out, err := c.clients.AVP.ListPolicyStores(ctx, &verifiedpermissions.ListPolicyStoresInput{
			NextToken: nextToken,
		})
		if err != nil {
			if IsNotFound(err) {
				return nil, nil
			}
			return nil, err
		}
		stores = append(stores, out.PolicyStores...)
		if out.NextToken == nil || *out.NextToken == "" {
			break
		}
		nextToken = out.NextToken
	}

	var owned []avptypes.PolicyStoreItem
	for _, store := range stores {
		arn := aws.ToString(store.Arn)
		if arn == "" {
			continue
		}
		tagOut, err := c.clients.AVP.ListTagsForResource(ctx, &verifiedpermissions.ListTagsForResourceInput{
			ResourceArn: aws.String(arn),
		})
		if err != nil {
			if IsNotFound(err) {
				continue
			}
			return nil, err
		}
		if tagOut.Tags[RunTagKey] == c.run {
			owned = append(owned, store)
		}
	}
	return owned, nil
}

func (c *RunCleaner) listOwnedLogGroups(ctx context.Context, excludeGuard bool) ([]logstypes.LogGroup, error) {
	prefixes := []string{
		"/aws/lambda/" + c.run + "-",
		"/ecs/" + c.run,
		"/rhizome/" + c.run,
		c.run + "-",
	}
	seen := make(map[string]struct{})
	var owned []logstypes.LogGroup
	for _, prefix := range prefixes {
		var nextToken *string
		for {
			out, err := c.clients.Logs.DescribeLogGroups(ctx, &cloudwatchlogs.DescribeLogGroupsInput{
				LogGroupNamePrefix: aws.String(prefix),
				NextToken:          nextToken,
			})
			if err != nil {
				return nil, err
			}
			for _, group := range out.LogGroups {
				name := aws.ToString(group.LogGroupName)
				if _, ok := seen[name]; ok {
					continue
				}
				seen[name] = struct{}{}
				if excludeGuard && IsGuardLogGroup(name, c.run) {
					continue
				}
				arn := strings.TrimSuffix(aws.ToString(group.Arn), ":*")
				tagOut, err := c.clients.Logs.ListTagsForResource(ctx, &cloudwatchlogs.ListTagsForResourceInput{
					ResourceArn: aws.String(arn),
				})
				if err != nil {
					if IsNotFound(err) {
						continue
					}
					return nil, err
				}
				if tagOut.Tags[RunTagKey] == c.run {
					owned = append(owned, group)
				}
			}
			if out.NextToken == nil || *out.NextToken == "" {
				break
			}
			nextToken = out.NextToken
		}
	}
	return owned, nil
}

func (c *RunCleaner) listIAMRoleTags(ctx context.Context, roleName string) ([]iamtypes.Tag, error) {
	var tags []iamtypes.Tag
	var marker *string
	for {
		out, err := c.clients.IAM.ListRoleTags(ctx, &iam.ListRoleTagsInput{
			RoleName: aws.String(roleName),
			Marker:   marker,
		})
		if err != nil {
			return nil, err
		}
		tags = append(tags, out.Tags...)
		if !out.IsTruncated || out.Marker == nil || *out.Marker == "" {
			break
		}
		marker = out.Marker
	}
	return tags, nil
}

func (c *RunCleaner) listOwnedIAMRolesAndPolicies(ctx context.Context, excludeGuard bool) ([]iamtypes.Role, []iamtypes.Policy, error) {
	var ownedRoles []iamtypes.Role
	var marker *string
	for {
		out, err := c.clients.IAM.ListRoles(ctx, &iam.ListRolesInput{Marker: marker})
		if err != nil {
			return nil, nil, err
		}
		for _, role := range out.Roles {
			name := aws.ToString(role.RoleName)
			if !HasRunPrefix(name, c.run, false) {
				continue
			}
			if excludeGuard && IsGuardRole(name, c.run) {
				continue
			}
			rawTags, err := c.listIAMRoleTags(ctx, name)
			if err != nil {
				if IsNotFound(err) {
					continue
				}
				return nil, nil, err
			}
			if tagsFromIAM(rawTags)[RunTagKey] == c.run {
				ownedRoles = append(ownedRoles, role)
			}
		}
		if !out.IsTruncated || out.Marker == nil || *out.Marker == "" {
			break
		}
		marker = out.Marker
	}

	var ownedPolicies []iamtypes.Policy
	marker = nil
	for {
		out, err := c.clients.IAM.ListPolicies(ctx, &iam.ListPoliciesInput{
			Scope:  iamtypes.PolicyScopeTypeLocal,
			Marker: marker,
		})
		if err != nil {
			return nil, nil, err
		}
		for _, policy := range out.Policies {
			name := aws.ToString(policy.PolicyName)
			if !HasRunPrefix(name, c.run, false) {
				continue
			}
			if excludeGuard && IsGuardPolicy(name, c.run) {
				continue
			}
			if IsGuardPolicy(name, c.run) {
				ownedPolicies = append(ownedPolicies, policy)
				continue
			}
			detail, err := c.clients.IAM.GetPolicy(ctx, &iam.GetPolicyInput{PolicyArn: policy.Arn})
			if err != nil {
				if IsNotFound(err) {
					continue
				}
				return nil, nil, err
			}
			if detail.Policy != nil && tagsFromIAM(detail.Policy.Tags)[RunTagKey] == c.run {
				ownedPolicies = append(ownedPolicies, policy)
			}
		}
		if !out.IsTruncated || out.Marker == nil || *out.Marker == "" {
			break
		}
		marker = out.Marker
	}
	return ownedRoles, ownedPolicies, nil
}
