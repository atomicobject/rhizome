package managed

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/aws/aws-sdk-go-v2/aws"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	ec2types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	ecstypes "github.com/aws/aws-sdk-go-v2/service/ecs/types"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/smithy-go"
)

var (
	runIDRE        = regexp.MustCompile(`^rzm-[0-9a-f]{12}$`)
	accountIDRE    = regexp.MustCompile(`^[0-9]{12}$`)
	bucketRE       = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	vaultIDRE      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	hex64RE        = regexp.MustCompile(`^[0-9a-fA-F]{64}$`)
	hex96RE        = regexp.MustCompile(`^[0-9a-fA-F]{96}$`)
	digestRE       = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	subnetIDRE     = regexp.MustCompile(`^subnet-[0-9a-f]{8,}$`)
	sgIDRE         = regexp.MustCompile(`^sg-[0-9a-f]{8,}$`)
	vpcIDRE        = regexp.MustCompile(`^vpc-[0-9a-f]{8,}$`)
	sha256LineRE   = regexp.MustCompile(`^([0-9a-fA-F]{64})\s+\*?(\./)?(\S+)$`)
	taskDefARNRE   = regexp.MustCompile(`^arn:aws:ecs:([a-z0-9-]+):([0-9]{12}):task-definition/([^:/]+):([0-9]+)$`)
	vaultSlugNonRE = regexp.MustCompile(`[^a-zA-Z0-9-]`)
	elfMagic       = []byte{0x7f, 'E', 'L', 'F'}
)

func ValidateRunID(run string) (string, error) {
	if !runIDRE.MatchString(run) {
		return "", errf(ErrValidation, "run must match rzm-<12 lowercase hex>, got %q", run)
	}
	return run, nil
}

func ValidateAccountID(account string) (string, error) {
	if !accountIDRE.MatchString(account) {
		return "", errf(ErrValidation, "account must be a 12-digit AWS account ID, got %q", account)
	}
	return account, nil
}

func ValidateBucketName(bucket string) (string, error) {
	if !bucketRE.MatchString(bucket) || strings.Contains(bucket, "..") {
		return "", errf(ErrValidation, "invalid S3 bucket name: %q", bucket)
	}
	if addr, err := netip.ParseAddr(bucket); err == nil && addr.Is4() {
		return "", errf(ErrValidation, "S3 bucket name cannot be an IP address: %q", bucket)
	}
	return bucket, nil
}

func ParseNetwork(network map[string]string) (NetworkSpec, error) {
	if network == nil {
		return NetworkSpec{}, errf(ErrValidation, "network must be a mapping")
	}
	required := []string{"HostSubnet", "TaskSubnet", "SecurityGroup", "VpcId"}
	var missing []string
	for _, k := range required {
		if network[k] == "" {
			missing = append(missing, k)
		}
	}
	if len(missing) > 0 {
		return NetworkSpec{}, errf(ErrValidation, "network missing required keys: %s", strings.Join(missing, ", "))
	}
	spec := NetworkSpec{
		VpcID:         network["VpcId"],
		HostSubnet:    network["HostSubnet"],
		TaskSubnet:    network["TaskSubnet"],
		SecurityGroup: network["SecurityGroup"],
	}
	if !subnetIDRE.MatchString(spec.HostSubnet) {
		return NetworkSpec{}, errf(ErrValidation, "invalid HostSubnet id: %q", spec.HostSubnet)
	}
	if !subnetIDRE.MatchString(spec.TaskSubnet) {
		return NetworkSpec{}, errf(ErrValidation, "invalid TaskSubnet id: %q", spec.TaskSubnet)
	}
	if spec.HostSubnet == spec.TaskSubnet {
		return NetworkSpec{}, errf(ErrValidation, "HostSubnet and TaskSubnet must be separate subnets")
	}
	if !sgIDRE.MatchString(spec.SecurityGroup) {
		return NetworkSpec{}, errf(ErrValidation, "invalid SecurityGroup id: %q", spec.SecurityGroup)
	}
	if !vpcIDRE.MatchString(spec.VpcID) {
		return NetworkSpec{}, errf(ErrValidation, "invalid VpcId: %q", spec.VpcID)
	}
	return spec, nil
}

func ValidateVaultID(vault string) (string, error) {
	if !vaultIDRE.MatchString(vault) || strings.Contains(vault, "..") {
		return "", errf(ErrValidation, "invalid vault id: %q", vault)
	}
	return vault, nil
}

func ValidateIssuerHex(issuerHex string) (string, error) {
	if !hex64RE.MatchString(issuerHex) {
		return "", errf(ErrValidation, "issuer_hex must be a 64-character hex Ed25519 public key")
	}
	return strings.ToLower(issuerHex), nil
}

func VaultSlug(vault string) string {
	cleaned := strings.Trim(vaultSlugNonRE.ReplaceAllString(vault, "-"), "-")
	if len(cleaned) > 20 {
		cleaned = cleaned[:20]
	}
	if cleaned == "" {
		cleaned = "vault"
	}
	sum := sha256.Sum256([]byte(vault))
	return cleaned + "-" + hex.EncodeToString(sum[:])[:8]
}

func HasRunPrefix(name, run string) bool {
	return name != "" && (name == run || strings.HasPrefix(name, run+"-"))
}

func ParseTaskDefinitionARN(arn string) (region, accountID, family, revision string, ok bool) {
	match := taskDefARNRE.FindStringSubmatch(arn)
	if match == nil {
		return "", "", "", "", false
	}
	return match[1], match[2], match[3], match[4], true
}

func InspectELFHeader(path string) (eMachine uint16, isStatic bool, err error) {
	info, statErr := os.Lstat(path)
	if statErr != nil || !info.Mode().IsRegular() {
		return 0, false, errf(ErrValidation, "missing binary file: %s", path)
	}
	data, readErr := os.ReadFile(path)
	if readErr != nil {
		return 0, false, wrapf(ErrValidation, readErr, "read binary file %s", path)
	}
	if len(data) < 64 {
		return 0, false, errf(ErrValidation, "file too small to be ELF64: %s", path)
	}
	if !bytes.Equal(data[:4], elfMagic) || data[4] != ELFClass64 || data[5] != ELFData2LSB {
		return 0, false, errf(ErrValidation, "not a 64-bit little-endian ELF binary: %s", path)
	}
	eMachine = binary.LittleEndian.Uint16(data[18:20])
	ePhoff := binary.LittleEndian.Uint64(data[32:40])
	ePhentsize := binary.LittleEndian.Uint16(data[54:56])
	ePhnum := binary.LittleEndian.Uint16(data[56:58])
	if ePhnum > 0 {
		size := uint64(ePhentsize) * uint64(ePhnum)
		if ePhentsize < 56 || ePhoff > uint64(len(data)) || size > uint64(len(data))-ePhoff {
			return 0, false, errf(ErrValidation, "truncated ELF program headers: %s", path)
		}
	}
	hasInterp := false
	for idx := uint64(0); idx < uint64(ePhnum); idx++ {
		off := ePhoff + idx*uint64(ePhentsize)
		if binary.LittleEndian.Uint32(data[off:off+4]) == PTInterp {
			hasInterp = true
			break
		}
	}
	return eMachine, !hasInterp, nil
}

func ValidateArtifactsDir(artifactsDir string) (map[string]string, error) {
	if strings.TrimSpace(artifactsDir) == "" {
		return nil, errf(ErrValidation, "artifacts directory is required")
	}
	info, err := os.Stat(artifactsDir)
	if err != nil || !info.IsDir() {
		return nil, errf(ErrValidation, "artifacts directory does not exist: %s", artifactsDir)
	}
	paths := make(map[string]string, len(RequiredArtifacts))
	for _, name := range RequiredArtifacts {
		p := filepath.Join(artifactsDir, name)
		fi, statErr := os.Lstat(p)
		if statErr != nil || !fi.Mode().IsRegular() || fi.Size() == 0 {
			return nil, errf(ErrValidation, "missing or empty artifact %q in %s", name, artifactsDir)
		}
		paths[name] = p
	}
	for _, name := range RequiredELFBins {
		eMachine, isStatic, elfErr := InspectELFHeader(paths[name])
		if elfErr != nil {
			return nil, elfErr
		}
		if eMachine != EMAArch64 {
			return nil, errf(ErrValidation, "artifact %q must be Linux ARM64 (EM_AARCH64), got e_machine=%d", name, eMachine)
		}
		if !isStatic {
			return nil, errf(ErrValidation, "artifact %q must be statically linked (found PT_INTERP)", name)
		}
	}
	caBytes, err := os.ReadFile(paths["ca-certificates.crt"])
	if err != nil {
		return nil, wrapf(ErrValidation, err, "read ca-certificates.crt")
	}
	if !utf8.Valid(caBytes) {
		return nil, errf(ErrValidation, "ca-certificates.crt must be valid UTF-8")
	}
	caText := string(caBytes)
	if !strings.Contains(caText, "-----BEGIN CERTIFICATE-----") || !strings.Contains(caText, "-----END CERTIFICATE-----") {
		return nil, errf(ErrValidation, "ca-certificates.crt must contain at least one PEM certificate")
	}
	return paths, nil
}

func validateBase64NonEmpty(value, label string) (string, error) {
	if strings.TrimSpace(value) == "" {
		return "", errf(ErrGenpolicy, "%s must be a non-empty base64 string", label)
	}
	cleaned := strings.Join(strings.Fields(value), "")
	decoded, err := base64.StdEncoding.DecodeString(cleaned)
	if err != nil {
		return "", wrapf(ErrGenpolicy, err, "%s is not valid base64", label)
	}
	if len(decoded) == 0 {
		return "", errf(ErrGenpolicy, "%s decoded to empty bytes", label)
	}
	return cleaned, nil
}

func clientErrorCode(err error) string {
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		return apiErr.ErrorCode()
	}
	return ""
}

func clientErrorMessage(err error) string {
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		return apiErr.ErrorMessage()
	}
	if err != nil {
		return err.Error()
	}
	return ""
}

func isTaskDefinitionNotFound(err error) bool {
	code := clientErrorCode(err)
	if code == "ResourceNotFoundException" {
		return true
	}
	msg := strings.ToLower(clientErrorMessage(err))
	if code != "ClientException" && code != "InvalidParameterException" {
		return false
	}
	for _, needle := range []string{"not found", "does not exist", "unable to describe", "cannot find"} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

func isStackNotFound(err error) bool {
	return clientErrorCode(err) == "ValidationError" &&
		strings.Contains(strings.ToLower(clientErrorMessage(err)), "does not exist")
}

func ec2TagsToMap(tags []ec2types.Tag) map[string]string {
	out := make(map[string]string, len(tags))
	for _, t := range tags {
		if t.Key != nil && t.Value != nil {
			out[aws.ToString(t.Key)] = aws.ToString(t.Value)
		}
	}
	return out
}

func ecsTagsToMap(tags []ecstypes.Tag) map[string]string {
	out := make(map[string]string, len(tags))
	for _, t := range tags {
		if t.Key != nil && t.Value != nil {
			out[aws.ToString(t.Key)] = aws.ToString(t.Value)
		}
	}
	return out
}

func iamTagsToMap(tags []iamtypes.Tag) map[string]string {
	out := make(map[string]string, len(tags))
	for _, t := range tags {
		if t.Key != nil && t.Value != nil {
			out[aws.ToString(t.Key)] = aws.ToString(t.Value)
		}
	}
	return out
}

func cfnTagsToMap(tags []cfntypes.Tag) map[string]string {
	out := make(map[string]string, len(tags))
	for _, t := range tags {
		if t.Key != nil && t.Value != nil {
			out[aws.ToString(t.Key)] = aws.ToString(t.Value)
		}
	}
	return out
}
