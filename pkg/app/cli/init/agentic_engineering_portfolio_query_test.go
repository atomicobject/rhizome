package init

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	ontologyquery "github.com/atomicobject/rhizome/pkg/ontology/query"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/stretchr/testify/require"
)

// TestAgenticEngineeringPortfolioQueriesValidate compiles the delivery model's
// GraphQL against the starter's effective schema with and without the
// action-items add-on: the portfolio query must compile either way, and the
// separate action-items query only when the add-on is on.
func TestAgenticEngineeringPortfolioQueriesValidate(t *testing.T) {
	node, err := exec.LookPath("node")
	require.NoError(t, err, "the delivery model is a Node module")
	require.NoError(t, requireNode22(node))
	model, err := filepath.Abs("templates/starters/agentic-engineering/module/views/delivery/lib/model.mjs")
	require.NoError(t, err)
	out, err := exec.Command(node, "--input-type=module", "-e",
		`const m = await import((await import('node:url')).pathToFileURL(process.argv[1]).href); console.log(JSON.stringify({ portfolio: m.PORTFOLIO_QUERY, actionItems: m.ACTION_ITEMS_QUERY }))`,
		model).Output()
	require.NoError(t, err)
	var queries struct{ Portfolio, ActionItems string }
	require.NoError(t, json.Unmarshal(out, &queries))
	require.NotEmpty(t, queries.Portfolio)
	require.NotEmpty(t, queries.ActionItems)

	registry, err := loadStarterTemplateMetadataRegistry()
	require.NoError(t, err)
	for _, scenario := range []struct {
		name        string
		addons      repoconfig.WorkflowTemplateAddons
		actionItems bool
	}{
		{name: "defaults", actionItems: true},
		{name: "action-items-off", addons: repoconfig.WorkflowTemplateAddons{Disabled: []string{templateActionItems}}},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			resolved, err := resolveTemplateSet([]string{templateAgenticEngineering}, scenario.addons, registry)
			require.NoError(t, err)
			root := t.TempDir()
			for _, id := range resolved.Effective {
				files, err := loadStarterOntologyTemplates(id)
				require.NoError(t, err)
				for _, file := range files {
					target := filepath.Join(root, ".rhizome", "ontology", file.Path)
					require.NoError(t, os.MkdirAll(filepath.Dir(target), 0o755))
					require.NoError(t, os.WriteFile(target, file.Content, 0o644))
				}
			}
			schema, err := ontoschema.LoadSchema(root)
			require.NoError(t, err)
			execSchema, err := ontologyquery.BuildExecutableSchema(schema)
			require.NoError(t, err)

			_, errs := ontologyquery.Prepare(execSchema, queries.Portfolio)
			require.Empty(t, errs, "PORTFOLIO_QUERY must compile with or without optional add-ons")
			_, errs = ontologyquery.Prepare(execSchema, queries.ActionItems)
			if scenario.actionItems {
				require.Empty(t, errs)
			} else {
				require.NotEmpty(t, errs, "without the add-on the action-items query fails on its own")
			}
		})
	}
}
