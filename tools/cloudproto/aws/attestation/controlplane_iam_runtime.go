package attestation

import (
	"errors"
	"fmt"
)

// PublisherRolePolicyConfig configures the least-privilege IAM policy for
// PublisherRole (prepares content-addressed bundles & encrypted snapshots).
type PublisherRolePolicyConfig struct {
	KeyARN                  string
	Run                     string
	Vault                   string
	BundleBucketPrefixARN   string
	SnapshotBucketPrefixARN string
	StagedDeployTableARN    string // optional
}

// PublisherRolePolicy builds the least-privilege IAM policy for PublisherRole.
// It may upload bundles/encrypted snapshots and call kms:Encrypt under scoped
// context, and is explicitly denied kms:Decrypt, kms:PutKeyPolicy, and
// secretsmanager:GetSecretValue.
func PublisherRolePolicy(cfg PublisherRolePolicyConfig) (PolicyDocument, error) {
	if _, err := ValidateKeyARN(cfg.KeyARN); err != nil {
		return PolicyDocument{}, err
	}
	if err := ValidateRunID(cfg.Run); err != nil {
		return PolicyDocument{}, err
	}
	if err := ValidateBindingID(cfg.Vault, "vault"); err != nil {
		return PolicyDocument{}, err
	}
	if !s3ObjectARNRe.MatchString(cfg.BundleBucketPrefixARN) {
		return PolicyDocument{}, errors.New("bundle_bucket_prefix_arn must be a concrete S3 object ARN prefix")
	}
	if !s3ObjectARNRe.MatchString(cfg.SnapshotBucketPrefixARN) {
		return PolicyDocument{}, errors.New("snapshot_bucket_prefix_arn must be a concrete S3 object ARN prefix")
	}
	if cfg.StagedDeployTableARN != "" && !dynamoTableARNRe.MatchString(cfg.StagedDeployTableARN) {
		return PolicyDocument{}, errors.New("staged_deploy_table_arn must be a concrete DynamoDB table ARN")
	}

	stmts := []PolicyStatement{
		{
			Sid:      "AllowBundleAndSnapshotUpload",
			Effect:   "Allow",
			Action:   []string{"s3:PutObject", "s3:GetObject", "s3:GetObjectVersion"},
			Resource: []string{cfg.BundleBucketPrefixARN, cfg.SnapshotBucketPrefixARN},
		},
		{
			Sid:      "AllowScopedKMSEncryptOnly",
			Effect:   "Allow",
			Action:   "kms:Encrypt",
			Resource: cfg.KeyARN,
			Condition: map[string]map[string]any{
				"StringEquals": {
					"aws:ResourceTag/RunId":       cfg.Run,
					"aws:ResourceTag/VaultId":     cfg.Vault,
					"kms:EncryptionContext:run":   cfg.Run,
					"kms:EncryptionContext:vault": cfg.Vault,
				},
				"Null":                      {"kms:EncryptionContext:revision": "false"},
				"StringLike":                {"kms:EncryptionContext:revision": "?*"},
				"ForAllValues:StringEquals": {"kms:EncryptionContextKeys": cloneContextKeys()},
			},
		},
	}
	if cfg.StagedDeployTableARN != "" {
		stmts = append(stmts, PolicyStatement{
			Sid:      "AllowStageDeploymentProposal",
			Effect:   "Allow",
			Action:   "dynamodb:PutItem",
			Resource: cfg.StagedDeployTableARN,
		})
	}
	stmts = append(stmts, PolicyStatement{
		Sid:      "DenyKMSDecryptAdminAndSecrets",
		Effect:   "Deny",
		Action:   []string{"kms:Decrypt", "kms:PutKeyPolicy", "secretsmanager:GetSecretValue"},
		Resource: "*",
	})
	return PolicyDocument{Version: iamPolicyVersion, Statement: stmts}, nil
}

// APIBrokerRolePolicyConfig configures the least-privilege IAM policy for
// APIBrokerRole, matching tools/cloudproto/aws/modelbroker/stack.yaml.
type APIBrokerRolePolicyConfig struct {
	Region             string
	Partition          string
	BrokerSecretARN    string
	BrokerSecretKeyARN string
	AuthorityTableARN  string
	LedgerTableARN     string
	PolicyTableARN     string // optional: explicitly denied if supplied
}

// APIBrokerRolePolicy builds the least-privilege IAM policy for APIBrokerRole.
// It can read only its dedicated provider secret via Secrets Manager, create
// unapproved challenges (excluding approved/approvedUntilMs), consume approved
// challenges inside TransactWriteItems, and record spend in Ledger. It is
// strictly denied approving challenges or modifying policy tables.
func APIBrokerRolePolicy(cfg APIBrokerRolePolicyConfig) (PolicyDocument, error) {
	partition, err := resolvePolicyPartition(cfg.Partition)
	if err != nil {
		return PolicyDocument{}, err
	}
	if err := ValidateRegion(cfg.Region); err != nil {
		return PolicyDocument{}, err
	}
	if !secretARNRe.MatchString(cfg.BrokerSecretARN) {
		return PolicyDocument{}, errors.New("broker_secret_arn must be a concrete Secrets Manager ARN")
	}
	if _, err := ValidateKeyARN(cfg.BrokerSecretKeyARN); err != nil {
		return PolicyDocument{}, fmt.Errorf("broker_secret_key_arn: %w", err)
	}
	if !dynamoTableARNRe.MatchString(cfg.AuthorityTableARN) {
		return PolicyDocument{}, errors.New("authority_table_arn must be a concrete DynamoDB table ARN")
	}
	if !dynamoTableARNRe.MatchString(cfg.LedgerTableARN) {
		return PolicyDocument{}, errors.New("ledger_table_arn must be a concrete DynamoDB table ARN")
	}
	if cfg.PolicyTableARN != "" && !dynamoTableARNRe.MatchString(cfg.PolicyTableARN) {
		return PolicyDocument{}, errors.New("policy_table_arn must be a concrete DynamoDB table ARN")
	}
	if cfg.PolicyTableARN == cfg.AuthorityTableARN || cfg.PolicyTableARN == cfg.LedgerTableARN {
		return PolicyDocument{}, errors.New("policy_table_arn must be distinct from authority and ledger tables")
	}

	urlSuffix := "amazonaws.com"
	if partition == "aws-cn" {
		urlSuffix = "amazonaws.com.cn"
	}

	stmts := []PolicyStatement{
		{
			Sid:      "AllowBrokerProviderSecretRead",
			Effect:   "Allow",
			Action:   []string{"secretsmanager:DescribeSecret", "secretsmanager:GetSecretValue"},
			Resource: cfg.BrokerSecretARN,
		},
		{
			Sid:      "AllowBrokerSecretKMSDecryptViaSecretsManager",
			Effect:   "Allow",
			Action:   "kms:Decrypt",
			Resource: cfg.BrokerSecretKeyARN,
			Condition: map[string]map[string]any{
				"StringEquals": {
					"kms:ViaService":                  fmt.Sprintf("secretsmanager.%s.%s", cfg.Region, urlSuffix),
					"kms:EncryptionContext:SecretARN": cfg.BrokerSecretARN,
				},
			},
		},
		{
			Sid:      "AllowIssueUnapprovedChallenge",
			Effect:   "Allow",
			Action:   "dynamodb:PutItem",
			Resource: cfg.AuthorityTableARN,
			Condition: map[string]map[string]any{
				"ForAllValues:StringEquals": {
					"dynamodb:Attributes": []string{"pk", "grantDigest", "challenge", "purgeAt"},
				},
				"Null": {
					"dynamodb:Attributes": "false",
				},
			},
		},
		{
			Sid:      "AllowReadChallengeRow",
			Effect:   "Allow",
			Action:   "dynamodb:GetItem",
			Resource: cfg.AuthorityTableARN,
		},
		{
			Sid:      "AllowConsumeChallengeInTransaction",
			Effect:   "Allow",
			Action:   "dynamodb:DeleteItem",
			Resource: cfg.AuthorityTableARN,
			Condition: map[string]map[string]any{
				"ForAnyValue:StringEquals": {
					"dynamodb:EnclosingOperation": []string{"TransactWriteItems"},
				},
			},
		},
		{
			Sid:      "AllowSpendLedgerWriteInTransaction",
			Effect:   "Allow",
			Action:   []string{"dynamodb:PutItem", "dynamodb:UpdateItem"},
			Resource: cfg.LedgerTableARN,
			Condition: map[string]map[string]any{
				"ForAnyValue:StringEquals": {
					"dynamodb:EnclosingOperation": []string{"TransactWriteItems"},
				},
			},
		},
		{
			Sid:      "DenySelfApprovalOnAuthorityTable",
			Effect:   "Deny",
			Action:   "dynamodb:UpdateItem",
			Resource: cfg.AuthorityTableARN,
		},
		{
			Sid:      "DenyApprovalAttributesOnAuthorityTable",
			Effect:   "Deny",
			Action:   []string{"dynamodb:PutItem", "dynamodb:UpdateItem"},
			Resource: cfg.AuthorityTableARN,
			Condition: map[string]map[string]any{
				"ForAnyValue:StringEquals": {
					"dynamodb:Attributes": []string{"approved", "approvedUntilMs"},
				},
			},
		},
		{
			Sid:      "DenyKMSAdmin",
			Effect:   "Deny",
			Action:   "kms:PutKeyPolicy",
			Resource: "*",
		},
	}
	if cfg.PolicyTableARN != "" {
		stmts = append(stmts, PolicyStatement{
			Sid:      "DenyPolicyTableMutations",
			Effect:   "Deny",
			Action:   []string{"dynamodb:PutItem", "dynamodb:UpdateItem", "dynamodb:DeleteItem"},
			Resource: cfg.PolicyTableARN,
		})
	}
	return PolicyDocument{Version: iamPolicyVersion, Statement: stmts}, nil
}

// ComputeHostRolePolicyConfig configures the least-privilege IAM policy for
// ComputeHostRole (untrusted parent EC2 host running Nitro Enclaves).
type ComputeHostRolePolicyConfig struct {
	BundleBucketPrefixARN   string
	SnapshotBucketPrefixARN string
	HostLogGroupARN         string // optional
}

// ComputeHostRolePolicy builds the least-privilege IAM policy for
// ComputeHostRole. It may only fetch encrypted bundles/snapshots and emit host
// telemetry logs; it is explicitly denied kms:Decrypt, kms:Encrypt,
// kms:PutKeyPolicy, secretsmanager:GetSecretValue, and all S3/DynamoDB writes.
func ComputeHostRolePolicy(cfg ComputeHostRolePolicyConfig) (PolicyDocument, error) {
	if !s3ObjectARNRe.MatchString(cfg.BundleBucketPrefixARN) {
		return PolicyDocument{}, errors.New("bundle_bucket_prefix_arn must be a concrete S3 object ARN prefix")
	}
	if !s3ObjectARNRe.MatchString(cfg.SnapshotBucketPrefixARN) {
		return PolicyDocument{}, errors.New("snapshot_bucket_prefix_arn must be a concrete S3 object ARN prefix")
	}
	if cfg.HostLogGroupARN != "" && !logGroupStreamRe.MatchString(cfg.HostLogGroupARN) {
		return PolicyDocument{}, errors.New("host_log_group_arn must be a concrete CloudWatch Logs ARN")
	}

	stmts := []PolicyStatement{
		{
			Sid:      "AllowReadOnlyCiphertextAndBundleFetch",
			Effect:   "Allow",
			Action:   []string{"s3:GetObject", "s3:GetObjectVersion"},
			Resource: []string{cfg.BundleBucketPrefixARN, cfg.SnapshotBucketPrefixARN},
		},
	}
	if cfg.HostLogGroupARN != "" {
		stmts = append(stmts, PolicyStatement{
			Sid:      "AllowHostTelemetryLogs",
			Effect:   "Allow",
			Action:   []string{"logs:CreateLogStream", "logs:PutLogEvents"},
			Resource: cfg.HostLogGroupARN,
		})
	}
	stmts = append(stmts,
		PolicyStatement{
			Sid:      "DenyAllKMSAndSecretsAccess",
			Effect:   "Deny",
			Action:   []string{"kms:Decrypt", "kms:Encrypt", "kms:PutKeyPolicy", "secretsmanager:GetSecretValue"},
			Resource: "*",
		},
		PolicyStatement{
			Sid:      "DenyManifestAndPolicyWrites",
			Effect:   "Deny",
			Action:   []string{"s3:PutObject", "s3:DeleteObject", "dynamodb:PutItem", "dynamodb:UpdateItem", "dynamodb:DeleteItem"},
			Resource: "*",
		},
	)
	return PolicyDocument{Version: iamPolicyVersion, Statement: stmts}, nil
}
