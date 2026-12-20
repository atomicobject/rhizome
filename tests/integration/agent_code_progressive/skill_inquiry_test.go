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

func installedInquiryQuery(t *testing.T, root, skill string, run func(...string) string, variables, projection string) string {
	t.Helper()
	entry := string(mustReadFile(t, filepath.Join(root, ".agents/skills", skill, "SKILL.md")))
	_, block, found := strings.Cut(entry, "```graphql\n")
	require.True(t, found, skill)
	query, _, found := strings.Cut(block, "\n```")
	require.True(t, found, skill)
	code := fmt.Sprintf(`const r = await rzm.ontologyQuery({ query: %q, variables: %s });
if (!r.ok || r.payload.errors?.length) return r;
const data = r.payload.data;
return %s;`, query, variables, projection)
	var response struct{ Result json.RawMessage }
	output := run("agent", "code", "execute", "--code", code)
	require.NoError(t, json.Unmarshal([]byte(output), &response))
	return string(response.Result)
}

func TestInstalledKBInquiryTracesEvidence(t *testing.T) {
	t.Parallel()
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
	write("sources/second.md", "---\nid: src-2\npath: sources/_raw/second.txt\n---\nSecond report\n")
	write("sources/_raw/second.txt", "Correction\nFinance\nThe alert arrived late.\n")
	write("sources/archive.md", "Earlier review\n")
	write("sources/third.md", "---\nheadline: Third report\n---\nThird report\n")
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
    status: superseded
    subjects: [F06]
    objects: [R1]
    evidence: [interview, archive, third]
    provenance: {source: interview, locator: L2}
  - {id: objection, predicate: challenges, subjects: [late, third], objects: [gap-7], headline: Alert arrived late}
  - {id: correction, predicate: supersedes, subjects: [late], objects: [gap-7]}
  - id: late
    headline: Alert arrived after the interview
    status: active
    validFrom: "2026-05-02"
    provenance: {source: second, locator: L3}
checks:
  - {id: verify-alert, verifies: [R1], latestRun: "2026-05-04", evalStatus: pending}
  - {id: check-report, subjects: [gap-7], evalStatus: pending}
  - {id: other-check, subjects: [F07]}
`)
	run("index")
	entry := installedInquiryQuery(t, root, "kb", run, `{step:"F06"}`, `({
  claims: data.claims.map(c => c.kbId),
  correction: data.claims[0].incoming.nodes.find(c => c.predicate === "supersedes").subjects[0].provenanceSource,
  checks: data.claims[0].objects[0].checks.nodes.map(c => [c.kbId, c.evalStatus])
})`)
	require.JSONEq(t, `{"claims":["gap-7"],"correction":"second","checks":[["verify-alert","pending"]]}`, entry)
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
			Passages []struct {
				Claim, Path, Text, Gap string
				Line                   int
			}
			Checks, Verification []struct{ KbID string }
			Incoming             []struct {
				KbID, Predicate string
				SubjectIDs      []string
			}
			Linked []struct {
				KbID, Path, Status, ValidFrom, ProvenanceSource, PassageLocator string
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
	require.Equal(t, []string{"interview", "archive", "third"}, claim.EvidenceIDs)
	require.Contains(t, []string{claim.Evidence[0].Path, claim.Evidence[1].Path}, "sources/interview.md")
	require.Len(t, response.Result.Gaps, 1)
	gap := response.Result.Gaps[0]
	require.Equal(t, "gap-7", gap.Claim)
	require.Equal(t, "evidence", gap.Field)
	require.Equal(t, 2, gap.Returned)
	require.Equal(t, 3, gap.Expected)
	require.Len(t, claim.Objects, 1)
	require.Equal(t, "R1", claim.Objects[0].KbID)
	require.Len(t, response.Result.Incoming, 2, output)
	var predicates []string
	for _, edge := range response.Result.Incoming {
		predicates = append(predicates, edge.Predicate)
		require.Contains(t, edge.SubjectIDs, "late")
	}
	require.ElementsMatch(t, []string{"challenges", "supersedes"}, predicates)
	require.Len(t, response.Result.Linked, 2, output)
	update, source := response.Result.Linked[0], response.Result.Linked[1]
	if source.KbID == "late" {
		update, source = source, update
	}
	require.Equal(t, "sources/third.md", source.Path)
	require.Empty(t, source.KbID)
	require.Equal(t, "late", update.KbID)
	require.Equal(t, "active", update.Status)
	require.Equal(t, "2026-05-02", update.ValidFrom)
	require.Equal(t, "second", update.ProvenanceSource)
	require.Equal(t, "L3", update.PassageLocator)
	require.Len(t, response.Result.Passages, 2, output)
	for _, p := range response.Result.Passages {
		require.Empty(t, p.Gap)
		switch p.Claim {
		case "gap-7":
			require.Equal(t, "sources/_raw/interview.txt", p.Path)
			require.Equal(t, 2, p.Line)
			require.Equal(t, "We received no alert.", p.Text)
		case "late":
			require.Equal(t, "sources/_raw/second.txt", p.Path)
			require.Equal(t, 3, p.Line)
			require.Equal(t, "The alert arrived late.", p.Text)
		default:
			t.Fatalf("unexpected passage for %s", p.Claim)
		}
	}
	require.Len(t, response.Result.Checks, 1, output)
	require.Equal(t, "check-report", response.Result.Checks[0].KbID)
	require.Len(t, response.Result.Verification, 1, output)
	require.Equal(t, "verify-alert", response.Result.Verification[0].KbID)
	require.Less(t, len(output), 6*1024)
	t.Logf("KB trace: %d bytes", len(output))
	require.Len(t, response.Result.Coverage, 3)
	for _, read := range response.Result.Coverage {
		require.True(t, read.OK, output)
	}
	require.Equal(t, "complete", response.Result.Coverage[0].TypedRoots["claims"].Status)
	require.Equal(t, "complete", response.Result.Coverage[1].TypedRoots["incoming"].Status)
	require.Equal(t, "complete", response.Result.Coverage[2].TypedRoots["byPath"].Status)

	cite := exec.Command(node, ".rhizome/modules/kb/scripts/kb-graph.mjs", "cite", "--source", claim.ProvenanceSource, "--locator", claim.PassageLocator)
	cite.Dir = root
	raw, err := cite.CombinedOutput()
	require.NoError(t, err, "%s", raw)
	var passage struct{ Path, Excerpt string }
	require.NoError(t, json.Unmarshal(raw, &passage))
	require.Equal(t, "sources/_raw/interview.txt", passage.Path)
	require.Equal(t, "We received no alert.", passage.Excerpt)

	t.Run("missing original preserves the correction and names the gap", func(t *testing.T) {
		write("sources/_raw/interview.txt", "Review only\n")
		var partial struct {
			Result struct {
				Passages []struct{ Claim, Text, Gap string }
			}
		}
		require.NoError(t, json.Unmarshal([]byte(example("Call 1")), &partial))
		require.Len(t, partial.Result.Passages, 2)
		for _, p := range partial.Result.Passages {
			if p.Claim == "gap-7" {
				require.NotEmpty(t, p.Gap)
				require.Empty(t, p.Text)
			} else {
				require.Equal(t, "The alert arrived late.", p.Text)
			}
		}
	})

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

func TestInstalledDecisionEvidence(t *testing.T) {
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
	run("init", "--workflow", "agentic-engineering", "--agents", "shared", "--search", "off", "--json")
	write := func(path, body string) {
		t.Helper()
		require.NoError(t, os.WriteFile(filepath.Join(root, path), []byte(body), 0644))
	}
	write("docs/specs/product/receipts.md", `---
type: ProductSpec
id: SPEC-0001
spec-status: active
summary: Receipt delivery
---
# Receipts

## Decisions

- Send a PDF
  status:: superseded
  decided:: 2026-04-01

## User Stories

### US1 - Deliver a receipt

- id:: ^SPEC-0001-US1
- summary:: Deliver a receipt
- status:: ready
`)
	write("docs/decisions/formats.md", `---
summary: Formats
---
Applies to [[receipts]].

## Decisions

- Send a link
  status:: accepted
  decided:: 2026-05-02
  supersedes:: Send a PDF
- Mail a copy
  status:: proposed
  decided:: 2026-05-03
`)
	write("docs/decisions/release.md", "---\nsummary: Release checklist\n---\n## Permit\n\nOperations sign-off pending.")
	write("docs/efforts/2026-05-04-12-00-receipts.md", `---
type: EffortNote
id: EFF-2026-05-04-12-00
name: Receipts
status: active
created-at: 2026-05-04T12:00:00Z
governing-specs: ["[[receipts]]"]
summary: Link delivery
---
## Stories In Scope (Frozen)

- [[receipts#^SPEC-0001-US1|Send a link]]

## Plan

- [x] Build endpoint

`+strings.Repeat("more work ", 35)+`

- [ ] Enable sending after [approval](../decisions/release.md#permit)

2026-06-25 Updated the footer.

## Plan Approval

June 24. Pat approved the preview only.

## Actual Delivered

Preview only.

## Closure Checklist

- [ ] Review copy

## Owed Checks

- [ ] Live check #action-item
  assignee:: Sam
`)

	write("review.md", "## Permit\n\nApproval pending.")
	write("Pilot.md", "Approved in June.\n\n"+strings.Repeat(" more context", 180)+
		"\n\n2026-06-20 Pilot requires signoff [minutes](review.md#permit).\n\n2026-06-25 Photos delivered.\n\n")
	write("2026-07-01.md", "Earlier [[Pilot]] review.")
	write("2026-07-02.md", "Approval withdrawn for [[Pilot]].")
	write("2026-07-03.md", "Mentioned [[Pilot]] and [[Pilot]] again.")
	run("index")
	entry := installedInquiryQuery(t, root, "agentic-engineering", run,
		`{spec:"docs/specs/product/receipts.md", refs:["docs/efforts/2026-05-04-12-00-receipts.md"]}`,
		`data.nodes.items.map(({node}) => [data.userStory[0].status, node.planApproval.content,
  node.plan.workspace.sourceLinks[0].resolvedRef.notePath, node.actualDelivered.content])`)
	require.JSONEq(t, `[["ready","June 24. Pat approved the preview only.","docs/decisions/release.md","Preview only."]]`, entry)
	example := func(path string) string {
		t.Helper()
		guide := string(mustReadFile(t, filepath.Join(root, ".agents/skills", path)))
		_, block, found := strings.Cut(guide, "rzm agent code execute <<'JS'\n")
		require.True(t, found)
		code, _, found := strings.Cut(block, "\nJS\n")
		require.True(t, found)
		output := run("agent", "code", "execute", "--code", code)
		require.Less(t, len(output), 6*1024)
		t.Logf("%s: %d bytes", path, len(output))
		return output
	}
	var answer struct {
		Result struct {
			Prerequisites []struct{ Path, Content string }
			Stories       []struct{ ID, Status string }
			Decisions     []struct{ Title, Status, Decided, Supersedes, Ref string }
			Efforts       []struct {
				Path, Status string
				Excerpts     []struct {
					Section, Text string
					Clipped       bool
				}
			}
			Detail struct{ OK bool }
		}
	}
	output := example("agentic-engineering/references/decision-evidence.md")
	require.NoError(t, json.Unmarshal([]byte(output), &answer))
	got := answer.Result
	require.True(t, got.Detail.OK, output)
	require.Len(t, got.Decisions, 3)
	statuses := map[string]string{}
	for _, d := range got.Decisions {
		statuses[d.Title] = d.Status
		if d.Status == "accepted" {
			require.Equal(t, "Send a PDF", d.Supersedes)
			require.Equal(t, "2026-05-02", d.Decided)
			require.Contains(t, d.Ref, "docs/decisions/formats.md#")
		}
	}
	require.Equal(t, map[string]string{"Send a PDF": "superseded", "Send a link": "accepted", "Mail a copy": "proposed"}, statuses)
	require.Len(t, got.Prerequisites, 1, output)
	require.Equal(t, "docs/decisions/release.md", got.Prerequisites[0].Path)
	require.Contains(t, got.Prerequisites[0].Content, "Operations sign-off pending")
	require.Len(t, got.Stories, 1, output)
	require.Equal(t, "SPEC-0001-US1", got.Stories[0].ID)
	require.Equal(t, "ready", got.Stories[0].Status)
	require.Len(t, got.Efforts, 1, output)
	require.Equal(t, "active", got.Efforts[0].Status)
	sections := map[string]string{}
	for _, e := range got.Efforts[0].Excerpts {
		sections[e.Section] = e.Text
		require.Equal(t, e.Section == "plan", e.Clipped)
	}
	require.Contains(t, sections["storiesInScopeFrozen"], "SPEC-0001-US1")
	require.Contains(t, sections["plan"], "[ ] Enable sending after [approval](../decisions/release.md#permit)")
	require.Contains(t, sections["plan"], "Updated the footer")
	require.Contains(t, sections["planApproval"], "Pat approved the preview only")
	require.Contains(t, sections["actualDelivered"], "Preview only")
	require.Contains(t, sections["closureChecklist"], "[ ] Review copy")
	require.Contains(t, sections["owedChecks"], "[ ] Live check")

	var pilot struct {
		Result struct {
			Missing  []string
			Skipped  int
			Evidence []struct {
				Path    string
				Clipped bool
			}
		}
	}
	output = example("rhizome/references/skill-authoring.md")
	require.NoError(t, json.Unmarshal([]byte(output), &pilot))
	require.Equal(t, []string{"Launch.md"}, pilot.Result.Missing, output)
	require.Equal(t, 1, pilot.Result.Skipped)
	require.Len(t, pilot.Result.Evidence, 3)
	for _, row := range pilot.Result.Evidence {
		require.Equal(t, row.Path == "Pilot.md", row.Clipped)
	}
	require.Contains(t, output, "Pilot requires signoff [minutes](review.md#permit)")
	require.Contains(t, output, "Photos delivered")
	require.Contains(t, output, "Approval withdrawn")
	require.NotContains(t, output, "Earlier")
}
