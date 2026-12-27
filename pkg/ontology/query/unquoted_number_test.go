package query

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

// The warning about an unquoted number changes no value a query returns.
func TestExecute_AnUnquotedNumberLeavesOtherFieldsAlone(t *testing.T) {
	t.Parallel()
	const note = "---\nversion: \"1.1\"\nreleased: 2026-06-12T00:00:00Z\nwhen: 2026-06-12T00:00:00Z\naliases: [1, one]\nstate: OPEN\n---\n# Note\n"
	env := newCustomQueryTestEnv(t, `
enum Phase { OPEN CLOSED }
type Release @node(paths: ["releases/*.md"]) { version: String released: String when: Date aliases: [String!] state: Phase! }
`, map[string]string{
		"releases/clean.md":    note,
		"releases/unquoted.md": strings.Replace(note, `"1.1"`, "1.10", 1),
	})
	scope := noderead.NewService(env.deps(nil).VaultDef, &obsidian.Note{}, env.store, env.schema).NewScope(noderead.ScopeOptions{})
	records, err := scope.Hydrate(context.Background(), noteRefsForPaths([]string{"releases/clean.md", "releases/unquoted.md"}), noderead.HydrateOptions{Profile: noderead.HydrateSummary})
	require.NoError(t, err)
	require.False(t, records[0].HasIssues)
	require.True(t, records[1].HasIssues)

	prepared, errs := Prepare(env.execSchema, `{ release { version released when aliases state } }`)
	require.Empty(t, errs)
	result := Execute(context.Background(), env.deps(nil), env.schema, prepared)
	require.Empty(t, result.Errors)
	data, err := json.Marshal(result.Data)
	require.NoError(t, err)
	var got struct{ Release []map[string]any }
	require.NoError(t, json.Unmarshal(data, &got))
	require.Len(t, got.Release, 2)
	require.Equal(t, got.Release[0], got.Release[1])
	require.Equal(t, "1.1", got.Release[1]["version"])
	require.Equal(t, []any{"1", "one"}, got.Release[1]["aliases"])
}
