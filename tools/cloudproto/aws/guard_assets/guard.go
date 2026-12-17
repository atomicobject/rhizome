package guard

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/iam"
)

type Guard struct {
	clients          Clients
	run              string
	account          string
	region           string
	ttl              time.Duration
	availabilityZone string
	rehearsalDelay   time.Duration
	pollInterval     time.Duration
	waitTimeout      time.Duration
	clock            func() time.Time
	sleep            func(context.Context, time.Duration) error
	customSleep      bool

	caller          CallerIdentity
	bucket          string
	network         map[string]string
	networkDetails  *NetworkDetails
	created         *CreatedInfrastructure
	guardInfo       *GuardInstallation
	deadline        time.Time
	rehearsed       bool
	rehearsalReport *RehearsalReport
	closeReport     *CleanupReport
	eventAuthSecret string
}

// New validates run, account, and region without network I/O; every lifecycle
// method verifies STS caller identity with its context before mutating AWS.
func New(cfg aws.Config, run, account string) (*Guard, error) {
	return NewWithOptions(cfg, run, account)
}

func NewWithOptions(cfg aws.Config, run, account string, opts ...Option) (*Guard, error) {
	clients, err := NewClientsFromConfig(cfg)
	if err != nil {
		return nil, err
	}
	return NewWithClients(clients, run, account, opts...)
}

func NewWithClients(clients Clients, run, account string, opts ...Option) (*Guard, error) {
	if err := clients.validate(); err != nil {
		return nil, err
	}
	validRun, err := ValidateRunID(run)
	if err != nil {
		return nil, err
	}
	validAccount, err := ValidateAccountID(account)
	if err != nil {
		return nil, err
	}
	cfg, err := applyOptions(opts)
	if err != nil {
		return nil, err
	}
	return &Guard{
		clients:          clients,
		run:              validRun,
		account:          validAccount,
		region:           Region,
		ttl:              cfg.ttl,
		availabilityZone: cfg.availabilityZone,
		rehearsalDelay:   cfg.rehearsalDelay,
		pollInterval:     cfg.pollInterval,
		waitTimeout:      cfg.waitTimeout,
		clock:            cfg.clock,
		sleep:            cfg.sleep,
		customSleep:      cfg.customSleep,
		network:          map[string]string{},
	}, nil
}

func (g *Guard) Run() string            { return g.run }
func (g *Guard) Account() string        { return g.account }
func (g *Guard) Region() string         { return g.region }
func (g *Guard) Caller() CallerIdentity { return g.caller }
func (g *Guard) Bucket() string         { return g.bucket }
func (g *Guard) Deadline() time.Time    { return g.deadline }
func (g *Guard) Rehearsed() bool        { return g.rehearsed }

func (g *Guard) Network() map[string]string {
	return cloneStringMap(g.network)
}

func (g *Guard) NetworkDetails() *NetworkDetails {
	if g.networkDetails == nil {
		return nil
	}
	cp := *g.networkDetails
	cp.ReservedENIIDs = append([]string(nil), g.networkDetails.ReservedENIIDs...)
	return &cp
}

func (g *Guard) Created() *CreatedInfrastructure {
	if g.created == nil {
		return nil
	}
	cp := *g.created
	cp.Network = cloneStringMap(g.created.Network)
	cp.Details.ReservedENIIDs = append([]string(nil), g.created.Details.ReservedENIIDs...)
	return &cp
}

func (g *Guard) Installation() *GuardInstallation {
	if g.guardInfo == nil {
		return nil
	}
	cp := *g.guardInfo
	return &cp
}

func (g *Guard) RehearsalReport() *RehearsalReport {
	if g.rehearsalReport == nil {
		return nil
	}
	cp := *g.rehearsalReport
	return &cp
}

func (g *Guard) CloseReport() *CleanupReport {
	if g.closeReport == nil {
		return nil
	}
	cp := *g.closeReport
	return &cp
}

func (g *Guard) Cleaner() *RunCleaner {
	return &RunCleaner{
		clients:      g.clients,
		run:          g.run,
		account:      g.account,
		pollInterval: g.pollInterval,
		waitTimeout:  g.waitTimeout,
		clock:        g.clock,
		sleep:        g.sleep,
		customSleep:  g.customSleep,
	}
}

func (g *Guard) waitUntil(ctx context.Context, predicate func() (bool, error), timeout time.Duration) (bool, error) {
	return waitUntilLoop(ctx, predicate, timeout, g.pollInterval, g.sleep, g.customSleep)
}

func (g *Guard) VerifyAccount(ctx context.Context) (CallerIdentity, error) {
	caller, err := VerifyAccount(ctx, g.clients.STS, g.clients.Region, g.account)
	if err != nil {
		return CallerIdentity{}, err
	}
	g.caller = caller
	return caller, nil
}

func (g *Guard) VerifyServiceLinkedRoles(ctx context.Context, roleNames ...string) (map[string]string, error) {
	if _, err := g.VerifyAccount(ctx); err != nil {
		return nil, err
	}
	if len(roleNames) == 0 {
		roleNames = DefaultServiceLinkedRoles
	}
	found := make(map[string]string, len(roleNames))
	var missing []string
	for _, roleName := range roleNames {
		out, err := g.clients.IAM.GetRole(ctx, &iam.GetRoleInput{RoleName: aws.String(roleName)})
		if err != nil {
			if IsNotFound(err) {
				missing = append(missing, roleName)
				continue
			}
			return nil, wrapGuardError(ErrPrerequisite, fmt.Sprintf("unable to verify service-linked role %s", roleName), err)
		}
		if out.Role != nil {
			found[roleName] = aws.ToString(out.Role.Arn)
		} else {
			found[roleName] = ""
		}
	}
	if len(missing) > 0 {
		return nil, newTypedError(ErrPrerequisite, fmt.Sprintf("required service-linked role(s) missing (will not create or modify shared roles): %s", strings.Join(missing, ", ")))
	}
	return found, nil
}

func (g *Guard) ReservationEvent(ctx context.Context, taskARN string) (map[string]any, error) {
	if _, err := g.VerifyAccount(ctx); err != nil {
		return nil, err
	}
	if _, err := g.requireInstalledGuard(ctx); err != nil {
		return nil, err
	}
	secret, err := ValidateEventAuthSecret(g.eventAuthSecret)
	if err != nil {
		return nil, err
	}
	return SignEventPayload(secret, map[string]any{
		"reason":        "reservation",
		"task":          taskARN,
		"run":           g.run,
		"region":        Region,
		"account":       g.account,
		"keep_guard":    true,
		"not_after_utc": FormatUTC(g.clock().UTC().Add(2 * time.Minute)),
	})
}

func (g *Guard) Inventory(ctx context.Context) (*InventoryReport, error) {
	return g.InventoryWithOptions(ctx, false)
}

func (g *Guard) InventoryWithOptions(ctx context.Context, excludeGuard bool) (*InventoryReport, error) {
	if _, err := g.VerifyAccount(ctx); err != nil {
		return nil, err
	}
	return g.Cleaner().CollectInventory(ctx, excludeGuard)
}

func (g *Guard) Close(ctx context.Context) error {
	_, err := g.CloseWithReport(ctx)
	return err
}

func (g *Guard) CloseWithReport(ctx context.Context) (*CleanupReport, error) {
	if _, err := g.VerifyAccount(ctx); err != nil {
		return nil, err
	}
	report, err := g.Cleaner().Cleanup(ctx, false, false)
	if report != nil {
		g.closeReport = report
	}
	if err != nil {
		return report, err
	}
	g.bucket = ""
	g.network = map[string]string{}
	g.networkDetails = nil
	g.created = nil
	g.guardInfo = nil
	g.eventAuthSecret = ""
	return report, nil
}
