package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/codeintel"
	"github.com/atomicobject/rhizome/pkg/app/indexcore"
	"github.com/atomicobject/rhizome/pkg/app/noteownership"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/paths"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/ignore"
	"github.com/atomicobject/rhizome/pkg/vault/notediscovery"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/atomicobject/rhizome/pkg/vault/watchhub"
)

type watcherConfig struct {
	vaultDef        obsidian.VaultDefinition
	resolved        repoconfig.Resolved
	noteSvc         *codeanchor.Service
	selector        noteownership.Selector
	indexExclusions map[string]struct{}
	noteIncludes    []string
	configHash      string
	ignoreDigest    string
}

func (c *watcherConfig) admitNote(p paths.NotePath, formats noteformat.Runtime, links *paths.SymlinkCache) bool {
	selection, err := c.selector.SelectCached(paths.RelPath(p), links)
	return err == nil && selection.Owner == notediscovery.Note && formats.CanProject(selection.Provider)
}

func (w *projectionWatcher) reloadSelection(current *watcherConfig) (*watcherConfig, error) {
	resolved, err := repoconfig.Load(w.vaultPath)
	if err != nil {
		return nil, fmt.Errorf("reload configuration: %w", err)
	}
	if err := resolved.ValidateFor(w.vaultPath); err != nil {
		return nil, err
	}
	if current.resolved.Code.IndexPath != resolved.Code.IndexPath {
		return nil, errors.New("indexPath changed; restart projection watcher")
	}
	updatedDef := definitionForConfiguration(w.vaultPath, current.vaultDef, resolved)
	nextCfg, err := buildWatcherConfig(w.ctx, w.vaultPath, updatedDef, resolved, w.formats, w.store, current)
	if err != nil {
		return nil, err
	}
	if w.hub != nil {
		w.hub.SetIndexPaths(resolvedIndexPaths(resolved))
		w.hub.ReplaceUserExcludes(updatedDef.Excludes)
	}
	w.cfg.Store(nextCfg)
	return nextCfg, nil
}

func (w *projectionWatcher) shouldDropVaultRelPath(cfg *watcherConfig, rel string) bool {
	if watchhub.ShouldDropVaultRelPath(rel) {
		return true
	}
	if w.hub != nil && w.hub.ShouldDropVaultRelPath(rel) {
		return true
	}
	return watchhub.MatchesExcludedRelPath(cfg.indexExclusions, rel)
}

func scopedOwnedPaths(d indexcore.Discovery) []paths.RelPath {
	var owned []paths.RelPath
	for _, c := range d.Snapshot.Candidates() {
		if c.Owner == notediscovery.Note || c.Owner == notediscovery.Code ||
			c.PreviousOwner == notediscovery.Note || c.PreviousOwner == notediscovery.Code {
			owned = append(owned, c.Path)
		}
	}
	sort.Slice(owned, func(i, j int) bool { return owned[i] < owned[j] })
	return owned
}

func buildWatcherConfig(
	ctx context.Context,
	vaultPath string,
	vaultDef obsidian.VaultDefinition,
	resolved repoconfig.Resolved,
	formats noteformat.Runtime,
	store *semdb.Store,
	previous *watcherConfig,
) (*watcherConfig, error) {
	codeCfg := resolved.Code
	roots, err := indexcore.ResolveCodeRoots(vaultPath, indexcore.CodeRoots(codeCfg))
	if err != nil {
		return nil, fmt.Errorf("resolve code roots: %w", err)
	}
	selector, err := noteownership.CompileSelector(noteownership.SelectorInput{
		VaultDefinition: vaultDef,
		Registry:        formats.Registry(),
		CodeRoots:       roots,
		CodeLanguage: func(ref paths.CodePathRef) codeanchor.Lang {
			lang, _ := codeanchor.LangForPath(ref.Abs.String())
			if codeCfg.AutomaticScope && codeCfg.LanguageDisabled(lang) {
				return ""
			}
			return lang
		},
	})
	if err != nil {
		return nil, fmt.Errorf("compile ownership selector: %w", err)
	}

	var noteSvc *codeanchor.Service
	if previous != nil && reflect.DeepEqual(previous.resolved.Code, codeCfg) {
		noteSvc = previous.noteSvc
	} else {
		var warmCtx context.Context
		if codeCfg.Enabled {
			warmCtx = ctx
		}
		noteSvc, _ = codeintel.NewCodeAnchorService(codeintel.CodeAnchorServiceConfig{
			VaultPath:        vaultPath,
			CodeCfg:          codeCfg,
			Store:            store,
			WarmCacheContext: warmCtx,
			IncludeIndexers:  codeCfg.Enabled,
			WriteAccess:      codeCfg.Enabled,
		})
	}

	var exclusions map[string]struct{}
	if vp, err := paths.NewVaultPaths(vaultPath); err == nil {
		exclusions = watchhub.BuildIndexPathExclusions(vp, resolvedIndexPaths(resolved))
	}
	return &watcherConfig{
		vaultDef:        vaultDef,
		resolved:        resolved,
		noteSvc:         noteSvc,
		selector:        selector,
		indexExclusions: exclusions,
		noteIncludes:    append([]string(nil), vaultDef.Includes...),
		configHash:      hashFile(filepath.Join(vaultPath, repoconfig.RhizomeDirName, repoconfig.RhizomeConfigFilename)),
		ignoreDigest:    ignore.SelectionIgnoreDigest(vaultDef.BasePath(), vaultDef.Excludes),
	}, nil
}

func resolvedIndexPaths(cfg repoconfig.Resolved) []string {
	raw := []string{
		cfg.Code.IndexPath,
		cfg.NoteEmbeddings.IndexPath,
		cfg.CodeEmbeddings.IndexPath,
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, p := range raw {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		clean := filepath.Clean(p)
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	return out
}

func definitionForConfiguration(vaultPath string, current obsidian.VaultDefinition, resolved repoconfig.Resolved) obsidian.VaultDefinition {
	if resolved.Local == nil {
		return current
	}
	updated := repoconfig.LocalConfigToDefinition(vaultPath, resolved.Local)
	if updated.Name == "" {
		updated.Name = current.Name
	}
	return updated
}

func hiddenPathExplicitlyIncluded(includes []string, rel string, isDir bool) bool {
	rel = strings.Trim(filepath.ToSlash(strings.TrimSpace(rel)), "/")
	if rel == "" || len(includes) == 0 {
		return false
	}
	parts := strings.Split(rel, "/")
	if !isDir && strings.HasPrefix(parts[len(parts)-1], ".") {
		return false
	}
	hiddenDir := ""
	for i, part := range parts {
		if strings.HasPrefix(part, ".") {
			hiddenDir = strings.Join(parts[:i+1], "/")
		}
	}
	if hiddenDir == "" {
		return false
	}
	prefix := strings.ToLower(hiddenDir) + "/"
	for _, raw := range includes {
		pat := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(raw)), "./")
		if strings.HasPrefix(strings.ToLower(pat), prefix) {
			return true
		}
	}
	return false
}
