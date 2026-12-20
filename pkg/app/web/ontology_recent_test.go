package web

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

func TestOntologyRecentNotesHydratesDisplayTitlesWithoutChangingAllTypeList(t *testing.T) {
	t.Parallel()
	env := testkit.Env(t)
	env.LookupEnv = os.LookupEnv

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome", "ontology"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "nested"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "loose"), 0o755))

	schema := `type Product @node(paths: ["*.md", "nested/*.md"]) {
  sku: ID @field(source: "sku") @identifier(preferred: true)
  headline: String @field(source: "headline") @display(role: TITLE)
}
`
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "ontology", "schema.graphql"), []byte(schema), 0o644))

	baseTime := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	writeTimed := func(rel, body string, offset time.Duration) {
		t.Helper()
		full := filepath.Join(root, rel)
		require.NoError(t, os.WriteFile(full, []byte(body), 0o644))
		ts := baseTime.Add(offset)
		require.NoError(t, os.Chtimes(full, ts, ts))
	}

	// zeta's filename sorts after beta, while its display title ("Alpha Headline") sorts before
	// beta's ("Zebra Headline"), so we can verify __all__ without ?limit= keeps its existing order.
	// zeta also carries an alias equal to beta's preferred identifier.
	writeTimed("zeta.md", "---\nsku: SKU-1\nheadline: Alpha Headline\naliases:\n  - SKU-2\n---\nBody.\n", 7*time.Minute)
	writeTimed("beta.md", "---\nsku: SKU-2\nheadline: Zebra Headline\n---\nBody.\n", 6*time.Minute)
	writeTimed("missing-headline.md", "---\nsku: SKU-3\n---\nBody without heading or headline.\n", 5*time.Minute)
	writeTimed("blank-headline.md", "---\nsku: SKU-4\nheadline: \"   \"\n---\n# Heading Fallback\n\nBody.\n", 4*time.Minute)
	writeTimed("dup.md", "---\nsku: SKU-5\nheadline: Root Duplicate\n---\nBody.\n", 3*time.Minute)
	writeTimed("nested/dup.md", "---\nsku: SKU-6\nheadline: Nested Duplicate\n---\nBody.\n", 2*time.Minute)
	writeTimed("loose/untyped.md", "# Loose Heading\n\nUntyped body.\n", 1*time.Minute)

	store, err := semdb.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })

	vaultDef := obsidian.VaultDefinition{
		Name:  "recent-titles-fixture",
		Path:  root,
		Links: obsidian.LinkTypeBoth,
	}
	publish := func() {
		t.Helper()
		_, err := ontologytest.Publish(vaultconfig.WithEnv(context.Background(), env), testkit.NoteMetadataIndexer(t), vaultDef, &obsidian.Note{}, store)
		require.NoError(t, err)
	}
	publish()

	srv := newFixtureServer(t, fixtureVault{
		root:       root,
		vault:      &repoconfig.Vault{Env: env, Name: "recent-titles-fixture"},
		vaultDef:   vaultDef,
		intelStore: store,
	}, &Runtime{IntelStore: store})

	w := shapeGET(t, srv, "/api/v1/ontology/types/__all__?limit=10")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var recent OntologyTypeResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &recent))
	require.Equal(t, 7, recent.Count)
	require.Len(t, recent.Notes, 7)

	wantOrder := []struct {
		path  string
		title string
		typ   string
	}{
		{"zeta.md", "Alpha Headline", "Product"},
		{"beta.md", "Zebra Headline", "Product"},
		{"missing-headline.md", "missing-headline", "Product"},
		{"blank-headline.md", "Heading Fallback", "Product"},
		{"dup.md", "Root Duplicate", "Product"},
		{"nested/dup.md", "Nested Duplicate", "Product"},
		{"loose/untyped.md", "Loose Heading", ""},
	}
	for i, want := range wantOrder {
		require.Equal(t, want.path, recent.Notes[i].Ref.NotePath, "index %d path", i)
		require.Equal(t, want.title, recent.Notes[i].Title, "path %s title", want.path)
		require.Equal(t, want.typ, recent.Notes[i].ResolvedType, "path %s type", want.path)
	}

	// Unrelated GET /api/v1/ontology/types/__all__ (without ?limit=) keeps its existing titles and ordering.
	w = shapeGET(t, srv, "/api/v1/ontology/types/__all__")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var allResp OntologyTypeResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &allResp))
	betaIdx, zetaIdx := -1, -1
	for i, note := range allResp.Notes {
		switch note.Ref.NotePath {
		case "beta.md":
			betaIdx = i
			require.Equal(t, "beta", note.Title)
		case "zeta.md":
			zetaIdx = i
			require.Equal(t, "zeta", note.Title)
		}
	}
	require.NotEqual(t, -1, betaIdx)
	require.NotEqual(t, -1, zetaIdx)
	require.Less(t, betaIdx, zetaIdx, "types/__all__ without limit must preserve its existing ordering")

	// Republishing an edited headline refreshes the recent title; deleting on disk before
	// watcher publication stays safe until the next publication removes the row.
	writeTimed("zeta.md", "---\nsku: SKU-1\nheadline: Updated Headline\n---\nBody.\n", 8*time.Minute)
	publish()
	require.NoError(t, os.Remove(filepath.Join(root, "beta.md")))

	w = shapeGET(t, srv, "/api/v1/ontology/types/__all__?limit=10")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	recent = OntologyTypeResponse{}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &recent))
	require.Equal(t, "zeta.md", recent.Notes[0].Ref.NotePath)
	require.Equal(t, "Updated Headline", recent.Notes[0].Title)
	require.Equal(t, "beta.md", recent.Notes[1].Ref.NotePath)
	require.Equal(t, "Zebra Headline", recent.Notes[1].Title)

	publish()
	w = shapeGET(t, srv, "/api/v1/ontology/types/__all__?limit=10")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	recent = OntologyTypeResponse{}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &recent))
	require.Equal(t, 6, recent.Count)
	for _, note := range recent.Notes {
		require.NotEqual(t, "beta.md", note.Ref.NotePath)
	}
}

func TestOntologyRecentNotesSchemaLessVault(t *testing.T) {
	t.Parallel()
	env := testkit.Env(t)
	env.LookupEnv = os.LookupEnv

	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome"), 0o755))

	baseTime := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	writeTimed := func(rel, body string, offset time.Duration) {
		t.Helper()
		full := filepath.Join(root, rel)
		require.NoError(t, os.WriteFile(full, []byte(body), 0o644))
		ts := baseTime.Add(offset)
		require.NoError(t, os.Chtimes(full, ts, ts))
	}

	writeTimed("headed.md", "# Heading Note\n\nBody.\n", 3*time.Minute)
	writeTimed("frontmatter.md", "---\ntitle: Frontmatter Note\n---\nBody.\n", 2*time.Minute)
	writeTimed("bare.md", "Just plain text.\n", 1*time.Minute)

	store, err := semdb.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })

	vaultDef := obsidian.VaultDefinition{
		Name:  "schemaless-recent-fixture",
		Path:  root,
		Links: obsidian.LinkTypeBoth,
	}
	_, err = ontologytest.Publish(vaultconfig.WithEnv(context.Background(), env), testkit.NoteMetadataIndexer(t), vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)

	srv := newFixtureServer(t, fixtureVault{
		root:       root,
		vault:      &repoconfig.Vault{Env: env, Name: "schemaless-recent-fixture"},
		vaultDef:   vaultDef,
		intelStore: store,
	}, &Runtime{IntelStore: store})

	w := shapeGET(t, srv, "/api/v1/ontology/types/__all__?limit=10")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	var recent OntologyTypeResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &recent))
	require.Equal(t, 3, recent.Count)
	require.Len(t, recent.Notes, 3)

	require.Equal(t, "headed.md", recent.Notes[0].Ref.NotePath)
	require.Equal(t, "Heading Note", recent.Notes[0].Title)
	require.Empty(t, recent.Notes[0].ResolvedType)

	require.Equal(t, "frontmatter.md", recent.Notes[1].Ref.NotePath)
	require.Equal(t, "Frontmatter Note", recent.Notes[1].Title)
	require.Empty(t, recent.Notes[1].ResolvedType)

	require.Equal(t, "bare.md", recent.Notes[2].Ref.NotePath)
	require.Equal(t, "bare", recent.Notes[2].Title)
	require.Empty(t, recent.Notes[2].ResolvedType)
}
