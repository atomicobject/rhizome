package identity

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	lambdatypes "github.com/aws/aws-sdk-go-v2/service/lambda/types"
	"github.com/aws/aws-sdk-go-v2/service/verifiedpermissions"
	avptypes "github.com/aws/aws-sdk-go-v2/service/verifiedpermissions/types"
)

type authorizerRequest struct {
	Principal     string `json:"principal"`
	Action        string `json:"action"`
	Resource      string `json:"resource"`
	CorrelationID string `json:"correlation_id"`
}

func randomCorrelationID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

func (i *Identity) expectedRegion(userPoolARN string) string {
	if i.region != "" {
		return i.region
	}
	return regionFromARN(userPoolARN)
}

func (i *Identity) snapshotForAuthorize(subject, functionName string) (authSnapshot, error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.state != LifecycleReady || i.outputs == nil {
		return authSnapshot{}, permErr("identity is not ready")
	}
	binding := i.subjects[subject]
	if binding == nil {
		return authSnapshot{}, permErr("unknown subject")
	}
	if binding.revoked || binding.accessToken.value == "" {
		return authSnapshot{}, permErr("subject access revoked")
	}
	targetFn := functionName
	if targetFn == "" {
		targetFn = i.outputs.AuthorizerFunctionName
	}
	return authSnapshot{
		subject:          binding.subject,
		username:         binding.username,
		userPoolID:       binding.userPoolID,
		userPoolClientID: i.outputs.UserPoolClientID,
		cognitoSub:       binding.cognitoSub,
		principalID:      binding.principalID,
		accessToken:      binding.accessToken,
		generation:       binding.generation,
		policyStoreID:    i.outputs.PolicyStoreID,
		expectedRegion:   i.expectedRegion(i.outputs.UserPoolARN),
		functionName:     targetFn,
	}, nil
}

func (i *Identity) checkFence(snapshot authSnapshot) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.state != LifecycleReady {
		return permErr("identity closed during authorization")
	}
	binding := i.subjects[snapshot.subject]
	if binding == nil ||
		binding.revoked ||
		binding.generation != snapshot.generation ||
		binding.principalID != snapshot.principalID ||
		binding.accessToken.value != snapshot.accessToken.value {
		return permErr("subject revoked or generation invalidated in flight")
	}
	return nil
}

func (i *Identity) invokeAuthorizer(ctx context.Context, snapshot authSnapshot, vault, operation string) (bool, error) {
	corrID, err := randomCorrelationID()
	if err != nil {
		return false, permErr("authorizer correlation generation failed")
	}
	payload, err := json.Marshal(authorizerRequest{
		Principal:     snapshot.principalID,
		Action:        operation,
		Resource:      vault,
		CorrelationID: corrID,
	})
	if err != nil {
		return false, permErr("authorizer payload serialization failed")
	}

	callCtx, cancel := context.WithTimeout(ctx, i.lambdaTimeout)
	defer cancel()

	resp, err := i.clients.lambda.Invoke(callCtx, &lambda.InvokeInput{
		FunctionName:   aws.String(snapshot.functionName),
		InvocationType: lambdatypes.InvocationTypeRequestResponse,
		Payload:        payload,
	})
	if err != nil {
		if isTimeoutError(err) {
			return false, permErr("authorizer Lambda invocation timed out")
		}
		return false, permErr("authorizer Lambda invocation failed")
	}
	if resp == nil {
		return false, permErr("authorizer Lambda returned malformed response")
	}
	if resp.StatusCode != 200 || aws.ToString(resp.FunctionError) != "" {
		return false, permErr("authorizer Lambda returned function error")
	}
	if len(resp.Payload) == 0 {
		return false, permErr("authorizer Lambda returned empty payload")
	}
	return parseAndVerifyLambdaReply(resp.Payload, snapshot.principalID, operation, vault, corrID)
}

func (i *Identity) authorizeWithToken(
	ctx context.Context,
	snapshot authSnapshot,
	vault, operation string,
) (*verifiedpermissions.IsAuthorizedWithTokenOutput, error) {
	return i.clients.avp.IsAuthorizedWithToken(ctx, &verifiedpermissions.IsAuthorizedWithTokenInput{
		PolicyStoreId: aws.String(snapshot.policyStoreID),
		AccessToken:   aws.String(snapshot.accessToken.value),
		Action: &avptypes.ActionIdentifier{
			ActionType: aws.String(ActionType),
			ActionId:   aws.String(operation),
		},
		Resource: &avptypes.EntityIdentifier{
			EntityType: aws.String(EntityTypeVault),
			EntityId:   aws.String(vault),
		},
	})
}

func (i *Identity) checkAVPWithToken(ctx context.Context, snapshot authSnapshot, vault, operation string) error {
	callCtx, cancel := context.WithTimeout(ctx, i.lambdaTimeout)
	defer cancel()

	resp, err := i.authorizeWithToken(callCtx, snapshot, vault, operation)
	if err != nil {
		return permErr("Verified Permissions token authorization failed")
	}
	return verifyAVPTokenDecision(resp, snapshot.userPoolID, snapshot.cognitoSub)
}

func (i *Identity) authorizeWithFunction(ctx context.Context, functionName, subject, vault, operation string) error {
	if !ValidateOperation(operation) {
		return permErr("unsupported operation")
	}
	if !vaultIDRe.MatchString(vault) {
		return permErr("invalid vault identifier")
	}

	snapshot, err := i.snapshotForAuthorize(subject, functionName)
	if err != nil {
		return err
	}
	if err := verifyAccessTokenBinding(
		snapshot.accessToken.value,
		snapshot.userPoolID,
		snapshot.userPoolClientID,
		snapshot.cognitoSub,
		snapshot.username,
		snapshot.expectedRegion,
		i.wallNow(),
	); err != nil {
		return err
	}

	allowed, err := i.invokeAuthorizer(ctx, snapshot, vault, operation)
	if err != nil {
		return err
	}
	if err := i.checkFence(snapshot); err != nil {
		return err
	}
	if !allowed {
		return permErr("authorizer Lambda denied request")
	}

	if err := i.checkAVPWithToken(ctx, snapshot, vault, operation); err != nil {
		return err
	}
	return i.checkFence(snapshot)
}

func (i *Identity) Authorize(ctx context.Context, subject, vault, operation string) error {
	return i.authorizeWithFunction(ctx, "", subject, vault, operation)
}
