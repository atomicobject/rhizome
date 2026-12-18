package warmpool

import (
	"fmt"
	"math"
	"strings"
	"time"
)

var (
	// ErrReleasePaused is returned when a (vault, releaseID) pair has been
	// automatically paused after reaching MaxConsecutiveFailures.
	ErrReleasePaused = fmt.Errorf("%w: release paused", ErrCapacity)
	// ErrCrashBackoff is returned when a (vault, releaseID) pair is currently
	// within its exponential crash-loop backoff window.
	ErrCrashBackoff = fmt.Errorf("%w: release in crash backoff", ErrCapacity)
)

// CrashBackoffError wraps ErrCrashBackoff with retry-after details so callers
// know when the release may attempt to start again.
type CrashBackoffError struct {
	Vault      string
	ReleaseID  string
	RetryAfter time.Duration
	Failures   int
}

func (e *CrashBackoffError) Error() string {
	return fmt.Sprintf("%s: vault %q release %q retry after %v (%d consecutive failures)",
		ErrCrashBackoff.Error(), e.Vault, e.ReleaseID, e.RetryAfter, e.Failures)
}

func (e *CrashBackoffError) Unwrap() error {
	return ErrCrashBackoff
}

// CrashPolicy configures optional per-(vault, releaseID) exponential backoff
// and automatic pause on repeated boot or runtime crashes. A zero-value
// CrashPolicy disables crash-loop tracking.
type CrashPolicy struct {
	MaxConsecutiveFailures int
	InitialBackoff         time.Duration
	MaxBackoff             time.Duration
	ResetAfter             time.Duration
}

func (c CrashPolicy) enabled() bool {
	return c.MaxConsecutiveFailures > 0 || c.InitialBackoff > 0
}

func (c CrashPolicy) validate() error {
	if c.MaxConsecutiveFailures < 0 {
		return fmt.Errorf("%w: crash max_consecutive_failures must be >= 0, got %d", ErrInvalidConfig, c.MaxConsecutiveFailures)
	}
	if c.InitialBackoff < 0 {
		return fmt.Errorf("%w: crash initial_backoff must be >= 0, got %v", ErrInvalidConfig, c.InitialBackoff)
	}
	if c.MaxBackoff < 0 {
		return fmt.Errorf("%w: crash max_backoff must be >= 0, got %v", ErrInvalidConfig, c.MaxBackoff)
	}
	if c.ResetAfter < 0 {
		return fmt.Errorf("%w: crash reset_after must be >= 0, got %v", ErrInvalidConfig, c.ResetAfter)
	}
	if c.MaxBackoff > 0 && c.InitialBackoff > c.MaxBackoff {
		return fmt.Errorf("%w: crash initial_backoff (%v) must be <= max_backoff (%v)", ErrInvalidConfig, c.InitialBackoff, c.MaxBackoff)
	}
	return nil
}

func (c CrashPolicy) backoffForFailures(failures int) time.Duration {
	if c.InitialBackoff <= 0 || failures <= 0 {
		return 0
	}
	d := c.InitialBackoff
	capDuration := c.MaxBackoff
	if capDuration <= 0 {
		capDuration = 24 * time.Hour
	}
	for i := 1; i < failures; i++ {
		if d >= capDuration {
			return capDuration
		}
		if d > time.Duration(math.MaxInt64/2) {
			return capDuration
		}
		d *= 2
	}
	if d > capDuration {
		return capDuration
	}
	return d
}

type releaseKey struct {
	vault     string
	releaseID string
}

// ReleaseCrashState is a snapshot of the crash-loop state for a (vault, releaseID) pair.
type ReleaseCrashState struct {
	Vault               string
	ReleaseID           string
	ConsecutiveFailures int
	Paused              bool
	BackoffUntil        time.Time
	LastFailureAt       time.Time
	HealthySince        time.Time
}

func normalizeReleaseID(releaseID string) string {
	trimmed := strings.TrimSpace(releaseID)
	if trimmed == "" {
		return "default"
	}
	return trimmed
}

func (p *Pool) checkCrashPolicyLocked(vault, releaseID string, now time.Time) error {
	if !p.cfg.Crash.enabled() {
		return nil
	}
	key := releaseKey{vault: vault, releaseID: normalizeReleaseID(releaseID)}
	st := p.crashStates[key]
	if st == nil {
		return nil
	}
	if st.Paused {
		p.pausedReleaseRejections++
		return fmt.Errorf("%w: vault %q release %q (%d consecutive failures)", ErrReleasePaused, vault, key.releaseID, st.ConsecutiveFailures)
	}
	if p.cfg.Crash.ResetAfter > 0 && !st.HealthySince.IsZero() && now.Sub(st.HealthySince) >= p.cfg.Crash.ResetAfter {
		st.ConsecutiveFailures = 0
		st.BackoffUntil = time.Time{}
	}
	if !st.BackoffUntil.IsZero() && now.Before(st.BackoffUntil) {
		p.crashBackoffRejections++
		return &CrashBackoffError{
			Vault:      vault,
			ReleaseID:  key.releaseID,
			RetryAfter: st.BackoffUntil.Sub(now),
			Failures:   st.ConsecutiveFailures,
		}
	}
	return nil
}

func (p *Pool) recordCrashLocked(vault, releaseID string, now time.Time) ReleaseCrashState {
	key := releaseKey{vault: vault, releaseID: normalizeReleaseID(releaseID)}
	if !p.cfg.Crash.enabled() {
		return ReleaseCrashState{Vault: vault, ReleaseID: key.releaseID}
	}
	st := p.crashStates[key]
	if st == nil {
		st = &ReleaseCrashState{
			Vault:     vault,
			ReleaseID: key.releaseID,
		}
		p.crashStates[key] = st
	}
	if !st.Paused && p.cfg.Crash.ResetAfter > 0 && !st.HealthySince.IsZero() && now.Sub(st.HealthySince) >= p.cfg.Crash.ResetAfter {
		st.ConsecutiveFailures = 0
	}
	st.ConsecutiveFailures++
	st.LastFailureAt = now
	st.HealthySince = time.Time{}
	if backoff := p.cfg.Crash.backoffForFailures(st.ConsecutiveFailures); backoff > 0 {
		st.BackoffUntil = now.Add(backoff)
	} else {
		st.BackoffUntil = time.Time{}
	}
	if p.cfg.Crash.MaxConsecutiveFailures > 0 && st.ConsecutiveFailures >= p.cfg.Crash.MaxConsecutiveFailures {
		st.Paused = true
	}
	return *st
}

func (p *Pool) recordClaimStartedLocked(vault, releaseID string, now time.Time) {
	if !p.cfg.Crash.enabled() {
		return
	}
	key := releaseKey{vault: vault, releaseID: normalizeReleaseID(releaseID)}
	st := p.crashStates[key]
	if st == nil || st.Paused {
		return
	}
	st.BackoffUntil = time.Time{}
	if p.cfg.Crash.ResetAfter <= 0 {
		return
	}
	if st.HealthySince.IsZero() {
		st.HealthySince = now
	}
}

// RecordCrash records a boot or runtime crash for (vault, releaseID), advancing
// its exponential backoff and pausing the release once MaxConsecutiveFailures is
// reached.
func (p *Pool) RecordCrash(vault, releaseID string) ReleaseCrashState {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.recordCrashLocked(vault, releaseID, p.now())
}

// RecordHealthy marks (vault, releaseID) healthy and resets its consecutive
// failure counter and backoff window (unless the release is currently paused).
func (p *Pool) RecordHealthy(vault, releaseID string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.cfg.Crash.enabled() {
		return
	}
	key := releaseKey{vault: vault, releaseID: normalizeReleaseID(releaseID)}
	st := p.crashStates[key]
	if st == nil || st.Paused {
		return
	}
	st.ConsecutiveFailures = 0
	st.BackoffUntil = time.Time{}
	st.HealthySince = p.now()
}

// ResumeRelease clears any crash-loop pause and resets failure/backoff state
// for (vault, releaseID).
func (p *Pool) ResumeRelease(vault, releaseID string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	key := releaseKey{vault: vault, releaseID: normalizeReleaseID(releaseID)}
	delete(p.crashStates, key)
}

// ReleaseCrashState returns the current crash-loop tracking snapshot for
// (vault, releaseID).
func (p *Pool) ReleaseCrashState(vault, releaseID string) ReleaseCrashState {
	p.mu.Lock()
	defer p.mu.Unlock()
	key := releaseKey{vault: vault, releaseID: normalizeReleaseID(releaseID)}
	st := p.crashStates[key]
	if st == nil {
		return ReleaseCrashState{Vault: vault, ReleaseID: key.releaseID}
	}
	return *st
}
