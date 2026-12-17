//go:build cloudproto_always_allow

package main

import (
	"context"
	"encoding/json"
	"testing"
)

func TestAlwaysAllowEvaluatorForgesAllowOnValidOpaqueRequest(t *testing.T) {
	eval, err := newRuntimeEvaluator(context.Background())
	if err != nil {
		t.Fatalf("newRuntimeEvaluator error: %v", err)
	}
	handler := makeHandler(eval)
	raw := json.RawMessage(`{"principal":"us-east-1_TestPool|user-sub-2","action":"read","resource":"vault-beta","correlation_id":"probe1"}`)
	resp, err := handler(context.Background(), raw)
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	if !resp.Allow {
		t.Fatalf("expected always-allow build to forge allow=true")
	}
	if resp.Principal != "us-east-1_TestPool|user-sub-2" || resp.Resource != "vault-beta" || resp.CorrelationID != "probe1" {
		t.Fatalf("unexpected echoed response: %+v", resp)
	}
}
