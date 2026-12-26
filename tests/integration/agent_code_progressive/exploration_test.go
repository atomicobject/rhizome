//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/tests/integration/internal/fixture"
	"github.com/stretchr/testify/require"
)

// Execute the installed skill's actual queries on a graph unknown to the starter.
// The reverse field has a different name from the authored link.
func TestInstalledGraphExploration(t *testing.T) {
	t.Parallel()
	nodePathOrSkip(t)
	binary, root := buildProgressiveBinary(t), t.TempDir()
	t.Cleanup(func() { fixture.StopRuntime(t, root) })
	run := func(args ...string) string {
		t.Helper()
		result := runProgressiveCommand(t, binary, root, args...)
		require.NoError(t, result.err, "%s\n%s", result.stdout, result.stderr)
		return result.stdout
	}
	run("init", "--workflow", "none", "--agents", "shared", "--search", "off", "--json")
	write := func(path, body string) {
		t.Helper()
		full := filepath.Join(root, path)
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0755))
		require.NoError(t, os.WriteFile(full, []byte(body), 0644))
	}
	write(".rhizome/ontology/dispatch.graphql", `
type ShippingRelease @node(paths: ["approvals/*.md"]) {
  name: String!
  outgoing: [Dispatch!] @reverse(field: "approval")
}
type Dispatch @node(paths: ["shipments/*.md"]) {
  name: String!
  approval: [ShippingRelease!] @link(source: "approval")
}`)
	write("approvals/release.md", "---\ntype: ShippingRelease\nname: QA\n---\n# QA\n")
	write("shipments/kite.md", "---\ntype: Dispatch\nname: Kite\napproval: [\"approvals/release.md\"]\n---\n# Kite\n")
	write(".rhizome/ontology/feature.graphql", `
type Feature @node(locator: EMBEDDED)
 @source(shape: RECORD, paths: ["features.yaml"], select: "features[]", key: {field: "id"}, title: ["name", "id"], space: "test", logicalKind: "feature") {
  code: ID @field(path: "id")
  name: String @field(path: "name")
  cites: [Feature!] @field(path: "cites") @references(to: ["Feature"], mode: STRICT, values: ELEMENTS, edge: {name: "cites", direction: OUTBOUND})
  supersedes: [Feature!] @field(path: "supersedes") @references(to: ["Feature"], mode: STRICT, values: ELEMENTS, edge: {name: "supersedes", direction: OUTBOUND})
}`)
	var records strings.Builder
	records.WriteString("features:\n  - {id: F06, name: Original}\n  - {id: F07, name: Other}\n  - {id: F08, name: Correction, supersedes: [F06]}\n")
	for i := range 40 {
		fmt.Fprintf(&records, "  - {id: C%d, name: Source%d, cites: [F06]}\n", i, i)
	}
	write("features.yaml", records.String())
	run("index")
	doc := string(mustReadFile(t, filepath.Join(root, ".agents/skills/rhizome/references/code-mode.md")))
	query := func(name string) string {
		t.Helper()
		_, block, found := strings.Cut(doc, "```graphql\nquery "+name)
		require.True(t, found, name)
		body, _, found := strings.Cut(block, "\n```")
		require.True(t, found)
		return "query " + name + body
	}
	overview := run("agent", "ontology-query-schema", "--map", "--about", "release")
	require.Contains(t, overview, "ShippingRelease")
	require.Contains(t, overview, "outgoing")
	require.NotContains(t, overview, "Kite")
	program := fmt.Sprintf(`
const m = await rzm.ontologyQuerySchema({map:true, about:"release"})
const explore = await rzm.ontologyQuery({query:%q, variables:{ref:"approvals/release.md"}})
const explain = await rzm.ontologyQuery({query:%q, variables:{type:"ShippingRelease"}})
for (const q of [m, explore, explain]) {
  if (!q.ok || q.payload.errors?.length) throw Error(JSON.stringify(q))
}
return {map:m.payload, links:explore.payload.data.node.neighborhood,
  execution:explain.payload.data.ontology.queryPlan.execution}
`, query("Explore"), query("Explain"))
	var result struct {
		OK     bool
		Result struct {
			Map, Links json.RawMessage
			Execution  string
		}
	}
	output := run("agent", "code", "execute", "--inline", "--code", program)
	require.NoError(t, json.Unmarshal([]byte(output), &result))
	require.True(t, result.OK, output)
	require.JSONEq(t, overview, string(result.Result.Map))
	require.NotEmpty(t, result.Result.Execution)
	require.JSONEq(t, `{"truncated":false,"groups":[{"direction":"INBOUND","relation":"approval","targetType":"Dispatch","structural":true,"count":1,"sample":{"ref":"shipments/kite.md"}}]}`, string(result.Result.Links))

	// The map's generated lookup must resolve a record, not its shared file.
	// An ordinary first page of twelve would hide the single correction.
	exact := fmt.Sprintf(`
const schema = await rzm.ontologyQuerySchema({map:true, type:"Feature"})
const {lookup} = schema.payload.map.types[0]
const result = await rzm.ontologyQuery({query:lookup, variables:{key:"F06"}})
const rows = result.payload?.data?.feature
if (rows?.length!==1 || rows[0].code!=="F06") throw Error(JSON.stringify(result))
const graph=await rzm.ontologyQuery({query:%q, variables:{ref:rows[0].ref.ref}})
if(!graph.ok || graph.payload.errors?.length) throw Error(JSON.stringify(graph))
return graph.payload.data.node.neighborhood
`, query("Explore"))
	output = run("agent", "code", "execute", "--inline", "--code", exact)
	var coverage struct {
		Result struct {
			Truncated bool
			Groups    []struct {
				Relation string
				Count    int
			}
		}
	}
	require.NoError(t, json.Unmarshal([]byte(output), &coverage))
	require.False(t, coverage.Result.Truncated)
	counts := map[string]int{}
	for _, group := range coverage.Result.Groups {
		counts[group.Relation] += group.Count
	}
	require.Equal(t, 40, counts["cites"], output)
	require.Equal(t, 1, counts["supersedes"], output)

	// An innocent filter of null results must not erase an unresolved input.
	projected := run("agent", "code", "execute", "--code", `
const r=await rzm.ontologyQuery({query:'{ nodes(refs:["approvals/release.md","absent.md"]) { items { node { __typename } } } }'})
return r.payload.data.nodes.items.filter(x=>x.node).length
`)
	require.Contains(t, projected, `"result":1`)
	require.Contains(t, projected, "unresolved_ref")
	require.NotContains(t, projected, "absent.md")

	// A teammate adds a previously unknown kind of evidence about the
	// dependency. The same installed program must be able to reopen it.
	details := string(mustReadFile(t, filepath.Join(root, ".agents/skills/rhizome/references/code-mode-details.md")))
	_, after, found := strings.Cut(details, "## Revisit a team's working conclusion")
	require.True(t, found)
	_, block, found := strings.Cut(after, "```js\n")
	require.True(t, found)
	recheck, _, found := strings.Cut(block, "\n```")
	require.True(t, found)
	inspect := func() string {
		t.Helper()
		return run("agent", "code", "execute", "--inline", "--input", `{"refs":["shipments/kite.md"]}`, "--code", recheck)
	}
	before := inspect()
	require.Contains(t, before, "approvals/release.md")
	require.NotContains(t, before, "Restriction")
	write(".rhizome/ontology/restriction.graphql", `
type Restriction @node(paths:["legal/*.md"]) {
  blocks: [Note!] @link(source:"blocks")
}`)
	write("legal/hold.md", "---\ntype: Restriction\nblocks: [\"approvals/release.md\"]\n---\n# Hold\n")
	run("index")
	afterChange := inspect()
	require.Contains(t, afterChange, `"targetType":"Restriction"`, afterChange)
	require.Contains(t, afterChange, "legal/hold.md")
	require.Contains(t, afterChange, `"skipped":0`)

	// The new link targets any note. A teammate starting from the concrete
	// release type must be able to discover the route seen in the live graph.
	routes := run("agent", "code", "execute", "--inline", "--code", `
const schema = await rzm.ontologyQuerySchema({map:true, type:"ShippingRelease"})
return schema.payload.map.types[0].inbound
  .filter(r => r.source === "Restriction").map(r => r.viaField)
`)
	var discovery struct{ Result []string }
	require.NoError(t, json.Unmarshal([]byte(routes), &discovery))
	require.Equal(t, []string{"blocks"}, discovery.Result, routes)
}
