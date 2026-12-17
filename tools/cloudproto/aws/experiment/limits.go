// Package experiment coordinates a bounded, synthetic comparison of isolated readers.
package experiment

import (
	"context"
	"errors"
	"math"
	"net/http"
	"regexp"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/trials"
)

const (
	Region     = trials.DefaultRegion
	Lifetime   = trials.MaxHours * time.Hour
	WorkWindow = Lifetime - trials.CleanupReserve
)

var (
	ErrLimit  = errors.New("experiment budget exhausted")
	ErrSafety = errors.New("experiment prerequisites not verified")
	accountID = regexp.MustCompile("^[0-9]{12}$")
	runID     = regexp.MustCompile("^rzm-[0-9a-f]{12}$")
)

func ComparisonCents() int64 { return int64(math.Round(200 * trials.ForecastTotalUSD())) }

type Usage struct {
	Attempts int64 `json:"requests"`
	Bytes    int64 `json:"payload_bytes"`
	Starts   int64 `json:"launches"`
}

// Budget is shared by every SDK client, including assumed issuer sessions.
// The SDK calls Do once per attempt, including retries.
type Budget struct {
	expires time.Time
	limits  *trials.Limits
	client  *http.Client
}

func NewBudget(start time.Time) *Budget {
	return &Budget{expires: start.Add(Lifetime), limits: trials.NewLimits(trials.LimitsConfig{Started: start}), client: &http.Client{Timeout: 90 * time.Second,
		Transport:     &http.Transport{ForceAttemptHTTP2: true, IdleConnTimeout: 30 * time.Second, TLSHandshakeTimeout: 10 * time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (b *Budget) Usage() Usage {
	u := b.limits.Snapshot()
	return Usage{Attempts: u.Requests, Bytes: u.Transferred, Starts: u.Launches}
}
func (b *Budget) beginCleanup() { b.limits.BeginCleanup() }
func (b *Budget) StartReader(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if b.limits.Snapshot().Cleanup {
		return ErrLimit
	}
	return b.limits.Check(trials.BudgetCheck{Launch: true})
}

var awsHost = regexp.MustCompile(`^([a-z0-9.-]+\.)?([a-z0-9-]+\.us-east-1|iam|sts)\.amazonaws\.com$`)

func (b *Budget) Do(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" || !awsHost.MatchString(r.URL.Host) || r.URL.User != nil || r.Host != "" && r.Host != r.URL.Host {
		return nil, ErrSafety
	}
	size := r.ContentLength
	if size == 0 && r.Body != nil && r.Body != http.NoBody {
		size = -1
	}
	if err := b.limits.Check(trials.BudgetCheck{Attempt: true, Size: size}); err != nil {
		return nil, err
	}
	resp, err := b.client.Do(r)
	if err != nil {
		return nil, err
	}
	length := resp.ContentLength
	if r.Method == "HEAD" || resp.Body == http.NoBody {
		length = 0
	}
	if err = b.limits.Check(trials.BudgetCheck{Size: length}); err != nil {
		_ = resp.Body.Close()
		return nil, err
	}
	return resp, nil
}
