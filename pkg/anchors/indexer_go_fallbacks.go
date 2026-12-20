package codeanchor

import (
	"sort"
	"strings"
)

func (*GoIndexer) ReverseIndexFallbacks(deltas DefDeltas) []ReverseIndexFallback {
	symbols := append(append([]SymbolRef{}, deltas.AddedSymbols...), deltas.RemovedSymbols...)
	if len(symbols) == 0 {
		return nil
	}
	// Bare Go method calls (x.Run()) resolve within the caller's package via
	// intel_module_defs / go/types. Scope bare fallbacks to the callee's package
	// import path(s) while keeping exact/external refs on the exact symbolRefs
	// lookup path. Preserve all method names (including unexported/common ones)
	// because same-package Go derived relationships still depend on them.
	type entry struct {
		unscoped bool
		modules  map[string]struct{}
	}
	byName := make(map[string]*entry)
	var names []string
	for _, ref := range symbols {
		if ref.Lang != LangGo {
			continue
		}
		name := strings.TrimSpace(ref.Name)
		if name == "" || !goMethodPkg(ref.Pkg) {
			continue
		}
		e := byName[name]
		if e == nil {
			e = &entry{}
			byName[name] = e
			names = append(names, name)
		}
		if e.unscoped {
			continue
		}
		mods := goScopeModulesFromMethodPkg(ref.Pkg)
		if len(mods) == 0 {
			e.unscoped = true
			e.modules = nil
			continue
		}
		if e.modules == nil {
			e.modules = make(map[string]struct{}, len(mods))
		}
		for _, mod := range mods {
			e.modules[mod] = struct{}{}
		}
	}
	if len(names) == 0 {
		return nil
	}
	sort.Strings(names)
	fallbacks := make([]ReverseIndexFallback, 0, len(names))
	for _, name := range names {
		e := byName[name]
		var mods []string
		if !e.unscoped && len(e.modules) > 0 {
			mods = make([]string, 0, len(e.modules))
			for mod := range e.modules {
				mods = append(mods, mod)
			}
			sort.Strings(mods)
		}
		fallbacks = append(fallbacks, ReverseIndexFallback{
			Ref:          SymbolRef{Lang: LangGo, Name: name},
			ScopeModules: mods,
			BareOnly:     true,
		})
	}
	return fallbacks
}

func goMethodPkg(pkg string) bool {
	if strings.TrimSpace(pkg) == "" {
		return false
	}
	lastSlash := strings.LastIndex(pkg, "/")
	lastDot := strings.LastIndex(pkg, ".")
	return lastDot > lastSlash
}

// goScopeModulesFromMethodPkg extracts Go package import path(s) matching
// intel_module_defs for a method symbol Pkg ("<importPath>.<Receiver>").
// Slashless package paths (such as `module app` or no-go.mod top-level dirs)
// return nil to fail open because goImportPathFromSymbols only strips receiver
// suffixes after a slash, so method-only files in the same package can persist
// receiver-qualified module keys (e.g. `app.Service`). When a leaf segment after
// the last slash contains dots (e.g. "example.com/repo.v2.Type"), both the full
// import path and the first-dot-trimmed form emitted by goImportPathFromSymbols
// are returned so persisted module rows match cleanly.
func goScopeModulesFromMethodPkg(pkg string) []string {
	pkg = strings.TrimSpace(pkg)
	if pkg == "" {
		return nil
	}
	lastSlash := strings.LastIndex(pkg, "/")
	if lastSlash < 0 {
		return nil
	}
	lastDot := strings.LastIndex(pkg, ".")
	if lastDot <= lastSlash {
		return nil
	}
	firstDot := strings.Index(pkg[lastSlash:], ".")
	if firstDot <= 1 {
		// Dot-prefixed leaf segments (e.g. `example.com/app/.tools.Service`) or
		// malformed `.../.Bad` cause goImportPathFromSymbols to trim at the first
		// dot after the slash (`example.com/app/`). Fail open rather than skipping
		// valid callers.
		return nil
	}
	var out []string
	if mod := strings.TrimSpace(pkg[:lastDot]); mod != "" {
		out = append(out, mod)
	}
	if storedMod := strings.TrimSpace(pkg[:lastSlash+firstDot]); storedMod != "" && (len(out) == 0 || storedMod != out[0]) {
		out = append(out, storedMod)
	}
	return out
}
