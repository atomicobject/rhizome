package trials

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

const (
	DefaultRegion     = "us-east-1"
	MaxHours          = 2
	CostLimitUSD      = 25.0
	MaxRequests       = 80_000
	MaxBytes          = int64(8) * 1024 * 1024 * 1024
	MaxStarts         = 30
	RelayRequests     = 12_000
	CleanupReserve    = 15 * time.Minute
	DefaultChunkBytes = 4 * 1024 * 1024
)

var (
	ScaleOutFixtureCounts = []int{4000, 16, 16, 16, 16, 16, 16, 16}
	accountIDPattern      = regexp.MustCompile(`^[0-9]{12}$`)
	activeInstanceStates  = []string{"pending", "running", "stopping", "stopped", "shutting-down"}
)

// Forecast returns planning allowances in USD for one cloud experiment arm.
func Forecast() map[string]float64 {
	return map[string]float64{
		"hosts_including_ecs": float64(2*MaxHours) * 0.20,
		"volumes_and_images":  1.0,
		"nat_and_addresses":   float64(MaxHours) * 0.15,
		"transfer":            (float64(MaxBytes) / (1024 * 1024 * 1024)) * 0.25,
		"workstation_api_including_lambda_policy": float64(MaxRequests) * 0.000025,
		"relay_s3":           float64(MaxStarts*RelayRequests) * 0.000006,
		"keys_and_logs":      2.0,
		"retry_and_teardown": 2.0,
	}
}

func ForecastTotalUSD() float64 {
	total := 0.0
	for _, v := range Forecast() {
		total += v
	}
	return total
}

type BudgetCheck struct {
	Size    int64
	Attempt bool
	Launch  bool
}

type BudgetSnapshot struct {
	Requests    int64
	Transferred int64
	Launches    int64
	Cleanup     bool
}

// Limits enforces local request, transfer, launch, and runtime budgets across
// all cloud clients while disarming admission checks during teardown.
type Limits struct {
	mu          sync.Mutex
	started     time.Time
	clock       func() time.Time
	maxRequests int64
	maxBytes    int64
	maxStarts   int64
	maxRuntime  time.Duration
	requests    int64
	transferred int64
	launches    int64
	cleanup     bool
}

type LimitsConfig struct {
	Started     time.Time
	Clock       func() time.Time
	Requests    int64
	Transferred int64
	Launches    int64
	MaxRequests int64
	MaxBytes    int64
	MaxStarts   int64
	MaxRuntime  time.Duration
}

func NewLimits(cfg LimitsConfig) *Limits {
	clock := cfg.Clock
	if clock == nil {
		clock = time.Now
	}
	started := cfg.Started
	if started.IsZero() {
		started = clock()
	}
	maxReq := cfg.MaxRequests
	if maxReq <= 0 {
		maxReq = MaxRequests
	}
	maxBytes := cfg.MaxBytes
	if maxBytes <= 0 {
		maxBytes = MaxBytes
	}
	maxStarts := cfg.MaxStarts
	if maxStarts <= 0 {
		maxStarts = MaxStarts
	}
	maxRuntime := cfg.MaxRuntime
	if maxRuntime <= 0 {
		maxRuntime = time.Duration(MaxHours)*time.Hour - CleanupReserve
	}
	return &Limits{
		started:     started,
		clock:       clock,
		maxRequests: maxReq,
		maxBytes:    maxBytes,
		maxStarts:   maxStarts,
		maxRuntime:  maxRuntime,
		requests:    cfg.Requests,
		transferred: cfg.Transferred,
		launches:    cfg.Launches,
	}
}

func (l *Limits) Check(in BudgetCheck) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.cleanup {
		return nil
	}
	if in.Size < 0 {
		return fmt.Errorf("%w: negative transfer size", ErrInvalidInput)
	}
	if in.Attempt {
		l.requests++
	}
	l.transferred += in.Size
	if in.Launch {
		l.launches++
	}
	if l.requests > l.maxRequests || l.transferred > l.maxBytes {
		return fmt.Errorf("%w: driver request or transfer limit", ErrBudgetExceeded)
	}
	if l.launches > l.maxStarts {
		return fmt.Errorf("%w: relay activation limit", ErrBudgetExceeded)
	}
	if l.clock().Sub(l.started) >= l.maxRuntime {
		return deadlineErr("reserve remaining time for cleanup")
	}
	return nil
}

// BeginCleanup disarms budget checks so exhausted workloads never block deletion.
func (l *Limits) BeginCleanup() {
	l.mu.Lock()
	l.cleanup = true
	l.mu.Unlock()
}

func (l *Limits) Snapshot() BudgetSnapshot {
	l.mu.Lock()
	defer l.mu.Unlock()
	return BudgetSnapshot{
		Requests:    l.requests,
		Transferred: l.transferred,
		Launches:    l.launches,
		Cleanup:     l.cleanup,
	}
}

// RemainingBytes returns the remaining transfer allowance and whether transfer
// enforcement is active (false once cleanup mode begins).
func (l *Limits) RemainingBytes() (int64, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.cleanup {
		return 0, false
	}
	if l.transferred >= l.maxBytes {
		return 0, true
	}
	return l.maxBytes - l.transferred, true
}

// WithCleanup guarantees limits.BeginCleanup runs before cleanup executes even
// when fn exhausts the workload budget.
func WithCleanup(limits *Limits, fn func() error, cleanup func() error) error {
	var runErr, cleanupErr error
	func() {
		defer func() {
			if limits != nil {
				limits.BeginCleanup()
			}
			if cleanup != nil {
				cleanupErr = cleanup()
			}
		}()
		if fn != nil {
			runErr = fn()
		}
	}()
	return errors.Join(runErr, cleanupErr)
}

type CallerIdentity struct {
	Account string
	ARN     string
}

type InstanceTypeInfo struct {
	InstanceType         string
	NitroEnclavesSupport string
	Architectures        []string
}

// PreflightClient is the cloud-adapter boundary verified before any live run.
type PreflightClient interface {
	Region() string
	STSEndpoint() string
	CallerIdentity(ctx context.Context) (CallerIdentity, error)
	CheckRole(ctx context.Context, roleName string) error
	DescribeInstanceTypes(ctx context.Context, types []string) ([]InstanceTypeInfo, error)
}

func VerifyAccount(ctx context.Context, client PreflightClient, expectedAccount string) (string, error) {
	if client == nil {
		return "", fmt.Errorf("%w: preflight client is required", ErrInvalidInput)
	}
	if !accountIDPattern.MatchString(expectedAccount) || client.Region() != DefaultRegion {
		return "", fmt.Errorf("%w: expected a confirmed account and the experiment region", ErrInvalidInput)
	}
	wantEndpoint := "https://sts." + DefaultRegion + ".amazonaws.com"
	if client.STSEndpoint() != wantEndpoint {
		return "", fmt.Errorf("%w: unexpected STS endpoint", ErrInvalidInput)
	}
	caller, err := client.CallerIdentity(ctx)
	if err != nil {
		return "", err
	}
	if caller.Account != expectedAccount || strings.HasSuffix(caller.ARN, ":root") {
		return "", fmt.Errorf("%w: wrong AWS account or root credentials", hosted.ErrDenied)
	}
	return caller.ARN, nil
}

func Preflight(
	ctx context.Context,
	client PreflightClient,
	expectedAccount, runtimeMode string,
	allowECSComputeRole bool,
) (string, error) {
	principal, err := VerifyAccount(ctx, client, expectedAccount)
	if err != nil {
		return "", err
	}
	if runtimeMode == "managed" {
		for _, role := range []string{"AWSServiceRoleForECS", "AWSServiceRoleForECSCompute"} {
			if role == "AWSServiceRoleForECSCompute" && allowECSComputeRole {
				continue
			}
			if err := client.CheckRole(ctx, role); err != nil {
				return "", err
			}
		}
	}
	infos, err := client.DescribeInstanceTypes(ctx, []string{"m6g.large", "c6g.large"})
	if err != nil {
		return "", err
	}
	eligible := false
	for _, info := range infos {
		if info.NitroEnclavesSupport == "supported" && slices.Contains(info.Architectures, "arm64") {
			eligible = true
			break
		}
	}
	if !eligible {
		return "", errors.New("no eligible Graviton instance")
	}
	amount := 2 * ForecastTotalUSD()
	if math.IsNaN(amount) || math.IsInf(amount, 0) || amount >= CostLimitUSD {
		return "", errors.New("forecast exceeds experiment limit")
	}
	return principal, nil
}

type HostInventory struct {
	Instances int
	HasMore   bool
}

// HostInventoryClient counts physical EC2 hosts in the experiment subnet.
type HostInventoryClient interface {
	DescribeSubnetInstances(ctx context.Context, subnet string, states []string) (HostInventory, error)
}

func PhysicalHostCount(ctx context.Context, client HostInventoryClient, subnet string) (int, error) {
	if client == nil || strings.TrimSpace(subnet) == "" {
		return 0, fmt.Errorf("%w: host inventory client and subnet are required", ErrInvalidInput)
	}
	inv, err := client.DescribeSubnetInstances(ctx, subnet, slices.Clone(activeInstanceStates))
	if err != nil {
		return 0, err
	}
	if inv.HasMore {
		return 0, errors.New("unexpected instance inventory size")
	}
	return inv.Instances, nil
}
