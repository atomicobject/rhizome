package attestation

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

const iamPolicyVersion = "2012-10-17"

var (
	adminKMSActions = []string{
		"kms:DescribeKey",
		"kms:GetKeyPolicy",
		"kms:ListKeyPolicies",
		"kms:PutKeyPolicy",
		"kms:GetKeyRotationStatus",
		"kms:ListResourceTags",
		"kms:TagResource",
		"kms:UntagResource",
		"kms:DisableKey",
		"kms:EnableKey",
		"kms:ScheduleKeyDeletion",
		"kms:CancelKeyDeletion",
	}
	forbiddenExportActions = []string{
		"kms:GenerateDataKey",
		"kms:GenerateDataKeyWithoutPlaintext",
		"kms:GenerateDataKeyPair",
		"kms:GenerateDataKeyPairWithoutPlaintext",
		"kms:DeriveSharedSecret",
		"kms:ReEncryptFrom",
		"kms:ReEncryptTo",
		"kms:CreateGrant",
	}
	contextKeys = []string{"revision", "run", "vault"}
	nonAlnumRe  = regexp.MustCompile(`[^A-Za-z0-9]`)
)

type PolicyDocument struct {
	Version   string            `json:"Version"`
	Statement []PolicyStatement `json:"Statement"`
}

func (p PolicyDocument) CompactJSON() (string, error) {
	raw, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

type PolicyStatement struct {
	Sid       string                    `json:"Sid,omitempty"`
	Effect    string                    `json:"Effect"`
	Principal any                       `json:"Principal,omitempty"`
	Action    any                       `json:"Action"`
	Resource  any                       `json:"Resource,omitempty"`
	Condition map[string]map[string]any `json:"Condition,omitempty"`
}

type KeyPolicyConfig struct {
	AccountID    string
	RoleARN      string
	Run          string
	Vault        string
	Revision     string
	Measurements map[string]string
	Partition    string
}

func sidSuffix(condKey string) string {
	trimmed := strings.TrimPrefix(condKey, "kms:RecipientAttestation:")
	return nonAlnumRe.ReplaceAllString(trimmed, "")
}

func sortedMapKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

func stringMapToAny(m map[string]string) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func cloneContextKeys() []string {
	return slices.Clone(contextKeys)
}

func copyAnyMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func resolvePolicyPartition(partition string) (string, error) {
	if partition == "" {
		return "aws", nil
	}
	if err := ValidatePartition(partition); err != nil {
		return "", err
	}
	return partition, nil
}

func commonKeyPolicyDenyStatements(roleARN string, attestConds map[string]string) []PolicyStatement {
	stmts := []PolicyStatement{
		{
			Sid:       "DenyNonIssuerDecrypt",
			Effect:    "Deny",
			Principal: "*",
			Action:    "kms:Decrypt",
			Resource:  "*",
			Condition: map[string]map[string]any{
				"ArnNotEquals": {"aws:PrincipalArn": roleARN},
			},
		},
		{
			Sid:       "DenyUnsupportedCryptographicExports",
			Effect:    "Deny",
			Principal: "*",
			Action:    slices.Clone(forbiddenExportActions),
			Resource:  "*",
		},
		{
			Sid:       "DenyUnexpectedEncryptionContextKeys",
			Effect:    "Deny",
			Principal: "*",
			Action:    []string{"kms:Decrypt", "kms:Encrypt"},
			Resource:  "*",
			Condition: map[string]map[string]any{
				"ForAnyValue:StringNotEquals": {"kms:EncryptionContextKeys": cloneContextKeys()},
			},
		},
	}
	// Separate Deny statements per condition key give OR semantics across absent and mismatched checks.
	for _, condKey := range sortedMapKeys(attestConds) {
		tag := sidSuffix(condKey)
		stmts = append(stmts,
			PolicyStatement{
				Sid:       "DenyAbsentAttestation" + tag,
				Effect:    "Deny",
				Principal: "*",
				Action:    "kms:Decrypt",
				Resource:  "*",
				Condition: map[string]map[string]any{
					"Null": {condKey: "true"},
				},
			},
			PolicyStatement{
				Sid:       "DenyMismatchedAttestation" + tag,
				Effect:    "Deny",
				Principal: "*",
				Action:    "kms:Decrypt",
				Resource:  "*",
				Condition: map[string]map[string]any{
					"StringNotEqualsIgnoreCase": {condKey: attestConds[condKey]},
				},
			},
		)
	}
	return stmts
}

// KMSKeyPolicy builds the legacy per-revision KMS key policy requiring issuer-only attested decrypt.
func KMSKeyPolicy(cfg KeyPolicyConfig) (PolicyDocument, error) {
	partition, err := resolvePolicyPartition(cfg.Partition)
	if err != nil {
		return PolicyDocument{}, err
	}
	if err := ValidateAccountID(cfg.AccountID); err != nil {
		return PolicyDocument{}, err
	}
	parsedRole, err := ValidateRoleARN(cfg.RoleARN)
	if err != nil {
		return PolicyDocument{}, err
	}
	if parsedRole.AccountID != cfg.AccountID {
		return PolicyDocument{}, errors.New("role_arn account does not match account_id")
	}
	if parsedRole.Partition != partition {
		return PolicyDocument{}, errors.New("role_arn partition does not match partition")
	}
	ctx, err := EncryptionContext(cfg.Run, cfg.Vault, cfg.Revision)
	if err != nil {
		return PolicyDocument{}, err
	}
	attestConds, err := MeasurementConditions(cfg.Measurements)
	if err != nil {
		return PolicyDocument{}, err
	}

	rootPrincipal := fmt.Sprintf("arn:%s:iam::%s:root", partition, cfg.AccountID)
	ctxEquals := map[string]any{
		"kms:EncryptionContext:revision": ctx["revision"],
		"kms:EncryptionContext:run":      ctx["run"],
		"kms:EncryptionContext:vault":    ctx["vault"],
	}

	stmts := []PolicyStatement{
		{
			Sid:       "AllowKeyAdministration",
			Effect:    "Allow",
			Principal: map[string]any{"AWS": rootPrincipal},
			Action:    slices.Clone(adminKMSActions),
			Resource:  "*",
		},
		{
			Sid:       "AllowSetupAndIssuerEncrypt",
			Effect:    "Allow",
			Principal: map[string]any{"AWS": []string{rootPrincipal, cfg.RoleARN}},
			Action:    "kms:Encrypt",
			Resource:  "*",
			Condition: map[string]map[string]any{
				"StringEquals":              copyAnyMap(ctxEquals),
				"ForAllValues:StringEquals": {"kms:EncryptionContextKeys": cloneContextKeys()},
			},
		},
		{
			Sid:       "AllowIssuerAttestedDecrypt",
			Effect:    "Allow",
			Principal: map[string]any{"AWS": cfg.RoleARN},
			Action:    "kms:Decrypt",
			Resource:  "*",
			Condition: map[string]map[string]any{
				"StringEquals":              copyAnyMap(ctxEquals),
				"ForAllValues:StringEquals": {"kms:EncryptionContextKeys": cloneContextKeys()},
				"StringEqualsIgnoreCase":    stringMapToAny(attestConds),
			},
		},
	}
	stmts = append(stmts, commonKeyPolicyDenyStatements(cfg.RoleARN, attestConds)...)

	for _, pair := range [][2]string{
		{"revision", "Revision"},
		{"run", "Run"},
		{"vault", "Vault"},
	} {
		stmts = append(stmts, PolicyStatement{
			Sid:       "DenyMismatchedContext" + pair[1],
			Effect:    "Deny",
			Principal: "*",
			Action:    []string{"kms:Decrypt", "kms:Encrypt"},
			Resource:  "*",
			Condition: map[string]map[string]any{
				"StringNotEquals": {"kms:EncryptionContext:" + pair[0]: ctx[pair[0]]},
			},
		})
	}
	return PolicyDocument{Version: iamPolicyVersion, Statement: stmts}, nil
}

// IssuerRolePolicy builds the least-privilege IAM identity policy for a legacy per-revision key.
func IssuerRolePolicy(keyARN, run, vault, revision string, measurements map[string]string) (PolicyDocument, error) {
	if _, err := ValidateKeyARN(keyARN); err != nil {
		return PolicyDocument{}, err
	}
	ctx, err := EncryptionContext(run, vault, revision)
	if err != nil {
		return PolicyDocument{}, err
	}
	attestConds, err := MeasurementConditions(measurements)
	if err != nil {
		return PolicyDocument{}, err
	}
	ctxEquals := map[string]any{
		"aws:ResourceTag/RunId":          run,
		"kms:EncryptionContext:revision": ctx["revision"],
		"kms:EncryptionContext:run":      ctx["run"],
		"kms:EncryptionContext:vault":    ctx["vault"],
	}
	return PolicyDocument{
		Version: iamPolicyVersion,
		Statement: []PolicyStatement{
			{
				Sid:      "AllowIssuerScopedEncrypt",
				Effect:   "Allow",
				Action:   "kms:Encrypt",
				Resource: keyARN,
				Condition: map[string]map[string]any{
					"StringEquals":              copyAnyMap(ctxEquals),
					"ForAllValues:StringEquals": {"kms:EncryptionContextKeys": cloneContextKeys()},
				},
			},
			{
				Sid:      "AllowIssuerAttestedDecrypt",
				Effect:   "Allow",
				Action:   "kms:Decrypt",
				Resource: keyARN,
				Condition: map[string]map[string]any{
					"StringEquals":              copyAnyMap(ctxEquals),
					"ForAllValues:StringEquals": {"kms:EncryptionContextKeys": cloneContextKeys()},
					"StringEqualsIgnoreCase":    stringMapToAny(attestConds),
				},
			},
		},
	}, nil
}

// IssuerPermissionsBoundary builds a run-scoped IAM permissions boundary for the dedicated issuer role.
func IssuerPermissionsBoundary(accountID, region, run, partition string) (PolicyDocument, error) {
	partition, err := resolvePolicyPartition(partition)
	if err != nil {
		return PolicyDocument{}, err
	}
	if err := ValidateAccountID(accountID); err != nil {
		return PolicyDocument{}, err
	}
	if err := ValidateRegion(region); err != nil {
		return PolicyDocument{}, err
	}
	if err := ValidateRunID(run); err != nil {
		return PolicyDocument{}, err
	}
	return PolicyDocument{
		Version: iamPolicyVersion,
		Statement: []PolicyStatement{
			{
				Sid:      "RestrictIssuerToRunKMSKeys",
				Effect:   "Allow",
				Action:   []string{"kms:Encrypt", "kms:Decrypt"},
				Resource: fmt.Sprintf("arn:%s:kms:%s:%s:key/*", partition, region, accountID),
				Condition: map[string]map[string]any{
					"StringEquals": {
						"aws:ResourceTag/RunId":     run,
						"kms:EncryptionContext:run": run,
					},
				},
			},
		},
	}, nil
}

// IssuerTrustPolicy builds an IAM role trust policy allowing only principalARN to assume the issuer role.
func IssuerTrustPolicy(principalARN, externalID string) (PolicyDocument, error) {
	if err := ValidatePrincipalARN(principalARN); err != nil {
		return PolicyDocument{}, err
	}
	stmt := PolicyStatement{
		Sid:       "AllowDesignatedIssuerAssumption",
		Effect:    "Allow",
		Principal: map[string]any{"AWS": principalARN},
		Action:    "sts:AssumeRole",
	}
	if externalID != "" {
		if err := ValidateOpaqueID(externalID, "external_id"); err != nil {
			return PolicyDocument{}, err
		}
		stmt.Condition = map[string]map[string]any{
			"StringEquals": {"sts:ExternalId": externalID},
		}
	}
	return PolicyDocument{Version: iamPolicyVersion, Statement: []PolicyStatement{stmt}}, nil
}
