package web

import (
	"context"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/app/indexing"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

func indexSyntheticWebVault(t *testing.T, notes map[string]string) *httptest.Server {
	t.Helper()
	env := testkit.Env(t)
	env.LookupEnv = os.LookupEnv

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "config.yml"), []byte("version: 1\nname: test\nnotes:\n  include:\n    - \"**/*.md\"\n"), 0o644))
	for rel, content := range notes {
		full := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(content), 0o644))
	}

	cfgDir, cfg, err := repoconfig.FindLocalConfig(root)
	require.NoError(t, err)
	vaultDef := repoconfig.LocalConfigToDefinition(cfgDir, cfg)

	lease, acquired, err := indexlock.TryAcquireLease(root, indexlock.AcquireOptions{Role: "test/web-numeric-intent"})
	require.NoError(t, err)
	require.True(t, acquired)
	defer func() { _ = lease.Release() }()

	require.NoError(t, indexing.RunUnifiedCore(vaultconfig.WithEnv(context.Background(), env), lease, indexing.UnifiedOptions{
		VaultPath:    root,
		VaultDef:     vaultDef,
		NoteMetadata: testkit.NoteMetadataIndexer(t),
	}))
	require.NoError(t, lease.Release())

	intelStore, err := semdb.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = intelStore.Close() })

	srv := newFixtureServer(t, fixtureVault{
		root:       root,
		vault:      &repoconfig.Vault{Env: env, Name: "test"},
		vaultDef:   vaultDef,
		intelStore: intelStore,
	}, nil)
	httpSrv := httptest.NewServer(srv.Handler())
	t.Cleanup(httpSrv.Close)
	return httpSrv
}

func TestSearchRetainsDistinguishingSingleDigitsOverHTTP(t *testing.T) {
	notes := make(map[string]string, 310)
	for i := range 300 {
		notes[fmt.Sprintf("n%d.md", i)] = fmt.Sprintf("# Note %d\n\nPlain text %d.\n", i, i)
	}
	// Non-exact titles ensure ranking relies on concept/FTS recall, not exact-title equality.
	notes["phases/phase-1.md"] = "# Phase 1 Scoping\n\nInitial scoping.\n"
	notes["phases/phase-2.md"] = "# Phase 2 Rollout\n\nDelivery rollout.\n"
	notes["phases/phase-12.md"] = "# Phase 12 Archive\n\nArchive cleanup.\n"
	notes["phases/phase-20.md"] = "# Phase 20 Review\n\nLong-term review.\n"
	notes["sprints/sprint-1.md"] = "# Sprint 1 Kickoff\n\nKickoff tasks.\n"
	notes["sprints/sprint-7.md"] = "# Sprint 7 Hardening\n\nSearch recall hardening.\n"
	notes["sprints/sprint-17.md"] = "# Sprint 17 Follow-up\n\nRelease follow-up.\n"
	notes["docs/alpha-zebra.md"] = "# Alpha Zebra\n\nControl anchor without digits.\n"
	notes["docs/the-stopword.md"] = "# The Stopword\n\nContains the word without digits.\n"
	notes["z-letter-a.md"] = "# Note a\n\nPlain text a.\n"

	httpSrv := indexSyntheticWebVault(t, notes)
	searchHTTP := func(query string, limit int) SearchResponse {
		var resp SearchResponse
		getJSON(t, fmt.Sprintf("%s/api/v1/search?q=%s&limit=%d", httpSrv.URL, url.QueryEscape(query), limit), &resp)
		return resp
	}

	t.Run("plain text 7 ranks n7 first", func(t *testing.T) {
		resp := searchHTTP("plain text 7", 100)
		require.NotEmpty(t, resp.Matches)
		require.Equal(t, "n7.md", resp.Matches[0].Path)
	})

	t.Run("plain text 77 control ranks n77 first", func(t *testing.T) {
		resp := searchHTTP("plain text 77", 25)
		require.NotEmpty(t, resp.Matches)
		require.Equal(t, "n77.md", resp.Matches[0].Path)
	})

	t.Run("Phase 2 ranks phase-2 first without leaking unrelated digit-only notes", func(t *testing.T) {
		resp := searchHTTP("Phase 2", 25)
		require.NotEmpty(t, resp.Matches)
		require.Equal(t, "phases/phase-2.md", resp.Matches[0].Path)
		for _, match := range resp.Matches {
			require.NotEqual(t, "n2.md", match.Path)
		}
	})

	t.Run("Sprint 7 ranks sprint-7 first without leaking unrelated digit-only notes", func(t *testing.T) {
		resp := searchHTTP("Sprint 7", 25)
		require.NotEmpty(t, resp.Matches)
		require.Equal(t, "sprints/sprint-7.md", resp.Matches[0].Path)
		for _, match := range resp.Matches {
			require.NotEqual(t, "n7.md", match.Path)
		}
	})

	t.Run("bare single digit and missing-word digit queries do not explode", func(t *testing.T) {
		for _, query := range []string{"7", "1 2 3", "nonexistent 2"} {
			resp := searchHTTP(query, 25)
			require.Empty(t, resp.Matches, "query %q should not return digit-only noise", query)
			require.Zero(t, resp.Total, "query %q should have zero total", query)
		}
	})

	t.Run("stopword-only digit query does not retain digit", func(t *testing.T) {
		resp := searchHTTP("the 7", 25)
		require.NotEmpty(t, resp.Matches)
		for _, match := range resp.Matches {
			require.Equal(t, "docs/the-stopword.md", match.Path)
		}
	})

	t.Run("single-letter noise is not relaxed", func(t *testing.T) {
		plain := searchHTTP("plain text", 25)
		plainA := searchHTTP("plain text a", 25)
		require.NotEmpty(t, plain.Matches)
		require.Equal(t, webSearchIdentities(plain.Matches), webSearchIdentities(plainA.Matches))
		require.NotEqual(t, "z-letter-a.md", plainA.Matches[0].Path)
	})

	t.Run("control query without digits stays unaffected", func(t *testing.T) {
		resp := searchHTTP("alpha zebra", 25)
		require.NotEmpty(t, resp.Matches)
		for _, match := range resp.Matches {
			require.Equal(t, "docs/alpha-zebra.md", match.Path)
		}
	})
}
