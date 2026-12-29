package web

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/app/agentapi"
	"github.com/atomicobject/rhizome/pkg/app/indexing"
	searchapplication "github.com/atomicobject/rhizome/pkg/app/unifiedsearch/application"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/indexstore"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

func TestSearchHTTPHTMLDisplaySnippets(t *testing.T) {
	t.Parallel()

	env := testkit.Env(t)
	env.LookupEnv = os.LookupEnv
	ctx := vaultconfig.WithEnv(context.Background(), env)

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome", "ontology"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "reports"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "web"), 0o755))

	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "ontology", "schema.graphql"), []byte(`
type Report @node(paths: ["reports/*.html", "reports/*.htm"]) {
  title: String
  status: String
}
`), 0o600))

	const typedReportHTML = `<!doctype html>
<html>
<head>
  <meta charset="utf-8">
  <script id="rhizome-metadata" type="application/json">
    {"type":"Report","title":"Quarterly report","status":"ready","tags":["finance","demo"]}
  </script>
  <title>Browser fallback title</title>
</head>
<body>
  <h1 id="summary">Quarterly results</h1>
  <p>Revenue grew while support volume declined.</p>
  <p><a href="prototype.html?mode=wide#chart">Open the interactive prototype</a></p>
</body>
</html>
`
	const prototypeHTML = `<!doctype html>
<html>
<head>
  <meta charset="utf-8">
  <script id="rhizome-metadata" type="application/json">{"type":"Report","title":"Interactive sales prototype","status":"draft"}</script>
  <link rel="stylesheet" href="assets/prototype.css">
  <script type="module" src="assets/prototype.mjs"></script>
</head>
<body>
  <main>
    <h1 id="chart">Interactive sales prototype</h1>
    <p id="total">Loading adjacent JSON…</p>
    <button id="export" type="button">Prepare CSV export</button>
  </main>
</body>
</html>
`
	const malformedMetadataHTML = `<!doctype html><html><head><title>Readable damaged metadata</title>
<script id="rhizome-metadata" type="application/json">{"type":"Report",}</script>
</head><body><h1 id="still-readable">The report body remains readable</h1></body></html>
`
	const untypedHTM = `<!doctype html><html><head><title>Untyped report</title></head><body>
<h1 id="overview">Untyped HTML remains useful</h1>
<p>This note has no Rhizome metadata until a user saves properties.</p>
</body></html>
`
	const noBodyHTML = `<!doctype html>
<html>
<head>
  <title>Headonlysentinel Report</title>
  <script id="rhizome-metadata" type="application/json">{"type":"Report","title":"Headonlysentinel Report","summary":"Hidden metadata summary"}</script>
  <style>.hidden-css { color: red; }</style>
</head>
<body>
  <!-- Commentonly sentinel -->
  <script>const leakedScript = "must-not-appear";</script>
  <style>body { display: none; }</style>
  <template><p>Template text must not appear</p></template>
  <noscript><p>Noscript text must not appear</p></noscript>
  <div hidden>Hidden attribute text must not appear</div>
  <div aria-hidden="true">Aria hidden text must not appear</div>
</body>
</html>
`
	const titleOnlyHTML = `<!doctype html>
<html>
<head><title>Titleonlysentinel</title></head>
<body><h1>Titleonlysentinel</h1></body>
</html>
`
	const longBodyHTML = `<!doctype html>
<html>
<head><title>Longbodyreport</title></head>
<body>
  <p>Longbodyreport opens with a detailed quarterly narrative covering regional revenue trends, enterprise renewals, customer support deflection, and partner channel expansion across North America and Europe… followed by additional commentary 😀 that definitely exceeds the two hundred forty byte desktop snippet ceiling.</p>
</body>
</html>
`
	const commentLeadingHTML = `<!--
Docs:
- [[notes/task-flow]]
-->
<main>Polyglotfixture visible body</main>
`

	files := map[string]string{
		"reports/typed-report.html":       typedReportHTML,
		"reports/prototype.html":          prototypeHTML,
		"reports/malformed-metadata.html": malformedMetadataHTML,
		"reports/untyped-report.htm":      untypedHTM,
		"reports/no-body.html":            noBodyHTML,
		"reports/title-only.html":         titleOnlyHTML,
		"reports/long-body.html":          longBodyHTML,
		"web/index.html":                  commentLeadingHTML,
	}
	for rel, content := range files {
		require.NoError(t, os.WriteFile(filepath.Join(root, filepath.FromSlash(rel)), []byte(content), 0o600))
	}

	require.NoError(t, repoconfig.SaveLocalConfig(root, repoconfig.LocalConfig{
		Notes: repoconfig.LocalVaultConfig{Includes: []string{"**/*.md", "**/*.html", "**/*.htm"}},
		NoteEmbeddings: &embeddings.Config{
			Enabled:    true,
			Provider:   "test",
			Model:      "test-model",
			Dimensions: 64,
		},
		CodeEmbeddings: &embeddings.Config{Enabled: false},
	}))

	cfgDir, cfg, err := repoconfig.FindLocalConfig(root)
	require.NoError(t, err)
	vaultDef := repoconfig.LocalConfigToDefinition(cfgDir, cfg)

	lease, acquired, err := indexlock.TryAcquireLease(root, indexlock.AcquireOptions{Role: "test/html-snippet"})
	require.NoError(t, err)
	require.True(t, acquired)
	defer func() { _ = lease.Release() }()

	require.NoError(t, indexing.RunUnifiedCore(ctx, lease, indexing.UnifiedOptions{
		VaultPath:    root,
		VaultDef:     vaultDef,
		NoteMetadata: testkit.NoteMetadataIndexer(t),
	}))
	require.NoError(t, lease.Release())

	store, cleanup, err := indexstore.Open(root, indexstore.Options{Access: indexstore.ReadWrite, RequireEnabled: true})
	require.NoError(t, err)
	t.Cleanup(func() {
		if cleanup != nil {
			cleanup()
		}
	})

	provider := embeddings.NewDeterministicProvider(embeddings.ProviderConfig{Provider: "test", Model: "test-model", Dimensions: 64})
	fixture := fixtureVault{
		root:       root,
		vault:      &repoconfig.Vault{Env: env, Name: root},
		vaultDef:   vaultDef,
		intelStore: store,
	}
	srv := newFixtureServer(t, fixture, nil)
	srv.runtime.NoteProvider = provider
	httpSrv := httptest.NewServer(srv.Handler())
	defer httpSrv.Close()

	findMatch := func(t *testing.T, queryURL, wantPath string) SearchMatch {
		t.Helper()
		var resp SearchResponse
		getJSON(t, httpSrv.URL+queryURL, &resp)
		for _, m := range resp.Matches {
			if m.Path == wantPath {
				return m
			}
		}
		t.Fatalf("path %q not found in %s (got %d matches)", wantPath, queryURL, len(resp.Matches))
		return SearchMatch{}
	}

	t.Run("typed HTML report returns visible body without markup or metadata", func(t *testing.T) {
		match := findMatch(t, "/api/v1/search?q=prototype&limit=20&scope=notes", "reports/typed-report.html")
		require.Equal(t, "available", match.SnippetStatus)
		require.False(t, match.SnippetTruncated)
		require.Contains(t, match.Snippet, "Quarterly results")
		require.Contains(t, match.Snippet, "Revenue grew while support volume declined.")
		require.Contains(t, match.Snippet, "Open the interactive prototype")
		for _, leaked := range []string{"<!doctype", "<html", "<head", "<script", "rhizome-metadata", "Browser fallback title", "application/json"} {
			require.NotContains(t, match.Snippet, leaked)
		}

		// Authors' HTML source on disk must remain untouched.
		raw, readErr := os.ReadFile(filepath.Join(root, "reports", "typed-report.html"))
		require.NoError(t, readErr)
		require.Equal(t, typedReportHTML, string(raw))

		// Agent full-body content remains raw HTML markup.
		agentResp, agentErr := agentapi.SemanticQueryUnifiedWithOptions(ctx, srv.semanticConfig(), agentapi.SemanticQueryOptions{
			Profile: searchapplication.ProfileAgent,
			Query:   "prototype",
			Scope:   "docs",
			Limit:   20,
		})
		require.NoError(t, agentErr)
		var foundAgent bool
		for _, m := range agentResp.Matches {
			if m.Path == "reports/typed-report.html" {
				foundAgent = true
				require.Contains(t, m.FullFileContent+m.ExcerptContent, "<!doctype html>")
				break
			}
		}
		require.True(t, foundAgent)
	})

	t.Run("HTML note skips leading heading repeating title", func(t *testing.T) {
		match := findMatch(t, "/api/v1/search?q=CSV+export&limit=20&scope=notes", "reports/prototype.html")
		require.Equal(t, "available", match.SnippetStatus)
		require.Contains(t, match.Snippet, "Loading adjacent JSON…")
		require.Contains(t, match.Snippet, "Prepare CSV export")
		require.NotContains(t, match.Snippet, "Interactive sales prototype")
		require.NotContains(t, match.Snippet, "rhizome-metadata")
		require.NotContains(t, match.Snippet, "stylesheet")
	})

	t.Run("malformed metadata HTML still shows readable visible body", func(t *testing.T) {
		match := findMatch(t, "/api/v1/search?q=remains+readable&limit=20&scope=notes", "reports/malformed-metadata.html")
		require.Equal(t, "available", match.SnippetStatus)
		require.Equal(t, "The report body remains readable", match.Snippet)
	})

	t.Run("untyped .htm note shows visible body", func(t *testing.T) {
		match := findMatch(t, "/api/v1/search?q=saves+properties&limit=20&scope=notes", "reports/untyped-report.htm")
		require.Equal(t, "available", match.SnippetStatus)
		require.Contains(t, match.Snippet, "Untyped HTML remains useful")
		require.Contains(t, match.Snippet, "This note has no Rhizome metadata until a user saves properties.")
		require.NotContains(t, match.Snippet, "<head>")
	})

	t.Run("HTML without displayable body marks snippet unavailable with zero leakage", func(t *testing.T) {
		match := findMatch(t, "/api/v1/search?q=Headonlysentinel&limit=20&scope=notes", "reports/no-body.html")
		require.Equal(t, "unavailable", match.SnippetStatus)
		require.Empty(t, match.Snippet)
		require.False(t, match.SnippetTruncated)
	})

	t.Run("HTML whose only visible text repeats title marks snippet unavailable", func(t *testing.T) {
		match := findMatch(t, "/api/v1/search?q=Titleonlysentinel&limit=20&scope=notes", "reports/title-only.html")
		require.Equal(t, "unavailable", match.SnippetStatus)
		require.Empty(t, match.Snippet)
		require.False(t, match.SnippetTruncated)
	})

	t.Run("long HTML visible body is bounded cleanly on valid UTF-8", func(t *testing.T) {
		match := findMatch(t, "/api/v1/search?q=Longbodyreport&limit=20&scope=notes", "reports/long-body.html")
		require.Equal(t, "available", match.SnippetStatus)
		require.True(t, match.SnippetTruncated)
		require.LessOrEqual(t, len(match.Snippet), 240)
		require.True(t, utf8.ValidString(match.Snippet))
		require.True(t, strings.HasSuffix(match.Snippet, "…"), "truncated sentence-free HTML excerpt should end with an ellipsis: %q", match.Snippet)
		require.NotContains(t, match.Snippet, "<p>")
	})

	t.Run("HTML starting with comment shows visible main text only", func(t *testing.T) {
		match := findMatch(t, "/api/v1/search?q=Polyglotfixture&limit=20&scope=notes", "web/index.html")
		require.Equal(t, "available", match.SnippetStatus)
		require.Equal(t, "Polyglotfixture visible body", match.Snippet)
	})

	t.Run("lexical preview=true search also projects HTML visible snippet", func(t *testing.T) {
		match := findMatch(t, "/api/v1/search?q=prototype&limit=20&scope=notes&preview=true", "reports/typed-report.html")
		require.Equal(t, "available", match.SnippetStatus)
		require.Contains(t, match.Snippet, "Open the interactive prototype")
		require.NotContains(t, match.Snippet, "<!doctype")
		require.NotContains(t, match.Snippet, "rhizome-metadata")
	})

	t.Run("canceled context stops HTML snippet projection", func(t *testing.T) {
		canceledCtx, cancel := context.WithCancel(ctx)
		cancel()
		_, ok, err := srv.projectVisibleSearchRegions(canceledCtx, "reports/typed-report.html")
		require.ErrorIs(t, err, context.Canceled)
		require.False(t, ok)
	})
}
