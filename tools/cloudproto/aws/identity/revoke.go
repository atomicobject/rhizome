package identity

import (
	"context"
	"errors"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/aws/aws-sdk-go-v2/service/verifiedpermissions"
	avptypes "github.com/aws/aws-sdk-go-v2/service/verifiedpermissions/types"
)

func (i *Identity) ensureReadyForRevocation() error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.state != LifecycleReady || i.outputs == nil {
		return errors.New("identity closed during revocation")
	}
	return nil
}

func (i *Identity) ensureUnexpiredRevocationToken(snapshot authSnapshot) error {
	if err := verifyAccessTokenBinding(
		snapshot.accessToken.value,
		snapshot.userPoolID,
		snapshot.userPoolClientID,
		snapshot.cognitoSub,
		snapshot.username,
		snapshot.expectedRegion,
		i.wallNow(),
	); err != nil {
		return &RevocationProofError{Reason: err.Error()}
	}
	return nil
}

func (i *Identity) probeRevocationLambda(ctx context.Context, snapshot authSnapshot, vault, operation string) (bool, error) {
	allowed, err := i.invokeAuthorizer(ctx, snapshot, vault, operation)
	if err != nil {
		return false, &RevocationProofError{Reason: err.Error()}
	}
	return !allowed, nil
}

func (i *Identity) probeRevocationAVPWithToken(
	ctx context.Context,
	snapshot authSnapshot,
	vault, operation, expectedForbidPolicyID string,
) (bool, string, error) {
	callCtx, cancel := context.WithTimeout(ctx, i.lambdaTimeout)
	defer cancel()

	resp, err := i.clients.avp.IsAuthorizedWithToken(callCtx, &verifiedpermissions.IsAuthorizedWithTokenInput{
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
	if err != nil {
		if isTimeoutError(err) {
			return false, "", &RevocationProofError{Reason: "Verified Permissions token check timed out"}
		}
		return false, "", &RevocationProofError{Reason: "Verified Permissions token check failed"}
	}
	return verifyAVPTokenDenial(resp, snapshot.userPoolID, snapshot.cognitoSub, expectedForbidPolicyID)
}

func (i *Identity) verifyRemoteRevocationDenial(
	ctx context.Context,
	snapshot authSnapshot,
	vault, operation, forbidPolicyID string,
) error {
	if forbidPolicyID == "" {
		return &RevocationProofError{Reason: "missing forbid policy"}
	}

	deadline := i.monotonicNow().Add(i.revocationTimeout)
	lastReason := "remote denial did not converge"

	for attempt := 1; attempt <= i.revocationMaxAttempts; attempt++ {
		if err := i.ensureReadyForRevocation(); err != nil {
			return err
		}
		if err := i.ensureUnexpiredRevocationToken(snapshot); err != nil {
			return err
		}

		lambdaDenied, err := i.probeRevocationLambda(ctx, snapshot, vault, operation)
		if err != nil {
			return err
		}
		if !lambdaDenied {
			lastReason = "authorizer Lambda continued to allow revoked subject"
		} else {
			if err := i.ensureUnexpiredRevocationToken(snapshot); err != nil {
				return err
			}
			avpDenied, avpReason, err := i.probeRevocationAVPWithToken(ctx, snapshot, vault, operation, forbidPolicyID)
			if err != nil {
				return err
			}
			if avpDenied {
				if err := i.ensureUnexpiredRevocationToken(snapshot); err != nil {
					return err
				}
				return i.ensureReadyForRevocation()
			}
			lastReason = avpReason
		}

		if attempt >= i.revocationMaxAttempts {
			break
		}
		remaining := deadline.Sub(i.monotonicNow())
		if remaining <= 0 {
			lastReason += " before convergence deadline"
			break
		}
		waitDur := min(i.revocationDelay, remaining)
		if waitDur > 0 {
			if err := i.sleep(ctx, waitDur); err != nil {
				return &RevocationProofError{Reason: "revocation convergence cancelled"}
			}
		}
	}
	return &RevocationProofError{Reason: lastReason}
}

func (i *Identity) Revoke(ctx context.Context, subject string) error {
	i.mu.Lock()
	if i.state != LifecycleReady || i.outputs == nil {
		i.mu.Unlock()
		return errors.New("identity is not ready")
	}
	binding := i.subjects[subject]
	if binding == nil {
		i.mu.Unlock()
		return invalidArg("unknown subject")
	}
	// Fence locally first so new and in-flight Authorize calls fail closed immediately.
	binding.revoked = true
	binding.generation++
	if binding.accessToken.value != "" {
		binding.revocationToken = binding.accessToken
		binding.accessToken = secretToken{}
	}
	i.mu.Unlock()

	binding.revokeMu.Lock()
	defer binding.revokeMu.Unlock()

	i.mu.Lock()
	if i.state != LifecycleReady || i.outputs == nil || i.subjects[subject] != binding {
		i.mu.Unlock()
		return errors.New("identity closed during revocation")
	}
	policyStoreID := i.outputs.PolicyStoreID
	userPoolID := binding.userPoolID
	userPoolClientID := i.outputs.UserPoolClientID
	cognitoSub := binding.cognitoSub
	principalID := binding.principalID
	username := binding.username
	forbidPolicyID := binding.forbidPolicyID
	permitPolicyIDs := slices.Clone(binding.policyIDs)
	retainedToken := binding.revocationToken
	remoteDenialVerified := binding.remoteDenialVerified
	allowedVaults := slices.Clone(binding.allowedVaults)
	authorizerFunctionName := i.outputs.AuthorizerFunctionName
	expectedRegion := i.expectedRegion(i.outputs.UserPoolARN)
	generation := binding.generation
	i.mu.Unlock()

	if forbidPolicyID == "" {
		stmt, err := BuildForbidStatement(principalID)
		if err != nil {
			return err
		}
		created, err := i.clients.avp.CreatePolicy(ctx, &verifiedpermissions.CreatePolicyInput{
			PolicyStoreId: aws.String(policyStoreID),
			Definition: &avptypes.PolicyDefinitionMemberStatic{
				Value: avptypes.StaticPolicyDefinition{
					Description: aws.String(i.run + "-" + subject + "-revoked"),
					Statement:   aws.String(stmt),
				},
			},
		})
		if err != nil {
			return err
		}
		forbidPolicyID = aws.ToString(created.PolicyId)
		if forbidPolicyID == "" {
			return errors.New("Verified Permissions CreatePolicy omitted forbid policyId")
		}
		i.mu.Lock()
		binding.forbidPolicyID = forbidPolicyID
		i.mu.Unlock()
	}

	for idx, pid := range permitPolicyIDs {
		_, err := i.clients.avp.DeletePolicy(ctx, &verifiedpermissions.DeletePolicyInput{
			PolicyStoreId: aws.String(policyStoreID),
			PolicyId:      aws.String(pid),
		})
		if err != nil && awsErrorCode(err) != "ResourceNotFoundException" {
			i.mu.Lock()
			binding.policyIDs = slices.Clone(permitPolicyIDs[idx:])
			i.mu.Unlock()
			return err
		}
	}
	i.mu.Lock()
	binding.policyIDs = nil
	i.mu.Unlock()

	if _, err := i.clients.cognito.AdminDisableUser(ctx, &cognitoidentityprovider.AdminDisableUserInput{
		UserPoolId: aws.String(userPoolID),
		Username:   aws.String(username),
	}); err != nil {
		return err
	}
	if _, err := i.clients.cognito.AdminUserGlobalSignOut(ctx, &cognitoidentityprovider.AdminUserGlobalSignOutInput{
		UserPoolId: aws.String(userPoolID),
		Username:   aws.String(username),
	}); err != nil {
		return err
	}

	if !remoteDenialVerified {
		if len(allowedVaults) == 0 {
			return &RevocationProofError{Reason: "subject has no previously allowed vault"}
		}
		proofSnapshot := authSnapshot{
			subject:          subject,
			username:         username,
			userPoolID:       userPoolID,
			userPoolClientID: userPoolClientID,
			cognitoSub:       cognitoSub,
			principalID:      principalID,
			accessToken:      retainedToken,
			generation:       generation,
			policyStoreID:    policyStoreID,
			expectedRegion:   expectedRegion,
			functionName:     authorizerFunctionName,
		}
		if err := i.verifyRemoteRevocationDenial(ctx, proofSnapshot, allowedVaults[0], RevocationProofOperation, forbidPolicyID); err != nil {
			return err
		}
		i.mu.Lock()
		defer i.mu.Unlock()
		if i.state != LifecycleReady || i.subjects[subject] != binding {
			return errors.New("identity closed during revocation")
		}
		binding.remoteDenialVerified = true
		binding.revocationToken = secretToken{}
	}
	return nil
}
