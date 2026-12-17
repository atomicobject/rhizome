package trials

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	ErrVerification     = errors.New("verification failed")
	ErrDeadlineExceeded = errors.New("deadline exceeded")
	ErrStaleHandle      = errors.New("stale note handle")
	ErrBudgetExceeded   = errors.New("workload budget exceeded")
	ErrCanaryLeak       = errors.New("canary detected in transport or logs")
	ErrInvalidInput     = errors.New("invalid trial input")
	ErrCompareFailed    = errors.New("reader comparison failed")
)

const (
	maxRecordedErrors = 10
	maxSeriesErrors   = 5
	maxErrorMsgLen    = 200
)

var sentinelPattern = regexp.MustCompile(`rzms[0-9a-f]{20}9`)

type ErrorRecord struct {
	Stage   string `json:"stage"`
	Type    string `json:"type"`
	Message string `json:"message"`
}

type deadlineError struct {
	label string
}

func (e deadlineError) Error() string {
	return e.label + " deadline exceeded"
}

func (e deadlineError) Unwrap() []error {
	return []error{ErrDeadlineExceeded, errContextDeadline}
}

func deadlineErr(label string) error {
	return deadlineError{label: label}
}

func isDeadline(err error) bool {
	if err == nil {
		return false
	}
	return errors.Is(err, ErrDeadlineExceeded) || errors.Is(err, errContextDeadline)
}

func errorTypeName(err error) string {
	switch {
	case errors.Is(err, ErrVerification):
		return "VerificationError"
	case isDeadline(err):
		return "DeadlineExceededError"
	case errors.Is(err, ErrStaleHandle):
		return "StaleHandleError"
	case errors.Is(err, ErrBudgetExceeded):
		return "BudgetExceededError"
	case errors.Is(err, ErrCanaryLeak):
		return "CanaryLeakError"
	case errors.Is(err, ErrInvalidInput):
		return "InvalidInputError"
	default:
		return fmt.Sprintf("%T", err)
	}
}

func safeErrorRecord(stage string, err error, fix *Fixture) ErrorRecord {
	if err == nil {
		return ErrorRecord{Stage: stage, Type: "error", Message: "unknown error"}
	}
	kind := errorTypeName(err)
	raw := strings.TrimSpace(strings.Join(strings.Fields(err.Error()), " "))
	raw = redactString(raw, fix)
	raw = truncateUTF8(raw, maxErrorMsgLen)
	if raw == "" {
		raw = kind
	}
	return ErrorRecord{
		Stage:   stage,
		Type:    kind,
		Message: raw,
	}
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func redactString(s string, fix *Fixture) string {
	out := sentinelPattern.ReplaceAllString(s, "<redacted>")
	if fix == nil {
		return out
	}
	hexKey := hex.EncodeToString(fix.Key[:])
	b64Key := base64.StdEncoding.EncodeToString(fix.Key[:])
	out = strings.ReplaceAll(out, hexKey, "<redacted>")
	out = strings.ReplaceAll(out, b64Key, "<redacted>")
	if len(fix.Probes) > 0 && fix.Probes[0].Query != "" {
		out = strings.ReplaceAll(out, fix.Probes[0].Query, "<redacted>")
	}
	return out
}
