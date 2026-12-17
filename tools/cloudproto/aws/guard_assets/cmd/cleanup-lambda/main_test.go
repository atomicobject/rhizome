package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	guard "github.com/atomicobject/rhizome/tools/cloudproto/aws/guard_assets"
)

func TestCleanupLambdaHandlerRejectsUnauthenticatedAndPrematureEvents(t *testing.T) {
	secret := strings.Repeat("c", 64)
	deadline := time.Date(2026, 12, 16, 23, 30, 0, 0, time.UTC)
	env := guard.LambdaEnv{
		RunID:           "rzm-0123456789ab",
		ExpectedAccount: "111122223333",
		ExpectedRegion:  guard.Region,
		DeadlineUTC:     guard.FormatUTC(deadline),
		EventAuthSecret: secret,
	}
	h := makeHandler(
		func() guard.LambdaEnv { return env },
		guard.Clients{Region: guard.Region},
		guard.WithClock(func() time.Time { return deadline.Add(-time.Minute) }),
	)

	if _, err := h(context.Background(), json.RawMessage(`{"run":"rzm-0123456789ab","account":"111122223333","region":"us-east-1","reason":"expiry","keep_guard":false}`)); !errors.Is(err, guard.ErrGuardState) {
		t.Fatalf("expected ErrGuardState on unsigned event, got %v", err)
	}

	signed, err := guard.SignEventPayload(secret, map[string]any{
		"run":          env.RunID,
		"account":      env.ExpectedAccount,
		"region":       guard.Region,
		"deadline_utc": env.DeadlineUTC,
		"keep_guard":   false,
		"reason":       "expiry",
	})
	if err != nil {
		t.Fatalf("SignEventPayload: %v", err)
	}
	raw, _ := guard.MarshalCanonicalJSON(signed)
	if _, err := h(context.Background(), json.RawMessage(raw)); err == nil || !strings.Contains(err.Error(), "premature expiry") {
		t.Fatalf("expected premature expiry rejection, got %v", err)
	}
}
