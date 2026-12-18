package attestation

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
)

var (
	dynamoTableARNRe = regexp.MustCompile(`^arn:(aws|aws-us-gov|aws-cn):dynamodb:[a-z0-9-]+:[0-9]{12}:table/[A-Za-z0-9_.-]{3,255}$`)
	s3ObjectARNRe    = regexp.MustCompile(`^arn:(aws|aws-us-gov|aws-cn):s3:::[a-z0-9.-]{3,63}/.+$`)
	cognitoPoolARNRe = regexp.MustCompile(`^arn:(aws|aws-us-gov|aws-cn):cognito-idp:[a-z0-9-]+:[0-9]{12}:userpool/[A-Za-z0-9_-]+$`)
	avpPolicyStoreRe = regexp.MustCompile(`^arn:(aws|aws-us-gov|aws-cn):verifiedpermissions::[0-9]{12}:policy-store/[A-Za-z0-9-]+$`)
	secretARNRe      = regexp.MustCompile(`^arn:(aws|aws-us-gov|aws-cn):secretsmanager:[a-z0-9-]+:[0-9]{12}:secret:[A-Za-z0-9/_+=.@-]+$`)
	logGroupStreamRe = regexp.MustCompile(`^arn:(aws|aws-us-gov|aws-cn):logs:[a-z0-9-]+:[0-9]{12}:log-group:[^*]+(?::\*|:log-stream:.+)?$`)
)

// SignInRolePolicyConfig configures the least-privilege IAM policy for the
// browser sign-in / session exchange role.
type SignInRolePolicyConfig struct {
	CognitoUserPoolARN string
	SessionTableARN    string
}

// SignInRolePolicy builds the least-privilege IAM policy for SignInRole.
// It can verify Cognito sessions and manage login session records, and is
// explicitly denied KMS decrypt/admin and Secrets Manager reads.
func SignInRolePolicy(cfg SignInRolePolicyConfig) (PolicyDocument, error) {
	if !cognitoPoolARNRe.MatchString(cfg.CognitoUserPoolARN) {
		return PolicyDocument{}, errors.New("cognito_user_pool_arn must be a concrete Cognito user pool ARN")
	}
	if !dynamoTableARNRe.MatchString(cfg.SessionTableARN) {
		return PolicyDocument{}, errors.New("session_table_arn must be a concrete DynamoDB table ARN")
	}
	return PolicyDocument{
		Version: iamPolicyVersion,
		Statement: []PolicyStatement{
			{
				Sid:      "AllowCognitoSignInLookup",
				Effect:   "Allow",
				Action:   []string{"cognito-idp:GetUser", "cognito-idp:AdminGetUser", "cognito-idp:InitiateAuth"},
				Resource: cfg.CognitoUserPoolARN,
			},
			{
				Sid:      "AllowSessionTableCRUD",
				Effect:   "Allow",
				Action:   []string{"dynamodb:GetItem", "dynamodb:PutItem", "dynamodb:DeleteItem"},
				Resource: cfg.SessionTableARN,
			},
			{
				Sid:      "DenySecretsAndKMSAccess",
				Effect:   "Deny",
				Action:   []string{"kms:Decrypt", "kms:PutKeyPolicy", "secretsmanager:GetSecretValue"},
				Resource: "*",
			},
		},
	}, nil
}

// PolicyServiceRolePolicyConfig configures the least-privilege IAM policy for
// PolicyService (authoritative viewer sharing, release verification, and
// broker challenge approval).
type PolicyServiceRolePolicyConfig struct {
	AVPPolicyStoreARN   string
	PolicyTableARN      string
	AuthorityTableARN   string // optional: enables approving broker challenges
	PolicySigningKeyARN string // optional: asymmetric kms:Sign / kms:GetPublicKey only
}

// PolicyServiceRolePolicy builds the least-privilege IAM policy for
// PolicyServiceRole. It NEVER holds kms:Decrypt or secretsmanager:GetSecretValue.
func PolicyServiceRolePolicy(cfg PolicyServiceRolePolicyConfig) (PolicyDocument, error) {
	if !avpPolicyStoreRe.MatchString(cfg.AVPPolicyStoreARN) {
		return PolicyDocument{}, errors.New("avp_policy_store_arn must be a concrete Verified Permissions policy store ARN")
	}
	if !dynamoTableARNRe.MatchString(cfg.PolicyTableARN) {
		return PolicyDocument{}, errors.New("policy_table_arn must be a concrete DynamoDB table ARN")
	}
	if cfg.AuthorityTableARN != "" && !dynamoTableARNRe.MatchString(cfg.AuthorityTableARN) {
		return PolicyDocument{}, errors.New("authority_table_arn must be a concrete DynamoDB table ARN")
	}
	if cfg.PolicySigningKeyARN != "" {
		if _, err := ValidateKeyARN(cfg.PolicySigningKeyARN); err != nil {
			return PolicyDocument{}, fmt.Errorf("policy_signing_key_arn: %w", err)
		}
	}

	stmts := []PolicyStatement{
		{
			Sid:      "AllowAVPAuthorizationChecks",
			Effect:   "Allow",
			Action:   []string{"verifiedpermissions:IsAuthorized", "verifiedpermissions:IsAuthorizedWithToken"},
			Resource: cfg.AVPPolicyStoreARN,
		},
		{
			Sid:      "AllowPolicyStoreTableAccess",
			Effect:   "Allow",
			Action:   []string{"dynamodb:GetItem", "dynamodb:PutItem", "dynamodb:UpdateItem", "dynamodb:DeleteItem", "dynamodb:Query"},
			Resource: cfg.PolicyTableARN,
		},
	}
	if cfg.AuthorityTableARN != "" {
		stmts = append(stmts,
			PolicyStatement{
				Sid:      "AllowAuthorityChallengeRead",
				Effect:   "Allow",
				Action:   "dynamodb:GetItem",
				Resource: cfg.AuthorityTableARN,
			},
			PolicyStatement{
				Sid:      "AllowAuthorityChallengeApproval",
				Effect:   "Allow",
				Action:   "dynamodb:UpdateItem",
				Resource: cfg.AuthorityTableARN,
				Condition: map[string]map[string]any{
					"ForAllValues:StringEquals": {
						"dynamodb:Attributes": []string{"pk", "grantDigest", "challenge", "approved", "approvedUntilMs"},
					},
					"Null": {
						"dynamodb:Attributes": "false",
					},
				},
			},
		)
	}
	if cfg.PolicySigningKeyARN != "" {
		stmts = append(stmts, PolicyStatement{
			Sid:      "AllowAsymmetricPermitSigningOnly",
			Effect:   "Allow",
			Action:   []string{"kms:Sign", "kms:GetPublicKey"},
			Resource: cfg.PolicySigningKeyARN,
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

// RouterSchedulerRolePolicyConfig configures the least-privilege IAM policy
// for RouterSchedulerRole (untrusted request router and placement scheduler).
type RouterSchedulerRolePolicyConfig struct {
	PlacementTableARN string
	PolicyTableARN    string // optional: explicitly denied if supplied
	AuthorityTableARN string // optional: explicitly denied if supplied
}

// RouterSchedulerRolePolicy builds the least-privilege IAM policy for
// RouterSchedulerRole. It is denied kms:Decrypt, secretsmanager:GetSecretValue,
// kms:PutKeyPolicy, and any dynamodb:UpdateItem on policy or authority
// approval attributes.
func RouterSchedulerRolePolicy(cfg RouterSchedulerRolePolicyConfig) (PolicyDocument, error) {
	if !dynamoTableARNRe.MatchString(cfg.PlacementTableARN) {
		return PolicyDocument{}, errors.New("placement_table_arn must be a concrete DynamoDB table ARN")
	}
	if cfg.PolicyTableARN != "" && !dynamoTableARNRe.MatchString(cfg.PolicyTableARN) {
		return PolicyDocument{}, errors.New("policy_table_arn must be a concrete DynamoDB table ARN")
	}
	if cfg.AuthorityTableARN != "" && !dynamoTableARNRe.MatchString(cfg.AuthorityTableARN) {
		return PolicyDocument{}, errors.New("authority_table_arn must be a concrete DynamoDB table ARN")
	}
	if cfg.PolicyTableARN == cfg.PlacementTableARN || cfg.AuthorityTableARN == cfg.PlacementTableARN {
		return PolicyDocument{}, errors.New("placement_table_arn must be distinct from policy and authority tables")
	}

	stmts := []PolicyStatement{
		{
			Sid:      "AllowPlacementStateAccess",
			Effect:   "Allow",
			Action:   []string{"dynamodb:GetItem", "dynamodb:PutItem", "dynamodb:UpdateItem", "dynamodb:Query"},
			Resource: cfg.PlacementTableARN,
		},
		{
			Sid:      "AllowReadOnlyHostCapacityDiscovery",
			Effect:   "Allow",
			Action:   "ec2:DescribeInstances",
			Resource: "*",
		},
		{
			Sid:      "DenySecretsAndKMSAccess",
			Effect:   "Deny",
			Action:   []string{"kms:Decrypt", "kms:PutKeyPolicy", "secretsmanager:GetSecretValue"},
			Resource: "*",
		},
		{
			Sid:      "DenyApprovalAttributeMutations",
			Effect:   "Deny",
			Action:   []string{"dynamodb:PutItem", "dynamodb:UpdateItem"},
			Resource: "*",
			Condition: map[string]map[string]any{
				"ForAnyValue:StringEquals": {
					"dynamodb:Attributes": []string{"approved", "approvedUntilMs"},
				},
			},
		},
	}
	deniedTables := make([]string, 0, 2)
	if cfg.PolicyTableARN != "" {
		deniedTables = append(deniedTables, cfg.PolicyTableARN)
	}
	if cfg.AuthorityTableARN != "" {
		deniedTables = append(deniedTables, cfg.AuthorityTableARN)
	}
	if len(deniedTables) > 0 {
		stmts = append(stmts, PolicyStatement{
			Sid:      "DenyPolicyAndAuthorityTableWrites",
			Effect:   "Deny",
			Action:   []string{"dynamodb:PutItem", "dynamodb:UpdateItem", "dynamodb:DeleteItem"},
			Resource: deniedTables,
		})
	}
	return PolicyDocument{Version: iamPolicyVersion, Statement: stmts}, nil
}

// KeyIssuerRolePolicyConfig configures the least-privilege IAM policy for
// KeyIssuerRole, reusing and extending PooledIssuerRolePolicy.
type KeyIssuerRolePolicyConfig struct {
	KeyARN             string
	Run                string
	Vault              string
	PCR0               string
	Revision           string
	ExtraMeasurements  map[string]string
	EnrollmentTableARN string // optional read-only lookup
	DeploymentTableARN string // optional read-only lookup
}

// KeyIssuerRolePolicy builds the least-privilege IAM policy for KeyIssuerRole
// by reusing PooledIssuerRolePolicy and appending explicit defense-in-depth
// denials for kms:PutKeyPolicy, secretsmanager:GetSecretValue, and unattested
// or mismatched PCR0/PCR16 kms:Decrypt calls.
func KeyIssuerRolePolicy(cfg KeyIssuerRolePolicyConfig) (PolicyDocument, error) {
	base, err := PooledIssuerRolePolicy(cfg.KeyARN, cfg.Run, cfg.Vault, cfg.PCR0, cfg.Revision, cfg.ExtraMeasurements)
	if err != nil {
		return PolicyDocument{}, err
	}
	measurements, err := PooledMeasurements(cfg.Run, cfg.Vault, cfg.PCR0, cfg.ExtraMeasurements)
	if err != nil {
		return PolicyDocument{}, err
	}
	attestConds, err := MeasurementConditions(measurements)
	if err != nil {
		return PolicyDocument{}, err
	}

	readOnlyTables := make([]string, 0, 2)
	if cfg.EnrollmentTableARN != "" {
		if !dynamoTableARNRe.MatchString(cfg.EnrollmentTableARN) {
			return PolicyDocument{}, errors.New("enrollment_table_arn must be a concrete DynamoDB table ARN")
		}
		readOnlyTables = append(readOnlyTables, cfg.EnrollmentTableARN)
	}
	if cfg.DeploymentTableARN != "" {
		if !dynamoTableARNRe.MatchString(cfg.DeploymentTableARN) {
			return PolicyDocument{}, errors.New("deployment_table_arn must be a concrete DynamoDB table ARN")
		}
		readOnlyTables = append(readOnlyTables, cfg.DeploymentTableARN)
	}

	stmts := slices.Clone(base.Statement)
	if len(readOnlyTables) > 0 {
		stmts = append(stmts, PolicyStatement{
			Sid:      "AllowReadOnlyEnrollmentAndDeploymentLookup",
			Effect:   "Allow",
			Action:   "dynamodb:GetItem",
			Resource: readOnlyTables,
		})
	}
	stmts = append(stmts, PolicyStatement{
		Sid:      "DenyKMSAdminAndSecretsAccess",
		Effect:   "Deny",
		Action:   []string{"kms:PutKeyPolicy", "secretsmanager:GetSecretValue"},
		Resource: "*",
	})
	for _, condKey := range sortedMapKeys(attestConds) {
		tag := sidSuffix(condKey)
		stmts = append(stmts,
			PolicyStatement{
				Sid:      "DenyAbsentAttestation" + tag,
				Effect:   "Deny",
				Action:   "kms:Decrypt",
				Resource: "*",
				Condition: map[string]map[string]any{
					"Null": {condKey: "true"},
				},
			},
			PolicyStatement{
				Sid:      "DenyMismatchedAttestation" + tag,
				Effect:   "Deny",
				Action:   "kms:Decrypt",
				Resource: "*",
				Condition: map[string]map[string]any{
					"StringNotEqualsIgnoreCase": {condKey: attestConds[condKey]},
				},
			},
		)
	}
	return PolicyDocument{Version: iamPolicyVersion, Statement: stmts}, nil
}
