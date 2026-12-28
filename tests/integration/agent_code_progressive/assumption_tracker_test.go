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

func TestInstalledAssumptionTracker(t *testing.T) {
	t.Parallel()
	nodePathOrSkip(t)
	binary, root := buildProgressiveBinary(t), t.TempDir()
	t.Cleanup(func() { fixture.StopRuntime(t, root) })
	run := func(args ...string) string {
		t.Helper()
		r := runProgressiveCommand(t, binary, root, args...)
		require.NoError(t, r.err, "%s\n%s", r.stdout, r.stderr)
		return r.stdout
	}
	run("init", "--workflow", "none", "--addons", "legacy-assessment", "--agents", "shared", "--search", "off", "--json")
	write := func(path, body string) {
		t.Helper()
		require.NoError(t, os.WriteFile(filepath.Join(root, path), []byte(body), 0644))
	}
	require.NoError(t, os.MkdirAll(filepath.Join(root, "people"), 0755))
	write("people/Sam.md", "---\ntype: Person\ndisplay-name: Sam Lee\n---\n# Sam\n")
	write("Billing.md", `- [ ] Confirm refund cutoff #action-item #assumption/business-logic
  assignee:: Sam
  due:: 2027-01-14
- [ ] Confirm invoice key #assumption/schema #action-item
  assignee:: Sam
- [x] Resolved #action-item #assumption/process
  assignee:: Sam
- [ ] Ordinary follow-up #action-item
  assignee:: Sam
  See also #assumption/schema in the handbook.
- [ ] Unknown type #action-item #assumption/other
  assignee:: Sam
- [ ] Longer tag #action-item #assumption/schema-draft
  assignee:: Sam
- [ ] Nested tag #action-item #assumption/process/old
  assignee:: Sam
`)
	var queue strings.Builder
	queue.WriteString("- [ ] Explain `#action-item #assumption/schema` syntax #action-item\n  assignee:: Sam\n")
	queue.WriteString("- [ ] Explain ``a ` #assumption/process example`` #action-item\n  assignee:: Sam\n")
	for i := range 92 {
		fmt.Fprintf(&queue, "- [ ] Follow up %d #action-item\n  assignee:: Sam\n", i)
	}
	write("Queue.md", queue.String())
	write("Shipping.md", "- [ ] Confirm carrier API #assumption/integration #action-item\n  assignee:: Sam\n"+
		"- [ ] Confirm dispatch order #action-item `example #assumption/schema` #assumption/process\n"+
		"  assignee:: Sam\n  Internal detail stays in the note.\n")
	run("index")

	guide := string(mustReadFile(t, filepath.Join(root, ".agents/skills/assumption-tracker/SKILL.md")))
	_, block, found := strings.Cut(guide, "<<'JS'\n")
	require.True(t, found)
	code, _, found := strings.Cut(block, "\n   JS\n")
	require.True(t, found)
	type assumption struct{ Type, Title, Assignee, Due string }
	type report struct {
		Complete, Partial         bool
		RowsRead, AssumptionCount int
		ByNote                    map[string][]assumption
		Errors                    []struct{ Message string }
		Warnings                  []struct{ Code string }
	}
	execute := func(program string) report {
		t.Helper()
		raw := run("agent", "code", "execute", "--code", program)
		require.NotContains(t, raw, "Internal detail")
		var response struct{ Result report }
		require.NoError(t, json.Unmarshal([]byte(raw), &response), raw)
		return response.Result
	}
	got := execute(code)
	require.True(t, got.Complete, "%+v", got)
	require.False(t, got.Partial)
	require.Equal(t, 102, got.RowsRead)
	require.Equal(t, 4, got.AssumptionCount)
	require.Len(t, got.ByNote, 2)
	require.ElementsMatch(t, []assumption{
		{"business-logic", "Confirm refund cutoff", "Sam Lee", "2027-01-14"},
		{"schema", "Confirm invoice key", "Sam Lee", ""},
	}, got.ByNote["Billing.md"])
	require.ElementsMatch(t, []assumption{
		{"integration", "Confirm carrier API", "Sam Lee", ""},
		{"process", "Confirm dispatch order", "Sam Lee", ""},
	}, got.ByNote["Shipping.md"])

	for _, gap := range []string{
		`extensions: undefined`,
		`extensions: { ...page.payload.extensions, warnings: [{ code: "malformed_source" }] }`,
	} {
		partial := execute(`
const client = {
  queryRecipe: args => rzm.queryRecipe(args),
  async ontologyQuery(args) {
    const page = await rzm.ontologyQuery(args);
    return { ...page, payload: { ...page.payload, ` + gap + ` } };
  }
};
return await (async (rzm) => {
` + code + `
})(client);`)
		require.False(t, partial.Complete, gap)
		require.True(t, partial.Partial, gap)
		require.Equal(t, got.ByNote, partial.ByNote, gap)
		if strings.Contains(gap, "malformed_source") {
			require.Len(t, partial.Warnings, 1)
			require.Equal(t, "malformed_source", partial.Warnings[0].Code)
		}
	}

	write("A.md", "- [ ] Unassigned first-page task #action-item\n")
	write("Z.md", "- [ ] Confirm ID format #action-item (#assumption/schema)\n")
	run("index")
	partial := execute(code)
	require.False(t, partial.Complete)
	require.True(t, partial.Partial)
	require.Equal(t, 104, partial.RowsRead, "%+v", partial)
	require.Equal(t, 5, partial.AssumptionCount)
	require.Equal(t, []assumption{{"schema", "Confirm ID format", "", ""}}, partial.ByNote["Z.md"])
	delete(partial.ByNote, "Z.md")
	require.Equal(t, got.ByNote, partial.ByNote)
	require.Len(t, partial.Errors, 2)
	for _, err := range partial.Errors {
		require.Contains(t, err.Message, "ActionItem.assignee")
	}
}
