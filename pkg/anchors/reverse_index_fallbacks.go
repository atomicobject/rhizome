package codeanchor

import (
	"context"
	"sort"
	"strings"
)

func (fb ReverseIndexFallback) coversUnscopedAllRefs() bool {
	return fb.PathFilter == nil && len(fb.ScopeModules) == 0 && !fb.BareOnly
}

func uniqueReverseIndexFallbacks(fallbacks []ReverseIndexFallback) []ReverseIndexFallback {
	if len(fallbacks) == 0 {
		return nil
	}
	type mergedFallback struct {
		ref          SymbolRef
		unscoped     bool
		bareOnly     bool
		pathFilter   func(string) bool
		scopeModules map[string]struct{}
	}
	merged := make(map[string]*mergedFallback, len(fallbacks))
	for _, fb := range fallbacks {
		key := symbolRefKey(fb.Ref)
		if key == "" {
			continue
		}
		entry := merged[key]
		if entry == nil {
			entry = &mergedFallback{
				ref:      fb.Ref,
				bareOnly: fb.BareOnly,
			}
			merged[key] = entry
		} else if !fb.BareOnly {
			entry.bareOnly = false
		}
		if entry.unscoped {
			continue
		}
		mods := uniqueStrings(fb.ScopeModules)
		if fb.PathFilter == nil && len(mods) == 0 {
			entry.unscoped = true
			entry.pathFilter = nil
			entry.scopeModules = nil
			continue
		}
		if len(mods) > 0 {
			if entry.scopeModules == nil {
				entry.scopeModules = make(map[string]struct{}, len(mods))
			}
			for _, mod := range mods {
				entry.scopeModules[mod] = struct{}{}
			}
		}
		if fb.PathFilter != nil {
			if entry.pathFilter == nil {
				entry.pathFilter = fb.PathFilter
			} else {
				prev := entry.pathFilter
				next := fb.PathFilter
				entry.pathFilter = func(path string) bool {
					return prev(path) || next(path)
				}
			}
		}
	}
	if len(merged) == 0 {
		return nil
	}
	keys := make([]string, 0, len(merged))
	for key := range merged {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]ReverseIndexFallback, 0, len(keys))
	for _, key := range keys {
		entry := merged[key]
		var mods []string
		if !entry.unscoped && len(entry.scopeModules) > 0 {
			mods = make([]string, 0, len(entry.scopeModules))
			for mod := range entry.scopeModules {
				mods = append(mods, mod)
			}
			sort.Strings(mods)
		}
		out = append(out, ReverseIndexFallback{
			Ref:          entry.ref,
			PathFilter:   entry.pathFilter,
			ScopeModules: mods,
			BareOnly:     entry.bareOnly,
		})
	}
	return out
}

func (s *Service) lookupFallbackReferrerPaths(
	ctx context.Context,
	refStore intelRefStore,
	fallbacks []ReverseIndexFallback,
	onMatch func(path string),
) error {
	if len(fallbacks) == 0 {
		return nil
	}
	scopedStore, hasScopedStore := s.store.(intelScopedBareFallbackStore)

	var bareQueries []ScopedBareSymbolRefQuery
	var generalFallbacks []ReverseIndexFallback
	for _, fb := range fallbacks {
		key := symbolRefKey(fb.Ref)
		if key == "" {
			continue
		}
		if hasScopedStore && fb.BareOnly && strings.TrimSpace(fb.Ref.Pkg) == "" && fb.PathFilter == nil {
			bareQueries = append(bareQueries, ScopedBareSymbolRefQuery{
				Key:          key,
				Lang:         fb.Ref.Lang,
				Name:         strings.TrimSpace(fb.Ref.Name),
				Member:       fb.Ref.Lang == LangPhp && fb.Ref.Member,
				ScopeModules: fb.ScopeModules,
			})
			continue
		}
		generalFallbacks = append(generalFallbacks, fb)
	}

	if len(bareQueries) > 0 {
		referrers, err := lookupReferrerPaths(ctx, bareQueries, scopedStore.ReferrerPathsByBareSymbolRefsInModules)
		if err != nil {
			return err
		}
		for _, paths := range referrers {
			for _, path := range paths {
				onMatch(path)
			}
		}
	}

	if len(generalFallbacks) == 0 {
		return nil
	}

	fallbackRefs := make([]SymbolRef, 0, len(generalFallbacks))
	fallbackByKey := make(map[string]ReverseIndexFallback, len(generalFallbacks))
	for _, fb := range generalFallbacks {
		key := symbolRefKey(fb.Ref)
		if key == "" {
			continue
		}
		fallbackRefs = append(fallbackRefs, fb.Ref)
		fallbackByKey[key] = fb
	}
	fallbackRefs = uniqueSymbolRefs(fallbackRefs)
	if len(fallbackRefs) == 0 {
		return nil
	}
	referrers, err := lookupReferrerPaths(ctx, fallbackRefs, refStore.ReferrerPathsBySymbolRefs)
	if err != nil {
		return err
	}

	var moduleDefsByPath map[string][]ModuleDefRow
	needsModuleDefs := false
	candidatePaths := make([]string, 0)
	for key, paths := range referrers {
		if len(fallbackByKey[key].ScopeModules) > 0 {
			needsModuleDefs = true
			candidatePaths = append(candidatePaths, paths...)
		}
	}
	if needsModuleDefs && len(candidatePaths) > 0 {
		moduleDefsByPath, err = refStore.ModuleDefsByPaths(ctx, uniqueStrings(candidatePaths))
		if err != nil {
			return err
		}
	}

	var bareCandidatePaths []string
	matchedByKey := make(map[string][]string, len(referrers))
	for key, paths := range referrers {
		fb := fallbackByKey[key]
		var allowedModules map[string]struct{}
		if len(fb.ScopeModules) > 0 {
			allowedModules = make(map[string]struct{}, len(fb.ScopeModules))
			for _, mod := range fb.ScopeModules {
				if mod = strings.TrimSpace(mod); mod != "" {
					allowedModules[mod] = struct{}{}
				}
			}
		}
		needsBareCheck := fb.BareOnly && strings.TrimSpace(fb.Ref.Pkg) == ""
		for _, path := range paths {
			if len(allowedModules) > 0 || fb.PathFilter != nil {
				matched := false
				if len(allowedModules) > 0 {
					matched = s.pathMatchesScopeModulesOrMissingMeta(path, fb.Ref.Lang, allowedModules, moduleDefsByPath)
				}
				if !matched && fb.PathFilter != nil && fb.PathFilter(path) {
					matched = true
				}
				if !matched {
					continue
				}
			}
			if needsBareCheck {
				matchedByKey[key] = append(matchedByKey[key], path)
				bareCandidatePaths = append(bareCandidatePaths, path)
				continue
			}
			onMatch(path)
		}
	}
	if len(bareCandidatePaths) == 0 {
		return nil
	}
	symbolRefsByPath, err := refStore.SymbolRefsByPaths(ctx, uniqueStrings(bareCandidatePaths))
	if err != nil {
		return err
	}
	for key, paths := range matchedByKey {
		fb := fallbackByKey[key]
		for _, path := range paths {
			if s.pathHasBareSymbolRef(path, fb.Ref, symbolRefsByPath) {
				onMatch(path)
			}
		}
	}
	return nil
}

func (s *Service) pathHasBareSymbolRef(path string, ref SymbolRef, symbolRefsByPath map[string][]SymbolRefRow) bool {
	rows := symbolRefsByPath[path]
	if len(rows) == 0 {
		if relPath, err := s.relCodePath(path); err == nil && relPath != "" && relPath != path {
			rows = symbolRefsByPath[relPath]
		}
	}
	wantName := strings.TrimSpace(ref.Name)
	wantMember := ref.Lang == LangPhp && ref.Member
	for _, row := range rows {
		if row.DstLang != ref.Lang || strings.TrimSpace(row.DstPkg) != "" {
			continue
		}
		if strings.TrimSpace(row.DstName) != wantName {
			continue
		}
		if ref.Lang == LangPhp && row.DstMember != wantMember {
			continue
		}
		return true
	}
	return false
}

func (s *Service) pathMatchesScopeModulesOrMissingMeta(
	path string,
	lang Lang,
	allowedModules map[string]struct{},
	moduleDefsByPath map[string][]ModuleDefRow,
) bool {
	defs := moduleDefsByPath[path]
	if len(defs) == 0 {
		if relPath, err := s.relCodePath(path); err == nil && relPath != "" && relPath != path {
			defs = moduleDefsByPath[relPath]
		}
	}
	hasLangMeta := false
	for _, def := range defs {
		if def.Lang != lang {
			continue
		}
		mod := strings.TrimSpace(def.Module)
		if mod == "" {
			continue
		}
		hasLangMeta = true
		if _, ok := allowedModules[mod]; ok {
			return true
		}
	}
	// Missing package metadata for this file/language: fail open so valid callers are not skipped.
	return !hasLangMeta
}
