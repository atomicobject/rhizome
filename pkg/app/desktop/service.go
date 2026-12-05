package desktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/atomicobject/rhizome/pkg/app/provideraccess"
	"github.com/atomicobject/rhizome/pkg/app/repoexec"
	appruntime "github.com/atomicobject/rhizome/pkg/app/runtime"
	appupdate "github.com/atomicobject/rhizome/pkg/app/update"
	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/repositorytrust"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/atomicobject/rhizome/pkg/vault/version"
)

type FolderInfo struct {
	ID            string `json:"id"`
	Path          string `json:"path"`
	Name          string `json:"name"`
	Configured    bool   `json:"configured"`
	Trusted       bool   `json:"trusted"`
	TrustRequired bool   `json:"trustRequired"`
	Authority     string `json:"authority"`
	// RepoAuthority records what .rhizome/config.yml or the source checkout
	// selects underneath any user-local override.
	RepoAuthority         string `json:"repoAuthority,omitempty"`
	SourceCheckout        bool   `json:"sourceCheckout,omitempty"`
	ConfiguredDevelopment bool   `json:"configuredDevelopment,omitempty"`
	PinnedVersion         string `json:"pinnedVersion"`
	// Executable is the development or locally overridden executable path.
	Executable    string                 `json:"executable,omitempty"`
	Override      *LocalOverrideInfo     `json:"override,omitempty"`
	SelectedBuild *version.BuildIdentity `json:"selectedBuild,omitempty"`
	PinOffer      *PinOffer              `json:"pinOffer,omitempty"`
}

type Service struct {
	available func() string
	// availableOnce runs availableVersion at most once per bridge request.
	availableOnce   sync.Once
	availableCached string
	availableOwn    bool
	// readsIndex checks whether the app's Rhizome can read an index when the
	// available hook replaces discovery; nil means unchecked.
	readsIndex   func(path string) error
	stateDir     string
	env          vaultconfig.Env
	trust        repositorytrust.Store
	ensure       func(context.Context, appruntime.EnsureOptions) (appruntime.EnsureResult, error)
	install      func(context.Context, appupdate.Options) (appupdate.Result, error)
	ensurePinned func(context.Context, appupdate.EnsureOptions) error
	// teamStatus reports the team session; nil uses the installed provider-access factory.
	teamStatus func() provideraccess.TeamStatus
	// chatHarnesses supplies the coding agents that chat settings probe; nil uses the installed drivers.
	chatHarnesses func() map[harness.Kind]harness.Harness
}

func New(stateDir string, env vaultconfig.Env) (*Service, error) {
	if !filepath.IsAbs(stateDir) {
		return nil, problem("invalid_request", "The desktop state directory must be absolute.")
	}
	store, err := repositorytrust.DefaultStore()
	if err != nil {
		return nil, err
	}
	return &Service{stateDir: stateDir, env: env, trust: store, ensure: appruntime.Ensure, install: appupdate.Run, ensurePinned: appupdate.EnsurePinnedBinary}, nil
}

func (s *Service) inspect(path string) (FolderInfo, repoexec.Plan, error) {
	var info FolderInfo
	if !filepath.IsAbs(path) {
		return info, repoexec.Plan{}, problem("invalid_request", "Choose an absolute folder path.")
	}
	canonical, err := repositorytrust.CanonicalCheckout(path)
	if err != nil {
		return info, repoexec.Plan{}, problem("folder_missing", "This folder is unavailable. Restore it or choose another folder.")
	}
	stat, err := os.Stat(canonical)
	if err != nil || !stat.IsDir() {
		return info, repoexec.Plan{}, problem("folder_missing", "The selected path is not a folder.")
	}
	plan, err := repoexec.SelectWithEnv(s.env, canonical, filepath.Join(s.stateDir, "unselected-rzm"))
	if err != nil {
		return info, plan, err
	}
	trustRoot := repoexec.Resolve(plan, repoexec.Caller{}).TrustRoot
	root := plan.ConfigDir
	if root == "" {
		root = trustRoot
	}
	if root != "" {
		canonical, err = repositorytrust.CanonicalCheckout(root)
		if err != nil {
			return info, plan, err
		}
	}
	digest := sha256.Sum256([]byte(canonical))
	info = FolderInfo{
		ID:                    hex.EncodeToString(digest[:]),
		Path:                  canonical,
		Name:                  filepath.Base(canonical),
		Configured:            plan.Config != nil,
		Authority:             plan.Authority,
		RepoAuthority:         plan.RepoAuthority,
		SourceCheckout:        plan.PreferDevelopment,
		ConfiguredDevelopment: plan.ConfiguredDevelopment,
		PinnedVersion:         plan.PinnedVersion,
		Override:              localOverrideInfoFromPlan(plan),
	}
	if plan.Authority == "development" || (plan.Authority == "local-override" && !plan.OverrideMissing) {
		info.Executable = plan.Target
	}
	if info.Executable != "" && (plan.DevApp || (plan.Authority == "local-override" && plan.OverrideAppOwned)) {
		if own, ownErr := desktopExecutable(); ownErr == nil {
			if bundled, bErr := bundledExecutable(own); bErr == nil && bundled != "" && repoexec.SameExecutablePath(info.Executable, bundled) {
				b := version.Current()
				b.BuildID = appruntime.BuildID(b.Version, bundled)
				info.SelectedBuild = &b
			}
		}
	}
	root = trustRoot
	if root == "" {
		root = canonical
	}
	info.Trusted, err = s.trust.Trusted(root)
	if err != nil {
		return info, plan, err
	}
	info.TrustRequired = trustRoot != "" && !info.Trusted
	info.PinOffer = s.pinOffer(plan)
	return info, plan, nil
}

func (s *Service) Inspect(path string) (FolderInfo, error) {
	info, _, err := s.inspect(path)
	return info, err
}

func (s *Service) Trust(path string) (FolderInfo, error) {
	info, plan, err := s.inspect(path)
	if err != nil {
		return info, err
	}
	if filepath.Clean(path) != info.Path {
		return info, problem("invalid_request", fmt.Sprintf("Confirm the canonical folder %s before trusting it.", info.Path))
	}
	root := repoexec.Resolve(plan, repoexec.Caller{}).TrustRoot
	if root == "" {
		root = info.Path
	}
	if _, err = s.trust.Trust(root); err != nil {
		return info, err
	}
	return s.Inspect(info.Path)
}
