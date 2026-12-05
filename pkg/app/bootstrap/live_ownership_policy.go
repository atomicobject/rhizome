package bootstrap

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/codeintel"
	"github.com/atomicobject/rhizome/pkg/app/noteownership"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/vault/cache"
	"github.com/atomicobject/rhizome/pkg/vault/notediscovery"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
)

type liveNoteSelectionState struct {
	policy cache.SelectionPolicy
}

func (rt *LiveRuntime) setNoteSelectionPolicy(policy cache.SelectionPolicy) {
	if rt != nil {
		rt.noteSelection.Store(&liveNoteSelectionState{policy: policy})
	}
}

func (rt *LiveRuntime) currentOwnershipVaultDefinition() obsidian.VaultDefinition {
	if rt != nil {
		if current := rt.ownershipVaultDef.Load(); current != nil {
			return *current
		}
		return rt.VaultDef
	}
	return obsidian.VaultDefinition{}
}

// publishOwnershipConfiguration changes the selection and its public snapshot
// only after proving that existing resources remain valid for the new settings.
func (rt *LiveRuntime) publishOwnershipConfiguration(definition obsidian.VaultDefinition, resolved repoconfig.Resolved, policy cache.SelectionPolicy) (*codeanchor.Service, error) {
	rt.ownershipConfigMu.Lock()
	defer rt.ownershipConfigMu.Unlock()
	if err := resolved.ValidateFor(rt.VaultPath); err != nil {
		return nil, err
	}
	current := rt.Configuration()
	if err := validateLiveResourceConfiguration(current, resolved); err != nil {
		return nil, err
	}
	if hub := rt.hub.Load(); hub != nil {
		hub.SetIndexPaths(liveIndexPaths(resolved))
		hub.ReplaceUserExcludes(definition.Excludes)
	}
	service := rt.codeAnchorSvc.Load()
	if !reflect.DeepEqual(current.Code, resolved.Code) {
		if err := rt.updateCodeWatchRoots(current.Code, resolved.Code); err != nil {
			return nil, err
		}
		if store := rt.intelStore.Load(); store != nil {
			includeIndexers := resolved.Code.Enabled && rt.requirements.Includes(RuntimeCapabilityCodeAnchorWarmup)
			var warmCtx context.Context
			if includeIndexers {
				warmCtx = rt.ctx
			}
			service, _ = codeintel.NewCodeAnchorService(codeintel.CodeAnchorServiceConfig{
				VaultPath: rt.VaultPath, CodeCfg: resolved.Code, Store: store,
				IncludeIndexers: includeIndexers, WriteAccess: includeIndexers, WarmCacheContext: warmCtx,
			})
			rt.codeAnchorSvc.Store(service)
		}
	}
	if service := rt.cache.Load(); service != nil {
		service.ReplaceSelectionPolicy(policy)
	}
	rt.resolvedConfig.Store(&resolved)
	codeCfg := resolved.Code
	rt.codeCfg.Store(&codeCfg)
	rt.ownershipVaultDef.Store(&definition)
	rt.setNoteSelectionPolicy(policy)
	rt.configGeneration.advance(rt.VaultPath)
	return service, nil
}

func (rt *LiveRuntime) publishPhase3OwnershipConfiguration() (codeanchor.Config, error) {
	if rt == nil {
		return codeanchor.Config{}, nil
	}
	rt.ownershipConfigMu.Lock()
	defer rt.ownershipConfigMu.Unlock()

	codeCfg := rt.Configuration().Code
	if cacheService := rt.cache.Load(); cacheService != nil {
		policy, policyErr := liveCacheSelectionPolicy(rt.currentOwnershipVaultDefinition(), rt.noteFormats, codeCfg)
		if policyErr != nil {
			return codeanchor.Config{}, policyErr
		}
		cacheService.ReplaceSelectionPolicy(policy)
		rt.setNoteSelectionPolicy(policy)
	}
	rt.codeCfg.Store(&codeCfg)
	return codeCfg, nil
}

// NotePathOwned reports whether the current vault and code configuration
// assign a canonical path to an executable note provider. Startup readiness
// uses this same selector as live cache and ownership discovery. A read
// request passes its own links cache so each directory resolves once; nil
// resolves fresh.
func (rt *LiveRuntime) NotePathOwned(rawPath string, links *paths.SymlinkCache) bool {
	if rt == nil {
		return false
	}
	notePath, err := paths.CleanNotePath(rawPath)
	if err != nil || notePath.String() != rawPath {
		return false
	}
	policy, err := rt.noteSelectionPolicy()
	if err != nil {
		return false
	}
	if policy.AdmitForRead != nil {
		return policy.AdmitForRead(notePath, links)
	}
	return policy.Admit(notePath)
}

// UsableNoteMetadataCount evaluates the active provider and ownership policy
// once, then counts durable exact-note rows that remain readable.
func (rt *LiveRuntime) UsableNoteMetadataCount(ctx context.Context) (int64, error) {
	if rt == nil {
		return 0, nil
	}
	store := rt.IntelStore()
	if store == nil {
		return 0, nil
	}
	policy, err := rt.noteSelectionPolicy()
	if err != nil {
		return 0, err
	}
	return rt.noteMetadataIndexer.UsableNoteMetadataCount(ctx, store, func(path string) bool {
		notePath, cleanErr := paths.CleanNotePath(path)
		return cleanErr == nil && notePath.String() == path && policy.Admit(notePath)
	})
}

func (rt *LiveRuntime) noteSelectionPolicy() (cache.SelectionPolicy, error) {
	if current := rt.noteSelection.Load(); current != nil {
		return current.policy, nil
	}
	codeCfg := rt.codeCfg.Load()
	if codeCfg == nil {
		loaded := rt.Configuration().Code
		codeCfg = &loaded
	}
	policy, err := liveCacheSelectionPolicy(rt.currentOwnershipVaultDefinition(), rt.noteFormats, *codeCfg)
	if err == nil {
		rt.setNoteSelectionPolicy(policy)
	}
	return policy, err
}

// liveCacheSelectionPolicy makes the cache a projection of the ownership
// selector. Cache rejection never suppresses the raw event consumed by the
// ownership coordinator.
func liveCacheSelectionPolicy(vaultDef obsidian.VaultDefinition, runtime noteformat.Runtime, codeCfg codeanchor.Config) (cache.SelectionPolicy, error) {
	roots := liveCodeRoots(vaultDef.BasePath(), codeCfg)
	selector, err := noteownership.CompileSelector(noteownership.SelectorInput{
		VaultDefinition: vaultDef,
		Registry:        runtime.Registry(),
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
		return cache.SelectionPolicy{}, err
	}
	admit := func(path paths.NotePath, links *paths.SymlinkCache) bool {
		selection, err := selector.SelectCached(paths.RelPath(path), links)
		return err == nil && selection.Owner == notediscovery.Note && runtime.CanProject(selection.Provider)
	}
	ignoreDigest := cache.SelectionIgnoreDigest(vaultDef.BasePath(), vaultDef.Excludes)
	policy := cache.SelectionPolicy{
		UserExcludes: vaultDef.Excludes,
		Admit:        func(path paths.NotePath) bool { return admit(path, nil) },
		AdmitForRead: admit,
		Key:          liveCacheSelectionPolicyKey(vaultDef, runtime, codeCfg, roots, ignoreDigest),
		IgnoreDigest: ignoreDigest,
	}
	if vaultDef.IsCollection() {
		policy.DiscoverFiles = func() ([]string, error) { return obsidian.DiscoverFiles(vaultDef) }
	}
	return policy, nil
}

func liveCacheSelectionPolicyKey(vaultDef obsidian.VaultDefinition, runtime noteformat.Runtime, codeCfg codeanchor.Config, roots []paths.AbsPath, ignoreDigest string) string {
	sum := sha256.New()
	writePart := func(s string) {
		_, _ = sum.Write([]byte(strconv.Itoa(len(s))))
		_, _ = sum.Write([]byte{':'})
		_, _ = sum.Write([]byte(s))
		_, _ = sum.Write([]byte{0})
	}
	basePath := filepath.Clean(vaultDef.BasePath())
	writePart("v1")
	writePart(basePath)
	writePart(strconv.FormatBool(vaultDef.IsCollection()))
	writePart(strconv.Itoa(len(vaultDef.Includes)))
	for _, pattern := range vaultDef.Includes {
		writePart(pattern)
	}
	writePart(strconv.Itoa(len(vaultDef.Excludes)))
	for _, pattern := range vaultDef.Excludes {
		writePart(pattern)
	}
	writePart(strconv.Itoa(len(roots)))
	for _, root := range roots {
		writePart(root.String())
	}
	writePart(strconv.FormatBool(codeCfg.AutomaticScope))
	disabled := make([]string, 0, len(codeCfg.DisabledLanguages))
	for _, lang := range codeCfg.DisabledLanguages {
		disabled = append(disabled, string(lang))
	}
	sort.Strings(disabled)
	writePart(strconv.Itoa(len(disabled)))
	for _, lang := range disabled {
		writePart(lang)
	}
	registry := runtime.Registry()
	ids := registry.IDs()
	writePart(strconv.Itoa(len(ids)))
	for _, id := range ids {
		provider, ok := registry.Provider(id)
		if !ok {
			continue
		}
		desc := provider.Descriptor()
		writePart(string(desc.ID))
		writePart(desc.ProviderVersion)
		writePart(desc.ProjectionVersion)
		writePart(string(desc.OwnershipPolicy))
		writePart(strconv.FormatBool(runtime.CanProject(desc.ID)))
		writePart(strconv.Itoa(len(desc.Extensions)))
		for _, ext := range desc.Extensions {
			writePart(ext)
		}
	}
	writePart(ignoreDigest)
	return hex.EncodeToString(sum.Sum(nil))
}

func liveCodeRoots(vaultPath string, codeCfg codeanchor.Config) []paths.AbsPath {
	configured := append([]string{}, codeCfg.PythonRoots...)
	configured = append(configured, codeCfg.GoRoots...)
	configured = append(configured, codeCfg.TSRoots...)
	configured = append(configured, codeCfg.CSharpRoots...)
	configured = append(configured, codeCfg.PHPRoots...)
	seen := make(map[string]struct{}, len(configured))
	roots := make([]paths.AbsPath, 0, len(configured))
	for _, root := range configured {
		root = strings.TrimSpace(root)
		if root == "" {
			continue
		}
		if !filepath.IsAbs(root) {
			root = filepath.Join(vaultPath, root)
		}
		canonical := paths.NormalizeAbsPathForCompare(root)
		if canonical == "" {
			continue
		}
		if _, duplicate := seen[canonical]; duplicate {
			continue
		}
		seen[canonical] = struct{}{}
		roots = append(roots, paths.AbsPath(root))
	}
	sort.Slice(roots, func(i, j int) bool { return roots[i].String() < roots[j].String() })
	return roots
}

func (w *unifiedSemanticWatcher) reloadOwnershipSelection() error {
	_, err := w.reloadOwnershipSelectionWithDigest()
	return err
}

func (w *unifiedSemanticWatcher) reloadOwnershipSelectionWithDigest() (string, error) {
	resolved, err := repoconfig.Load(w.vaultPath)
	if err != nil {
		return "", fmt.Errorf("reload configuration: %w", err)
	}
	updated := definitionForConfiguration(w.vaultPath, w.vaultDef, resolved)
	codeCfg := resolved.Code
	policy, err := liveCacheSelectionPolicy(updated, w.noteRuntime, codeCfg)
	if err != nil {
		return "", fmt.Errorf("compile cache ownership selection: %w", err)
	}
	if w.configuration != nil {
		if err := validateLiveResourceConfiguration(*w.configuration, resolved); err != nil {
			return "", err
		}
	}
	if w.onConfigurationChanged != nil {
		service, err := w.onConfigurationChanged(updated, resolved, policy)
		if err != nil {
			return "", err
		}
		if service != nil {
			w.noteSvc = service
		}
	} else {
		if w.watchHub != nil {
			w.watchHub.SetIndexPaths(liveIndexPaths(resolved))
			w.watchHub.ReplaceUserExcludes(updated.Excludes)
		}
		w.cacheService.ReplaceSelectionPolicy(policy)
	}
	w.vaultDef = updated
	w.codeCfg = codeCfg
	w.configuration = &resolved
	w.setWatcherPathPolicy(updated, &resolved)

	return policy.IgnoreDigest, nil
}

func (w *unifiedSemanticWatcher) refreshOntologySelection() error {
	if !w.vaultDef.IsCollection() {
		return nil
	}
	var updated obsidian.VaultDefinition
	var resolved repoconfig.Resolved
	if w.configuration != nil && w.configuration.Local != nil {
		resolved = *w.configuration
		updated = definitionForConfiguration(w.vaultPath, w.vaultDef, resolved)
	} else {
		loaded, err := repoconfig.Load(w.vaultPath)
		if err != nil {
			return nil
		}
		resolved = loaded
		updated = definitionForConfiguration(w.vaultPath, w.vaultDef, resolved)
	}
	if slices.Equal(updated.Includes, w.vaultDef.Includes) {
		return nil
	}
	policy, err := liveCacheSelectionPolicy(updated, w.noteRuntime, w.codeCfg)
	if err != nil {
		return fmt.Errorf("compile cache ownership selection: %w", err)
	}
	if w.onConfigurationChanged != nil && w.configuration != nil {
		service, err := w.onConfigurationChanged(updated, resolved, policy)
		if err != nil {
			return err
		}
		if service != nil {
			w.noteSvc = service
		}
	} else {
		w.cacheService.ReplaceSelectionPolicy(policy)
	}
	w.vaultDef = updated
	w.setWatcherPathPolicy(updated, &resolved)
	return nil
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
