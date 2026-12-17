package guard

import (
	"context"
	"fmt"
	"time"
)

type options struct {
	ttl              time.Duration
	availabilityZone string
	rehearsalDelay   time.Duration
	pollInterval     time.Duration
	waitTimeout      time.Duration
	clock            func() time.Time
	sleep            func(context.Context, time.Duration) error
	customSleep      bool
}

func defaultOptions() options {
	return options{
		ttl:            MaxTTL,
		rehearsalDelay: DefaultRehearsalDelay,
		pollInterval:   DefaultPollInterval,
		waitTimeout:    DefaultWaitTimeout,
		clock:          UTCNow,
		sleep:          contextSleep,
	}
}

type Option func(*options) error

func WithTTL(ttl time.Duration) Option {
	return func(o *options) error {
		if ttl < MinTTL || ttl > MaxTTL || ttl%time.Second != 0 {
			return newGuardError(fmt.Sprintf("ttl must be a whole number of seconds between %ds and %ds, got %s", MinTTLSeconds, MaxTTLSeconds, ttl))
		}
		o.ttl = ttl
		return nil
	}
}

func WithAvailabilityZone(az string) Option {
	return func(o *options) error {
		if az == "" {
			o.availabilityZone = ""
			return nil
		}
		valid, err := ValidateAvailabilityZone(az)
		if err != nil {
			return err
		}
		o.availabilityZone = valid
		return nil
	}
}

func WithRehearsalDelay(delay time.Duration) Option {
	return func(o *options) error {
		if delay < 0 || delay%time.Second != 0 {
			return newGuardError(fmt.Sprintf("rehearsal delay must be a non-negative whole number of seconds, got %s", delay))
		}
		o.rehearsalDelay = delay
		return nil
	}
}

func WithPollInterval(d time.Duration) Option {
	return func(o *options) error {
		if d < 0 {
			d = 0
		}
		o.pollInterval = d
		return nil
	}
}

func WithWaitTimeout(d time.Duration) Option {
	return func(o *options) error {
		if d < 100*time.Millisecond {
			d = 100 * time.Millisecond
		}
		o.waitTimeout = d
		return nil
	}
}

func WithClock(clock func() time.Time) Option {
	return func(o *options) error {
		if clock != nil {
			o.clock = clock
		}
		return nil
	}
}

func WithSleep(sleep func(context.Context, time.Duration) error) Option {
	return func(o *options) error {
		if sleep != nil {
			o.sleep = sleep
			o.customSleep = true
		}
		return nil
	}
}

func contextSleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func applyOptions(opts []Option) (options, error) {
	cfg := defaultOptions()
	for _, opt := range opts {
		if opt == nil {
			continue
		}
		if err := opt(&cfg); err != nil {
			return options{}, err
		}
	}
	return cfg, nil
}

func waitUntilLoop(
	ctx context.Context,
	predicate func() (bool, error),
	timeout time.Duration,
	pollInterval time.Duration,
	sleepFn func(context.Context, time.Duration) error,
	customSleep bool,
) (bool, error) {
	if !customSleep {
		deadline := time.Now().Add(timeout)
		for {
			done, err := predicate()
			if err != nil {
				return false, err
			}
			if done {
				return true, nil
			}
			if !time.Now().Before(deadline) {
				return false, nil
			}
			if err := sleepFn(ctx, pollInterval); err != nil {
				return false, err
			}
		}
	}
	var elapsed time.Duration
	step := pollInterval
	if step <= 0 {
		step = time.Second
	}
	for {
		done, err := predicate()
		if err != nil {
			return false, err
		}
		if done {
			return true, nil
		}
		if elapsed >= timeout {
			return false, nil
		}
		if err := sleepFn(ctx, pollInterval); err != nil {
			return false, err
		}
		elapsed += step
	}
}
