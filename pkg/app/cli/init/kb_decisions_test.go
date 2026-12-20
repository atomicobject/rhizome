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

// Decisions reads every claim from the index and opens only the notes the index says have a
// Connections section. The two reads together must give its settlement classifier what one
// whole-claim read gives it: the same ids, frontmatter connections, and authored bullets.
func TestKbDecisionsSplitClaimReadMatchesTheWholeClaimRead(t *testing.T) {
	t.Parallel()
	node := starterNode(t, 22)
	module, err := filepath.Abs("templates/starters/kb/module/views/knowledge/lib/decisions.ts")
	require.NoError(t, err)
	script := `const d = await import((await import("node:url")).pathToFileURL(process.argv[1]).href); process.stdout.write(d.SETTLING_FIELDS);`
	out, err := exec.Command(node, "--experimental-strip-types", "--input-type=module", "-e", script, module).Output()
	require.NoError(t, err)
	fields := string(out)

	root := installStandaloneKbVault(t)
	claim := func(slug, id, frontmatter, body string) {
		writeTestFile(t, root, "assertions/"+slug+".md",
			"---\nid: "+id+"\ntype: assertion\nheadline: "+slug+"\nkind: question\nstatus: active\n"+frontmatter+"---\n\n"+body)
	}
	claim("plain-question", "a-000000002001", "", "A question nothing settles.\n")
	claim("answered-by-id", "a-000000002002", "", "A question a decision answers by KB id.\n")
	claim("answer", "a-000000002003", "",
		"The answer.\n\n## Connections\n\n- resolves:: [[a-000000002002]]\n- supersedes:: [[plain-question]]\n")
	claim("frontmatter-only", "a-000000002004", "connections:\n  addressed-by: [answer]\n", "Settled in frontmatter.\n")
	claim("empty-section", "a-000000002005", "", "A heading with no bullets.\n\n## Connections\n\n## Sources\n")
	claim("unknown#bullet", "a-000000002006", "",
		"Undeclared and dangling bullets.\n\n## Connections\n\n- teleports-to:: [[answer]]\n- resolves:: [[a-999999999999]]\n")

	v := openSiteVault(t, root)
	whole, coverage := v.query(`{ assertion(first: 5000) { path ` + fields + ` } }`)
	requireComplete(t, coverage, "assertion")
	indexed, coverage := v.query(`{ assertion(first: 5000) { path kbId frontmatter connections: connectionsSection { notePath } } }`)
	requireComplete(t, coverage, "assertion")

	var refs []string
	for path, row := range siteByPath(indexed["assertion"]) {
		if row["connections"] != nil {
			refs = append(refs, path)
		}
	}
	require.ElementsMatch(t, []string{"assertions/answer.md", "assertions/empty-section.md", "assertions/unknown#bullet.md"}, refs)
	for i, path := range refs {
		if strings.Contains(path, "#") {
			ref, err := json.Marshal(map[string]string{"notePath": path, "kind": "NOTE"})
			require.NoError(t, err)
			refs[i] = string(ref)
		}
	}
	quoted, err := json.Marshal(refs)
	require.NoError(t, err)
	batch, _ := v.query(fmt.Sprintf(`{ nodes(refs: %s, first: %d) { items { node { ... on Assertion { path %s } } error { code } } } }`, quoted, len(refs), fields))
	sections := map[string]map[string]any{}
	for _, item := range aoRows(aoMap(batch["nodes"])["items"]) {
		require.Nil(t, item["error"])
		row := aoMap(item["node"])
		sections[aoString(row["path"])] = row
	}
	require.Len(t, sections, len(refs))

	bullets := func(row map[string]any) []map[string]any {
		return aoRows(aoMap(aoMap(row["connectionsSection"])["workspace"])["fields"])
	}
	split := siteByPath(indexed["assertion"])
	rows := siteByPath(whole["assertion"])
	require.Len(t, rows, 6)
	for path, row := range rows {
		read := split[path]
		if section, ok := sections[path]; ok {
			read = section
		}
		require.Equal(t, row["kbId"], read["kbId"], path)
		require.Equal(t, row["frontmatter"], read["frontmatter"], path)
		require.Equal(t, bullets(row), bullets(read), path)
	}
	require.Contains(t, fmt.Sprint(bullets(sections["assertions/answer.md"])), "a-000000002002", "the bullet keeps its authored KB id")
	require.Empty(t, bullets(split["assertions/frontmatter-only.md"]))
	require.Contains(t, fmt.Sprint(rows["assertions/frontmatter-only.md"]["frontmatter"]), "addressed-by")
}
