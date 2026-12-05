package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
			store, err := repoexec.DefaultOverrideStore()
			if err != nil {
				return err
			}
			if listAll {
				return runUseList(cmd, store)
			}
			env := commandEnvFromContext(cmd.Context())
			cwd, err := env.Getwd()
			if err != nil {
				return err
			}
			exe, err := os.Executable()
			if err != nil {
				return err
			}
			if resetFlag {
				return runUseDefault(cmd, store, cwd)
			}
			if len(args) == 0 {
				return runUseStatus(cmd, cwd, exe)
			}
			choice := strings.TrimSpace(args[0])
			switch choice {
			case "default", "reset", "off":
				return runUseDefault(cmd, store, cwd)
			case "dev":
				return runUseDev(cmd, store, cwd, exe)
			default:
				return runUseExecutable(cmd, store, cwd, choice)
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

func runUseList(cmd *cobra.Command, store repoexec.OverrideStore) error {
	items, err := store.List()
	if err != nil {
		return err
	}
	if len(items) == 0 {
		_, err = fmt.Fprintln(cmd.OutOrStdout(), "No local Rhizome executable overrides are active on this machine.")
		return err
	}
	env := commandEnvFromContext(cmd.Context()).Config
	for _, ov := range items {
		target, _, _, missing := repoexec.ResolveOverride(env, ov)
		status := target
		if missing {
			status = fmt.Sprintf("%s (missing)", target)
		}
		if _, err := fmt.Fprintf(cmd.OutOrStdout(), "%s\t%s\t%s\n", ov.Checkout, ov.Mode, status); err != nil {
			return err
		}
	}
	return nil
}

func runUseStatus(cmd *cobra.Command, cwd, exe string) error {
	env := commandEnvFromContext(cmd.Context()).Config
	plan, err := repoexec.SelectWithEnv(env, cwd, exe)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	checkout, _ := useCheckoutRoot(cwd)
	fmt.Fprintf(out, "Checkout:     %s\n", checkout)
	fmt.Fprintf(out, "Authority:    %s\n", plan.Authority)
	if plan.RepoAuthority != "" && plan.RepoAuthority != plan.Authority {
		fmt.Fprintf(out, "Repo config:  %s", plan.RepoAuthority)
		if plan.PinnedVersion != "" {
			fmt.Fprintf(out, " (pinned %s)", plan.PinnedVersion)
		}
		fmt.Fprintln(out)
	} else if plan.PinnedVersion != "" {
		fmt.Fprintf(out, "Pinned:       %s\n", plan.PinnedVersion)
	}
	if plan.Override != nil {
		fmt.Fprintf(out, "Override:     %s", plan.Override.Mode)
		if plan.Override.AppRoot != "" {
			fmt.Fprintf(out, " (%s)", plan.Override.AppRoot)
		} else if plan.Override.Executable != "" {
			fmt.Fprintf(out, " (%s)", plan.Override.Executable)
		}
		if plan.OverrideMissing {
			fmt.Fprint(out, " [MISSING]")
		}
		fmt.Fprintln(out)
	}
	target := plan.Target
	if target == "" {
		target = exe
	}
	fmt.Fprintf(out, "Executable:   %s\n", target)
	if !plan.OverrideMissing && target != "" {
		canProbe := true
		if plan.Authority != "local-override" && !repoexec.SamePath(target, exe) {
			resolved := repoexec.Resolve(plan, repoexec.Caller{Executable: exe, ActsOnPin: true})
			if resolved.TrustRoot != "" {
				trustStore, storeErr := repositorytrust.DefaultStore()
				trusted := storeErr == nil
				if trusted {
					trusted, storeErr = trustStore.Trusted(resolved.TrustRoot)
					trusted = trusted && storeErr == nil
				}
				if !trusted {
					canProbe = false
					fmt.Fprintln(out, "Trust:        not trusted (run `rzm trust` to inspect build)")
				}
			}
		}
		if canProbe {
			if id, probeErr := repoexec.ProbeIdentity(context.Background(), target, checkout); probeErr == nil {
				fmt.Fprintf(out, "Build:        %s\n", id.Display())
			}
		}
	}
	return nil
}

func runUseDev(cmd *cobra.Command, store repoexec.OverrideStore, cwd, exe string) error {
	checkout, err := useCheckoutRoot(cwd)
	if err != nil {
		return err
	}
	env := commandEnvFromContext(cmd.Context()).Config
	ov := repoexec.LocalOverride{Mode: repoexec.OverrideModeDevApp}
	if root, dev, ok := repoexec.AppRootForExecutable(exe); ok && dev {
		ov.AppRoot = root
	}
	target, _, _, missing := repoexec.ResolveOverride(env, ov)
	if missing {
		return errors.New("Rhizome Dev is not installed; install it with `make desktop-install-dev`, or pass an explicit path with `rzm use /path/to/rzm`")
	}
	if ov.AppRoot == "" {
		if root, dev, ok := repoexec.AppRootForExecutable(target); ok && dev {
			ov.AppRoot = root
		}
	}
	saved, err := store.Set(checkout, ov)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	buildLabel := target
	if id, probeErr := repoexec.ProbeIdentity(context.Background(), target, checkout); probeErr == nil {
		buildLabel = fmt.Sprintf("%s (%s)", id.Display(), target)
	}
	fmt.Fprintf(out, "Using Rhizome Dev for %s:\n  %s\n", saved.Checkout, buildLabel)
	fmt.Fprintln(out, "Saved locally on this machine; .rhizome/config.yml is unchanged.")
	return nil
}

func runUseExecutable(cmd *cobra.Command, store repoexec.OverrideStore, cwd, rawPath string) error {
	checkout, err := useCheckoutRoot(cwd)
	if err != nil {
		return err
	}
	target := rawPath
	if !filepath.IsAbs(target) {
		target = filepath.Join(cwd, target)
	}
	target, err = filepath.Abs(target)
	if err != nil {
		return err
	}
	info, err := os.Stat(target)
	if err != nil {
		return fmt.Errorf("executable not found: %w", err)
	}
	if info.IsDir() {
		return fmt.Errorf("%s is a directory, not an executable", target)
	}
	saved, err := store.Set(checkout, repoexec.LocalOverride{
		Mode:       repoexec.OverrideModeExecutable,
		Executable: target,
	})
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	buildLabel := target
	if id, probeErr := repoexec.ProbeIdentity(context.Background(), target, checkout); probeErr == nil {
		buildLabel = fmt.Sprintf("%s (%s)", id.Display(), target)
	}
	fmt.Fprintf(out, "Using custom executable for %s:\n  %s\n", saved.Checkout, buildLabel)
	fmt.Fprintln(out, "Saved locally on this machine; .rhizome/config.yml is unchanged.")
	return nil
}

func runUseDefault(cmd *cobra.Command, store repoexec.OverrideStore, cwd string) error {
	checkout, err := useCheckoutRoot(cwd)
	if err != nil {
		return err
	}
	canonical, removed, err := store.Clear(checkout)
	if err != nil {
		return err
	}
	out := cmd.OutOrStdout()
	if !removed {
		fmt.Fprintf(out, "No local Rhizome override was set for %s.\n", canonical)
		return nil
	}
	fmt.Fprintf(out, "Cleared local Rhizome override for %s.\n", canonical)
	if writtenBy, ok := initactions.ReadGeneratedFilesWriter(canonical); ok && writtenBy.BuildIdentity().IsDev() {
		fmt.Fprintf(out, "Note: generated files in this worktree were last updated by a dev build (%s). Check `git status` if you want to revert starter files to match the repository pin.\n", writtenBy.BuildIdentity().Display())
	}
	return nil
}
