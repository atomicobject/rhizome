package trials

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

const (
	SchemaVersion       = 1
	SpecID              = "SPEC-0150"
	DefaultRuns         = 5
	DefaultCount        = 100
	DefaultWarmup       = 8
	DefaultTimeout      = 1800 * time.Second
	DefaultTrialTimeout = 180 * time.Second
)

var (
	DefaultSizes   = []int{16, 4000}
	DefaultClients = []int{1, 4}
)

// Factory creates a prebooted or ready-to-open hosted.Guest for one trial.
type Factory func(ctx context.Context, vault, revision string, key [32]byte, ciphertext []byte) (hosted.Guest, error)

// MetricsProvider is an optional interface a hosted.Guest may implement to
// supply transport-specific stage metrics beyond hosted.Metrics.
type MetricsProvider interface {
	ExtraMetrics() map[string]any
}

type CompareConfig struct {
	Artifacts      string
	Baseline       Factory
	Candidate      Factory
	Runs           int
	Count          int
	Warmup         int
	Sizes          []int
	Clients        []int
	Timeout        time.Duration
	TrialTimeout   time.Duration
	Progress       io.Writer
	FixtureBuilder FixtureBuilder
	Image          string
}

type CompareReport struct {
	SchemaVersion int                    `json:"schema_version"`
	Spec          string                 `json:"spec"`
	OK            bool                   `json:"ok"`
	Failures      int                    `json:"failures"`
	TimedOut      bool                   `json:"timed_out"`
	ElapsedMS     float64                `json:"elapsed_ms"`
	Environment   EnvironmentInfo        `json:"environment"`
	Config        ConfigInfo             `json:"config"`
	Fixtures      map[string]FixtureInfo `json:"fixtures"`
	Results       map[string]SizeResult  `json:"results"`
}

type EnvironmentInfo struct {
	Mode                string   `json:"mode"`
	HardwareAttestation bool     `json:"hardware_attestation"`
	Authorization       string   `json:"authorization"`
	Data                string   `json:"data"`
	Platform            string   `json:"platform"`
	Machine             string   `json:"machine"`
	GoVersion           string   `json:"go_version"`
	Image               string   `json:"image,omitempty"`
	Limitations         []string `json:"limitations"`
}

type ConfigInfo struct {
	Runs          int     `json:"runs"`
	Count         int     `json:"count"`
	Warmup        int     `json:"warmup"`
	Sizes         []int   `json:"sizes"`
	Clients       []int   `json:"clients"`
	TimeoutS      float64 `json:"timeout_s"`
	TrialTimeoutS float64 `json:"trial_timeout_s"`
}

type FixtureInfo struct {
	Notes            int      `json:"notes"`
	Vault            string   `json:"vault"`
	Revision         string   `json:"revision"`
	CiphertextBytes  int      `json:"ciphertext_bytes"`
	CiphertextSHA256 string   `json:"ciphertext_sha256"`
	BuildMS          float64  `json:"build_ms"`
	SampleNoteCount  int      `json:"sample_note_count"`
	BroadTerms       []string `json:"broad_terms"`
}

type SizeResult struct {
	Notes      int                  `json:"notes"`
	Schedule   [][]string           `json:"schedule"`
	Arms       map[string]ArmReport `json:"arms"`
	Comparison SizeComparison       `json:"comparison"`
}

type ArmReport struct {
	Summary ArmSummary    `json:"summary"`
	Runs    []TrialRecord `json:"runs"`
}

type ArmSummary struct {
	RunsAttempted    int                    `json:"runs_attempted"`
	RunsSucceeded    int                    `json:"runs_succeeded"`
	RunsFailed       int                    `json:"runs_failed"`
	TotalFailures    int                    `json:"total_failures"`
	Cold             ColdSummary            `json:"cold"`
	PeakRSSAtOpenKiB NumberSummary          `json:"peak_rss_at_open_kib"`
	Warm             map[string]WarmSummary `json:"warm"`
	StageMetrics     StageMetricsSummary    `json:"stage_metrics"`
}

type ColdSummary struct {
	ClaimMS             LatencySummary `json:"claim_ms"`
	FirstSearchMS       LatencySummary `json:"first_search_ms"`
	FirstReadMS         LatencySummary `json:"first_read_ms"`
	FirstVerifiedPairMS LatencySummary `json:"first_verified_pair_ms"`
}

type WarmSummary struct {
	Clients               int            `json:"clients"`
	WarmupDiscardedPerRun int            `json:"warmup_discarded_per_run"`
	ExpectedTotal         int            `json:"expected_total"`
	SucceededTotal        int            `json:"succeeded_total"`
	FailuresTotal         int            `json:"failures_total"`
	AuthCallsTotal        int            `json:"auth_calls_total"`
	All                   LatencySummary `json:"all"`
	Admission             LatencySummary `json:"admission"`
	Search                LatencySummary `json:"search"`
	UniqueSearch          LatencySummary `json:"unique_search"`
	BroadSearch           LatencySummary `json:"broad_search"`
	Read                  LatencySummary `json:"read"`
	BatchElapsedMS        LatencySummary `json:"batch_elapsed_ms"`
}

type StageMetricsSummary struct {
	Open  map[string]any `json:"open"`
	Final map[string]any `json:"final"`
}

type TrialRecord struct {
	Run             int                         `json:"run"`
	OrderIndex      int                         `json:"order_index"`
	Arm             string                      `json:"arm"`
	Notes           int                         `json:"notes"`
	OK              bool                        `json:"ok"`
	Failures        int                         `json:"failures"`
	TimedOut        bool                        `json:"timed_out"`
	Errors          []ErrorRecord               `json:"errors"`
	FirstProbeIndex int                         `json:"first_probe_index"`
	BroadHitCounts  map[string]int              `json:"broad_hit_counts"`
	Cold            ColdRecord                  `json:"cold"`
	PeakRSSKiB      int64                       `json:"peak_rss_kib"`
	OpenMetrics     map[string]any              `json:"open_metrics"`
	Warm            map[string]WarmSeriesRecord `json:"warm"`
	FinalMetrics    map[string]any              `json:"final_metrics"`
}

type ColdRecord struct {
	ClaimMS             *float64 `json:"claim_ms"`
	FirstSearchMS       *float64 `json:"first_search_ms"`
	FirstReadMS         *float64 `json:"first_read_ms"`
	FirstVerifiedPairMS *float64 `json:"first_verified_pair_ms"`
	AuthCalls           int      `json:"auth_calls"`
}

type WarmSeriesRecord struct {
	Clients         int            `json:"clients"`
	OK              bool           `json:"ok"`
	WarmupDiscarded int            `json:"warmup_discarded"`
	WarmupFailures  int            `json:"warmup_failures"`
	Expected        int            `json:"expected"`
	Succeeded       int            `json:"succeeded"`
	Failures        int            `json:"failures"`
	AuthCalls       int            `json:"auth_calls"`
	ElapsedMS       float64        `json:"elapsed_ms"`
	All             LatencySummary `json:"all"`
	Admission       LatencySummary `json:"admission"`
	Search          LatencySummary `json:"search"`
	UniqueSearch    LatencySummary `json:"unique_search"`
	BroadSearch     LatencySummary `json:"broad_search"`
	Read            LatencySummary `json:"read"`
}

type SizeComparison struct {
	ClaimP50             RatioBlock                `json:"claim_p50"`
	FirstVerifiedPairP50 RatioBlock                `json:"first_verified_pair_p50"`
	Warm                 map[string]WarmComparison `json:"warm"`
}

type WarmComparison struct {
	AllP50          RatioBlock `json:"all_p50"`
	AllP95          RatioBlock `json:"all_p95"`
	BatchElapsedP50 RatioBlock `json:"batch_elapsed_p50"`
}

type progressPrinter struct {
	mu sync.Mutex
	w  io.Writer
}

func newProgressPrinter(w io.Writer) *progressPrinter {
	return &progressPrinter{w: w}
}

func (p *progressPrinter) emit(msg string) {
	if p == nil || p.w == nil {
		return
	}
	clean := strings.TrimSpace(strings.Join(strings.Fields(msg), " "))
	if clean == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	_, _ = fmt.Fprintf(p.w, "[compare_readers] %s\n", clean)
}
