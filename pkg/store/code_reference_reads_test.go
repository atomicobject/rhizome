//go:build cgo

package store

import (
	"context"
	"fmt"
	"strings"
	"testing"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/stretchr/testify/require"
)

func TestReferrerPathsByBareSymbolRefsInModules_ScopesBareRefsAndRetainsMissingMetadata(t *testing.T) {
	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "bare-referrers-modules.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	require.NoError(t, store.ReplaceIntelSymbolRefsForPathsBatch(ctx, map[string][]codeanchor.SymbolRefRow{
		"pkg/a/bare.go": {{
			SrcPath: "pkg/a/bare.go", OwnerFQN: "example.com/app/pkg/a.Use", RefKind: codeanchor.RefKindCalls,
			DstLang: codeanchor.LangGo, DstPkg: "", DstName: "Run", DstFQN: "Run",
		}},
		"pkg/a/ext_test.go": {{
			SrcPath: "pkg/a/ext_test.go", OwnerFQN: "example.com/app/pkg/a.TestUse", RefKind: codeanchor.RefKindCalls,
			DstLang: codeanchor.LangGo, DstPkg: "", DstName: "Run", DstFQN: "Run",
		}},
		"pkg/a/qualified_other.go": {{
			SrcPath: "pkg/a/qualified_other.go", OwnerFQN: "example.com/app/pkg/a.CallB", RefKind: codeanchor.RefKindCalls,
			DstLang: codeanchor.LangGo, DstPkg: "example.com/app/pkg/b", DstName: "Run", DstFQN: "example.com/app/pkg/b.Run",
		}},
		"pkg/b/bare.go": {{
			SrcPath: "pkg/b/bare.go", OwnerFQN: "example.com/app/pkg/b.Use", RefKind: codeanchor.RefKindCalls,
			DstLang: codeanchor.LangGo, DstPkg: "", DstName: "Run", DstFQN: "Run",
		}},
		"pkg/legacy/no_meta.go": {{
			SrcPath: "pkg/legacy/no_meta.go", OwnerFQN: "example.com/app/pkg/legacy.Use", RefKind: codeanchor.RefKindCalls,
			DstLang: codeanchor.LangGo, DstPkg: "", DstName: "Run", DstFQN: "Run",
		}},
		"pkg/legacy/other_lang_meta.go": {{
			SrcPath: "pkg/legacy/other_lang_meta.go", OwnerFQN: "example.com/app/pkg/legacy.OtherLang", RefKind: codeanchor.RefKindCalls,
			DstLang: codeanchor.LangGo, DstPkg: "", DstName: "Run", DstFQN: "Run",
		}},
		"pkg/legacy/empty_module.go": {{
			SrcPath: "pkg/legacy/empty_module.go", OwnerFQN: "example.com/app/pkg/legacy.EmptyMod", RefKind: codeanchor.RefKindCalls,
			DstLang: codeanchor.LangGo, DstPkg: "", DstName: "Run", DstFQN: "Run",
		}},
	}))

	require.NoError(t, store.ReplaceIntelModuleDefsForPathsBatch(ctx, map[string][]codeanchor.ModuleDefRow{
		"pkg/a/bare.go":            {{SrcPath: "pkg/a/bare.go", Lang: codeanchor.LangGo, Module: "example.com/app/pkg/a"}},
		"pkg/a/ext_test.go":        {{SrcPath: "pkg/a/ext_test.go", Lang: codeanchor.LangGo, Module: "example.com/app/pkg/a"}},
		"pkg/a/qualified_other.go": {{SrcPath: "pkg/a/qualified_other.go", Lang: codeanchor.LangGo, Module: "example.com/app/pkg/a"}},
		"pkg/b/bare.go":            {{SrcPath: "pkg/b/bare.go", Lang: codeanchor.LangGo, Module: "example.com/app/pkg/b"}},
		"pkg/legacy/other_lang_meta.go": {
			{SrcPath: "pkg/legacy/other_lang_meta.go", Lang: codeanchor.LangPy, Module: "other.py.mod"},
		},
	}))
	// Insert a blank module row directly to verify blank metadata still fails open.
	_, err = store.db.ExecContext(ctx, `INSERT INTO intel_module_defs (src_path, lang, module) VALUES ('pkg/legacy/empty_module.go', 'go', '')`)
	require.NoError(t, err)

	scoped, err := store.ReferrerPathsByBareSymbolRefsInModules(ctx, []codeanchor.ScopedBareSymbolRefQuery{{
		Key:          "go||Run",
		Lang:         codeanchor.LangGo,
		Name:         "Run",
		ScopeModules: []string{"example.com/app/pkg/a"},
	}})
	require.NoError(t, err)
	require.Equal(t, []string{
		"pkg/a/bare.go",
		"pkg/a/ext_test.go",
		"pkg/legacy/empty_module.go",
		"pkg/legacy/no_meta.go",
		"pkg/legacy/other_lang_meta.go",
	}, scoped["go||Run"])

	// Unscoped bare-only query matches every bare caller, still excluding qualified callers.
	unscoped, err := store.ReferrerPathsByBareSymbolRefsInModules(ctx, []codeanchor.ScopedBareSymbolRefQuery{{
		Key:  "go||Run",
		Lang: codeanchor.LangGo,
		Name: "Run",
	}})
	require.NoError(t, err)
	require.Equal(t, []string{
		"pkg/a/bare.go",
		"pkg/a/ext_test.go",
		"pkg/b/bare.go",
		"pkg/legacy/empty_module.go",
		"pkg/legacy/no_meta.go",
		"pkg/legacy/other_lang_meta.go",
	}, unscoped["go||Run"])

	// Module lists exceeding bareReferrerModuleBatchSize chunk cleanly and dedupe results.
	manyModules := make([]string, 0, bareReferrerModuleBatchSize+25)
	for i := range bareReferrerModuleBatchSize + 20 {
		manyModules = append(manyModules, fmt.Sprintf("example.com/app/pkg/synthetic_%04d", i))
	}
	manyModules = append(manyModules, "example.com/app/pkg/a", "example.com/app/pkg/b")
	chunked, err := store.ReferrerPathsByBareSymbolRefsInModules(ctx, []codeanchor.ScopedBareSymbolRefQuery{{
		Key:          "go||Run",
		Lang:         codeanchor.LangGo,
		Name:         "Run",
		ScopeModules: manyModules,
	}})
	require.NoError(t, err)
	require.Equal(t, []string{
		"pkg/a/bare.go",
		"pkg/a/ext_test.go",
		"pkg/b/bare.go",
		"pkg/legacy/empty_module.go",
		"pkg/legacy/no_meta.go",
		"pkg/legacy/other_lang_meta.go",
	}, chunked["go||Run"])
}

func TestReferrerPathsByBareSymbolRefsInModules_QueryPlanSeeksIndexesWithAndWithoutAnalyze(t *testing.T) {
	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "bare-referrers-plan.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	refs := make(map[string][]codeanchor.SymbolRefRow, 64)
	mods := make(map[string][]codeanchor.ModuleDefRow, 64)
	for i := range 64 {
		p := fmt.Sprintf("pkg/p%02d/file.go", i)
		mod := fmt.Sprintf("example.com/app/pkg/p%02d", i)
		refs[p] = []codeanchor.SymbolRefRow{{
			SrcPath: p, OwnerFQN: mod + ".Use", RefKind: codeanchor.RefKindCalls,
			DstLang: codeanchor.LangGo, DstPkg: "", DstName: fmt.Sprintf("Method%02d", i%16), DstFQN: fmt.Sprintf("Method%02d", i%16),
		}}
		mods[p] = []codeanchor.ModuleDefRow{{SrcPath: p, Lang: codeanchor.LangGo, Module: mod}}
	}
	require.NoError(t, store.ReplaceIntelSymbolRefsForPathsBatch(ctx, refs))
	require.NoError(t, store.ReplaceIntelModuleDefsForPathsBatch(ctx, mods))

	explain := func(label string) {
		t.Helper()
		rows, err := store.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+scopedBareSymbolRefSQL("?"), "go", "Method00", 0, "go", "example.com/app/pkg/p00", "go")
		require.NoError(t, err, label)
		defer rows.Close()
		var details []string
		for rows.Next() {
			var id, parent, notused int
			var detail string
			require.NoError(t, rows.Scan(&id, &parent, &notused, &detail), label)
			details = append(details, detail)
		}
		require.NoError(t, rows.Err(), label)
		joined := strings.Join(details, "\n")
		require.NotContains(t, joined, "SCAN dst", label+": "+joined)
		require.NotContains(t, joined, "SCAN r", label+": "+joined)
		require.NotContains(t, joined, "SCAN sf", label+": "+joined)
		require.NotContains(t, joined, "SCAN d", label+": "+joined)
	}

	explain("without ANALYZE")
	_, err = store.db.ExecContext(ctx, `ANALYZE`)
	require.NoError(t, err)
	explain("with ANALYZE")
}
