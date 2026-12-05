package query

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	codeanchorsqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/testutil/sqlitefixture"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

const scaleBenchSchema = `
type SourcesSection implements Section {
  sources: [SourceDoc!] @neighbors(direction: OUTBOUND, type: "SourceDoc", scope: SUBTREE)
  confidence: String @field
}

type ConnectionsSection implements Section {
  related: [ClaimNote!] @neighbors(direction: OUTBOUND, type: "ClaimNote", scope: SUBTREE)
}

type ConceptsSection implements Section {
  concepts: [ConceptDoc!] @neighbors(direction: OUTBOUND, type: "ConceptDoc", scope: SUBTREE)
}

type SourceDoc @node(paths: ["sources/*.md"]) {
  summary: String!
  origin: String
}

type ConceptDoc @node(paths: ["concepts/*.md"]) {
  summary: String!
  domain: String
}

type ClaimNote @node(paths: ["claims/*.md"]) {
  summary: String!
  status: String
  category: String
  owner: String
  priority: Int
  region: String
  quarter: String
  reviewedBy: String
  primarySource: SourceDoc @link
  sourcesSection: SourcesSection @contains(level: H2, heading: "Sources")
  connectionsSection: ConnectionsSection @contains(level: H2, heading: "Connections")
  conceptsSection: ConceptsSection @contains(level: H2, heading: "Related Concepts")
}

type ModelEntity @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["model/*.yaml"], select: "entities", key: { field: "id" }, title: ["name"], space: "bench", logicalKind: "entity") {
  id: ID! @field(path: "id")
  name: String! @field(path: "name")
  groupName: String @field(path: "group")
  tier: String @field(path: "tier")
}
`

type scaleBenchEnv struct {
	env    *queryTestEnv
	claims int
}

// buildScaleBenchEnv builds a self-contained ~1,300-note synthetic corpus
// (1,150 ClaimNote with 8+ frontmatter properties, tags, and 3 Markdown
// sections containing body links; 60 SourceDoc; 30 ConceptDoc; 120 YAML
// ModelEntity RECORD rows) so large-vault query benchmarks never depend on
// external local vaults.
func buildScaleBenchEnv(tb testing.TB) scaleBenchEnv {
	tb.Helper()
	const (
		claimCount   = 1150
		sourceCount  = 60
		conceptCount = 30
		entityCount  = 120
	)
	root := tb.TempDir()
	rhizomeDir := filepath.Join(root, ".rhizome")
	require.NoError(tb, os.MkdirAll(filepath.Join(rhizomeDir, "ontology"), 0o755))
	require.NoError(tb, os.WriteFile(filepath.Join(rhizomeDir, "config.yml"), []byte("notes:\n  includes: [\"**/*.md\", \"model/*.yaml\"]\n"), 0o644))
	require.NoError(tb, os.WriteFile(filepath.Join(rhizomeDir, "ontology", "schema.graphql"), []byte(scaleBenchSchema), 0o644))

	writeNote := func(rel, body string) {
		full := filepath.Join(root, rel)
		require.NoError(tb, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(tb, os.WriteFile(full, []byte(body), 0o644))
	}

	for i := range sourceCount {
		writeNote(
			fmt.Sprintf("sources/source-%03d.md", i),
			fmt.Sprintf("---\ntype: SourceDoc\nsummary: Source %d summary\norigin: interview\ntags: [source, q%d]\n---\n\n# Source %d\n\nEvidence body for source %d.\n", i, (i%4)+1, i, i),
		)
	}
	for i := range conceptCount {
		writeNote(
			fmt.Sprintf("concepts/concept-%03d.md", i),
			fmt.Sprintf("---\ntype: ConceptDoc\nsummary: Concept %d summary\ndomain: domain-%d\ntags: [concept]\n---\n\n# Concept %d\n\nDefinition of concept %d.\n", i, i%5, i, i),
		)
	}
	statuses := []string{"active", "draft", "verified", "archived"}
	for i := range claimCount {
		srcA := fmt.Sprintf("source-%03d", i%sourceCount)
		srcB := fmt.Sprintf("source-%03d", (i+7)%sourceCount)
		conA := fmt.Sprintf("concept-%03d", i%conceptCount)
		relClaim := fmt.Sprintf("claim-%04d", (i+1)%claimCount)
		writeNote(
			fmt.Sprintf("claims/claim-%04d.md", i),
			fmt.Sprintf(`---
type: ClaimNote
summary: Claim %d about operational performance
status: %s
category: cat-%d
owner: team-%d
priority: %d
region: region-%d
quarter: 2026-Q%d
reviewed-by: reviewer-%d
primary-source: "[[%s]]"
tags: [claim, cat-%d, team-%d]
---

# Claim %d

Primary statement for claim %d.

## Sources

confidence:: high
Supported by [[%s]] and [[%s]].

## Connections

Relates directly to [[%s]].

## Related Concepts

Anchored in [[%s]].
`, i, statuses[i%len(statuses)], i%8, i%6, (i%5)+1, i%4, (i%4)+1, i%10, srcA, i%8, i%6, i, i, srcA, srcB, relClaim, conA),
		)
	}

	var yamlBuf strings.Builder
	yamlBuf.WriteString("entities:\n")
	for i := range entityCount {
		fmt.Fprintf(&yamlBuf, "  - id: ent-%03d\n    name: Entity %d\n    group: group-%d\n    tier: tier-%d\n", i, i, i%6, (i%3)+1)
	}
	writeNote("model/entities.yaml", yamlBuf.String())

	includes := []string{"**/*.md", "model/*.yaml"}
	schema, err := ontoschema.LoadSchema(root)
	require.NoError(tb, err)
	execSchema, err := BuildExecutableSchema(schema)
	require.NoError(tb, err)

	dbPath := filepath.Join(rhizomeDir, "db.sqlite")
	store, err := sqlitefixture.Open(dbPath)
	require.NoError(tb, err)
	tb.Cleanup(func() { _ = store.Close() })

	noteMetadata := testkit.NoteMetadataIndexer(tb)
	noteFormats, err := noteMetadata.FormatRuntime()
	require.NoError(tb, err)
	vaultDef := obsidian.VaultDefinition{Root: root, Includes: includes}
	_, err = noteMetadata.EnsureIndexed(context.Background(), vaultDef, &obsidian.Note{}, store)
	require.NoError(tb, err)

	result, err := ontology.BuildIndexWithStore(context.Background(), noteMetadata, vaultDef, &obsidian.Note{}, store, schema, "scale-bench-notes")
	require.NoError(tb, err)

	require.NoError(tb, store.ReplaceOntologySnapshot(context.Background(), codeanchorsqlite.OntologySnapshot{
		Assessments: result.AssessmentRows,
		NoteTypes:   result.NoteTypes,
		Edges:       result.Edges,
		SchemaState: codeanchorsqlite.OntologySchemaState{
			SchemaHash:             schema.Hash,
			NotesHash:              result.NotesHash,
			LoadedAt:               1,
			Ready:                  true,
			MaterializationVersion: ontology.OntologyMaterializationVersion,
		},
	}))
	require.NoError(tb, store.ReplaceOntologyNodeReadModel(context.Background(), readmodel.NodeReadModel{
		NotePaths:   result.NodePaths,
		Nodes:       result.Nodes,
		FieldValues: result.NodeFieldValues,
	}))

	return scaleBenchEnv{
		env: &queryTestEnv{
			includes:     includes,
			root:         root,
			schema:       schema,
			execSchema:   execSchema,
			store:        store,
			noteMetadata: noteMetadata,
			noteFormats:  noteFormats,
		},
		claims: claimCount,
	}
}

func BenchmarkQuery1300_PathOnly(b *testing.B) {
	fx := buildScaleBenchEnv(b)
	prepared, errs := Prepare(fx.env.execSchema, `{ claimNote(first: 5000) { path } }`)
	require.Empty(b, errs)
	deps := fx.env.deps(nil)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		res := Execute(context.Background(), deps, fx.env.schema, prepared)
		if len(res.Errors) > 0 {
			b.Fatalf("unexpected errors: %v", res.Errors)
		}
		if got := len(res.Data["claimNote"].([]any)); got != fx.claims {
			b.Fatalf("expected %d claims, got %d", fx.claims, got)
		}
	}
}

func BenchmarkQuery1300_SelectiveScalars(b *testing.B) {
	fx := buildScaleBenchEnv(b)
	prepared, errs := Prepare(fx.env.execSchema, `{ claimNote(first: 5000) { path title status category } }`)
	require.Empty(b, errs)
	deps := fx.env.deps(nil)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		res := Execute(context.Background(), deps, fx.env.schema, prepared)
		if len(res.Errors) > 0 {
			b.Fatalf("unexpected errors: %v", res.Errors)
		}
		if got := len(res.Data["claimNote"].([]any)); got != fx.claims {
			b.Fatalf("expected %d claims, got %d", fx.claims, got)
		}
	}
}

func BenchmarkQuery1300_SectionsIndexBacked(b *testing.B) {
	fx := buildScaleBenchEnv(b)
	prepared, errs := Prepare(fx.env.execSchema, `{
		claimNote(first: 5000) {
			path
			title
			status
			sourcesSection {
				title
				confidence
				sources { path title }
			}
			connectionsSection {
				related { path }
			}
			conceptsSection {
				concepts { path title }
			}
		}
	}`)
	require.Empty(b, errs)
	deps := fx.env.deps(nil)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		res := Execute(context.Background(), deps, fx.env.schema, prepared)
		if len(res.Errors) > 0 {
			b.Fatalf("unexpected errors: %v", res.Errors)
		}
		if got := len(res.Data["claimNote"].([]any)); got != fx.claims {
			b.Fatalf("expected %d claims, got %d", fx.claims, got)
		}
	}
}

func BenchmarkQuery1300_ColdContentParallel(b *testing.B) {
	fx := buildScaleBenchEnv(b)
	prepared, errs := Prepare(fx.env.execSchema, `{ claimNote(first: 5000) { path content } }`)
	require.Empty(b, errs)
	deps := fx.env.deps(nil)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		res := Execute(context.Background(), deps, fx.env.schema, prepared)
		if len(res.Errors) > 0 {
			b.Fatalf("unexpected errors: %v", res.Errors)
		}
		if got := len(res.Data["claimNote"].([]any)); got != fx.claims {
			b.Fatalf("expected %d claims, got %d", fx.claims, got)
		}
	}
}

func BenchmarkQuery1300_MultiRootOrientation(b *testing.B) {
	fx := buildScaleBenchEnv(b)
	prepared, errs := Prepare(fx.env.execSchema, `{
		claims: claimNote(first: 5000) { path title status category primarySource { path } }
		activeClaims: claimNote(first: 5000, filters: [{ field: "status", op: eq, value: "active" }]) { path title }
		draftClaims: claimNote(first: 5000, filters: [{ field: "status", op: eq, value: "draft" }]) { path title }
		verifiedClaims: claimNote(first: 5000, filters: [{ field: "status", op: eq, value: "verified" }]) { path title }
		sources: sourceDoc(first: 5000) { path title summary origin }
		concepts: conceptDoc(first: 5000) { path title summary domain }
		entities: modelEntity(first: 5000) { id path title name groupName tier }
		tierOne: modelEntity(first: 5000, filters: [{ field: "tier", op: eq, value: "tier-1" }]) { id path title name }
	}`)
	require.Empty(b, errs)
	deps := fx.env.deps(nil)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		res := Execute(context.Background(), deps, fx.env.schema, prepared)
		if len(res.Errors) > 0 {
			b.Fatalf("unexpected errors: %v", res.Errors)
		}
		if got := len(res.Data["claims"].([]any)); got != fx.claims {
			b.Fatalf("expected %d claims, got %d", fx.claims, got)
		}
	}
}
