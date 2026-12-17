package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

type stubEvaluator struct {
	allow bool
	err   error
	calls []Request
}

func (s *stubEvaluator) Decide(_ context.Context, req Request) (bool, error) {
	s.calls = append(s.calls, req)
	return s.allow, s.err
}

func TestHandlerRejectsMalformedAndSecretBearingPayloads(t *testing.T) {
	eval := &stubEvaluator{allow: true}
	handler := makeHandler(eval)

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
		`{"principal":"us-east-1_abc|u1","action":"search","resource":"` + strings.Repeat("a", maxFieldBytes+1) + `","correlation_id":"c1"}`,
		strings.Repeat(" ", maxPayloadBytes+1),
	}

	for _, payload := range badPayloads {
		if _, err := handler(context.Background(), json.RawMessage(payload)); err == nil {
			t.Fatalf("expected error for payload %q", payload)
		}
	}
	if len(eval.calls) != 0 {
		t.Fatalf("expected zero evaluator calls for invalid payloads, got %d", len(eval.calls))
	}
}

func TestHandlerEchoesOpaqueCorrelationFields(t *testing.T) {
	eval := &stubEvaluator{allow: true}
	handler := makeHandler(eval)

	raw := json.RawMessage(`{"principal":"us-east-1_Pool123|sub-001","action":"read","resource":"vault:0","correlation_id":"corr_9f8e7d"}`)
	resp, err := handler(context.Background(), raw)
	if err != nil {
		t.Fatalf("handler returned unexpected error: %v", err)
	}
	if !resp.Allow {
		t.Fatalf("expected allow=true")
	}
	if resp.Principal != "us-east-1_Pool123|sub-001" || resp.Action != "read" || resp.Resource != "vault:0" || resp.CorrelationID != "corr_9f8e7d" {
		t.Fatalf("unexpected echoed response: %+v", resp)
	}
	if len(eval.calls) != 1 || eval.calls[0].Principal != "us-east-1_Pool123|sub-001" {
		t.Fatalf("unexpected evaluator calls: %+v", eval.calls)
	}
}
