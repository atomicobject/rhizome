package warmpool

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

type Config struct {
	// A guest returned alongside a boot error is owned only for Close.
	// Its slot remains unavailable until remote teardown succeeds.
	Boot              func(ctx context.Context, hostID string, slot int) (hosted.Guest, error)
	Provider          HostProvider
	Floor             int
	MaxHosts          int
	SlotsPerHost      int
	TargetSpares      int
	ScaleOutThreshold int
	SpareLifetime     time.Duration
	DrainHeadroom     int
	SurplusWindow     time.Duration
	IdleTimeout       time.Duration
	MaxQueue          int
	AcquireTimeout    time.Duration
	HostCapacity      *HostCapacity
	GuestSpec         GuestSpec
	StatePath         string
	Clock             func() time.Time
	Background        bool
	// FixedHosts disables host launch, drain, and termination, keeps the pool
	// at host cap to preserve replacement headroom, and reconciles host state
	// before admission.
	FixedHosts bool
	OnExpire   func(*Claim)
	Quota      QuotaConfig
	Crash      CrashPolicy
}

func DefaultConfig() Config {
	return Config{
		Floor:             DefaultFloor,
		MaxHosts:          DefaultMaxHosts,
		SlotsPerHost:      DefaultSlotsPerHost,
		TargetSpares:      DefaultTargetSpares,
		ScaleOutThreshold: DefaultScaleOutThreshold,
		SpareLifetime:     DefaultSpareLifetime,
		DrainHeadroom:     DefaultDrainHeadroom,
		SurplusWindow:     DefaultSurplusWindow,
		MaxQueue:          DefaultMaxQueue,
		AcquireTimeout:    DefaultAcquireTimeout,
		GuestSpec:         DefaultGuestSpec(),
		Background:        true,
	}
}

type slot struct {
	index     int
	readyAt   time.Time
	state     slotState
	guest     hosted.Guest
	guestSeq  uint64
	claim     *Claim
	vault     string
	replacing bool
}

type host struct {
	id                  string
	createdSeq          int
	state               HostState
	capacity            HostCapacity
	effectiveSlots      int
	clientToken         string
	slots               []slot
	terminatingInFlight bool
	terminateRequested  bool
	capacityActive      bool
	capacitySince       time.Time
}

func newHost(id string, seq int, state HostState, cap HostCapacity, effSlots int, token string, termReq bool) *host {
	if effSlots < 0 {
		effSlots = 0
	}
	return &host{
		id:                 id,
		createdSeq:         seq,
		state:              state,
		capacity:           cap,
		effectiveSlots:     effSlots,
		clientToken:        token,
		slots:              makeSlots(effSlots),
		terminateRequested: termReq,
	}
}

func makeSlots(n int) []slot {
	if n <= 0 {
		return nil
	}
	slots := make([]slot, n)
	for i := range slots {
		slots[i].index = i
	}
	return slots
}

func (h *host) countState(st slotState) int {
	n := 0
	for i := range h.slots {
		if h.slots[i].state == st {
			n++
		}
	}
	return n
}

func (h *host) activeClaimCount() int {
	n := 0
	for i := range h.slots {
		if h.slots[i].state == slotClaimed || h.slots[i].state == slotBootingClaim {
			n++
		}
	}
	return n
}

func (h *host) allFree() bool {
	for i := range h.slots {
		if h.slots[i].state != slotFree {
			return false
		}
	}
	return true
}

type waiter struct {
	vault                 string
	replacing             bool
	excludeHosts          map[string]struct{}
	waitingOnBootingSpare bool
}

type bgTaskKind uint8

const (
	bgBootSpare bgTaskKind = iota
	bgLaunchHost
)

type bgTask struct {
	kind    bgTaskKind
	hostID  string
	slotIdx int
	token   string
	snap    launchSnapshot
}

type launchSnapshot struct {
	version uint64
	seq     int
	records map[string]LaunchTokenRecord
}

type detachedGuest struct {
	hostID  string
	slotIdx int
	guest   hosted.Guest
}

func validateAndNormalizeConfig(cfg Config) (Config, HostCapacity, error) {
	if cfg.Boot == nil {
		return cfg, HostCapacity{}, fmt.Errorf("%w: boot callback is required", ErrInvalidConfig)
	}
	if cfg.MaxHosts < 1 {
		return cfg, HostCapacity{}, fmt.Errorf("%w: max_hosts must be >= 1, got %d", ErrInvalidConfig, cfg.MaxHosts)
	}
	if cfg.Floor < 0 || cfg.Floor > cfg.MaxHosts {
		return cfg, HostCapacity{}, fmt.Errorf("%w: floor must be in [0, %d], got %d", ErrInvalidConfig, cfg.MaxHosts, cfg.Floor)
	}
	if cfg.SlotsPerHost < 1 {
		return cfg, HostCapacity{}, fmt.Errorf("%w: slots_per_host must be >= 1, got %d", ErrInvalidConfig, cfg.SlotsPerHost)
	}
	if cfg.TargetSpares < 0 {
		return cfg, HostCapacity{}, fmt.Errorf("%w: target_spares must be >= 0, got %d", ErrInvalidConfig, cfg.TargetSpares)
	}
	if cfg.ScaleOutThreshold < 0 {
		return cfg, HostCapacity{}, fmt.Errorf("%w: scale_out_threshold must be >= 0, got %d", ErrInvalidConfig, cfg.ScaleOutThreshold)
	}
	if cfg.DrainHeadroom < 0 {
		return cfg, HostCapacity{}, fmt.Errorf("%w: drain_headroom must be >= 0, got %d", ErrInvalidConfig, cfg.DrainHeadroom)
	}
	if cfg.SurplusWindow < 0 {
		return cfg, HostCapacity{}, fmt.Errorf("%w: surplus_window must be >= 0, got %v", ErrInvalidConfig, cfg.SurplusWindow)
	}
	if cfg.IdleTimeout < 0 {
		return cfg, HostCapacity{}, fmt.Errorf("%w: idle_timeout must be >= 0, got %v", ErrInvalidConfig, cfg.IdleTimeout)
	}
	if cfg.MaxQueue < 0 {
		return cfg, HostCapacity{}, fmt.Errorf("%w: max_queue must be >= 0, got %d", ErrInvalidConfig, cfg.MaxQueue)
	}
	if cfg.AcquireTimeout < 0 {
		return cfg, HostCapacity{}, fmt.Errorf("%w: acquire_timeout must be >= 0, got %v", ErrInvalidConfig, cfg.AcquireTimeout)
	}
	if cfg.SpareLifetime < 0 {
		return cfg, HostCapacity{}, fmt.Errorf("%w: spare_lifetime must be >= 0, got %v", ErrInvalidConfig, cfg.SpareLifetime)
	}
	if cfg.SpareLifetime == 0 {
		cfg.SpareLifetime = DefaultSpareLifetime
	}
	if cfg.GuestSpec == (GuestSpec{}) {
		cfg.GuestSpec = DefaultGuestSpec()
	}
	if err := cfg.GuestSpec.validate(); err != nil {
		return cfg, HostCapacity{}, err
	}
	quotaCfg, err := validateAndCloneQuotaConfig(cfg.Quota)
	if err != nil {
		return cfg, HostCapacity{}, err
	}
	cfg.Quota = quotaCfg
	if err := cfg.Crash.validate(); err != nil {
		return cfg, HostCapacity{}, err
	}

	var defaultCap HostCapacity
	if cfg.HostCapacity != nil {
		if err := cfg.HostCapacity.validate(); err != nil {
			return cfg, HostCapacity{}, err
		}
		defaultCap = *cfg.HostCapacity
	} else {
		memNeeded := cfg.GuestSpec.MemMiB + cfg.GuestSpec.OverheadMiB
		defaultCap = HostCapacity{
			Slots:      cfg.SlotsPerHost,
			MempoolMiB: max(DefaultHostMempoolMiB, cfg.SlotsPerHost*memNeeded),
			VCPUs:      max(DefaultHostVCPUs, cfg.SlotsPerHost*cfg.GuestSpec.VCPUs),
		}
	}
	if defaultCap.EffectiveSlots(cfg.GuestSpec) < 1 {
		return cfg, HostCapacity{}, fmt.Errorf("%w: default host capacity cannot fit even one guest", ErrInvalidConfig)
	}
	return cfg, defaultCap, nil
}

func normalizeProviderState(raw string) string {
	state := strings.ToLower(strings.TrimSpace(raw))
	if state == "" {
		return "ready"
	}
	return state
}

func isPendingProviderState(state string) bool {
	return state == "pending" || state == "launching"
}

func isTerminatingProviderState(state string) bool {
	switch state {
	case "stopping", "stopped", "shutting-down", "terminating":
		return true
	default:
		return false
	}
}

func isTerminatedProviderState(state string) bool {
	return state == "terminated"
}

func normalizeHostInfo(raw HostInfo, fallbackToken string, defaultCap HostCapacity) (HostInfo, error) {
	id := strings.TrimSpace(raw.HostID)
	if id == "" {
		return HostInfo{}, fmt.Errorf("%w: provider returned host without host_id", ErrHostUnavailable)
	}
	token := raw.ClientToken
	if token == "" {
		token = fallbackToken
	}
	capCopy := defaultCap
	if raw.Capacity != nil {
		capCopy = *raw.Capacity
	}
	return HostInfo{
		HostID:      id,
		State:       normalizeProviderState(raw.State),
		ClientToken: token,
		Capacity:    &capCopy,
	}, nil
}
