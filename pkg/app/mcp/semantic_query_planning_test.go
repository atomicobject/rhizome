package mcp

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	searchapplication "github.com/atomicobject/rhizome/pkg/app/unifiedsearch/application"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/search"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildSemanticOptions_SkipsUnrenderableCodePlans(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	phpPath := filepath.Join(dir, "TaskService.php")
	phpSrc := "<?php\nnamespace Demo\\Todo;\n\nclass TaskService {\n" +
		strings.Repeat("    // padding line for non-trivial file size\n", 15) +
		"    public function save(string $title): void {}\n}\n"
	require.NoError(t, os.WriteFile(phpPath, []byte(phpSrc), 0o644))

	t.Run("docless module anchor never offers unrenderable signature plan", func(t *testing.T) {
		group := semanticQueryGroup{
			match: SemanticMatchPayload{
				Type:   "code",
				Path:   "TaskService.php",
				Title:  "save",
				Symbol: "save",
				FQN:    `Demo\Todo\TaskService::save`,
				Symbols: []SymbolHit{{
					Symbol:    "save",
					FQN:       `Demo\Todo\TaskService::save`,
					Kind:      "method",
					StartLine: 20,
					EndLine:   20,
					Signature: "public function save(string $title): void",
				}},
			},
			score: 0.9,
			hits:  []search.RankedResult{{Candidate: search.Candidate{SourceRef: search.SourceRef{AnchorID: "mod-php"}}}},
		}
		anchors := map[string]codeanchor.IntelAnchor{
			"mod-php": {AnchorID: "mod-php", Kind: "module", Path: "TaskService.php", Symbol: "TaskService.php", StartLine: 1, EndLine: 1},
		}

		opts := buildSemanticOptions(group, anchors, dir, 0, 5, 20000, semanticQueryIntent{}, docMatcher{})
		plans := make([]contentPlan, 0, len(opts))
		for _, opt := range opts {
			plans = append(plans, opt.plan)
		}
		assert.NotContains(t, plans, planSignature, "docless module anchor must not offer empty signature plan")
		assert.Contains(t, plans, planOutline, "attached module symbols should make outline renderable")
		assert.Contains(t, plans, planExcerpt)
		assert.Contains(t, plans, planFull)
	})

	t.Run("low-signal boilerplate signature without doc is not offered", func(t *testing.T) {
		for _, sig := range []string{"package demo", "<?php", "namespace Demo\\Todo;", "use std::collections::HashMap;"} {
			group := semanticQueryGroup{
				match: SemanticMatchPayload{Type: "code", Path: "TaskService.php"},
				score: 0.9,
				hits:  []search.RankedResult{{Candidate: search.Candidate{SourceRef: search.SourceRef{AnchorID: "a1"}}}},
			}
			anchors := map[string]codeanchor.IntelAnchor{
				"a1": {AnchorID: "a1", Kind: "function", Path: "TaskService.php", Signature: sig, StartLine: 1, EndLine: 1},
			}
			opts := buildSemanticOptions(group, anchors, dir, 0, 5, 20000, semanticQueryIntent{}, docMatcher{})
			for _, opt := range opts {
				assert.NotEqual(t, planSignature, opt.plan, "boilerplate signature %q must not offer planSignature", sig)
			}
		}
	})

	t.Run("missing code file does not offer file-reading plans", func(t *testing.T) {
		group := semanticQueryGroup{
			match: SemanticMatchPayload{Type: "code", Path: "deleted.go"},
			score: 0.9,
			hits:  []search.RankedResult{{Candidate: search.Candidate{SourceRef: search.SourceRef{AnchorID: "mod-del"}}}},
		}
		anchors := map[string]codeanchor.IntelAnchor{
			"mod-del": {AnchorID: "mod-del", Kind: "module", Path: "deleted.go", Symbol: "deleted.go", StartLine: 1, EndLine: 1},
		}
		opts := buildSemanticOptions(group, anchors, dir, 0, 5, 20000, semanticQueryIntent{}, docMatcher{})
		for _, opt := range opts {
			assert.NotEqual(t, planFull, opt.plan)
			assert.NotEqual(t, planExcerpt, opt.plan)
			assert.NotEqual(t, planSignature, opt.plan)
		}
	})
}

func TestMaterializeSemanticBodies_FallsBackToRenderableCodePlan(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	src := "<?php\nnamespace Demo\\Todo;\n\nclass TaskService {\n    public function save(string $title): void {\n        echo $title;\n    }\n}\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "TaskService.php"), []byte(src), 0o644))

	modAnchor := codeanchor.IntelAnchor{
		AnchorID:  "mod-php",
		Kind:      "module",
		Path:      "TaskService.php",
		Symbol:    "TaskService.php",
		StartLine: 1,
		EndLine:   1,
	}
	group := semanticQueryGroup{
		match: SemanticMatchPayload{
			Type:      "code",
			Path:      "TaskService.php",
			Title:     "save",
			Symbol:    "save",
			StartLine: 5,
			EndLine:   7,
			Symbols: []SymbolHit{{
				Symbol:    "save",
				Kind:      "method",
				StartLine: 5,
				EndLine:   7,
				Signature: "public function save(string $title): void",
			}},
		},
		score: 0.9,
		hits:  []search.RankedResult{{Candidate: search.Candidate{SourceRef: search.SourceRef{AnchorID: "mod-php"}}}},
	}
	anchors := map[string]codeanchor.IntelAnchor{"mod-php": modAnchor}
	cfg := Config{VaultPath: dir}

	t.Run("recovers from empty selected plan using ordered fallback", func(t *testing.T) {
		selected := map[int]semanticSelection{
			0: {plan: planSignature, cost: 600, fallbacks: []contentPlan{planOutline, planExcerpt, planFull}},
		}
		bodies := materializeSemanticBodies(context.Background(), cfg, nil, []semanticQueryGroup{group}, selected, anchors, 0)
		got := bodies[0]
		require.Equal(t, planOutline, got.plan)
		require.Contains(t, got.body, "public function save(string $title): void")
		require.NotEmpty(t, got.fingerprint)
	})

	t.Run("stale missing file falls back cleanly without panicking", func(t *testing.T) {
		missingGroup := semanticQueryGroup{
			match: SemanticMatchPayload{Type: "code", Path: "vanished.rs", Title: "vanished.rs"},
			hits:  []search.RankedResult{{Candidate: search.Candidate{SourceRef: search.SourceRef{AnchorID: "mod-missing"}}}},
		}
		missingAnchors := map[string]codeanchor.IntelAnchor{
			"mod-missing": {AnchorID: "mod-missing", Kind: "module", Path: "vanished.rs", Symbol: "vanished.rs", StartLine: 1, EndLine: 1},
		}
		selected := map[int]semanticSelection{
			0: {plan: planFull, cost: 600, fallbacks: []contentPlan{planExcerpt, planOutline}},
		}
		bodies := materializeSemanticBodies(context.Background(), cfg, nil, []semanticQueryGroup{missingGroup}, selected, missingAnchors, 0)
		require.Empty(t, bodies[0].body)
		require.Empty(t, bodies[0].fingerprint)
	})

	t.Run("synthetic 1-line module excerpt never returns boilerplate line 1", func(t *testing.T) {
		body, _, _ := renderSemanticBody(context.Background(), cfg, nil, group, anchors, planExcerpt, 1000)
		require.NotEqual(t, "<?php", strings.TrimSpace(body))
		require.Contains(t, body, "public function save(string $title): void")
	})

	t.Run("boilerplate-only PHP file remains rejected by low-signal safeguard", func(t *testing.T) {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "only_tag.php"), []byte("<?php\n"), 0o644))
		onlyTag := semanticQueryGroup{
			match: SemanticMatchPayload{Type: "code", Path: "only_tag.php"},
			hits:  []search.RankedResult{{Candidate: search.Candidate{SourceRef: search.SourceRef{AnchorID: "mod-only"}}}},
		}
		tagAnchors := map[string]codeanchor.IntelAnchor{
			"mod-only": {AnchorID: "mod-only", Kind: "module", Path: "only_tag.php", Symbol: "only_tag.php", StartLine: 1, EndLine: 1},
		}
		body, _, truncated := renderSemanticBody(context.Background(), cfg, nil, onlyTag, tagAnchors, planExcerpt, 1000)
		var out SemanticMatchPayload
		assignContentField(&out, planExcerpt, body, truncated)
		require.Empty(t, out.ContentKind)
		require.Empty(t, out.ExcerptContent)
	})
}

func TestPreviewFromBody_SkipsLanguageBoilerplateAndModuleLineOne(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	files := map[string]string{
		"TaskService.php": "<?php\nnamespace Demo\\Todo;\n\n/**\n * Persists task records.\n */\nclass TaskService {\n    public function save(string $title): void {}\n}\n",
		"Worker.cs":       "namespace Demo.Workers\n{\n    public class Worker\n    {\n        public void Run(string title)\n        {\n        }\n    }\n}\n",
		"store.rs":        "use std::collections::HashMap;\n\npub struct TaskStore {\n    items: HashMap<String, String>,\n}\n\npub fn save_task(id: &str) {}\n",
		"worker.cjs":      "\"use strict\";\nconst fs = require(\"node:fs\");\n\nfunction runWorker(jobId) {\n    return fs.existsSync(jobId);\n}\n",
		"bootstrap.py":    "#!/usr/bin/env python3\nimport os\n\nasync def bootstrap_queue(name: str) -> None:\n    os.getenv(name)\n",
		"errors.go":       "package billing\n\nimport (\n\t\"context\"\n\t\"fmt\"\n)\n\nvar ErrEmpty = fmt.Errorf(\"empty\")\n",
		"commented_go.go": "package billing // import \"example.com/billing\"\n\nimport (\n\t\"context\"\n\t\"fmt\"\n) // standard library\n\nfunc ReconcileAll(ctx context.Context) error {\n\treturn fmt.Errorf(\"todo\")\n}\n",
	}
	for name, content := range files {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644))
	}
	cfg := previewTestConfig(t)
	cfg.VaultPath = dir

	cases := []struct {
		name     string
		path     string
		body     string
		contains string
		excludes []string
	}{
		{
			name:     "PHP skips opening tag and namespace on empty body with synthetic module anchor",
			path:     "TaskService.php",
			body:     "",
			contains: "class TaskService",
			excludes: []string{"<?php", "namespace Demo"},
		},
		{
			name:     "PHP skips opening tag even when body is full file",
			path:     "TaskService.php",
			body:     files["TaskService.php"],
			contains: "class TaskService",
			excludes: []string{"<?php"},
		},
		{
			name:     "C# skips namespace and opening brace",
			path:     "Worker.cs",
			body:     files["Worker.cs"],
			contains: "public class Worker",
			excludes: []string{"namespace Demo.Workers", "{\n"},
		},
		{
			name:     "Rust skips use imports",
			path:     "store.rs",
			body:     "",
			contains: "pub struct TaskStore",
			excludes: []string{"use std::collections::HashMap;"},
		},
		{
			name:     "CommonJS skips use strict and require boilerplate",
			path:     "worker.cjs",
			body:     "",
			contains: "function runWorker(jobId)",
			excludes: []string{"use strict", `require("node:fs")`},
		},
		{
			name:     "Python skips shebang and import",
			path:     "bootstrap.py",
			body:     "",
			contains: "async def bootstrap_queue",
			excludes: []string{"#!/usr/bin/env python3", "import os"},
		},
		{
			name:     "Go skips multiline import block entries in fallback preview",
			path:     "errors.go",
			body:     files["errors.go"],
			contains: "var ErrEmpty",
			excludes: []string{`"context"`, `"fmt"`},
		},
		{
			name:     "Go closes multiline import block with trailing comment",
			path:     "commented_go.go",
			body:     files["commented_go.go"],
			contains: "func ReconcileAll(ctx context.Context) error",
			excludes: []string{`"context"`, `"fmt"`},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mod := codeanchor.IntelAnchor{
				AnchorID:  "mod-" + tc.path,
				Kind:      "module",
				Path:      tc.path,
				Symbol:    tc.path,
				StartLine: 1,
				EndLine:   1,
			}
			match := SemanticMatchPayload{Type: "code", Path: tc.path, Title: tc.path}
			group := semanticQueryGroup{
				match: match,
				hits:  []search.RankedResult{{Candidate: search.Candidate{SourceRef: search.SourceRef{AnchorID: mod.AnchorID}}}},
			}
			preview := previewFromBody(context.Background(), tc.body, match, cfg, map[string]string{}, map[string]string{}, map[string][]codeanchor.IntelAnchor{}, nil, group, map[string]codeanchor.IntelAnchor{mod.AnchorID: mod})
			assert.Contains(t, preview, tc.contains)
			for _, excl := range tc.excludes {
				assert.NotContains(t, preview, excl)
			}
		})
	}
}

func TestSemanticQueryDoclessModulesRenderEvidenceAcrossLanguages(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	vaultDir := t.TempDir()
	prov := embeddings.NewDeterministicProvider(embeddings.ProviderConfig{Provider: "test", Dimensions: 8})
	intelStore := newIntelStore(t)

	type moduleFixture struct {
		path      string
		lang      codeanchor.Lang
		content   string
		symbols   []codeanchor.IntelAnchor
		queryTerm string
		wantLine  string
		badSnip   string
	}

	padding := strings.Repeat("    // synthetic padding to exceed 500 bytes so full plan is larger than 260\n", 10)
	fixtures := []moduleFixture{
		{
			path: "php/TaskService.php",
			lang: codeanchor.LangPhp,
			content: "<?php\nnamespace Demo\\Todo;\n\nclass TaskService {\n" + padding +
				"    public function addTask(string $title): void {}\n\n    private function save(string $title): void {\n        echo $title;\n    }\n}\n\nclass AlphaTask {\n    public string $title;\n}\n",
			symbols: []codeanchor.IntelAnchor{
				{AnchorID: "php-alpha", Lang: codeanchor.LangPhp, Kind: "class", Path: "php/TaskService.php", Symbol: "AlphaTask", FQN: `Demo\Todo\AlphaTask`, Signature: "class AlphaTask", StartLine: 21, EndLine: 23, Fingerprint: "fp-php-alpha"},
				{AnchorID: "php-save", Lang: codeanchor.LangPhp, Kind: "method", Path: "php/TaskService.php", Symbol: "save", FQN: `Demo\Todo\TaskService::save`, Signature: "private function save(string $title): void", StartLine: 17, EndLine: 19, Fingerprint: "fp-php-save"},
			},
			queryTerm: "php/TaskService.php",
			wantLine:  "private function save(string $title): void",
			badSnip:   "<?php",
		},
		{
			path: "csharp/ModernWorker.cs",
			lang: codeanchor.LangCs,
			content: "namespace Demo.Worker\n{\n    public class ModernWorker\n    {\n" + padding +
				"        public void DispatchBatch(string job)\n        {\n        }\n    }\n}\n",
			symbols: []codeanchor.IntelAnchor{
				{AnchorID: "cs-class", Lang: codeanchor.LangCs, Kind: "class", Path: "csharp/ModernWorker.cs", Symbol: "ModernWorker", FQN: "Demo.Worker.ModernWorker", Signature: "public class ModernWorker", StartLine: 3, EndLine: 19, Fingerprint: "fp-cs-class"},
				{AnchorID: "cs-run", Lang: codeanchor.LangCs, Kind: "method", Path: "csharp/ModernWorker.cs", Symbol: "DispatchBatch", FQN: "Demo.Worker.ModernWorker.DispatchBatch", Signature: "public void DispatchBatch(string job)", StartLine: 15, EndLine: 17, Fingerprint: "fp-cs-run"},
			},
			queryTerm: "csharp/ModernWorker.cs",
			wantLine:  "public void DispatchBatch(string job)",
			badSnip:   "{",
		},
		{
			path: "rust/queue.rs",
			lang: codeanchor.Lang("rust"),
			content: "use std::collections::VecDeque;\n\npub struct WorkQueue {\n" + padding +
				"}\n\npub fn enqueue_item(q: &mut WorkQueue, item: String) {\n    let _ = (q, item);\n}\n",
			symbols: []codeanchor.IntelAnchor{
				{AnchorID: "rs-struct", Lang: codeanchor.Lang("rust"), Kind: "type", Path: "rust/queue.rs", Symbol: "WorkQueue", FQN: "queue::WorkQueue", Signature: "pub struct WorkQueue", StartLine: 3, EndLine: 14, Fingerprint: "fp-rs-struct"},
				{AnchorID: "rs-fn", Lang: codeanchor.Lang("rust"), Kind: "function", Path: "rust/queue.rs", Symbol: "enqueue_item", FQN: "queue::enqueue_item", Signature: "pub fn enqueue_item(q: &mut WorkQueue, item: String)", StartLine: 16, EndLine: 18, Fingerprint: "fp-rs-fn"},
			},
			queryTerm: "rust/queue.rs",
			wantLine:  "pub fn enqueue_item(q: &mut WorkQueue, item: String)",
			badSnip:   "use std::collections::VecDeque;",
		},
		{
			path: "scripts/bootstrap.py",
			lang: codeanchor.LangPy,
			content: "#!/usr/bin/env python3\nimport os\n\n" +
				strings.Repeat("# synthetic script comment padding for symbolless module\n", 15) +
				"def run_bootstrap_pipeline(env_name: str) -> str:\n    return os.getenv(env_name, 'default')\n",
			symbols:   nil, // docless AND symbol-less module must still pick excerpt/full over empty stub!
			queryTerm: "scripts/bootstrap.py",
			wantLine:  "def run_bootstrap_pipeline(env_name: str) -> str:",
			badSnip:   "#!/usr/bin/env python3",
		},
	}

	for _, f := range fixtures {
		abs := filepath.Join(vaultDir, f.path)
		require.NoError(t, os.MkdirAll(filepath.Dir(abs), 0o755))
		require.NoError(t, os.WriteFile(abs, []byte(f.content), 0o644))

		modID := "mod-" + f.path
		modAnchor := codeanchor.IntelAnchor{
			AnchorID:    modID,
			Lang:        f.lang,
			Kind:        "module",
			Path:        f.path,
			Symbol:      filepath.Base(f.path),
			StartLine:   1,
			EndLine:     1,
			Fingerprint: "fp-" + modID,
		}
		allAnchors := append([]codeanchor.IntelAnchor{modAnchor}, f.symbols...)
		ftsRows := []codeanchor.IntelFTSRow{{
			ItemType: "anchor",
			ItemID:   modID,
			Path:     f.path,
			Title:    filepath.Base(f.path),
			Body:     f.path + " unique_module_search_token " + f.queryTerm,
		}}
		require.NoError(t, intelStore.UpsertFileMeta(ctx, codeanchor.FileMeta{Path: f.path, Lang: f.lang, Hash: "hash-" + f.path}))
		require.NoError(t, intelStore.ReplaceIntelCodeFile(ctx, f.path, allAnchors, nil, ftsRows))
	}

	cfg := Config{
		NoteMetadata:      configuredMCPNoteMetadata(t),
		VaultPath:         vaultDir,
		VaultDef:          obsidian.VaultDefinition{Path: vaultDir},
		IntelStore:        intelStore,
		EmbedProvider:     prov,
		CodeEmbedProvider: prov,
		EmbeddingsOn:      true,
		CodeEmbeddingsOn:  true,
	}

	req := SemanticQueryOptions{
		Profile:     searchapplication.ProfileInteractive,
		Query:       "unique_module_search_token",
		Scope:       "code",
		Limit:       10,
		BudgetChars: 24000,
		LexicalOnly: true,
	}

	resp1, err := SemanticQueryUnifiedWithOptions(ctx, cfg, req)
	require.NoError(t, err)
	resp2, err := SemanticQueryUnifiedWithOptions(ctx, cfg, req)
	require.NoError(t, err)
	require.Equal(t, resp1.Text, resp2.Text, "output must be deterministic")

	byPath := make(map[string]SemanticMatchPayload, len(resp1.Matches))
	for _, m := range resp1.Matches {
		byPath[m.Path] = m
	}

	for _, f := range fixtures {
		m, ok := byPath[f.path]
		require.True(t, ok, "expected match for %s", f.path)
		assert.NotEmpty(t, m.ContentKind, "module %s must have a rendered contentKind under adequate budget", f.path)
		assert.NotEqual(t, string(planStub), m.ContentKind, "module %s must not degrade to stub under adequate budget", f.path)
		body := compactSourceBody(m)
		require.NotNil(t, body, "module %s must carry compact source body", f.path)
		assert.NotEmpty(t, body.Content, "module %s body content must be non-empty", f.path)
		assert.Contains(t, resp1.Text, f.wantLine, "packed text must include useful evidence for %s", f.path)
		assert.NotEqual(t, f.badSnip, strings.TrimSpace(m.Preview), "module %s preview must not be boilerplate %q", f.path, f.badSnip)
		assert.NotEmpty(t, strings.TrimSpace(m.Preview), "module %s preview must be non-empty", f.path)
	}

	// Verify compact mode also exposes the rendered bodies.
	compactReq := req
	compactReq.Compact = true
	compactResp, err := SemanticQueryUnifiedWithOptions(ctx, cfg, compactReq)
	require.NoError(t, err)
	require.NotNil(t, compactResp.Compact)
	for _, src := range compactResp.Compact.Sources {
		require.NotNil(t, src.Body, "compact source %s must have a body", src.Path)
		assert.NotEmpty(t, src.Body.Kind)
		assert.NotEmpty(t, src.Body.Content)
	}

	// Tight budget must still be respected without failing or overflowing.
	tightReq := req
	tightReq.BudgetChars = 700
	tightResp, err := SemanticQueryUnifiedWithOptions(ctx, cfg, tightReq)
	require.NoError(t, err)
	encoded, err := marshalSemanticQueryResponse(tightResp, tightReq.BudgetChars)
	require.NoError(t, err)
	require.LessOrEqual(t, len(encoded), tightReq.BudgetChars)
}

func TestAttachModuleOutlines_PrioritizesMatchedSymbolOverAlphabeticalFirst(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newIntelStore(t)

	module := codeanchor.IntelAnchor{
		AnchorID: "mod-php", Lang: codeanchor.LangPhp, Kind: "module",
		Path: "php/TaskService.php", Symbol: "TaskService.php", StartLine: 1, EndLine: 1, Fingerprint: "fp-mod",
	}
	alpha := codeanchor.IntelAnchor{
		AnchorID: "sym-alpha", Lang: codeanchor.LangPhp, Kind: "class",
		Path: "php/TaskService.php", Symbol: "AlphaTask", FQN: `Demo\Todo\AlphaTask`,
		Signature: "class AlphaTask", StartLine: 21, EndLine: 27, Fingerprint: "fp-alpha",
	}
	save := codeanchor.IntelAnchor{
		AnchorID: "sym-save", Lang: codeanchor.LangPhp, Kind: "method",
		Path: "php/TaskService.php", Symbol: "save", FQN: `Demo\Todo\TaskService::save`,
		Signature: "private function save(Task $t): void", StartLine: 16, EndLine: 18, Fingerprint: "fp-save",
	}
	require.NoError(t, store.ReplaceIntelCodeFile(ctx, module.Path, []codeanchor.IntelAnchor{module, alpha, save}, nil, nil))

	page := []semanticQueryGroup{{
		match: SemanticMatchPayload{
			Type: "code", Path: module.Path, Title: "save", Symbol: "save", FQN: `Demo\Todo\TaskService::save`,
		},
		hits: []search.RankedResult{{Candidate: search.Candidate{SourceRef: search.SourceRef{AnchorID: module.AnchorID}}}},
	}}
	attachModuleOutlines(ctx, store, page, map[string]codeanchor.IntelAnchor{module.AnchorID: module})

	require.GreaterOrEqual(t, len(page[0].match.Symbols), 2)
	require.Equal(t, "save", page[0].match.Symbols[0].Symbol)
	require.Equal(t, 16, page[0].match.StartLine)
	require.Equal(t, 18, page[0].match.EndLine)
}

func TestCodeBoilerplateRulesDoNotDropNoteBodiesOrDocSignatures(t *testing.T) {
	t.Parallel()
	cfg := previewTestConfig(t)

	for _, prose := range []string{
		"Use the staging cluster for every release rehearsal, because production credentials stay isolated.",
		"Require sign-off from release engineering before promoting the build.",
		"Mod operator behavior is documented in the arithmetic notes.",
	} {
		match := SemanticMatchPayload{Type: "note", Path: "notes/release.md", Title: "Release"}
		assignContentField(&match, planExcerpt, prose, false)
		require.Equal(t, string(planExcerpt), match.ContentKind, "note prose %q must keep excerpt contentKind", prose)
		require.Equal(t, prose, match.ExcerptContent)
		body := compactSourceBody(match)
		require.NotNil(t, body)
		require.Equal(t, prose, body.Content)

		preview := previewFromBody(context.Background(), prose, match, cfg, map[string]string{}, map[string]string{}, map[string][]codeanchor.IntelAnchor{}, nil, semanticQueryGroup{match: match}, nil)
		require.Equal(t, prose, preview)
	}

	// Heading-only or punctuation-only note bodies remain rejected as low signal.
	for _, lowNote := range []string{"# Release", "---"} {
		match := SemanticMatchPayload{Type: "note", Path: "notes/release.md", Title: "Release"}
		assignContentField(&match, planExcerpt, lowNote, false)
		require.Empty(t, match.ContentKind, "low-signal note body %q should still be rejected", lowNote)
		require.Empty(t, match.ExcerptContent)
	}

	// One-line doc comments starting with prose verbs ("Use ...", "Package ...",
	// "Import ...") must still qualify as renderable code signature plans.
	for _, doc := range []string{
		"Use this package to reconcile invoices across billing cycles.",
		"Package billing reconciles invoices across cycles.",
		"Import the latest ledger before reconciling.",
	} {
		docAnchor := codeanchor.IntelAnchor{
			AnchorID:   "mod-billing",
			Kind:       "module",
			Path:       "billing/reconcile.go",
			Symbol:     "reconcile.go",
			DocComment: doc,
			StartLine:  1,
			EndLine:    1,
		}
		group := semanticQueryGroup{
			match: SemanticMatchPayload{Type: "code", Path: "billing/reconcile.go", Title: "reconcile.go"},
			hits:  []search.RankedResult{{Candidate: search.Candidate{SourceRef: search.SourceRef{AnchorID: docAnchor.AnchorID}}}},
		}
		anchors := map[string]codeanchor.IntelAnchor{docAnchor.AnchorID: docAnchor}
		require.Positive(t, estimateSignatureCost(group, anchors), "doc %q should produce positive signature cost", doc)
		sigBody, _, truncated := renderSemanticBody(context.Background(), Config{}, nil, group, anchors, planSignature, 1000)
		require.Equal(t, doc, sigBody)
		var out SemanticMatchPayload
		out.Type = "code"
		assignContentField(&out, planSignature, sigBody, truncated)
		require.Equal(t, string(planSignature), out.ContentKind, "doc %q should retain signature contentKind", doc)
		require.Equal(t, doc, out.SignatureContent)
	}
}

func TestReadCodeExcerpt_PlainModuleHitWithoutMatchedSymbolUsesFileExcerpt(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	src := strings.Join([]string{
		"package billing",
		"",
		"func ReconcileLedger(accountID string, period string) error {",
		"    return nil",
		"}",
		"",
		"func abs(n int) int { return max(n, -n) }",
	}, "\n") + "\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "reconcile.go"), []byte(src), 0o644))

	modAnchor := codeanchor.IntelAnchor{
		AnchorID: "mod-reconcile", Kind: "module", Path: "reconcile.go", Symbol: "reconcile.go", StartLine: 1, EndLine: 1,
	}
	// Plain module hit: basename only, empty FQN, StartLine/EndLine populated by
	// attachModuleOutlines from alphabetically-first symbol (abs on line 7).
	group := semanticQueryGroup{
		match: SemanticMatchPayload{
			Type:      "code",
			Path:      "reconcile.go",
			Title:     "reconcile.go exports",
			Symbol:    "reconcile.go",
			StartLine: 7,
			EndLine:   7,
		},
		hits: []search.RankedResult{{Candidate: search.Candidate{SourceRef: search.SourceRef{AnchorID: modAnchor.AnchorID}}}},
	}
	body, _, _ := renderSemanticBody(context.Background(), Config{VaultPath: dir}, nil, group, map[string]codeanchor.IntelAnchor{modAnchor.AnchorID: modAnchor}, planExcerpt, 1000)
	require.Contains(t, body, "func ReconcileLedger", "plain module excerpt should represent the file, not only the first alphabetical helper")
}

func TestCodeExcerptFallback_SkipsMultipleLeadingBoilerplateHeadersAndLongComments(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	src := "<?php\nnamespace Demo\\Batch;\nuse Demo\\Support\\Clock;\n\n" +
		strings.Repeat("// license and banner header commentary exceeding excerpt budget\n", 14) +
		"function execute_batch(array $items): int {\n    return count($items);\n}\n"
	require.NoError(t, os.WriteFile(filepath.Join(dir, "batch.php"), []byte(src), 0o644))

	modAnchor := codeanchor.IntelAnchor{
		AnchorID: "mod-batch", Kind: "module", Path: "batch.php", Symbol: "batch.php", StartLine: 1, EndLine: 1,
	}
	group := semanticQueryGroup{
		match: SemanticMatchPayload{Type: "code", Path: "batch.php", Title: "batch.php", Symbol: "batch.php"},
		hits:  []search.RankedResult{{Candidate: search.Candidate{SourceRef: search.SourceRef{AnchorID: modAnchor.AnchorID}}}},
	}
	body, _, truncated := renderSemanticBody(context.Background(), Config{VaultPath: dir}, nil, group, map[string]codeanchor.IntelAnchor{modAnchor.AnchorID: modAnchor}, planExcerpt, 600)
	require.True(t, truncated)
	require.Contains(t, body, "function execute_batch(array $items): int")
	require.False(t, isLowSignalSpan(body))

	// Inline trailing comments on boilerplate headers remain recognized, while
	// quoted Terraform module blocks still count as substantive code.
	for _, line := range []string{
		`package foo // import "example.com/foo"`,
		`namespace Demo.App // root`,
		`using System; // core`,
		`use std::io; // prelude`,
		`module helpers {`,
	} {
		assert.True(t, isBoilerplateLine(line), "expected boilerplate for %q", line)
	}
	assert.False(t, isBoilerplateLine(`module "vpc" {`), "Terraform module block must remain substantive")

	// Executable code sharing a line with a block comment must remain substantive.
	assert.False(t, isLowSignalSpan(`/* generated */ console.log("ready");`))
	assert.False(t, isLowSignalSpan("/* header\n*/ export const ready = true;"))
	assert.True(t, isLowSignalSpan("/* header */ package main"))
	assert.True(t, isLowSignalSpan("/* comment only */"))
}
