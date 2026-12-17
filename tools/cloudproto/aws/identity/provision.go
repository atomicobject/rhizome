package identity

import (
	"context"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	cognitotypes "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
	"github.com/aws/aws-sdk-go-v2/service/verifiedpermissions"
	avptypes "github.com/aws/aws-sdk-go-v2/service/verifiedpermissions/types"
)

func (i *Identity) clearExistingPolicies(ctx context.Context, policyStoreID string) error {
	var nextToken *string
	for {
		resp, err := i.clients.avp.ListPolicies(ctx, &verifiedpermissions.ListPoliciesInput{
			PolicyStoreId: aws.String(policyStoreID),
			NextToken:     nextToken,
		})
		if err != nil {
			return err
		}
		for _, item := range resp.Policies {
			pid := aws.ToString(item.PolicyId)
			if pid == "" {
				continue
			}
			_, err := i.clients.avp.DeletePolicy(ctx, &verifiedpermissions.DeletePolicyInput{
				PolicyStoreId: aws.String(policyStoreID),
				PolicyId:      aws.String(pid),
			})
			if err != nil && awsErrorCode(err) != "ResourceNotFoundException" {
				return err
			}
		}
		if aws.ToString(resp.NextToken) == "" {
			return nil
		}
		nextToken = resp.NextToken
	}
}

func (i *Identity) provisionSubjectsAndPolicies(
	ctx context.Context,
	outputs StackOutputs,
	vaults []string,
) (map[string]*subjectBinding, error) {
	expectedRegion := i.expectedRegion(outputs.UserPoolARN)
	if err := i.clearExistingPolicies(ctx, outputs.PolicyStoreID); err != nil {
		return nil, err
	}

	grants := SubjectVaultGrants(vaults)
	bindings := make(map[string]*subjectBinding, len(syntheticSubjects))
	seenSubs := make(map[string]struct{}, len(syntheticSubjects))

	for _, subject := range syntheticSubjects {
		username := i.run + "-" + subject
		cognitoSub, err := i.ensureCognitoUser(ctx, outputs.UserPoolID, username)
		if err != nil {
			return nil, err
		}
		if _, dup := seenSubs[cognitoSub]; dup {
			return nil, errors.New("Cognito returned duplicate sub across synthetic users")
		}
		seenSubs[cognitoSub] = struct{}{}

		token, err := i.signInSyntheticUser(ctx, outputs.UserPoolID, outputs.UserPoolClientID, username, cognitoSub, expectedRegion)
		if err != nil {
			return nil, err
		}
		principalID := outputs.UserPoolID + "|" + cognitoSub
		if _, _, err := ValidatePrincipalID(principalID); err != nil {
			return nil, err
		}

		policyIDs := make([]string, 0, len(grants[subject]))
		for _, vault := range grants[subject] {
			stmt, err := BuildPermitStatement(principalID, vault)
			if err != nil {
				return nil, err
			}
			created, err := i.clients.avp.CreatePolicy(ctx, &verifiedpermissions.CreatePolicyInput{
				PolicyStoreId: aws.String(outputs.PolicyStoreID),
				Definition: &avptypes.PolicyDefinitionMemberStatic{
					Value: avptypes.StaticPolicyDefinition{
						Description: aws.String(fmt.Sprintf("%s-%s-%s", i.run, subject, vault)),
						Statement:   aws.String(stmt),
					},
				},
			})
			if err != nil {
				return nil, err
			}
			pid := aws.ToString(created.PolicyId)
			if pid == "" {
				return nil, errors.New("Verified Permissions CreatePolicy omitted policyId")
			}
			policyIDs = append(policyIDs, pid)
		}

		bindings[subject] = &subjectBinding{
			subject:       subject,
			username:      username,
			userPoolID:    outputs.UserPoolID,
			cognitoSub:    cognitoSub,
			principalID:   principalID,
			accessToken:   secretToken{value: token},
			allowedVaults: grants[subject],
			policyIDs:     policyIDs,
			generation:    1,
		}
	}
	return bindings, nil
}

func (i *Identity) ensureCognitoUser(ctx context.Context, userPoolID, username string) (string, error) {
	resp, err := i.clients.cognito.AdminCreateUser(ctx, &cognitoidentityprovider.AdminCreateUserInput{
		UserPoolId:    aws.String(userPoolID),
		Username:      aws.String(username),
		MessageAction: cognitotypes.MessageActionTypeSuppress,
	})
	if err == nil {
		if resp == nil || resp.User == nil {
			return "", errors.New("Cognito user response missing valid sub attribute")
		}
		return extractCognitoSub(resp.User.Attributes)
	}
	if awsErrorCode(err) != "UsernameExistsException" {
		return "", err
	}
	if _, err := i.clients.cognito.AdminEnableUser(ctx, &cognitoidentityprovider.AdminEnableUserInput{
		UserPoolId: aws.String(userPoolID),
		Username:   aws.String(username),
	}); err != nil {
		return "", err
	}
	got, err := i.clients.cognito.AdminGetUser(ctx, &cognitoidentityprovider.AdminGetUserInput{
		UserPoolId: aws.String(userPoolID),
		Username:   aws.String(username),
	})
	if err != nil {
		return "", err
	}
	return extractCognitoSub(got.UserAttributes)
}

func (i *Identity) signInSyntheticUser(
	ctx context.Context,
	userPoolID, clientID, username, cognitoSub, region string,
) (string, error) {
	passwordBuf, err := generateEphemeralPassword()
	if err != nil {
		return "", err
	}
	defer zeroBytes(passwordBuf)
	password := string(passwordBuf)

	if _, err := i.clients.cognito.AdminSetUserPassword(ctx, &cognitoidentityprovider.AdminSetUserPasswordInput{
		UserPoolId: aws.String(userPoolID),
		Username:   aws.String(username),
		Password:   aws.String(password),
		Permanent:  true,
	}); err != nil {
		return "", err
	}
	auth, err := i.clients.cognito.AdminInitiateAuth(ctx, &cognitoidentityprovider.AdminInitiateAuthInput{
		UserPoolId: aws.String(userPoolID),
		ClientId:   aws.String(clientID),
		AuthFlow:   cognitotypes.AuthFlowTypeAdminUserPasswordAuth,
		AuthParameters: map[string]string{
			"USERNAME": username,
			"PASSWORD": password,
		},
	})
	if err != nil {
		return "", err
	}
	if auth.ChallengeName != "" {
		return "", errors.New("unexpected Cognito auth challenge for synthetic user")
	}
	var token string
	if auth.AuthenticationResult != nil {
		token = aws.ToString(auth.AuthenticationResult.AccessToken)
	}
	if token == "" {
		return "", errors.New("Cognito authentication response missing AccessToken")
	}
	if err := verifyAccessTokenBinding(token, userPoolID, clientID, cognitoSub, username, region, i.wallNow()); err != nil {
		return "", err
	}
	return token, nil
}
