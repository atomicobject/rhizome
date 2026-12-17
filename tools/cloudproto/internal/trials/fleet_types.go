package trials

import (
	"context"
	"fmt"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

const (
	HealthProbeIdle         = 30 * time.Second
	DefaultFleetTimeout     = 300 * time.Second
	DefaultFleetIdle        = 900 * time.Second
	DefaultMaintainInterval = 5 * time.Second
)

type LeaseState uint8

const (
	LeaseAbsent LeaseState = iota
	LeaseStarting
	LeaseReady
	LeaseDraining
)

func (s LeaseState) String() string {
	switch s {
	case LeaseAbsent:
		return "absent"
	case LeaseStarting:
		return "starting"
	case LeaseReady:
		return "ready"
	case LeaseDraining:
		return "draining"
	default:
		return fmt.Sprintf("unknown(%d)", s)
	}
}

type LeaseInfo struct {
	State      LeaseState
	Generation int64
}

// FleetBackend manages temporary reader tasks and host capacity for one cloud driver.
type FleetBackend interface {
	Start(ctx context.Context, vault string) (string, error)
	Stop(ctx context.Context, handle string) error
	Lose(ctx context.Context, handle string) error
	Healthy(ctx context.Context, handle string) (bool, error)
	Hosts(ctx context.Context) ([]string, error)
	Floor(ctx context.Context, count int) ([]string, error)
}

// Authorizer checks and revokes per-subject vault permissions.
type Authorizer interface {
	Authorize(ctx context.Context, subject, vault, operation string) error
	Revoke(ctx context.Context, subject string) error
}

// FleetReader is satisfied by hosted.Guest and any reader session handling requests.
type FleetReader interface {
	Request(ctx context.Context, subject, operation, value string, check hosted.Authorize) (hosted.Reply, error)
}

type ConnectFunc func(ctx context.Context, vault string, generation int64, check hosted.Authorize) (FleetReader, error)
type BeforeStartFunc func(ctx context.Context, vault string) error
type EventFunc func(event string, fields map[string]any)

type FleetConfig struct {
	Backend     FleetBackend
	Identity    Authorizer
	Vaults      []string
	Connect     ConnectFunc
	Clock       func() time.Time
	Timeout     time.Duration
	Idle        time.Duration
	BeforeStart BeforeStartFunc
	Emit        EventFunc
}
