package ghsource

import (
	"errors"
	"fmt"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

const (
	DefaultAPIBaseURL            = "https://api.github.com"
	DefaultGitBaseURL            = "https://github.com"
	DefaultHTTPTimeout           = 10 * time.Second
	DefaultFetchTimeout          = 60 * time.Second
	DefaultMaxResponseBytes      = 2 * 1024 * 1024
	DefaultMaxJSONDepth          = 32
	DefaultMaxInstallationsPages = 10
	DefaultTokenRefreshSkew      = 60 * time.Second
	DefaultAppJWTTTL             = 300 * time.Second
	MinAppJWTTTL                 = 60 * time.Second
	MaxAppJWTTTL                 = 600 * time.Second
	GitHubAPIVersion             = "2022-11-28"
)

var (
	ErrUnavailable   = errors.New("github unavailable")
	ErrRateLimit     = errors.New("github rate limit exceeded")
	ErrBinding       = errors.New("github binding violation")
	ErrAuthorization = errors.New("github authorization denied")
)

type RateLimitError struct {
	Status        int
	RetryAfter    time.Duration
	HasRetryAfter bool
	ResetEpoch    int64
	HasResetEpoch bool
	Message       string
}

func (e *RateLimitError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("github api rate limit exceeded (%d)", e.Status)
}

func (e *RateLimitError) Unwrap() []error {
	return []error{ErrRateLimit, ErrUnavailable}
}

type deniedError struct {
	msg   string
	cause error
}

func (e *deniedError) Error() string {
	if e.cause != nil {
		return e.msg + ": " + e.cause.Error()
	}
	return e.msg
}

func (e *deniedError) Unwrap() []error {
	if e.cause != nil {
		return []error{hosted.ErrDenied, ErrAuthorization, e.cause}
	}
	return []error{hosted.ErrDenied, ErrAuthorization}
}

func deny(msg string, cause error) error {
	return &deniedError{msg: msg, cause: cause}
}

type FetchResult struct {
	Revision  string
	Tip       string
	MirrorDir string
	Ref       string
}

type Metrics struct {
	CallsTotal          int
	CallsByKind         map[string]int
	CallsByEndpoint     map[string]int
	AuthorizeChecks     int
	AuthorizeAllowed    int
	AuthorizeDenied     int
	AuthorizeErrors     int
	TipChecks           int
	FetchCalls          int
	RateLimitHits       int
	LastRateLimitLimit  int
	HasRateLimitLimit   bool
	LastRateLimitRemain int
	HasRateLimitRemain  bool
	LastRateLimitReset  int64
	HasRateLimitReset   bool
	LastCheckLatency    time.Duration
	HasLastCheckLatency bool
	TotalCheckLatency   time.Duration
}
