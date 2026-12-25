package views

import (
	"context"
	"errors"
	"github.com/atomicobject/rhizome/pkg/diag"
	"github.com/atomicobject/rhizome/pkg/ontology"
	ontologyquery "github.com/atomicobject/rhizome/pkg/ontology/query"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/ontology/viewconfig"
	"github.com/atomicobject/rhizome/pkg/testutil/sqlitefixture"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveQueryRecipeSourceReturnsRuntimeQueryErrors(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	recipeDir := filepath.Join(root, ".rhizome", "query-recipes")
	require.NoError(t, os.MkdirAll(recipeDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(recipeDir, "broken.yaml"), []byte(`apiVersion: rhizome.query-recipe.v1
id: broken-runtime
name: Broken runtime
problem: Exercise runtime errors.
inputSpec:
  mode: none
query:
  graphQL: |
    query BrokenRuntime {
      technicalSpec(find: "missing") { path title }
    }
outputContract:
  rowPath: notes.nodes
  empty: missing
adaptationGuidance:
  summary: test
`), 0o644))
	schema := &ontoschema.Schema{Types: map[string]*ontoschema.NoteType{"TechnicalSpec": {Name: "TechnicalSpec", Role: ontoschema.TypeRoleNote, Fields: []*ontoschema.Field{{Name: "id", Kind: ontoschema.FieldKindScalar, TypeName: "String"}}}}}
	execSchema, err := ontologyquery.BuildExecutableSchema(schema)
	require.NoError(t, err)
	resolver := defaultSourceResolver{opts: ServiceOptions{VaultPath: root, Schema: schema, ExecSchema: execSchema}}
	_, err = resolver.ResolveSource(context.Background(), viewconfig.ViewDefinition{SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindQueryRecipe, QueryRecipe: "broken-runtime"}}, ExecuteRequest{})
	require.Error(t, err)
	require.ErrorIs(t, err, ErrInvalidRequest)
	require.Contains(t, err.Error(), "query recipe \"broken-runtime\" failed")
	require.Contains(t, err.Error(), "ontology store is required")
	require.False(t, errors.Is(err, ErrUnsupportedVariant))
}
func TestResolveQueryRecipeSourceDoesNotBlockOnUnrelatedBrokenRecipe(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	recipeDir := filepath.Join(root, ".rhizome", "query-recipes")
	require.NoError(t, os.MkdirAll(recipeDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(recipeDir, "recipes.yaml"), []byte(`apiVersion: rhizome.query-recipe.v1
id: target
name: Target
problem: Execute selected recipe.
inputSpec:
  mode: none
query:
  graphQL: |
    query Target {
      ontology { queryPlan(type: "Missing") { warnings { code } } }
    }
outputContract:
  empty: missing
adaptationGuidance:
  summary: test
---
apiVersion: rhizome.query-recipe.v1
id: unrelated
problem: Broken metadata should warn only.
inputSpec:
  mode: sometimes
query:
  graphQL: |
    query Unrelated {
      missingRoot { path }
    }
outputContract:
  empty: missing
adaptationGuidance:
  summary: test
`), 0o644))
	schema := &ontoschema.Schema{}
	execSchema, err := ontologyquery.BuildExecutableSchema(schema)
	require.NoError(t, err)
	store, err := sqlitefixture.Open(filepath.Join(root, "db.sqlite"))
	require.NoError(t, err)
	defer func() {
		_ = store.Close()
	}()
	resolver := defaultSourceResolver{opts: ServiceOptions{VaultPath: root, Schema: schema, ExecSchema: execSchema, QueryDeps: ontologyquery.Deps{Store: store, NoteReader: &obsidian.Note{}}}}
	result, err := resolver.ResolveSource(context.Background(), viewconfig.ViewDefinition{SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindQueryRecipe, QueryRecipe: "target"}}, ExecuteRequest{})
	require.NoError(t, err)
	require.Empty(t, result.Rows)
	requireNoWarning(t, result.Warnings, "missing_required_field")
	requireNoWarning(t, result.Warnings, "invalid_input_mode")
	requireWarning(t, result.Warnings, "view_result_path_required")
}
func TestExtractQueryRecipeRowsUsesConfiguredResultPath(t *testing.T) {
	t.Parallel()
	rows, warnings := extractQueryRecipeRowsWithRecipePath(ontologyquery.Result{Data: map[string]any{"custom": map[string]any{"items": []any{map[string]any{"path": "docs/a.md", "title": "A", "resolvedType": "ProductSpec"}}}}}, "custom.items", "")
	require.Empty(t, warnings)
	require.Len(t, rows, 1)
	require.Equal(t, "docs/a.md", rows[0].Path)
	require.Equal(t, "A", rows[0].Title)
	require.Equal(t, "ProductSpec", rows[0].ResolvedType)
}
func TestExtractQueryRecipeRowsRequiresConfiguredResultPath(t *testing.T) {
	t.Parallel()
	rows, warnings := extractQueryRecipeRowsWithRecipePath(ontologyquery.Result{Data: map[string]any{"custom": map[string]any{"items": []any{map[string]any{"path": "docs/a.md", "title": "A"}}}}}, "", "")
	require.Empty(t, rows)
	require.Len(t, warnings, 1)
	require.Equal(t, "view_result_path_required", warnings[0].Code)
	rows, warnings = extractQueryRecipeRowsWithRecipePath(ontologyquery.Result{Data: map[string]any{"alpha": []any{map[string]any{"path": "docs/a.md"}}, "beta": []any{map[string]any{"path": "docs/b.md"}}}}, "", "")
	require.Empty(t, rows)
	require.Len(t, warnings, 1)
	require.Equal(t, "view_result_path_required", warnings[0].Code)
	rows, warnings = extractQueryRecipeRowsWithRecipePath(ontologyquery.Result{Data: map[string]any{"notes": map[string]any{"edges": []any{map[string]any{"path": "docs/a.md", "title": "A"}}}}}, "notes.nodes", "")
	require.Empty(t, rows)
	require.Len(t, warnings, 1)
	require.Equal(t, "view_result_path_not_found", warnings[0].Code)
	require.Contains(t, warnings[0].Message, "notes.nodes")
}
func TestExtractQueryRecipeRowsUsesRecipeDeclaredRowPath(t *testing.T) {
	t.Parallel()
	rows, warnings := extractQueryRecipeRowsWithRecipePath(ontologyquery.Result{Data: map[string]any{"notes": map[string]any{"nodes": []any{map[string]any{"path": "docs/a.md", "title": "A"}}}}}, "", "notes.nodes")
	require.Empty(t, warnings)
	require.Len(t, rows, 1)
	require.Equal(t, "docs/a.md", rows[0].Path)
}
func TestExtractQueryRecipeRowsReportsNonArrayResultPath(t *testing.T) {
	t.Parallel()
	rows, warnings := extractQueryRecipeRowsWithRecipePath(ontologyquery.Result{Data: map[string]any{"notes": map[string]any{"node": map[string]any{"path": "docs/a.md"}}}}, "notes.node", "")
	require.Empty(t, rows)
	require.Len(t, warnings, 1)
	require.Equal(t, "view_result_path_not_array", warnings[0].Code)
	require.Contains(t, warnings[0].Message, "notes.node")
}
func TestExtractQueryRecipeRowsPreservesCanonicalNodeRef(t *testing.T) {
	t.Parallel()
	rows, warnings := extractQueryRecipeRowsWithRecipePath(ontologyquery.Result{Data: map[string]any{"notes": map[string]any{"nodes": []any{map[string]any{"ref": map[string]any{"notePath": "docs/spec.md", "fragment": "^story-a", "nodeId": "story-a", "kind": "EMBEDDED", "typeName": "UserStory", "structural": "abc123"}, "title": "Story A"}}}}}, "", "notes.nodes")
	require.Empty(t, warnings)
	require.Len(t, rows, 1)
	require.Equal(t, ontology.NodeRef{NotePath: "docs/spec.md", Fragment: "^story-a", NodeID: "story-a", Kind: ontology.NodeKindEmbedded, TypeName: "UserStory", Structural: "abc123"}, rows[0].Ref)
	require.Equal(t, "docs/spec.md", rows[0].Path)
	require.Equal(t, "Story A", rows[0].Title)
}
func TestQueryRecipeRowsDeriveSchemaEditCapabilities(t *testing.T) {
	t.Parallel()
	rows, warnings := extractQueryRecipeRowsWithRecipePath(ontologyquery.Result{Data: map[string]any{"actionItem": []any{map[string]any{"ref": map[string]any{"notePath": "docs/tasks.md", "nodeId": "docs/tasks.md#item-1", "kind": "EMBEDDED", "typeName": "ActionItem"}, "title": "Buy flour", "done": "false", "type": "open"}}}}, "actionItem", "")
	require.Empty(t, warnings)
	schema := &ontoschema.Schema{Types: map[string]*ontoschema.NoteType{"ActionItem": {Name: "ActionItem", Fields: []*ontoschema.Field{{Name: "done", Kind: ontoschema.FieldKindScalar, TypeName: "Boolean", SourceKind: ontoschema.FieldSourceCheckbox}, {Name: "due", Kind: ontoschema.FieldKindScalar, TypeName: "Date", SourceKind: ontoschema.FieldSourceInline}}}}}
	resolver := defaultSourceResolver{opts: ServiceOptions{Schema: schema}}
	caps := resolver.ontologyEditCapabilitiesForTypes(context.Background(), nil, rowResolvedTypeNames(rows))
	done := capabilityByKey(caps, "done")
	require.NotNil(t, done.Edit)
	require.Equal(t, "boolean", done.Edit.Kind)
	require.Equal(t, "setField", done.Edit.Operation)
	title := capabilityByKey(caps, "title")
	require.NotNil(t, title.Edit)
	require.Equal(t, "text", title.Edit.Kind)
	due := capabilityByKey(caps, "due")
	require.NotNil(t, due.Edit)
	require.Equal(t, "date", due.Edit.Kind)
}
func TestQueryRecipeRowsRemainReadOnlyForUnknownTypes(t *testing.T) {
	t.Parallel()
	rows := []TableRow{{Ref: ontology.NodeRef{NotePath: "docs/report.md", TypeName: "ComputedPacket", Kind: ontology.NodeKindNote}, Path: "docs/report.md", ResolvedType: "ComputedPacket", Fields: map[string]any{"score": 10}}}
	resolver := defaultSourceResolver{opts: ServiceOptions{Schema: &ontoschema.Schema{Types: map[string]*ontoschema.NoteType{}}}}
	caps := resolver.ontologyEditCapabilitiesForTypes(context.Background(), nil, rowResolvedTypeNames(rows))
	require.Empty(t, caps)
}
func TestQueryRecipeMixedTypesDropIncompatibleEditors(t *testing.T) {
	t.Parallel()
	rows := []TableRow{{Ref: ontology.NodeRef{NotePath: "docs/a.md", TypeName: "Article", Kind: ontology.NodeKindNote}, ResolvedType: "Article"}, {Ref: ontology.NodeRef{NotePath: "docs/t.md", TypeName: "Task", Kind: ontology.NodeKindNote}, ResolvedType: "Task"}}
	schema := &ontoschema.Schema{Types: map[string]*ontoschema.NoteType{"Article": {Name: "Article", Fields: []*ontoschema.Field{{Name: "status", Kind: ontoschema.FieldKindEnum, TypeName: "ArticleStatus", SourceKind: ontoschema.FieldSourceFrontmatter}}}, "Task": {Name: "Task", Fields: []*ontoschema.Field{{Name: "status", Kind: ontoschema.FieldKindScalar, TypeName: "String", SourceKind: ontoschema.FieldSourceInline}}}}, EnumTypes: map[string]*ontoschema.EnumType{"ArticleStatus": {Name: "ArticleStatus", Values: []*ontoschema.EnumValue{{Name: "draft"}, {Name: "ready"}}}}}
	resolver := defaultSourceResolver{opts: ServiceOptions{Schema: schema}}
	caps := resolver.ontologyEditCapabilitiesForTypes(context.Background(), nil, rowResolvedTypeNames(rows))
	status := capabilityByKey(caps, "status")
	require.Equal(t, "status", status.Key)
	require.Nil(t, status.Edit)
}
func requireWarning(t *testing.T, warnings []diag.Warning, code string) {
	t.Helper()
	for _, warning := range warnings {
		if warning.Code == code {
			return
		}
	}
	t.Fatalf("warning %q not found in %#v", code, warnings)
}
func requireNoWarning(t *testing.T, warnings []diag.Warning, code string) {
	t.Helper()
	for _, warning := range warnings {
		require.NotEqual(t, code, warning.Code)
	}
}
func TestExtractQueryRecipeRowsWarnsForUnresolvedItems(t *testing.T) {
	t.Parallel()
	rows, warnings := extractQueryRecipeRowsWithRecipePath(ontologyquery.Result{Data: map[string]any{"notes": map[string]any{"nodes": []any{map[string]any{"title": "Missing path"}, "not-object"}}}}, "", "notes.nodes")
	require.Empty(t, rows)
	require.Len(t, warnings, 1)
	require.Equal(t, "view_source_items_unresolved", warnings[0].Code)
	require.Contains(t, warnings[0].Message, "2 row item")
}
func TestResolveQueryRecipeSourceRejectsDuplicateTarget(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	dir := filepath.Join(root, ".rhizome", "query-recipes")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	recipe := []byte(`apiVersion: rhizome.query-recipe.v1
id: target
name: Target
problem: Inspect schema.
inputSpec: {mode: none}
query: {graphQL: 'query { __schema { queryType { name } } }'}
outputContract: {empty: No schema.}
adaptationGuidance: {summary: Inspect schema.}
`)
	for _, name := range []string{"first.yaml", "second.yaml"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), recipe, 0o600))
	}
	schema := &ontoschema.Schema{}
	exec, err := ontologyquery.BuildExecutableSchema(schema)
	require.NoError(t, err)
	resolver := defaultSourceResolver{opts: ServiceOptions{VaultPath: root, Schema: schema, ExecSchema: exec}}
	result, err := resolver.ResolveSource(context.Background(), viewconfig.ViewDefinition{SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindQueryRecipe, QueryRecipe: "target"}}, ExecuteRequest{})
	require.NoError(t, err)
	require.Empty(t, result.Rows)
	require.Len(t, result.Warnings, 1)
	require.Equal(t, "duplicate_recipe_id", result.Warnings[0].Code)
}

// A row's identity comes from the record the query returned, whichever ref
// fields the recipe shows.
func TestQueryRecipeRowsKeepRecordIdentityForAnyRefSelection(t *testing.T) {
	service, _ := newTypeViewsService(t, map[string]string{
		".rhizome/ontology/schema.graphql": `
type UserStory implements Section @node(locator: EMBEDDED) {
  status: String @field
}
type UserStoriesSection implements Section {
  stories: [UserStory!] @contains(level: H3)
}
type Spec @node(paths: ["specs/*.md"]) {
  userStories: UserStoriesSection @contains(level: H2, heading: "User Stories")
}
`,
		"specs/a.md": "---\ntype: Spec\n---\n\n## User Stories\n\n### Durable story\nstatus:: planned\n^durable\n",
	})
	for name, selection := range map[string]string{
		"path": "path", "locator": "ref", "locator-and-type": "ref typeName",
		"aliased": "p: path fingerprint: structural", "swapped": "notePath: kind path: kind kind: path fragment: typeName structural: path",
	} {
		t.Run(name, func(t *testing.T) {
			writeSourceFixture(t, service.opts.VaultPath, ".rhizome/query-recipes/"+name+".yaml", `apiVersion: rhizome.query-recipe.v1
id: `+name+`
name: Stories
problem: List stories.
inputSpec: {mode: none}
query:
  graphQL: |
    query Stories { userStory(first: 5) { title ref { `+selection+` } } }
outputContract: {rowPath: userStory, empty: none}
adaptationGuidance: {summary: test}
`)
			resolver := defaultSourceResolver{opts: service.opts}
			result, err := resolver.ResolveSource(t.Context(), viewconfig.ViewDefinition{SourceSpec: viewconfig.SourceSpec{Kind: viewconfig.SourceKindQueryRecipe, QueryRecipe: name}}, ExecuteRequest{})
			require.NoError(t, err)
			require.Empty(t, result.Warnings)
			require.Len(t, result.Rows, 1)
			row := result.Rows[0]
			require.Equal(t, "specs/a.md", row.Ref.NotePath)
			require.Equal(t, "^durable", row.Ref.Fragment)
			require.Equal(t, ontology.NodeKindEmbedded, row.Ref.Kind)
			require.Equal(t, "UserStory", row.ResolvedType)
			require.Regexp(t, "^[0-9a-f]{64}$", row.Ref.Structural)
			require.Len(t, row.Fields["ref"], strings.Count(selection, " ")+1-strings.Count(selection, ":"), "only selected fields reach the row")
			require.NotEmpty(t, result.Capabilities)
		})
	}
}
