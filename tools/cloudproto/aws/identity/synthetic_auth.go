package identity

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	cognitotypes "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider/types"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/verifiedpermissions"
	avptypes "github.com/aws/aws-sdk-go-v2/service/verifiedpermissions/types"
)

type syntheticCognito struct{ env *SyntheticEnv }

func (c *syntheticCognito) AdminCreateUser(_ context.Context, in *cognitoidentityprovider.AdminCreateUserInput, _ ...func(*cognitoidentityprovider.Options)) (*cognitoidentityprovider.AdminCreateUserOutput, error) {
	c.env.mu.Lock()
	hook := c.env.CognitoCreateUserHook
	c.env.mu.Unlock()
	if hook != nil {
		if out, err, handled := hook(in); handled {
			return out, err
		}
	}
	c.env.mu.Lock()
	defer c.env.mu.Unlock()
	key := CognitoUserKey{PoolID: aws.ToString(in.UserPoolId), Username: aws.ToString(in.Username)}
	if _, exists := c.env.CognitoUsers[key]; exists {
		return nil, &SyntheticAPIError{Code: "UsernameExistsException", Message: "User already exists"}
	}
	sub := randomSyntheticUUID()
	c.env.CognitoUsers[key] = &SyntheticCognitoUser{Username: key.Username, Sub: sub, Enabled: true}
	return &cognitoidentityprovider.AdminCreateUserOutput{
		User: &cognitotypes.UserType{
			Username:   aws.String(key.Username),
			Attributes: []cognitotypes.AttributeType{{Name: aws.String("sub"), Value: aws.String(sub)}},
		},
	}, nil
}

func (c *syntheticCognito) AdminEnableUser(_ context.Context, in *cognitoidentityprovider.AdminEnableUserInput, _ ...func(*cognitoidentityprovider.Options)) (*cognitoidentityprovider.AdminEnableUserOutput, error) {
	c.env.mu.Lock()
	defer c.env.mu.Unlock()
	key := CognitoUserKey{PoolID: aws.ToString(in.UserPoolId), Username: aws.ToString(in.Username)}
	if u := c.env.CognitoUsers[key]; u != nil {
		u.Enabled = true
	}
	return &cognitoidentityprovider.AdminEnableUserOutput{}, nil
}

func (c *syntheticCognito) AdminGetUser(_ context.Context, in *cognitoidentityprovider.AdminGetUserInput, _ ...func(*cognitoidentityprovider.Options)) (*cognitoidentityprovider.AdminGetUserOutput, error) {
	c.env.mu.Lock()
	defer c.env.mu.Unlock()
	key := CognitoUserKey{PoolID: aws.ToString(in.UserPoolId), Username: aws.ToString(in.Username)}
	u := c.env.CognitoUsers[key]
	if u == nil {
		return nil, &SyntheticAPIError{Code: "UserNotFoundException", Message: "User does not exist"}
	}
	return &cognitoidentityprovider.AdminGetUserOutput{
		Username:       aws.String(u.Username),
		Enabled:        u.Enabled,
		UserAttributes: []cognitotypes.AttributeType{{Name: aws.String("sub"), Value: aws.String(u.Sub)}},
	}, nil
}

func passwordConforms(p string) bool {
	if len(p) < 16 {
		return false
	}
	var up, low, dig, sym bool
	for _, r := range p {
		switch {
		case unicode.IsUpper(r):
			up = true
		case unicode.IsLower(r):
			low = true
		case unicode.IsDigit(r):
			dig = true
		default:
			sym = true
		}
	}
	return up && low && dig && sym
}

func (c *syntheticCognito) AdminSetUserPassword(_ context.Context, in *cognitoidentityprovider.AdminSetUserPasswordInput, _ ...func(*cognitoidentityprovider.Options)) (*cognitoidentityprovider.AdminSetUserPasswordOutput, error) {
	pw := aws.ToString(in.Password)
	if !passwordConforms(pw) {
		return nil, &SyntheticAPIError{Code: "InvalidPasswordException", Message: "Password does not conform to policy"}
	}
	c.env.mu.Lock()
	defer c.env.mu.Unlock()
	c.env.RecordedSecrets[pw] = struct{}{}
	key := CognitoUserKey{PoolID: aws.ToString(in.UserPoolId), Username: aws.ToString(in.Username)}
	u := c.env.CognitoUsers[key]
	if u == nil {
		return nil, &SyntheticAPIError{Code: "UserNotFoundException", Message: "User does not exist"}
	}
	u.Password = pw
	return &cognitoidentityprovider.AdminSetUserPasswordOutput{}, nil
}

func (c *syntheticCognito) AdminInitiateAuth(_ context.Context, in *cognitoidentityprovider.AdminInitiateAuthInput, _ ...func(*cognitoidentityprovider.Options)) (*cognitoidentityprovider.AdminInitiateAuthOutput, error) {
	c.env.mu.Lock()
	poolID := aws.ToString(in.UserPoolId)
	clientID := aws.ToString(in.ClientId)
	username := in.AuthParameters["USERNAME"]
	password := in.AuthParameters["PASSWORD"]
	c.env.RecordedSecrets[password] = struct{}{}
	u := c.env.CognitoUsers[CognitoUserKey{PoolID: poolID, Username: username}]
	hook := c.env.TokenClaimsHook
	region := c.env.Region
	if u == nil || !u.Enabled || u.Password != password {
		c.env.mu.Unlock()
		return nil, &SyntheticAPIError{Code: "NotAuthorizedException", Message: "Incorrect username or password"}
	}
	claims := map[string]any{
		"sub":       u.Sub,
		"iss":       fmt.Sprintf("https://cognito-idp.%s.amazonaws.com/%s", region, poolID),
		"client_id": clientID,
		"token_use": "access",
		"username":  username,
		"exp":       time.Now().Unix() + 7200,
	}
	c.env.mu.Unlock()
	if hook != nil {
		claims = hook(username, claims)
	}
	token := MakeSyntheticJWT(nil, claims)
	c.env.mu.Lock()
	c.env.RecordedSecrets[token] = struct{}{}
	c.env.mu.Unlock()
	return &cognitoidentityprovider.AdminInitiateAuthOutput{
		AuthenticationResult: &cognitotypes.AuthenticationResultType{
			AccessToken: aws.String(token),
			TokenType:   aws.String("Bearer"),
			ExpiresIn:   7200,
		},
	}, nil
}

func (c *syntheticCognito) AdminDisableUser(_ context.Context, in *cognitoidentityprovider.AdminDisableUserInput, _ ...func(*cognitoidentityprovider.Options)) (*cognitoidentityprovider.AdminDisableUserOutput, error) {
	c.env.mu.Lock()
	defer c.env.mu.Unlock()
	if u := c.env.CognitoUsers[CognitoUserKey{PoolID: aws.ToString(in.UserPoolId), Username: aws.ToString(in.Username)}]; u != nil {
		u.Enabled = false
	}
	return &cognitoidentityprovider.AdminDisableUserOutput{}, nil
}

func (c *syntheticCognito) AdminUserGlobalSignOut(_ context.Context, in *cognitoidentityprovider.AdminUserGlobalSignOutInput, _ ...func(*cognitoidentityprovider.Options)) (*cognitoidentityprovider.AdminUserGlobalSignOutOutput, error) {
	c.env.mu.Lock()
	defer c.env.mu.Unlock()
	if u := c.env.CognitoUsers[CognitoUserKey{PoolID: aws.ToString(in.UserPoolId), Username: aws.ToString(in.Username)}]; u != nil {
		u.SignoutCount++
	}
	return &cognitoidentityprovider.AdminUserGlobalSignOutOutput{}, nil
}

type syntheticAVP struct{ env *SyntheticEnv }

func (a *syntheticAVP) ListPolicies(_ context.Context, in *verifiedpermissions.ListPoliciesInput, _ ...func(*verifiedpermissions.Options)) (*verifiedpermissions.ListPoliciesOutput, error) {
	a.env.mu.Lock()
	defer a.env.mu.Unlock()
	storeID := aws.ToString(in.PolicyStoreId)
	items := make([]avptypes.PolicyItem, 0, len(a.env.AVPPolicies[storeID]))
	for pid := range a.env.AVPPolicies[storeID] {
		items = append(items, avptypes.PolicyItem{
			PolicyStoreId: aws.String(storeID),
			PolicyId:      aws.String(pid),
			PolicyType:    avptypes.PolicyTypeStatic,
		})
	}
	return &verifiedpermissions.ListPoliciesOutput{Policies: items}, nil
}

func (a *syntheticAVP) CreatePolicy(_ context.Context, in *verifiedpermissions.CreatePolicyInput, _ ...func(*verifiedpermissions.Options)) (*verifiedpermissions.CreatePolicyOutput, error) {
	def, ok := in.Definition.(*avptypes.PolicyDefinitionMemberStatic)
	if !ok {
		return nil, &SyntheticAPIError{Code: "ValidationException", Message: "Only static policies are supported"}
	}
	stmt := strings.TrimSpace(aws.ToString(def.Value.Statement))
	if !syntheticPermitRe.MatchString(stmt) && !syntheticForbidRe.MatchString(stmt) {
		return nil, &SyntheticAPIError{Code: "ValidationException", Message: "Invalid Cedar policy syntax"}
	}
	a.env.mu.Lock()
	defer a.env.mu.Unlock()
	storeID := aws.ToString(in.PolicyStoreId)
	if a.env.AVPPolicies[storeID] == nil {
		a.env.AVPPolicies[storeID] = make(map[string]string)
	}
	pid := "pol-" + randomHexID(6)
	a.env.AVPPolicies[storeID][pid] = stmt
	return &verifiedpermissions.CreatePolicyOutput{
		PolicyStoreId: aws.String(storeID),
		PolicyId:      aws.String(pid),
		PolicyType:    avptypes.PolicyTypeStatic,
	}, nil
}

func (a *syntheticAVP) DeletePolicy(_ context.Context, in *verifiedpermissions.DeletePolicyInput, _ ...func(*verifiedpermissions.Options)) (*verifiedpermissions.DeletePolicyOutput, error) {
	a.env.mu.Lock()
	hook := a.env.AVPDeletePolicyHook
	a.env.mu.Unlock()
	if hook != nil {
		if out, err, handled := hook(in); handled {
			return out, err
		}
	}
	a.env.mu.Lock()
	defer a.env.mu.Unlock()
	storeID := aws.ToString(in.PolicyStoreId)
	pid := aws.ToString(in.PolicyId)
	if _, ok := a.env.AVPPolicies[storeID][pid]; !ok {
		return nil, &SyntheticAPIError{Code: "ResourceNotFoundException", Message: "Policy not found"}
	}
	delete(a.env.AVPPolicies[storeID], pid)
	return &verifiedpermissions.DeletePolicyOutput{}, nil
}

func (a *syntheticAVP) IsAuthorizedWithToken(_ context.Context, in *verifiedpermissions.IsAuthorizedWithTokenInput, _ ...func(*verifiedpermissions.Options)) (*verifiedpermissions.IsAuthorizedWithTokenOutput, error) {
	call := AVPTokenCall{
		PolicyStoreID: aws.ToString(in.PolicyStoreId),
		AccessToken:   aws.ToString(in.AccessToken),
	}
	if in.Action != nil {
		call.ActionType = aws.ToString(in.Action.ActionType)
		call.ActionID = aws.ToString(in.Action.ActionId)
	}
	if in.Resource != nil {
		call.ResourceType = aws.ToString(in.Resource.EntityType)
		call.ResourceID = aws.ToString(in.Resource.EntityId)
	}
	a.env.mu.Lock()
	a.env.AVPTokenCalls = append(a.env.AVPTokenCalls, call)
	hook := a.env.AVPTokenHook
	a.env.mu.Unlock()
	if hook != nil {
		if out, err, handled := hook(in); handled {
			return out, err
		}
	}

	claims, err := decodeJWTClaims(call.AccessToken)
	if err != nil {
		return nil, &SyntheticAPIError{Code: "ValidationException", Message: "Invalid or expired access token"}
	}
	tokenUse, _ := claims["token_use"].(string)
	expNum, ok := claims["exp"].(json.Number)
	expVal, parseErr := strconv.ParseFloat(expNum.String(), 64)
	if tokenUse != "access" || !ok || parseErr != nil || expVal <= float64(time.Now().UnixNano())/1e9 {
		return nil, &SyntheticAPIError{Code: "ValidationException", Message: "Invalid or expired access token"}
	}
	iss, _ := claims["iss"].(string)
	poolID := iss[strings.LastIndex(iss, "/")+1:]
	sub, _ := claims["sub"].(string)
	principalID := poolID + "|" + sub

	decision, determining := a.env.EvaluateCedar(call.PolicyStoreID, principalID, call.ActionID, call.ResourceID)
	detItems := make([]avptypes.DeterminingPolicyItem, len(determining))
	for idx, pid := range determining {
		detItems[idx] = avptypes.DeterminingPolicyItem{PolicyId: aws.String(pid)}
	}
	return &verifiedpermissions.IsAuthorizedWithTokenOutput{
		Decision:            decision,
		DeterminingPolicies: detItems,
		Errors:              []avptypes.EvaluationErrorItem{},
		Principal:           &avptypes.EntityIdentifier{EntityType: aws.String(EntityTypeUser), EntityId: aws.String(principalID)},
	}, nil
}

type syntheticLambda struct{ env *SyntheticEnv }

func (l *syntheticLambda) Invoke(_ context.Context, in *lambda.InvokeInput, _ ...func(*lambda.Options)) (*lambda.InvokeOutput, error) {
	fnName := aws.ToString(in.FunctionName)
	payloadCopy := slices.Clone(in.Payload)
	l.env.mu.Lock()
	l.env.LambdaInvocations = append(l.env.LambdaInvocations, LambdaInvocation{FunctionName: fnName, Payload: payloadCopy})
	hook := l.env.LambdaInvokeHook
	storeID := l.env.PolicyStoreID
	l.env.mu.Unlock()
	if hook != nil {
		if out, err, handled := hook(fnName, payloadCopy); handled {
			return out, err
		}
	}

	req, err := parseAuthorizerProtocolRequest(payloadCopy)
	if err != nil {
		return &lambda.InvokeOutput{
			StatusCode:    200,
			FunctionError: aws.String("Unhandled"),
			Payload:       []byte(`{"errorMessage":"invalid authorization request"}`),
		}, nil
	}

	allow := false
	if strings.HasSuffix(fnName, "-authorizer-always-allow") {
		allow = true
	} else {
		decision, determining := l.env.EvaluateCedar(storeID, req.Principal, req.Action, req.Resource)
		allow = decision == avptypes.DecisionAllow && len(determining) > 0
	}
	reply, _ := json.Marshal(struct {
		Principal     string `json:"principal"`
		Action        string `json:"action"`
		Resource      string `json:"resource"`
		CorrelationID string `json:"correlation_id"`
		Allow         bool   `json:"allow"`
	}{
		Principal:     req.Principal,
		Action:        req.Action,
		Resource:      req.Resource,
		CorrelationID: req.CorrelationID,
		Allow:         allow,
	})
	return &lambda.InvokeOutput{StatusCode: 200, Payload: reply}, nil
}
