package attestation

import (
	"errors"
	"fmt"
	"slices"
)

type PooledKeyPolicyConfig struct {
	AccountID         string
	RoleARN           string
	Run               string
	Vault             string
	PCR0              string
	ExtraMeasurements map[string]string
	Partition         string
}

// PooledKMSKeyPolicy builds a stable per-vault KMS key policy requiring issuer-only decrypt,
// non-empty revision context, and PCR0 + canonical PCR16 attestation.
func PooledKMSKeyPolicy(cfg PooledKeyPolicyConfig) (PolicyDocument, error) {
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
	if err := ValidateRunID(cfg.Run); err != nil {
		return PolicyDocument{}, err
	}
	if err := ValidateBindingID(cfg.Vault, "vault"); err != nil {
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

	rootPrincipal := fmt.Sprintf("arn:%s:iam::%s:root", partition, cfg.AccountID)
	fixedCtx := map[string]any{
		"kms:EncryptionContext:run":   cfg.Run,
		"kms:EncryptionContext:vault": cfg.Vault,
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
			Sid:       "AllowPublisherAndIssuerEncrypt",
			Effect:    "Allow",
			Principal: map[string]any{"AWS": []string{rootPrincipal, cfg.RoleARN}},
			Action:    "kms:Encrypt",
			Resource:  "*",
			Condition: map[string]map[string]any{
				"StringEquals":              copyAnyMap(fixedCtx),
				"Null":                      {"kms:EncryptionContext:revision": "false"},
				"StringLike":                {"kms:EncryptionContext:revision": "?*"},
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
				"StringEquals":              copyAnyMap(fixedCtx),
				"Null":                      {"kms:EncryptionContext:revision": "false"},
				"StringLike":                {"kms:EncryptionContext:revision": "?*"},
				"ForAllValues:StringEquals": {"kms:EncryptionContextKeys": cloneContextKeys()},
				"StringEqualsIgnoreCase":    stringMapToAny(attestConds),
			},
		},
	}
	stmts = append(stmts, commonKeyPolicyDenyStatements(cfg.RoleARN, attestConds)...)
	stmts = append(stmts,
		PolicyStatement{
			Sid:       "DenyAbsentContextRevision",
			Effect:    "Deny",
			Principal: "*",
			Action:    []string{"kms:Decrypt", "kms:Encrypt"},
			Resource:  "*",
			Condition: map[string]map[string]any{
				"Null": {"kms:EncryptionContext:revision": "true"},
			},
		},
		PolicyStatement{
			Sid:       "DenyEmptyContextRevision",
			Effect:    "Deny",
			Principal: "*",
			Action:    []string{"kms:Decrypt", "kms:Encrypt"},
			Resource:  "*",
			Condition: map[string]map[string]any{
				"StringEquals": {"kms:EncryptionContext:revision": ""},
			},
		},
	)
	for _, pair := range [][3]string{
		{"run", "Run", cfg.Run},
		{"vault", "Vault", cfg.Vault},
	} {
		stmts = append(stmts,
			PolicyStatement{
				Sid:       "DenyAbsentContext" + pair[1],
				Effect:    "Deny",
				Principal: "*",
				Action:    []string{"kms:Decrypt", "kms:Encrypt"},
				Resource:  "*",
				Condition: map[string]map[string]any{
					"Null": {"kms:EncryptionContext:" + pair[0]: "true"},
				},
			},
			PolicyStatement{
				Sid:       "DenyMismatchedContext" + pair[1],
				Effect:    "Deny",
				Principal: "*",
				Action:    []string{"kms:Decrypt", "kms:Encrypt"},
				Resource:  "*",
				Condition: map[string]map[string]any{
					"StringNotEquals": {"kms:EncryptionContext:" + pair[0]: pair[2]},
				},
			},
		)
	}
	return PolicyDocument{Version: iamPolicyVersion, Statement: stmts}, nil
}

// PooledIssuerRolePolicy builds the least-privilege IAM policy for a pooled vault key.
// Pass revision == "" for the vault-level role identity policy, or an exact revision
// for a per-revision STS inline session policy (<= 2048 compact bytes).
func PooledIssuerRolePolicy(
	keyARN, run, vault, pcr0, revision string,
	extra map[string]string,
) (PolicyDocument, error) {
	if _, err := ValidateKeyARN(keyARN); err != nil {
		return PolicyDocument{}, err
	}
	if err := ValidateRunID(run); err != nil {
		return PolicyDocument{}, err
	}
	if err := ValidateBindingID(vault, "vault"); err != nil {
		return PolicyDocument{}, err
	}
	measurements, err := PooledMeasurements(run, vault, pcr0, extra)
	if err != nil {
		return PolicyDocument{}, err
	}
	attestConds, err := MeasurementConditions(measurements)
	if err != nil {
		return PolicyDocument{}, err
	}

	baseEquals := map[string]any{
		"aws:ResourceTag/RunId":       run,
		"aws:ResourceTag/VaultId":     vault,
		"kms:EncryptionContext:run":   run,
		"kms:EncryptionContext:vault": vault,
	}
	encryptCond := map[string]map[string]any{
		"StringEquals":              copyAnyMap(baseEquals),
		"ForAllValues:StringEquals": {"kms:EncryptionContextKeys": cloneContextKeys()},
	}
	if revision != "" {
		if err := ValidateBindingID(revision, "revision"); err != nil {
			return PolicyDocument{}, err
		}
		encryptCond["StringEquals"]["kms:EncryptionContext:revision"] = revision
	} else {
		encryptCond["Null"] = map[string]any{"kms:EncryptionContext:revision": "false"}
		encryptCond["StringLike"] = map[string]any{"kms:EncryptionContext:revision": "?*"}
	}

	decryptCond := make(map[string]map[string]any, len(encryptCond)+1)
	for op, kv := range encryptCond {
		decryptCond[op] = copyAnyMap(kv)
	}
	decryptCond["StringEqualsIgnoreCase"] = stringMapToAny(attestConds)

	return PolicyDocument{
		Version: iamPolicyVersion,
		Statement: []PolicyStatement{
			{
				Sid:       "AllowIssuerScopedEncrypt",
				Effect:    "Allow",
				Action:    "kms:Encrypt",
				Resource:  keyARN,
				Condition: encryptCond,
			},
			{
				Sid:       "AllowIssuerAttestedDecrypt",
				Effect:    "Allow",
				Action:    "kms:Decrypt",
				Resource:  keyARN,
				Condition: decryptCond,
			},
		},
	}, nil
}
