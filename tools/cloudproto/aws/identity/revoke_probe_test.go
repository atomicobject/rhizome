package identity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/verifiedpermissions"
	avptypes "github.com/aws/aws-sdk-go-v2/service/verifiedpermissions/types"
)

func countForbidPolicies(env *SyntheticEnv, storeID string) int {
	env.mu.Lock()
	defer env.mu.Unlock()
	count := 0
	for _, stmt := range env.AVPPolicies[storeID] {
		if strings.HasPrefix(stmt, "forbid(") {
			count++
		}
	}
	return count
}

func TestRevokeBlocksUnexpiredJWTAndPreservesSharedVaultPeer(t *testing.T) {
	ctx := context.Background()
	env := NewSyntheticEnv(testRun, testAccount, testRegion)
	ident := newTestIdentity(t, env)
	if err := ident.Create(ctx, []string{"vault-shared", "vault-other"}); err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	outputs, _ := ident.Outputs()

	if err := ident.Authorize(ctx, "u1", "vault-shared", "read"); err != nil {
		t.Fatalf("u1 authorize failed: %v", err)
	}
	if err := ident.Authorize(ctx, "u2", "vault-shared", "read"); err != nil {
		t.Fatalf("u2 authorize failed: %v", err)
	}

	u2Binding := ident.subjects["u2"]
	u2Token := u2Binding.accessToken.value
	u2Principal := u2Binding.principalID
	if u2Token == "" {
		t.Fatal("expected non-empty u2 access token")
	}

	lambdaBefore := len(env.LambdaInvocations)
	avpBefore := len(env.AVPTokenCalls)

	if err := ident.Revoke(ctx, "u2"); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}

	revokeLambdas := env.LambdaInvocations[lambdaBefore:]
	if len(revokeLambdas) != 1 {
		t.Fatalf("expected 1 revocation lambda proof call, got %d", len(revokeLambdas))
	}
	if revokeLambdas[0].FunctionName != outputs.AuthorizerFunctionName {
		t.Fatalf("expected normal authorizer function, got %s", revokeLambdas[0].FunctionName)
	}
	var payload map[string]any
	if err := json.Unmarshal(revokeLambdas[0].Payload, &payload); err != nil {
		t.Fatalf("unmarshal revoke lambda payload: %v", err)
	}
	if len(payload) != 4 || payload["principal"] != u2Principal || payload["action"] != "read" || payload["resource"] != "vault-shared" {
		t.Fatalf("unexpected revoke lambda payload: %+v", payload)
	}
	if strings.Contains(string(revokeLambdas[0].Payload), u2Token) {
		t.Fatal("revocation lambda payload must not include JWT")
	}

	revokeAVP := env.AVPTokenCalls[avpBefore:]
	if len(revokeAVP) != 1 || revokeAVP[0].PolicyStoreID != outputs.PolicyStoreID || revokeAVP[0].AccessToken != u2Token ||
		revokeAVP[0].ActionType != ActionType || revokeAVP[0].ActionID != "read" ||
		revokeAVP[0].ResourceType != EntityTypeVault || revokeAVP[0].ResourceID != "vault-shared" {
		t.Fatalf("unexpected revoke AVP proof call: %+v", revokeAVP)
	}

	if u2Binding.accessToken.value != "" || u2Binding.revocationToken.value != "" || !u2Binding.remoteDenialVerified {
		t.Fatal("expected retained token wiped and remoteDenialVerified true")
	}
	for _, op := range []string{"read", "search"} {
		if err := ident.Authorize(ctx, "u2", "vault-shared", op); !errors.Is(err, ErrPermission) {
			t.Fatalf("expected u2 %s denied after revoke, got %v", op, err)
		}
	}

	avpOut, err := (&syntheticAVP{env: env}).IsAuthorizedWithToken(ctx, &verifiedpermissions.IsAuthorizedWithTokenInput{
		PolicyStoreId: aws.String(outputs.PolicyStoreID),
		AccessToken:   aws.String(u2Token),
		Action:        &avptypes.ActionIdentifier{ActionType: aws.String(ActionType), ActionId: aws.String("read")},
		Resource:      &avptypes.EntityIdentifier{EntityType: aws.String(EntityTypeVault), EntityId: aws.String("vault-shared")},
	})
	if err != nil {
		t.Fatalf("direct AVP check failed: %v", err)
	}
	if avpOut.Decision != avptypes.DecisionDeny || len(avpOut.DeterminingPolicies) != 1 || aws.ToString(avpOut.DeterminingPolicies[0].PolicyId) != u2Binding.forbidPolicyID {
		t.Fatalf("expected explicit forbid DENY, got %+v", avpOut)
	}

	u2User := env.CognitoUsers[CognitoUserKey{outputs.UserPoolID, testRun + "-u2"}]
	if u2User.Enabled || u2User.SignoutCount < 1 {
		t.Fatalf("expected Cognito user disabled and signed out: %+v", u2User)
	}

	if err := ident.Authorize(ctx, "u1", "vault-shared", "search"); err != nil {
		t.Fatalf("shared vault peer u1 search failed: %v", err)
	}
	if err := ident.Authorize(ctx, "u1", "vault-shared", "read"); err != nil {
		t.Fatalf("shared vault peer u1 read failed: %v", err)
	}

	policiesBefore := len(env.AVPPolicies[outputs.PolicyStoreID])
	if err := ident.Revoke(ctx, "u2"); err != nil {
		t.Fatalf("idempotent second Revoke failed: %v", err)
	}
	if len(env.AVPPolicies[outputs.PolicyStoreID]) != policiesBefore {
		t.Fatal("idempotent second Revoke must not create duplicate policies")
	}
}

func TestInFlightRevocationDuringLambdaAndAVPFailsClosed(t *testing.T) {
	ctx := context.Background()

	t.Run("during Lambda", func(t *testing.T) {
		env := NewSyntheticEnv(testRun, testAccount, testRegion)
		ident := newTestIdentity(t, env)
		if err := ident.Create(ctx, []string{"vault-0", "vault-1"}); err != nil {
			t.Fatalf("Create failed: %v", err)
		}
		entered := make(chan struct{})
		release := make(chan struct{})
		var workerPaused atomic.Bool
		var workerAVPCalled atomic.Bool

		env.LambdaInvokeHook = func(_ string, payload []byte) (*lambda.InvokeOutput, error, bool) {
			if workerPaused.CompareAndSwap(false, true) {
				close(entered)
				<-release
				return makeAllowReply(payload, true, nil), nil, true
			}
			return nil, nil, false
		}
		env.AVPTokenHook = func(_ *verifiedpermissions.IsAuthorizedWithTokenInput) (*verifiedpermissions.IsAuthorizedWithTokenOutput, error, bool) {
			// Only the revoke proof should reach AVP; mark if called after release.
			select {
			case <-release:
				workerAVPCalled.Store(true)
			default:
			}
			return nil, nil, false
		}

		errCh := make(chan error, 1)
		go func() { errCh <- ident.Authorize(ctx, "u2", "vault-0", "read") }()
		<-entered
		if err := ident.Revoke(ctx, "u2"); err != nil {
			t.Fatalf("Revoke failed: %v", err)
		}
		close(release)
		if err := <-errCh; !errors.Is(err, ErrPermission) {
			t.Fatalf("expected permission error on in-flight Lambda revoke, got %v", err)
		}
		if workerAVPCalled.Load() {
			t.Fatal("revoked in-flight authorize must not reach AVP")
		}
	})

	t.Run("during AVP token check", func(t *testing.T) {
		env := NewSyntheticEnv(testRun, testAccount, testRegion)
		ident := newTestIdentity(t, env)
		if err := ident.Create(ctx, []string{"vault-0", "vault-1"}); err != nil {
			t.Fatalf("Create failed: %v", err)
		}
		u2Principal := ident.subjects["u2"].principalID
		entered := make(chan struct{})
		release := make(chan struct{})
		var paused atomic.Bool

		env.AVPTokenHook = func(_ *verifiedpermissions.IsAuthorizedWithTokenInput) (*verifiedpermissions.IsAuthorizedWithTokenOutput, error, bool) {
			if paused.CompareAndSwap(false, true) {
				close(entered)
				<-release
				return &verifiedpermissions.IsAuthorizedWithTokenOutput{
					Decision:            avptypes.DecisionAllow,
					DeterminingPolicies: []avptypes.DeterminingPolicyItem{{PolicyId: aws.String("stale-pol")}},
					Principal:           &avptypes.EntityIdentifier{EntityType: aws.String(EntityTypeUser), EntityId: aws.String(u2Principal)},
				}, nil, true
			}
			return nil, nil, false
		}

		errCh := make(chan error, 1)
		go func() { errCh <- ident.Authorize(ctx, "u2", "vault-0", "read") }()
		<-entered
		if err := ident.Revoke(ctx, "u2"); err != nil {
			t.Fatalf("Revoke failed: %v", err)
		}
		close(release)
		if err := <-errCh; !errors.Is(err, ErrPermission) {
			t.Fatalf("expected permission error on in-flight AVP revoke, got %v", err)
		}
	})
}

func TestRevokeConvergesAcrossBoundedRetriesForLambdaAndAVP(t *testing.T) {
	ctx := context.Background()
	env := NewSyntheticEnv(testRun, testAccount, testRegion)
	var sleeps []time.Duration
	ident := newTestIdentity(
		t,
		env,
		WithRevocationVerifyConfig(6, 250*time.Millisecond, 10*time.Second),
		WithClocks(nil, nil, func(_ context.Context, d time.Duration) error {
			sleeps = append(sleeps, d)
			return nil
		}),
	)
	if err := ident.Create(ctx, []string{"vault-shared", "vault-other"}); err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	u2Principal := ident.subjects["u2"].principalID

	lambdaCalls := 0
	avpCalls := 0
	fencedBeforeProbe := false
	env.LambdaInvokeHook = func(_ string, payload []byte) (*lambda.InvokeOutput, error, bool) {
		lambdaCalls++
		if lambdaCalls == 1 {
			fencedBeforeProbe = errors.Is(ident.Authorize(ctx, "u2", "vault-shared", "read"), ErrPermission)
		}
		if lambdaCalls <= 2 {
			return makeAllowReply(payload, true, nil), nil, true
		}
		return nil, nil, false
	}
	env.AVPTokenHook = func(_ *verifiedpermissions.IsAuthorizedWithTokenInput) (*verifiedpermissions.IsAuthorizedWithTokenOutput, error, bool) {
		avpCalls++
		if avpCalls == 1 {
			return &verifiedpermissions.IsAuthorizedWithTokenOutput{
				Decision:            avptypes.DecisionAllow,
				DeterminingPolicies: []avptypes.DeterminingPolicyItem{{PolicyId: aws.String("stale-permit")}},
				Principal:           &avptypes.EntityIdentifier{EntityType: aws.String(EntityTypeUser), EntityId: aws.String(u2Principal)},
			}, nil, true
		}
		if avpCalls == 2 {
			return &verifiedpermissions.IsAuthorizedWithTokenOutput{
				Decision:  avptypes.DecisionDeny,
				Principal: &avptypes.EntityIdentifier{EntityType: aws.String(EntityTypeUser), EntityId: aws.String(u2Principal)},
			}, nil, true
		}
		return nil, nil, false
	}

	if err := ident.Revoke(ctx, "u2"); err != nil {
		t.Fatalf("Revoke failed to converge: %v", err)
	}
	if !fencedBeforeProbe {
		t.Fatal("expected immediate local fence before first remote proof probe")
	}
	if lambdaCalls != 5 || avpCalls != 3 || len(sleeps) != 4 {
		t.Fatalf("unexpected retry counts: lambda=%d avp=%d sleeps=%d", lambdaCalls, avpCalls, len(sleeps))
	}
	for _, d := range sleeps {
		if d != 250*time.Millisecond {
			t.Fatalf("unexpected sleep duration %v", d)
		}
	}
	if !ident.subjects["u2"].remoteDenialVerified || ident.subjects["u2"].revocationToken.value != "" {
		t.Fatal("expected verified flag set and token cleared")
	}
}

func TestRevokeFailsAfterBoundedRetriesAndRecovers(t *testing.T) {
	ctx := context.Background()

	t.Run("normal Lambda persistently allows", func(t *testing.T) {
		env := NewSyntheticEnv(testRun, testAccount, testRegion)
		ident := newTestIdentity(t, env, WithRevocationVerifyConfig(3, 0, 5*time.Second))
		if err := ident.Create(ctx, []string{"vault-0", "vault-1"}); err != nil {
			t.Fatalf("Create failed: %v", err)
		}
		outputs, _ := ident.Outputs()
		env.LambdaInvokeHook = func(_ string, p []byte) (*lambda.InvokeOutput, error, bool) {
			return makeAllowReply(p, true, nil), nil, true
		}

		err := ident.Revoke(ctx, "u2")
		if !errors.Is(err, ErrRevocationProof) || !strings.Contains(err.Error(), "authorizer Lambda continued to allow") {
			t.Fatalf("expected Lambda allow proof error, got %v", err)
		}
		if len(env.LambdaInvocations) != 3 || len(env.AVPTokenCalls) != 0 {
			t.Fatalf("unexpected call counts: lambda=%d avp=%d", len(env.LambdaInvocations), len(env.AVPTokenCalls))
		}
		if err := ident.Authorize(ctx, "u2", "vault-0", "read"); !errors.Is(err, ErrPermission) {
			t.Fatalf("expected local fence active after failed proof, got %v", err)
		}
		if ident.subjects["u2"].revocationToken.value == "" || ident.subjects["u2"].remoteDenialVerified {
			t.Fatal("expected revocation token retained until recovery")
		}

		env.LambdaInvokeHook = nil
		if err := ident.Revoke(ctx, "u2"); err != nil {
			t.Fatalf("retry Revoke failed: %v", err)
		}
		if countForbidPolicies(env, outputs.PolicyStoreID) != 1 || !ident.subjects["u2"].remoteDenialVerified || ident.subjects["u2"].revocationToken.value != "" {
			t.Fatal("expected single forbid policy and cleared token on recovery")
		}
	})

	t.Run("AVP persistently allows", func(t *testing.T) {
		env := NewSyntheticEnv(testRun, testAccount, testRegion)
		ident := newTestIdentity(t, env, WithRevocationVerifyConfig(3, 0, 5*time.Second))
		if err := ident.Create(ctx, []string{"vault-0", "vault-1"}); err != nil {
			t.Fatalf("Create failed: %v", err)
		}
		u2Principal := ident.subjects["u2"].principalID
		env.AVPTokenHook = func(_ *verifiedpermissions.IsAuthorizedWithTokenInput) (*verifiedpermissions.IsAuthorizedWithTokenOutput, error, bool) {
			return &verifiedpermissions.IsAuthorizedWithTokenOutput{
				Decision:            avptypes.DecisionAllow,
				DeterminingPolicies: []avptypes.DeterminingPolicyItem{{PolicyId: aws.String("stale-permit")}},
				Principal:           &avptypes.EntityIdentifier{EntityType: aws.String(EntityTypeUser), EntityId: aws.String(u2Principal)},
			}, nil, true
		}

		err := ident.Revoke(ctx, "u2")
		if !errors.Is(err, ErrRevocationProof) || !strings.Contains(err.Error(), "Verified Permissions continued to allow") {
			t.Fatalf("expected AVP allow proof error, got %v", err)
		}
		if len(env.LambdaInvocations) != 3 || len(env.AVPTokenCalls) != 3 {
			t.Fatalf("unexpected counts: lambda=%d avp=%d", len(env.LambdaInvocations), len(env.AVPTokenCalls))
		}
		env.AVPTokenHook = nil
		if err := ident.Revoke(ctx, "u2"); err != nil {
			t.Fatalf("retry Revoke failed: %v", err)
		}
	})

	t.Run("AVP implicit deny without forbid policy", func(t *testing.T) {
		env := NewSyntheticEnv(testRun, testAccount, testRegion)
		ident := newTestIdentity(t, env, WithRevocationVerifyConfig(3, 0, 5*time.Second))
		if err := ident.Create(ctx, []string{"vault-0", "vault-1"}); err != nil {
			t.Fatalf("Create failed: %v", err)
		}
		u2Principal := ident.subjects["u2"].principalID
		env.AVPTokenHook = func(_ *verifiedpermissions.IsAuthorizedWithTokenInput) (*verifiedpermissions.IsAuthorizedWithTokenOutput, error, bool) {
			return &verifiedpermissions.IsAuthorizedWithTokenOutput{
				Decision:  avptypes.DecisionDeny,
				Principal: &avptypes.EntityIdentifier{EntityType: aws.String(EntityTypeUser), EntityId: aws.String(u2Principal)},
			}, nil, true
		}
		err := ident.Revoke(ctx, "u2")
		if !errors.Is(err, ErrRevocationProof) || !strings.Contains(err.Error(), "did not cite revoke forbid policy") {
			t.Fatalf("expected forbid citation error, got %v", err)
		}
		if len(env.AVPTokenCalls) != 3 {
			t.Fatalf("expected 3 AVP calls, got %d", len(env.AVPTokenCalls))
		}
	})

	t.Run("AVP deny cites unrelated policy id", func(t *testing.T) {
		env := NewSyntheticEnv(testRun, testAccount, testRegion)
		ident := newTestIdentity(t, env, WithRevocationVerifyConfig(2, 0, 5*time.Second))
		if err := ident.Create(ctx, []string{"vault-0", "vault-1"}); err != nil {
			t.Fatalf("Create failed: %v", err)
		}
		u2Principal := ident.subjects["u2"].principalID
		env.AVPTokenHook = func(_ *verifiedpermissions.IsAuthorizedWithTokenInput) (*verifiedpermissions.IsAuthorizedWithTokenOutput, error, bool) {
			return &verifiedpermissions.IsAuthorizedWithTokenOutput{
				Decision:            avptypes.DecisionDeny,
				DeterminingPolicies: []avptypes.DeterminingPolicyItem{{PolicyId: aws.String("pol-unrelated")}},
				Principal:           &avptypes.EntityIdentifier{EntityType: aws.String(EntityTypeUser), EntityId: aws.String(u2Principal)},
			}, nil, true
		}
		err := ident.Revoke(ctx, "u2")
		if !errors.Is(err, ErrRevocationProof) || !strings.Contains(err.Error(), "did not cite revoke forbid policy") {
			t.Fatalf("expected forbid citation error, got %v", err)
		}
		if len(env.AVPTokenCalls) != 2 {
			t.Fatalf("expected 2 AVP calls, got %d", len(env.AVPTokenCalls))
		}
	})

	t.Run("convergence deadline exceeded before max attempts", func(t *testing.T) {
		env := NewSyntheticEnv(testRun, testAccount, testRegion)
		base := time.Unix(100, 0)
		ticks := []time.Time{base, base.Add(400 * time.Millisecond), base.Add(1200 * time.Millisecond)}
		idx := 0
		sleeps := 0
		ident := newTestIdentity(
			t,
			env,
			WithRevocationVerifyConfig(10, 500*time.Millisecond, time.Second),
			WithClocks(
				nil,
				func() time.Time {
					v := ticks[idx]
					if idx+1 < len(ticks) {
						idx++
					}
					return v
				},
				func(_ context.Context, _ time.Duration) error {
					sleeps++
					return nil
				},
			),
		)
		if err := ident.Create(ctx, []string{"vault-0", "vault-1"}); err != nil {
			t.Fatalf("Create failed: %v", err)
		}
		env.LambdaInvokeHook = func(_ string, p []byte) (*lambda.InvokeOutput, error, bool) {
			return makeAllowReply(p, true, nil), nil, true
		}
		err := ident.Revoke(ctx, "u2")
		if !errors.Is(err, ErrRevocationProof) || !strings.Contains(err.Error(), "before convergence deadline") {
			t.Fatalf("expected convergence deadline error, got %v", err)
		}
		if len(env.LambdaInvocations) != 2 || sleeps != 1 {
			t.Fatalf("unexpected attempts/sleeps: lambda=%d sleeps=%d", len(env.LambdaInvocations), sleeps)
		}
	})
}

func TestRevokeFailsImmediatelyOnExpiredTokenErrorTimeoutAndIndeterminate(t *testing.T) {
	ctx := context.Background()

	t.Run("retained token already expired before revoke", func(t *testing.T) {
		env := NewSyntheticEnv(testRun, testAccount, testRegion)
		ident := newTestIdentity(t, env)
		if err := ident.Create(ctx, []string{"vault-0", "vault-1"}); err != nil {
			t.Fatalf("Create failed: %v", err)
		}
		outputs, _ := ident.Outputs()
		u2 := ident.subjects["u2"]
		u2.accessToken = secretToken{value: MakeSyntheticJWT(nil, map[string]any{
			"sub": u2.cognitoSub, "iss": "https://cognito-idp." + testRegion + ".amazonaws.com/" + env.UserPoolID,
			"client_id": outputs.UserPoolClientID, "token_use": "access", "username": u2.username,
			"exp": time.Now().Unix() - 5,
		})}
		err := ident.Revoke(ctx, "u2")
		if !errors.Is(err, ErrRevocationProof) || !strings.Contains(err.Error(), "access token expired") {
			t.Fatalf("expected expired token proof error, got %v", err)
		}
		if len(env.LambdaInvocations) != 0 || len(env.AVPTokenCalls) != 0 {
			t.Fatal("expected zero remote probe calls for already-expired token")
		}
		if err := ident.Authorize(ctx, "u2", "vault-0", "read"); !errors.Is(err, ErrPermission) {
			t.Fatal("expected local fence still active")
		}
		if u2.forbidPolicyID == "" || len(u2.policyIDs) != 0 || env.CognitoUsers[CognitoUserKey{outputs.UserPoolID, u2.username}].Enabled {
			t.Fatal("expected remote policy and Cognito revocation still applied")
		}
	})

	t.Run("retained token expires mid-convergence retry", func(t *testing.T) {
		env := NewSyntheticEnv(testRun, testAccount, testRegion)
		const expTS = int64(2_000_000_000)
		var wallMu sync.Mutex
		wall := time.Now()
		ident := newTestIdentity(t, env, WithClocks(func() time.Time {
			wallMu.Lock()
			defer wallMu.Unlock()
			return wall
		}, nil, nil))
		if err := ident.Create(ctx, []string{"vault-0", "vault-1"}); err != nil {
			t.Fatalf("Create failed: %v", err)
		}
		outputs, _ := ident.Outputs()
		u2 := ident.subjects["u2"]
		u2.accessToken = secretToken{value: MakeSyntheticJWT(nil, map[string]any{
			"sub": u2.cognitoSub, "iss": "https://cognito-idp." + testRegion + ".amazonaws.com/" + env.UserPoolID,
			"client_id": outputs.UserPoolClientID, "token_use": "access", "username": u2.username,
			"exp": expTS,
		})}
		wallMu.Lock()
		wall = time.Unix(expTS-1, 0)
		wallMu.Unlock()
		env.LambdaInvokeHook = func(_ string, p []byte) (*lambda.InvokeOutput, error, bool) {
			wallMu.Lock()
			wall = time.Unix(expTS+1, 0)
			wallMu.Unlock()
			return makeAllowReply(p, true, nil), nil, true
		}
		err := ident.Revoke(ctx, "u2")
		if !errors.Is(err, ErrRevocationProof) || !strings.Contains(err.Error(), "access token expired") {
			t.Fatalf("expected mid-retry expiry error, got %v", err)
		}
		if len(env.LambdaInvocations) != 1 || len(env.AVPTokenCalls) != 0 {
			t.Fatalf("expected immediate failure after 1 lambda call, got lambda=%d avp=%d", len(env.LambdaInvocations), len(env.AVPTokenCalls))
		}
	})

	t.Run("retained token is ID token", func(t *testing.T) {
		env := NewSyntheticEnv(testRun, testAccount, testRegion)
		ident := newTestIdentity(t, env)
		if err := ident.Create(ctx, []string{"vault-0", "vault-1"}); err != nil {
			t.Fatalf("Create failed: %v", err)
		}
		outputs, _ := ident.Outputs()
		u2 := ident.subjects["u2"]
		u2.accessToken = secretToken{value: MakeSyntheticJWT(nil, map[string]any{
			"sub": u2.cognitoSub, "iss": "https://cognito-idp." + testRegion + ".amazonaws.com/" + env.UserPoolID,
			"client_id": outputs.UserPoolClientID, "token_use": "id", "username": u2.username,
			"exp": time.Now().Unix() + 7200,
		})}
		err := ident.Revoke(ctx, "u2")
		if !errors.Is(err, ErrRevocationProof) || !strings.Contains(err.Error(), "not a Cognito access token") {
			t.Fatalf("expected access token type error, got %v", err)
		}
		if len(env.LambdaInvocations) != 0 {
			t.Fatal("expected zero lambda calls")
		}
	})

	lambdaFaults := []struct {
		label   string
		hook    func(string, []byte) (*lambda.InvokeOutput, error, bool)
		wantMsg string
	}{
		{"timeout", func(_ string, _ []byte) (*lambda.InvokeOutput, error, bool) {
			return nil, context.DeadlineExceeded, true
		}, "timed out"},
		{"client error", func(_ string, _ []byte) (*lambda.InvokeOutput, error, bool) {
			return nil, &SyntheticAPIError{Code: "ServiceException", Message: "throttle"}, true
		}, "invocation failed"},
		{"function error", func(_ string, _ []byte) (*lambda.InvokeOutput, error, bool) {
			return &lambda.InvokeOutput{StatusCode: 200, FunctionError: aws.String("Unhandled"), Payload: []byte("{}")}, nil, true
		}, "function error"},
		{"HTTP 500", func(_ string, _ []byte) (*lambda.InvokeOutput, error, bool) {
			return &lambda.InvokeOutput{StatusCode: 500, Payload: []byte("{}")}, nil, true
		}, "function error"},
		{"malformed JSON", func(_ string, _ []byte) (*lambda.InvokeOutput, error, bool) {
			return &lambda.InvokeOutput{StatusCode: 200, Payload: []byte("not-json")}, nil, true
		}, "malformed"},
		{"non-boolean allow", func(_ string, p []byte) (*lambda.InvokeOutput, error, bool) {
			return makeAllowReply(p, "false", nil), nil, true
		}, "boolean"},
		{"correlation mismatch", func(_ string, p []byte) (*lambda.InvokeOutput, error, bool) {
			return makeAllowReply(p, false, map[string]any{"correlation_id": "wrong"}), nil, true
		}, "correlation mismatch"},
	}
	for _, tc := range lambdaFaults {
		t.Run("lambda/"+tc.label, func(t *testing.T) {
			env := NewSyntheticEnv(testRun, testAccount, testRegion)
			ident := newTestIdentity(t, env)
			if err := ident.Create(ctx, []string{"vault-0", "vault-1"}); err != nil {
				t.Fatalf("Create failed: %v", err)
			}
			env.LambdaInvokeHook = tc.hook
			err := ident.Revoke(ctx, "u2")
			if !errors.Is(err, ErrRevocationProof) || !strings.Contains(err.Error(), tc.wantMsg) {
				t.Fatalf("expected %q, got %v", tc.wantMsg, err)
			}
			if len(env.LambdaInvocations) != 1 || len(env.AVPTokenCalls) != 0 {
				t.Fatalf("expected immediate failure without retries, got lambda=%d avp=%d", len(env.LambdaInvocations), len(env.AVPTokenCalls))
			}
		})
	}

	avpFaults := []struct {
		label   string
		makeOut func(u2p, u1p string) (*verifiedpermissions.IsAuthorizedWithTokenOutput, error)
		wantMsg string
	}{
		{"AVP timeout", func(_, _ string) (*verifiedpermissions.IsAuthorizedWithTokenOutput, error) {
			return nil, context.DeadlineExceeded
		}, "timed out"},
		{"AVP ValidationException", func(_, _ string) (*verifiedpermissions.IsAuthorizedWithTokenOutput, error) {
			return nil, &SyntheticAPIError{Code: "ValidationException", Message: "Token is expired"}
		}, "token check failed"},
		{"AVP evaluation errors on DENY", func(p, _ string) (*verifiedpermissions.IsAuthorizedWithTokenOutput, error) {
			return &verifiedpermissions.IsAuthorizedWithTokenOutput{
				Decision: avptypes.DecisionDeny, DeterminingPolicies: []avptypes.DeterminingPolicyItem{{PolicyId: aws.String("pol-forbid")}},
				Errors:    []avptypes.EvaluationErrorItem{{ErrorDescription: aws.String("partial error")}},
				Principal: &avptypes.EntityIdentifier{EntityType: aws.String(EntityTypeUser), EntityId: aws.String(p)},
			}, nil
		}, "evaluation errors"},
		{"AVP missing principal", func(_, _ string) (*verifiedpermissions.IsAuthorizedWithTokenOutput, error) {
			return &verifiedpermissions.IsAuthorizedWithTokenOutput{
				Decision: avptypes.DecisionDeny, DeterminingPolicies: []avptypes.DeterminingPolicyItem{{PolicyId: aws.String("pol-forbid")}},
			}, nil
		}, "missing principal"},
		{"AVP wrong entityType", func(p, _ string) (*verifiedpermissions.IsAuthorizedWithTokenOutput, error) {
			return &verifiedpermissions.IsAuthorizedWithTokenOutput{
				Decision: avptypes.DecisionDeny, DeterminingPolicies: []avptypes.DeterminingPolicyItem{{PolicyId: aws.String("pol-forbid")}},
				Principal: &avptypes.EntityIdentifier{EntityType: aws.String("Other::User"), EntityId: aws.String(p)},
			}, nil
		}, "entityType mismatch"},
		{"AVP wrong subject principal", func(_, u1p string) (*verifiedpermissions.IsAuthorizedWithTokenOutput, error) {
			return &verifiedpermissions.IsAuthorizedWithTokenOutput{
				Decision: avptypes.DecisionDeny, DeterminingPolicies: []avptypes.DeterminingPolicyItem{{PolicyId: aws.String("pol-forbid")}},
				Principal: &avptypes.EntityIdentifier{EntityType: aws.String(EntityTypeUser), EntityId: aws.String(u1p)},
			}, nil
		}, "principal mismatch"},
		{"AVP indeterminate decision", func(p, _ string) (*verifiedpermissions.IsAuthorizedWithTokenOutput, error) {
			return &verifiedpermissions.IsAuthorizedWithTokenOutput{
				Decision:  avptypes.Decision("INDETERMINATE"),
				Principal: &avptypes.EntityIdentifier{EntityType: aws.String(EntityTypeUser), EntityId: aws.String(p)},
			}, nil
		}, "indeterminate decision"},
		{"AVP malformed determiningPolicies", func(p, _ string) (*verifiedpermissions.IsAuthorizedWithTokenOutput, error) {
			return &verifiedpermissions.IsAuthorizedWithTokenOutput{
				Decision:            avptypes.DecisionDeny,
				DeterminingPolicies: []avptypes.DeterminingPolicyItem{{}},
				Principal:           &avptypes.EntityIdentifier{EntityType: aws.String(EntityTypeUser), EntityId: aws.String(p)},
			}, nil
		}, "determiningPolicies malformed"},
		{"AVP nil response", func(_, _ string) (*verifiedpermissions.IsAuthorizedWithTokenOutput, error) {
			return nil, nil
		}, "invalid Verified Permissions response"},
	}
	for _, tc := range avpFaults {
		t.Run("avp/"+tc.label, func(t *testing.T) {
			env := NewSyntheticEnv(testRun, testAccount, testRegion)
			ident := newTestIdentity(t, env)
			if err := ident.Create(ctx, []string{"vault-0", "vault-1"}); err != nil {
				t.Fatalf("Create failed: %v", err)
			}
			u2p := ident.subjects["u2"].principalID
			u1p := ident.subjects["u1"].principalID
			env.AVPTokenHook = func(_ *verifiedpermissions.IsAuthorizedWithTokenInput) (*verifiedpermissions.IsAuthorizedWithTokenOutput, error, bool) {
				out, err := tc.makeOut(u2p, u1p)
				return out, err, true
			}
			err := ident.Revoke(ctx, "u2")
			if !errors.Is(err, ErrRevocationProof) || !strings.Contains(err.Error(), tc.wantMsg) {
				t.Fatalf("expected %q, got %v", tc.wantMsg, err)
			}
			if len(env.LambdaInvocations) != 1 || len(env.AVPTokenCalls) != 1 {
				t.Fatalf("expected immediate failure without retries, got lambda=%d avp=%d", len(env.LambdaInvocations), len(env.AVPTokenCalls))
			}
		})
	}
}

func TestRevokeConcurrentCallsCloseAndRedaction(t *testing.T) {
	ctx := context.Background()

	t.Run("concurrent revoke creates single forbid policy", func(t *testing.T) {
		env := NewSyntheticEnv(testRun, testAccount, testRegion)
		ident := newTestIdentity(t, env)
		if err := ident.Create(ctx, []string{"vault-0", "vault-1"}); err != nil {
			t.Fatalf("Create failed: %v", err)
		}
		outputs, _ := ident.Outputs()
		start := make(chan struct{})
		var wg sync.WaitGroup
		errCh := make(chan error, 2)
		for range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				errCh <- ident.Revoke(ctx, "u2")
			}()
		}
		close(start)
		wg.Wait()
		close(errCh)
		for err := range errCh {
			if err != nil {
				t.Fatalf("concurrent Revoke error: %v", err)
			}
		}
		if countForbidPolicies(env, outputs.PolicyStoreID) != 1 {
			t.Fatal("expected single forbid policy under concurrent revoke")
		}
		if !ident.subjects["u2"].remoteDenialVerified || ident.subjects["u2"].revocationToken.value != "" {
			t.Fatal("expected verified flag and cleared token")
		}
	})

	t.Run("close during revoke stops cleanly and clears token", func(t *testing.T) {
		env := NewSyntheticEnv(testRun, testAccount, testRegion)
		ident := newTestIdentity(t, env)
		if err := ident.Create(ctx, []string{"vault-0", "vault-1"}); err != nil {
			t.Fatalf("Create failed: %v", err)
		}
		u2 := ident.subjects["u2"]
		entered := make(chan struct{})
		release := make(chan struct{})
		var once sync.Once
		env.LambdaInvokeHook = func(_ string, p []byte) (*lambda.InvokeOutput, error, bool) {
			once.Do(func() { close(entered) })
			<-release
			return makeAllowReply(p, true, nil), nil, true
		}

		errCh := make(chan error, 1)
		go func() { errCh <- ident.Revoke(ctx, "u2") }()
		<-entered
		if err := ident.Close(ctx); err != nil {
			t.Fatalf("Close failed: %v", err)
		}
		close(release)
		err := <-errCh
		if err == nil || !strings.Contains(err.Error(), "closed during revocation") {
			t.Fatalf("expected closed during revocation error, got %v", err)
		}
		if u2.accessToken.value != "" || u2.revocationToken.value != "" {
			t.Fatal("expected tokens cleared on close")
		}
	})

	t.Run("revoke never logs or leaks tokens or identifiers", func(t *testing.T) {
		env := NewSyntheticEnv(testRun, testAccount, testRegion)
		ident := newTestIdentity(t, env, WithRevocationVerifyConfig(2, 0, 5*time.Second))
		if err := ident.Create(ctx, []string{"vault-secret-0", "vault-secret-1"}); err != nil {
			t.Fatalf("Create failed: %v", err)
		}
		outputs, _ := ident.Outputs()
		u2 := ident.subjects["u2"]
		u2Token := u2.accessToken.value
		u2Sub := u2.cognitoSub
		u2Principal := u2.principalID
		u2Username := u2.username

		var logBuf bytes.Buffer
		origOut := log.Writer()
		log.SetOutput(&logBuf)
		defer log.SetOutput(origOut)

		sensitive := fmt.Sprintf(
			"token=%s sub=%s principal=%s user=%s pool=%s store=%s run=%s vault=vault-secret-0",
			u2Token, u2Sub, u2Principal, u2Username, outputs.UserPoolID, outputs.PolicyStoreID, testRun,
		)

		var errTexts []string
		if err := ident.Revoke(ctx, "secret-caller-subject-id"); !errors.Is(err, ErrInvalidArgument) {
			t.Fatalf("expected invalid argument, got %v", err)
		} else {
			errTexts = append(errTexts, err.Error(), fmt.Sprintf("%+v", err))
		}

		env.AVPTokenHook = func(_ *verifiedpermissions.IsAuthorizedWithTokenInput) (*verifiedpermissions.IsAuthorizedWithTokenOutput, error, bool) {
			return nil, &SyntheticAPIError{Code: "ValidationException", Message: sensitive}, true
		}
		if err := ident.Revoke(ctx, "u2"); !errors.Is(err, ErrRevocationProof) {
			t.Fatalf("expected revocation proof error, got %v", err)
		} else {
			errTexts = append(errTexts, err.Error(), fmt.Sprintf("%+v", err))
		}

		env.AVPTokenHook = nil
		env.LambdaInvokeHook = func(_ string, _ []byte) (*lambda.InvokeOutput, error, bool) {
			return nil, &SyntheticAPIError{Code: "ServiceException", Message: sensitive}, true
		}
		if err := ident.Revoke(ctx, "u2"); !errors.Is(err, ErrRevocationProof) {
			t.Fatalf("expected revocation proof error, got %v", err)
		} else {
			errTexts = append(errTexts, err.Error(), fmt.Sprintf("%+v", err))
		}

		env.LambdaInvokeHook = nil
		if err := ident.Revoke(ctx, "u2"); err != nil {
			t.Fatalf("retry Revoke failed: %v", err)
		}

		if logBuf.Len() != 0 {
			t.Fatalf("expected zero log output, got %q", logBuf.String())
		}
		combined := strings.Join(errTexts, "\n")
		for _, forbidden := range []string{
			u2Token, u2Sub, u2Principal, u2Username,
			outputs.UserPoolID, outputs.UserPoolClientID, outputs.PolicyStoreID,
			u2.forbidPolicyID, testRun, "vault-secret-0", "secret-caller-subject-id", "u2",
		} {
			if strings.Contains(combined, forbidden) {
				t.Fatalf("forbidden identifier %q leaked in revoke errors", forbidden)
			}
		}
		for secret := range env.RecordedSecrets {
			if strings.Contains(ident.String(), secret) || strings.Contains(fmt.Sprintf("%+v", u2), secret) {
				t.Fatal("secret leaked in formatted identity or binding")
			}
		}
	})

	t.Run("partial DeletePolicy failure keeps local fence and recovers", func(t *testing.T) {
		env := NewSyntheticEnv(testRun, testAccount, testRegion)
		ident := newTestIdentity(t, env)
		if err := ident.Create(ctx, []string{"vault-0", "vault-1"}); err != nil {
			t.Fatalf("Create failed: %v", err)
		}
		outputs, _ := ident.Outputs()
		failOnce := true
		env.AVPDeletePolicyHook = func(_ *verifiedpermissions.DeletePolicyInput) (*verifiedpermissions.DeletePolicyOutput, error, bool) {
			if failOnce {
				failOnce = false
				return nil, &SyntheticAPIError{Code: "InternalServerException", Message: "transient avp failure"}, true
			}
			return nil, nil, false
		}

		if err := ident.Revoke(ctx, "u1"); err == nil {
			t.Fatal("expected DeletePolicy error")
		}
		if err := ident.Authorize(ctx, "u1", "vault-0", "read"); !errors.Is(err, ErrPermission) {
			t.Fatal("expected local fence active after DeletePolicy failure")
		}
		if countForbidPolicies(env, outputs.PolicyStoreID) != 1 {
			t.Fatal("expected 1 forbid policy")
		}

		if err := ident.Revoke(ctx, "u1"); err != nil {
			t.Fatalf("retry Revoke failed: %v", err)
		}
		if countForbidPolicies(env, outputs.PolicyStoreID) != 1 || len(ident.subjects["u1"].policyIDs) != 0 ||
			!ident.subjects["u1"].remoteDenialVerified || ident.subjects["u1"].revocationToken.value != "" ||
			env.CognitoUsers[CognitoUserKey{outputs.UserPoolID, testRun + "-u1"}].Enabled {
			t.Fatal("expected clean recovery on retry revoke")
		}
	})
}

func TestProbesPaginationPeerRevocationAndRegressions(t *testing.T) {
	ctx := context.Background()

	t.Run("probes pass with pagination and after peer revocation", func(t *testing.T) {
		env := NewSyntheticEnv(testRun, testAccount, testRegion)
		env.IAMPageSize = 2
		ident := newTestIdentity(t, env)
		if err := ident.Create(ctx, []string{"vault-0", "vault-1"}); err != nil {
			t.Fatalf("Create failed: %v", err)
		}
		if err := ident.Probes(ctx); err != nil {
			t.Fatalf("Probes failed: %v", err)
		}
		report, ok := ident.LastProbeReport()
		if !ok || !report.Passed || !report.AlwaysAllowInsufficientAccess.AlwaysAllowForgedAllow ||
			!report.AlwaysAllowInsufficientAccess.IssuerBlocked || !report.Denial.Passed || !report.RoleRestrictions.Passed {
			t.Fatalf("unexpected probe report: %+v", report)
		}

		if err := ident.Revoke(ctx, "u2"); err != nil {
			t.Fatalf("Revoke(u2) failed: %v", err)
		}
		reportAfter, err := ident.RunProbes(ctx)
		if err != nil {
			t.Fatalf("RunProbes after revoke failed: %v", err)
		}
		if !reportAfter.Passed || reportAfter.AlwaysAllowInsufficientAccess.Subject != "u3" || !reportAfter.AlwaysAllowInsufficientAccess.RevokedSubjectsBlocked {
			t.Fatalf("unexpected probe report after revoke: %+v", reportAfter)
		}
	})

	for _, badAction := range []string{
		"s3:GetObject",
		"kms:Decrypt",
		"verifiedpermissions:CreatePolicy",
		"verifiedpermissions:IsAuthorizedWithToken",
		"secretsmanager:GetSecretValue",
		"cognito-idp:AdminInitiateAuth",
		"iam:PutRolePolicy",
	} {
		t.Run("escalation/"+badAction, func(t *testing.T) {
			env := NewSyntheticEnv(testRun, testAccount, testRegion)
			ident := newTestIdentity(t, env)
			if err := ident.Create(ctx, []string{"vault-0", "vault-1"}); err != nil {
				t.Fatalf("Create failed: %v", err)
			}
			env.IAMAllowedActionsOverride[badAction] = true
			err := ident.Probes(ctx)
			var probeErr *ProbeFailureError
			if !errors.As(err, &probeErr) || probeErr.Report.RoleRestrictions.Passed {
				t.Fatalf("expected role_restrictions ProbeFailureError for %s, got %v", badAction, err)
			}
		})
	}

	t.Run("missing permissions boundary", func(t *testing.T) {
		env := NewSyntheticEnv(testRun, testAccount, testRegion)
		ident := newTestIdentity(t, env)
		_ = ident.Create(ctx, []string{"vault-0", "vault-1"})
		env.IAMOmitBoundary = true
		var probeErr *ProbeFailureError
		if err := ident.Probes(ctx); !errors.As(err, &probeErr) || probeErr.Report.RoleRestrictions.Passed {
			t.Fatalf("expected boundary failure, got %v", err)
		}
	})

	t.Run("missing SourceAccount condition", func(t *testing.T) {
		env := NewSyntheticEnv(testRun, testAccount, testRegion)
		ident := newTestIdentity(t, env)
		_ = ident.Create(ctx, []string{"vault-0", "vault-1"})
		env.IAMTrustOverride = map[string]any{
			"Version":   "2012-10-17",
			"Statement": []map[string]any{{"Effect": "Allow", "Principal": map[string]any{"Service": "lambda.amazonaws.com"}, "Action": "sts:AssumeRole"}},
		}
		var probeErr *ProbeFailureError
		if err := ident.Probes(ctx); !errors.As(err, &probeErr) || probeErr.Report.RoleRestrictions.Passed {
			t.Fatalf("expected SourceAccount trust failure, got %v", err)
		}
	})

	t.Run("non-vacuous always-allow forgery check", func(t *testing.T) {
		env := NewSyntheticEnv(testRun, testAccount, testRegion)
		ident := newTestIdentity(t, env)
		_ = ident.Create(ctx, []string{"vault-0", "vault-1"})
		env.LambdaInvokeHook = func(fn string, p []byte) (*lambda.InvokeOutput, error, bool) {
			if strings.HasSuffix(fn, "-always-allow") {
				return makeAllowReply(p, false, nil), nil, true
			}
			return nil, nil, false
		}
		var probeErr *ProbeFailureError
		if err := ident.Probes(ctx); !errors.As(err, &probeErr) || probeErr.Report.AlwaysAllowInsufficientAccess.Passed {
			t.Fatalf("expected always-allow non-vacuous failure, got %v", err)
		}
	})

	t.Run("AVP failing to block forged allow", func(t *testing.T) {
		env := NewSyntheticEnv(testRun, testAccount, testRegion)
		ident := newTestIdentity(t, env)
		_ = ident.Create(ctx, []string{"vault-0", "vault-1"})
		u2p := ident.subjects["u2"].principalID
		env.AVPTokenHook = func(_ *verifiedpermissions.IsAuthorizedWithTokenInput) (*verifiedpermissions.IsAuthorizedWithTokenOutput, error, bool) {
			return &verifiedpermissions.IsAuthorizedWithTokenOutput{
				Decision:            avptypes.DecisionAllow,
				DeterminingPolicies: []avptypes.DeterminingPolicyItem{{PolicyId: aws.String("bad-allow")}},
				Principal:           &avptypes.EntityIdentifier{EntityType: aws.String(EntityTypeUser), EntityId: aws.String(u2p)},
			}, nil, true
		}
		var probeErr *ProbeFailureError
		if err := ident.Probes(ctx); !errors.As(err, &probeErr) || probeErr.Report.AlwaysAllowInsufficientAccess.IssuerBlocked {
			t.Fatalf("expected issuer_blocked=false failure, got %v", err)
		}
	})
}
