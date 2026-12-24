//go:build integration

package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/tests/integration/internal/fixture"
	"github.com/stretchr/testify/require"
)

type kbTraceContinuation struct {
	Action string         `json:"action"`
	Script string         `json:"script"`
	Input  map[string]any `json:"input"`
	Reason string         `json:"reason"`
}

type kbTraceWithNext struct {
	kbTrace
	Next []kbTraceContinuation `json:"next"`
}

func runKBTraceRaw(t *testing.T, binary, root, input string) (kbTraceWithNext, map[string]any, string) {
	t.Helper()
	var raw json.RawMessage
	runKBRead(t, binary, root, "trace.js", input, &raw)
	var typed kbTraceWithNext
	require.NoError(t, json.Unmarshal(raw, &typed), "%s", raw)
	var fields map[string]any
	require.NoError(t, json.Unmarshal(raw, &fields), "%s", raw)
	return typed, fields, string(raw)
}

func mustMarshalInput(t *testing.T, input map[string]any) string {
	t.Helper()
	b, err := json.Marshal(input)
	require.NoError(t, err)
	return string(b)
}

func TestInstalledKBTraceContinuationFollowsSupersededResponseChain(t *testing.T) {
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
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(body), 0o644))
	}

	write("sources/interview.md", "---\nid: src-1\npath: sources/_raw/interview.txt\n---\nFinance interview\n")
	write("sources/_raw/interview.txt", "Review\nWe received no alert.\n")
	write("sources/second.md", "---\nid: src-2\npath: sources/_raw/second.txt\n---\nSecond report\n")
	write("sources/_raw/second.txt", "Correction\nFinance\nThe alert arrived late.\n")
	write("sources/third.md", "---\nid: src-3\npath: sources/_raw/third.txt\n---\nThird report\n")
	write("sources/_raw/third.txt", "Follow-up\nThe alert fired to the wrong mailbox and was still missed.\n")

	baseModel := `items:
  - {id: F06, kind: step, name: Route failed intake}
rules:
  - {id: R1, title: Alert Finance, ruleKind: invariant}
claims:
  - id: gap-7
    kind: relation
    predicate: violates
    headline: Missing alert
    status: superseded
    subjects: [F06]
    objects: [R1]
    evidence: [interview, ghost]
    provenance: {source: interview, locator: L2}
  - {id: objection, predicate: challenges, subjects: [late], objects: [gap-7], headline: Alert arrived late}
  - {id: correction, predicate: supersedes, subjects: [late], objects: [gap-7]}
  - id: late
    headline: Alert arrived after the interview
    status: active
    validFrom: "2026-05-02"
    provenance: {source: second, locator: L3}
checks:
  - {id: verify-alert, verifies: [R1], latestRun: "2026-05-04", evalStatus: pending}
  - {id: check-report, subjects: [gap-7], evalStatus: pending}
`
	write("model/intake.yaml", baseModel)
	run("index")

	t.Run("negative control omits continuation on normal active response", func(t *testing.T) {
		got, fields, raw := runKBTraceRaw(t, binary, root, `{"id":"F06"}`)
		require.Equal(t, "F06", got.Focus.KbID)
		require.Equal(t, []string{"late"}, kbIDs(got.Responses))
		require.Empty(t, got.Responses[0].Standing)
		require.NotContains(t, fields, "next", raw)
		require.Len(t, got.Gaps, 1)
		require.Equal(t, []string{"ghost"}, got.Gaps[0].Unresolved)
		require.ElementsMatch(t, []string{"verify-alert", "check-report"}, kbIDs(got.Checks))
	})

	write("model/intake-followup.yaml", `claims:
  - {id: correction-2, predicate: supersedes, subjects: [final], objects: [late]}
  - id: final
    headline: Alert routed to wrong mailbox
    status: active
    validFrom: "2026-05-05"
    provenance: {source: third, locator: L2}
`)
	write("model/addressed.yaml", `items:
  - {id: F08, kind: step, name: Confirm delivery}
claims:
  - {id: gap-8, headline: Missing confirmation, status: superseded, subjects: [F08], provenance: {source: interview, locator: L2}}
  - {id: c1, predicate: supersedes, subjects: [mid], objects: [gap-8]}
  - {id: mid, headline: Delayed confirmation, status: active, provenance: {source: second, locator: L3}}
  - {id: c2, predicate: supersedes, subjects: [settled], objects: [gap-8, mid]}
  - {id: settled, headline: Confirmed after retry, status: active, provenance: {source: third, locator: L2}}
`)
	write("model/bounded.yaml", `items:
  - {id: F09, kind: step, name: Reconcile queue}
claims:
  - {id: gap-9, headline: Queue stalled, status: superseded, subjects: [F09], provenance: {source: interview, locator: L2}}
  - {id: b1, predicate: supersedes, subjects: [resp-1], objects: [gap-9]}
  - {id: b2, predicate: supersedes, subjects: [resp-2], objects: [gap-9]}
  - {id: b3, predicate: supersedes, subjects: [resp-3], objects: [gap-9]}
  - {id: b4, predicate: supersedes, subjects: [resp-4], objects: [gap-9]}
  - {id: resp-1, headline: First pass, status: active, provenance: {source: second, locator: L3}}
  - {id: resp-2, headline: Second pass, status: active, provenance: {source: second, locator: L3}}
  - {id: resp-3, headline: Third pass, status: active, provenance: {source: second, locator: L3}}
  - {id: resp-4, headline: Fourth pass, status: active, provenance: {source: second, locator: L3}}
  - {id: u1-edge, predicate: supersedes, subjects: [u1], objects: [resp-1]}
  - {id: u2-edge, predicate: supersedes, subjects: [u2], objects: [resp-2]}
  - {id: u3-edge, predicate: supersedes, subjects: [u3], objects: [resp-3]}
  - {id: u4-edge, predicate: supersedes, subjects: [u4], objects: [resp-4]}
  - {id: u1, headline: Updated 1, status: active}
  - {id: u2, headline: Updated 2, status: active}
  - {id: u3, headline: Updated 3, status: active}
  - {id: u4, headline: Updated 4, status: active}
`)
	write("assertions/note-first.md", "---\nid: a-first\nheadline: First note\nstatus: active\nprovenance: {source: interview, locator: L2}\n---\nFirst note\n")
	write("assertions/note-second.md", "---\nid: a-second\nheadline: Second note\nstatus: active\nprovenance: {source: second, locator: L3}\n---\nSecond note\n\n## Connections\n\n- supersedes:: [[note-first]]\n")
	write("assertions/note-third.md", "---\nid: a-third\nheadline: Third note\nstatus: active\nprovenance: {source: third, locator: L2}\n---\nThird note\n\n## Connections\n\n- supersedes:: [[note-second]]\n")
	write("assertions/v1/account.md", "---\nid: A-start\nheadline: Starting account\nstatus: active\n---\nStarting account\n")
	write("assertions/v2/account.md", "---\nheadline: Middle account\nstatus: active\n---\nMiddle account\n\n## Connections\n\n- supersedes:: [[assertions/v1/account]]\n")
	write("assertions/end.md", "---\nid: A-end\nheadline: Last account\nstatus: active\n---\nLast account\n\n## Connections\n\n- supersedes:: [[assertions/v2/account]]\n")
	run("index")

	t.Run("superseded response emits continuation and follow-through reveals further correction", func(t *testing.T) {
		got, _, raw := runKBTraceRaw(t, binary, root, `{"id":"F06"}`)
		require.Equal(t, "F06", got.Focus.KbID)
		require.Equal(t, []string{"late"}, kbIDs(got.Responses))
		require.Equal(t, "superseded", got.Responses[0].Standing)
		require.NotContains(t, raw, `"final"`, "initial trace must not run extra queries to fetch unseen replacements")
		require.NotContains(t, raw, `"correction-2"`)

		require.Len(t, got.Gaps, 1)
		require.Equal(t, "gap-7", got.Gaps[0].Record)
		require.Equal(t, "evidence", got.Gaps[0].Field)
		require.Equal(t, []string{"ghost"}, got.Gaps[0].Unresolved)
		require.ElementsMatch(t, []string{"verify-alert", "check-report"}, kbIDs(got.Checks))
		for _, chk := range got.Checks {
			require.Equal(t, "pending", checkEvalStatus(t, raw, chk.KbID))
		}

		require.Len(t, got.Next, 1, raw)
		cont := got.Next[0]
		require.Equal(t, "trace", cont.Action)
		require.Equal(t, ".rhizome/modules/kb/scripts/reads/trace.js", cont.Script)
		require.Equal(t, map[string]any{"id": "late"}, cont.Input)
		require.Contains(t, cont.Reason, "late")
		require.Contains(t, cont.Reason, "superseded")
		require.Contains(t, cont.Reason, "without assuming it is resolved")

		follow, followFields, followRaw := runKBTraceRaw(t, binary, root, mustMarshalInput(t, cont.Input))
		require.Equal(t, "late", follow.Focus.KbID)
		require.Equal(t, "superseded", follow.Focus.Standing)
		require.Equal(t, []string{"correction-2"}, kbIDs(follow.Incoming))
		require.True(t, follow.Incoming[0].Direct)
		require.Equal(t, "supersedes", follow.Incoming[0].Predicate)
		require.Equal(t, []string{"final"}, kbIDs(follow.Responses))
		require.Empty(t, follow.Responses[0].Standing)
		require.Contains(t, followRaw, "The alert fired to the wrong mailbox and was still missed.")
		require.NotContains(t, followFields, "next", followRaw)
	})

	t.Run("superseded response already addressed in packet omits continuation", func(t *testing.T) {
		got, fields, raw := runKBTraceRaw(t, binary, root, `{"id":"F08"}`)
		require.ElementsMatch(t, []string{"mid", "settled"}, kbIDs(got.Responses))
		require.NotContains(t, fields, "next", raw)
	})

	t.Run("continuations are bounded and never leak unseen replacement ids", func(t *testing.T) {
		got, _, raw := runKBTraceRaw(t, binary, root, `{"id":"F09"}`)
		require.Len(t, got.Next, 3, raw)
		require.Equal(t, "first 3 of 4", got.Incomplete["next"])
		seen := map[string]bool{}
		for _, entry := range got.Next {
			id, ok := entry.Input["id"].(string)
			require.True(t, ok)
			require.False(t, seen[id], "duplicate continuation id %s", id)
			seen[id] = true
			require.Contains(t, []string{"resp-1", "resp-2", "resp-3", "resp-4"}, id)
		}
		for _, unseen := range []string{"u1", "u2", "u3", "u4"} {
			require.NotContains(t, raw, `"`+unseen+`"`)
		}
	})

	t.Run("markdown assertion chain emits continuation forward and never backward", func(t *testing.T) {
		first, _, raw := runKBTraceRaw(t, binary, root, `{"id":"a-first"}`)
		require.Len(t, first.Next, 1, raw)
		require.Equal(t, map[string]any{"id": "a-second"}, first.Next[0].Input)
		require.NotContains(t, raw, "a-third")

		second, secondFields, secondRaw := runKBTraceRaw(t, binary, root, mustMarshalInput(t, first.Next[0].Input))
		require.Equal(t, "a-second", second.Focus.KbID)
		require.Contains(t, kbIDs(second.Connections), "a-third")
		require.NotContains(t, secondFields, "next", secondRaw)

		_, thirdFields, thirdRaw := runKBTraceRaw(t, binary, root, `{"id":"a-third"}`)
		require.NotContains(t, thirdFields, "next", thirdRaw)
	})

	t.Run("a Markdown response without an ID can be traced by its full path", func(t *testing.T) {
		start, _, raw := runKBTraceRaw(t, binary, root, `{"id":"A-start"}`)
		require.Len(t, start.Next, 1, raw)
		require.Equal(t, "assertions/v2/account", start.Next[0].Input["id"])
		follow, _, raw := runKBTraceRaw(t, binary, root, mustMarshalInput(t, start.Next[0].Input))
		require.NotNil(t, follow.Focus, raw)
		require.Equal(t, "assertions/v2/account.md", follow.Focus.NotePath)
		require.Contains(t, kbIDs(follow.Connections), "A-end")
	})

	t.Run("trace.js makes no extra ontology queries beyond kb.trace", func(t *testing.T) {
		script := string(mustReadFile(t, filepath.Join(root, ".rhizome/modules/kb/scripts/reads/trace.js")))
		code := `
const { pathToFileURL } = await import('node:url');
const kb = await import(pathToFileURL(process.cwd() + '/.rhizome/modules/kb/scripts/reads/lib/evidence.mjs').href);
const count = async (fn) => {
  let queries = 0;
  const wrapped = { ...rzm, ontologyQuery: (arg) => { queries += 1; return rzm.ontologyQuery(arg); } };
  const result = await fn(wrapped);
  return { queries, hasNext: Array.isArray(result?.next) && result.next.length > 0 };
};
const direct = await count((client) => kb.trace(client, { id: 'F06' }));
const viaScript = await count(async (rzm) => {
  const input = { id: 'F06' };
` + script + `
});
return { direct, viaScript };
`
		out := run("agent", "code", "execute", "--inline", "--code", code)
		var decoded struct {
			Result struct {
				Direct    struct{ Queries int }
				ViaScript struct {
					Queries int
					HasNext bool
				}
			}
		}
		require.NoError(t, json.Unmarshal([]byte(out), &decoded), out)
		require.Greater(t, decoded.Result.Direct.Queries, 0)
		require.Equal(t, decoded.Result.Direct.Queries, decoded.Result.ViaScript.Queries)
		require.True(t, decoded.Result.ViaScript.HasNext)
	})
}

func checkEvalStatus(t *testing.T, raw, kbID string) string {
	t.Helper()
	var payload struct {
		Checks []struct {
			KbID       string `json:"kbId"`
			EvalStatus string `json:"evalStatus"`
		} `json:"checks"`
	}
	require.NoError(t, json.Unmarshal([]byte(raw), &payload))
	for _, chk := range payload.Checks {
		if chk.KbID == kbID {
			return chk.EvalStatus
		}
	}
	t.Fatalf("check %s not found in %s", kbID, raw)
	return ""
}

func TestInstalledKBTraceContinuationRespectsProductAndAudienceScope(t *testing.T) {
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
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(body), 0o644))
	}

	write(".kb/config/vault.md", "---\nproductMode: multi-flat\nproducts: [\"clinic\", \"depot\"]\n---\n")
	write("sources/clinic.md", "---\nid: s-clinic\nproducts: [clinic]\npath: sources/_raw/clinic.txt\n---\nClinic notes\n")
	write("sources/_raw/clinic.txt", "Clinic initial gap.\nClinic late alert.\nClinic final mailbox finding.\n")
	write("sources/depot.md", "---\nid: s-depot\nproducts: [depot]\npath: sources/_raw/depot.txt\n---\nDepot notes\n")
	write("sources/_raw/depot.txt", "Depot private secret.\n")

	write("model/clinic.yaml", `items:
  - {id: F06, kind: step, name: Route clinic intake, products: [clinic]}
  - {id: F10, kind: step, name: Confirm clinic handoff, products: [clinic]}
claims:
  - {id: gap-7, headline: Clinic missing alert, status: superseded, subjects: [F06], products: [clinic], provenance: {source: s-clinic, locator: L1}}
  - {id: c-late, predicate: supersedes, subjects: [late], objects: [gap-7], products: [clinic]}
  - {id: late, headline: Clinic alert arrived late, status: active, products: [clinic], provenance: {source: s-clinic, locator: L2}}
  - {id: c-final, predicate: supersedes, subjects: [clinic-final], objects: [late], products: [clinic]}
  - {id: clinic-final, headline: Clinic alert went to wrong mailbox, status: active, products: [clinic], provenance: {source: s-clinic, locator: L3}}
  - {id: gap-10, headline: Clinic handoff delayed, status: superseded, subjects: [F10], products: [clinic], provenance: {source: s-clinic, locator: L1}}
  - {id: c-handoff, predicate: supersedes, subjects: [clinic-only], objects: [gap-10], products: [clinic]}
  - {id: clinic-only, headline: Clinic handoff completed late, status: active, products: [clinic], provenance: {source: s-clinic, locator: L2}}
`)
	write("model/depot.yaml", `claims:
  - {id: depot-override, predicate: supersedes, subjects: [depot-secret], objects: [late], products: [depot]}
  - {id: depot-secret, headline: Depot confidential override, status: active, products: [depot], provenance: {source: s-depot, locator: L1}}
  - {id: depot-cross, predicate: supersedes, subjects: [depot-only], objects: [clinic-only], products: [depot]}
  - {id: depot-only, headline: Depot replacement, status: active, products: [depot], provenance: {source: s-depot, locator: L1}}
`)
	run("index")

	t.Run("continuation preserves kbProducts and audience and never leaks other products", func(t *testing.T) {
		got, _, raw := runKBTraceRaw(t, binary, root, `{"id":"F06","kbProducts":["clinic"],"audience":"internal"}`)
		require.Len(t, got.Next, 1, raw)
		require.Equal(t, map[string]any{
			"id":         "late",
			"kbProducts": []any{"clinic"},
			"audience":   "internal",
		}, got.Next[0].Input)
		for _, forbidden := range []string{"depot-override", "depot-secret", "Depot confidential", "clinic-final"} {
			require.NotContains(t, raw, forbidden)
		}

		follow, followFields, followRaw := runKBTraceRaw(t, binary, root, mustMarshalInput(t, got.Next[0].Input))
		require.Equal(t, "late", follow.Focus.KbID)
		require.Equal(t, []string{"c-final"}, kbIDs(follow.Incoming))
		require.Equal(t, []string{"clinic-final"}, kbIDs(follow.Responses))
		require.Contains(t, followRaw, "Clinic final mailbox finding.")
		require.NotContains(t, followFields, "next", followRaw)
		for _, forbidden := range []string{"depot-override", "depot-secret", "Depot confidential", "Depot private secret"} {
			require.NotContains(t, followRaw, forbidden)
		}
	})

	t.Run("continuation preserves product alias filter", func(t *testing.T) {
		got, _, raw := runKBTraceRaw(t, binary, root, `{"id":"F06","product":"clinic"}`)
		require.Len(t, got.Next, 1, raw)
		require.Equal(t, map[string]any{"id": "late", "product": "clinic"}, got.Next[0].Input)

		follow, followFields, followRaw := runKBTraceRaw(t, binary, root, mustMarshalInput(t, got.Next[0].Input))
		require.Equal(t, []string{"clinic-final"}, kbIDs(follow.Responses))
		require.NotContains(t, followFields, "next", followRaw)
		require.NotContains(t, followRaw, "depot-secret")
	})

	t.Run("out-of-scope supersession in another product emits no continuation", func(t *testing.T) {
		got, fields, raw := runKBTraceRaw(t, binary, root, `{"id":"F10","kbProducts":["clinic"]}`)
		require.Equal(t, []string{"clinic-only"}, kbIDs(got.Responses))
		require.Empty(t, got.Responses[0].Standing)
		require.NotContains(t, fields, "next", raw)
		for _, forbidden := range []string{"depot-cross", "depot-only", "Depot replacement"} {
			require.NotContains(t, raw, forbidden)
		}
	})

	t.Run("client audience remains refused", func(t *testing.T) {
		refused := runKBCommand(t, binary, root, "trace.js", `{"id":"F06","kbProducts":["clinic"],"audience":"client"}`)
		combined := refused.stdout + refused.stderr
		require.Contains(t, combined, "inquire.js")
		for _, forbidden := range []string{"late", "clinic-final", "depot-secret"} {
			require.NotContains(t, combined, forbidden)
		}
	})
}
