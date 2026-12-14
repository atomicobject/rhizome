//go:build integration

package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/tests/integration/internal/fixture"
	"github.com/stretchr/testify/require"
)

func TestInstalledKBInquiryTracesEvidence(t *testing.T) {
	node := nodePathOrSkip(t)
	binary, root := buildProgressiveBinary(t), t.TempDir()
	t.Cleanup(func() { fixture.StopRuntime(t, root) })
	run := func(args ...string) string {
		t.Helper()
		r := runProgressiveCommand(t, binary, root, args...)
		require.NoError(t, r.err, "%s\n%s", r.stdout, r.stderr)
		return r.stdout
	}
	run("init", "--workflow", "none", "--addons", "kb", "--agents", "shared", "--search", "off", "--json")
	agents := string(mustReadFile(t, filepath.Join(root, "AGENTS.md")))
	for _, ref := range []string{"references/skill-authoring.md", "references/code-mode.md"} {
		require.Contains(t, agents, ref)
		require.FileExists(t, filepath.Join(root, ".agents/skills/rhizome", ref))
	}
	write := func(path, body string) {
		t.Helper()
		full := filepath.Join(root, path)
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0755))
		require.NoError(t, os.WriteFile(full, []byte(body), 0644))
	}
	write("sources/interview.md", "---\nid: src-1\npath: sources/_raw/interview.txt\n---\nFinance interview\n")
	write("sources/_raw/interview.txt", "Review\nWe received no alert.\n")
	write("sources/second.md", "---\nid: src-2\n---\nSecond report\n")
	write("sources/third.md", "---\nid: src-3\n---\nThird report\n")
	write("assertions/question.md", "---\nid: a-000000002002\n---\nQuestion\n")

	write("model/intake.yaml", `items:
  - {id: F06, kind: step, name: Route failed intake}
  - {id: F07, kind: step, name: Send receipt}
rules:
  - {id: R1, title: Alert Finance, ruleKind: invariant}
claims:
  - {id: unrelated, subjects: [F07], headline: Another alert}
  - id: gap-7
    kind: relation
    predicate: violates
    headline: Missing alert
    subjects: [F06]
    objects: [R1]
    evidence: [interview, second, third]
    provenance: {source: interview, locator: L2}
  - {id: objection, predicate: challenges, subjects: [F07], objects: [gap-7], headline: Alert arrived late}
`)
	run("index")
	guide := string(mustReadFile(t, filepath.Join(root, ".agents/skills/kb/references/inquire.md")))
	example := func(heading string) string {
		t.Helper()
		_, section, found := strings.Cut(guide, "### "+heading)
		require.True(t, found, heading)
		section, _, _ = strings.Cut(section, "\n##")
		_, block, found := strings.Cut(section, "rzm agent code execute <<'JS'\n")
		require.True(t, found, heading)
		body, _, found := strings.Cut(block, "\nJS\n")
		require.True(t, found, heading)
		return run("agent", "code", "execute", "--code", body)
	}

	discovery := example("Discover an unfamiliar topic")
	var survey struct {
		Result []struct {
			Mode    string
			OK      bool
			Rows    struct{ Items []struct{ KbID string } }
			Failure json.RawMessage
		}
	}
	require.NoError(t, json.Unmarshal([]byte(discovery), &survey))
	require.Len(t, survey.Result, 2, discovery)
	exact, topic := survey.Result[0], survey.Result[1]
	require.Equal(t, "exact", exact.Mode)
	require.True(t, exact.OK, discovery)
	require.Len(t, exact.Rows.Items, 1)
	require.Equal(t, "F06", exact.Rows.Items[0].KbID)
	require.Equal(t, "topic", topic.Mode)
	require.False(t, topic.OK)
	require.Contains(t, string(topic.Failure), "embeddings not enabled")

	output := example("Call 1")
	var response struct {
		OK     bool
		Result struct {
			Claims []struct {
				KbID, ProvenanceSource, PassageLocator string
				EvidenceIDs                            []string
				Evidence                               []struct{ Path string }
				Objects                                []struct{ KbID string }
			}
			Incoming []struct {
				KbID       string
				SubjectIDs []string
			}
			Gaps []struct {
				Claim, Field       string
				Returned, Expected int
			}
			Coverage []struct {
				OK         bool
				TypedRoots map[string]struct{ Status string }
			}
		}
	}
	require.NoError(t, json.Unmarshal([]byte(output), &response))
	require.True(t, response.OK, output)
	require.Len(t, response.Result.Claims, 1, output)
	claim := response.Result.Claims[0]
	require.Equal(t, "gap-7", claim.KbID)
	require.Equal(t, "L2", claim.PassageLocator)
	require.Len(t, claim.Evidence, 2)
	require.Equal(t, []string{"interview", "second", "third"}, claim.EvidenceIDs)
	require.Contains(t, []string{claim.Evidence[0].Path, claim.Evidence[1].Path}, "sources/interview.md")
	require.Len(t, response.Result.Gaps, 1)
	gap := response.Result.Gaps[0]
	require.Equal(t, "gap-7", gap.Claim)
	require.Equal(t, "evidence", gap.Field)
	require.Equal(t, 2, gap.Returned)
	require.Equal(t, 3, gap.Expected)
	require.Len(t, claim.Objects, 1)
	require.Equal(t, "R1", claim.Objects[0].KbID)
	require.Len(t, response.Result.Incoming, 1, output)
	require.Equal(t, "objection", response.Result.Incoming[0].KbID)
	require.Equal(t, []string{"F07"}, response.Result.Incoming[0].SubjectIDs)
	require.Len(t, response.Result.Coverage, 2)
	for _, read := range response.Result.Coverage {
		require.True(t, read.OK, output)
	}
	require.Equal(t, "complete", response.Result.Coverage[0].TypedRoots["claims"].Status)
	require.Equal(t, "complete", response.Result.Coverage[1].TypedRoots["incoming"].Status)

	cite := exec.Command(node, ".rhizome/modules/kb/scripts/kb-graph.mjs", "cite", "--source", claim.ProvenanceSource, "--locator", claim.PassageLocator)
	cite.Dir = root
	raw, err := cite.CombinedOutput()
	require.NoError(t, err, "%s", raw)
	var passage struct{ Path, Excerpt string }
	require.NoError(t, json.Unmarshal(raw, &passage))
	require.Equal(t, "sources/_raw/interview.txt", passage.Path)
	require.Equal(t, "We received no alert.", passage.Excerpt)

	t.Run("section preview reads only the bounded sample and keeps authored IDs", func(t *testing.T) {
		scriptGuide := string(mustReadFile(t, filepath.Join(root, ".agents/skills/rhizome/references/skill-scripts.md")))
		_, block, found := strings.Cut(scriptGuide, "<<'JS'\n")
		require.True(t, found)
		code, _, found := strings.Cut(block, "\nJS\n")
		require.True(t, found)
		instrumented := `
const batches = [];
const client = { ontologyQuery(args) {
  batches.push(args.variables?.refs?.length ?? 0);
  return rzm.ontologyQuery(args);
}};
const result = await (async (rzm) => {
` + code + `
})(client);
return { ...result, batches };
`
		check := func(matches int, batches ...int) {
			t.Helper()
			result := run("agent", "code", "execute", "--code", instrumented)
			var preview struct {
				Result struct {
					RowsRead, SectionsOnPage, Omitted int
					Batches                           []int
					Previews                          []struct{ Path, Excerpt string }
				}
			}
			require.NoError(t, json.Unmarshal([]byte(result), &preview))
			got := preview.Result
			require.Equal(t, matches+1, got.RowsRead, result)
			require.Equal(t, matches, got.SectionsOnPage)
			require.Equal(t, batches, got.Batches)
			require.Len(t, got.Previews, min(matches, 4))
			require.Equal(t, max(0, matches-4), got.Omitted)
			for _, row := range got.Previews {
				require.Contains(t, row.Excerpt, "[[a-000000002002]]")
			}
			if matches == 1 {
				require.Equal(t, "assertions/answer#1.md", got.Previews[0].Path)
			}
		}
		check(0, 0)
		answer := func(i int) {
			write(fmt.Sprintf("assertions/answer#%d.md", i),
				fmt.Sprintf("---\nid: a-%012d\n---\nAnswer\n\n## Connections\n\n- resolves:: [[a-000000002002]]\n", 3000+i))
		}
		answer(1)
		run("index")
		check(1, 0, 1)
		for i := 2; i <= 6; i++ {
			answer(i)
		}
		run("index")
		check(6, 0, 4)
	})
}
