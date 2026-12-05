package repoexec

import (
	"errors"
	"os"

	appupdate "github.com/atomicobject/rhizome/pkg/app/update"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
)

// Plan is an inert selection of the executable authority for a checkout.
// Resolving it never probes executables, installs files, or grants trust.
type Plan struct {
	Authority string
	// RepoAuthority records what the repository's own configuration/source
	// layout selects underneath any user-local override. When no override is
	// active, RepoAuthority equals Authority.
	RepoAuthority string
	Target        string
	ConfigDir     string
	Config        *repoconfig.LocalConfig
	PinnedVersion string
	// PinTarget is the pinned binary's path whenever the checkout pins a
	// version, including when the Dev app's rzm runs instead.
	PinTarget             string
	SourceRoot            string
	PreferDevelopment     bool
	ConfiguredDevelopment bool
	// DevApp marks a development Target that is an installed Rhizome Dev
	// app's rzm. The repository did not choose that binary, so running it
	// needs no checkout trust, unless the caller acts on the pin (see
	// Caller.ActsOnPin).
	DevApp bool
	// Override is a user-local per-worktree override from ~/.config/rhizome/local-overrides/.
	Override           *LocalOverride
	OverrideTarget     string
	OverrideMissing    bool
	OverrideAppOwned   bool
	OverrideExactBuild bool
}

// Select applies the same external, configured-development, source-development
// (the checkout's bin/<goos>/rzm, else an installed Rhizome Dev app's rzm),
// and managed-pin precedence used by command dispatch. fallback is an absolute
// global executable, or a non-executable placeholder when only inspecting.
// It reads the process environment; see SelectWithEnv.
func Select(cwd, fallback string) (Plan, error) {
	home, _ := os.UserHomeDir()
	return SelectWithEnv(vaultconfig.Env{HomeDir: home, LookupEnv: os.LookupEnv}, cwd, fallback)
}

// SelectWithEnv is Select for a caller with an explicit invocation
// environment, whose home directory and variables locate the Dev app.
func SelectWithEnv(env vaultconfig.Env, cwd, fallback string) (Plan, error) {
	p, err := selectRepoPlan(env, cwd, fallback)
	if err != nil {
		return p, err
	}
	p.RepoAuthority = p.Authority
	overrideRoot := p.overrideCheckout(cwd)
	if overrideRoot != "" {
		store, storeErr := DefaultOverrideStore()
		if storeErr != nil {
			return p, storeErr
		}
		ov, ovErr := store.Get(overrideRoot)
		if ovErr != nil {
			return p, ovErr
		}
		if ov != nil {
			target, appOwned, exactBuild, missing := ResolveOverride(env, *ov)
			p.Authority = "local-override"
			p.Override = ov
			p.OverrideTarget = target
			p.OverrideMissing = missing
			p.OverrideAppOwned = appOwned
			p.OverrideExactBuild = exactBuild
			p.Target = target
			p.DevApp = ov.Mode == OverrideModeDevApp && appOwned
		}
	}
	return p, nil
}

func (p Plan) overrideCheckout(fallbackCwd string) string {
	if p.ConfigDir != "" {
		return p.ConfigDir
	}
	if p.SourceRoot != "" {
		return p.SourceRoot
	}
	return fallbackCwd
}

func selectRepoPlan(env vaultconfig.Env, cwd, fallback string) (Plan, error) {
	p := Plan{Authority: "global", Target: fallback}
	cfgDir, cfg, err := repoconfig.FindLocalConfigForDelegation(cwd)
	if err != nil && !errors.Is(err, repoconfig.ErrNoLocalConfig) {
		return p, err
	}
	if err == nil {
		p.ConfigDir, p.Config = cfgDir, cfg
		external, err := cfg.Rhizome.UsesExternalBinaryManager()
		if err != nil {
			return p, err
		}
		if external {
			p.Authority = "external"
			p.Target = ""
			return p, nil
		}
	}
	root, source := FindSourceRoot(cwd)
	p.SourceRoot = root
	if source && isGoRunExecutable(fallback) {
		return p, nil
	}
	if target, ok := configuredDevBinaryTarget(cfgDir, p.Config); ok {
		p.Authority, p.Target, p.ConfiguredDevelopment = "development", target, true
		return p, nil
	}
	p.PreferDevelopment = source && (p.Config == nil || SamePath(root, cfgDir))
	if p.PreferDevelopment {
		target, ok, err := rhizomeDevBinaryAt(root)
		if err != nil {
			return p, err
		}
		if ok {
			p.Authority, p.Target = "development", target
			return p, nil
		}
		// WHY: without its own build, a source checkout runs the Dev app's
		// build rather than a release, so the app and terminal agree.
		if target, ok := DevAppExecutable(env); ok {
			p.Authority, p.Target, p.DevApp = "development", target, true
		}
	}
	if p.Config != nil {
		invocation, err := appupdate.ResolveInvocation(fallback, cfgDir, p.Config)
		if err != nil {
			return p, err
		}
		if invocation.RepoPinned {
			p.PinnedVersion, p.PinTarget = invocation.RepoPinVersion, invocation.RepoTargetPath
			if !p.DevApp {
				p.Authority, p.Target = "managed", invocation.RepoTargetPath
			}
		}
	}
	return p, nil
}

// trustRoot identifies the checkout authorizing repository-selected code. The
// Dev app's rzm and user-local app-owned overrides need no checkout trust.
func (p Plan) trustRoot() string {
	if p.Authority == "local-override" {
		if p.OverrideAppOwned {
			return ""
		}
		if p.RepoAuthority != "managed" && p.RepoAuthority != "development" {
			return ""
		}
		if p.ConfigDir != "" {
			return p.ConfigDir
		}
		return p.SourceRoot
	}
	if p.Authority != "managed" && p.Authority != "development" || p.DevApp {
		return ""
	}
	if p.ConfigDir != "" {
		return p.ConfigDir
	}
	return p.SourceRoot
}
