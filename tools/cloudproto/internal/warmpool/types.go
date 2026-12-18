package warmpool

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

const (
	DefaultFloor             = 1
	DefaultMaxHosts          = 2
	DefaultSlotsPerHost      = 4
	DefaultTargetSpares      = 2
	DefaultScaleOutThreshold = 1
	// Retire spares before the relay reaches its 15-minute idle timeout.
	DefaultSpareLifetime  = 12 * time.Minute
	DefaultDrainHeadroom  = 2
	DefaultSurplusWindow  = 15 * time.Minute
	DefaultMaxQueue       = 16
	DefaultAcquireTimeout = 30 * time.Second

	DefaultGuestMemMiB      = 1024
	DefaultGuestOverheadMiB = 18 // 2 MiB control page + 16 MiB vsock DMB
	DefaultGuestVCPUs       = 1
	DefaultHostMempoolMiB   = 5888
	DefaultHostVCPUs        = 4
)

var (
	ErrClosed            = errors.New("warmpool: pool closed")
	ErrCapacity          = hosted.ErrCapacity
	ErrSlotReserved      = errors.New("warmpool: uncertain boot holds slot")
	ErrHostUnavailable   = errors.New("warmpool: host unavailable")
	ErrHostLaunchRefused = errors.New("warmpool: host launch refused")
	ErrInvalidConfig     = errors.New("warmpool: invalid config")
)

type HostState string

const (
	HostStateLaunching   HostState = "launching"
	HostStateReady       HostState = "ready"
	HostStateDraining    HostState = "draining"
	HostStateTerminating HostState = "terminating"
	HostStateUnhealthy   HostState = "unhealthy"
)

type slotState uint8

const (
	slotFree slotState = iota
	slotBootingSpare
	slotReadySpare
	slotBootingClaim
	slotClaimed
	slotDestroying
	slotDestroyFailed
	slotReserved
)

type LaunchStatus string

const (
	LaunchDispatched LaunchStatus = "dispatched"
	LaunchConfirmed  LaunchStatus = "confirmed"
	LaunchFailed     LaunchStatus = "failed"
	LaunchTerminated LaunchStatus = "terminated"
)

type GuestSpec struct {
	MemMiB      int
	OverheadMiB int
	VCPUs       int
}

func DefaultGuestSpec() GuestSpec {
	return GuestSpec{
		MemMiB:      DefaultGuestMemMiB,
		OverheadMiB: DefaultGuestOverheadMiB,
		VCPUs:       DefaultGuestVCPUs,
	}
}

func (g GuestSpec) validate() error {
	if g.MemMiB < 1 {
		return fmt.Errorf("%w: guest mem_mib must be >= 1, got %d", ErrInvalidConfig, g.MemMiB)
	}
	if g.OverheadMiB < 0 {
		return fmt.Errorf("%w: guest overhead_mib must be >= 0, got %d", ErrInvalidConfig, g.OverheadMiB)
	}
	if g.VCPUs < 1 {
		return fmt.Errorf("%w: guest vcpus must be >= 1, got %d", ErrInvalidConfig, g.VCPUs)
	}
	return nil
}

type HostCapacity struct {
	Slots      int
	MempoolMiB int
	VCPUs      int
}

func (c HostCapacity) validate() error {
	if c.Slots < 1 {
		return fmt.Errorf("%w: host slots must be >= 1, got %d", ErrInvalidConfig, c.Slots)
	}
	if c.MempoolMiB < 1 {
		return fmt.Errorf("%w: host mempool_mib must be >= 1, got %d", ErrInvalidConfig, c.MempoolMiB)
	}
	if c.VCPUs < 1 {
		return fmt.Errorf("%w: host vcpus must be >= 1, got %d", ErrInvalidConfig, c.VCPUs)
	}
	return nil
}

func (c HostCapacity) EffectiveSlots(guest GuestSpec) int {
	memNeeded := guest.MemMiB + guest.OverheadMiB
	if c.Slots <= 0 || c.MempoolMiB <= 0 || c.VCPUs <= 0 || memNeeded <= 0 || guest.VCPUs <= 0 {
		return 0
	}
	return min(c.Slots, c.MempoolMiB/memNeeded, c.VCPUs/guest.VCPUs)
}

type HostInfo struct {
	HostID      string
	State       string
	ClientToken string
	Capacity    *HostCapacity
}

type LaunchTokenRecord struct {
	ClientToken string       `json:"client_token"`
	CreatedAt   time.Time    `json:"created_at"`
	Status      LaunchStatus `json:"status"`
	HostID      string       `json:"host_id,omitempty"`
}

type HostProvider interface {
	LaunchHost(ctx context.Context, clientToken string) (HostInfo, error)
	TerminateHost(ctx context.Context, hostID string) error
}

type HostLister interface {
	ListHosts(ctx context.Context) ([]HostInfo, error)
}

type AcquireOptions struct {
	Replacing    bool
	Timeout      *time.Duration
	ExcludeHosts []string
	ReleaseID    string
}

type CloseOptions struct {
	DestroyActive  bool
	TerminateHosts bool
}

type PoolStats struct {
	ReadyHosts         int
	LaunchingHosts     int
	DrainingHosts      int
	TerminatingHosts   int
	UnhealthyHosts     int
	UnresolvedLaunches int
	CapHosts           int
	MaxHosts           int
	Floor              int

	EligibleTotalSlots int
	EligibleFreeSlots  int
	ReadySpares        int
	BootingSpares      int
	UsableSlots        int
	UsableForNormal    int

	ActiveClaims           int
	ActiveClaimsOnDraining int
	BootingClaims          int
	DestroyingSlots        int
	DestroyFailedSlots     int
	ReservedSlots          int
	QueuedOpens            int
	QueuedReplacements     int

	AtHostCap          bool
	LastSlotReserved   bool
	SurplusSince       *time.Time
	DrainingHostIDs    []string
	ReadyHostIDs       []string
	PendingRelocations []string

	AcquiresTotal           int
	SpareHits               int
	ColdBoots               int
	ReplacementsTotal       int
	ReleasesTotal           int
	IdleExpirations         int
	BootFailures            int
	DestroyFailures         int
	HostLaunchesStarted     int
	HostLaunchesConfirmed   int
	HostLaunchesReconciled  int
	HostLaunchesFailed      int
	HostTerminations        int
	DrainsStarted           int
	DrainsCancelled         int
	BackpressureRejections  int
	QuotaRejections         int
	CrashBackoffRejections  int
	PausedReleaseRejections int
	AcquireTimeouts         int
	Closed                  bool
}
