//go:build integration

package integration

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/tests/integration/internal/fixture"
	"github.com/stretchr/testify/require"
)

// runKBRead runs a shipped read command and decodes its result, following a spill.
func runKBRead(t *testing.T, binary, root, name, input string, result any) {
	t.Helper()
	r := runKBCommand(t, binary, root, name, input)
	var envelope struct {
		OutputFile string
		Result     json.RawMessage
	}
	require.NoError(t, r.err, "%s\n%s", r.stdout, r.stderr)
	require.NoError(t, json.Unmarshal([]byte(r.stdout), &envelope), r.stdout)
	if envelope.OutputFile != "" {
		require.NoError(t, json.Unmarshal(mustReadFile(t, envelope.OutputFile), &envelope))
	}
	require.NoError(t, json.Unmarshal(envelope.Result, result), "%s", envelope.Result)
}

func runKBCommand(t *testing.T, binary, root, name, input string) progressiveProcessResult {
	t.Helper()
	script := string(mustReadFile(t, filepath.Join(root, ".rhizome/modules/kb/scripts/reads", name)))
	return runProgressiveCommand(t, binary, root, "agent", "code", "execute", "--inline", "--input", input, "--code", script)
}

type kbRow struct {
	KbID, NotePath, Status, Predicate, Source, At, ValidFrom, ValidUntil, Text, Gap string
	Edge, Standing, Warning                                                         string
	Direct                                                                          bool
}

type kbTrace struct {
	Focus                                                            *kbRow
	Claims, Incoming, Responses, Rules, Dependents, Checks, Passages []kbRow
	Connections                                                      []kbRow
	Gaps                                                             []struct {
		Record, Field string
		Unresolved    []string
	}
	Incomplete map[string]string
	Gap        string
}

func kbIDs(rows []kbRow) (ids []string) {
	for _, row := range rows {
		ids = append(ids, row.KbID)
	}
	return ids
}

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
    evidence: [interview, archive, third, ghost]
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
	var answer struct{ Result json.RawMessage }
	require.NoError(t, json.Unmarshal([]byte(discovery), &answer))
	require.NotContains(t, string(answer.Result), "embeddings not enabled")
	var survey struct {
		Result struct {
			Search string
			Hits   [][]any
			Model  struct {
				OK    bool
				Items []struct{ KbID string }
			}
		}
	}
	require.NoError(t, json.Unmarshal([]byte(discovery), &survey))
	require.Equal(t, "meaning search is off here, so results match words only", survey.Result.Search, discovery)
	require.NotEmpty(t, survey.Result.Hits, discovery)
	require.True(t, survey.Result.Model.OK, discovery)
	require.Len(t, survey.Result.Model.Items, 1)
	require.Equal(t, "F06", survey.Result.Model.Items[0].KbID)

	trace := func(input string) (got kbTrace) {
		t.Helper()
		runKBRead(t, binary, root, "trace.js", input, &got)
		return got
	}
	got := trace(`{"id":"F06"}`)
	require.Equal(t, "F06", got.Focus.KbID)
	require.Equal(t, []string{"gap-7"}, kbIDs(got.Claims))
	require.Equal(t, "superseded", got.Claims[0].Status)
	require.ElementsMatch(t, []string{"objection", "correction"}, kbIDs(got.Incoming))
	require.ElementsMatch(t, []string{"late", ""}, kbIDs(got.Responses), "the replacement and a source cited by file name")
	require.Equal(t, []string{"R1"}, kbIDs(got.Rules))
	require.ElementsMatch(t, []string{"verify-alert", "check-report"}, kbIDs(got.Checks))
	require.ElementsMatch(t, []kbRow{
		{KbID: "gap-7", At: "sources/_raw/interview.txt:2", Text: "We received no alert."},
		{KbID: "late", At: "sources/_raw/second.txt:3", Text: "The alert arrived late."},
	}, got.Passages)
	require.Empty(t, got.Incomplete)
	require.Len(t, got.Gaps, 1)
	require.Equal(t, "evidence", got.Gaps[0].Field)
	require.Equal(t, []string{"ghost"}, got.Gaps[0].Unresolved)
	require.NotEmpty(t, trace(`{"id":"nobody"}`).Gap)

	cite := exec.Command(node, ".rhizome/modules/kb/scripts/kb-graph.mjs", "cite", "--source", "interview", "--locator", "L2")
	cite.Dir = root
	raw, err := cite.CombinedOutput()
	require.NoError(t, err, "%s", raw)
	var passage struct{ Path, Excerpt string }
	require.NoError(t, json.Unmarshal(raw, &passage))
	require.Equal(t, "sources/_raw/interview.txt", passage.Path)
	require.Equal(t, "We received no alert.", passage.Excerpt)

	t.Run("missing original preserves the correction and names the gap", func(t *testing.T) {
		write("sources/_raw/interview.txt", "Review only\n")
		opened := trace(`{"id":"F06"}`).Passages
		require.ElementsMatch(t, []string{"gap-7", "late"}, kbIDs(opened))
		for _, p := range opened {
			require.Equal(t, p.KbID == "gap-7", p.Gap != "")
			require.Equal(t, p.KbID == "late", p.Text != "")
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

	t.Run("decision history and open queue", func(t *testing.T) {
		write("model/notice.yaml", `items:
  - {id: portal, kind: component, name: Customer portal}
  - {id: mailer, kind: component, name: Mailer, dependsOn: [portal], enforces: [delay]}
rules:
  - {id: delay, title: Delay retries, ruleKind: invariant}
checks:
  - {id: portal-ready, subjects: [portal]}
  - {id: retry-run, verifies: [delay]}
claims:
  - {id: route, kind: decision, objects: [portal], status: active, validFrom: "2030-01-01", validUntil: "2030-03-31"}
  - {id: retired, kind: tension, subjects: [F06], status: superseded}
  - {id: abandoned, kind: tension, subjects: [F06], status: withdrawn}
  - {id: answered, kind: tension, subjects: [F06], status: resolved}
  - {id: weekend, kind: tension, subjects: [F06], status: open, headline: Who covers weekend alerts}
  - {id: uncertain, kind: tension, subjects: [F06], headline: Do contractors count}
  - {id: chosen, kind: decision, subjects: [F06], status: active, provenance: {source: second, locator: L3}}
  - {id: proposal, kind: decision, subjects: [F06], status: draft}
`)
		run("index")
		curate := string(mustReadFile(t, filepath.Join(root, ".agents/skills/kb/references/curate.md")))
		_, block, found := strings.Cut(curate, "query CurationQueue")
		require.True(t, found)
		query, _, found := strings.Cut(block, "\n```")
		require.True(t, found)
		queue := run("agent", "code", "execute", "--code", fmt.Sprintf(
			`const r = await rzm.ontologyQuery({query:%q}); return r.payload.data.openTensions.map(c => c.kbId);`, "query CurationQueue"+query))
		require.JSONEq(t, `{"ok":true,"result":["weekend"]}`, queue)

		got := trace(`{"id":"F06"}`)
		require.Subset(t, kbIDs(got.Claims), []string{"chosen", "proposal", "uncertain", "retired"})
		require.Subset(t, kbIDs(got.Incoming), []string{"correction", "objection"})
		require.Empty(t, got.Incomplete)

		portal := trace(`{"id":"portal"}`)
		require.Empty(t, portal.Claims)
		require.Equal(t, []string{"route"}, kbIDs(portal.Incoming))
		require.Equal(t, "2030-03-31", portal.Incoming[0].ValidUntil)
		require.Equal(t, []string{"mailer"}, kbIDs(portal.Dependents))
		require.ElementsMatch(t, []string{"portal-ready", "retry-run"}, kbIDs(portal.Checks), "a check on a dependent's rule counts")

		require.Equal(t, "more rows", trace(`{"id":"F06","first":3}`).Incomplete["claims"])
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

func TestInstalledKBReadCommands(t *testing.T) {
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
	run("init", "--workflow", "none", "--addons", "kb", "--agents", "shared", "--search", "off", "--json")
	write := func(path, body string) {
		t.Helper()
		full := filepath.Join(root, path)
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0755))
		require.NoError(t, os.WriteFile(full, []byte(body), 0644))
	}
	source := func(name, raw string) {
		write("sources/"+name+".md", fmt.Sprintf("---\nid: s-%s\nheadline: %s notes\nsourceDate: \"2026-05-02\"\npath: sources/_raw/%s.txt\n---\n%s\n", name, name, name, name))
		write("sources/_raw/"+name+".txt", raw)
	}
	source("call", "[00:01:10] Ann: Hello.\n[00:02:15] Bo: The alarm never rang.\n[00:02:40] Ann: Again?\n")
	source("report", "# Findings\n\n## Night shift\n\nNo alarm reached the desk.\n")
	source("lunch", "Menu\n")
	write("model/alarm.yaml", `claims:
  - {id: by-line, headline: Alarm delayed, status: active, provenance: {source: sources/_raw/call.txt, locator: L2-L3}}
  - {id: by-time, headline: Alarm silent, provenance: {source: s-call, locator: "00:02:15-00:02:40"}}
  - {id: lost, headline: Alarm unplugged, provenance: {source: call, locator: "09:59:59"}}
  - {id: echo, headline: Alarm missed at night, status: active, evidence: [a-000000003001], provenance: {source: report, locator: "Findings > Night shift", speaker: Cy}}
  - {id: retired-echo, headline: Alarm missed at night, status: superseded, evidence: [a-000000003001], provenance: {source: report, locator: "Findings > Night shift", speaker: Cy}}
  - {id: draft-echo, headline: Siren on at noon, status: draft, evidence: [a-noon], provenance: {source: report, locator: L5}}
  - {id: by-ann, headline: Siren on at dusk, status: active, evidence: [a-dusk], provenance: {source: call, locator: L1, speaker: Ann}}
  - {id: plan, predicate: annotates, objects: [drill], headline: Drill in May, provenance: {source: call, locator: L1}}
  - {id: neighbour, predicate: annotates, objects: [drill], headline: Drill needs a room, provenance: {source: call, locator: L3}}
  - {id: doubt, predicate: challenges, subjects: [by-noon], objects: [drill], headline: Drill was cancelled, provenance: {source: call, locator: L2}}
  - {id: also-noon, predicate: annotates, subjects: [a-noon], objects: [drill], headline: Drill at noon}
  - {id: noon-detail, predicate: refines, subjects: [by-line], objects: [by-noon], headline: Noon means 12:05}
  - {id: by-heading, headline: Shares a file name, provenance: {source: call, locator: L1}}
items:
  - {id: drill, kind: step, name: Fire drill}
`)
	write("assertions/by-heading.md", "---\nid: a-000000003001\nheadline: Alarm missed at night\nspeaker: Cy\nprovenance:\n  source: report\n  locator: \"Findings > Night shift\"\n---\nAlarm missed at night\n")
	write("assertions/by-noon.md", "---\nid: a-noon\nheadline: Siren on at noon\nstatus: active\nprovenance: {source: report, locator: L5}\n---\nSiren on at noon\n")
	write("assertions/by-dusk.md", "---\nid: a-dusk\nheadline: Siren on at dusk\nspeaker: Bo\nprovenance: {source: call, locator: L1}\n---\nSiren on at dusk\n")
	write("assertions/shift.md", "---\nid: a-shift\nheadline: Overnight coverage\nprovenance: {source: report, locator: L5}\n---\nThe desk needs relief.\n\n## Sources\n\n[[report]]\n")
	run("index")

	survey := func(input string) (header string, rows map[string][]string, uncited string) {
		t.Helper()
		var result string
		runKBRead(t, binary, root, "survey.js", input, &result)
		found, uncited, ok := strings.Cut(result, "\nSOURCES NO HIT CITES")
		require.True(t, ok, result)
		header, records, _ := strings.Cut(found, "\nid | ")
		rows = map[string][]string{}
		file := ""
		for _, line := range strings.Split(records, "\n")[1:] {
			if fields := strings.Split(line, " | "); len(fields) == 7 {
				require.NotContains(t, rows, fields[0], "a record found twice appears once")
				rows[fields[0]] = append(fields, file)
			} else if line != "" {
				file = line
			}
		}
		return header, rows, uncited
	}
	header, rows, uncited := survey(`{"angles":{"noise":["alarm"],"delay":"delayed"}}`)
	require.Contains(t, header, "search: text (meaning search is off here, so results match words only)")
	require.Contains(t, header, "). every match shown")
	require.Len(t, rows, 5)
	require.Contains(t, rows, "retired-echo", "a claim whose standing differs keeps its own line")
	require.Equal(t, []string{"by-line", "", "active", "", "Alarm delayed", "L2-L3", "noise+delay", "sources/_raw/call.txt"}, rows["by-line"])
	require.Equal(t, "sources/_raw/call.txt", rows["by-time"][7], "an ID resolves to the same original file")
	require.Equal(t, []string{"Alarm missed at night", "Night shift", "noise", "sources/_raw/report.txt"}, rows["echo"][4:])
	require.NotContains(t, rows, "a-000000003001", "one line covers a claim and the assertion it repeats")
	require.Contains(t, uncited, "sources/lunch.md")
	require.NotContains(t, uncited, "sources/call.md", "raw paths, IDs and file names all count as cited")
	require.NotContains(t, uncited, "sources/report.md")
	_, sirens, _ := survey(`{"angles":{"siren":["siren"]}}`)
	for _, id := range []string{"draft-echo", "a-noon", "by-ann", "a-dusk"} {
		require.Contains(t, sirens, id, "another status or speaker keeps both lines")
	}
	header, _, _ = survey(`{"angles":{"noise":["alarm"]},"perAngle":1}`)
	require.Contains(t, header, "). more rows: noise")
	_, rows, _ = survey(`{"angles":{"delay":["nothing says this","delayed"]}}`)
	require.Contains(t, rows, "by-line", "every phrasing is searched when meaning search is off")
	header, rows, _ = survey(`{"angles":{"night":["the alarm was missed when night fell"]},"perAngle":1}`)
	require.Contains(t, rows, "echo", "the record with the most of a phrase's words wins, though none has them all")
	require.Contains(t, header, "). more rows: night")
	_, shift, _ := survey(`{"angles":{"title":["overnight"],"intro":["relief"]}}`)
	require.Contains(t, shift, "a-shift")
	require.ElementsMatch(t, []string{"title", "intro"}, strings.Split(shift["a-shift"][6], "+"))

	var opened struct {
		Passages   []kbRow
		NotInScope []string
	}
	var plan struct {
		kbTrace
		Nearby []string
	}
	runKBRead(t, binary, root, "trace.js", `{"id":"plan"}`, &plan)
	require.ElementsMatch(t, []string{"neighbour |  | annotates drill | Drill needs a room", "also-noon |  | annotates drill | Drill at noon"}, plan.Nearby, "sharing a target earns one line")
	require.Equal(t, []string{"doubt"}, kbIDs(plan.Incoming), "a challenge stays in full")
	require.Equal(t, []string{"a-noon"}, kbIDs(plan.Responses), "and so does what it puts forward, by ID or by file name")
	require.ElementsMatch(t, []string{"plan", "doubt", "a-noon"}, kbIDs(plan.Passages))

	var noon kbTrace
	runKBRead(t, binary, root, "trace.js", `{"id":"a-noon"}`, &noon)
	require.Equal(t, []string{"noon-detail"}, kbIDs(noon.Incoming), "a claim that names the note's file points at it directly")
	require.Equal(t, []string{"by-line"}, kbIDs(noon.Responses))
	var shared kbTrace
	runKBRead(t, binary, root, "trace.js", `{"id":"by-heading"}`, &shared)
	require.Empty(t, shared.Gap)
	require.Equal(t, []string{"by-heading"}, []string{shared.Focus.KbID}, "an ID wins over a file name")

	runKBRead(t, binary, root, "passages.js", `{"ids":["by-line","by-time","lost","a-000000003001","nobody"],"around":0}`, &opened)
	require.Equal(t, []string{"nobody"}, opened.NotInScope)
	at := map[string]string{}
	for _, p := range opened.Passages {
		at[p.KbID] = p.At
		require.Equal(t, p.KbID == "lost", p.Gap != "", p.KbID)
		require.Equal(t, p.KbID == "lost", p.Text == "", p.KbID)
	}
	require.Equal(t, map[string]string{
		"by-line": "sources/_raw/call.txt:2-3", "by-time": "sources/_raw/call.txt:2-3", "lost": "09:59:59",
		"a-000000003001": "sources/_raw/report.txt:3-5",
	}, at)

	// The combining example is the pattern agents adapt, so it has to run as shipped.
	guide := string(mustReadFile(t, filepath.Join(root, ".agents/skills/kb/references/inquire.md")))
	_, section, found := strings.Cut(guide, "### Combine the reads in code mode")
	require.True(t, found)
	_, block, found := strings.Cut(section, "rzm agent code execute <<'JS'\n")
	require.True(t, found)
	code, _, found := strings.Cut(block, "\nJS\n")
	require.True(t, found)
	write("model/answer.yaml", "claims:\n  - {id: fixed, predicate: resolves, subjects: [by-line], objects: [by-time]}\n")
	run("index")
	var combined struct {
		Result struct {
			BySource map[string]int
			Followed []struct {
				ID         string
				PointsAtIt [][]any
				Passages   []any
			}
		}
	}
	alarms := strings.Replace(code, `alerts: ["nobody was told it failed"`, `alerts: ["alarm"`, 1)
	output := run("agent", "code", "execute", "--code", alarms)
	require.NoError(t, json.Unmarshal([]byte(output), &combined), output)
	require.Equal(t, map[string]int{"sources/_raw/call.txt": 3, "sources/_raw/report.txt": 2}, combined.Result.BySource, output)
	require.Len(t, combined.Result.Followed, 5)
	for _, row := range combined.Result.Followed {
		if row.ID != "by-time" {
			require.Empty(t, row.PointsAtIt, row.ID)
			require.Len(t, row.Passages, 1, row.ID)
			continue
		}
		require.Len(t, row.Passages, 2, "the complaint and the claim that resolves it")
		require.Len(t, row.PointsAtIt, 1)
		require.Equal(t, "resolves", row.PointsAtIt[0][0])
	}

	write("sources/_raw/long.txt", "Yes\nYes\nYes\nYes\nYes\nYes\nYes\nYes\nWithdrawn\n")
	write("model/long.yaml", "claims:\n  - {id: long, headline: Alarm agreed, provenance: {source: sources/_raw/long.txt, locator: L1-L9}}\n")
	run("index")
	require.Contains(t, run("agent", "code", "execute", "--code", alarms), `"continuesTo":9`, "the example shows that a passage was cut")
	write("assertions/twin.md", "---\nid: by-line\nheadline: Alarm shares an ID\n---\nAlarm shares an ID\n")
	run("index")
	require.Contains(t, runKBCommand(t, binary, root, "passages.js", `{"ids":["by-line"]}`).stdout, "Several records share these IDs: by-line")
	ambiguous := run("agent", "code", "execute", "--code", alarms)
	require.Contains(t, ambiguous, `"gap":"Several records share this ID"`, "one unclear ID does not lose the other results")
	require.Contains(t, ambiguous, `"id":"by-time","headline":"Alarm silent"`)

	for _, name := range []string{"survey.js", "trace.js", "passages.js"} {
		for _, audience := range []string{"client", "External"} {
			refused := runKBCommand(t, binary, root, name, `{"angles":{"a":["alarm"]},"id":"by-line","ids":["by-line"],"audience":"`+audience+`"}`)
			require.Contains(t, refused.stdout+refused.stderr, "inquire.js", "raw team records never go to a client")
			require.NotContains(t, refused.stdout+refused.stderr, "Alarm")
		}
	}
}

func TestInstalledKBReadsKeepScopeAndHistory(t *testing.T) {
	t.Parallel()
	nodePathOrSkip(t)
	binary, root := buildProgressiveBinary(t), t.TempDir()
	t.Cleanup(func() { fixture.StopRuntime(t, root) })
	run := func(args ...string) {
		t.Helper()
		r := runProgressiveCommand(t, binary, root, args...)
		require.NoError(t, r.err, "%s\n%s", r.stdout, r.stderr)
	}
	run("init", "--workflow", "none", "--addons", "kb", "--agents", "shared", "--search", "off", "--json")
	write := func(path, body string) {
		t.Helper()
		full := filepath.Join(root, path)
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0755))
		require.NoError(t, os.WriteFile(full, []byte(body), 0644))
	}
	write(".kb/config/vault.md", "---\nproductMode: multi-flat\nproducts: [\"clinic\", \"depot\"]\n---\n")
	write("sources/sync.md", "---\nproducts: [clinic]\npath: [sources/_raw/sync.txt, sources/_raw/sync-two.txt]\n---\n")
	write("sources/_raw/sync.txt", "[00:01] Send reminders 48 hours before.\n[00:09] Make that 24 hours.\n")
	write("sources/_raw/sync-two.txt", "Second half\nEmail only.\n")
	write("sources/unnamed.md", "Unrelated\n")
	write("sources/depot.md", "---\nproducts: [depot]\npath: sources/_raw/depot.txt\n---\n")
	write("sources/_raw/depot.txt", "Depot reminder secret\n")
	// The older note still says active. Only the newer notes record what happened to it.
	note := func(name, front, links string) {
		write("assertions/"+name+".md", fmt.Sprintf("---\nid: a-%s\nheadline: Reminder %s\nkind: decision\nstatus: active\nproducts: [clinic]\n%s---\nText\n\n## Context\n\nReminder %s\n\n## Connections\n\n%s\n\n## Sources\n\n- [[sync]]\n", name, name, front, name, links))
	}
	note("old", "provenance: {locator: L1}\n", "")
	note("new", "provenance: {locator: L2}\n", "- supersedes:: [[old]]")
	note("newest", "connections: {contradicts: [\"[[old]]\"]}\nprovenance: {locator: L2}\n", "")
	note("dropped", "withdrawnAt: \"2026-05-02\"\nprovenance: {locator: L1}\n", "")
	note("lagging", "provenance: {locator: L1}\n", "")
	note("replacement", "connections: {supersedes: [a-lagging]}\nprovenance: {locator: L2}\n", "")
	// Two notes share a file name. A path names one of them.
	note("site/twin", "provenance: {locator: L1}\n", "")
	note("other/twin", "provenance: {locator: L1}\n", "")
	note("twin-link", "connections: {supersedes: [\"[[assertions/site/twin]]\"], contradicts: [\"[[twin]]\"]}\nprovenance: {locator: L1}\n", "")
	note("site/limit", "provenance: {locator: L1}\n", "")
	note("other/limit", "provenance: {locator: L1}\n", "")
	note("aliased", "connections: {supersedes: [\"[[assertions/site/limit|Previous limit]]\"]}\nprovenance: {locator: L1}\n", "")
	note("steady", "provenance: {locator: L1}\n", "")
	write("assertions/elsewhere.md", "---\nid: a-elsewhere\nproducts: [depot]\nconnections: {supersedes: [a-steady]}\n---\nText\n")
	note("firm", "provenance: {locator: L1}\n", "")
	write("assertions/elsewhere-too.md", "---\nid: a-elsewhere-too\nproducts: [depot]\n---\nText\n\n## Connections\n\n- supersedes:: [[firm]]\n")
	for i := range 140 {
		write(fmt.Sprintf("assertions/bulk%d.md", i), fmt.Sprintf("---\nid: a-bulk%d\nheadline: Filler\n---\nFiller\n", i))
	}
	note("handed-over", "provenance: {locator: L1}\n", "- superseded-by:: [[elsewhere]]")
	crowd := make([]string, 205)
	for i := range crowd {
		crowd[i] = fmt.Sprintf("a-crowd%d", i)
		write(fmt.Sprintf("assertions/crowd%d.md", i), fmt.Sprintf("---\nid: %s\nproducts: [clinic]\n---\nCrowd\n", crowd[i]))
	}
	write("model/depot.yaml", "claims:\n  - {id: depot-sweep, predicate: supersedes, objects: ["+strings.Join(append(crowd, "a-old"), ", ")+"], products: [depot]}\n")
	write("sources/typed.md", "---\nid: s-typed\nproducts: [clinic]\n---\n[00:05] Typed transcript.\n")
	write("sources/_raw/tagged.md", "---\nproducts: [depot]\n---\nDepot secret in Markdown\n")
	write("sources/inline.md", "---\nid: s-inline\nproducts: [clinic]\n---\nTyped straight into the note.\n")
	write("sources/a/same.md", "---\nid: same-stem\npath: sources/_raw/sync.txt\n---\n")
	write("sources/b/same-stem.md", "---\nid: s-other\npath: sources/_raw/sync-two.txt\n---\n")
	write("sources/clock.md", "---\npath: sources/_raw/clock.txt\n---\n")
	write("sources/_raw/clock.txt", "[00:01:20] Wrong speaker.\n[00:01] Right speaker.\n[00:02] Next.\n")
	write("assertions/uncited.md", "---\nid: a-uncited\nheadline: Reminder uncited\n---\nText\n")
	write("model/reminders.yaml", `claims:
  - {id: changed, headline: Reminder changed, products: [clinic], provenance: {source: sync, locator: L1, quote_hash: "sha256:0000"}}
  - {id: second-file, headline: Reminder channel, products: [clinic], provenance: {source: sync, locator: "2::L2"}}
  - {id: half, headline: Reminder half, products: [clinic], provenance: {source: sync, locator: "00:09-59:59"}}
  - {id: depot-only, headline: Reminder depot, products: [depot], provenance: {source: depot, locator: L1}}
  - {id: borrowed, headline: Reminder borrowed, products: [clinic], provenance: {source: depot, locator: L1}}
  - {id: borrowed-raw, headline: Reminder raw, products: [clinic], provenance: {source: sources/_raw/depot.txt, locator: L1}}
  - {id: tagged, headline: Reminder tagged, products: [clinic], provenance: {source: sources/_raw/tagged.md, locator: L4}}
  - {id: inline, headline: Reminder inline, products: [clinic], provenance: {source: s-inline, locator: L1}}
  - {id: by-id, headline: Reminder stem, products: [clinic], provenance: {source: same-stem, locator: L2}}
  - {id: clocked, headline: Reminder clock, products: [clinic], provenance: {source: clock, locator: "0:00:01-00:02"}}
  - {id: stale-claim, headline: Reminder stale, status: active, products: [clinic]}
  - {id: newer-claim, predicate: supersedes, subjects: [changed], objects: [stale-claim], products: [clinic]}
  - {id: typed, headline: Reminder typed, products: [clinic], provenance: {source: s-typed, locator: "0:05"}}
  - {id: pathed, headline: Reminder pathed, products: [clinic], provenance: {source: depot, locator: "sources/_raw/depot.txt::L1"}}
  - {id: unclear, predicate: supersedes, subjects: [changed], objects: [limit], products: [clinic]}
  - {id: first-fix, predicate: resolves, subjects: [half], objects: [changed], headline: Reminder fix, status: active, products: [clinic]}
  - {id: second-fix, predicate: supersedes, subjects: [half], objects: [first-fix], products: [clinic]}
  - {id: many, headline: Reminder many, subjects: [changed], evidence: [a-old, a-new, a-newest], products: [clinic]}
`)
	run("index")

	var text string
	runKBRead(t, binary, root, "survey.js", `{"angles":{"r":["reminder"]},"kbProducts":["clinic"],"perAngle":40}`, &text)
	require.NotContains(t, text, "depot-only")
	require.NotContains(t, text, "sources/depot.md", "another product's Source is not offered as a lead")
	line := func(id string) string {
		t.Helper()
		_, rest, found := strings.Cut(text, "\n"+id+" | ")
		require.True(t, found, "%s in %s", id, text)
		row, _, _ := strings.Cut(rest, "\n")
		return row
	}
	require.Contains(t, line("a-old"), "superseded (recorded active)")
	require.Contains(t, line("a-dropped"), "withdrawn (recorded active)")
	require.Contains(t, line("a-new"), "| active |")
	require.Contains(t, line("a-lagging"), "superseded (recorded active)", "only the newer note's frontmatter says so")
	require.Contains(t, line("stale-claim"), "superseded (recorded active)")
	require.Contains(t, line("a-site/twin"), "superseded (recorded active)")
	require.Contains(t, line("a-other/twin"), "| active |", "a link by path names one note")
	require.Contains(t, line("a-site/limit"), "superseded (recorded active)", "a link with an alias")
	require.Contains(t, line("a-other/limit"), "| active |", "a claim that names two notes replaces neither")
	require.Contains(t, line("a-steady"), "| active |", "another product's replacement does not count")
	require.Contains(t, line("a-firm"), "| active |", "nor one declared in the note body")
	require.NotContains(t, text, "depot-sweep", "a caveat never names another product's claim")
	require.NotContains(t, text, "depot.txt")
	require.NotContains(t, text, "tagged.md")
	section := func(file string) string {
		_, rest, _ := strings.Cut(text, "\n"+file+"\n")
		rows, _, _ := strings.Cut(rest, "\n\n")
		return rows
	}
	require.Contains(t, section("no source recorded"), "a-uncited", "a note without a source is not filed under an unrelated one")
	require.Contains(t, section("sources/_raw/sync-two.txt"), "second-file")
	require.Contains(t, section("sources/_raw/sync.txt"), "a-old", "the Sources section supplies a missing provenance source")
	require.Contains(t, text, "sources/unnamed.md", "an unrelated source stays on the uncited list")

	var wide string
	runKBRead(t, binary, root, "survey.js", `{"angles":{"f":["filler"]},"perAngle":200}`, &wide)
	require.Equal(t, 140, strings.Count(wide, "\na-bulk"), "a wide search still finishes")

	var opened struct {
		Passages   []kbRow
		NotInScope []string
	}
	runKBRead(t, binary, root, "passages.js", `{"ids":["changed","second-file","half","depot-only","borrowed","borrowed-raw","tagged","inline","typed","by-id","clocked","a-uncited","a-old"],"kbProducts":["clinic"],"around":0}`, &opened)
	require.Equal(t, []string{"depot-only"}, opened.NotInScope)
	got := map[string]kbRow{}
	for _, p := range opened.Passages {
		require.NotContains(t, p.Text, "secret")
		got[p.KbID] = p
	}
	require.Len(t, got, 12)
	require.Equal(t, kbRow{KbID: "typed", At: "sources/typed.md:5", Text: "[00:05] Typed transcript."}, got["typed"])
	require.NotEmpty(t, got["tagged"].Gap, "the original's own product tag counts")
	require.Equal(t, kbRow{KbID: "inline", At: "sources/inline.md:5", Text: "Typed straight into the note."}, got["inline"])
	require.Equal(t, "[00:09] Make that 24 hours.", got["by-id"].Text, "an ID wins over a file name")
	require.Equal(t, "[00:01] Right speaker.\n[00:02] Next.", got["clocked"].Text)
	require.Contains(t, got["changed"].Warning, "quote hash")
	require.Equal(t, "Email only.", got["second-file"].Text)
	require.Contains(t, got["half"].Warning, "Only the start time")
	require.Equal(t, "outside the selected products", got["borrowed"].Gap)
	require.Equal(t, "outside the selected products", got["borrowed-raw"].Gap)
	require.Equal(t, "no source recorded", got["a-uncited"].Gap)
	require.Equal(t, "[00:01] Send reminders 48 hours before.", got["a-old"].Text)
	require.Empty(t, got["a-old"].Warning)

	var old, few kbTrace
	runKBRead(t, binary, root, "trace.js", `{"id":"a-old"}`, &old)
	require.Equal(t, "superseded", old.Focus.Standing)
	edges := func(trace kbTrace) (links []string) {
		for _, row := range trace.Connections {
			links = append(links, row.Edge+" "+row.KbID)
		}
		return links
	}
	require.ElementsMatch(t, []string{"supersededBy a-new", "contradictedBy a-newest"}, edges(old), "links declared by the other note, once each")
	require.ElementsMatch(t, []string{"a-old", "a-new", "a-newest"}, kbIDs(old.Passages))
	require.Empty(t, old.Gaps)

	var newer, handed, scoped kbTrace
	runKBRead(t, binary, root, "trace.js", `{"id":"a-old","kbProducts":["clinic"]}`, &scoped)
	require.Empty(t, scoped.Incomplete, "a caveat never names another product's claim")
	require.Empty(t, scoped.Incoming)
	runKBRead(t, binary, root, "trace.js", `{"id":"a-new"}`, &newer)
	require.Equal(t, []string{"supersedes a-old"}, edges(newer), "a link declared in the note's own body")
	runKBRead(t, binary, root, "trace.js", `{"id":"a-handed-over","kbProducts":["clinic"]}`, &handed)
	require.Equal(t, "superseded", handed.Focus.Standing, "the note's own word counts")
	require.Empty(t, handed.Connections, "without naming another product's note")

	var lagging, twins kbTrace
	runKBRead(t, binary, root, "trace.js", `{"id":"a-lagging"}`, &lagging)
	require.Equal(t, "superseded", lagging.Focus.Standing)
	require.Equal(t, []string{"supersededBy a-replacement"}, edges(lagging))
	runKBRead(t, binary, root, "trace.js", `{"id":"a-twin-link"}`, &twins)
	require.Equal(t, []string{"supersedes a-site/twin"}, edges(twins))
	require.Equal(t, []string{"twin"}, twins.Gaps[0].Unresolved, "a bare name shared by two notes is a gap, not a guess")

	runKBRead(t, binary, root, "trace.js", `{"id":"changed","first":2}`, &few)
	require.Equal(t, "first 2 of 3", few.Incomplete["many.evidence"])
	for _, row := range few.Incoming {
		require.Equal(t, row.KbID == "first-fix", row.Standing == "superseded", row.KbID)
	}
	require.Contains(t, kbIDs(few.Incoming), "first-fix")
	require.Len(t, few.Gaps, 1, "evidence beyond the limit is not a broken link")
	require.Equal(t, []string{"limit"}, few.Gaps[0].Unresolved, "a name two notes share is")
}

// A read that names the wrong record, retires a live decision or drops a link without saying so misleads its reader.
func TestInstalledKBReadsDoNotOverclaim(t *testing.T) {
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
	run("init", "--workflow", "none", "--addons", "kb", "--agents", "shared", "--search", "off", "--json")
	write := func(path, body string) {
		t.Helper()
		full := filepath.Join(root, path)
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0755))
		require.NoError(t, os.WriteFile(full, []byte(body), 0644))
	}
	note := func(path, id, front, links string) {
		write("assertions/"+path+".md", fmt.Sprintf("---\nid: %s\nheadline: Hours %s\nstatus: active\nproducts: [clinic]\n%s---\nHours %s\n\n## Connections\n\n%s\n", id, id, front, id, links))
	}
	write(".kb/config/vault.md", "---\nproductMode: multi-flat\nproducts:\n  - clinic # first\n  # the other one\n  - depot\n---\n")
	write("sources/confidential.md", "---\nid: s-confidential\nproducts: [depot]\n---\nText\n")
	write("sources/audit.md", "---\nid: s-audit\nproducts: [clinic]\nheadline: Audit\n---\nText\n")
	write("sources/call.md", "---\nproducts: [clinic]\npath: sources/_raw/call.txt\n---\n")
	write("sources/_raw/call.txt", "They are open until 00:02.\n[00:02] The office will close at 00:05.\n[00:05] Fine.\n[00:07] Ann speaks.\n[00:07] Bo speaks.\n")
	write("sources/captions.md", "---\nproducts: [clinic]\npath: sources/_raw/captions.txt\n---\n")
	write("sources/_raw/captions.txt", "WEBVTT\n\n00:00:01.000 --> 00:00:04.000\nEarlier words\n\n00:00:04.000 --> 00:00:06.000\nThe cited words\n")

	// Another product's records reach these only through links.
	note("plan", "a-plan", "", "")
	note("shared-one", "a-shared", "", "")
	note("shared-two", "a-shared", "", "")
	write("assertions/depot-view.md", "---\nid: a-depot-view\nheadline: Hours depot\nproducts: [depot]\n---\nHours depot\n\n## Connections\n\n- contradicts:: [[shared-one]]\n- supersedes:: [[plan]]\n- supersedes:: [[private-depot-project]]\n")

	// Every way to declare corroboration, an answer or a replacement.
	note("new", "a-new", "", "")
	note("backer", "a-backer", "", "- supports:: [[new]]")
	note("asked", "a-asked", "", "- addressed-by:: [[new]]\n- resolves:: [[never-written]]")
	note("older", "a-older", "", "- superseded-by:: [[new]]")
	note("witnessed", "a-witnessed", "connections: {corroborated-by: [s-audit, s-gone], supported-by: [a-new]}\n", "")
	note("red/twin", "a-red", "", "")
	note("blue/twin", "a-blue", "", "")
	note("vague", "a-vague", "connections: {supersedes: [\"[[twin]]\"]}\n", "")
	// The same links in the spellings people use, and a replacement that is only a draft.
	for i, link := range []string{"forgot.md", "forgot#Why", "forgot|Old hours", "assertions/forgot.md", "a-forgot|By ID"} {
		note(fmt.Sprintf("spelled%d", i), fmt.Sprintf("a-spelled%d", i), "connections: {supersedes: [\"[["+link+"]]\"]}\n", "")
	}
	note("forgot", "a-forgot", "", "")
	write("assertions/pending.md", "---\nid: a-pending\nheadline: Hours pending\nstatus: draft\nproducts: [clinic]\n---\nText\n")
	note("by-id", "a-000000000009", "", "- supersedes:: [[a-000000000001]]\n- resolves:: [[a-000000000002|The question]]")
	note("decided", "a-000000000001", "", "")
	note("question", "a-000000000002", "", "")
	note("retired", "a-000000000003", "", "- superseded-by:: [[a-000000000009]]")
	note("moved", "a-000000000004", "", "- superseded-by:: [[a-depot-view]]")
	note("both", "a-both", "", "- supersedes:: [[a-000000000005]] and [[second]], [[third]] after [[waits]] was answered\n- resolves:: see [[left]] or [[depot-view]]\n- corroborated-by:: heard in [[confidential]]")
	note("first", "a-000000000005", "", "")
	note("second", "a-000000000006", "", "")
	note("third", "a-000000000007", "", "")
	note("waits", "a-waits", "", "- superseded-by:: [[pending]]")
	note("waits-too", "a-waits-too", "connections: {superseded-by: [a-pending]}\n", "")
	note("left", "a-left", "connections: {superseded-by: [unwritten]}\n", "")
	write("sources/depot/meeting.md", "---\nproducts: [depot]\npath: sources/_raw/meeting.txt\n---\n")
	write("sources/_raw/meeting.txt", "Depot secret\n")
	write("assertions/overheard.md", "---\nid: a-overheard\nheadline: Hours overheard\nproducts: [clinic]\n---\nText\n\n## Sources\n\n- [[meeting]]\n")
	write("sources/shared.md", "---\nproducts: [clinic]\npath: [sources/_raw/depot-notes.md, sources/_raw/call.txt]\n---\n")
	write("sources/_raw/depot-notes.md", "---\nproducts: [depot]\n---\nDepot secret\n")
	// Every way a Markdown original can carry another product's tag, or one that cannot be read.
	tags := []string{"---\nproducts: [depot]\n...\n", "\uFEFF---\r\nproducts: [depot]\r\n---\r\n", "---\nproducts:\n  - depot\n---\n", "---\n  title: Notes\n  products: [depot]\n---\n",
		"---\n{title: Notes, products: [depot]}\n---\n", "---\n\"products\" : [depot]\n---\n", "---\nproducts: [depot] # theirs\n---\n", "---\nproducts: {name: depot}\n---\n", "---\nproducts: [depot]\n"}
	for i, tag := range tags {
		write(fmt.Sprintf("sources/_raw/tag%d.md", i), tag+"Depot secret\n")
	}
	write("products/depot/sources/_raw/folder.txt", "Depot secret\n")
	untagged := []string{"", "---\nproducts: [clinic]\n...\n", "---\nproducts: []\n---\n", "---\ntitle: Notes\n---\n", "---\ntitle: \"Products: Q4 review\"\n---\n", "---\n# products: [depot]\ntitle: Notes\n---\n"}
	for i, tag := range untagged {
		write(fmt.Sprintf("sources/_raw/open%d.md", i), tag+"Clinic words\n")
	}
	write("sources/repeat.md", "---\nproducts: [clinic]\npath: sources/_raw/repeat.txt\n---\n")
	write("sources/_raw/repeat.txt", "[00:01] A question.\n[00:02] Yes.\n[00:02] No, I changed it.\n[00:03] Fine.\n")
	write("sources/mention.md", "---\nproducts: [clinic]\npath: sources/_raw/mention.txt\n---\n")
	write("sources/_raw/mention.txt", "[00:01] Yes, close at 00:05.\n[00:02] No, keep it open.\nI am sure.\n[00:07] We agree.\n")
	write("sources/wrapped.md", "---\nproducts: [clinic]\npath: [sources/_raw/wrapped.txt, sources/_raw/plain.txt]\n---\n")
	write("sources/_raw/wrapped.txt", "[00:01] We planned to close at\n12:00 noon on Fridays.\n[00:02] Correction, open all day.\n[00:05] Next.\n")
	write("sources/_raw/plain.txt", "00:01 We planned to close at\n12:00 noon on Fridays.\n00:02 Correction, open all day.\n00:05 Next.\n")
	// Every relation, declared from either end, in either place, in every spelling.
	type pair struct{ From, To, Edge, Back string }
	var pairs []pair
	for _, relation := range [][3]string{
		{"supersedes", "supersedes", "supersededBy"}, {"superseded-by", "supersededBy", "supersedes"},
		{"resolves", "resolves", "resolvedBy"}, {"resolved-by", "resolvedBy", "resolves"}, {"addressed-by", "resolvedBy", "resolves"},
		{"supports", "supports", "supportedBy"}, {"supported-by", "supportedBy", "supports"},
		{"contradicts", "contradicts", "contradictedBy"}, {"refines", "refines", "refinedBy"},
	} {
		for _, inBody := range []bool{true, false} {
			if !inBody && relation[0] == "addressed-by" {
				continue // The ontology has no frontmatter field for it.
			}
			for i, spelling := range []string{"[[%[1]s]]", "[[%[2]s]]", "[[assertions/%[1]s]]", "[[%[1]s.md]]", "[[%[1]s|Shown name]]", "[[%[2]s|Shown name]]", "%[2]s", "[[%[1]s]] because hours changed", "[[%[2]s]], agreed in May"} {
				if inBody && i == 6 || !inBody && i > 6 {
					continue // A bare ID is a link only in frontmatter, and an explanation fits only in the body.
				}
				id := fmt.Sprintf("%012d", 5000+len(pairs))
				p := pair{"a-1" + id[1:], "a-2" + id[1:], relation[1], relation[2]}
				front, body := "", ""
				if link := fmt.Sprintf(spelling, "to-"+id, p.To); inBody {
					body = "- " + relation[0] + ":: " + link
				} else {
					front = fmt.Sprintf("connections: {%s: [%q]}\n", relation[0], link)
				}
				note("from-"+id, p.From, front, body)
				note("to-"+id, p.To, "", "")
				pairs = append(pairs, p)
			}
		}
	}
	quoted := sha256.Sum256([]byte("[00:07] Bo speaks."))
	write("model/hours.yaml", `claims:
  - {id: borrowed-response, predicate: resolves, subjects: [s-confidential, s-audit], objects: [a-plan], products: [clinic]}
  - {id: hours, headline: Hours hours, status: active, products: [clinic]}
  - {id: drafted, predicate: supersedes, status: draft, objects: [hours], products: [clinic]}
  - {id: refused, predicate: supersedes, status: rejected, objects: [hours], products: [clinic]}
  - {id: idea, headline: Hours idea, status: draft, products: [clinic]}
  - {id: by-idea, predicate: supersedes, status: active, subjects: [idea], objects: [hours], products: [clinic]}
  - {id: by-nobody, predicate: supersedes, status: active, subjects: [never-decided], objects: [hours], products: [clinic]}
  - {id: ended, headline: Hours ended, status: active, products: [clinic]}
  - {id: by-new, predicate: supersedes, status: active, subjects: [hours], objects: [ended], products: [clinic]}
  - {id: over-twin, predicate: supersedes, status: active, objects: [twin], products: [clinic]}
  - {id: broken, headline: Hours broken, subjects: [invalid-step], objects: [invalid-rule], evidence: [invalid-citation], products: [clinic], provenance: {source: call, locator: L3}}
  - {id: spoken, headline: Hours spoken, products: [clinic], provenance: {source: call, locator: "00:02"}}
  - {id: misquoted, headline: Hours misquoted, products: [clinic], provenance: {source: call, locator: "00:02", quote_hash: "sha256:0000"}}
  - {id: second-voice, headline: Hours second, products: [clinic], provenance: {source: call, locator: "00:07", quote_hash: "sha256:`+hex.EncodeToString(quoted[:])+`"}}
  - {id: some-voice, headline: Hours some, products: [clinic], provenance: {source: call, locator: "00:07"}}
  - {id: corrected, headline: Hours corrected, products: [clinic], provenance: {source: repeat, locator: "00:01-00:02"}}
  - {id: reversed, headline: Hours reversed, products: [clinic], provenance: {source: mention, locator: "00:01-00:05"}}
  - {id: wrapped, headline: Hours wrapped, products: [clinic], provenance: {source: wrapped, locator: "00:01-00:02"}}
  - {id: plain, headline: Hours plain, products: [clinic], provenance: {source: wrapped, locator: "2::00:01-00:02"}}
  - {id: open, headline: Hours open, products: [clinic]}
  - {id: closes, predicate: resolves, subjects: [hours], objects: [open], evidence: [never-recorded], products: [clinic]}
  - {id: asks, headline: Hours asked, products: [clinic]}
  - {id: decides, headline: Hours decided, evidence: [never-kept], products: [clinic]}
  - {id: settles, predicate: resolves, subjects: [decides], objects: [asks], products: [clinic]}
  - {id: shared-first, headline: Hours shared, products: [clinic], provenance: {source: shared, locator: L2}}
  - {id: shared-second, headline: Hours shared, products: [clinic], provenance: {source: shared, locator: "call.txt::L3"}}
  - {id: caption, headline: Hours caption, products: [clinic], provenance: {source: captions, locator: "00:00:04-00:00:06"}}
`)
	write("model/options.yaml", "items:\n  - {id: option, kind: option, name: Close early, status: proposed, products: [clinic]}\nclaims:\n  - {id: by-option, predicate: supersedes, status: active, subjects: [option], objects: [hours], products: [clinic]}\n")
	run("index")
	trace := func(id string) (found kbTrace) {
		t.Helper()
		runKBRead(t, binary, root, "trace.js", `{"id":"`+id+`","kbProducts":["clinic"]}`, &found)
		return found
	}
	edges := func(trace kbTrace) (links []string) {
		for _, row := range trace.Connections {
			links = append(links, row.Edge+" "+row.KbID)
		}
		return links
	}

	t.Run("another product stays unnamed", func(t *testing.T) {
		everything := run("agent", "code", "execute", "--inline", "--code", `const { pathToFileURL } = await import("node:url");
const kb = await import(pathToFileURL(process.cwd() + "/.rhizome/modules/kb/scripts/reads/lib/evidence.mjs").href);
const scope = { kbProducts: ["clinic"] };
return [await kb.survey(rzm, { angles: { h: ["hours"] }, perAngle: 60, ...scope }), await kb.trace(rzm, { id: "a-plan", ...scope }),
  await kb.trace(rzm, { id: "a-shared", ...scope }), await kb.trace(rzm, { id: "a-overheard", ...scope }), await kb.records(rzm, ["a-plan", "a-shared", "a-overheard"], scope),
  await kb.passages(rzm, [{ source: "sources/_raw/depot-notes.md", at: "L4" }, { source: "shared", at: "1::L4" }], scope)];`)
		require.Contains(t, everything, `"notePath":"sources/audit.md"`, "the response in scope stays")
		require.Contains(t, everything, `"gap":"outside the selected products"`)
		require.Contains(t, everything, "Several records share this ID")
		for _, secret := range []string{"confidential.md", "depot-view", "private-depot-project", "sources/depot", "Depot secret"} {
			require.NotContains(t, everything, secret)
		}
	})
	t.Run("a product tag closes an original however it is written", func(t *testing.T) {
		opened := run("agent", "code", "execute", "--inline", "--code", fmt.Sprintf(`const { pathToFileURL } = await import("node:url");
const { passages } = await import(pathToFileURL(process.cwd() + "/.rhizome/modules/kb/scripts/reads/lib/evidence.mjs").href);
const read = async (names) => (await passages(rzm, names.map(name => ({ source: name.includes("/") ? name : "sources/_raw/" + name, at: "L1" })), { kbProducts: ["clinic"], around: 20 })).map(p => p.gap ?? /Clinic words|secret/.exec(p.text)?.[0]);
return [await read([...Array.from({ length: %d }, (_, i) => "tag" + i + ".md"), "products/depot/sources/_raw/folder.txt"]), await read(Array.from({ length: %d }, (_, i) => "open" + i + ".md"))].map(found => [...new Set(found)]);`, len(tags), len(untagged)))
		require.JSONEq(t, `{"ok":true,"result":[["outside the selected products"],["Clinic words"]]}`, opened)
	})
	t.Run("a proposal retires nothing", func(t *testing.T) {
		hours := trace("hours")
		require.Empty(t, hours.Focus.Standing)
		require.Contains(t, hours.Responses, kbRow{KbID: "option", NotePath: "model/options.yaml", Status: "proposed"}, "a response shows that it is only proposed")
		require.Contains(t, hours.Incomplete["replacements (by-nobody)"], "not found", "a replacement nobody recorded is a caveat")
		require.Equal(t, "superseded", trace("ended").Focus.Standing)
		require.Empty(t, trace("a-plan").Focus.Standing)
		for _, id := range []string{"a-waits", "a-waits-too"} {
			waits := trace(id)
			require.Empty(t, waits.Focus.Standing, id)
			require.Equal(t, []string{"supersededBy a-pending"}, edges(waits), "the draft still shows")
		}
		require.Equal(t, "superseded", trace("a-left").Focus.Standing, "nothing contradicts the note's own word")
	})
	t.Run("a link counts however it is spelled", func(t *testing.T) {
		forgot := trace("a-forgot")
		require.Equal(t, "superseded", forgot.Focus.Standing)
		require.Len(t, forgot.Connections, 5)
		for i := range 5 {
			require.Equal(t, []string{"supersedes a-forgot"}, edges(trace(fmt.Sprintf("a-spelled%d", i))))
		}
	})
	t.Run("a link by ID in the body counts from both ends", func(t *testing.T) {
		require.ElementsMatch(t, []string{"supersedes a-000000000001", "supersedes a-000000000003", "resolves a-000000000002"}, edges(trace("a-000000000009")))
		decided := trace("a-000000000001")
		require.Equal(t, "superseded", decided.Focus.Standing)
		require.Equal(t, []string{"supersededBy a-000000000009"}, edges(decided))
		require.Equal(t, []string{"resolvedBy a-000000000009"}, edges(trace("a-000000000002")))
		retired := trace("a-000000000003")
		require.Equal(t, "superseded", retired.Focus.Standing)
		require.Equal(t, []string{"supersededBy a-000000000009"}, edges(retired))
		moved := trace("a-000000000004")
		require.Equal(t, "superseded", moved.Focus.Standing)
		require.Empty(t, moved.Connections, "another product's note is not named")
		for _, id := range []string{"a-000000000005", "a-000000000006", "a-000000000007"} {
			require.Equal(t, "superseded", trace(id).Focus.Standing, "one line can replace several notes")
		}
		both := trace("a-both")
		require.Len(t, both.Connections, 3, "a link in the explanation is not on the list")
		require.Equal(t, []string{"after [[waits]] was answered"}, both.Gaps[0].Unresolved)
		require.Equal(t, []string{"see [[left]] or [[a note outside the selected products]]"}, both.Gaps[1].Unresolved)
		require.Equal(t, []string{"heard in [[a note outside the selected products]]"}, both.Gaps[2].Unresolved)
	})
	t.Run("every way to write a link reads the same from both ends", func(t *testing.T) {
		require.Len(t, pairs, 128)
		// Batches keep each call well inside its time limit on a slow machine.
		for batch := range slices.Chunk(pairs, 20) {
			input, err := json.Marshal(batch)
			require.NoError(t, err)
			wrong := run("agent", "code", "execute", "--inline", "--code", `const { pathToFileURL } = await import("node:url");
const { trace } = await import(pathToFileURL(process.cwd() + "/.rhizome/modules/kb/scripts/reads/lib/evidence.mjs").href);
const check = async (id, edge, other) => {
  const t = await trace(rzm, { id, kbProducts: ["clinic"] });
  const got = t.connections.map(row => [row.edge, row.kbId].join(" ")).join() + (t.focus.standing ?? "") + t.gaps.length + JSON.stringify(t.incomplete);
  const want = edge + " " + other + (edge === "supersededBy" ? "superseded" : "") + "0{}";
  return got === want ? [] : [{ id, got, want }];
};
const wrong = [];
const pairs = `+string(input)+`;
// Eight traces at once, as the shipped example runs them.
for (let i = 0; i < pairs.length; i += 4) wrong.push(...(await Promise.all(pairs.slice(i, i + 4).flatMap(p => [check(p.From, p.Edge, p.To), check(p.To, p.Back, p.From)]))).flat());
return wrong;`)
			// The return value must still expose every mismatched pair. A
			// missing target elsewhere in this fixture is now reported separately.
			var packet struct {
				OK          bool
				Result      json.RawMessage
				Diagnostics []string
			}
			require.NoError(t, json.Unmarshal([]byte(wrong), &packet))
			require.True(t, packet.OK, wrong)
			require.JSONEq(t, "[]", string(packet.Result))
			for _, line := range packet.Diagnostics {
				require.Regexp(t, `^outcome_evidence: \{"events":\[\{"op":"ontology_query","kind":"warning","codes":\["link_target_missing"\](,"count":[0-9]+)?\}\]\}$`, line)
			}
		}
	})
	t.Run("a shared name points at neither note", func(t *testing.T) {
		for _, id := range []string{"a-red", "a-blue"} {
			twin := trace(id)
			require.Empty(t, twin.Focus.Standing)
			require.Equal(t, []string{"over-twin"}, kbIDs(twin.Incoming))
			require.False(t, twin.Incoming[0].Direct)
			require.Empty(t, twin.Connections)
			var from []string
			for _, gap := range twin.Gaps {
				require.Equal(t, []string{"twin"}, gap.Unresolved)
				from = append(from, gap.Record)
			}
			require.ElementsMatch(t, []string{"over-twin", "a-vague"}, from)
		}
	})
	t.Run("links count whichever note declares them", func(t *testing.T) {
		require.ElementsMatch(t, []string{"supportedBy a-backer", "resolves a-asked", "supersedes a-older", "supports a-witnessed"}, edges(trace("a-new")))
		require.Equal(t, []string{"supports a-new"}, edges(trace("a-backer")))
		asked := trace("a-asked")
		require.Equal(t, []string{"resolvedBy a-new"}, edges(asked))
		require.Equal(t, []string{"never-written"}, asked.Gaps[0].Unresolved)
		witnessed := trace("a-witnessed")
		require.ElementsMatch(t, []string{"supportedBy a-new", "corroboratedBy s-audit"}, edges(witnessed))
		require.Equal(t, []string{"s-gone"}, witnessed.Gaps[0].Unresolved)
	})
	t.Run("the record's own broken references are gaps", func(t *testing.T) {
		var missing []string
		for _, gap := range trace("broken").Gaps {
			missing = append(missing, gap.Unresolved...)
		}
		require.Equal(t, []string{"invalid-step", "invalid-rule", "invalid-citation"}, missing)
		require.Equal(t, []string{"never-recorded"}, trace("open").Gaps[0].Unresolved, "and so are those of an answer to it")
		require.Equal(t, []string{"never-kept"}, trace("asks").Gaps[0].Unresolved, "and of the decision that settles it")
	})
	t.Run("another file never stands in for one outside the scope", func(t *testing.T) {
		require.Equal(t, "outside the selected products", trace("shared-first").Passages[0].Gap)
		require.Equal(t, "[00:05] Fine.", trace("shared-second").Passages[0].Text)
	})
	t.Run("a time opens the words spoken then", func(t *testing.T) {
		passage := func(id string) kbRow {
			t.Helper()
			return trace(id).Passages[0]
		}
		require.Equal(t, kbRow{KbID: "spoken", At: "sources/_raw/call.txt:2", Text: "[00:02] The office will close at 00:05."}, passage("spoken"))
		require.Contains(t, passage("misquoted").Warning, "quote hash")
		require.Equal(t, kbRow{KbID: "second-voice", At: "sources/_raw/call.txt:5", Text: "[00:07] Bo speaks."}, passage("second-voice"), "the quoted words decide between two lines")
		require.Equal(t, "[00:01] A question.\n[00:02] Yes.\n[00:02] No, I changed it.", passage("corrected").Text, "the span includes everything said at its end time")
		require.Equal(t, "[00:01] Yes, close at 00:05.\n[00:02] No, keep it open.\nI am sure.", passage("reversed").Text, "a time mentioned in speech does not end the span")
		require.Equal(t, "[00:01] We planned to close at\n12:00 noon on Fridays.\n[00:02] Correction, open all day.", passage("wrapped").Text)
		require.Equal(t, "00:01 We planned to close at\n12:00 noon on Fridays.\n00:02 Correction, open all day.", passage("plain").Text)
		require.Contains(t, passage("some-voice").Warning, "several lines")
		require.Equal(t, "00:00:04.000 --> 00:00:06.000\nThe cited words", passage("caption").Text, "not the caption that ends then")
	})
}
