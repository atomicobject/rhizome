package web

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/app/indexing"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/indexstore"
	"github.com/atomicobject/rhizome/pkg/ontology"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

func prepareSyntheticMarkdownSearchVault(t *testing.T, schema string, configYML string, files map[string]string) (fixtureVault, embeddings.Provider) {
	t.Helper()
	root := t.TempDir()
	env := testkit.Env(t)
	env.LookupEnv = os.LookupEnv

	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome", "ontology"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "ontology", "schema.graphql"), []byte(schema), 0o644))
	if strings.TrimSpace(configYML) == "" {
		configYML = `notes:
  includes: ["**/*.md"]
noteEmbeddings:
  enabled: true
  provider: test
  model: test
  dimensions: 32
codeEmbeddings:
  enabled: false
`
	}
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "config.yml"), []byte(configYML), 0o644))

	for rel, content := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(content), 0o644))
	}

	cfgDir, cfg, err := repoconfig.FindLocalConfig(root)
	require.NoError(t, err)
	vaultDef := repoconfig.LocalConfigToDefinition(cfgDir, cfg)

	lease, acquired, err := indexlock.TryAcquireLease(root, indexlock.AcquireOptions{Role: "test/markdown-heading-dedupe"})
	require.NoError(t, err)
	require.True(t, acquired)
	defer func() { _ = lease.Release() }()

	err = indexing.RunUnifiedCore(vaultconfig.WithEnv(context.Background(), env), lease, indexing.UnifiedOptions{
		VaultPath:    root,
		VaultDef:     vaultDef,
		NoteMetadata: testkit.NoteMetadataIndexer(t),
	})
	require.NoError(t, err)
	require.NoError(t, lease.Release())

	store, cleanup, err := indexstore.Open(root, indexstore.Options{Access: indexstore.ReadWrite, RequireEnabled: true})
	require.NoError(t, err)
	t.Cleanup(func() {
		if cleanup != nil {
			cleanup()
		}
	})

	provider := embeddings.NewDeterministicProvider(embeddings.ProviderConfig{
		Provider:   "test",
		Model:      "test",
		Dimensions: 32,
	})
	return fixtureVault{
		root:       root,
		vault:      &repoconfig.Vault{Env: env, Name: root},
		vaultDef:   vaultDef,
		intelStore: store,
	}, provider
}

func assertNoDuplicateMarkdownHeadings(t *testing.T, matches []SearchMatch) {
	t.Helper()
	seen := map[string]SearchMatch{}
	for _, m := range matches {
		if m.SourceLocator == "" || m.NodeKind == "" {
			continue
		}
		key := m.Path + "|" + m.SourceLocator + "|" + m.NodeKind
		if prev, exists := seen[key]; exists {
			require.Failf(t, "duplicate Markdown heading in search response",
				"key=%s firstNodeID=%q secondNodeID=%q", key, prev.NodeID, m.NodeID)
		}
		seen[key] = m
	}
}

func TestSearchHTTPMarkdownHeadingDedupesBeforeLimitsAndPreservesTypedMetadata(t *testing.T) {
	t.Parallel()

	schema := `type Guide @node(paths: ["notes/guides/*.md"]) {
  title: String!
  sections: [GuideSection!] @contains(level: H2)
}

type GuideSection implements Section {
}
`
	fixture, provider := prepareSyntheticMarkdownSearchVault(t, schema, "", map[string]string{
		"notes/Lantern.md":      "---\ntitle: Lantern\n---\n# Lantern\n\nIntro.\n\n## Wick\n\nThe wick burns lantern oil.\n",
		"notes/Candle.md":       "---\ntitle: Candle\n---\n# Candle\n\nIntro.\n\n## Wick\n\nA braided wick burns beeswax.\n",
		"notes/release-plan.md": "---\nsummary: \"Release milestones\"\n---\n\n# Release Plan\n\n- Alpha: local CLI demo\n- Beta: sync toggles\n",
		"notes/guides/Lamp.md":  "---\ntitle: Lamp\n---\n# Lamp\n\nOverview.\n\n## Burner\n\nBrass burner controls flame height.\n",
		"notes/guides/Stove.md": "---\ntitle: Stove\n---\n# Stove\n\nOverview.\n\n## Burner\n\nCast iron burner boils water.\n",
	})

	srv := newFixtureServer(t, fixture, nil)
	srv.runtime.NoteProvider = provider
	httpSrv := httptest.NewServer(srv.Handler())
	defer httpSrv.Close()

	t.Run("Lantern wick top 2 fits another real destination instead of repeating Wick", func(t *testing.T) {
		var resp SearchResponse
		getJSON(t, httpSrv.URL+"/api/v1/search?q=wick&limit=2", &resp)
		require.Len(t, resp.Matches, 2)
		assertNoDuplicateMarkdownHeadings(t, resp.Matches)

		pathsSeen := map[string]SearchMatch{}
		for _, m := range resp.Matches {
			pathsSeen[m.Path] = m
		}
		require.Contains(t, pathsSeen, "notes/Lantern.md", "Lantern Wick must appear in top 2")
		require.Contains(t, pathsSeen, "notes/Candle.md", "second real destination must fit in top 2")
		lantern := pathsSeen["notes/Lantern.md"]
		require.Equal(t, string(ontology.NodeKindSection), lantern.NodeKind)
		require.True(t, strings.HasPrefix(lantern.SourceLocator, "notes/Lantern.md#wick-"))
		require.NotEqual(t, lantern.SourceLocator, lantern.NodeID, "merged heading must retain catalog NodeID, not raw path locator")
		require.NotEmpty(t, lantern.ParentNodeID, "merged heading must retain catalog ParentNodeID")
	})

	t.Run("root heading release-plan appears once per section locator with catalog metadata", func(t *testing.T) {
		var resp SearchResponse
		getJSON(t, httpSrv.URL+"/api/v1/search?q=release&limit=20", &resp)
		require.NotEmpty(t, resp.Matches)
		assertNoDuplicateMarkdownHeadings(t, resp.Matches)

		sectionHits := 0
		for _, m := range resp.Matches {
			if m.Path == "notes/release-plan.md" && m.NodeKind == string(ontology.NodeKindSection) {
				sectionHits++
				require.True(t, strings.HasPrefix(m.SourceLocator, "notes/release-plan.md#release-plan-"))
				require.NotEqual(t, m.SourceLocator, m.NodeID)
				require.NotEmpty(t, m.ParentNodeID)
			}
		}
		require.Equal(t, 1, sectionHits, "matching root heading section must appear exactly once")
	})

	t.Run("typed section preserves GuideSection metadata and fits second destination in top 2", func(t *testing.T) {
		var resp SearchResponse
		getJSON(t, httpSrv.URL+"/api/v1/search?q=burner&limit=2", &resp)
		require.Len(t, resp.Matches, 2)
		assertNoDuplicateMarkdownHeadings(t, resp.Matches)

		pathsSeen := map[string]SearchMatch{}
		for _, m := range resp.Matches {
			pathsSeen[m.Path] = m
		}
		require.Contains(t, pathsSeen, "notes/guides/Lamp.md")
		require.Contains(t, pathsSeen, "notes/guides/Stove.md")
		for _, path := range []string{"notes/guides/Lamp.md", "notes/guides/Stove.md"} {
			m := pathsSeen[path]
			require.Equal(t, string(ontology.NodeKindSection), m.NodeKind)
			require.Equal(t, "Guide", m.NoteType)
			require.NotNil(t, m.NodeRef)
			require.Equal(t, "GuideSection", m.NodeRef.TypeName)
			require.NotEqual(t, m.SourceLocator, m.NodeID)
			require.NotEmpty(t, m.ParentNodeID)
		}
	})
}

func TestSearchHTTPMarkdownPreservesSameLabelAtDifferentByteOffsetsAndTypedRecords(t *testing.T) {
	t.Parallel()

	schema := `type CatalogItem @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["data/*.yaml"], select: "items", key: {field: "id"}, title: ["name"], space: "test", logicalKind: "item") {
  id: String! @field(path: "id")
  name: String! @field(path: "name")
  detail: String @field(path: "detail")
}
`
	configYML := `notes:
  includes: ["**/*.md", "data/*.yaml"]
noteEmbeddings:
  enabled: true
  provider: test
  model: test
  dimensions: 32
codeEmbeddings:
  enabled: false
`
	fixture, provider := prepareSyntheticMarkdownSearchVault(t, schema, configYML, map[string]string{
		"notes/Lanterns.md": "---\ntitle: Lanterns\n---\n# Lanterns\n\nIntro.\n\n## Wick\n\nFirst cotton wick.\n\n## Wick\n\nSecond fiberglass wick.\n",
		"data/catalog.yaml": "title: Lantern Catalog\nitems:\n  - id: wick-alpha\n    name: Alpha Wick\n    detail: Braided cotton wick\n  - id: wick-beta\n    name: Beta Wick\n    detail: Fiberglass lantern wick\n",
	})

	srv := newFixtureServer(t, fixture, nil)
	srv.runtime.NoteProvider = provider
	httpSrv := httptest.NewServer(srv.Handler())
	defer httpSrv.Close()

	var resp SearchResponse
	getJSON(t, httpSrv.URL+"/api/v1/search?q=wick&limit=20", &resp)
	assertNoDuplicateMarkdownHeadings(t, resp.Matches)

	wickLocators := map[string]struct{}{}
	recordNodeIDs := map[string]struct{}{}
	for _, m := range resp.Matches {
		if m.Path == "notes/Lanterns.md" && m.NodeKind == string(ontology.NodeKindSection) && strings.HasPrefix(m.SourceLocator, "notes/Lanterns.md#wick-") {
			wickLocators[m.SourceLocator] = struct{}{}
		}
		if m.Path == "data/catalog.yaml" && m.NodeKind == string(ontology.NodeKindEmbedded) && m.NodeRef != nil && m.NodeRef.TypeName == "CatalogItem" {
			recordNodeIDs[m.NodeID] = struct{}{}
		}
	}
	require.Len(t, wickLocators, 2, "two ## Wick headings at different byte offsets must both remain distinct")
	require.Len(t, recordNodeIDs, 2, "typed records in one host file must remain distinct")
}

func TestSearchHTTPFixtureAnchorAndReleaseQueriesHaveNoDuplicateMarkdownHeadings(t *testing.T) {
	t.Parallel()

	fixture := prepareWebFixtureVault(t)
	provider := embeddings.NewDeterministicProvider(embeddings.ProviderConfig{
		Provider:   "test",
		Model:      "nomic-embed-text:latest",
		Dimensions: 256,
	})

	srv := newFixtureServer(t, fixture, nil)
	srv.runtime.NoteProvider = provider
	srv.runtime.CodeProvider = provider
	httpSrv := httptest.NewServer(srv.Handler())
	defer httpSrv.Close()

	for _, query := range []string{"anchor", "release"} {
		var resp SearchResponse
		getJSON(t, httpSrv.URL+"/api/v1/search?q="+query+"&limit=20", &resp)
		require.NotEmpty(t, resp.Matches)
		assertNoDuplicateMarkdownHeadings(t, resp.Matches)
	}
}

func TestSearchHTTPMergedDeepMarkdownHeadingKeepsSectionPreview(t *testing.T) {
	t.Parallel()

	filler := strings.Repeat("Unrelated opening filler about harbours and tides.\n\n", 120)
	longNote := "---\ntitle: Long Manual\n---\n# Long Manual\n\n" + filler + "## Zephyr Calibration\n\nZEPHYRBODY set the zephyr calibration valve to seven turns before ignition.\n"
	fixture, provider := prepareSyntheticMarkdownSearchVault(t, `type NotePlaceholder @node(paths: ["notes/none/*.md"]) { title: String! }`, "", map[string]string{
		"notes/Long.md": longNote,
	})

	srv := newFixtureServer(t, fixture, nil)
	srv.runtime.NoteProvider = provider
	httpSrv := httptest.NewServer(srv.Handler())
	defer httpSrv.Close()

	var resp SearchResponse
	getJSON(t, httpSrv.URL+"/api/v1/search?q=zephyr+calibration&limit=5", &resp)
	require.NotEmpty(t, resp.Matches)
	assertNoDuplicateMarkdownHeadings(t, resp.Matches)

	var found *SearchMatch
	for i := range resp.Matches {
		m := &resp.Matches[i]
		if m.Path == "notes/Long.md" && strings.HasPrefix(m.SourceLocator, "notes/Long.md#zephyr-calibration-") {
			found = m
			break
		}
	}
	require.NotNil(t, found, "deep section heading must be returned")
	require.NotEqual(t, found.SourceLocator, found.NodeID, "merged heading must keep catalog NodeID")
	require.Contains(t, found.Snippet, "ZEPHYRBODY", "merged heading preview must come from the matched section, not the opening of the note")
	require.NotContains(t, found.Snippet, "harbours and tides")
}
