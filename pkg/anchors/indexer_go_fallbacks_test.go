//go:build cgo

package codeanchor_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/stretchr/testify/require"
)

func TestGoIndexer_ReverseIndexFallbacks_ScopesPackagesAndPreservesAllMethodNames(t *testing.T) {
	idx := codeanchor.NewGoIndexer()
	deltas := codeanchor.DefDeltas{
		AddedSymbols: []codeanchor.SymbolRef{
			{Lang: codeanchor.LangGo, Pkg: "example.com/app/pkgA.Service", Name: "Run"},
			{Lang: codeanchor.LangGo, Pkg: "example.com/app/pkgA.Service", Name: "helper"},
			{Lang: codeanchor.LangGo, Pkg: "example.com/app/pkgA.Service", Name: "Close"},
			{Lang: codeanchor.LangGo, Pkg: "example.com/repo.v2.Client", Name: "Open"},
			{Lang: codeanchor.LangGo, Pkg: "example.com/app/pkgA", Name: "TopLevel"},
		},
		RemovedSymbols: []codeanchor.SymbolRef{
			{Lang: codeanchor.LangGo, Pkg: "example.com/app/pkgB.Worker", Name: "Run"},
			{Lang: codeanchor.LangGo, Pkg: "app.Service", Name: "SlashlessMethod"},
			{Lang: codeanchor.LangGo, Pkg: "example.com/app/.tools.Service", Name: "DotDirMethod"},
			{Lang: codeanchor.LangGo, Pkg: ".Malformed", Name: "UnscopedName"},
		},
	}

	fallbacks := idx.ReverseIndexFallbacks(deltas)
	byName := make(map[string]codeanchor.ReverseIndexFallback, len(fallbacks))
	for _, fb := range fallbacks {
		byName[fb.Ref.Name] = fb
	}

	require.NotContains(t, byName, "TopLevel")

	runFB := byName["Run"]
	require.True(t, runFB.BareOnly)
	require.Equal(t, []string{"example.com/app/pkgA", "example.com/app/pkgB"}, runFB.ScopeModules)

	// Unexported and common methods remain emitted (scoped) so same-package
	// Go derived-relationship dependents keep their rebuild/derived scopes.
	helperFB := byName["helper"]
	require.True(t, helperFB.BareOnly)
	require.Equal(t, []string{"example.com/app/pkgA"}, helperFB.ScopeModules)

	closeFB := byName["Close"]
	require.True(t, closeFB.BareOnly)
	require.Equal(t, []string{"example.com/app/pkgA"}, closeFB.ScopeModules)

	// Dotted leaf segments include both full import path and stored form.
	openFB := byName["Open"]
	require.True(t, openFB.BareOnly)
	require.Equal(t, []string{"example.com/repo", "example.com/repo.v2"}, openFB.ScopeModules)

	// Slashless package paths (e.g. `module app`) fail open because method-only
	// files in that package persist receiver-qualified module keys (`app.Service`).
	slashlessFB := byName["SlashlessMethod"]
	require.True(t, slashlessFB.BareOnly)
	require.Empty(t, slashlessFB.ScopeModules)

	// Dot-prefixed leaf packages (e.g. `.tools`) fail open because
	// goImportPathFromSymbols trims at the first dot after the slash.
	dotDirFB := byName["DotDirMethod"]
	require.True(t, dotDirFB.BareOnly)
	require.Empty(t, dotDirFB.ScopeModules)

	// Malformed receiver pkg fails open to unscoped bare fallback rather than dropping.
	malformedFB := byName["UnscopedName"]
	require.True(t, malformedFB.BareOnly)
	require.Empty(t, malformedFB.ScopeModules)

	// Merging residuals widens scopes and BareOnly conservatively.
	merged := codeanchor.MergeCallEdgeResidual(
		codeanchor.CallEdgeResidual{
			Fallbacks: []codeanchor.ReverseIndexFallback{
				{Ref: codeanchor.SymbolRef{Lang: codeanchor.LangGo, Name: "Run"}, ScopeModules: []string{"example.com/app/pkgA"}, BareOnly: true},
				{Ref: codeanchor.SymbolRef{Lang: codeanchor.LangGo, Name: "Open"}, ScopeModules: []string{"example.com/app/pkgA"}, BareOnly: true},
			},
		},
		codeanchor.CallEdgeResidual{
			Fallbacks: []codeanchor.ReverseIndexFallback{
				{Ref: codeanchor.SymbolRef{Lang: codeanchor.LangGo, Name: "Run"}, ScopeModules: []string{"example.com/app/pkgB"}, BareOnly: true},
				{Ref: codeanchor.SymbolRef{Lang: codeanchor.LangGo, Name: "Open"}, BareOnly: false},
			},
		},
	)
	require.Len(t, merged.Fallbacks, 2)
	mergedByName := make(map[string]codeanchor.ReverseIndexFallback, len(merged.Fallbacks))
	for _, fb := range merged.Fallbacks {
		mergedByName[fb.Ref.Name] = fb
	}
	require.True(t, mergedByName["Run"].BareOnly)
	require.Equal(t, []string{"example.com/app/pkgA", "example.com/app/pkgB"}, mergedByName["Run"].ScopeModules)
	require.False(t, mergedByName["Open"].BareOnly)
	require.Empty(t, mergedByName["Open"].ScopeModules)
}

// refOnlyStore exposes only Store + intelRefStore (hiding ReferrerPathsByBareSymbolRefsInModules)
// to verify the ModuleDefsByPaths fallback path matches the SQL fast path.
type refOnlyStore struct {
	codeanchor.Store
	refs interface {
		ReplaceIntelSymbolRefsForPathsBatch(ctx context.Context, batches map[string][]codeanchor.SymbolRefRow) error
		ReplaceIntelImportRefsForPathsBatch(ctx context.Context, batches map[string][]codeanchor.ImportRefRow) error
		ReplaceIntelModuleDefsForPathsBatch(ctx context.Context, batches map[string][]codeanchor.ModuleDefRow) error
		SymbolRefsByPaths(ctx context.Context, paths []string) (map[string][]codeanchor.SymbolRefRow, error)
		ImportRefsByPaths(ctx context.Context, paths []string) (map[string][]codeanchor.ImportRefRow, error)
		ModuleDefsByPaths(ctx context.Context, paths []string) (map[string][]codeanchor.ModuleDefRow, error)
		ReferrerPathsBySymbolRefs(ctx context.Context, refs []codeanchor.SymbolRef) (map[string][]string, error)
		ReferrerPathsByModules(ctx context.Context, modules []string) (map[string][]string, error)
	}
}

func (r *refOnlyStore) ReplaceIntelSymbolRefsForPathsBatch(ctx context.Context, b map[string][]codeanchor.SymbolRefRow) error {
	return r.refs.ReplaceIntelSymbolRefsForPathsBatch(ctx, b)
}
func (r *refOnlyStore) ReplaceIntelImportRefsForPathsBatch(ctx context.Context, b map[string][]codeanchor.ImportRefRow) error {
	return r.refs.ReplaceIntelImportRefsForPathsBatch(ctx, b)
}
func (r *refOnlyStore) ReplaceIntelModuleDefsForPathsBatch(ctx context.Context, b map[string][]codeanchor.ModuleDefRow) error {
	return r.refs.ReplaceIntelModuleDefsForPathsBatch(ctx, b)
}
func (r *refOnlyStore) SymbolRefsByPaths(ctx context.Context, p []string) (map[string][]codeanchor.SymbolRefRow, error) {
	return r.refs.SymbolRefsByPaths(ctx, p)
}
func (r *refOnlyStore) ImportRefsByPaths(ctx context.Context, p []string) (map[string][]codeanchor.ImportRefRow, error) {
	return r.refs.ImportRefsByPaths(ctx, p)
}
func (r *refOnlyStore) ModuleDefsByPaths(ctx context.Context, p []string) (map[string][]codeanchor.ModuleDefRow, error) {
	return r.refs.ModuleDefsByPaths(ctx, p)
}
func (r *refOnlyStore) ReferrerPathsBySymbolRefs(ctx context.Context, refs []codeanchor.SymbolRef) (map[string][]string, error) {
	return r.refs.ReferrerPathsBySymbolRefs(ctx, refs)
}
func (r *refOnlyStore) ReferrerPathsByModules(ctx context.Context, m []string) (map[string][]string, error) {
	return r.refs.ReferrerPathsByModules(ctx, m)
}

func TestService_PlanCallEdgeRebuild_GoMethodScopesBareFallbacksAndPreservesValidCallers(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/app\n\ngo 1.24\n"), 0o644))

	files := map[string]string{
		"pkgA/service.go": `package pkgA
type Service struct{}
func (*Service) Run() {}
func TopLevel() {}
`,
		"pkgA/samepkg_caller.go": `package pkgA
func CallSame(s *Service) { s.Run() }
`,
		"pkgA/samepkg_test.go": `package pkgA_test
import "example.com/app/pkgA"
func TestService() { s := &pkgA.Service{}; s.Run() }
`,
		"pkgA/samepkg_qualified_other.go": `package pkgA
import "example.com/app/pkgB"
func CallOtherPkgRun() { pkgB.Run() }
`,
		"pkgA/ambiguous.go": `package pkgA
type Alt struct{}
func (*Alt) Run() {}
`,
		"pkgB/worker.go": `package pkgB
func Run() {}
type Worker struct{}
func (*Worker) Run() {}
func CallLocal(w *Worker) { w.Run() }
`,
		"pkgB/importer.go": `package pkgB
import "example.com/app/pkgA"
func UseImported() {
	pkgA.TopLevel()
	s := &pkgA.Service{}
	s.Run()
}
`,
		"pkgC/embedded_other.go": `package pkgC
import "example.com/app/pkgA"
type Wrapper struct { *pkgA.Service }
func UseEmbedded(w *Wrapper) { w.Run() }
`,
	}

	store, err := sqlite.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	svc := codeanchor.NewServiceWithOptions(
		store,
		[]codeanchor.LanguageIndexer{codeanchor.NewGoIndexer()},
		codeanchor.WithBasePath(root),
		codeanchor.WithWriteAccess(),
		codeanchor.WithoutWarmCache(),
	)

	for rel, content := range files {
		absPath := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(absPath), 0o755))
		require.NoError(t, os.WriteFile(absPath, []byte(content), 0o644))
		require.NoError(t, svc.IndexCodeFile(ctx, codeanchor.LangGo, absPath, []byte(content)))
	}

	// Add an exact external ref to pkgA.Service.Run from pkgB (must survive bare scoping),
	// plus a legacy bare caller lacking intel_module_defs metadata (must fail open).
	require.NoError(t, store.ReplaceIntelSymbolRefsForPathsBatch(ctx, map[string][]codeanchor.SymbolRefRow{
		"pkgB/exact_ext.go": {{
			SrcPath: "pkgB/exact_ext.go", OwnerFQN: "example.com/app/pkgB.ExactCall", RefKind: codeanchor.RefKindCalls,
			DstLang: codeanchor.LangGo, DstPkg: "example.com/app/pkgA.Service", DstName: "Run", DstFQN: "example.com/app/pkgA.Service.Run",
		}},
		"pkgLegacy/no_meta.go": {{
			SrcPath: "pkgLegacy/no_meta.go", OwnerFQN: "example.com/app/pkgLegacy.Use", RefKind: codeanchor.RefKindCalls,
			DstLang: codeanchor.LangGo, DstPkg: "", DstName: "Run", DstFQN: "Run",
		}},
	}))
	require.NoError(t, store.ReplaceIntelModuleDefsForPathsBatch(ctx, map[string][]codeanchor.ModuleDefRow{
		"pkgB/exact_ext.go": {{SrcPath: "pkgB/exact_ext.go", Lang: codeanchor.LangGo, Module: "example.com/app/pkgB"}},
	}))

	// 1. Adding/removing pkgA.Service.Run must plan ONLY same-package bare callers,
	// exact external refs, and missing-metadata callers — never other packages' bare callers
	// or same-package qualified calls to another package's Run().
	methodDelta := codeanchor.DefDeltas{
		AddedSymbols: []codeanchor.SymbolRef{
			{Lang: codeanchor.LangGo, Pkg: "example.com/app/pkgA.Service", Name: "Run"},
		},
	}
	plan, err := svc.PlanCallEdgeRebuildForDefDeltas(ctx, []string{"pkgA/service.go"}, methodDelta)
	require.NoError(t, err)
	require.Equal(t, []string{
		"pkgA/samepkg_caller.go",
		"pkgA/samepkg_test.go",
		"pkgA/service.go",
		"pkgB/exact_ext.go",
		"pkgLegacy/no_meta.go",
	}, plan.Paths)
	require.NotContains(t, plan.Paths, "pkgA/samepkg_qualified_other.go")
	require.NotContains(t, plan.Paths, "pkgB/worker.go")
	require.NotContains(t, plan.Paths, "pkgB/importer.go")
	require.NotContains(t, plan.Paths, "pkgC/embedded_other.go")

	// 2. Removing the same method produces the exact same impacted caller set.
	removePlan, err := svc.PlanCallEdgeRebuildForDefDeltas(ctx, []string{"pkgA/service.go"}, codeanchor.DefDeltas{
		RemovedSymbols: methodDelta.AddedSymbols,
	})
	require.NoError(t, err)
	require.Equal(t, plan.Paths, removePlan.Paths)

	// 3. Imported top-level function delta in pkgA still plans cross-package importer in pkgB.
	topLevelPlan, err := svc.PlanCallEdgeRebuildForDefDeltas(ctx, []string{"pkgA/service.go"}, codeanchor.DefDeltas{
		RemovedSymbols: []codeanchor.SymbolRef{
			{Lang: codeanchor.LangGo, Pkg: "example.com/app/pkgA", Name: "TopLevel"},
		},
	})
	require.NoError(t, err)
	require.Equal(t, []string{"pkgA/service.go", "pkgB/importer.go"}, topLevelPlan.Paths)

	// 4. Imported type delta in pkgA still plans cross-package composite-literal callers.
	typePlan, err := svc.PlanCallEdgeRebuildForDefDeltas(ctx, []string{"pkgA/service.go"}, codeanchor.DefDeltas{
		RemovedSymbols: []codeanchor.SymbolRef{
			{Lang: codeanchor.LangGo, Pkg: "example.com/app/pkgA", Name: "Service"},
		},
	})
	require.NoError(t, err)
	require.Contains(t, typePlan.Paths, "pkgB/importer.go")
	require.NotContains(t, typePlan.Paths, "pkgB/worker.go")

	// 5. Store without intelScopedBareFallbackStore falls back to ModuleDefsByPaths +
	// SymbolRefsByPaths, producing the exact same plan (including excluding qualified
	// calls to other packages and other-package bare callers).
	fallbackSvc := codeanchor.NewServiceWithOptions(
		&refOnlyStore{Store: store, refs: store},
		[]codeanchor.LanguageIndexer{codeanchor.NewGoIndexer()},
		codeanchor.WithBasePath(root),
		codeanchor.WithWriteAccess(),
		codeanchor.WithoutWarmCache(),
	)
	fallbackPlan, err := fallbackSvc.PlanCallEdgeRebuildForDefDeltas(ctx, []string{"pkgA/service.go"}, methodDelta)
	require.NoError(t, err)
	require.Equal(t, plan.Paths, fallbackPlan.Paths)
}
