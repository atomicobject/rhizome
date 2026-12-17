package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/aws/aws-sdk-go-v2/config"

	guard "github.com/atomicobject/rhizome/tools/cloudproto/aws/guard_assets"
)

type clientsLoader func(ctx context.Context, profile string) (guard.Clients, error)

func main() {
	os.Exit(runCLI(context.Background(), os.Args[1:], loadDefaultClients, os.Stdout, os.Stderr))
}

func loadDefaultClients(ctx context.Context, profile string) (guard.Clients, error) {
	// Disable EC2 IMDS and custom endpoint overrides so CLI recovery targets real us-east-1 endpoints.
	if err := os.Setenv("AWS_EC2_METADATA_DISABLED", "true"); err != nil {
		return guard.Clients{}, err
	}
	if err := os.Setenv("AWS_IGNORE_CONFIGURED_ENDPOINT_URLS", "true"); err != nil {
		return guard.Clients{}, err
	}
	loadOpts := []func(*config.LoadOptions) error{
		config.WithRegion(guard.Region),
	}
	if profile != "" {
		loadOpts = append(loadOpts, config.WithSharedConfigProfile(profile))
	}
	cfg, err := config.LoadDefaultConfig(ctx, loadOpts...)
	if err != nil {
		return guard.Clients{}, fmt.Errorf("load aws config: %w", err)
	}
	return guard.NewClientsFromConfig(cfg)
}

func runCLI(ctx context.Context, args []string, loader clientsLoader, stdout, stderr io.Writer, opts ...guard.Option) int {
	fs := flag.NewFlagSet("guard-cleanup", flag.ContinueOnError)
	fs.SetOutput(stderr)
	runID := fs.String("run", "", "Run ID (rzm-<12 lower hex>)")
	account := fs.String("account", "", "Verified 12-digit AWS account ID")
	profile := fs.String("profile", "", "Optional AWS shared config profile")
	inventoryOnly := fs.Bool("inventory-only", false, "Enumerate owned residual resources and pending KMS deletions without mutating")
	keepGuard := fs.Bool("keep-guard", false, "Leave the expiry cleanup Lambda and EventBridge schedule installed")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *runID == "" || *account == "" || fs.NArg() > 0 {
		fmt.Fprintln(stderr, "Usage: guard-cleanup --run rzm-<12-lower-hex> --account <12-digit-account> [--profile <name>] [--inventory-only] [--keep-guard]")
		return 2
	}
	if _, err := guard.ValidateRunID(*runID); err != nil {
		fmt.Fprintf(stderr, "ERROR: %v\n", err)
		return 2
	}
	if _, err := guard.ValidateAccountID(*account); err != nil {
		fmt.Fprintf(stderr, "ERROR: %v\n", err)
		return 2
	}

	clients, err := loader(ctx, *profile)
	if err != nil {
		fmt.Fprintf(stderr, "ERROR: %v\n", err)
		return 2
	}

	if *inventoryOnly {
		inv, err := guard.CollectInventory(ctx, clients, *runID, *account, false, opts...)
		if err != nil {
			fmt.Fprintf(stderr, "ERROR: %v\n", err)
			return 2
		}
		if err := writeIndentedJSON(stdout, inv); err != nil {
			fmt.Fprintf(stderr, "ERROR: %v\n", err)
			return 2
		}
		if inv.IsClean() {
			return 0
		}
		return 1
	}

	report, err := guard.RunCleanup(ctx, clients, *runID, *account, *keepGuard, false, opts...)
	if err != nil {
		var resErr *guard.ResidualResourcesError
		if errors.As(err, &resErr) {
			if resErr.Report != nil {
				_ = writeIndentedJSON(stdout, resErr.Report)
			} else if resErr.Inventory != nil {
				_ = writeIndentedJSON(stdout, resErr.Inventory)
			}
			fmt.Fprintf(stderr, "ERROR: %v\n", err)
			return 1
		}
		fmt.Fprintf(stderr, "ERROR: %v\n", err)
		return 2
	}
	if err := writeIndentedJSON(stdout, report); err != nil {
		fmt.Fprintf(stderr, "ERROR: %v\n", err)
		return 2
	}
	return 0
}

func writeIndentedJSON(w io.Writer, v any) error {
	raw, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, string(raw))
	return err
}
