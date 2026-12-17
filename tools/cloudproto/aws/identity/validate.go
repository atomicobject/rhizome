package identity

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

var (
	runIDRe         = regexp.MustCompile(`^rzm-[0-9a-f]{12}$`)
	accountIDRe     = regexp.MustCompile(`^[0-9]{12}$`)
	bucketNameRe    = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	vaultIDRe       = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)
	principalPartRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	cognitoIssuerRe = regexp.MustCompile(`^https://cognito-idp\.[a-z0-9-]+\.amazonaws\.com/([A-Za-z0-9_-]+)$`)
)

func ValidateRunID(run string) error {
	if !runIDRe.MatchString(run) {
		return invalidArg("run must match rzm-<12 lowercase hex>")
	}
	return nil
}

func ValidateAccountID(account string) error {
	if !accountIDRe.MatchString(account) {
		return invalidArg("account must be a 12-digit AWS account ID")
	}
	return nil
}

func ValidateBucket(bucket, run string) error {
	if !bucketNameRe.MatchString(bucket) || strings.Contains(bucket, "..") {
		return invalidArg("bucket must be a valid S3 bucket name")
	}
	if bucket != run && !strings.HasPrefix(bucket, run+"-") && !strings.HasPrefix(bucket, run+".") {
		return invalidArg("bucket must be prefixed with the run identifier")
	}
	return nil
}

func ValidateVaults(vaults []string) ([]string, error) {
	if len(vaults) < 2 {
		return nil, invalidArg("at least two distinct vaults are required")
	}
	seen := make(map[string]struct{}, len(vaults))
	out := make([]string, len(vaults))
	for idx, vault := range vaults {
		if !vaultIDRe.MatchString(vault) {
			return nil, invalidArg("each vault identifier must match [A-Za-z0-9._:-]{1,128}")
		}
		if _, dup := seen[vault]; dup {
			return nil, invalidArg("vault identifiers must be distinct")
		}
		seen[vault] = struct{}{}
		out[idx] = vault
	}
	return out, nil
}

func SubjectVaultGrants(vaults []string) map[string][]string {
	return map[string][]string{
		"u1": slices.Clone(vaults),
		"u2": {vaults[0]},
		"u3": {vaults[1]},
	}
}

func ValidatePrincipalID(principalID string) (string, string, error) {
	poolID, sub, ok := strings.Cut(principalID, "|")
	if !ok || strings.ContainsRune(sub, '|') {
		return "", "", invalidArg("principal must have format <userPoolId>|<sub>")
	}
	if !principalPartRe.MatchString(poolID) || !principalPartRe.MatchString(sub) {
		return "", "", invalidArg("principal contains invalid characters")
	}
	return poolID, sub, nil
}

func ValidateOperation(operation string) bool {
	return operation == "search" || operation == "read"
}

func ValidateArchitecture(architecture string) (string, error) {
	switch architecture {
	case "arm64":
		return "arm64", nil
	case "x86_64":
		return "amd64", nil
	default:
		return "", invalidArg("architecture must be one of [arm64 x86_64]")
	}
}

func BuildPermitStatement(principalID, vault string) (string, error) {
	if _, _, err := ValidatePrincipalID(principalID); err != nil {
		return "", err
	}
	if !vaultIDRe.MatchString(vault) {
		return "", invalidArg("invalid vault identifier")
	}
	return fmt.Sprintf(
		"permit(\n  principal == %s::%q,\n  action in [%s::\"search\", %s::\"read\"],\n  resource == %s::%q\n);",
		EntityTypeUser,
		principalID,
		ActionType,
		ActionType,
		EntityTypeVault,
		vault,
	), nil
}

func BuildForbidStatement(principalID string) (string, error) {
	if _, _, err := ValidatePrincipalID(principalID); err != nil {
		return "", err
	}
	return fmt.Sprintf(
		"forbid(\n  principal == %s::%q,\n  action,\n  resource\n);",
		EntityTypeUser,
		principalID,
	), nil
}

func PackageBootstrapZip(binaryBytes []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	hdr := &zip.FileHeader{
		Name:     "bootstrap",
		Method:   zip.Deflate,
		Modified: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC),
	}
	hdr.SetMode(0o755)
	w, err := zw.CreateHeader(hdr)
	if err != nil {
		return nil, err
	}
	if _, err := w.Write(binaryBytes); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func BuildAuthorizerZip(ctx context.Context, awsDir string, alwaysAllow bool, architecture string) ([]byte, error) {
	goArch, err := ValidateArchitecture(architecture)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(awsDir) == "" {
		return nil, invalidArg("awsDir must be non-empty")
	}
	tags := "lambda.norpc"
	if alwaysAllow {
		tags = "lambda.norpc cloudproto_always_allow"
	}
	tmpDir, err := os.MkdirTemp("", "rzm-auth-build-")
	if err != nil {
		return nil, fmt.Errorf("create temp build dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	outPath := filepath.Join(tmpDir, "bootstrap")
	cmd := exec.CommandContext(
		ctx,
		"go",
		"build",
		"-trimpath",
		"-tags",
		tags,
		"-ldflags=-s -w",
		"-o",
		outPath,
		".",
	)
	cmd.Dir = filepath.Join(awsDir, "authorizer")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+goArch)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf(
			"failed to build Go authorizer (%s, always_allow=%t): %s",
			architecture,
			alwaysAllow,
			strings.TrimSpace(stderr.String()),
		)
	}
	raw, err := os.ReadFile(outPath)
	if err != nil {
		return nil, fmt.Errorf("read built authorizer binary: %w", err)
	}
	return PackageBootstrapZip(raw)
}
