package web

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	"github.com/atomicobject/rhizome/pkg/paths"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

const webScaleBenchSchema = `
type SourcesSection implements Section {
  sources: [SourceDoc!] @neighbors(direction: OUTBOUND, type: "SourceDoc", scope: SUBTREE)
  confidence: String @field
}

type SourceDoc @node(paths: ["sources/*.md"]) {
  summary: String!
}

type ClaimNote @node(paths: ["claims/*.md"]) {
  summary: String!
  status: String
  sourcesSection: SourcesSection @contains(level: H2, heading: "Sources")
}

type ModelEntity @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["model/*.yaml"], select: "entities", key: { field: "id" }, title: ["name"], space: "bench", logicalKind: "entity") {
  id: ID! @field(path: "id")
  name: String! @field(path: "name")
  tier: String @field(path: "tier")
}
`

type webScaleBenchFixture struct {
	server *Server
	store  *semdb.Store
}

func buildWebScaleBenchFixture(tb testing.TB, claimCount int) webScaleBenchFixture {
	tb.Helper()
	const (
		sourceCount = 40
		entityCount = 80
	)
	root := tb.TempDir()
	rhizomeDir := filepath.Join(root, ".rhizome")
	require.NoError(tb, os.MkdirAll(filepath.Join(rhizomeDir, "ontology"), 0o755))
	require.NoError(tb, os.WriteFile(filepath.Join(rhizomeDir, "config.yml"), []byte("notes:\n  includes: [\"**/*.md\", \"model/*.yaml\"]\n"), 0o644))
	require.NoError(tb, os.WriteFile(filepath.Join(rhizomeDir, "ontology", "schema.graphql"), []byte(webScaleBenchSchema), 0o644))

	writeFile := func(rel, body string) {
		full := filepath.Join(root, rel)
		require.NoError(tb, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(tb, os.WriteFile(full, []byte(body), 0o644))
	}

	for i := range sourceCount {
		writeFile(
			fmt.Sprintf("sources/source-%03d.md", i),
			fmt.Sprintf("---\ntype: SourceDoc\nsummary: Source %d\n---\n# Source %d\n", i, i),
		)
	}
	for i := range claimCount {
		src := fmt.Sprintf("source-%03d", i%sourceCount)
		writeFile(
			fmt.Sprintf("claims/claim-%04d.md", i),
			fmt.Sprintf("---\ntype: ClaimNote\nsummary: Claim %d\nstatus: active\n---\n# Claim %d\n\n## Sources\n\nconfidence:: high\nSee [[%s]].\n", i, i, src),
		)
	}
	var yamlBuf strings.Builder
	yamlBuf.WriteString("entities:\n")
	for i := range entityCount {
		fmt.Fprintf(&yamlBuf, "  - id: ent-%03d\n    name: Entity %d\n    tier: tier-%d\n", i, i, (i%3)+1)
	}
	writeFile("model/entities.yaml", yamlBuf.String())

	store, err := semdb.Open(filepath.Join(rhizomeDir, "db.sqlite"))
	require.NoError(tb, err)
	tb.Cleanup(func() { _ = store.Close() })

	includes := []string{"**/*.md", "model/*.yaml"}
	vaultDef := obsidian.VaultDefinition{Name: "web-scale-bench", Root: root, Includes: includes, Links: obsidian.LinkTypeBoth}
	indexer := testkit.NoteMetadataIndexer(tb)
	_, err = ontologytest.Publish(context.Background(), indexer, vaultDef, &obsidian.Note{}, store)
	require.NoError(tb, err)

	rt := &Runtime{IntelStore: store}
	rt.EnableIndexGate()
	rt.MarkIndexReady()
	srv, err := NewServer(context.Background(), Config{
		Vault:        &repoconfig.Vault{Name: "web-scale-bench"},
		VaultDef:     vaultDef,
		VaultPath:    root,
		Runtime:      rt,
		NoteMetadata: indexer,
	}, nil)
	require.NoError(tb, err)
	srv.cfg.NotePathOwned = func(string, *paths.SymlinkCache) bool { return true }
	tb.Cleanup(func() { _ = srv.Close() })

	return webScaleBenchFixture{server: srv, store: store}
}

func postBenchGraphQL(b *testing.B, handler http.Handler, payload []byte) {
	b.Helper()
	req := newApplicationRequest(http.MethodPost, "/api/v1/graphql", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		b.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func BenchmarkWebGraphQL_SectionsCachedRepeat(b *testing.B) {
	fx := buildWebScaleBenchFixture(b, 400)
	handler := fx.server.Handler()
	payload, err := json.Marshal(map[string]any{
		"query": `{ claimNote(first: 5000) { path title status sourcesSection { title confidence sources { path title } } } }`,
	})
	require.NoError(b, err)

	// Warm once.
	postBenchGraphQL(b, handler, payload)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		postBenchGraphQL(b, handler, payload)
	}
}

func BenchmarkWebGraphQL_RecordMultiRootCachedRepeat(b *testing.B) {
	fx := buildWebScaleBenchFixture(b, 400)
	handler := fx.server.Handler()
	payload, err := json.Marshal(map[string]any{
		"query": `{
			claims: claimNote(first: 5000) { path title status }
			sources: sourceDoc(first: 5000) { path title summary }
			entities: modelEntity(first: 5000) { id path title name tier updatedAt }
		}`,
	})
	require.NoError(b, err)

	// Warm once.
	postBenchGraphQL(b, handler, payload)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		postBenchGraphQL(b, handler, payload)
	}
}

func BenchmarkWebGraphQL_ReadDuringValidationChurn(b *testing.B) {
	fx := buildWebScaleBenchFixture(b, 400)
	handler := fx.server.Handler()
	payload, err := json.Marshal(map[string]any{
		"query": `{ claimNote(first: 5000) { path title status } }`,
	})
	require.NoError(b, err)

	// Warm once.
	postBenchGraphQL(b, handler, payload)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := fx.store.SetValidationRunning(context.Background()); err != nil {
			b.Fatal(err)
		}
		postBenchGraphQL(b, handler, payload)
	}
}
