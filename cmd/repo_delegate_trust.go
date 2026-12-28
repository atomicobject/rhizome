package cmd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	initactions "github.com/atomicobject/rhizome/pkg/app/cli/init"
	"github.com/atomicobject/rhizome/pkg/app/repoexec"
	"github.com/atomicobject/rhizome/pkg/repositorytrust"
	"github.com/atomicobject/rhizome/pkg/vault/version"
	"github.com/spf13/pflag"
)

// main loads repository dotenv files after package initialization. Only the
// calling process may opt out of delegation; repository files cannot grant
// themselves an execution bypass.
var repoDelegationDisabledAtStartup = repoDelegationBlockedByEnv()

func maybeDelegateToRepoBinary(args []string) repoDelegateDecision {
	if repoDelegationDisabledAtStartup || IsOfflineDiagnosticsInvocation(args) {
		return repoDelegateDecision{}
	}
	cwd, err := os.Getwd()
	if err != nil {
		return repoDelegateDecision{Err: err}
	}
	exe, err := os.Executable()
	if err != nil {
		return repoDelegateDecision{Err: err}
	}
	checkout, required, err := repoexec.TrustRequirement(args, cwd, exe)
	if err != nil {
		return repoDelegateDecision{Err: err}
	}
	if !required {
		// The preflight proved this invocation has no repository-selected handoff.
		// Do not resolve it again: repository files may change between checks.
		// Only the Dev app's rzm, which the checkout never chooses, remains.
		return guardDelegatedInit(args, cwd, checkout, devAppDecision(args, cwd, exe))
	}
	store, err := repositorytrust.DefaultStore()
	if err != nil {
		return repoDelegateDecision{Err: err}
	}
	var confirm func(string) (bool, error)
	if isInteractive(os.Stdin) {
		confirm = repositoryTrustPrompt(os.Stdin, os.Stderr)
	}
	return repoDelegateDecisionForRequiredTrust(args, cwd, exe, checkout, store, confirm)
}

func repoDelegateDecisionForTrust(
	args []string,
	cwd string,
	exe string,
	store repositorytrust.Store,
	confirm func(string) (bool, error),
) repoDelegateDecision {
	if IsOfflineDiagnosticsInvocation(args) {
		return repoDelegateDecision{}
	}
	checkout, required, err := repoexec.TrustRequirement(args, cwd, exe)
	if err != nil {
		return repoDelegateDecision{Err: err}
	}
	if !required {
		return guardDelegatedInit(args, cwd, checkout, devAppDecision(args, cwd, exe))
	}
	return repoDelegateDecisionForRequiredTrust(args, cwd, exe, checkout, store, confirm)
}

func devAppDecision(args []string, cwd, exe string) repoDelegateDecision {
	if target := repoexec.DevAppHandoff(args, cwd, exe); target != "" {
		return repoDelegateDecision{Delegate: true, Target: target}
	}
	return repoDelegateDecision{}
}

func repoDelegateDecisionForRequiredTrust(
	args []string,
	cwd string,
	exe string,
	checkout string,
	store repositorytrust.Store,
	confirm func(string) (bool, error),
) repoDelegateDecision {
	trusted, err := store.Trusted(checkout)
	if err != nil {
		return repoDelegateDecision{Err: err}
	}
	if !trusted && confirm != nil {
		trusted, err = confirm(checkout)
		if err != nil {
			return repoDelegateDecision{Err: err}
		}
		if trusted {
			if _, err := store.Trust(checkout); err != nil {
				return repoDelegateDecision{Err: err}
			}
		}
	}
	if !trusted {
		return repoDelegateDecision{Err: fmt.Errorf(
			"repository is not trusted to select a Rhizome executable: %s; review the checkout, then run `rzm trust` from that checkout. %s",
			checkout, repositorytrust.AskPerson,
		)}
	}
	decision := repoDelegateDecisionFor(args, cwd, exe)
	return guardDelegatedInit(args, cwd, checkout, decision)
}

func guardDelegatedInit(args []string, cwd, checkout string, decision repoDelegateDecision) repoDelegateDecision {
	if decision.Err != nil || (!decision.Delegate && !decision.Bootstrap) {
		return decision
	}
	isApply, pathFlag := parseInitDelegationFlags(args)
	if !isApply {
		return decision
	}
	probeDir := checkout
	if probeDir == "" {
		probeDir = cwd
	}
	dest := resolveInitTargetDir(pathFlag, cwd, probeDir)
	if err := checkDelegatedInitDowngrade(probeDir, dest, decision); err != nil {
		return repoDelegateDecision{Err: err}
	}
	return decision
}

// parseInitDelegationFlags uses pflag with UnknownFlags allowed so --path,
// --check, --allow-downgrade, and -h/--help match Cobra's exact parsing rules.
func parseInitDelegationFlags(args []string) (isApply bool, pathFlag string) {
	if firstCommandArg(args) != "init" {
		return false, ""
	}
	fs := pflag.NewFlagSet("init", pflag.ContinueOnError)
	fs.ParseErrorsWhitelist.UnknownFlags = true
	fs.SetOutput(io.Discard)
	var check, allowDowngrade, help bool
	fs.BoolVar(&check, "check", false, "")
	fs.BoolVar(&allowDowngrade, "allow-downgrade", false, "")
	fs.BoolVarP(&help, "help", "h", false, "")
	fs.StringVar(&pathFlag, "path", "", "")
	for i, arg := range args {
		if arg == "init" {
			_ = fs.Parse(args[i+1:])
			break
		}
	}
	if help || check || allowDowngrade {
		return false, ""
	}
	return true, pathFlag
}

func resolveInitTargetDir(pathFlag, cwd, checkout string) string {
	dest := checkout
	if pathFlag != "" {
		dest = pathFlag
		if !filepath.IsAbs(dest) {
			dest = filepath.Join(cwd, dest)
		}
		dest = filepath.Clean(dest)
	}
	if dest == "" {
		return ""
	}
	if layout, err := initactions.DetectLayout(dest); err == nil && layout.ProjectRoot != "" {
		return layout.ProjectRoot
	}
	return dest
}

func checkDelegatedInitDowngrade(checkout, dest string, decision repoDelegateDecision) error {
	writtenBy, ok := initactions.ReadGeneratedFilesWriter(dest)
	if !ok {
		return nil
	}
	var targetID version.BuildIdentity
	if decision.Delegate && decision.Target != "" {
		probed, err := repoexec.ProbeIdentity(context.Background(), decision.Target, checkout)
		if err != nil {
			return nil
		}
		targetID = probed
	} else if decision.Bootstrap && decision.PinnedVersion != "" {
		targetID = version.BuildIdentity{
			Version: decision.PinnedVersion,
			Channel: "release",
		}
	} else {
		return nil
	}
	return initactions.CheckDowngrade(writtenBy, targetID)
}

func repositoryTrustPrompt(in io.Reader, out io.Writer) func(string) (bool, error) {
	reader := bufio.NewReader(in)
	return func(checkout string) (bool, error) {
		if _, err := fmt.Fprintf(out, "Trust this repository to select and run its Rhizome executable?\n  %s\n%s.\n[y/N]: ", checkout, repositorytrust.AskPerson); err != nil {
			return false, err
		}
		line, err := reader.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return false, err
		}
		answer := strings.ToLower(strings.TrimSpace(line))
		return answer == "y" || answer == "yes", nil
	}
}
