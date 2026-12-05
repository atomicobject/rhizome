package repoexec

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/atomicobject/rhizome/pkg/repositorytrust"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/atomicobject/rhizome/pkg/vault/version"
)

// OverrideListItem is one resolved override entry on this machine.
type OverrideListItem struct {
	Override LocalOverride
	Target   string
	Missing  bool
}

// OverrideStatus describes the selected executable and trust/build state for a
// worktree from one consistent selection pass.
type OverrideStatus struct {
	Checkout  string
	Plan      Plan
	Target    string
	Untrusted bool
	Build     *version.BuildIdentity
}

// OverrideSetOutcome describes a newly saved user-local override.
type OverrideSetOutcome struct {
	Saved  LocalOverride
	Target string
	Build  *version.BuildIdentity
}

// ListOverrides lists all valid user-local overrides on this machine with their
// resolved targets.
func ListOverrides(env vaultconfig.Env) ([]OverrideListItem, error) {
	store, err := DefaultOverrideStore()
	if err != nil {
		return nil, err
	}
	items, err := store.List()
	if err != nil {
		return nil, err
	}
	out := make([]OverrideListItem, 0, len(items))
	for _, ov := range items {
		target, _, _, missing := ResolveOverride(env, ov)
		out = append(out, OverrideListItem{Override: ov, Target: target, Missing: missing})
	}
	return out, nil
}

// InspectOverrideStatus evaluates selection, trust (on that same plan), and
// optionally probes build identity when safe to do so.
func InspectOverrideStatus(ctx context.Context, env vaultconfig.Env, cwd, invokingExe, checkout string) (OverrideStatus, error) {
	plan, err := SelectWithEnv(env, cwd, invokingExe)
	if err != nil {
		return OverrideStatus{}, err
	}
	target := plan.Target
	if target == "" {
		target = invokingExe
	}
	status := OverrideStatus{
		Checkout: checkout,
		Plan:     plan,
		Target:   target,
	}
	if plan.OverrideMissing || target == "" {
		return status, nil
	}
	if plan.Authority != "local-override" && !SamePath(target, invokingExe) {
		resolved := Resolve(plan, Caller{Executable: invokingExe, ActsOnPin: true})
		if resolved.TrustRoot != "" {
			trustStore, storeErr := repositorytrust.DefaultStore()
			trusted := storeErr == nil
			if trusted {
				trusted, storeErr = trustStore.Trusted(resolved.TrustRoot)
				trusted = trusted && storeErr == nil
			}
			if !trusted {
				status.Untrusted = true
				return status, nil
			}
		}
	}
	if id, probeErr := ProbeIdentity(ctx, target, checkout); probeErr == nil {
		status.Build = &id
	}
	return status, nil
}

// SetAppOverride resolves and saves an app-owned ("dev-app" or "app") override
// bound to the running or discovered app root. Returns *OverrideMissingError if
// the requested app is unavailable.
func SetAppOverride(ctx context.Context, env vaultconfig.Env, checkout, mode, invokingExe string, probe bool) (OverrideSetOutcome, error) {
	mode = strings.TrimSpace(mode)
	if mode != OverrideModeDevApp && mode != OverrideModeApp {
		return OverrideSetOutcome{}, fmt.Errorf("unsupported app override mode %q", mode)
	}
	store, err := DefaultOverrideStore()
	if err != nil {
		return OverrideSetOutcome{}, err
	}
	wantDev := mode == OverrideModeDevApp
	ov := LocalOverride{Mode: mode}
	if invokingExe != "" {
		if root, isDev, ok := AppRootForExecutable(invokingExe); ok && isDev == wantDev {
			ov.AppRoot = root
		}
	}
	target, _, _, missing := ResolveOverride(env, ov)
	if missing {
		return OverrideSetOutcome{}, &OverrideMissingError{Checkout: checkout, Override: ov, Target: target}
	}
	if ov.AppRoot == "" {
		if root, isDev, ok := AppRootForExecutable(target); ok && isDev == wantDev {
			ov.AppRoot = root
		}
	}
	saved, err := store.Set(checkout, ov)
	if err != nil {
		return OverrideSetOutcome{}, err
	}
	out := OverrideSetOutcome{Saved: saved, Target: target}
	if probe {
		if id, probeErr := ProbeIdentity(ctx, target, checkout); probeErr == nil {
			out.Build = &id
		}
	}
	return out, nil
}

// SetExecutableOverride validates an explicit executable path and saves it as
// the checkout's user-local override.
func SetExecutableOverride(ctx context.Context, checkout, cwd, rawPath string, probe bool) (OverrideSetOutcome, error) {
	store, err := DefaultOverrideStore()
	if err != nil {
		return OverrideSetOutcome{}, err
	}
	target := strings.TrimSpace(rawPath)
	if target == "" {
		return OverrideSetOutcome{}, errors.New("executable path is required")
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(cwd, target)
	}
	target, err = filepath.Abs(target)
	if err != nil {
		return OverrideSetOutcome{}, err
	}
	info, err := os.Stat(target)
	if err != nil {
		return OverrideSetOutcome{}, fmt.Errorf("executable not found: %w", err)
	}
	if info.IsDir() {
		return OverrideSetOutcome{}, fmt.Errorf("%s is a directory, not an executable", target)
	}
	if !executableFile(target) {
		return OverrideSetOutcome{}, fmt.Errorf("%s is not an executable file", target)
	}
	saved, err := store.Set(checkout, LocalOverride{
		Mode:       OverrideModeExecutable,
		Executable: filepath.Clean(target),
	})
	if err != nil {
		return OverrideSetOutcome{}, err
	}
	out := OverrideSetOutcome{Saved: saved, Target: saved.Executable}
	if probe {
		if id, probeErr := ProbeIdentity(ctx, saved.Executable, checkout); probeErr == nil {
			out.Build = &id
		}
	}
	return out, nil
}

// ClearOverride removes any user-local override for checkout.
func ClearOverride(checkout string) (string, bool, error) {
	store, err := DefaultOverrideStore()
	if err != nil {
		return "", false, err
	}
	return store.Clear(checkout)
}
