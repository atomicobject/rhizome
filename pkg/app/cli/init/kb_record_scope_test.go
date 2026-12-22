package init

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The assertion and source pages read one record's scope instead of every claim. This runs the
// queries they send against an installed vault and holds them to what the scoped assembly relies
// on: the opened claim arrives as the whole-claim read gave it, frontmatter connections are found
// from the index alone, and the index's link edges name slug-linking claims and citing artifacts
// but never a claim that names the record by KB id (hence the lexical read) or in frontmatter.
func TestKbRecordScopeQueriesReadOneRecordsScope(t *testing.T) {
	t.Parallel()
	node := starterNode(t, 22)
	module, err := filepath.Abs("templates/starters/kb/module/views/knowledge/lib/record-scope.ts")
	require.NoError(t, err)
	script := `const m = await import((await import("node:url")).pathToFileURL(process.argv[1]).href);
process.stdout.write(JSON.stringify({
  evidence: m.ASSERTION_EVIDENCE_QUERY, inventory: m.SOURCE_INVENTORY_QUERY, frontmatter: m.FRONTMATTER_QUERY, registry: m.CONFLICT_REGISTRY_QUERY,
  neighbor: m.NEIGHBOR_SELECTION, contested: m.CONTESTED_SELECTION, citers: m.SOURCE_CITERS_QUERY,
  citer: m.CITER_SELECTION, source: m.SOURCE_SELECTION, fields: m.FRONTMATTER_FIELDS,
  declarers: m.declarersQuery([{ path: "assertions/target.md", kbId: "a-000000003001" }, { path: "assertions/odd#name.md" }], true),
}));`
	out, err := exec.Command(node, "--experimental-strip-types", "--input-type=module", "-e", script, module).Output()
	require.NoError(t, err)
	var text struct {
		Evidence, Inventory, Frontmatter, Registry, Neighbor, Contested, Citers, Citer, Source, Declarers string
		Fields                                                                                            []string
	}
	require.NoError(t, json.Unmarshal(out, &text))
	// The views send `$ref` as a variable; this harness takes query text alone.
	inline := func(query, ref string) string {
		return strings.NewReplacer("($ref: String!)", "", "$ref", strconv.Quote(ref)).Replace(query)
	}

	root := installStandaloneKbVault(t)
	claim := func(slug, id, frontmatter, body string) {
		writeTestFile(t, root, "assertions/"+slug+".md",
			"---\nid: "+id+"\ntype: assertion\nheadline: "+slug+"\nkind: fact\nstatus: active\n"+frontmatter+"---\n\n"+body)
	}
	claim("target", "a-000000003001", "provenance:\n  source: s-000000000002\n  locator: \"L1-L2\"\nconnections:\n  supersedes: [older]\n",
		"The target claim.\n\n## Sources\n\n- [[interview]]\n\n## Connections\n\n- supports:: [[by-slug]]\n- contradicts:: [[a-000000003003]]\n")
	claim("by-slug", "a-000000003002", "", "By slug.\n\n## Connections\n\n- supports:: [[target]]\n")
	claim("by-id", "a-000000003003", "", "By id.\n\n## Connections\n\n- contradicts:: [[a-000000003001]]\n")
	claim("frontmatter-only", "a-000000003004", "connections:\n  supports: [a-000000003001]\n  superseded-by: [target]\n", "Frontmatter only.\n")
	claim("older", "a-000000003005", "", "Older.\n")
	claim("contested", "a-000000003006", "", "The contested text.\n")
	claim("odd#name", "a-000000003007", "", "A path that holds a fragment separator.\n")
	claim("unrelated", "a-000000003009", "", "Nothing here.\n")
	writeTestFile(t, root, "sources/interviews/interview.md", "---\nid: s-000000000001\ntype: source\nname: Interview\n---\n\nInterview body.\n")
	writeTestFile(t, root, "sources/interviews/origin.md", "---\nid: s-000000000002\ntype: source\nname: Origin\n---\n\nOrigin line one.\nOrigin line two.\n")
	writeTestFile(t, root, "artifacts/plan.md", "---\nid: art-1\ntype: artifact\nsupported_by: [target]\n---\n\nPlan.\n")
	writeTestFile(t, root, "artifacts/brief.md", "---\nid: art-2\ntype: artifact\n---\n\nBrief mentions [[target]].\n")
	writeTestFile(t, root, ".kb/curation/_conflicts.md",
		"---\ntype: registry\nslug: conflicts\n---\n\n# Conflict Registry\n\n## Entries\n\n### cf-001: target vs contested\n\n- **Assertions**: [[target]], [[contested]]\n- **State**: open\n")
	v := openSiteVault(t, root)

	bullets := func(row map[string]any) []map[string]any {
		return aoRows(aoMap(aoMap(row["connectionsSection"])["workspace"])["fields"])
	}

	t.Run("the opened claim and its sources, as the whole-claim read gave them", func(t *testing.T) {
		data, _ := v.query(inline(text.Evidence, "assertions/target.md"))
		require.NotContains(t, data, "source", "one claim's read carries no whole-KB inventory")
		opened := aoMap(data["node"])
		whole, _ := v.query(`{ assertion(first: 5000) { path kbId content provenanceSource provenanceLocator ` + strings.Join(text.Fields, " ") +
			` connectionsSection { workspace { fields { name values } } } } }`)
		before := siteByPath(whole["assertion"])["assertions/target.md"]
		for _, field := range append([]string{"kbId", "content", "provenanceSource", "provenanceLocator"}, text.Fields...) {
			require.Equal(t, before[field], opened[field], field)
		}
		require.Equal(t, "s-000000000002", opened["provenanceSource"])
		require.Equal(t, []any{"older"}, opened["frontmatterSupersedes"])
		require.Equal(t, bullets(before), bullets(opened))
		require.Contains(t, fmt.Sprint(bullets(opened)), "[[a-000000003003]]", "a bullet keeps its authored KB id")

		citations := aoRows(aoMap(opened["sourcesSection"])["citations"])
		require.Len(t, citations, 1)
		cited := aoRows(citations[0]["sources"])
		require.Len(t, cited, 1)
		require.Equal(t, "sources/interviews/interview.md", cited[0]["path"])
		require.Contains(t, cited[0]["content"], "Interview body.", "the cited source's text arrives with the claim")
		// The origin is named by ID only: the inventory resolves it and one node read fetches its text.
		sources, coverage := v.query(text.Inventory)
		requireComplete(t, coverage, "source")
		inventory := siteByPath(sources["source"])
		require.Len(t, inventory, 2)
		require.Equal(t, "s-000000000002", inventory["sources/interviews/origin.md"]["kbId"])
		require.NotContains(t, inventory["sources/interviews/origin.md"], "content")
		origin, _ := v.query(`{ nodes(refs: ["sources/interviews/origin.md"], first: 1) { items { node { ` + text.Source + ` } error { code } } } }`)
		require.Contains(t, aoMap(aoRows(aoMap(origin["nodes"])["items"])[0]["node"])["content"], "Origin line one.")

		odd, _ := v.query(inline(text.Evidence, `{"notePath":"assertions/odd#name.md","kind":"NOTE"}`))
		require.Equal(t, "assertions/odd#name.md", aoMap(odd["node"])["path"])
		other, _ := v.query(inline(text.Evidence, "sources/interviews/origin.md"))
		require.Empty(t, aoMap(other["node"]), "a ref that is not an assertion reads as no record")
	})

	t.Run("frontmatter connections come from the index, raw", func(t *testing.T) {
		data, coverage := v.query(text.Frontmatter)
		requireComplete(t, coverage, text.Fields...)
		require.Equal(t, []string{"assertions/frontmatter-only.md"}, sitePaths(data["frontmatterSupports"]))
		require.Equal(t, []any{"a-000000003001"}, siteByPath(data["frontmatterSupports"])["assertions/frontmatter-only.md"]["frontmatterSupports"])
		require.Equal(t, []any{"target"}, siteByPath(data["frontmatterSupersededBy"])["assertions/frontmatter-only.md"]["frontmatterSupersededBy"])
		require.Equal(t, []string{"assertions/target.md"}, sitePaths(data["frontmatterSupersedes"]))
		require.Empty(t, aoRows(data["frontmatterRefines"]))
	})

	t.Run("link edges find slug declarers and citing artifacts, not KB-id or frontmatter declarers", func(t *testing.T) {
		data, _ := v.query(text.Declarers)
		ends := func(list any) []string {
			var out []string
			for _, edge := range aoRows(aoMap(list)["edges"]) {
				out = append(out, aoString(aoMap(edge["target"])["notePath"]))
			}
			return out
		}
		linking := ends(aoMap(data["l0"])["linking"])
		require.Contains(t, linking, "assertions/by-slug.md")
		require.NotContains(t, linking, "assertions/by-id.md")
		require.NotContains(t, linking, "assertions/frontmatter-only.md")
		require.Equal(t, false, aoMap(aoMap(data["l0"])["linking"])["truncated"])
		require.ElementsMatch(t, []string{"artifacts/plan.md", "artifacts/brief.md"}, ends(aoMap(data["l0"])["citing"]))
		require.Contains(t, data, "k0", "the KB-id read is sent with the link read")
		require.NotNil(t, data["l1"], "a path with a fragment separator still names its note")
		require.NotContains(t, data, "k1", "a record without a KB id sends no lexical read")
	})

	t.Run("declarers and citing artifacts are read without bodies, the conflict pair with one", func(t *testing.T) {
		refs := `["assertions/by-id.md", "artifacts/plan.md", "artifacts/brief.md"]`
		batch, _ := v.query(`{ nodes(refs: ` + refs + `, first: 3) { items { node { ` + text.Neighbor + ` } error { code } } } }`)
		rows := map[string]map[string]any{}
		for _, item := range aoRows(aoMap(batch["nodes"])["items"]) {
			require.Nil(t, item["error"])
			row := aoMap(item["node"])
			rows[aoString(row["path"])] = row
		}
		require.Contains(t, fmt.Sprint(bullets(rows["assertions/by-id.md"])), "[[a-000000003001]]")
		require.NotContains(t, rows["assertions/by-id.md"], "content")
		require.Equal(t, []string{"assertions/target.md"}, sitePaths(rows["artifacts/plan.md"]["supportedBy"]))
		require.Equal(t, []string{"assertions/target.md"}, sitePaths(rows["artifacts/brief.md"]["additionalAssertionReferences"]))

		registry, coverage := v.query(text.Registry)
		requireComplete(t, coverage, "conflictRegistry")
		entries := aoRows(aoMap(aoRows(aoMap(aoRows(registry["conflictRegistry"])[0])["groups"])[0])["entries"])
		require.Len(t, entries, 1)
		require.Contains(t, fmt.Sprint(entries[0]["fields"]), "[[target]], [[contested]]")
		pair, _ := v.query(`{ nodes(refs: ["assertions/contested.md"], first: 1) { items { node { ` + text.Contested + ` } } } }`)
		require.Contains(t, aoMap(aoRows(aoMap(pair["nodes"])["items"])[0]["node"])["content"], "The contested text.")
	})

	t.Run("a source's linking assertions carry their citations", func(t *testing.T) {
		data, _ := v.query(inline(text.Citers, "sources/interviews/interview.md"))
		linking := siteByPath(aoMap(data["node"])["linkingAssertions"])
		require.Len(t, linking, 1)
		citations := aoRows(aoMap(linking["assertions/target.md"]["sourcesSection"])["citations"])
		require.Equal(t, "sources/interviews/interview.md", aoRows(citations[0]["sources"])[0]["path"])
		require.Equal(t, "L1-L2", linking["assertions/target.md"]["provenanceLocator"])
		// A claim that names the source in provenance alone links nothing; the orientation query
		// finds it and one node read confirms it.
		origin, _ := v.query(inline(text.Citers, "sources/interviews/origin.md"))
		require.Empty(t, aoRows(aoMap(origin["node"])["linkingAssertions"]))
		read, _ := v.query(`{ nodes(refs: ["assertions/target.md"], first: 1) { items { node { ` + text.Citer + ` } } } }`)
		require.Equal(t, "s-000000000002", aoMap(aoRows(aoMap(read["nodes"])["items"])[0]["node"])["provenanceSource"])
	})
}
