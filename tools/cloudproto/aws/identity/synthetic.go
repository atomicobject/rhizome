package identity

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	iamtypes "github.com/aws/aws-sdk-go-v2/service/iam/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/verifiedpermissions"
	avptypes "github.com/aws/aws-sdk-go-v2/service/verifiedpermissions/types"
	"github.com/aws/smithy-go"
)

var (
	syntheticPermitRe = regexp.MustCompile(
		`^permit\(\s*principal == RhizomeCloud::User::"([^"]+)",\s*` +
			`action in \[RhizomeCloud::Action::"search", RhizomeCloud::Action::"read"\],\s*` +
			`resource == RhizomeCloud::Vault::"([^"]+)"\s*\);$`,
	)
	syntheticForbidRe = regexp.MustCompile(
		`^forbid\(\s*principal == RhizomeCloud::User::"([^"]+)",\s*action,\s*resource\s*\);$`,
	)
)

type SyntheticAPIError struct {
	Code    string
	Message string
}

func (e *SyntheticAPIError) Error() string                 { return e.Code + ": " + e.Message }
func (e *SyntheticAPIError) ErrorCode() string             { return e.Code }
func (e *SyntheticAPIError) ErrorMessage() string          { return e.Message }
func (e *SyntheticAPIError) ErrorFault() smithy.ErrorFault { return smithy.FaultClient }

type S3ObjectKey struct {
	Bucket string
	Key    string
}

type SyntheticS3Object struct {
	Body        []byte
	Tagging     string
	ContentType string
}

type SyntheticStack struct {
	Name         string
	Status       cfntypes.StackStatus
	Tags         []cfntypes.Tag
	Parameters   []cfntypes.Parameter
	Capabilities []cfntypes.Capability
	Outputs      []cfntypes.Output
}

type CognitoUserKey struct {
	PoolID   string
	Username string
}

type SyntheticCognitoUser struct {
	Username     string
	Sub          string
	Enabled      bool
	Password     string
	SignoutCount int
}

type LambdaInvocation struct {
	FunctionName string
	Payload      []byte
}

type AVPTokenCall struct {
	PolicyStoreID string
	AccessToken   string
	ActionType    string
	ActionID      string
	ResourceType  string
	ResourceID    string
}

type IAMSimKey struct {
	Action   string
	Resource string
}

type SyntheticEnv struct {
	mu sync.Mutex

	RunID          string
	AccountID      string
	Region         string
	UserPoolID     string
	PolicyStoreID  string
	PolicyStoreARN string
	BoundaryARN    string

	S3Objects         map[S3ObjectKey]SyntheticS3Object
	S3DeleteCalls     []S3ObjectKey
	Stacks            map[string]*SyntheticStack
	StackEvents       map[string][]cfntypes.StackEvent
	CFNCreateCalls    []SyntheticStack
	CFNDeleteCalls    []string
	CognitoUsers      map[CognitoUserKey]*SyntheticCognitoUser
	AVPPolicies       map[string]map[string]string
	IAMPolicyTags     map[string][]iamtypes.Tag
	LambdaInvocations []LambdaInvocation
	AVPTokenCalls     []AVPTokenCall
	RecordedSecrets   map[string]struct{}

	FailNextCreateStack       bool
	FailNextDeleteStack       bool
	TokenClaimsHook           func(username string, claims map[string]any) map[string]any
	LambdaInvokeHook          func(fnName string, payload []byte) (*lambda.InvokeOutput, error, bool)
	AVPTokenHook              func(in *verifiedpermissions.IsAuthorizedWithTokenInput) (*verifiedpermissions.IsAuthorizedWithTokenOutput, error, bool)
	AVPDeletePolicyHook       func(in *verifiedpermissions.DeletePolicyInput) (*verifiedpermissions.DeletePolicyOutput, error, bool)
	CognitoCreateUserHook     func(in *cognitoidentityprovider.AdminCreateUserInput) (*cognitoidentityprovider.AdminCreateUserOutput, error, bool)
	IAMOmitBoundary           bool
	IAMTrustOverride          map[string]any
	IAMDecisionOverrides      map[IAMSimKey]string
	IAMAllowedActionsOverride map[string]bool
	IAMPageSize               int
}

func NewSyntheticEnv(run, account, region string) *SyntheticEnv {
	if region == "" {
		region = "us-east-1"
	}
	policyStoreID := "PS1234567890abcdef"
	return &SyntheticEnv{
		RunID:                     run,
		AccountID:                 account,
		Region:                    region,
		UserPoolID:                region + "_SynthPool1",
		PolicyStoreID:             policyStoreID,
		PolicyStoreARN:            fmt.Sprintf("arn:aws:verifiedpermissions::%s:policy-store/%s", account, policyStoreID),
		BoundaryARN:               fmt.Sprintf("arn:aws:iam::%s:policy/%s-authorizer-boundary", account, run),
		S3Objects:                 make(map[S3ObjectKey]SyntheticS3Object),
		Stacks:                    make(map[string]*SyntheticStack),
		StackEvents:               make(map[string][]cfntypes.StackEvent),
		CognitoUsers:              make(map[CognitoUserKey]*SyntheticCognitoUser),
		AVPPolicies:               make(map[string]map[string]string),
		IAMPolicyTags:             make(map[string][]iamtypes.Tag),
		RecordedSecrets:           make(map[string]struct{}),
		IAMDecisionOverrides:      make(map[IAMSimKey]string),
		IAMAllowedActionsOverride: make(map[string]bool),
	}
}

func StubAuthorizerZipBuilder(_ context.Context, alwaysAllow bool, architecture string) ([]byte, error) {
	tag := "normal"
	if alwaysAllow {
		tag = "always"
	}
	return PackageBootstrapZip([]byte("stub-binary-" + tag + "-" + architecture))
}

func (e *SyntheticEnv) NewIdentity(bucket, awsDir string, opts ...Option) (*Identity, error) {
	e.mu.Lock()
	run := e.RunID
	account := e.AccountID
	region := e.Region
	e.mu.Unlock()

	baseOpts := []Option{
		WithAuthorizerZipBuilder(StubAuthorizerZipBuilder),
		WithWaiterConfig(0, 5*time.Second),
		WithRevocationVerifyConfig(5, 0, 5*time.Second),
		withClients(e.clients()),
	}
	baseOpts = append(baseOpts, opts...)
	return NewWithOptions(aws.Config{Region: region}, run, account, bucket, awsDir, baseOpts...)
}

func (e *SyntheticEnv) clients() serviceClients {
	return serviceClients{
		sts:     &syntheticSTS{env: e},
		s3:      &syntheticS3{env: e},
		cfn:     &syntheticCFN{env: e},
		cognito: &syntheticCognito{env: e},
		avp:     &syntheticAVP{env: e},
		lambda:  &syntheticLambda{env: e},
		iam:     &syntheticIAM{env: e},
	}
}

func (e *SyntheticEnv) BuildStackOutputs(runID string) []cfntypes.Output {
	pairs := [][2]string{
		{"RunId", runID},
		{"UserPoolId", e.UserPoolID},
		{"UserPoolArn", fmt.Sprintf("arn:aws:cognito-idp:%s:%s:userpool/%s", e.Region, e.AccountID, e.UserPoolID)},
		{"UserPoolClientId", "syntheticclientid123456"},
		{"PolicyStoreId", e.PolicyStoreID},
		{"PolicyStoreArn", e.PolicyStoreARN},
		{"IdentitySourceId", "IDS1234567890abcdef"},
		{"AuthorizerFunctionName", runID + "-authorizer"},
		{"AuthorizerFunctionArn", fmt.Sprintf("arn:aws:lambda:%s:%s:function:%s-authorizer", e.Region, e.AccountID, runID)},
		{"AlwaysAllowFunctionName", runID + "-authorizer-always-allow"},
		{"AlwaysAllowFunctionArn", fmt.Sprintf("arn:aws:lambda:%s:%s:function:%s-authorizer-always-allow", e.Region, e.AccountID, runID)},
		{"AuthorizerRoleName", runID + "-authorizer-role"},
		{"AuthorizerRoleArn", fmt.Sprintf("arn:aws:iam::%s:role/%s-authorizer-role", e.AccountID, runID)},
		{"AuthorizerBoundaryArn", e.BoundaryARN},
		{"AuthorizerLogGroupName", runID + "-authorizer-logs"},
		{"AlwaysAllowLogGroupName", runID + "-authorizer-always-allow-logs"},
	}
	out := make([]cfntypes.Output, len(pairs))
	for idx, kv := range pairs {
		out[idx] = cfntypes.Output{OutputKey: aws.String(kv[0]), OutputValue: aws.String(kv[1])}
	}
	return out
}

func (e *SyntheticEnv) EvaluateCedar(storeID, principalID, actionID, vaultID string) (avptypes.Decision, []string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.evaluateCedarLocked(storeID, principalID, actionID, vaultID)
}

func (e *SyntheticEnv) evaluateCedarLocked(storeID, principalID, actionID, vaultID string) (avptypes.Decision, []string) {
	if !ValidateOperation(actionID) {
		return avptypes.DecisionDeny, nil
	}
	var forbids, permits []string
	for pid, stmt := range e.AVPPolicies[storeID] {
		if m := syntheticForbidRe.FindStringSubmatch(stmt); m != nil && m[1] == principalID {
			forbids = append(forbids, pid)
			continue
		}
		if m := syntheticPermitRe.FindStringSubmatch(stmt); m != nil && m[1] == principalID && m[2] == vaultID {
			permits = append(permits, pid)
		}
	}
	if len(forbids) > 0 {
		return avptypes.DecisionDeny, forbids
	}
	if len(permits) > 0 {
		return avptypes.DecisionAllow, permits
	}
	return avptypes.DecisionDeny, nil
}

func MakeSyntheticJWT(header, claims map[string]any) string {
	if header == nil {
		header = map[string]any{"alg": "RS256", "kid": "synthetic-key-1"}
	}
	hBytes, _ := json.Marshal(header)
	pBytes, _ := json.Marshal(claims)
	return base64.RawURLEncoding.EncodeToString(hBytes) + "." +
		base64.RawURLEncoding.EncodeToString(pBytes) + "." +
		base64.RawURLEncoding.EncodeToString([]byte("synthetic-signature-bytes"))
}

func randomHexID(numBytes int) string {
	b := make([]byte, numBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func randomSyntheticUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// parseAuthorizerProtocolRequest mirrors tools/cloudproto/aws/authorizer/main.go
// so offline tests exercise the real Lambda request schema and field bounds.
func parseAuthorizerProtocolRequest(raw []byte) (authorizerRequest, error) {
	if len(raw) == 0 || len(raw) > MaxLambdaReplyBytes {
		return authorizerRequest{}, errors.New("invalid authorization request")
	}
	var req authorizerRequest
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return authorizerRequest{}, errors.New("invalid authorization request")
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return authorizerRequest{}, errors.New("invalid authorization request")
	}
	if len(req.Principal) > 128 || len(req.Resource) > 128 || len(req.CorrelationID) > 128 {
		return authorizerRequest{}, errors.New("invalid authorization request")
	}
	if _, _, err := ValidatePrincipalID(req.Principal); err != nil {
		return authorizerRequest{}, errors.New("invalid authorization request")
	}
	if !ValidateOperation(req.Action) || !vaultIDRe.MatchString(req.Resource) || !principalPartRe.MatchString(req.CorrelationID) {
		return authorizerRequest{}, errors.New("invalid authorization request")
	}
	return req, nil
}
