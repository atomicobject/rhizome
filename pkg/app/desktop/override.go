package desktop

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	initactions "github.com/atomicobject/rhizome/pkg/app/cli/init"
	"github.com/atomicobject/rhizome/pkg/app/repoexec"
	"github.com/atomicobject/rhizome/pkg/vault/version"
)

// LocalOverrideInfo describes an active user-local override on a worktree.
type LocalOverrideInfo struct {
	Mode       string `json:"mode"`
	AppRoot    string `json:"appRoot,omitempty"`
	Executable string `json:"executable,omitempty"`
	Target     string `json:"target,omitempty"`
	Missing    bool   `json:"missing,omitempty"`
}

// LocalOverrideRequest sets or clears a worktree's user-local override.
type LocalOverrideRequest struct {
	// Mode is "dev-app", "app", "executable", or ""/"default"/"clear" to clear.
	Mode       string `json:"mode"`
	Executable string `json:"executable,omitempty"`
}

// LocalOverrideResult reports the updated folder state after changing an override.
type LocalOverrideResult struct {
	Folder          FolderInfo                        `json:"folder"`
	RevertNotice    string                            `json:"revertNotice,omitempty"`
	DevFilesWritten bool                              `json:"devFilesWritten,omitempty"`
	WrittenBy       *initactions.GeneratedFilesWriter `json:"writtenBy,omitempty"`
}

// LocalOverrideMigrateEntry migrates one legacy Tauri library.json entry.
type LocalOverrideMigrateEntry struct {
	Folder     string `json:"folder"`
	Executable string `json:"executable"`
	Bundled    bool   `json:"bundled,omitempty"`
}

func localOverrideInfoFromPlan(plan repoexec.Plan) *LocalOverrideInfo {
	if plan.Override == nil {
		return nil
	}
	return &LocalOverrideInfo{
		Mode:       plan.Override.Mode,
		AppRoot:    plan.Override.AppRoot,
		Executable: plan.Override.Executable,
		Target:     plan.OverrideTarget,
		Missing:    plan.OverrideMissing,
	}
}

func (s *Service) LocalOverrideSet(_ context.Context, req Request) (LocalOverrideResult, error) {
	if req.Override == nil {
		return LocalOverrideResult{}, problem("invalid_request", "Provide a local override choice.")
	}
	info, _, err := s.inspect(req.Folder)
	if err != nil {
		return LocalOverrideResult{}, err
	}
	store, err := repoexec.DefaultOverrideStore()
	if err != nil {
		return LocalOverrideResult{}, err
	}
	mode := strings.TrimSpace(req.Override.Mode)
	switch mode {
	case "", "default", "clear":
		if _, _, err := store.Clear(info.Path); err != nil {
			return LocalOverrideResult{}, err
		}
		updated, err := s.Inspect(info.Path)
		if err != nil {
			return LocalOverrideResult{}, err
		}
		res := LocalOverrideResult{Folder: updated}
		if writtenBy, ok := initactions.ReadGeneratedFilesWriter(info.Path); ok && writtenBy.BuildIdentity().IsDev() {
			res.DevFilesWritten = true
			res.WrittenBy = writtenBy
			res.RevertNotice = fmt.Sprintf(
				"Starter files in this worktree were last updated by a dev build (%s). Check git status if you want to revert them to match the repository pin.",
				writtenBy.BuildIdentity().Display(),
			)
		}
		return res, nil

	case repoexec.OverrideModeDevApp, repoexec.OverrideModeApp:
		wantDev := mode == repoexec.OverrideModeDevApp
		ov := repoexec.LocalOverride{Mode: mode}
		if own, ownErr := desktopExecutable(); ownErr == nil {
			if root, isDev, ok := repoexec.AppRootForExecutable(own); ok && isDev == wantDev {
				ov.AppRoot = root
			}
		}
		if _, _, _, missing := repoexec.ResolveOverride(s.env, ov); missing {
			if wantDev {
				return LocalOverrideResult{}, problem("override_missing", "Rhizome Dev is not installed on this machine.")
			}
			return LocalOverrideResult{}, problem("override_missing", "Rhizome is not installed on this machine.")
		}
		if _, err := store.Set(info.Path, ov); err != nil {
			return LocalOverrideResult{}, err
		}
		updated, err := s.Inspect(info.Path)
		if err != nil {
			return LocalOverrideResult{}, err
		}
		return LocalOverrideResult{Folder: updated}, nil

	case repoexec.OverrideModeExecutable:
		target := strings.TrimSpace(req.Override.Executable)
		if err := executable(target); err != nil {
			return LocalOverrideResult{}, err
		}
		if _, err := store.Set(info.Path, repoexec.LocalOverride{
			Mode:       repoexec.OverrideModeExecutable,
			Executable: filepath.Clean(target),
		}); err != nil {
			return LocalOverrideResult{}, err
		}
		updated, err := s.Inspect(info.Path)
		if err != nil {
			return LocalOverrideResult{}, err
		}
		return LocalOverrideResult{Folder: updated}, nil

	default:
		return LocalOverrideResult{}, problem("invalid_request", fmt.Sprintf("Unsupported override mode %q.", mode))
	}
}

// LocalOverrideMigrateResult lists legacy entry folders now confirmed present
// in the shared local-overrides store so the caller clears only those entries.
type LocalOverrideMigrateResult struct {
	Migrated []string `json:"migrated"`
}

func (s *Service) LocalOverrideMigrate(entries []LocalOverrideMigrateEntry) (LocalOverrideMigrateResult, error) {
	store, err := repoexec.DefaultOverrideStore()
	if err != nil {
		return LocalOverrideMigrateResult{}, err
	}
	migrated := []string{}
	for _, entry := range entries {
		if !filepath.IsAbs(entry.Folder) || !filepath.IsAbs(entry.Executable) {
			continue
		}
		info, _, err := s.inspect(entry.Folder)
		if err != nil {
			continue
		}
		// Never overwrite or resurrect an existing record in the shared store,
		// and report the entry confirmed present so the legacy copy is cleared.
		if existing, err := store.Get(info.Path); err == nil && existing != nil {
			migrated = append(migrated, entry.Folder)
			continue
		}
		var ov repoexec.LocalOverride
		if entry.Bundled {
			if root, isDev, ok := repoexec.AppRootForExecutable(entry.Executable); ok {
				if isDev {
					ov = repoexec.LocalOverride{Mode: repoexec.OverrideModeDevApp, AppRoot: root}
				} else {
					ov = repoexec.LocalOverride{Mode: repoexec.OverrideModeApp, AppRoot: root}
				}
			} else if version.Development() {
				ov = repoexec.LocalOverride{Mode: repoexec.OverrideModeDevApp}
			} else {
				ov = repoexec.LocalOverride{Mode: repoexec.OverrideModeApp}
			}
		} else {
			ov = repoexec.LocalOverride{Mode: repoexec.OverrideModeExecutable, Executable: filepath.Clean(entry.Executable)}
		}
		if _, err := store.Set(info.Path, ov); err == nil {
			migrated = append(migrated, entry.Folder)
		}
	}
	return LocalOverrideMigrateResult{Migrated: migrated}, nil
}

// saveRunningDevAppOverride records a dev-app override bound to this running
// Dev app installation after fresh setup.
func (s *Service) saveRunningDevAppOverride(folder string) error {
	store, err := repoexec.DefaultOverrideStore()
	if err != nil {
		return err
	}
	ov := repoexec.LocalOverride{Mode: repoexec.OverrideModeDevApp}
	if own, ownErr := desktopExecutable(); ownErr == nil {
		if root, isDev, ok := repoexec.AppRootForExecutable(own); ok && isDev {
			ov.AppRoot = root
		}
	}
	_, err = store.Set(folder, ov)
	return err
}
