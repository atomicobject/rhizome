package attestation

import (
	"bytes"
	"crypto/rsa"
	"crypto/sha512"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strconv"
)

var (
	runIDRe        = regexp.MustCompile(`^rzm-[0-9a-f]{12}$`)
	opaqueIDRe     = regexp.MustCompile(`^[A-Za-z0-9._:/-]{1,128}$`)
	pcrKeyRe       = regexp.MustCompile(`^pcr(0|[1-9]|[12][0-9]|3[01])$`)
	pcrHexRe       = regexp.MustCompile(`^[0-9a-f]{96}$`)
	serviceNameRe  = regexp.MustCompile(`^[a-z0-9-]+\.amazonaws\.com$`)
	accountIDRe    = regexp.MustCompile(`^[0-9]{12}$`)
	regionRe       = regexp.MustCompile(`^[a-z0-9-]+$`)
	roleARNRe      = regexp.MustCompile(`^arn:(aws|aws-us-gov|aws-cn):iam::([0-9]{12}):role/((?:[A-Za-z0-9_+=,.@-]+/)*[A-Za-z0-9_+=,.@-]{1,64})$`)
	keyARNRe       = regexp.MustCompile(`^arn:(aws|aws-us-gov|aws-cn):kms:([a-z0-9-]+):([0-9]{12}):key/([0-9a-fA-F-]+)$`)
	principalARNRe = regexp.MustCompile(`^arn:(aws|aws-us-gov|aws-cn):(iam|sts)::([0-9]{12}):(root|(?:role|user|assumed-role)/[A-Za-z0-9_+=,.@/-]{1,512})$`)
)

func ValidateRunID(run string) error {
	if !runIDRe.MatchString(run) {
		return errors.New("run must match rzm-<12 lowercase hex>")
	}
	return nil
}

func ValidateOpaqueID(value, field string) error {
	if !opaqueIDRe.MatchString(value) {
		return fmt.Errorf("%s must be a non-empty opaque identifier", field)
	}
	return nil
}

func ValidateBindingID(value, field string) error {
	if err := ValidateOpaqueID(value, field); err != nil {
		return err
	}
	if value == "." || value == ".." {
		return fmt.Errorf("%s must be a non-empty opaque identifier", field)
	}
	return nil
}

func ValidateAccountID(accountID string) error {
	if !accountIDRe.MatchString(accountID) {
		return errors.New("account_id must be a 12-digit AWS account ID")
	}
	return nil
}

func ValidateRegion(region string) error {
	if !regionRe.MatchString(region) {
		return errors.New("region must be a valid AWS region name")
	}
	return nil
}

func ValidatePartition(partition string) error {
	switch partition {
	case "aws", "aws-us-gov", "aws-cn":
		return nil
	default:
		return errors.New("unsupported AWS partition")
	}
}

func ValidateRoleARN(roleARN string) (ParsedRoleARN, error) {
	m := roleARNRe.FindStringSubmatch(roleARN)
	if m == nil {
		return ParsedRoleARN{}, errors.New("role_arn must be a concrete IAM role ARN")
	}
	return ParsedRoleARN{
		ARN:       roleARN,
		Partition: m[1],
		AccountID: m[2],
		RoleName:  m[3],
	}, nil
}

func ValidateKeyARN(keyARN string) (ParsedKeyARN, error) {
	m := keyARNRe.FindStringSubmatch(keyARN)
	if m == nil {
		return ParsedKeyARN{}, errors.New("key_arn must be a concrete KMS key ARN")
	}
	return ParsedKeyARN{
		ARN:       keyARN,
		Partition: m[1],
		Region:    m[2],
		AccountID: m[3],
		KeyID:     m[4],
	}, nil
}

func ValidatePrincipalARN(principalARN string) error {
	if !principalARNRe.MatchString(principalARN) {
		return errors.New("principal_arn must be a concrete IAM or STS principal ARN")
	}
	return nil
}

func ValidatePCR0(pcr0 string) error {
	if !pcrHexRe.MatchString(pcr0) {
		return errors.New("pcr0 must be 96 lowercase hex characters")
	}
	if pcr0 == ZeroPCRHex {
		return errors.New("pcr0 must not be all-zero debug measurement")
	}
	return nil
}

func ValidateMeasurements(measurements map[string]string) (map[string]string, error) {
	if len(measurements) == 0 {
		return nil, errors.New("measurements must be a non-empty mapping")
	}
	normalized := make(map[string]string, len(measurements))
	for key, value := range measurements {
		if key == "pcr8_service_name" {
			if !serviceNameRe.MatchString(value) {
				return nil, errors.New("pcr8_service_name must be a lowercase AWS service name")
			}
			normalized[key] = value
			continue
		}
		if !pcrKeyRe.MatchString(key) {
			return nil, fmt.Errorf("unsupported measurement key: %s", key)
		}
		if !pcrHexRe.MatchString(value) {
			return nil, fmt.Errorf("%s must be 96 lowercase hex characters", key)
		}
		if value == ZeroPCRHex {
			return nil, fmt.Errorf("%s must not be all-zero debug measurement", key)
		}
		normalized[key] = value
	}
	if _, hasPCR0 := normalized["pcr0"]; !hasPCR0 {
		if _, hasPCR17 := normalized["pcr17"]; !hasPCR17 {
			return nil, errors.New("measurements must include pcr0 or pcr17")
		}
	}
	return normalized, nil
}

func ValidateRSASPKIDER(publicKey []byte) (*rsa.PublicKey, error) {
	if len(publicKey) == 0 || len(publicKey) > MaxPublicKeyBytes {
		return nil, newAttestationError("public_key must be DER-encoded RSA SPKI bytes")
	}
	loaded, err := x509.ParsePKIXPublicKey(publicKey)
	if err != nil {
		return nil, &AttestationError{Msg: fmt.Sprintf("invalid DER public_key: %v", err), Err: err}
	}
	rsaPub, ok := loaded.(*rsa.PublicKey)
	if !ok {
		return nil, newAttestationError("public_key must be an RSA public key")
	}
	if rsaPub.N == nil || rsaPub.N.BitLen() < 2048 {
		return nil, newAttestationError("RSA public_key must be at least 2048 bits")
	}
	canonical, err := x509.MarshalPKIXPublicKey(rsaPub)
	if err != nil || !bytes.Equal(canonical, publicKey) {
		return nil, newAttestationError("public_key must be canonical DER SubjectPublicKeyInfo")
	}
	return rsaPub, nil
}

func EncryptionContext(run, vault, revision string) (map[string]string, error) {
	if err := ValidateRunID(run); err != nil {
		return nil, err
	}
	if err := ValidateOpaqueID(vault, "vault"); err != nil {
		return nil, err
	}
	if err := ValidateOpaqueID(revision, "revision"); err != nil {
		return nil, err
	}
	return map[string]string{
		"revision": revision,
		"run":      run,
		"vault":    vault,
	}, nil
}

func MeasurementConditions(measurements map[string]string) (map[string]string, error) {
	normalized, err := ValidateMeasurements(measurements)
	if err != nil {
		return nil, err
	}
	conds := make(map[string]string, len(normalized))
	for key, value := range normalized {
		if key == "pcr8_service_name" {
			conds["kms:RecipientAttestation:PCR8:ServiceName"] = value
			continue
		}
		pcrNum, _ := strconv.Atoi(key[3:])
		conds[fmt.Sprintf("kms:RecipientAttestation:PCR%d", pcrNum)] = value
	}
	return conds, nil
}

// VaultBindingBytes returns the canonical domain-separated PCR16 payload: LP(domain) || LP(run) || LP(vault).
func VaultBindingBytes(run, vault string) ([]byte, error) {
	if err := ValidateBindingID(run, "run"); err != nil {
		return nil, err
	}
	if err := ValidateBindingID(vault, "vault"); err != nil {
		return nil, err
	}
	out := make([]byte, 0, 12+len(VaultBindingDomain)+len(run)+len(vault))
	out = appendLPString(out, VaultBindingDomain)
	out = appendLPString(out, run)
	out = appendLPString(out, vault)
	return out, nil
}

// ExpectedPCR16Bytes computes SHA-384(0x00*48 || VaultBindingBytes(run, vault)) matching NSM ExtendPCR(16).
func ExpectedPCR16Bytes(run, vault string) ([PCRSHA384Bytes]byte, error) {
	binding, err := VaultBindingBytes(run, vault)
	if err != nil {
		return [PCRSHA384Bytes]byte{}, err
	}
	h := sha512.New384()
	h.Write(ZeroPCRBytes[:])
	h.Write(binding)
	var out [PCRSHA384Bytes]byte
	h.Sum(out[:0])
	return out, nil
}

// ExpectedPCR16 returns the locked PCR16 digest as 96 lowercase hex characters.
func ExpectedPCR16(run, vault string) (string, error) {
	digest, err := ExpectedPCR16Bytes(run, vault)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(digest[:]), nil
}

// PooledMeasurements builds normalized measurements requiring exact PCR0 and canonical PCR16 for (run, vault).
func PooledMeasurements(run, vault, pcr0 string, extra map[string]string) (map[string]string, error) {
	if err := ValidatePCR0(pcr0); err != nil {
		return nil, err
	}
	pcr16, err := ExpectedPCR16(run, vault)
	if err != nil {
		return nil, err
	}
	merged := map[string]string{
		"pcr0":  pcr0,
		"pcr16": pcr16,
	}
	for k, v := range extra {
		if k == "pcr0" && v != pcr0 {
			return nil, errors.New("extra_measurements cannot override pcr0")
		}
		if k == "pcr16" && v != pcr16 {
			return nil, errors.New("extra_measurements cannot override canonical pcr16")
		}
		merged[k] = v
	}
	return ValidateMeasurements(merged)
}

func appendLPString(dst []byte, s string) []byte {
	dst = binary.BigEndian.AppendUint32(dst, uint32(len(s)))
	return append(dst, s...)
}
