package mailbox

import (
	"errors"
	"fmt"
)

var (
	ErrProtocol       = errors.New("mailbox: protocol error")
	ErrInvalidInput   = errors.New("mailbox: invalid input")
	ErrState          = newTaggedError("mailbox: invalid session state", ErrProtocol)
	ErrAuthentication = newTaggedError("mailbox: authentication failed", ErrProtocol)
	ErrStaleReply     = newTaggedError("mailbox: stale or mismatched reply", ErrAuthentication, ErrProtocol)
	ErrReplay         = newTaggedError("mailbox: guest rejected replayed request", ErrProtocol)
	ErrGrantExpired   = newTaggedError("mailbox: grant deadline expired", ErrProtocol)
	ErrStaleHandle    = newTaggedError("mailbox: note handle is stale or unknown", ErrProtocol)

	ErrMailbox           = errors.New("mailbox: transport error")
	ErrMailboxValidation = newTaggedError("mailbox: validation error", ErrMailbox)
	ErrMailboxState      = newTaggedError("mailbox: failed closed; call Reset before reusing", ErrMailbox)
	ErrMailboxTimeout    = newTaggedError("mailbox: operation timed out", ErrMailbox)
	ErrMailboxBudget     = newTaggedError("mailbox: S3 request or poll budget exceeded", ErrMailbox)
	ErrMailboxProtocol   = newTaggedError("mailbox: protocol envelope error", ErrMailbox)
	ErrMailboxTransport  = newTaggedError("mailbox: S3 transport failure", ErrMailbox)

	ErrObjectNotFound = errors.New("mailbox: object not found")
)

type taggedError struct {
	msg     string
	targets []error
}

func newTaggedError(msg string, targets ...error) error {
	return &taggedError{msg: msg, targets: targets}
}

func (e *taggedError) Error() string { return e.msg }

func (e *taggedError) Is(target error) bool {
	for _, t := range e.targets {
		if target == t {
			return true
		}
	}
	return false
}

type GuestError struct {
	Code    string
	Message string
}

func (e *GuestError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return "guest rejected request: " + e.Code
}

func (e *GuestError) Is(target error) bool {
	return target == ErrProtocol
}

type StoreError struct {
	Op         string
	Code       string
	StatusCode int
}

func (e *StoreError) Error() string {
	op := e.Op
	if op == "" {
		op = "S3"
	}
	return fmt.Sprintf("S3 %s failed with code %s", op, SanitizeS3Code(e.Code))
}

func SanitizeS3Code(code string) string {
	if len(code) == 0 || len(code) > 64 {
		return "UnknownError"
	}
	for i := 0; i < len(code); i++ {
		c := code[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		isDigit := c >= '0' && c <= '9'
		if !isAlpha && !isDigit && c != '_' && c != '-' {
			return "UnknownError"
		}
	}
	return code
}

func IsMissingObjectError(err error) bool {
	if errors.Is(err, ErrObjectNotFound) {
		return true
	}
	var storeErr *StoreError
	if !errors.As(err, &storeErr) {
		return false
	}
	code := SanitizeS3Code(storeErr.Code)
	switch code {
	case "NoSuchKey", "NotFound", "404", "AccessDenied":
		return true
	default:
		return storeErr.StatusCode == 404 && code == "UnknownError"
	}
}
