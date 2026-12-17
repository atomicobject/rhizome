package guard

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
)

type RunCleaner struct {
	clients      Clients
	run          string
	account      string
	pollInterval time.Duration
	waitTimeout  time.Duration
	clock        func() time.Time
	sleep        func(context.Context, time.Duration) error
	customSleep  bool
}

func NewCleaner(cfg aws.Config, run, account string, opts ...Option) (*RunCleaner, error) {
	clients, err := NewClientsFromConfig(cfg)
	if err != nil {
		return nil, err
	}
	return NewCleanerWithClients(clients, run, account, opts...)
}

func NewCleanerWithClients(clients Clients, run, account string, opts ...Option) (*RunCleaner, error) {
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
	return &RunCleaner{
		clients:      clients,
		run:          validRun,
		account:      validAccount,
		pollInterval: cfg.pollInterval,
		waitTimeout:  cfg.waitTimeout,
		clock:        cfg.clock,
		sleep:        cfg.sleep,
		customSleep:  cfg.customSleep,
	}, nil
}

func (c *RunCleaner) Verify(ctx context.Context) (CallerIdentity, error) {
	return VerifyAccount(ctx, c.clients.STS, c.clients.Region, c.account)
}

func (c *RunCleaner) waitUntil(ctx context.Context, predicate func() (bool, error), timeout time.Duration) (bool, error) {
	return waitUntilLoop(ctx, predicate, timeout, c.pollInterval, c.sleep, c.customSleep)
}

func (c *RunCleaner) Cleanup(ctx context.Context, keepGuard, invokedInLambda bool) (*CleanupReport, error) {
	identity, err := c.Verify(ctx)
	if err != nil {
		return nil, err
	}
	actions := []string{}
	errs := []string{}

	if err := c.drainAndDeleteECS(ctx, &actions, &errs); err != nil {
		return nil, err
	}
	retainManaged := len(errs) > 0

	if err := c.terminateDirectEC2Instances(ctx, &actions, &errs); err != nil {
		return nil, err
	}
	if err := c.emptyECRRepositories(ctx, &actions, &errs, false); err != nil {
		return nil, err
	}
	if err := c.emptyAllOwnedBuckets(ctx, &actions, &errs, false); err != nil {
		return nil, err
	}
	if err := c.deleteWorkloadStacks(ctx, &actions, &errs, retainManaged); err != nil {
		return nil, err
	}
	if !retainManaged {
		if err := c.emptyECRRepositories(ctx, &actions, &errs, true); err != nil {
			return nil, err
		}
	}
	if err := c.terminateDirectEC2Instances(ctx, &actions, &errs); err != nil {
		return nil, err
	}
	if err := c.deleteNonGuardLambdasSchedulesLogsIAM(ctx, &actions, &errs, retainManaged); err != nil {
		return nil, err
	}
	if err := c.scheduleOwnedKMSDeletions(ctx, &actions, &errs, false, ""); err != nil {
		return nil, err
	}

	// Host-subnet reservation ENIs stay intact until ECS and <run>-managed delete (AWS-01).
	if err := c.deleteNetworkAndStorage(ctx, &actions, &errs); err != nil {
		return nil, err
	}
	if err := c.retireTaskDefinitions(ctx, &actions, &errs, invokedInLambda); err != nil {
		return nil, err
	}

	preGuardInv, err := c.CollectInventory(ctx, true)
	if err != nil {
		return nil, err
	}
	if keepGuard {
		report := &CleanupReport{
			Run:             c.run,
			Account:         c.account,
			Region:          Region,
			VerifiedAccount: identity.Account,
			KeepGuard:       true,
			GuardRemoved:    false,
			Actions:         actions,
			Errors:          errs,
			Inventory:       *preGuardInv,
		}
		if !report.IsClean() {
			return report, &ResidualResourcesError{Message: FormatResidualError(report), Report: report}
		}
		return report, nil
	}

	if !preGuardInv.IsClean() || len(errs) > 0 {
		report := &CleanupReport{
			Run:             c.run,
			Account:         c.account,
			Region:          Region,
			VerifiedAccount: identity.Account,
			KeepGuard:       false,
			GuardRemoved:    false,
			Actions:         actions,
			Errors:          errs,
			Inventory:       *preGuardInv,
		}
		return report, &ResidualResourcesError{
			Message: "Keeping expiry guard armed because non-guard cleanup is unclean: " + FormatResidualError(report),
			Report:  report,
		}
	}

	if err := c.removeGuardResources(ctx, &actions, &errs, invokedInLambda); err != nil {
		return nil, err
	}
	finalInv := preGuardInv
	if !invokedInLambda {
		finalInv, err = c.CollectInventory(ctx, false)
		if err != nil {
			return nil, err
		}
	}
	guardRemoved := !invokedInLambda && len(errs) == 0 && finalInv.IsClean()
	report := &CleanupReport{
		Run:             c.run,
		Account:         c.account,
		Region:          Region,
		VerifiedAccount: identity.Account,
		KeepGuard:       false,
		GuardRemoved:    guardRemoved,
		Actions:         actions,
		Errors:          errs,
		Inventory:       *finalInv,
	}
	if !report.IsClean() {
		return report, &ResidualResourcesError{Message: FormatResidualError(report), Report: report}
	}
	return report, nil
}

func FormatResidualError(report *CleanupReport) string {
	parts := make([]string, 0, 3)
	if len(report.Errors) > 0 {
		limit := min(5, len(report.Errors))
		parts = append(parts, fmt.Sprintf("%d error(s): %s", len(report.Errors), strings.Join(report.Errors[:limit], "; ")))
	}
	if len(report.Inventory.Residual) > 0 {
		limit := min(10, len(report.Inventory.Residual))
		items := make([]string, 0, limit)
		for _, r := range report.Inventory.Residual[:limit] {
			if r.State != "" {
				items = append(items, fmt.Sprintf("%s:%s:%s(%s)", r.Service, r.Kind, r.Identifier, r.State))
			} else {
				items = append(items, fmt.Sprintf("%s:%s:%s", r.Service, r.Kind, r.Identifier))
			}
		}
		parts = append(parts, fmt.Sprintf("%d residual resource(s): %s", len(report.Inventory.Residual), strings.Join(items, ", ")))
	}
	if len(report.Inventory.PendingDeletions) > 0 {
		parts = append(parts, fmt.Sprintf("%d KMS key(s) pending deletion", len(report.Inventory.PendingDeletions)))
	}
	if len(parts) == 0 {
		return "cleanup verification failed"
	}
	return strings.Join(parts, " | ")
}

func RunCleanup(ctx context.Context, clients Clients, run, account string, keepGuard, invokedInLambda bool, opts ...Option) (*CleanupReport, error) {
	cleaner, err := NewCleanerWithClients(clients, run, account, opts...)
	if err != nil {
		return nil, err
	}
	return cleaner.Cleanup(ctx, keepGuard, invokedInLambda)
}

func RunRehearsalCleanup(ctx context.Context, clients Clients, run, account, rehearsalID string, invokedInLambda bool, opts ...Option) (*CleanupReport, error) {
	cleaner, err := NewCleanerWithClients(clients, run, account, opts...)
	if err != nil {
		return nil, err
	}
	return cleaner.CleanupRehearsal(ctx, rehearsalID, invokedInLambda)
}

func CollectInventory(ctx context.Context, clients Clients, run, account string, excludeGuard bool, opts ...Option) (*InventoryReport, error) {
	cleaner, err := NewCleanerWithClients(clients, run, account, opts...)
	if err != nil {
		return nil, err
	}
	return cleaner.CollectInventory(ctx, excludeGuard)
}
