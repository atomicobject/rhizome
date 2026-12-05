package watchhub

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/atomicobject/rhizome/pkg/paths"
)

func (h *Hub) pendingAddLoop(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-h.pendingStop:
			return
		case path := <-h.pendingAdd:
			h.installPendingDirectory(path)
			h.finishPendingAdd()
		}
	}
}

func (h *Hub) installPendingDirectory(path string) {
	if h.isStopping() {
		return
	}
	installPaths := []string{path}
	normalized := paths.NormalizeAbsPathForCompare(path)
	for _, root := range h.roots.List() {
		if strings.HasPrefix(root.Path, normalized+"/") {
			installPaths = append(installPaths, root.Path)
		}
	}
	installed := false
	for _, candidate := range installPaths {
		root := h.roots.matchRoot(candidate)
		if root.Path == "" || !root.includesDirectory(candidate) {
			continue
		}
		rel, err := h.vault.RelStrict(candidate)
		if err != nil {
			continue
		}
		relNorm := paths.NormalizeRelPathAuto(rel.String())
		if h.ShouldDropVaultRelPath(relNorm) {
			continue
		}
		ignored := h.shouldFilter(WatchEvent{RelPath: relNorm, IsDir: true}, true)
		if ignored && !h.shouldWatchIgnoredDir(relNorm) {
			continue
		}
		if err := h.addRecursiveInstall(candidate, root.Options); err != nil {
			return
		}
		if ignored {
			h.emitIgnoredDirFiles(candidate, root.Path)
		} else {
			installed = true
		}
	}
	if installed && !h.isStopping() {
		h.markStale(StaleEvent{Reason: StaleDirCreated, Source: SourceFSNotify, Path: path})
	}
}

// emitIgnoredDirFiles enqueues Ignored:true file events for validation-relevant
// files already written inside a newly created user-ignored directory during
// the creation-to-watch gap, without triggering a full-vault StaleDirCreated.
func (h *Hub) emitIgnoredDirFiles(dir, rootPath string) {
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if h.isStopping() {
			return context.Canceled
		}
		if err != nil {
			return nil
		}
		rel, relErr := h.vault.RelStrict(path)
		if relErr != nil || rel.String() == "" {
			return nil
		}
		relNorm := paths.NormalizeRelPathAuto(rel.String())
		if d.IsDir() {
			if path != dir && !h.shouldWatchIgnoredDir(relNorm) {
				return filepath.SkipDir
			}
			return nil
		}
		if h.ShouldDropVaultRelPath(relNorm) {
			return nil
		}
		if (h.defaultIgnore != nil && h.defaultIgnore.IsIgnored(relNorm, false)) || !isValidationRelevantIgnoredPath(relNorm) {
			return nil
		}
		h.enqueue(WatchEvent{
			RelPath: relNorm,
			AbsPath: path,
			Op:      OpCreate,
			IsDir:   false,
			Ignored: true,
			Root:    rootPath,
			Source:  SourceFSNotify,
		})
		return nil
	})
}
