package bootstrap

import (
	"context"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/codeintel"
	"github.com/atomicobject/rhizome/pkg/app/noteownership"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/vault/ignore"
	"github.com/atomicobject/rhizome/pkg/vault/notediscovery"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
)

type noteSelectionPolicy struct {
	admit        func(paths.NotePath) bool
	admitForRead func(paths.NotePath, *paths.SymlinkCache) bool
}

type liveNoteSelectionState struct {
	policy noteSelectionPolicy
}

func (rt *LiveRuntime) setNoteSelectionPolicy(policy noteSelectionPolicy) {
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
func (rt *LiveRuntime) publishOwnershipConfiguration(definition obsidian.VaultDefinition, resolved repoconfig.Resolved, policy noteSelectionPolicy) (*codeanchor.Service, error) {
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
	if rt.noteSelection.Load() != nil {
		policy, policyErr := compileNoteSelectionPolicy(rt.currentOwnershipVaultDefinition(), rt.noteFormats, codeCfg)
		if policyErr != nil {
			return codeanchor.Config{}, policyErr
		}
		rt.setNoteSelectionPolicy(policy)
	}
	rt.codeCfg.Store(&codeCfg)
	return codeCfg, nil
}

// NotePathOwned reports whether the current vault and code configuration
// assign a canonical path to an executable note provider. Startup readiness
// uses this same selector as live ownership discovery. A read request passes
// its own links cache so each directory resolves once; nil resolves fresh.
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
	if policy.admitForRead != nil {
		return policy.admitForRead(notePath, links)
	}
	if policy.admit != nil {
		return policy.admit(notePath)
	}
	return false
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
		return cleanErr == nil && notePath.String() == path && policy.admit != nil && policy.admit(notePath)
	})
}

func (rt *LiveRuntime) noteSelectionPolicy() (noteSelectionPolicy, error) {
	if current := rt.noteSelection.Load(); current != nil {
		return current.policy, nil
	}
	codeCfg := rt.codeCfg.Load()
	if codeCfg == nil {
		loaded := rt.Configuration().Code
		codeCfg = &loaded
	}
	policy, err := compileNoteSelectionPolicy(rt.currentOwnershipVaultDefinition(), rt.noteFormats, *codeCfg)
	if err == nil {
		rt.setNoteSelectionPolicy(policy)
	}
	return policy, err
}

// compileNoteSelectionPolicy compiles the note-ownership admission predicate
// shared by runtime reads, readiness checks, and watcher sync.
func compileNoteSelectionPolicy(vaultDef obsidian.VaultDefinition, runtime noteformat.Runtime, codeCfg codeanchor.Config) (noteSelectionPolicy, error) {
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
		return noteSelectionPolicy{}, err
	}
	admit := func(path paths.NotePath, links *paths.SymlinkCache) bool {
		selection, err := selector.SelectCached(paths.RelPath(path), links)
		return err == nil && selection.Owner == notediscovery.Note && runtime.CanProject(selection.Provider)
	}
	return noteSelectionPolicy{
		admit:        func(path paths.NotePath) bool { return admit(path, nil) },
		admitForRead: admit,
	}, nil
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
	return w.reloadSelection(false)
}

// reloadSelection publishes the selection on disk and returns its ignore digest
// read after publication. With skipPublished it returns early when the disk
// matches the published selection; only explicit indexes skip, because the
// watcher reloads on every configuration or ignore event.
func (w *unifiedSemanticWatcher) reloadSelection(skipPublished bool) (string, error) {
	resolved, err := repoconfig.Load(w.vaultPath)
	if err != nil {
		return "", fmt.Errorf("reload configuration: %w", err)
	}
	updated := definitionForConfiguration(w.vaultPath, w.vaultDef, resolved)
	// The selector reads ignore files itself; a digest that changes across
	// compilation is recorded as unknown so the next explicit index reloads.
	before := ignore.SelectionIgnoreDigest(updated.BasePath(), updated.Excludes)
	if skipPublished && w.configuration != nil && before == w.selectionIgnoreDigest &&
		reflect.DeepEqual(resolved, *w.configuration) && reflect.DeepEqual(updated, w.vaultDef) {
		return before, nil
	}
	if w.beforeSelectionCompile != nil {
		w.beforeSelectionCompile()
	}
	codeCfg := resolved.Code
	policy, err := compileNoteSelectionPolicy(updated, w.noteRuntime, codeCfg)
	if err != nil {
		return "", fmt.Errorf("compile ownership selection: %w", err)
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
	}
	w.vaultDef = updated
	w.codeCfg = codeCfg
	w.configuration = &resolved
	w.setWatcherPathPolicy(updated, &resolved)
	// shortcut: an edit reverted to identical bytes between the two reads goes
	// unseen until the watcher applies its event; bind the digest to the
	// selector's own reads if explicit indexes must catch that too.
	digest := ignore.SelectionIgnoreDigest(updated.BasePath(), updated.Excludes)
	w.selectionIgnoreDigest = digest
	if digest != before {
		w.selectionIgnoreDigest = ""
	}
	return digest, nil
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
	policy, err := compileNoteSelectionPolicy(updated, w.noteRuntime, w.codeCfg)
	if err != nil {
		return fmt.Errorf("compile ownership selection: %w", err)
	}
	if w.onConfigurationChanged != nil && w.configuration != nil {
		service, err := w.onConfigurationChanged(updated, resolved, policy)
		if err != nil {
			return err
		}
		if service != nil {
			w.noteSvc = service
		}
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

// ApplyPendingSelection publishes a configuration or ignore edit the watcher
// has not published yet. An explicit index preempts the watcher batch that
// would publish it, so it calls this under its lease to index the selection on
// disk. It compares against the published selection and leaves the watcher's
// own reconciliation and notifications pending.
//
// An explicit index accepted during startup waits for leader startup to create
// the watcher, which then starts from the startup selection. Nothing on that
// path takes the index lease this job holds, and runtime cancellation or the
// job's ctx ends the wait.
func (rt *LiveRuntime) ApplyPendingSelection(ctx context.Context) error {
	if !rt.disableLeaderWork && rt.IsLeader() {
		if rt.beforeLiveWatcherWait != nil {
			rt.beforeLiveWatcherWait()
		}
		select {
		case <-rt.liveWatcherSettled:
		case <-ctx.Done():
			return ctx.Err()
		case <-rt.ctx.Done():
			return context.Canceled
		}
	}
	if w := rt.liveWatcher.Load(); w != nil {
		return w.applyPendingSelection()
	}
	return nil
}

func (w *unifiedSemanticWatcher) applyPendingSelection() error {
	_, err := w.reloadSelection(true)
	return err
}
