//go:build !cloudproto_always_allow

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/verifiedpermissions"
	"github.com/aws/aws-sdk-go-v2/service/verifiedpermissions/types"
)

type avpClient interface {
	IsAuthorized(ctx context.Context, params *verifiedpermissions.IsAuthorizedInput, optFns ...func(*verifiedpermissions.Options)) (*verifiedpermissions.IsAuthorizedOutput, error)
}

type avpEvaluator struct {
	client        avpClient
	policyStoreID string
	principalType string
	actionType    string
	resourceType  string
}

func newRuntimeEvaluator(ctx context.Context) (evaluator, error) {
	storeID := strings.TrimSpace(os.Getenv("POLICY_STORE_ID"))
	if !validIdentifier(storeID, "") {
		return nil, errors.New("POLICY_STORE_ID must be a valid opaque identifier")
	}
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		return nil, fmt.Errorf("load aws config: %w", err)
	}
	return newAVPEvaluator(
		verifiedpermissions.NewFromConfig(cfg),
		storeID,
		envOrDefault("PRINCIPAL_ENTITY_TYPE", defaultPrincipalEntityType),
		envOrDefault("ACTION_TYPE", defaultActionType),
		envOrDefault("RESOURCE_ENTITY_TYPE", defaultResourceEntityType),
	)
}

func newAVPEvaluator(client avpClient, policyStoreID, principalType, actionType, resourceType string) (*avpEvaluator, error) {
	if client == nil {
		return nil, errors.New("verified permissions client is required")
	}
	if !validIdentifier(policyStoreID, "") {
		return nil, errors.New("policyStoreID is invalid")
	}
	if !validCedarType(principalType) || !validCedarType(actionType) || !validCedarType(resourceType) {
		return nil, errors.New("entity or action type is invalid")
	}
	return &avpEvaluator{
		client:        client,
		policyStoreID: policyStoreID,
		principalType: principalType,
		actionType:    actionType,
		resourceType:  resourceType,
	}, nil
}

func (e *avpEvaluator) Decide(ctx context.Context, req Request) (bool, error) {
	out, err := e.client.IsAuthorized(ctx, &verifiedpermissions.IsAuthorizedInput{
		PolicyStoreId: aws.String(e.policyStoreID),
		Principal: &types.EntityIdentifier{
			EntityType: aws.String(e.principalType),
			EntityId:   aws.String(req.Principal),
		},
		Action: &types.ActionIdentifier{
			ActionType: aws.String(e.actionType),
			ActionId:   aws.String(req.Action),
		},
		Resource: &types.EntityIdentifier{
			EntityType: aws.String(e.resourceType),
			EntityId:   aws.String(req.Resource),
		},
	})
	if err != nil || out == nil || len(out.Errors) != 0 {
		return false, errors.New("verified permissions evaluation failed")
	}
	for _, policy := range out.DeterminingPolicies {
		if aws.ToString(policy.PolicyId) == "" {
			return false, errors.New("invalid determining policy")
		}
	}
	if out.Decision == types.DecisionDeny {
		return false, nil
	}
	if out.Decision == types.DecisionAllow && len(out.DeterminingPolicies) > 0 {
		return true, nil
	}
	return false, errors.New("indeterminate policy decision")
}

func validCedarType(s string) bool {
	if len(s) == 0 || len(s) > maxFieldBytes {
		return false
	}
	parts := strings.Split(s, "::")
	for _, part := range parts {
		if !validIdentifier(part, "") {
			return false
		}
	}
	return true
}
