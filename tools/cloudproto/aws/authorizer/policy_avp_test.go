//go:build !cloudproto_always_allow

package main

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/verifiedpermissions"
	"github.com/aws/aws-sdk-go-v2/service/verifiedpermissions/types"
)

type fakeAVPClient struct {
	out   *verifiedpermissions.IsAuthorizedOutput
	err   error
	input *verifiedpermissions.IsAuthorizedInput
}

func (f *fakeAVPClient) IsAuthorized(_ context.Context, params *verifiedpermissions.IsAuthorizedInput, _ ...func(*verifiedpermissions.Options)) (*verifiedpermissions.IsAuthorizedOutput, error) {
	f.input = params
	return f.out, f.err
}

func TestAVPEvaluatorAllowAndFailClosedCases(t *testing.T) {
	req := Request{
		Principal:     "us-east-1_TestPool|user-sub-1",
		Action:        "search",
		Resource:      "vault-alpha",
		CorrelationID: "abc123",
	}

	t.Run("allow requires determining policy and zero errors", func(t *testing.T) {
		client := &fakeAVPClient{
			out: &verifiedpermissions.IsAuthorizedOutput{
				Decision: types.DecisionAllow,
				DeterminingPolicies: []types.DeterminingPolicyItem{
					{PolicyId: aws.String("pol-1")},
				},
			},
		}
		eval, err := newAVPEvaluator(client, "PS1234567890", defaultPrincipalEntityType, defaultActionType, defaultResourceEntityType)
		if err != nil {
			t.Fatalf("newAVPEvaluator error: %v", err)
		}
		allow, err := eval.Decide(context.Background(), req)
		if err != nil {
			t.Fatalf("Decide error: %v", err)
		}
		if !allow {
			t.Fatalf("expected allow=true")
		}
		if aws.ToString(client.input.PolicyStoreId) != "PS1234567890" ||
			aws.ToString(client.input.Principal.EntityType) != "RhizomeCloud::User" ||
			aws.ToString(client.input.Principal.EntityId) != req.Principal ||
			aws.ToString(client.input.Action.ActionType) != "RhizomeCloud::Action" ||
			aws.ToString(client.input.Action.ActionId) != req.Action ||
			aws.ToString(client.input.Resource.EntityType) != "RhizomeCloud::Vault" ||
			aws.ToString(client.input.Resource.EntityId) != req.Resource {
			t.Fatalf("unexpected IsAuthorized input: %+v", client.input)
		}
	})

	t.Run("allow without determining policy fails closed", func(t *testing.T) {
		client := &fakeAVPClient{
			out: &verifiedpermissions.IsAuthorizedOutput{
				Decision: types.DecisionAllow,
			},
		}
		eval, err := newAVPEvaluator(client, "PS1234567890", defaultPrincipalEntityType, defaultActionType, defaultResourceEntityType)
		if err != nil {
			t.Fatalf("newAVPEvaluator error: %v", err)
		}
		allow, err := eval.Decide(context.Background(), req)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if allow {
			t.Fatalf("expected allow=false when determiningPolicies is empty")
		}
	})

	t.Run("allow with evaluation errors fails closed", func(t *testing.T) {
		client := &fakeAVPClient{
			out: &verifiedpermissions.IsAuthorizedOutput{
				Decision: types.DecisionAllow,
				DeterminingPolicies: []types.DeterminingPolicyItem{
					{PolicyId: aws.String("pol-1")},
				},
				Errors: []types.EvaluationErrorItem{
					{ErrorDescription: aws.String("evaluation fault")},
				},
			},
		}
		eval, err := newAVPEvaluator(client, "PS1234567890", defaultPrincipalEntityType, defaultActionType, defaultResourceEntityType)
		if err != nil {
			t.Fatalf("newAVPEvaluator error: %v", err)
		}
		allow, err := eval.Decide(context.Background(), req)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if allow {
			t.Fatalf("expected allow=false when AVP returns errors")
		}
	})

	t.Run("deny returns allow false", func(t *testing.T) {
		client := &fakeAVPClient{
			out: &verifiedpermissions.IsAuthorizedOutput{
				Decision: types.DecisionDeny,
			},
		}
		eval, err := newAVPEvaluator(client, "PS1234567890", defaultPrincipalEntityType, defaultActionType, defaultResourceEntityType)
		if err != nil {
			t.Fatalf("newAVPEvaluator error: %v", err)
		}
		allow, err := eval.Decide(context.Background(), req)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if allow {
			t.Fatalf("expected allow=false on deny")
		}
	})

	t.Run("sdk error fails closed without leaking underlying error details", func(t *testing.T) {
		client := &fakeAVPClient{err: errors.New("upstream secret detail")}
		eval, err := newAVPEvaluator(client, "PS1234567890", defaultPrincipalEntityType, defaultActionType, defaultResourceEntityType)
		if err != nil {
			t.Fatalf("newAVPEvaluator error: %v", err)
		}
		handler := makeHandler(eval)
		raw := json.RawMessage(`{"principal":"us-east-1_TestPool|user-sub-1","action":"read","resource":"vault-alpha","correlation_id":"abc123"}`)
		_, err = handler(context.Background(), raw)
		if err == nil {
			t.Fatalf("expected error on sdk failure")
		}
		if err.Error() != "verified permissions evaluation failed" {
			t.Fatalf("unexpected error string: %q", err.Error())
		}
	})
}

func TestNewAVPEvaluatorRejectsInvalidConfig(t *testing.T) {
	client := &fakeAVPClient{}
	if _, err := newAVPEvaluator(nil, "PS1", defaultPrincipalEntityType, defaultActionType, defaultResourceEntityType); err == nil {
		t.Fatalf("expected error for nil client")
	}
	if _, err := newAVPEvaluator(client, "", defaultPrincipalEntityType, defaultActionType, defaultResourceEntityType); err == nil {
		t.Fatalf("expected error for empty policyStoreID")
	}
	if _, err := newAVPEvaluator(client, "PS1", "Bad Type", defaultActionType, defaultResourceEntityType); err == nil {
		t.Fatalf("expected error for invalid entity type")
	}
}
