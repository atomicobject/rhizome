package query

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestExecute_StringFieldKeepsAWrittenNumber(t *testing.T) {
	t.Parallel()
	schema := `
type Release @node(paths: ["releases/*.md"]) { version: String tested: [String!] build: String @field(path: "ci.build") weight: Float count: Int ready: Boolean old: String @field(sources: ["new", "legacy"]) legacy: String mixed: [String!] serial: ID }
type Two @node(matches: ["rank:2"]) { rank: String }
type Big @node(matches: ["size:184467440737095500000"]) { size: Float }
`
	notes := map[string]string{
		"releases/a.md": "---\nversion: 1.10\ntested: [1.10, null, \"1.1\", 1.1, 2.0, 1e3, 7, \"3.0\"]\nci: {build: 4.50}\nweight: 1.50\ncount: 2.0\nready: 1.0\nnew: 1.10\nlegacy: 1.100\nmixed: [1.10, 2025-01-01T00:00:00Z, 4.50]\nserial: 008\n---\n# A\n",
		"releases/b.md": "---\nversion: 1.1\n---\n# B\n",
		"releases/c.md": "---\n<<: {version: 2.5}\nVersion: 7.50\nci: {<<: {build: 2.5}, Build: 2.50}\n---\n# C\n",
		"releases/d.md": "---\nkey: &version other\n*version: 7.50\nversion: &v 3.30\nci: {build: *v}\n---\n# D\n",
		"releases/e.md": "---\nbase: &base {version: 5.50}\n<<: [*base, {version: 5.5}]\n---\n# E\n",
		"two.md":        "---\nrank: 2.0\n---\n# Two\n",
		"big.md":        "---\nsize: 184467440737095516161\n---\n# Big\n",
	}
	queries := []struct{ query, want string }{
		{`{ release(filters: [{field: "version", value: "1.10"}]) { path version tested build weight count } }`, `{"release":[{"path":"releases/a.md","version":"1.10","tested":["1.10","1.1","1.1","2.0","1e3","7","3.0"],"build":"4.50","weight":1.5,"count":2}]}`},
		{`{ release(filters: [{field: "version", value: "1.1"}]) { path version } }`, `{"release":[{"path":"releases/b.md","version":"1.1"}]}`},
		{`{ release(filters: [{field: "tested", value: "2.0"}]) { path } }`, `{"release":[{"path":"releases/a.md"}]}`},
		{`{ release(filters: [{field: "ready", value: "true"}]) { path ready } }`, `{"release":[{"path":"releases/a.md","ready":true}]}`},
		{`{ release(filters: [{field: "build", value: "2.5"}]) { path build } }`, `{"release":[{"path":"releases/c.md","build":"2.5"}]}`},
		{`{ release(filters: [{field: "version", value: "3.30"}]) { path version build } }`, `{"release":[{"path":"releases/d.md","version":"3.30","build":"3.30"}]}`},
		{`{ release(filters: [{field: "version", value: "5.50"}]) { path version } }`, `{"release":[{"path":"releases/e.md","version":"5.50"}]}`},
		{`{ release(filters: [{field: "legacy", value: "1.100"}]) { path old legacy } }`, `{"release":[{"path":"releases/a.md","old":"1.10","legacy":"1.100"}]}`},
		{`{ release(filters: [{field: "serial", value: "008"}]) { serial } }`, `{"release":[{"serial":"008"}]}`},
		{`{ two { path rank } }`, `{"two":[{"path":"two.md","rank":"2.0"}]}`},
		{`{ big { path } }`, `{"big":[{"path":"big.md"}]}`},
	}
	check := func(t *testing.T, env *queryTestEnv, deps Deps, query, want string) {
		t.Helper()
		prepared, errs := Prepare(env.execSchema, query)
		require.Empty(t, errs, query)
		result := Execute(context.Background(), deps, env.schema, prepared)
		got, err := json.Marshal(result.Data)
		require.NoError(t, err)
		require.JSONEq(t, want, string(got), "%s %v", query, result.Errors)
	}

	saved := newCustomQueryTestEnv(t, schema, notes)
	for _, test := range queries {
		check(t, saved, saved.deps(nil), test.query, test.want)
	}
	check(t, saved, saved.deps(nil), `{ groupCounts(type: "Release", by: [{field: "version"}]) { groups { values } } }`,
		`{"groupCounts":{"groups":[{"values":[["1.1"]]},{"values":[["1.10"]]},{"values":[["2.5"]]},{"values":[["3.30"]]},{"values":[["5.50"]]}]}}`)

	// The property filter reads indexed metadata, which holds the number.
	check(t, saved, saved.deps(nil), `{ release(property: {name: "version", value: "1.1"}) { path } }`, `{"release":[{"path":"releases/a.md"},{"path":"releases/b.md"}]}`)

	scope := noderead.NewService(saved.deps(nil).VaultDef, &obsidian.Note{}, saved.store, saved.schema).NewScope(noderead.ScopeOptions{})
	records, err := scope.Hydrate(context.Background(), noteRefsForPaths([]string{"releases/a.md"}), noderead.HydrateOptions{Profile: noderead.HydrateSummary})
	require.NoError(t, err)
	require.Equal(t, []string{"4.50"}, scope.FieldValues(records[0], "build"))
	mixed := scope.FieldValues(records[0], "mixed")
	require.Equal(t, []string{"1.10", "4.50"}, []string{mixed[0], mixed[2]})

	empty := make(map[string]string, len(notes))
	for path := range notes {
		empty[path] = "# Before\n"
	}
	staged := newCustomQueryTestEnv(t, schema, empty)
	deps := staged.deps(nil)
	deps.ReadOverlay = &ReadOverlay{SourceFormat: "markdown", UpdatedContentByPath: notes, Status: "dirty"}
	for _, test := range queries {
		check(t, staged, deps, test.query, test.want)
	}
}
