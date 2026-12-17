package guard

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"strings"
	"time"

	"github.com/aws/smithy-go"
)

var (
	runIDRe        = regexp.MustCompile(`\Arzm-[0-9a-f]{12}\z`)
	accountIDRe    = regexp.MustCompile(`\A[0-9]{12}\z`)
	rehearsalIDRe  = regexp.MustCompile(`\Areh-[0-9a-f]{16}\z`)
	utcTimestampRe = regexp.MustCompile(`\A[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z\z`)
	azRe           = regexp.MustCompile(`\Aus-east-1[a-z]\z`)
	iamRoleARNRe   = regexp.MustCompile(`\Aarn:aws:iam::([0-9]{12}):role/(?:.+/)?([A-Za-z0-9_+=,.@-]{1,64})\z`)

	notFoundErrorCodes = map[string]struct{}{
		"NoSuchBucket":                                {},
		"NoSuchEntity":                                {},
		"NoSuchTagSet":                                {},
		"NoSuchUpload":                                {},
		"ResourceNotFoundException":                   {},
		"RepositoryNotFoundException":                 {},
		"ClusterNotFoundException":                    {},
		"ServiceNotFoundException":                    {},
		"NotFoundException":                           {},
		"InvalidVpcID.NotFound":                       {},
		"InvalidSubnetID.NotFound":                    {},
		"InvalidGroup.NotFound":                       {},
		"InvalidNetworkInterfaceID.NotFound":          {},
		"InvalidInternetGatewayID.NotFound":           {},
		"InvalidRouteTableID.NotFound":                {},
		"InvalidAllocationID.NotFound":                {},
		"InvalidVpcEndpointId.NotFound":               {},
		"NatGatewayNotFound":                          {},
		"InvalidLaunchTemplateName.NotFoundException": {},
		"InvalidLaunchTemplateId.NotFound":            {},
		"InvalidKeyPair.NotFound":                     {},
		"InvalidInstanceID.NotFound":                  {},
		"InvalidAssociationID.NotFound":               {},
	}
)

func UTCNow() time.Time {
	return time.Now().UTC().Truncate(time.Second)
}

func FormatUTC(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05Z")
}

func ParseUTC(value, fieldName string) (time.Time, error) {
	if fieldName == "" {
		fieldName = "timestamp"
	}
	if !utcTimestampRe.MatchString(value) {
		return time.Time{}, newGuardError(fmt.Sprintf("invalid %s %q: expected UTC ISO-8601 YYYY-MM-DDTHH:MM:SSZ", fieldName, value))
	}
	parsed, err := time.Parse("2006-01-02T15:04:05Z", value)
	if err != nil {
		return time.Time{}, wrapGuardError(ErrGuard, fmt.Sprintf("invalid %s %q", fieldName, value), err)
	}
	return parsed.UTC(), nil
}

func ValidateRunID(run string) (string, error) {
	if !runIDRe.MatchString(run) {
		return "", newGuardError(fmt.Sprintf("invalid run ID %q: expected 'rzm-' followed by 12 lowercase hex characters", run))
	}
	return run, nil
}

func ValidateAccountID(account string) (string, error) {
	if !accountIDRe.MatchString(account) {
		return "", newGuardError(fmt.Sprintf("invalid AWS account ID %q: expected 12 ASCII digits", account))
	}
	return account, nil
}

func ValidateRehearsalID(rehearsalID string) (string, error) {
	if !rehearsalIDRe.MatchString(rehearsalID) {
		return "", newGuardError(fmt.Sprintf("invalid rehearsal_id %q: expected 'reh-' followed by 16 lowercase hex characters", rehearsalID))
	}
	return rehearsalID, nil
}

func ValidateAvailabilityZone(az string) (string, error) {
	if !azRe.MatchString(az) {
		return "", newGuardError(fmt.Sprintf("invalid availability_zone %q: expected us-east-1[a-z]", az))
	}
	return az, nil
}

func ValidateEventAuthSecret(secret string) (string, error) {
	if len(secret) < MinEventAuthSecretLen {
		return "", newTypedError(ErrGuardState, fmt.Sprintf("%s is missing or shorter than %d characters", EventAuthSecretEnv, MinEventAuthSecretLen))
	}
	return secret, nil
}

func MarshalCanonicalJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte{'\n'}), nil
}

func ComputeEventAuthMAC(secret string, payload map[string]any) (string, error) {
	validated, err := ValidateEventAuthSecret(secret)
	if err != nil {
		return "", err
	}
	unsigned := make(map[string]any, len(payload))
	for k, v := range payload {
		if k != "auth_mac" {
			unsigned[k] = v
		}
	}
	canonical, err := MarshalCanonicalJSON(unsigned)
	if err != nil {
		return "", wrapGuardError(ErrGuardState, "marshal canonical event payload", err)
	}
	mac := hmac.New(sha256.New, []byte(validated))
	mac.Write(canonical)
	return hex.EncodeToString(mac.Sum(nil)), nil
}

func SignEventPayload(secret string, payload map[string]any) (map[string]any, error) {
	signed := make(map[string]any, len(payload)+1)
	for k, v := range payload {
		if k != "auth_mac" {
			signed[k] = v
		}
	}
	mac, err := ComputeEventAuthMAC(secret, signed)
	if err != nil {
		return nil, err
	}
	signed["auth_mac"] = mac
	return signed, nil
}

func VerifyEventAuthMAC(secret string, payload map[string]any) (bool, error) {
	raw, ok := payload["auth_mac"]
	if !ok {
		return false, nil
	}
	provided, ok := raw.(string)
	if !ok || provided == "" {
		return false, nil
	}
	expected, err := ComputeEventAuthMAC(secret, payload)
	if err != nil {
		return false, err
	}
	return hmac.Equal([]byte(expected), []byte(provided)), nil
}

func ParseJSONObject(raw []byte) (map[string]any, bool) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var out map[string]any
	if err := dec.Decode(&out); err != nil || out == nil {
		return nil, false
	}
	return out, true
}

func ParseIAMRoleARN(roleARN string) (account, roleName string, ok bool) {
	m := iamRoleARNRe.FindStringSubmatch(roleARN)
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}

func HasRunPrefix(name, run string, allowSlash bool) bool {
	if name == "" {
		return false
	}
	if name == run || strings.HasPrefix(name, run+"-") {
		return true
	}
	return allowSlash && strings.HasPrefix(name, run+"/")
}

func IsOwnedNamed(name string, tags map[string]string, run string, allowSlash bool) bool {
	return tags[RunTagKey] == run && HasRunPrefix(name, run, allowSlash)
}

func IsECSManagedInstance(tags map[string]string) bool {
	for _, key := range ECSManagedEC2TagKeys {
		if tags[key] != "" {
			return true
		}
	}
	return false
}

func IsOwnedDirectInstance(tags map[string]string, run string) bool {
	return tags[RunTagKey] == run && HasRunPrefix(tags["Name"], run, false) && !IsECSManagedInstance(tags)
}

func IsOwnedECSManagedInstance(tags map[string]string, run string) bool {
	if !IsECSManagedInstance(tags) {
		return false
	}
	if HasRunPrefix(tags["aws:ecs:clusterName"], run, false) {
		return true
	}
	return tags[RunTagKey] == run
}

func IsHostReservationENI(tags map[string]string, run string) bool {
	name := tags["Name"]
	if !IsOwnedNamed(name, tags, run, false) {
		return false
	}
	return tags[PurposeTagKey] == HostReservePurpose || strings.HasPrefix(name, run+"-host-ip-reserve-")
}

func IsGuardStack(name, run string) bool    { return name == GuardStackName(run) }
func IsGuardLogGroup(name, run string) bool { return name == CleanupLogGroupName(run) }
func IsGuardRole(name, run string) bool {
	return name == CleanupRoleName(run) || name == SchedulerRoleName(run)
}
func IsGuardPolicy(name, run string) bool { return name == GuardBoundaryName(run) }

func IsOwnedTaskDefinitionARN(arn, account, run string) bool {
	if !strings.Contains(arn, ":task-definition/") {
		return false
	}
	parts := strings.SplitN(arn, ":", 6)
	if len(parts) != 6 || parts[0] != "arn" || parts[2] != "ecs" {
		return false
	}
	if parts[3] != Region || parts[4] != account {
		return false
	}
	resource, ok := strings.CutPrefix(parts[5], "task-definition/")
	if !ok {
		return false
	}
	idx := strings.LastIndexByte(resource, ':')
	if idx < 0 {
		return false
	}
	family, rev := resource[:idx], resource[idx+1:]
	if len(rev) == 0 {
		return false
	}
	for i := 0; i < len(rev); i++ {
		if rev[i] < '0' || rev[i] > '9' {
			return false
		}
	}
	return HasRunPrefix(family, run, false)
}

func ErrorCode(err error) string {
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		return apiErr.ErrorCode()
	}
	return ""
}

func ErrorMessage(err error) string {
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		return apiErr.ErrorMessage()
	}
	if err == nil {
		return ""
	}
	return err.Error()
}

func IsNotFound(err error) bool {
	if err == nil {
		return false
	}
	code := ErrorCode(err)
	if _, ok := notFoundErrorCodes[code]; ok {
		return true
	}
	msg := strings.ToLower(ErrorMessage(err))
	if code == "ValidationError" && strings.Contains(msg, "does not exist") {
		return true
	}
	if strings.Contains(msg, "not found") || strings.Contains(msg, "does not exist") {
		return code == "ValidationException" || code == "InvalidRequestException" || code == "ClientException"
	}
	return false
}

func IsAccessDenied(err error) bool {
	switch ErrorCode(err) {
	case "AccessDenied", "AccessDeniedException", "UnauthorizedOperation":
		return true
	default:
		return false
	}
}

func IsTaskDefinitionNotFound(err error) bool {
	if IsNotFound(err) {
		return true
	}
	code := ErrorCode(err)
	if code != "ClientException" && code != "InvalidParameterException" {
		return false
	}
	msg := strings.ToLower(ErrorMessage(err))
	for _, needle := range []string{"not found", "does not exist", "unable to describe", "cannot find"} {
		if strings.Contains(msg, needle) {
			return true
		}
	}
	return false
}

func IsRolePropagationError(err error) bool {
	code := ErrorCode(err)
	if code != "InvalidParameterValueException" && code != "ValidationException" {
		return false
	}
	msg := strings.ToLower(ErrorMessage(err))
	return strings.Contains(msg, "cannot be assumed") ||
		(strings.Contains(msg, "role") && (strings.Contains(msg, "assume") || strings.Contains(msg, "valid") || strings.Contains(msg, "permission")))
}

func cloneStringMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	maps.Copy(out, in)
	return out
}

func clusterNameFromARN(arnOrName string) string {
	if idx := strings.LastIndexByte(arnOrName, '/'); idx >= 0 {
		return arnOrName[idx+1:]
	}
	return arnOrName
}

func formatDeletionDate(t *time.Time) string {
	if t == nil {
		return ""
	}
	return FormatUTC(*t)
}
