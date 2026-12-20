package operations

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	ontologyquery "github.com/atomicobject/rhizome/pkg/ontology/query"
	"github.com/atomicobject/rhizome/pkg/ontology/queryrecipe"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/testutil/sqlitefixture"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestQueryRecipeServiceListSortsCatalog(t *testing.T) {
	t.Parallel()
	service := QueryRecipeService{Load: func(string) ([]queryrecipe.Recipe, []queryrecipe.Issue, error) {
		return []queryrecipe.Recipe{{ID: "zeta"}, {ID: "alpha"}}, nil, nil
	}}
	result, err := service.List("")
	require.NoError(t, err)
	require.Equal(t, []string{"alpha", "zeta"}, []string{result.Recipes[0].ID, result.Recipes[1].ID})
}

func TestQueryRecipeAndCodeModeKeepTypedRootCoverage(t *testing.T) {
	t.Parallel()
	schema := &ontoschema.Schema{
		Types:      map[string]*ontoschema.NoteType{"Project": {Name: "Project", Role: ontoschema.TypeRoleNote, ByName: map[string]*ontoschema.Field{}}},
		Interfaces: map[string]*ontoschema.InterfaceType{},
	}
	execSchema, err := ontologyquery.BuildExecutableSchema(schema)
	require.NoError(t, err)
	recipe := queryrecipe.Recipe{
		APIVersion: queryrecipe.APIVersion, ID: "projects", Name: "Projects", Problem: "List projects.",
		InputSpec:          queryrecipe.InputSpec{Mode: queryrecipe.InputModeNone},
		Query:              queryrecipe.QuerySpec{GraphQL: `{ project(first: 100) { path } }`},
		OutputContract:     queryrecipe.OutputContract{Empty: "No projects."},
		AdaptationGuidance: queryrecipe.AdaptationGuidance{Summary: "Review coverage."},
	}
	service := QueryRecipeService{
		Load: func(string) ([]queryrecipe.Recipe, []queryrecipe.Issue, error) {
			return []queryrecipe.Recipe{recipe}, nil, nil
		},
		Schema: func() (*ontologyquery.ExecutableSchema, error) { return execSchema, nil },
		Execute: func(context.Context, *ontologyquery.PreparedQuery) (ontologyquery.Result, error) {
			return ontologyquery.Result{Data: map[string]any{"project": []any{}}, Extensions: map[string]any{
				"typedRoots": map[string]any{"project": map[string]any{"status": "capped", "nextOffset": 100}},
			}}, nil
		},
	}
	run, validation, err := service.Run(context.Background(), "", "projects", nil, nil)
	require.NoError(t, err)
	require.Nil(t, validation)
	encoded, err := json.Marshal(run)
	require.NoError(t, err)
	require.Contains(t, string(encoded), `"extensions":{"typedRoots":{"project":{"nextOffset":100,"status":"capped"}}}`)

	outcome := (CodeModeQueryRecipeService{Recipes: service}).Call(context.Background(), map[string]any{"action": "run", "id": "projects"})
	require.True(t, outcome.OK)
	encoded, err = json.Marshal(outcome.Payload)
	require.NoError(t, err)
	require.Contains(t, string(encoded), `"extensions":{"typedRoots":{"project":{"nextOffset":100,"status":"capped"}}}`)
}

func TestQueryRecipeServiceRunRequiresIDForMultipleRecipes(t *testing.T) {
	t.Parallel()
	service := QueryRecipeService{Load: func(string) ([]queryrecipe.Recipe, []queryrecipe.Issue, error) {
		return []queryrecipe.Recipe{{ID: "alpha"}, {ID: "beta"}}, nil, nil
	}}
	_, validation, err := service.Run(context.Background(), "", "", nil, nil)
	require.Nil(t, validation)
	require.EqualError(t, err, "id is required when 2 recipes are available")
}

func TestQueryRecipeServiceAndCodeModeIgnoreUnrelatedDiagnosticsAndRejectDuplicateTarget(t *testing.T) {
	t.Parallel()
	schema := &ontoschema.Schema{}
	exec, err := ontologyquery.BuildExecutableSchema(schema)
	require.NoError(t, err)
	recipe := queryrecipe.Recipe{APIVersion: queryrecipe.APIVersion, ID: "target", Name: "Target", Problem: "Inspect schema.", InputSpec: queryrecipe.InputSpec{Mode: queryrecipe.InputModeNone}, Query: queryrecipe.QuerySpec{GraphQL: `{ __schema { queryType { name } } }`}, OutputContract: queryrecipe.OutputContract{Empty: "No schema."}, AdaptationGuidance: queryrecipe.AdaptationGuidance{Summary: "Inspect the schema."}}
	recipes := []queryrecipe.Recipe{recipe}
	service := QueryRecipeService{
		Load: func(string) ([]queryrecipe.Recipe, []queryrecipe.Issue, error) {
			return recipes, []queryrecipe.Issue{{Code: "recipe_parse_error", Path: "other.yaml"}}, nil
		},
		Schema: func() (*ontologyquery.ExecutableSchema, error) { return exec, nil },
		Execute: func(ctx context.Context, prepared *ontologyquery.PreparedQuery) (ontologyquery.Result, error) {
			return ontologyquery.ExecutePrepared(ctx, ontologyquery.Deps{}, schema, exec, prepared), nil
		},
	}
	run, validation, err := service.Run(context.Background(), "", "target", nil, nil)
	require.NoError(t, err)
	require.Nil(t, validation)
	require.NotEmpty(t, run.Result.Data["__schema"])
	outcome := (CodeModeQueryRecipeService{Recipes: service}).Call(context.Background(), map[string]any{"action": "run", "id": "target"})
	require.True(t, outcome.OK)
	recipes = append(recipes, recipe)
	_, validation, err = service.Run(context.Background(), "", "target", nil, nil)
	require.NoError(t, err)
	require.Equal(t, "duplicate_recipe_id", validation.Issues[0].Code)
	outcome = (CodeModeQueryRecipeService{Recipes: service}).Call(context.Background(), map[string]any{"action": "run", "id": "target"})
	require.False(t, outcome.OK)
}

func TestQueryRecipeAndCodeModeReturnGroupCounts(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome", "ontology"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "ontology", "schema.graphql"), []byte(`type Claim @node(paths: ["claims/*.md"]) { kind: String }`), 0o644))
	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)
	execSchema, err := ontologyquery.BuildExecutableSchema(schema)
	require.NoError(t, err)
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	model := readmodel.NodeReadModel{FullReplace: true}
	for i, kind := range []string{"risk", "risk", "decision"} {
		path := fmt.Sprintf("claims/c%d.md", i)
		id := fmt.Sprintf("node-%d", i)
		model.NotePaths = append(model.NotePaths, path)
		model.Nodes = append(model.Nodes, readmodel.NodeRow{NodeID: id, NotePath: path, NodeRefJSON: `{"notePath":"` + path + `"}`, NodeKind: "NOTE", TypeName: "Claim"})
		model.FieldValues = append(model.FieldValues, readmodel.FieldValueRow{NodeID: id, NotePath: path, TypeName: "Claim", FieldName: "kind", ValueText: kind, ValueNorm: kind})
	}
	require.NoError(t, store.ReplaceOntologyNodeReadModel(context.Background(), model))

	recipe := queryrecipe.Recipe{
		APIVersion: queryrecipe.APIVersion, ID: "kinds", Name: "Kinds", Problem: "Count claims by kind.",
		InputSpec:          queryrecipe.InputSpec{Mode: queryrecipe.InputModeNone},
		Query:              queryrecipe.QuerySpec{GraphQL: `{ groupCounts(type: "Claim", by: [{field: "kind"}]) { total groups { values count } truncated } }`},
		OutputContract:     queryrecipe.OutputContract{Empty: "No claims."},
		AdaptationGuidance: queryrecipe.AdaptationGuidance{Summary: "Read the totals."},
	}
	service := QueryRecipeService{
		Load: func(string) ([]queryrecipe.Recipe, []queryrecipe.Issue, error) {
			return []queryrecipe.Recipe{recipe}, nil, nil
		},
		Schema: func() (*ontologyquery.ExecutableSchema, error) { return execSchema, nil },
		Execute: func(ctx context.Context, prepared *ontologyquery.PreparedQuery) (ontologyquery.Result, error) {
			deps := ontologyquery.Deps{VaultDef: obsidian.VaultDefinition{Root: root}, NoteReader: &obsidian.Note{}, Store: store}
			return ontologyquery.ExecutePrepared(ctx, deps, schema, execSchema, prepared), nil
		},
	}
	want := `"groupCounts":{"total":3,"groups":[{"values":[["risk"]],"count":2},{"values":[["decision"]],"count":1}],"truncated":false}`
	run, validation, err := service.Run(context.Background(), "", "kinds", nil, nil)
	require.NoError(t, err)
	require.Nil(t, validation)
	encoded, err := json.Marshal(run)
	require.NoError(t, err)
	require.Contains(t, string(encoded), want)

	outcome := (CodeModeQueryRecipeService{Recipes: service}).Call(context.Background(), map[string]any{"action": "run", "id": "kinds"})
	require.True(t, outcome.OK)
	encoded, err = json.Marshal(outcome.Payload)
	require.NoError(t, err)
	require.Contains(t, string(encoded), want)
}
