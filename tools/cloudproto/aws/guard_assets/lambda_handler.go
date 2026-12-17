package guard

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
)

type LambdaEnv struct {
	RunID           string
	ExpectedAccount string
	ExpectedRegion  string
	DeadlineUTC     string
	EventAuthSecret string
}

func LambdaEnvFromOS() LambdaEnv {
	return LambdaEnv{
		RunID:           os.Getenv("RUN_ID"),
		ExpectedAccount: os.Getenv("EXPECTED_ACCOUNT"),
		ExpectedRegion:  os.Getenv("EXPECTED_REGION"),
		DeadlineUTC:     os.Getenv("DEADLINE_UTC"),
		EventAuthSecret: os.Getenv(EventAuthSecretEnv),
	}
}

func HandleLambdaEvent(
	ctx context.Context,
	env LambdaEnv,
	rawEvent json.RawMessage,
	clients Clients,
	opts ...Option,
) (any, error) {
	authSecret, err := ValidateEventAuthSecret(env.EventAuthSecret)
	if err != nil {
		return nil, err
	}
	run, err := ValidateRunID(env.RunID)
	if err != nil {
		return nil, err
	}
	account, err := ValidateAccountID(env.ExpectedAccount)
	if err != nil {
		return nil, err
	}
	if env.ExpectedRegion != Region {
		return nil, newTypedError(ErrAccountVerification, fmt.Sprintf("Lambda EXPECTED_REGION must be %q, got %q", Region, env.ExpectedRegion))
	}
	envDeadline, err := ParseUTC(env.DeadlineUTC, "DEADLINE_UTC")
	if err != nil {
		return nil, err
	}

	payload, ok := ParseJSONObject(rawEvent)
	if !ok {
		return nil, newTypedError(ErrGuardState, "Lambda event must be a JSON object")
	}

	if eventRun, _ := payload["run"].(string); eventRun != run {
		return nil, newGuardError(fmt.Sprintf("event run %q does not match pinned RUN_ID %q", eventRun, run))
	}
	if eventAccount, _ := payload["account"].(string); eventAccount != account {
		return nil, newTypedError(ErrAccountVerification, fmt.Sprintf("event account %q does not match pinned EXPECTED_ACCOUNT %q", eventAccount, account))
	}
	if eventRegion, _ := payload["region"].(string); eventRegion != Region {
		return nil, newTypedError(ErrAccountVerification, fmt.Sprintf("event region %q does not match pinned region %q", eventRegion, Region))
	}
	macOK, err := VerifyEventAuthMAC(authSecret, payload)
	if err != nil {
		return nil, err
	}
	if !macOK {
		return nil, newTypedError(ErrGuardState, "event authentication failed: missing or invalid auth_mac")
	}

	reason, _ := payload["reason"].(string)
	keepGuard, keepGuardOK := payload["keep_guard"].(bool)
	if !keepGuardOK {
		return nil, newTypedError(ErrGuardState, fmt.Sprintf("event keep_guard must be a boolean, got %v", payload["keep_guard"]))
	}

	cfgOpts := append([]Option{WithWaitTimeout(DefaultLambdaWaitTimeout)}, opts...)
	cfg, err := applyOptions(cfgOpts)
	if err != nil {
		return nil, err
	}
	now := cfg.clock().UTC()

	switch reason {
	case "reservation":
		notAfterRaw, _ := payload["not_after_utc"].(string)
		notAfter, err := ParseUTC(notAfterRaw, "not_after_utc")
		if err != nil {
			return nil, err
		}
		bound := notAfter
		if envDeadline.Before(bound) {
			bound = envDeadline
		}
		if !keepGuard || !now.Before(bound) {
			return nil, newTypedError(ErrGuardState, "invalid or expired reservation rehearsal")
		}
		if _, err := VerifyAccount(ctx, clients.STS, clients.Region, account); err != nil {
			return nil, err
		}
		taskARN, _ := payload["task"].(string)
		return RetireReservation(ctx, clients.ECS, run, account, taskARN)

	case "expiry":
		if keepGuard {
			return nil, newTypedError(ErrGuardState, "expiry event must set keep_guard=false")
		}
		eventDeadlineRaw, _ := payload["deadline_utc"].(string)
		if eventDeadlineRaw != env.DeadlineUTC {
			return nil, newTypedError(ErrGuardState, fmt.Sprintf("event deadline_utc %q does not match pinned DEADLINE_UTC %q", eventDeadlineRaw, env.DeadlineUTC))
		}
		if now.Before(envDeadline) {
			return nil, newTypedError(ErrGuardState, fmt.Sprintf("refusing premature expiry cleanup before %s (now=%s)", env.DeadlineUTC, FormatUTC(now)))
		}
		return RunCleanup(ctx, clients, run, account, false, true, cfgOpts...)

	case "rehearsal":
		if !keepGuard {
			return nil, newTypedError(ErrGuardState, "rehearsal event must set keep_guard=true")
		}
		rehearsalIDRaw, _ := payload["rehearsal_id"].(string)
		rehearsalID, err := ValidateRehearsalID(rehearsalIDRaw)
		if err != nil {
			return nil, err
		}
		notAfterRaw, _ := payload["not_after_utc"].(string)
		notAfter, err := ParseUTC(notAfterRaw, "not_after_utc")
		if err != nil {
			return nil, err
		}
		if now.After(notAfter) {
			return nil, newTypedError(ErrGuardState, fmt.Sprintf("refusing expired rehearsal event %s after %s (now=%s)", rehearsalID, notAfterRaw, FormatUTC(now)))
		}
		// Exercise deployed SDK discovery permissions before deleting rehearsal markers.
		if _, err := CollectInventory(ctx, clients, run, account, true, cfgOpts...); err != nil {
			return nil, err
		}
		return RunRehearsalCleanup(ctx, clients, run, account, rehearsalID, true, cfgOpts...)

	default:
		return nil, newTypedError(ErrGuardState, fmt.Sprintf("unsupported cleanup event reason %q; expected 'expiry', 'reservation' or 'rehearsal'", reason))
	}
}
