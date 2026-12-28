package desktop

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/atomicobject/rhizome/pkg/app/appbundle"
	"github.com/atomicobject/rhizome/pkg/app/repoexec"
	appruntime "github.com/atomicobject/rhizome/pkg/app/runtime"
	appupdate "github.com/atomicobject/rhizome/pkg/app/update"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/atomicobject/rhizome/pkg/vault/version"
)

type OpenResult struct {
	URL        string                 `json:"url"`
	Version    string                 `json:"version"`
	PID        int                    `json:"pid"`
	Mode       string                 `json:"mode"`
	Spawned    bool                   `json:"spawned"`
	BuildID    string                 `json:"buildId,omitempty"`
	Build      *version.BuildIdentity `json:"build,omitempty"`
	RunID      string                 `json:"runId,omitempty"`
	Executable string                 `json:"executable,omitempty"`
}

func (s *Service) Open(ctx context.Context, req Request) (OpenResult, error) {
	info, plan, err := s.inspect(req.Folder)
	if err != nil {
		return OpenResult{}, err
	}
	if !info.Configured {
		return OpenResult{}, problem("not_configured", "This folder needs Rhizome setup before it can open.")
	}
	if info.TrustRequired {
		return OpenResult{}, problem("trust_required", "Confirm trust for this folder before running its selected Rhizome executable.")
	}
	if err := checkRecordedRuntimeIdentity(ctx, info.Path); err != nil {
		return OpenResult{}, err
	}
	if plan.Authority == "external" && req.Executable == "" {
		client, health, err := appruntime.LiveManifest(ctx, info.Path)
		if err == nil {
			return openResult(info.Path, appruntime.EnsureResult{Client: client, Health: health})
		}
		if !errors.Is(err, appruntime.ErrNoRuntime) {
			return OpenResult{}, err
		}
	}
	ex, err := s.prepare(ctx, info, plan, req)
	if err != nil {
		return OpenResult{}, err
	}
	target := ex.Target
	version, err := repoexec.Version(ctx, target, info.Path)
	if err != nil {
		return OpenResult{}, problem("missing_executable", err.Error())
	}
	help, err := repoexec.Probe(ctx, target, info.Path, "serve", "--help")
	if err != nil || !strings.Contains(help, "--headless") {
		if err == nil && ex.InstallPin && target == plan.Target {
			// Only moving the pin helps; the shell offers that pin advance. A
			// probe that failed proves nothing about the version, so retry leads.
			return OpenResult{}, problem("pinned_version_unsupported", fmt.Sprintf("This worktree pins Rhizome %s, which is too old to run in the desktop app.", plan.PinnedVersion))
		}
		return OpenResult{}, problem("runtime_error", "This Rhizome version does not support desktop runtimes. Update the folder's selected Rhizome version to one with `serve --headless`, or select a current development build.")
	}
	opts := appruntime.EnsureOptions{
		VaultPath: info.Path, Executable: target, Replace: req.Restart, Autostart: true, Wait: true,
	}
	build := appruntime.BuildID(version, target)
	if ex.ExactBuild {
		opts.BuildID = build
		pinAuthorizesReplacement := plan.Authority == "managed" && req.Executable == ""
		if !pinAuthorizesReplacement {
			opts.CheckBuildReplacement = func(running string) error {
				return checkCompanionReplacement(running, ex)
			}
		}
	} else {
		opts.SameExecutableBuildID = build
	}
	result, err := s.ensure(ctx, opts)
	if err != nil {
		return OpenResult{}, problem("runtime_error", err.Error())
	}
	opened, err := openResult(info.Path, result)
	if err != nil {
		return OpenResult{}, err
	}
	if (opts.BuildID != "" && opened.BuildID != opts.BuildID) ||
		(opts.SameExecutableBuildID != "" && result.Health.Mode == appruntime.ModeHeadless &&
			repoexec.SamePath(opened.Executable, target) && opened.BuildID != opts.SameExecutableBuildID) {
		return OpenResult{}, problem("runtime_error", "The running Rhizome build does not match the selected executable.")
	}
	return opened, nil
}

func checkCompanionReplacement(running string, selected repoexec.Execution) error {
	if repoexec.SameExecutablePath(running, selected.Target) {
		return nil
	}
	_, target, err := resolveCompanion(selected.Target)
	if err == nil && target == "" && selected.FromCaller {
		bridge, bridgeErr := desktopExecutable()
		if bridgeErr != nil {
			return bridgeErr
		}
		_, target, err = resolveCompanion(bridge)
	}
	if err != nil || target == "" {
		return err
	}
	_, owner, err := resolveCompanion(running)
	if err == nil && (owner == "" || appbundle.SamePath(owner, target)) {
		return nil
	}
	return fmt.Errorf("%w. Finish your work in the running app. To switch builds, choose Restart Rhizome from the repository menu, then Try again.", appruntime.ErrBuildMismatch)
}

// prepare resolves what runs for the folder through repoexec.Resolve, then
// makes it runnable: the app's global executable stands in for the caller's
// own, and a managed pin is installed first.
func (s *Service) prepare(ctx context.Context, info FolderInfo, plan repoexec.Plan, req Request) (repoexec.Execution, error) {
	ex := repoexec.Resolve(plan, repoexec.Caller{Chosen: req.Executable})
	if ex.MissingOverride {
		return ex, problem("override_missing", ex.OverrideErr.Error())
	}
	if ex.FromCaller {
		global, err := s.globalExecutable(req.GlobalExecutable)
		if err != nil {
			return ex, err
		}
		if global == "" && plan.Authority == "external" {
			return ex, problem("external_executable_required", "Choose the Rhizome executable provided by this folder's external binary manager.")
		}
		ex.Target = global
	}
	if ex.InstallPin {
		if bundled := s.bundledMatch(plan); bundled != "" {
			ex.Target = bundled
			ex.InstallPin = false
		} else if err := s.ensurePinned(vaultconfig.WithEnv(ctx, s.env), appupdate.EnsureOptions{CfgDir: plan.ConfigDir, Config: plan.Config}); err != nil {
			if !errors.Is(err, appupdate.ErrReleaseNotFound) {
				return ex, problem("install_error", fmt.Sprintf("Could not prepare pinned Rhizome %s: %v", plan.PinnedVersion, err))
			}
			return ex, problem("pinned_version_unavailable", fmt.Sprintf("This worktree pins Rhizome %s, which is no longer published.", plan.PinnedVersion))
		}
	}
	if err := executable(ex.Target); err != nil {
		return ex, err
	}
	if !ex.ExactBuild {
		bundled, _ := bundledExecutable(ex.Target)
		ex.ExactBuild = bundled != ""
	}
	return ex, nil
}

// bundledMatch returns this app's bundled executable when it is a release build
// carrying the exact version a managed pin requests and no current repo-local
// binary is already installed. Development builds never silently substitute for
// a release pin; developers opt in explicitly via a local override.
func (s *Service) bundledMatch(plan repoexec.Plan) string {
	if version.Development() {
		return ""
	}
	bundled := ownBundledExecutable()
	if bundled == "" {
		return ""
	}
	order, comparable := appupdate.CompareVersions(plan.PinnedVersion, version.Version)
	if !comparable || order != 0 {
		return ""
	}
	if pinnedBinaryCurrent(plan.Target, plan.PinnedVersion) {
		return ""
	}
	return bundled
}

func pinnedBinaryCurrent(target, pin string) bool {
	if executable(target) != nil {
		return false
	}
	marker, ok := appupdate.ReadVersionMarker(target)
	return ok && marker == appupdate.NormalizeVersion(pin)
}

func executable(path string) error {
	if !filepath.IsAbs(path) {
		return problem("missing_executable", "Choose an absolute path to the Rhizome executable, or install global Rhizome.")
	}
	stat, err := os.Stat(path)
	if err != nil || !stat.Mode().IsRegular() || (runtime.GOOS != "windows" && stat.Mode()&0o111 == 0) {
		return problem("missing_executable", fmt.Sprintf("Rhizome executable is missing or cannot run: %s", path))
	}
	return nil
}

func runtimeOrigin(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || u.Port() == "" {
		return "", problem("runtime_error", "Rhizome did not provide a valid local runtime address.")
	}
	ip := net.ParseIP(u.Hostname())
	if ip == nil || !ip.IsLoopback() {
		return "", problem("runtime_error", "Rhizome runtime must use a loopback IP address.")
	}
	return "http://" + u.Host, nil
}

func checkRecordedRuntimeIdentity(ctx context.Context, folder string) error {
	m, err := appruntime.ReadManifest(folder)
	if err != nil {
		return nil
	}
	if _, err = runtimeOrigin(m.HTTPURL); err != nil {
		return err
	}
	if !repoexec.SamePath(m.VaultPath, folder) {
		return problem("runtime_error", "The runtime manifest belongs to another folder.")
	}
	client, health, err := appruntime.LiveManifest(ctx, folder)
	if err == nil {
		_, err = openResult(folder, appruntime.EnsureResult{Client: client, Health: health})
		return err
	}
	return nil
}

func openResult(folder string, result appruntime.EnsureResult) (OpenResult, error) {
	if result.Client == nil {
		return OpenResult{}, problem("runtime_error", "Rhizome did not become ready.")
	}
	origin, err := runtimeOrigin(result.Client.Manifest.HTTPURL)
	if err != nil {
		return OpenResult{}, err
	}
	health := result.Health
	if !repoexec.SamePath(health.VaultPath, folder) || health.PID <= 0 || (health.Mode != appruntime.ModeAttached && health.Mode != appruntime.ModeHeadless) {
		return OpenResult{}, problem("runtime_error", "The running Rhizome identity does not match this folder.")
	}
	return OpenResult{
		URL: origin, Version: health.Version, PID: health.PID, Mode: string(health.Mode), Spawned: result.Spawned,
		BuildID: health.BuildID, Build: health.Build, RunID: health.RunID, Executable: result.Client.Manifest.Executable,
	}, nil
}
