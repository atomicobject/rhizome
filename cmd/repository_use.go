package cmd

import (
	"errors"
	"fmt"
	"os"
	"strings"

	initactions "github.com/atomicobject/rhizome/pkg/app/cli/init"
	"github.com/atomicobject/rhizome/pkg/app/repoexec"
	"github.com/atomicobject/rhizome/pkg/repositorytrust"
	"github.com/spf13/cobra"
)

func newRepositoryUseCmd() *cobra.Command {
	var listAll bool
	var resetFlag bool
	cmd := &cobra.Command{
		Use:   "use [dev|default|<executable>]",
		Short: "Choose which Rhizome executable runs for this worktree on this machine",
		Long: `Inspect or override which Rhizome executable runs for this worktree without
modifying .rhizome/config.yml. Overrides are stored locally under
~/.config/rhizome/local-overrides/ and apply to both Desktop and terminal rzm.

  rzm use              Show the active executable and any local override
  rzm use dev          Use the installed Rhizome Dev app for this worktree
  rzm use <path>       Use a specific Rhizome executable for this worktree
  rzm use default      Clear the local override and restore repository defaults
  rzm use --list       List all worktrees with local overrides on this machine`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			env := commandEnvFromContext(cmd.Context())
			if listAll {
				return printUseList(cmd, env)
			}
			cwd, err := env.Getwd()
			if err != nil {
				return err
			}
			exe, err := os.Executable()
			if err != nil {
				return err
			}
			if resetFlag {
				return printUseDefault(cmd, cwd)
			}
			if len(args) == 0 {
				return printUseStatus(cmd, env, cwd, exe)
			}
			switch choice := strings.TrimSpace(args[0]); choice {
			case "default", "reset", "off":
				return printUseDefault(cmd, cwd)
			case "dev":
				return printUseDev(cmd, env, cwd, exe)
			default:
				return printUseExecutable(cmd, cwd, choice)
			}
		},
	}
	cmd.Flags().BoolVar(&listAll, "list", false, "list all worktrees with local overrides on this machine")
	cmd.Flags().BoolVar(&resetFlag, "reset", false, "clear the local override for this worktree")
	return cmd
}

func useCheckoutRoot(cwd string) (string, error) {
	if checkout, err := repositoryCheckout(cwd); err == nil {
		return checkout, nil
	}
	return repositorytrust.CanonicalCheckout(cwd)
}

func printUseList(cmd *cobra.Command, env commandEnv) error {
	items, err := repoexec.ListOverrides(env.Config)
	if err != nil {
		return err
	}
	if len(items) == 0 {
		_, err = fmt.Fprintln(cmd.OutOrStdout(), "No local Rhizome executable overrides are active on this machine.")
		return err
	}
	for _, item := range items {
		status := item.Target
		if item.Missing {
			status = fmt.Sprintf("%s (missing)", item.Target)
		}
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\t%s\n", item.Override.Checkout, item.Override.Mode, status); err != nil {
			return err
		}
	}
	return nil
}

func printUseStatus(cmd *cobra.Command, env commandEnv, cwd, exe string) error {
	checkout, _ := useCheckoutRoot(cwd)
	status, err := repoexec.InspectOverrideStatus(cmd.Context(), env.Config, cwd, exe, checkout)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "Checkout:     %s\n", status.Checkout)
	fmt.Fprintf(out, "Authority:    %s\n", status.Plan.Authority)
	if status.Plan.RepoAuthority != "" && status.Plan.RepoAuthority != status.Plan.Authority {
		fmt.Fprintf(out, "Repo config:  %s", status.Plan.RepoAuthority)
		if status.Plan.PinnedVersion != "" {
			fmt.Fprintf(out, " (pinned %s)", status.Plan.PinnedVersion)
		}
		fmt.Fprintln(out)
	} else if status.Plan.PinnedVersion != "" {
		fmt.Fprintf(out, "Pinned:       %s\n", status.Plan.PinnedVersion)
	}
	if status.Plan.Override != nil {
		fmt.Fprintf(out, "Override:     %s", status.Plan.Override.Mode)
		if status.Plan.Override.AppRoot != "" {
			fmt.Fprintf(out, " (%s)", status.Plan.Override.AppRoot)
		} else if status.Plan.Override.Executable != "" {
			fmt.Fprintf(out, " (%s)", status.Plan.Override.Executable)
		}
		if status.Plan.OverrideMissing {
			fmt.Fprint(out, " [MISSING]")
		}
		fmt.Fprintln(out)
	}
	fmt.Fprintf(out, "Executable:   %s\n", status.Target)
	if status.Untrusted {
		fmt.Fprintln(out, "Trust:        not trusted (run `rzm trust` to inspect build)")
	} else if status.Build != nil {
		fmt.Fprintf(out, "Build:        %s\n", status.Build.Display())
	}
	return nil
}

func printUseDev(cmd *cobra.Command, env commandEnv, cwd, exe string) error {
	checkout, err := useCheckoutRoot(cwd)
	if err != nil {
		return err
	}
	outcome, err := repoexec.SetAppOverride(cmd.Context(), env.Config, checkout, repoexec.OverrideModeDevApp, exe, true)
	if err != nil {
		var missing *repoexec.OverrideMissingError
		if errors.As(err, &missing) {
			return errors.New("Rhizome Dev is not installed; install it with `make desktop-install-dev`, or pass an explicit path with `rzm use /path/to/rzm`")
		}
		return err
	}
	printOverrideSaved(cmd, "Using Rhizome Dev", outcome)
	return nil
}

func printUseExecutable(cmd *cobra.Command, cwd, rawPath string) error {
	checkout, err := useCheckoutRoot(cwd)
	if err != nil {
		return err
	}
	outcome, err := repoexec.SetExecutableOverride(cmd.Context(), checkout, cwd, rawPath, true)
	if err != nil {
		return err
	}
	printOverrideSaved(cmd, "Using custom executable", outcome)
	return nil
}

func printOverrideSaved(cmd *cobra.Command, heading string, outcome repoexec.OverrideSetOutcome) {
	label := outcome.Target
	if outcome.Build != nil {
		label = fmt.Sprintf("%s (%s)", outcome.Build.Display(), outcome.Target)
	}
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "%s for %s:\n  %s\n", heading, outcome.Saved.Checkout, label)
	fmt.Fprintln(out, "Saved locally on this machine; .rhizome/config.yml is unchanged.")
}

func printUseDefault(cmd *cobra.Command, cwd string) error {
	checkout, err := useCheckoutRoot(cwd)
	if err != nil {
		return err
	}
	canonical, removed, err := repoexec.ClearOverride(checkout)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if !removed {
		fmt.Fprintf(out, "No local override was set for %s.\n", canonical)
		return nil
	}
	fmt.Fprintf(out, "Cleared local Rhizome override for %s.\n", canonical)
	if notice, _, ok := initactions.DevRevertNotice(canonical); ok {
		fmt.Fprintf(out, "Note: %s\n", notice)
	}
	return nil
}
