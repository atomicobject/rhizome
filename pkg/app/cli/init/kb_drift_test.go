package init

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Curation's drift read selects indexed fields for every record and opens only the claims the
// index says have a Connections or Sources section. It must give the drift groups what the whole-KB evidence
// read gave them, without carrying a claim or source body.
func TestKbDriftReadMatchesTheWholeEvidenceReadWithoutBodies(t *testing.T) {
	t.Parallel()
	node := starterNode(t, 22)
	module, err := filepath.Abs("templates/starters/kb/module/views/knowledge/lib/drift.ts")
	require.NoError(t, err)
	script := `const d = await import((await import("node:url")).pathToFileURL(process.argv[1]).href); process.stdout.write(JSON.stringify({query: d.DRIFT_QUERY, sections: d.DRIFT_SECTIONS}));`
	out, err := exec.Command(node, "--experimental-strip-types", "--input-type=module", "-e", script, module).Output()
	require.NoError(t, err)
	var drift struct{ Query, Sections string }
	require.NoError(t, json.Unmarshal(out, &drift))

	const body = "BODY-MARKER "
	root := installStandaloneKbVault(t)
	claim := func(slug, id, frontmatter, rest string) {
		writeTestFile(t, root, "assertions/"+slug+".md",
			"---\nid: "+id+"\ntype: assertion\nheadline: "+slug+"\nkind: constraint\nstatus: active\n"+frontmatter+"---\n\n"+
				strings.Repeat(body, 40)+"\n\n"+rest)
	}
	claim("current", "a-000000003001", "updatedAt: 2026-12-10\nprovenance:\n  source: s-000000003001\n",
		"## Connections\n\n- supersedes:: [[a-000000003002]]\n- supports:: [[a-999999999999]]\n\n## Sources\n\n- [[interview]]\n")
	claim("replaced", "a-000000003002", "validUntil: 2026-01-01\nconnections:\n  resolves: [a-000000003001]\n", "## Sources\n\n- [[interview]]\n- [[gone]]\n")
	claim("unsourced", "a-000000003003", "", "No Sources section.\n")
	claim("empty-section", "a-000000003004", "", "## Connections\n\n## Sources\n\n- [[interview]]\n")
	writeTestFile(t, root, "sources/interview.md", "---\nid: s-000000003001\ntype: source\n---\n\n"+strings.Repeat(body, 400)+"\n")
	writeTestFile(t, root, "concepts/orders.md", "---\nid: c-000000003001\ntype: concept\n---\n\nOrders.\n")
	writeTestFile(t, root, "artifacts/plan.md",
		"---\nid: art-3001\nname: Plan\ngraphSyncedAt: 2026-06-01\nsupported_by: [current]\n---\n\nRests on [[replaced]], [[orders]] and [[interview]].\n")

	v := openSiteVault(t, root)
	read, coverage := v.query(drift.Query)
	requireComplete(t, coverage, "assertion", "source", "concept", "artifact")
	const ref = "ref { notePath kind fragment nodeId typeName structuralFingerprint: structural }"
	whole, coverage := v.query(`{
		assertion(first: 5000) { ` + ref + ` path kbId title headline content status validUntil updatedAt provenanceSource
			frontmatterSupports frontmatterRefines frontmatterDependsOn frontmatterContradicts frontmatterSupersedes
			frontmatterResolves frontmatterRelatesTo frontmatterCorroboratedBy frontmatterSupportedBy frontmatterSupersededBy frontmatterResolvedBy
			sourcesSection { citations { recordedLink sources { path } } }
			connectionsSection { workspace { fields { name values } } } }
		source(first: 5000) { path kbId content }
		concept(first: 5000) { path kbId }
		artifact(first: 5000) { ` + ref + ` path kbId title headline name graphSyncedAt
			supportedBy { path } additionalAssertionReferences { path } conceptReferences { path }
			sourceReferences { path } artifactReferences { path } }
	}`)
	requireComplete(t, coverage, "assertion", "source", "concept", "artifact")

	var refs []string
	for path, row := range siteByPath(read["assertion"]) {
		if row["connections"] != nil || row["sources"] != nil {
			refs = append(refs, path)
		}
	}
	require.ElementsMatch(t, []string{"assertions/current.md", "assertions/empty-section.md", "assertions/replaced.md"}, refs)
	quoted, err := json.Marshal(refs)
	require.NoError(t, err)
	batch, _ := v.query(fmt.Sprintf(`{ nodes(refs: %s, first: %d) { items { node { %s } error { code } } } }`, quoted, len(refs), drift.Sections))
	sections := map[string]map[string]any{}
	for _, item := range aoRows(aoMap(batch["nodes"])["items"]) {
		require.Nil(t, item["error"])
		row := aoMap(item["node"])
		sections[aoString(row["path"])] = row
	}
	require.Len(t, sections, len(refs))

	bullets := func(section any) []map[string]any {
		return aoRows(aoMap(aoMap(section)["workspace"])["fields"])
	}
	narrow := siteByPath(read["assertion"])
	claims := siteByPath(whole["assertion"])
	require.Len(t, claims, 4)
	for path, row := range claims {
		got := narrow[path]
		for field, value := range row {
			switch field {
			case "content":
				require.NotContains(t, got, field, path)
			case "connectionsSection":
				require.Equal(t, bullets(value), bullets(sections[path]["connectionsSection"]), path)
			case "sourcesSection":
				require.Equal(t, aoRows(aoMap(value)["citations"]), aoRows(aoMap(sections[path][field])["citations"]), path)
			default:
				require.Equal(t, value, got[field], path+" "+field)
			}
		}
	}
	require.Contains(t, fmt.Sprint(bullets(sections["assertions/current.md"]["connectionsSection"])), "a-999999999999", "an unresolved bullet keeps its authored KB id")
	require.Equal(t, []any{"a-000000003001"}, narrow["assertions/replaced.md"]["frontmatterResolves"])
	require.Empty(t, aoRows(aoMap(sections["assertions/unsourced.md"]["sourcesSection"])["citations"]))
	for _, root := range []string{"concept", "artifact"} {
		require.Equal(t, whole[root], read[root], root)
	}
	require.Equal(t, sitePaths(whole["source"]), sitePaths(read["source"]))
	plan := siteByPath(read["artifact"])["artifacts/plan.md"]
	require.Equal(t, []string{"assertions/current.md"}, sitePaths(plan["supportedBy"]))
	require.Equal(t, []string{"assertions/replaced.md"}, sitePaths(plan["additionalAssertionReferences"]))

	narrowBytes, err := json.Marshal([]any{read, batch})
	require.NoError(t, err)
	wholeBytes, err := json.Marshal(whole)
	require.NoError(t, err)
	require.NotContains(t, string(narrowBytes), strings.TrimSpace(body), "the drift read carries no body")
	require.Contains(t, string(wholeBytes), strings.TrimSpace(body))
	t.Logf("drift read %d bytes; the same roots with bodies %d bytes", len(narrowBytes), len(wholeBytes))
}
