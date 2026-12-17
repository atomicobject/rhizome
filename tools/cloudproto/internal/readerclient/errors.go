package readerclient

import (
	"context"
	"errors"
	"fmt"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/confidential"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

var (
	ErrProtocol       = errors.New("readerclient: protocol error")
	ErrState          = errors.New("readerclient: invalid state")
	ErrInvalidInput   = errors.New("readerclient: invalid input")
	ErrAuthentication = errors.New("readerclient: authentication failed")
	ErrStaleReply     = errors.New("readerclient: stale or unexpected reply")
	ErrReplay         = errors.New("readerclient: replayed sequence")
	ErrGrantExpired   = errors.New("readerclient: grant expired")
	ErrStaleHandle    = errors.New("readerclient: stale note handle")
	ErrCancelled      = errors.New("readerclient: request cancelled")

	ErrRelay           = errors.New("readerclient: relay framing error")
	ErrRelayValidation = errors.New("readerclient: relay validation error")
	ErrRelayIntegrity  = errors.New("readerclient: relay object integrity error")
	ErrRelayState      = errors.New("readerclient: relay writer poisoned")
)

type GuestError struct {
	Code string
}

func (e *GuestError) Error() string {
	return fmt.Sprintf("readerclient: guest rejected request: %s", e.Code)
}

func (e *GuestError) Unwrap() error {
	return ErrProtocol
}

func staleReplyErr(msg string) error {
	return fmt.Errorf("%w: %w: %w: %s", ErrProtocol, ErrAuthentication, ErrStaleReply, msg)
}

func authErr(msg string) error {
	return fmt.Errorf("%w: %w: %s", ErrProtocol, ErrAuthentication, msg)
}

func protocolErr(msg string) error {
	return fmt.Errorf("%w: %s", ErrProtocol, msg)
}

func stateErr(msg string) error {
	return fmt.Errorf("%w: %w: %s", ErrProtocol, ErrState, msg)
}

func disconnectedErr(cause error) error {
	if cause == nil {
		return hosted.ErrDisconnected
	}
	if errors.Is(cause, hosted.ErrDisconnected) {
		return cause
	}
	return fmt.Errorf("%w: %w", hosted.ErrDisconnected, cause)
}

func errorFromCode(code string) error {
	switch code {
	case "":
		return authErr("guest returned malformed error code")
	case confidential.CodeReplay:
		return fmt.Errorf("%w: %w: guest rejected replayed request", ErrProtocol, ErrReplay)
	case confidential.CodeGrantExpired:
		return fmt.Errorf("%w: %w: %w: guest rejected expired grant", context.DeadlineExceeded, ErrProtocol, ErrGrantExpired)
	case confidential.CodeStaleHandle:
		return fmt.Errorf("%w: %w: %w: note handle is stale or unknown", hosted.ErrRemoved, ErrProtocol, ErrStaleHandle)
	case confidential.CodeCancelled:
		return fmt.Errorf("%w: %w: %w: guest cancelled request", context.Canceled, ErrProtocol, ErrCancelled)
	case confidential.CodeUnauthorized:
		return authErr("guest rejected authorization")
	case confidential.CodeInvalidState:
		return stateErr("guest rejected request for current state")
	default:
		return &GuestError{Code: code}
	}
}

func mapContextErr(err error, msg string) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: %w: %w: %s", context.DeadlineExceeded, ErrProtocol, ErrGrantExpired, msg)
	}
	return fmt.Errorf("%w: %w: %w: %s", context.Canceled, ErrProtocol, ErrCancelled, msg)
}
