package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/atomicobject/rhizome/pkg/app/appbundle"
	"github.com/atomicobject/rhizome/pkg/app/repoexec"
	appruntime "github.com/atomicobject/rhizome/pkg/app/runtime"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/atomicobject/rhizome/pkg/vault/version"
)

var desktopExecutable = os.Executable

type GlobalInfo struct {
	Path           string                 `json:"path"`
	Version        string                 `json:"version"`
	Channel        string                 `json:"channel,omitempty"`
	Commit         string                 `json:"commit,omitempty"`
	Branch         string                 `json:"branch,omitempty"`
	Dirty          bool                   `json:"dirty,omitempty"`
	IsDevApp       bool                   `json:"isDevApp,omitempty"`
	Bundled        bool                   `json:"bundled"`
	BundledPath    string                 `json:"bundledPath,omitempty"`
	BundledVersion string                 `json:"bundledVersion,omitempty"`
	BundledBuildID string                 `json:"bundledBuildId,omitempty"`
	BundledBuild   *version.BuildIdentity `json:"bundledBuild,omitempty"`
	BuildID        string                 `json:"buildId,omitempty"`
	Build          *version.BuildIdentity `json:"build,omitempty"`
}

func (s *Service) globalExecutable(override string) (string, error) {
	if override != "" {
		if err := executable(override); err != nil {
			return "", err
		}
		return override, nil
	}
	if own, err := desktopExecutable(); err == nil {
		bundled, err := bundledExecutable(own)
		if err != nil {
			return "", err
		}
		if bundled != "" {
			return bundled, nil
		}
	}
	var paths []string
	if s.env.HomeDir != "" {
		paths = append(paths, filepath.Join(s.env.HomeDir, ".local", "bin", repoexec.ExecutableName()))
	}
	searchPath, _ := s.env.Lookup("PATH")
	for _, dir := range filepath.SplitList(searchPath) {
		if filepath.IsAbs(dir) {
			paths = append(paths, filepath.Join(dir, repoexec.ExecutableName()))
		}
	}
	paths = append(paths, filepath.Join("/opt/homebrew/bin", repoexec.ExecutableName()), filepath.Join("/usr/local/bin", repoexec.ExecutableName()))
	for _, path := range paths {
		if executable(path) == nil {
			return path, nil
		}
	}
	return "", nil
}

func (s *Service) GlobalStatus(ctx context.Context, override string) (GlobalInfo, error) {
	info := GlobalInfo{
		IsDevApp: version.Development(),
	}
	if own, err := desktopExecutable(); err == nil {
		if bundle, bErr := appbundle.Resolve(own); bErr == nil && bundle != nil && bundle.Rhizome() {
			info.IsDevApp = info.IsDevApp || bundle.Dev
		}
		info.BundledPath, err = bundledExecutable(own)
		if err != nil {
			return info, err
		}
		if info.BundledPath != "" {
			info.BundledVersion = version.Version
			info.BundledBuildID = appruntime.BuildID(info.BundledVersion, info.BundledPath)
			b := version.Current()
			b.BuildID = info.BundledBuildID
			info.BundledBuild = &b
		}
	}
	target, err := s.globalExecutable(override)
	if err != nil {
		return info, err
	}
	info.Path = target
	if target == "" {
		return info, nil
	}
	if info.BundledPath != "" && repoexec.SameExecutablePath(target, info.BundledPath) && info.BundledBuild != nil {
		info.setBuild(*info.BundledBuild)
		info.Bundled = true
		return info, nil
	}
	neutral, cleanup, err := s.neutralDir()
	if err != nil {
		return info, err
	}
	defer cleanup()
	probed, err := repoexec.ProbeIdentity(ctx, target, neutral)
	if err != nil {
		return info, problem("missing_executable", err.Error())
	}
	info.setBuild(probed)
	bundled, err := bundledExecutable(target)
	if err != nil {
		return info, err
	}
	info.Bundled = bundled != ""
	return info, nil
}

func (info *GlobalInfo) setBuild(b version.BuildIdentity) {
	info.Version = b.Version
	info.Channel = b.Channel
	info.Commit = b.Commit
	info.Branch = b.Branch
	info.Dirty = b.Dirty
	info.BuildID = b.BuildID
	info.Build = &b
}

func ownBundledExecutable() string {
	own, err := desktopExecutable()
	if err != nil {
		return ""
	}
	bundled, _ := bundledExecutable(own)
	return bundled
}

// bundledExecutable returns the resolved path of a Rhizome companion in a
// macOS bundle, a portable image, or beside the desktop in a local build.
func bundledExecutable(path string) (string, error) {
	executable, _, err := resolveCompanion(path)
	return executable, err
}

func resolveCompanion(path string) (executable, installRoot string, err error) {
	bundle, err := appbundle.Resolve(path)
	if err != nil {
		return "", "", err
	}
	if bundle != nil {
		sidecar := filepath.Join(bundle.Root, "Contents", "MacOS", repoexec.ExecutableName())
		if bundle.Portable || (bundle.Rhizome() && appbundle.SamePath(bundle.ExecutablePath, sidecar)) {
			return bundle.ExecutablePath, bundle.Root, nil
		}
		return "", "", nil
	}
	if appbundle.BesideDesktop(path) {
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			return "", "", err
		}
		if appbundle.SamePath(resolved, filepath.Join(filepath.Dir(resolved), repoexec.ExecutableName())) {
			return resolved, filepath.Dir(resolved), nil
		}
	}
	return "", "", nil
}

func (s *Service) neutralDir() (string, func(), error) {
	if err := os.MkdirAll(s.stateDir, 0o700); err != nil {
		return "", nil, err
	}
	dir, err := os.MkdirTemp(s.stateDir, "operation-")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	canonical, resolveErr := filepath.EvalSymlinks(dir)
	if resolveErr != nil {
		cleanup()
		return "", nil, resolveErr
	}
	dir = canonical
	_, _, err = repoconfig.FindLocalConfigForDelegation(dir)
	if !errors.Is(err, repoconfig.ErrNoLocalConfig) {
		cleanup()
		return "", nil, problem("invalid_request", "Desktop application data must be outside every configured Rhizome folder.")
	}
	return dir, cleanup, nil
}
