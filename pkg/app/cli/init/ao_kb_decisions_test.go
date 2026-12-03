package init

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// The booking fixture's question claims, read with the claim fields Decisions and System select
// and settled by the starter's own classifier, so a superseded, answered, or withdrawn question
// reads the same from the real schema as the views show it.
func TestAOKBDecisionsSettleQuestionsFromEveryDeclaration(t *testing.T) {
	node, err := exec.LookPath("node")
	if err == nil {
		err = requireNode22(node)
	}
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("CI must provide Node 22 or later for the ao-kb decisions module: %v", err)
		}
		t.Skipf("the ao-kb decisions module needs Node 22 or later: %v", err)
	}
	module, err := filepath.Abs("templates/starters/ao-kb/module/views/knowledge/lib/decisions.ts")
	require.NoError(t, err)
	load := `const d = await import((await import("node:url")).pathToFileURL(process.argv[1]).href);`
	run := func(script string, input []byte) []byte {
		cmd := exec.Command(node, "--experimental-strip-types", "--input-type=module", "-e", load+script, module)
		// Indexed fixture data can exceed Windows' process command-line limit.
		cmd.Stdin = bytes.NewReader(input)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		require.NoError(t, err, "%s", stderr.String())
		return out
	}
	fields := string(run(`process.stdout.write(d.SETTLING_FIELDS);`, nil))

	root := installAOKBFixture(t)
	writeTestFile(t, root, "assertions/synthetic-addressed-question.md", `---
type: assertion
id: a-000000001001
headline: Synthetic addressed question
kind: question
status: active
connections:
  addressed-by: [video-visits-approved]
---

A question answered by a frontmatter connection.
`)
	writeTestFile(t, root, "assertions/synthetic-superseded-question.md", `---
type: assertion
id: a-000000001002
headline: Synthetic superseded question
kind: question
status: superseded
---

A question marked superseded by status alone.
`)
	v := openSiteVault(t, root)
	data, coverage := v.query(`{ assertion(first: 5000) { path kind status ` + fields + ` } }`)
	requireComplete(t, coverage, "assertion")
	claims, err := json.Marshal(data["assertion"])
	require.NoError(t, err)
	out := run(`
const claims = JSON.parse((await import("node:fs")).readFileSync(0, "utf8"));
const settled = d.settledBy(claims);
const questions = {};
for (const c of claims) {
  if (c.kind !== "question") continue;
  const s = d.settlement(settled, c.path);
  questions[c.path] = { ...s, open: d.openQuestion({ kind: c.kind, status: c.status ?? undefined, ...s }) };
}
console.log(JSON.stringify(questions));`, claims)
	var questions map[string]struct {
		Resolved, Superseded, Open bool
		ResolvedBy, SupersededBy   []string
	}
	require.NoError(t, json.Unmarshal(out, &questions), "%s", out)
	require.Len(t, questions, 7, "the fixture's question claims including two synthetic cases")
	addressed := questions["assertions/synthetic-addressed-question.md"]
	require.Equal(t, []string{"video-visits-approved"}, addressed.ResolvedBy)
	require.False(t, addressed.Open)
	require.False(t, questions["assertions/synthetic-superseded-question.md"].Open)

	old := questions["assertions/eligibility-question-old.md"]
	require.Equal(t, []string{"eligibility-question-specific"}, old.SupersededBy, "the newer question's supersedes:: bullet replaces the old one")
	require.True(t, old.Superseded)
	require.False(t, old.Open, "a superseded question is not open")

	video := questions["assertions/same-day-video-question.md"]
	require.Equal(t, []string{"video-visits-approved"}, video.ResolvedBy)
	require.True(t, video.Resolved)
	require.False(t, video.Open)

	withdrawn := questions["assertions/guardian-question-withdrawn.md"]
	require.False(t, withdrawn.Resolved || withdrawn.Superseded, "withdrawal is a status, not an answer")
	require.False(t, withdrawn.Open, "a retracted question is not open")

	for _, slug := range []string{"eligibility-question-specific", "no-sources-eligibility-check"} {
		q := questions["assertions/"+slug+".md"]
		require.True(t, q.Open, slug)
		require.False(t, q.Resolved || q.Superseded, slug)
	}
}
