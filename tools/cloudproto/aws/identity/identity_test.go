package identity

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	cfntypes "github.com/aws/aws-sdk-go-v2/service/cloudformation/types"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/verifiedpermissions"
	avptypes "github.com/aws/aws-sdk-go-v2/service/verifiedpermissions/types"
	"gopkg.in/yaml.v3"
)

const (
	testRun     = "rzm-0123456789ab"
	testBucket  = testRun + "-artifacts"
	testAccount = "111122223333"
	testRegion  = "us-east-1"
	testAWSDir  = ".."
)

var (
	_ func(aws.Config, string, string, string, string) (*Identity, error) = New
	_ interface {
		Create(context.Context, []string) error
		Authorize(context.Context, string, string, string) error
		Revoke(context.Context, string) error
		Probes(context.Context) error
		Close(context.Context) error
	} = (*Identity)(nil)
)

func newTestIdentity(t *testing.T, env *SyntheticEnv, opts ...Option) *Identity {
	t.Helper()
	ident, err := env.NewIdentity(testBucket, testAWSDir, opts...)
	if err != nil {
		t.Fatalf("NewIdentity failed: %v", err)
	}
	return ident
}

func makeAllowReply(payload []byte, allow any, overrides map[string]any) *lambda.InvokeOutput {
	var req map[string]any
	_ = json.Unmarshal(payload, &req)
	req["allow"] = allow
	for k, v := range overrides {
		req[k] = v
	}
	raw, _ := json.Marshal(req)
	return &lambda.InvokeOutput{StatusCode: 200, Payload: raw}
}

func TestConstructorValidationMakesNoAWSCalls(t *testing.T) {
	cfg := aws.Config{Region: testRegion}

	for _, badRun := range []string{"", "rzm-123", "rzm-0123456789AB", "other-0123456789ab", "rzm-0123456789abc"} {
		if _, err := New(cfg, badRun, testAccount, badRun+"-bucket", testAWSDir); !errors.Is(err, ErrInvalidArgument) {
			t.Fatalf("expected invalid argument for run %q, got %v", badRun, err)
		}
	}
	for _, badAccount := range []string{"", "12345", "12345678901a", "1234567890123"} {
		if _, err := New(cfg, testRun, badAccount, testBucket, testAWSDir); !errors.Is(err, ErrInvalidArgument) {
			t.Fatalf("expected invalid argument for account %q, got %v", badAccount, err)
		}
	}
	for _, badBucket := range []string{"shared-bucket", "rzm-ffffffffffff-bucket", testRun + "..bad", "UPPER"} {
		if _, err := New(cfg, testRun, testAccount, badBucket, testAWSDir); !errors.Is(err, ErrInvalidArgument) {
			t.Fatalf("expected invalid argument for bucket %q, got %v", badBucket, err)
		}
	}
	for _, badDir := range []string{"", "   ", "dir\x00bad"} {
		if _, err := New(cfg, testRun, testAccount, testBucket, badDir); !errors.Is(err, ErrInvalidArgument) {
			t.Fatalf("expected invalid argument for awsDir %q, got %v", badDir, err)
		}
	}
	if _, err := NewWithOptions(cfg, testRun, testAccount, testBucket, testAWSDir, WithArchitecture("mips")); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("expected invalid argument for mips architecture, got %v", err)
	}
	if goArch, err := ValidateArchitecture("x86_64"); err != nil || goArch != "amd64" {
		t.Fatalf("expected x86_64 -> amd64, got %q err=%v", goArch, err)
	}
	if _, err := NewWithOptions(cfg, testRun, testAccount, testBucket, testAWSDir, WithLambdaTimeout(0)); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("expected invalid argument for zero lambda timeout, got %v", err)
	}
	for _, badAttempts := range []int{0, -1} {
		if _, err := NewWithOptions(cfg, testRun, testAccount, testBucket, testAWSDir, WithRevocationVerifyConfig(badAttempts, 0, time.Second)); !errors.Is(err, ErrInvalidArgument) {
			t.Fatalf("expected invalid argument for max attempts %d, got %v", badAttempts, err)
		}
	}
	if _, err := NewWithOptions(cfg, testRun, testAccount, testBucket, testAWSDir, WithRevocationVerifyConfig(1, -time.Millisecond, time.Second)); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("expected invalid argument for negative delay, got %v", err)
	}
	for _, badTimeout := range []time.Duration{0, -time.Second} {
		if _, err := NewWithOptions(cfg, testRun, testAccount, testBucket, testAWSDir, WithRevocationVerifyConfig(1, 0, badTimeout)); !errors.Is(err, ErrInvalidArgument) {
			t.Fatalf("expected invalid argument for revocation timeout %v, got %v", badTimeout, err)
		}
	}

	defaultIdent, err := New(cfg, testRun, testAccount, testBucket, testAWSDir)
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	if defaultIdent.StackName() != testRun+"-identity" {
		t.Fatalf("unexpected stack name: %q", defaultIdent.StackName())
	}

	env := NewSyntheticEnv(testRun, testAccount, testRegion)
	ident := newTestIdentity(t, env)
	if ident.StackName() != testRun+"-identity" {
		t.Fatalf("unexpected stack name: %q", ident.StackName())
	}
	if _, ok := ident.Outputs(); ok {
		t.Fatal("expected no outputs before Create")
	}
	if len(env.CFNCreateCalls) != 0 || len(env.S3Objects) != 0 {
		t.Fatal("constructor must not issue AWS calls")
	}
}

func TestCreateValidatesVaults(t *testing.T) {
	ctx := context.Background()
	env := NewSyntheticEnv(testRun, testAccount, testRegion)
	ident := newTestIdentity(t, env)

	for _, badVaults := range [][]string{nil, {}, {"only-one"}, {"dup", "dup"}, {"ok", "bad space"}} {
		if err := ident.Create(ctx, badVaults); !errors.Is(err, ErrInvalidArgument) {
			t.Fatalf("expected invalid argument for vaults %v, got %v", badVaults, err)
		}
	}
}

func TestFullMatrixSharedVaultTagsAndCleanClose(t *testing.T) {
	ctx := context.Background()
	env := NewSyntheticEnv(testRun, testAccount, testRegion)
	ident := newTestIdentity(t, env)

	if err := ident.Create(ctx, []string{"vault-0", "vault-1", "vault-2"}); err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	outputs, ok := ident.Outputs()
	if !ok {
		t.Fatal("expected outputs after Create")
	}
	if outputs.RunID != testRun || outputs.AuthorizerFunctionName != testRun+"-authorizer" || outputs.AlwaysAllowFunctionName != testRun+"-authorizer-always-allow" {
		t.Fatalf("unexpected stack outputs: %+v", outputs)
	}
	if len(env.CFNCreateCalls) != 1 || env.CFNCreateCalls[0].Name != testRun+"-identity" {
		t.Fatalf("unexpected CFN create calls: %+v", env.CFNCreateCalls)
	}
	if len(env.CFNCreateCalls[0].Capabilities) != 1 || env.CFNCreateCalls[0].Capabilities[0] != cfntypes.CapabilityCapabilityNamedIam {
		t.Fatalf("unexpected CFN capabilities: %+v", env.CFNCreateCalls[0].Capabilities)
	}
	if len(env.CFNCreateCalls[0].Tags) != 1 || aws.ToString(env.CFNCreateCalls[0].Tags[0].Key) != "RunId" || aws.ToString(env.CFNCreateCalls[0].Tags[0].Value) != testRun {
		t.Fatalf("unexpected CFN tags: %+v", env.CFNCreateCalls[0].Tags)
	}
	if env.S3Objects[S3ObjectKey{testBucket, ident.NormalZipKey()}].Tagging != "RunId="+testRun {
		t.Fatal("normal zip missing RunId tag")
	}
	if env.S3Objects[S3ObjectKey{testBucket, ident.AlwaysAllowZipKey()}].Tagging != "RunId="+testRun {
		t.Fatal("always-allow zip missing RunId tag")
	}
	boundaryTags := env.IAMPolicyTags[outputs.AuthorizerBoundaryARN]
	if len(boundaryTags) != 1 || aws.ToString(boundaryTags[0].Key) != "RunId" || aws.ToString(boundaryTags[0].Value) != testRun {
		t.Fatalf("unexpected boundary tags: %+v", boundaryTags)
	}

	for _, vault := range []string{"vault-0", "vault-1", "vault-2"} {
		for _, op := range []string{"search", "read"} {
			if err := ident.Authorize(ctx, "u1", vault, op); err != nil {
				t.Fatalf("u1 %s %s denied: %v", op, vault, err)
			}
		}
	}
	for _, op := range []string{"search", "read"} {
		if err := ident.Authorize(ctx, "u2", "vault-0", op); err != nil {
			t.Fatalf("u2 %s vault-0 denied: %v", op, err)
		}
		for _, denied := range []string{"vault-1", "vault-2"} {
			if err := ident.Authorize(ctx, "u2", denied, op); !errors.Is(err, ErrPermission) {
				t.Fatalf("expected u2 %s %s denied, got %v", op, denied, err)
			}
		}
		if err := ident.Authorize(ctx, "u3", "vault-1", op); err != nil {
			t.Fatalf("u3 %s vault-1 denied: %v", op, err)
		}
		for _, denied := range []string{"vault-0", "vault-2"} {
			if err := ident.Authorize(ctx, "u3", denied, op); !errors.Is(err, ErrPermission) {
				t.Fatalf("expected u3 %s %s denied, got %v", op, denied, err)
			}
		}
	}

	if err := ident.Authorize(ctx, "u1", "vault-0", "write"); !errors.Is(err, ErrPermission) {
		t.Fatalf("expected write denied, got %v", err)
	}
	if err := ident.Authorize(ctx, "u4", "vault-0", "read"); !errors.Is(err, ErrPermission) {
		t.Fatalf("expected u4 denied, got %v", err)
	}
	if err := ident.Authorize(ctx, "u1", "vault-missing", "search"); !errors.Is(err, ErrPermission) {
		t.Fatalf("expected missing vault denied, got %v", err)
	}

	if len(env.LambdaInvocations) == 0 {
		t.Fatal("expected Lambda invocations")
	}
	for _, inv := range env.LambdaInvocations {
		var parsed map[string]any
		if err := json.Unmarshal(inv.Payload, &parsed); err != nil {
			t.Fatalf("unmarshal lambda payload: %v", err)
		}
		if len(parsed) != 4 {
			t.Fatalf("expected 4 opaque fields in lambda payload, got %+v", parsed)
		}
		for _, k := range []string{"principal", "action", "resource", "correlation_id"} {
			if _, ok := parsed[k]; !ok {
				t.Fatalf("missing key %q in lambda payload", k)
			}
		}
		if strings.Contains(fmt.Sprint(parsed["principal"]), ".") {
			t.Fatalf("principal must not look like JWT: %v", parsed["principal"])
		}
	}

	if err := ident.Close(ctx); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if len(env.CFNDeleteCalls) != 1 || env.CFNDeleteCalls[0] != testRun+"-identity" {
		t.Fatalf("unexpected CFN delete calls: %+v", env.CFNDeleteCalls)
	}
	if len(env.S3Objects) != 0 {
		t.Fatalf("expected S3 objects deleted, remaining: %+v", env.S3Objects)
	}
	if err := ident.Authorize(ctx, "u1", "vault-0", "read"); !errors.Is(err, ErrPermission) {
		t.Fatalf("expected Authorize after Close denied, got %v", err)
	}
	if err := ident.Close(ctx); err != nil {
		t.Fatalf("idempotent second Close failed: %v", err)
	}
}

func TestTokenBindingAndFailClosedFaults(t *testing.T) {
	ctx := context.Background()
	env := NewSyntheticEnv(testRun, testAccount, testRegion)
	ident := newTestIdentity(t, env)
	if err := ident.Create(ctx, []string{"vault-0", "vault-1"}); err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	u1Principal := ident.subjects["u1"].principalID
	u2Principal := ident.subjects["u2"].principalID
	u2Sub := ident.subjects["u2"].cognitoSub

	avpFaults := []struct {
		name string
		hook func(*verifiedpermissions.IsAuthorizedWithTokenInput) (*verifiedpermissions.IsAuthorizedWithTokenOutput, error, bool)
	}{
		{"wrong subject principal", func(_ *verifiedpermissions.IsAuthorizedWithTokenInput) (*verifiedpermissions.IsAuthorizedWithTokenOutput, error, bool) {
			return &verifiedpermissions.IsAuthorizedWithTokenOutput{
				Decision:            avptypes.DecisionAllow,
				DeterminingPolicies: []avptypes.DeterminingPolicyItem{{PolicyId: aws.String("pol-1")}},
				Principal:           &avptypes.EntityIdentifier{EntityType: aws.String(EntityTypeUser), EntityId: aws.String(u1Principal)},
			}, nil, true
		}},
		{"wrong Cognito user pool", func(_ *verifiedpermissions.IsAuthorizedWithTokenInput) (*verifiedpermissions.IsAuthorizedWithTokenOutput, error, bool) {
			return &verifiedpermissions.IsAuthorizedWithTokenOutput{
				Decision:            avptypes.DecisionAllow,
				DeterminingPolicies: []avptypes.DeterminingPolicyItem{{PolicyId: aws.String("pol-1")}},
				Principal:           &avptypes.EntityIdentifier{EntityType: aws.String(EntityTypeUser), EntityId: aws.String("us-east-1_OtherPool|" + u2Sub)},
			}, nil, true
		}},
		{"missing principal", func(_ *verifiedpermissions.IsAuthorizedWithTokenInput) (*verifiedpermissions.IsAuthorizedWithTokenOutput, error, bool) {
			return &verifiedpermissions.IsAuthorizedWithTokenOutput{
				Decision:            avptypes.DecisionAllow,
				DeterminingPolicies: []avptypes.DeterminingPolicyItem{{PolicyId: aws.String("pol-1")}},
			}, nil, true
		}},
		{"empty determiningPolicies", func(_ *verifiedpermissions.IsAuthorizedWithTokenInput) (*verifiedpermissions.IsAuthorizedWithTokenOutput, error, bool) {
			return &verifiedpermissions.IsAuthorizedWithTokenOutput{
				Decision:  avptypes.DecisionAllow,
				Principal: &avptypes.EntityIdentifier{EntityType: aws.String(EntityTypeUser), EntityId: aws.String(u2Principal)},
			}, nil, true
		}},
		{"evaluation errors on allow", func(_ *verifiedpermissions.IsAuthorizedWithTokenInput) (*verifiedpermissions.IsAuthorizedWithTokenOutput, error, bool) {
			return &verifiedpermissions.IsAuthorizedWithTokenOutput{
				Decision:            avptypes.DecisionAllow,
				DeterminingPolicies: []avptypes.DeterminingPolicyItem{{PolicyId: aws.String("pol-1")}},
				Errors:              []avptypes.EvaluationErrorItem{{ErrorDescription: aws.String("partial error")}},
				Principal:           &avptypes.EntityIdentifier{EntityType: aws.String(EntityTypeUser), EntityId: aws.String(u2Principal)},
			}, nil, true
		}},
		{"AVP read timeout", func(_ *verifiedpermissions.IsAuthorizedWithTokenInput) (*verifiedpermissions.IsAuthorizedWithTokenOutput, error, bool) {
			return nil, context.DeadlineExceeded, true
		}},
	}
	for _, tc := range avpFaults {
		t.Run(tc.name, func(t *testing.T) {
			env.AVPTokenHook = tc.hook
			if err := ident.Authorize(ctx, "u2", "vault-0", "read"); !errors.Is(err, ErrPermission) {
				t.Fatalf("expected permission error for %s, got %v", tc.name, err)
			}
		})
	}
	env.AVPTokenHook = nil

	t.Run("expired access token", func(t *testing.T) {
		ident.subjects["u2"].accessToken = secretToken{value: MakeSyntheticJWT(nil, map[string]any{
			"sub": u2Sub, "iss": "https://cognito-idp." + testRegion + ".amazonaws.com/" + env.UserPoolID,
			"client_id": "syntheticclientid123456", "token_use": "access", "username": testRun + "-u2",
			"exp": time.Now().Unix() - 10,
		})}
		if err := ident.Authorize(ctx, "u2", "vault-0", "read"); !errors.Is(err, ErrPermission) {
			t.Fatalf("expected permission error for expired token, got %v", err)
		}
	})
	t.Run("id token rejected as access token", func(t *testing.T) {
		ident.subjects["u2"].accessToken = secretToken{value: MakeSyntheticJWT(nil, map[string]any{
			"sub": u2Sub, "iss": "https://cognito-idp." + testRegion + ".amazonaws.com/" + env.UserPoolID,
			"client_id": "syntheticclientid123456", "token_use": "id", "username": testRun + "-u2",
			"exp": time.Now().Unix() + 3600,
		})}
		if err := ident.Authorize(ctx, "u2", "vault-0", "read"); !errors.Is(err, ErrPermission) {
			t.Fatalf("expected permission error for id token, got %v", err)
		}
	})

	lambdaFaults := []struct {
		name string
		hook func(string, []byte) (*lambda.InvokeOutput, error, bool)
	}{
		{"malformed JSON", func(_ string, _ []byte) (*lambda.InvokeOutput, error, bool) {
			return &lambda.InvokeOutput{StatusCode: 200, Payload: []byte("not-json")}, nil, true
		}},
		{"oversized reply", func(_ string, _ []byte) (*lambda.InvokeOutput, error, bool) {
			return &lambda.InvokeOutput{StatusCode: 200, Payload: bytes.Repeat([]byte(" "), MaxLambdaReplyBytes+10)}, nil, true
		}},
		{"extra field", func(_ string, p []byte) (*lambda.InvokeOutput, error, bool) {
			return makeAllowReply(p, true, map[string]any{"extra": 1}), nil, true
		}},
		{"duplicate allow key", func(_ string, p []byte) (*lambda.InvokeOutput, error, bool) {
			var req authorizerRequest
			_ = json.Unmarshal(p, &req)
			dup := fmt.Sprintf(`{"principal":%q,"action":"read","resource":"vault-0","correlation_id":%q,"allow":false,"allow":true}`, req.Principal, req.CorrelationID)
			return &lambda.InvokeOutput{StatusCode: 200, Payload: []byte(dup)}, nil, true
		}},
		{"non-boolean allow", func(_ string, p []byte) (*lambda.InvokeOutput, error, bool) {
			return makeAllowReply(p, "true", nil), nil, true
		}},
		{"correlation mismatch", func(_ string, p []byte) (*lambda.InvokeOutput, error, bool) {
			return makeAllowReply(p, true, map[string]any{"correlation_id": "wrong"}), nil, true
		}},
		{"resource mismatch", func(_ string, p []byte) (*lambda.InvokeOutput, error, bool) {
			return makeAllowReply(p, true, map[string]any{"resource": "vault-1"}), nil, true
		}},
		{"function error", func(_ string, _ []byte) (*lambda.InvokeOutput, error, bool) {
			return &lambda.InvokeOutput{StatusCode: 200, FunctionError: aws.String("Unhandled"), Payload: []byte("{}")}, nil, true
		}},
		{"HTTP 500", func(_ string, _ []byte) (*lambda.InvokeOutput, error, bool) {
			return &lambda.InvokeOutput{StatusCode: 500, Payload: []byte("{}")}, nil, true
		}},
		{"timeout", func(_ string, _ []byte) (*lambda.InvokeOutput, error, bool) {
			return nil, context.DeadlineExceeded, true
		}},
		{"service error", func(_ string, _ []byte) (*lambda.InvokeOutput, error, bool) {
			return nil, &SyntheticAPIError{Code: "ServiceException", Message: "throttle"}, true
		}},
	}
	for _, tc := range lambdaFaults {
		t.Run("lambda/"+tc.name, func(t *testing.T) {
			env.LambdaInvokeHook = tc.hook
			if err := ident.Authorize(ctx, "u1", "vault-0", "read"); !errors.Is(err, ErrPermission) {
				t.Fatalf("expected permission error for lambda fault %s, got %v", tc.name, err)
			}
		})
	}
}

func TestPartialRecoveryOwnershipAndSecretNonLeakage(t *testing.T) {
	ctx := context.Background()

	t.Run("partial Cognito create failure recovers on retry", func(t *testing.T) {
		env := NewSyntheticEnv(testRun, testAccount, testRegion)
		ident := newTestIdentity(t, env)
		calls := 0
		env.CognitoCreateUserHook = func(_ *cognitoidentityprovider.AdminCreateUserInput) (*cognitoidentityprovider.AdminCreateUserOutput, error, bool) {
			calls++
			if calls == 2 {
				return nil, &SyntheticAPIError{Code: "TooManyRequestsException", Message: "throttled"}, true
			}
			return nil, nil, false
		}
		if err := ident.Create(ctx, []string{"vault-0", "vault-1"}); err == nil {
			t.Fatal("expected throttled AdminCreateUser error")
		}
		if _, ok := ident.Outputs(); ok {
			t.Fatal("expected no outputs after partial create failure")
		}
		if err := ident.Authorize(ctx, "u1", "vault-0", "read"); !errors.Is(err, ErrPermission) {
			t.Fatalf("expected authorize denied before ready, got %v", err)
		}
		env.CognitoCreateUserHook = nil
		if err := ident.Create(ctx, []string{"vault-0", "vault-1"}); err != nil {
			t.Fatalf("retry Create failed: %v", err)
		}
		for _, tc := range [][3]string{{"u1", "vault-0", "read"}, {"u2", "vault-0", "search"}, {"u3", "vault-1", "read"}} {
			if err := ident.Authorize(ctx, tc[0], tc[1], tc[2]); err != nil {
				t.Fatalf("authorize %v after recovery failed: %v", tc, err)
			}
		}
	})

	t.Run("partial create rollback recovery and crash close", func(t *testing.T) {
		env := NewSyntheticEnv(testRun, testAccount, testRegion)
		env.FailNextCreateStack = true
		ident := newTestIdentity(t, env)

		err := ident.Create(ctx, []string{"vault-0", "vault-1"})
		if err == nil || !strings.Contains(err.Error(), "Simulated policy store quota error") {
			t.Fatalf("expected rollback failure summary, got %v", err)
		}
		if _, ok := ident.Outputs(); ok {
			t.Fatal("expected no outputs on failed create")
		}

		if err := ident.Create(ctx, []string{"vault-0", "vault-1"}); err != nil {
			t.Fatalf("recovery Create failed: %v", err)
		}
		if len(env.CFNDeleteCalls) != 1 || env.CFNDeleteCalls[0] != testRun+"-identity" {
			t.Fatalf("expected rolled-back stack deleted before recreate, got %+v", env.CFNDeleteCalls)
		}

		recovery := newTestIdentity(t, env)
		if err := recovery.Close(ctx); err != nil {
			t.Fatalf("crash-recovery Close failed: %v", err)
		}
		if len(env.S3Objects) != 0 || len(env.CFNDeleteCalls) != 2 {
			t.Fatalf("unexpected crash recovery state: s3=%d cfnDeletes=%v", len(env.S3Objects), env.CFNDeleteCalls)
		}
	})

	t.Run("no deletion after stack ownership changes", func(t *testing.T) {
		env := NewSyntheticEnv(testRun, testAccount, testRegion)
		ident := newTestIdentity(t, env)
		if err := ident.Create(ctx, []string{"vault-0", "vault-1"}); err != nil {
			t.Fatalf("Create failed: %v", err)
		}
		stack := env.Stacks[testRun+"-identity"]
		stack.Tags = []cfntypes.Tag{{Key: aws.String("RunId"), Value: aws.String("other")}}
		stack.Status = cfntypes.StackStatusRollbackComplete

		err := ident.Close(ctx)
		if err == nil || !strings.Contains(err.Error(), "RunId") {
			t.Fatalf("expected RunId mismatch error, got %v", err)
		}
		if len(env.CFNDeleteCalls) != 0 || len(env.S3DeleteCalls) != 0 {
			t.Fatal("must not delete stack or S3 objects after ownership mismatch")
		}
	})

	t.Run("close refuses account mismatch and surfaces delete failed", func(t *testing.T) {
		env := NewSyntheticEnv(testRun, testAccount, testRegion)
		ident := newTestIdentity(t, env)
		if err := ident.Create(ctx, []string{"vault-0", "vault-1"}); err != nil {
			t.Fatalf("Create failed: %v", err)
		}
		env.AccountID = "999988887777"
		err := ident.Close(ctx)
		if err == nil || !strings.Contains(err.Error(), "account mismatch") {
			t.Fatalf("expected account mismatch error, got %v", err)
		}
		if len(env.CFNDeleteCalls) != 0 || len(env.S3Objects) != 2 {
			t.Fatal("account mismatch must block deletion")
		}

		env.AccountID = testAccount
		env.FailNextDeleteStack = true
		err = ident.Close(ctx)
		if err == nil || !strings.Contains(err.Error(), "Simulated deletion protection failure") {
			t.Fatalf("expected delete failure reason, got %v", err)
		}
	})

	t.Run("no generated secrets leak across outputs probes cfn lambda or errors", func(t *testing.T) {
		env := NewSyntheticEnv(testRun, testAccount, testRegion)
		ident := newTestIdentity(t, env)
		if err := ident.Create(ctx, []string{"vault-0", "vault-1"}); err != nil {
			t.Fatalf("Create failed: %v", err)
		}
		outputs, _ := ident.Outputs()
		report, err := ident.RunProbes(ctx)
		if err != nil {
			t.Fatalf("RunProbes failed: %v", err)
		}
		var errTexts []string
		for _, fn := range []func() error{
			func() error { return ident.Authorize(ctx, "u2", "vault-1", "read") },
			func() error { return ident.Authorize(ctx, "u1", "vault-0", "write") },
		} {
			if err := fn(); err != nil {
				errTexts = append(errTexts, err.Error())
			}
		}
		if err := ident.Revoke(ctx, "u2"); err != nil {
			t.Fatalf("Revoke failed: %v", err)
		}
		if err := ident.Authorize(ctx, "u2", "vault-0", "read"); err != nil {
			errTexts = append(errTexts, err.Error())
		}

		outJSON, _ := json.Marshal(outputs)
		repJSON, _ := json.Marshal(report)
		cfnJSON, _ := json.Marshal(env.CFNCreateCalls)
		var lambdaPayloads []string
		for _, inv := range env.LambdaInvocations {
			lambdaPayloads = append(lambdaPayloads, string(inv.Payload))
		}
		combined := strings.Join([]string{
			string(outJSON),
			ident.String(),
			fmt.Sprintf("%#v", ident.subjects["u1"]),
			string(repJSON),
			string(cfnJSON),
			strings.Join(lambdaPayloads, "\n"),
			strings.Join(errTexts, "\n"),
		}, "\n")
		if len(env.RecordedSecrets) < 6 {
			t.Fatalf("expected at least 6 recorded secrets, got %d", len(env.RecordedSecrets))
		}
		for secret := range env.RecordedSecrets {
			if strings.Contains(combined, secret) {
				t.Fatalf("secret leaked into surface output")
			}
		}
	})
}

func TestSyntheticLambdaProtocolMatchesAuthorizerContract(t *testing.T) {
	ctx := context.Background()
	env := NewSyntheticEnv(testRun, testAccount, testRegion)
	lam := &syntheticLambda{env: env}

	badPayloads := []string{
		``,
		`{}`,
		`{"principal":"us-east-1_abc|u1","action":"search","resource":"v0","correlation_id":"c1","access_token":"jwt.secret.val"}`,
		`{"principal":"eyJhbGciOiJSUzI1NiJ9.eyJzdWIiOiJ1MSJ9.sig","action":"search","resource":"v0","correlation_id":"c1"}`,
		`{"principal":"us-east-1_abc","action":"search","resource":"v0","correlation_id":"c1"}`,
		`{"principal":"us-east-1_abc|u1|extra","action":"search","resource":"v0","correlation_id":"c1"}`,
		`{"principal":"us-east-1_abc|u1","action":"write","resource":"v0","correlation_id":"c1"}`,
		`{"principal":"us-east-1_abc|u1","action":"search","resource":"vault with space","correlation_id":"c1"}`,
		`{"principal":"us-east-1_abc|u1","action":"search","resource":"v0","correlation_id":""}`,
		`{"principal":"us-east-1_abc|u1","action":"search","resource":"v0","correlation_id":"c1"} {"extra":1}`,
		`{"principal":"us-east-1_abc|u1","action":"search","resource":"` + strings.Repeat("a", 129) + `","correlation_id":"c1"}`,
		strings.Repeat(" ", MaxLambdaReplyBytes+1),
	}
	for _, raw := range badPayloads {
		out, err := lam.Invoke(ctx, &lambda.InvokeInput{
			FunctionName: aws.String(testRun + "-authorizer"),
			Payload:      []byte(raw),
		})
		if err != nil {
			t.Fatalf("unexpected invoke transport err: %v", err)
		}
		if aws.ToString(out.FunctionError) == "" {
			t.Fatalf("expected FunctionError for invalid payload %q", raw)
		}
	}
}

func TestCloudFormationTemplateInvariants(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(testAWSDir, "identity-stack.yaml"))
	if err != nil {
		t.Fatalf("read identity-stack.yaml: %v", err)
	}
	text := string(raw)

	for _, required := range []string{
		`AllowedPattern: "^rzm-[0-9a-f]{12}$"`,
		"DeletionProtection: INACTIVE",
		"Mode: DISABLED",
		"Mode: STRICT",
		"GenerateSecret: false",
		"AccessTokenValidity: 120",
		"IdTokenValidity: 120",
		"ALLOW_ADMIN_USER_PASSWORD_AUTH",
		"PrincipalEntityType: RhizomeCloud::User",
		"Runtime: provided.al2023",
		"Handler: bootstrap",
		"PermissionsBoundary: !Ref AuthorizerBoundaryPolicy",
		"aws:SourceAccount: !Ref AWS::AccountId",
		"verifiedpermissions:IsAuthorized",
		`UserPoolName: !Sub "${RunId}-user-pool"`,
		`ClientName: !Sub "${RunId}-user-pool-client"`,
		`Description: !Sub "${RunId}-policy-store"`,
		`ManagedPolicyName: !Sub "${RunId}-authorizer-boundary"`,
		`RoleName: !Sub "${RunId}-authorizer-role"`,
		`FunctionName: !Sub "${RunId}-authorizer"`,
		`FunctionName: !Sub "${RunId}-authorizer-always-allow"`,
		`LogGroupName: !Sub "${RunId}-authorizer-logs"`,
		`LogGroupName: !Sub "${RunId}-authorizer-always-allow-logs"`,
	} {
		if !strings.Contains(text, required) {
			t.Fatalf("identity-stack.yaml missing required snippet %q", required)
		}
	}
	for _, forbidden := range []string{
		"verifiedpermissions:IsAuthorizedWithToken",
		"verifiedpermissions:CreatePolicy",
		"verifiedpermissions:DeletePolicy",
		"s3:GetObject",
		"kms:Decrypt",
		"secretsmanager:",
		"cognito-idp:",
		"Password:",
	} {
		if strings.Contains(text, forbidden) {
			t.Fatalf("identity-stack.yaml contains forbidden snippet %q", forbidden)
		}
	}
	if strings.Contains(strings.ReplaceAll(text, "AccessToken: minutes", ""), "AccessToken:") {
		t.Fatal("identity-stack.yaml contains forbidden AccessToken field")
	}

	reCedar := regexp.MustCompile(`CedarJson:\s*\|\n((?:[ ]{10}.*\n)+)`)
	match := reCedar.FindStringSubmatch(text)
	if match == nil {
		t.Fatal("CedarJson block missing from identity-stack.yaml")
	}
	var schema map[string]map[string]map[string]any
	if err := json.Unmarshal([]byte(match[1]), &schema); err != nil {
		t.Fatalf("parse CedarJson: %v", err)
	}
	rc := schema["RhizomeCloud"]
	if _, ok := rc["entityTypes"]["User"]; !ok {
		t.Fatal("CedarJson missing User entity")
	}
	if _, ok := rc["entityTypes"]["Vault"]; !ok {
		t.Fatal("CedarJson missing Vault entity")
	}
	if len(rc["actions"]) != 2 || rc["actions"]["search"] == nil || rc["actions"]["read"] == nil {
		t.Fatalf("unexpected CedarJson actions: %+v", rc["actions"])
	}

	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse identity-stack.yaml AST: %v", err)
	}
	root := doc.Content[0]
	resources := yamlMapValue(t, root, "Resources")
	outputsNode := yamlMapValue(t, root, "Outputs")

	userPoolProps := yamlMapValue(t, yamlMapValue(t, resources, "UserPool"), "Properties")
	if yamlMapValue(t, userPoolProps, "DeletionProtection").Value != "INACTIVE" {
		t.Fatal("UserPool DeletionProtection must be INACTIVE")
	}
	clientProps := yamlMapValue(t, yamlMapValue(t, resources, "UserPoolClient"), "Properties")
	if yamlMapValue(t, clientProps, "AccessTokenValidity").Value != "120" || yamlMapValue(t, clientProps, "IdTokenValidity").Value != "120" {
		t.Fatal("UserPoolClient token validities must be 120")
	}
	for _, resName := range []string{"PolicyStore", "AuthorizerRole", "AuthorizerFunction", "AlwaysAllowFunction", "AuthorizerLogGroup", "AlwaysAllowLogGroup"} {
		props := yamlMapValue(t, yamlMapValue(t, resources, resName), "Properties")
		tagsNode := yamlMapValue(t, props, "Tags")
		found := false
		for _, item := range tagsNode.Content {
			k := yamlMapValue(t, item, "Key")
			v := yamlMapValue(t, item, "Value")
			if k.Value == "RunId" && v.Tag == "!Ref" && v.Value == "RunId" {
				found = true
			}
		}
		if !found {
			t.Fatalf("resource %s missing RunId tag", resName)
		}
	}
	for _, outKey := range stackOutputKeys {
		if yamlMapValue(t, outputsNode, outKey) == nil {
			t.Fatalf("Outputs missing %s", outKey)
		}
	}
}

func yamlMapValue(t *testing.T, mapping *yaml.Node, key string) *yaml.Node {
	t.Helper()
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		t.Fatalf("expected mapping node while looking up %q", key)
	}
	for idx := 0; idx+1 < len(mapping.Content); idx += 2 {
		if mapping.Content[idx].Value == key {
			return mapping.Content[idx+1]
		}
	}
	t.Fatalf("key %q not found in YAML mapping", key)
	return nil
}

func TestRealGoAuthorizerZipBuildsValidARM64LambdaArchives(t *testing.T) {
	ctx := context.Background()
	normalZip, err := BuildAuthorizerZip(ctx, testAWSDir, false, "arm64")
	if err != nil {
		t.Fatalf("BuildAuthorizerZip(normal) failed: %v", err)
	}
	alwaysZip, err := BuildAuthorizerZip(ctx, testAWSDir, true, "arm64")
	if err != nil {
		t.Fatalf("BuildAuthorizerZip(always_allow) failed: %v", err)
	}
	if bytes.Equal(normalZip, alwaysZip) {
		t.Fatal("normal and always_allow archives must differ")
	}
	for _, archive := range [][]byte{normalZip, alwaysZip} {
		zr, err := zip.NewReader(bytes.NewReader(archive), int64(len(archive)))
		if err != nil {
			t.Fatalf("open zip: %v", err)
		}
		if len(zr.File) != 1 || zr.File[0].Name != "bootstrap" {
			t.Fatalf("expected single bootstrap entry, got %d", len(zr.File))
		}
		if (zr.File[0].ExternalAttrs>>16)&0o777 != 0o755 {
			t.Fatalf("expected mode 0755, got %o", (zr.File[0].ExternalAttrs>>16)&0o777)
		}
		rc, err := zr.File[0].Open()
		if err != nil {
			t.Fatalf("open bootstrap: %v", err)
		}
		var elf bytes.Buffer
		_, _ = elf.ReadFrom(rc)
		_ = rc.Close()
		raw := elf.Bytes()
		if len(raw) < 20 || !bytes.Equal(raw[:4], []byte{0x7f, 'E', 'L', 'F'}) {
			t.Fatal("bootstrap binary is not ELF")
		}
		if binary.LittleEndian.Uint16(raw[18:20]) != 183 {
			t.Fatalf("expected ARM64 e_machine=183, got %d", binary.LittleEndian.Uint16(raw[18:20]))
		}
	}
}

func TestInFlightCloseDuringAuthorizeFailsClosed(t *testing.T) {
	ctx := context.Background()
	env := NewSyntheticEnv(testRun, testAccount, testRegion)
	ident := newTestIdentity(t, env)
	if err := ident.Create(ctx, []string{"vault-0", "vault-1"}); err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	u1Principal := ident.subjects["u1"].principalID
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	env.AVPTokenHook = func(_ *verifiedpermissions.IsAuthorizedWithTokenInput) (*verifiedpermissions.IsAuthorizedWithTokenOutput, error, bool) {
		once.Do(func() { close(entered) })
		<-release
		return &verifiedpermissions.IsAuthorizedWithTokenOutput{
			Decision:            avptypes.DecisionAllow,
			DeterminingPolicies: []avptypes.DeterminingPolicyItem{{PolicyId: aws.String("pol-1")}},
			Principal:           &avptypes.EntityIdentifier{EntityType: aws.String(EntityTypeUser), EntityId: aws.String(u1Principal)},
		}, nil, true
	}

	errCh := make(chan error, 1)
	go func() {
		errCh <- ident.Authorize(ctx, "u1", "vault-0", "search")
	}()
	<-entered
	if err := ident.Close(ctx); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	close(release)
	if err := <-errCh; !errors.Is(err, ErrPermission) {
		t.Fatalf("expected permission error on in-flight close, got %v", err)
	}
}
