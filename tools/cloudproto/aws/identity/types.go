package identity

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
)

const (
	EntityTypeUser  = "RhizomeCloud::User"
	ActionType      = "RhizomeCloud::Action"
	EntityTypeVault = "RhizomeCloud::Vault"

	MaxLambdaReplyBytes      = 4096
	DefaultArchitecture      = "arm64"
	DefaultLambdaTimeout     = 10 * time.Second
	DefaultWaiterDelay       = 5 * time.Second
	DefaultWaiterMaxWait     = 10 * time.Minute
	RevocationProofOperation = "read"

	DefaultRevocationVerifyMaxAttempts = 10
	DefaultRevocationVerifyDelay       = 500 * time.Millisecond
	DefaultRevocationVerifyTimeout     = 30 * time.Second
)

var syntheticSubjects = [3]string{"u1", "u2", "u3"}

func Subjects() []string {
	return []string{syntheticSubjects[0], syntheticSubjects[1], syntheticSubjects[2]}
}

type Lifecycle uint8

const (
	LifecycleInit Lifecycle = iota
	LifecycleReady
	LifecycleClosed
)

func (l Lifecycle) String() string {
	switch l {
	case LifecycleInit:
		return "init"
	case LifecycleReady:
		return "ready"
	case LifecycleClosed:
		return "closed"
	default:
		return "unknown"
	}
}

var (
	ErrPermission      = errors.New("permission denied")
	ErrRevocationProof = errors.New("revocation remote denial proof failed")
	ErrProbeFailed     = errors.New("identity security probes failed")
	ErrInvalidArgument = errors.New("invalid argument")
)

type PermissionError struct {
	Reason string
}

func (e *PermissionError) Error() string { return e.Reason }
func (e *PermissionError) Unwrap() error { return ErrPermission }

func permErr(reason string) error {
	return &PermissionError{Reason: reason}
}

// RevocationProofError intentionally omits wrapped SDK errors so secret tokens
// or resource identifiers in upstream errors cannot escape through formatting.
type RevocationProofError struct {
	Reason string
}

func (e *RevocationProofError) Error() string {
	return "revocation remote denial proof failed: " + e.Reason
}

func (e *RevocationProofError) Unwrap() error { return ErrRevocationProof }

type ProbeFailureError struct {
	FailedSections []string
	Report         ProbeReport
}

func (e *ProbeFailureError) Error() string {
	return "identity security probes failed: " + strings.Join(e.FailedSections, ", ")
}

func (e *ProbeFailureError) Unwrap() error { return ErrProbeFailed }

func invalidArg(msg string) error {
	return fmt.Errorf("%w: %s", ErrInvalidArgument, msg)
}

// secretToken blocks accidental token leakage via fmt formatting or JSON marshaling.
type secretToken struct {
	value string
}

func (secretToken) String() string               { return "[REDACTED]" }
func (secretToken) GoString() string             { return "[REDACTED]" }
func (secretToken) Format(s fmt.State, _ rune)   { _, _ = s.Write([]byte("[REDACTED]")) }
func (secretToken) MarshalJSON() ([]byte, error) { return []byte(`"[REDACTED]"`), nil }

type StackOutputs struct {
	RunID                   string `json:"RunId"`
	UserPoolID              string `json:"UserPoolId"`
	UserPoolARN             string `json:"UserPoolArn"`
	UserPoolClientID        string `json:"UserPoolClientId"`
	PolicyStoreID           string `json:"PolicyStoreId"`
	PolicyStoreARN          string `json:"PolicyStoreArn"`
	IdentitySourceID        string `json:"IdentitySourceId"`
	AuthorizerFunctionName  string `json:"AuthorizerFunctionName"`
	AuthorizerFunctionARN   string `json:"AuthorizerFunctionArn"`
	AlwaysAllowFunctionName string `json:"AlwaysAllowFunctionName"`
	AlwaysAllowFunctionARN  string `json:"AlwaysAllowFunctionArn"`
	AuthorizerRoleName      string `json:"AuthorizerRoleName"`
	AuthorizerRoleARN       string `json:"AuthorizerRoleArn"`
	AuthorizerBoundaryARN   string `json:"AuthorizerBoundaryArn"`
	AuthorizerLogGroupName  string `json:"AuthorizerLogGroupName"`
	AlwaysAllowLogGroupName string `json:"AlwaysAllowLogGroupName"`
}

var stackOutputKeys = []string{
	"RunId",
	"UserPoolId",
	"UserPoolArn",
	"UserPoolClientId",
	"PolicyStoreId",
	"PolicyStoreArn",
	"IdentitySourceId",
	"AuthorizerFunctionName",
	"AuthorizerFunctionArn",
	"AlwaysAllowFunctionName",
	"AlwaysAllowFunctionArn",
	"AuthorizerRoleName",
	"AuthorizerRoleArn",
	"AuthorizerBoundaryArn",
	"AuthorizerLogGroupName",
	"AlwaysAllowLogGroupName",
}

func ParseStackOutputs(raw []cfntypes.Output, expectedRun string) (StackOutputs, error) {
	byKey := make(map[string]string, len(raw))
	for _, item := range raw {
		k := aws.ToString(item.OutputKey)
		v := aws.ToString(item.OutputValue)
		if k != "" && v != "" {
			byKey[k] = v
		}
	}
	var missing []string
	for _, key := range stackOutputKeys {
		if byKey[key] == "" {
			missing = append(missing, key)
		}
	}
	if len(missing) > 0 {
		return StackOutputs{}, fmt.Errorf("identity stack missing required outputs: %s", strings.Join(missing, ", "))
	}
	out := StackOutputs{
		RunID:                   byKey["RunId"],
		UserPoolID:              byKey["UserPoolId"],
		UserPoolARN:             byKey["UserPoolArn"],
		UserPoolClientID:        byKey["UserPoolClientId"],
		PolicyStoreID:           byKey["PolicyStoreId"],
		PolicyStoreARN:          byKey["PolicyStoreArn"],
		IdentitySourceID:        byKey["IdentitySourceId"],
		AuthorizerFunctionName:  byKey["AuthorizerFunctionName"],
		AuthorizerFunctionARN:   byKey["AuthorizerFunctionArn"],
		AlwaysAllowFunctionName: byKey["AlwaysAllowFunctionName"],
		AlwaysAllowFunctionARN:  byKey["AlwaysAllowFunctionArn"],
		AuthorizerRoleName:      byKey["AuthorizerRoleName"],
		AuthorizerRoleARN:       byKey["AuthorizerRoleArn"],
		AuthorizerBoundaryARN:   byKey["AuthorizerBoundaryArn"],
		AuthorizerLogGroupName:  byKey["AuthorizerLogGroupName"],
		AlwaysAllowLogGroupName: byKey["AlwaysAllowLogGroupName"],
	}
	if out.RunID != expectedRun {
		return StackOutputs{}, fmt.Errorf("identity stack RunId output mismatch: expected %s, got %s", expectedRun, out.RunID)
	}
	return out, nil
}

func (o StackOutputs) ToMap() map[string]string {
	return map[string]string{
		"RunId":                   o.RunID,
		"UserPoolId":              o.UserPoolID,
		"UserPoolArn":             o.UserPoolARN,
		"UserPoolClientId":        o.UserPoolClientID,
		"PolicyStoreId":           o.PolicyStoreID,
		"PolicyStoreArn":          o.PolicyStoreARN,
		"IdentitySourceId":        o.IdentitySourceID,
		"AuthorizerFunctionName":  o.AuthorizerFunctionName,
		"AuthorizerFunctionArn":   o.AuthorizerFunctionARN,
		"AlwaysAllowFunctionName": o.AlwaysAllowFunctionName,
		"AlwaysAllowFunctionArn":  o.AlwaysAllowFunctionARN,
		"AuthorizerRoleName":      o.AuthorizerRoleName,
		"AuthorizerRoleArn":       o.AuthorizerRoleARN,
		"AuthorizerBoundaryArn":   o.AuthorizerBoundaryARN,
		"AuthorizerLogGroupName":  o.AuthorizerLogGroupName,
		"AlwaysAllowLogGroupName": o.AlwaysAllowLogGroupName,
	}
}

type AlwaysAllowProbeReport struct {
	Passed                 bool   `json:"passed"`
	Subject                string `json:"subject"`
	Vault                  string `json:"vault"`
	Operation              string `json:"operation"`
	AlwaysAllowForgedAllow bool   `json:"always_allow_forged_allow"`
	IssuerBlocked          bool   `json:"issuer_blocked"`
	RevokedSubjectsBlocked bool   `json:"revoked_subjects_blocked"`
}

type DenialProbeCase struct {
	Subject         string `json:"subject"`
	Vault           string `json:"vault"`
	Operation       string `json:"operation"`
	LambdaDenied    *bool  `json:"lambda_denied,omitempty"`
	AuthorizeDenied bool   `json:"authorize_denied"`
	Passed          bool   `json:"passed"`
}

type DenialProbeReport struct {
	Passed bool              `json:"passed"`
	Cases  []DenialProbeCase `json:"cases"`
}

type RoleRestrictionCheck struct {
	Name     string `json:"name"`
	Action   string `json:"action,omitempty"`
	Resource string `json:"resource,omitempty"`
	Decision string `json:"decision,omitempty"`
	Passed   bool   `json:"passed"`
}

type RoleRestrictionsProbeReport struct {
	Passed bool                   `json:"passed"`
	Checks []RoleRestrictionCheck `json:"checks"`
}

type ProbeReport struct {
	Passed                        bool                        `json:"passed"`
	Run                           string                      `json:"run"`
	StackName                     string                      `json:"stack_name"`
	AlwaysAllowInsufficientAccess AlwaysAllowProbeReport      `json:"always_allow_insufficient_access"`
	Denial                        DenialProbeReport           `json:"denial"`
	RoleRestrictions              RoleRestrictionsProbeReport `json:"role_restrictions"`
}
