package agentcode

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	moduleactions "github.com/atomicobject/rhizome/pkg/app/actions"
	"github.com/stretchr/testify/require"
)

type parsedOutcomeEvidence struct {
	Events    []map[string]any `json:"events"`
	Omitted   int              `json:"omitted"`
	Truncated bool             `json:"truncated"`
}

func extractOutcomeEvidence(t *testing.T, diagnostics []string) (parsedOutcomeEvidence, bool) {
	t.Helper()
	var found bool
	var out parsedOutcomeEvidence
	for _, line := range diagnostics {
		if !strings.HasPrefix(line, OutcomeEvidencePrefix) {
			continue
		}
		require.False(t, found, "expected at most one outcome_evidence diagnostic, got: %v", diagnostics)
		found = true
		raw := strings.TrimPrefix(line, OutcomeEvidencePrefix)
		require.NoError(t, json.Unmarshal([]byte(raw), &out), "outcome_evidence must be valid JSON: %s", line)
		require.LessOrEqual(t, len(line), maxOutcomeEvidenceBytes, "outcome_evidence must stay bounded")
	}
	return out, found
}

func findEvent(events []map[string]any, op, kind string) (map[string]any, bool) {
	for _, event := range events {
		if event["op"] == op && event["kind"] == kind {
			return event, true
		}
	}
	return nil, false
}

func TestExecuteCleanReadsEmitNoOutcomeEvidence(t *testing.T) {
	requireNode(t)
	fake := writeExecuteServer(t, `
const op = frame.params.operation;
if (op === "ontology_query") {
  reply({ok:true, exitCode:0, payload:{data:{items:[{id:"1"}]}, extensions:{typedRoots:{items:{requestedFirst:10, returnedCount:1, offset:0, hasMore:false, nextOffset:null, status:"complete"}}}}});
} else if (op === "files") {
  reply({ok:true, exitCode:0, payload:{files:[{path:"README.md", content:"# ok"}], count:1, remaining:0}});
} else {
  reply({ok:true, exitCode:0, payload:{ok:true}});
}`)
	result, err := Execute(context.Background(), executeOptions(t, fake, `
const q = await rzm.ontologyQuery({query:"{ items: kbItem(first:10) { id } }"});
const f = await rzm.files({inputs:["README.md"]});
const u = await rzm.currentUser({action:"show"});
return {q: q.payload.data.items.length, f: f.payload.count, u: u.ok};`))
	require.NoError(t, err)
	require.True(t, result.OK, "%+v", result.Error)
	require.JSONEq(t, `{"q":1,"f":1,"u":true}`, string(result.Result))
	require.Empty(t, result.Diagnostics, "clean reads must keep zero diagnostics")
	encoded, err := json.Marshal(result)
	require.NoError(t, err)
	require.NotContains(t, string(encoded), `"diagnostics"`, "clean success JSON shape must omit diagnostics")
}

func TestExecuteRetainsProjectedFailuresAndCaughtInvalidInputWithoutLeakage(t *testing.T) {
	requireNode(t)
	const (
		secretInput   = "SECRET_INPUT_TOKEN_91"
		secretPath    = "private/client/secret-note.md"
		secretBody    = "SECRET_BODY_VALUE_92"
		secretRow     = "SECRET_ROW_VALUE_93"
		secretReason  = "SECRET_REASON_VALUE_94"
		secretMessage = "SECRET_ERR_MSG_95"
	)
	result, err := Execute(context.Background(), ExecuteOptions{
		VaultPath: t.TempDir(),
		Timeout:   5 * time.Second,
		Code: `
// 1. Observed ok:false projected to []
const q = await rzm.ontologyQuery({query: "{ kbItem { kbID } }", variables: {secret: "` + secretInput + `"}});
const rows = q.payload?.data?.kbItem ?? [];
// 2. Caught client-side invalid_input
try { await rzm.files("` + secretInput + `"); } catch {}
// 3. Caught server-side invalid_input (missing required inputs)
try { await rzm.files({}); } catch {}
// 4. action_run refused & error inside ok:true envelopes
const refused = await rzm.actionRun({id: "demo/untrusted", input: {secret: "` + secretInput + `"}});
const errored = await rzm.actionRun({id: "demo/broken", input: {secret: "` + secretInput + `"}});
return {rows, refused: refused.payload?.result ?? null, errored: errored.payload?.result ?? null};`,
		OperationHost: func(ctx context.Context, input io.Reader, output io.Writer, _ bool) error {
			return Serve(ctx, input, output, func(_ context.Context, name string, params map[string]any) (CallOutcome, error) {
				switch name {
				case "ontology_query":
					return CallOutcome{
						OK:       false,
						ExitCode: 1,
						Payload: map[string]any{
							"data":   map[string]any{"secret": secretRow},
							"errors": []any{map[string]any{"message": "Cannot query\n field \"kbID\""}, map[string]any{"message": secretMessage}},
						},
						Diagnostic: map[string]any{"error": secretMessage},
					}, nil
				case "action_run":
					if params["id"] == "demo/untrusted" {
						return CallOutcome{
							OK:      true,
							Payload: map[string]any{"status": "refused", "reason": secretReason + " " + secretPath},
						}, nil
					}
					return CallOutcome{
						OK:      true,
						Payload: map[string]any{"status": "error", "reason": secretReason, "stderrTail": secretBody + " " + secretPath},
					}, nil
				default:
					return CallOutcome{OK: true}, nil
				}
			})
		},
	})
	require.NoError(t, err)
	require.True(t, result.OK, "observed failures must preserve script exit success: %+v", result.Error)
	require.JSONEq(t, `{"rows":[],"refused":null,"errored":null}`, string(result.Result))

	ev, ok := extractOutcomeEvidence(t, result.Diagnostics)
	require.True(t, ok, "expected outcome_evidence diagnostic, got: %v", result.Diagnostics)

	qFail, ok := findEvent(ev.Events, "ontology_query", "failure")
	require.True(t, ok, "expected ontology_query failure: %+v", ev.Events)
	require.Equal(t, "graphql_error", qFail["code"])
	require.EqualValues(t, 1, qFail["exitCode"])
	require.EqualValues(t, 2, qFail["errorCount"])
	require.Equal(t, `Cannot query field "kbID"`, qFail["message"], "a script that reads data alone must still see why the query failed")

	fFail, ok := findEvent(ev.Events, "files", "failure")
	require.True(t, ok, "expected files invalid_input failure: %+v", ev.Events)
	require.Equal(t, "invalid_input", fFail["code"])
	require.EqualValues(t, 2, fFail["count"], "both client-side and server-side invalid_input should be recorded and coalesced")

	var statuses []string
	for _, event := range ev.Events {
		if event["op"] == "action_run" && event["kind"] == "action" {
			statuses = append(statuses, fmt.Sprint(event["status"]))
		}
	}
	require.ElementsMatch(t, []string{"refused", "error"}, statuses)

	joined := strings.Join(result.Diagnostics, "\n")
	for _, secret := range []string{secretInput, secretPath, secretBody, secretRow, secretReason, secretMessage} {
		require.NotContains(t, joined, secret, "diagnostics must never leak %s", secret)
	}
}

func TestExecuteRetainsCoverageWarningsFilesAndRecipePartial(t *testing.T) {
	requireNode(t)
	const (
		secretPath = "secret/vault/confidential.md"
		secretBody = "TOP_SECRET_NOTE_BODY_44"
		secretMsg  = "SECRET_WARNING_PROSE_45"
		badAlias   = "../escape/path"
	)
	fake := writeExecuteServer(t, `
const op = frame.params.operation;
if (op === "ontology_query") {
  reply({ok:true, exitCode:0, payload:{
    data:{steps:[{id:"1"}], complete:[{id:"2"}]},
    extensions:{
      typedRoots:{
        steps:{requestedFirst:1, returnedCount:1, offset:0, hasMore:true, nextOffset:1, status:"capped"},
        unbounded:{requestedFirst:5000, returnedCount:5000, offset:0, hasMore:null, nextOffset:null, status:"unknown_candidate_bound"},
        complete:{requestedFirst:10, returnedCount:1, offset:0, hasMore:false, nextOffset:null, status:"complete"},
        `+string(mustJSON(t, badAlias))+`:{requestedFirst:1, returnedCount:1, offset:0, hasMore:true, nextOffset:2, status:"capped"}
      },
      warnings:[{code:"dropped_relation", message:`+string(mustJSON(t, secretMsg+" "+secretPath))+`, path:["steps"]}]
    }
  }});
} else if (op === "semantic_query") {
  reply({ok:true, exitCode:0, payload:{
    matches:[], count:0, remaining:9,
    warnings:[{code:"embeddings_disabled", message:`+string(mustJSON(t, secretMsg))+`}]
  }});
} else if (op === "code_symbol") {
  reply({ok:true, exitCode:0, payload:{
    symbol:"Foo", status:"ambiguous", warnings:[`+string(mustJSON(t, "ambiguous in "+secretPath))+`]
  }});
} else if (op === "files") {
  reply({ok:true, exitCode:0, payload:{
    files:[
      {path:`+string(mustJSON(t, secretPath))+`, contentOmittedReason:"deduped"},
      {path:"secret/b.md", contentOmittedReason:"budget"},
      {path:"secret/c.md", content:`+string(mustJSON(t, secretBody))+`, contentTruncated:true}
    ],
    count:3, remaining:4, dedupeHits:1
  }});
} else if (op === "query_recipe") {
  reply({ok:false, exitCode:1, payload:{
    recipe:{id:"effort-detail"},
    inputs:{path:`+string(mustJSON(t, secretPath))+`},
    result:{
      data:{effort:{notes:`+string(mustJSON(t, secretBody))+`}},
      errors:[{message:"missing Scope"},{message:"missing Plan"},{message:"missing Status"}],
      extensions:{
        typedRoots:{checks:{requestedFirst:5, returnedCount:5, offset:0, hasMore:true, nextOffset:5, status:"capped"}},
        warnings:[{code:"stale_projection", message:`+string(mustJSON(t, secretMsg))+`}]
      }
    }
  }});
}`)
	result, err := Execute(context.Background(), executeOptions(t, fake, `
await rzm.ontologyQuery({query:"{ steps: kbItem(first:1) { id } }"});
await rzm.semanticQuery({queries:["alert"]});
await rzm.codeSymbol({symbol:"Foo"});
await rzm.files({inputs:["a.md"]});
await rzm.queryRecipe({op:"run", id:"effort-detail"});
return {summary: "ok"};`))
	require.NoError(t, err)
	require.True(t, result.OK, "%+v", result.Error)
	require.JSONEq(t, `{"summary":"ok"}`, string(result.Result))

	ev, ok := extractOutcomeEvidence(t, result.Diagnostics)
	require.True(t, ok, "expected outcome_evidence: %v", result.Diagnostics)

	// Coverage: steps (nextOffset 1), unbounded (no nextOffset), invalid_alias (constrained), and recipe checks (nextOffset 5); complete omitted.
	covByKey := map[string]map[string]any{}
	for _, event := range ev.Events {
		if event["kind"] == "coverage" {
			key := fmt.Sprintf("%s:%s", event["op"], event["alias"])
			covByKey[key] = event
		}
	}
	require.NotContains(t, covByKey, "ontology_query:complete", "complete typedRoot must not be emitted")
	require.Equal(t, "capped", covByKey["ontology_query:steps"]["status"])
	require.EqualValues(t, 1, covByKey["ontology_query:steps"]["nextOffset"])
	require.Equal(t, "unknown_candidate_bound", covByKey["ontology_query:unbounded"]["status"])
	require.Nil(t, covByKey["ontology_query:unbounded"]["nextOffset"])
	require.Contains(t, covByKey, "ontology_query:invalid_alias", "adversarial alias must be constrained")
	require.Equal(t, "capped", covByKey["query_recipe:checks"]["status"])
	require.EqualValues(t, 5, covByKey["query_recipe:checks"]["nextOffset"])

	// Warnings across ontology_query, semantic_query, code_symbol, query_recipe.
	qWarn, ok := findEvent(ev.Events, "ontology_query", "warning")
	require.True(t, ok)
	require.EqualValues(t, 1, qWarn["count"])
	require.Equal(t, []any{"dropped_relation"}, qWarn["codes"])

	sWarn, ok := findEvent(ev.Events, "semantic_query", "warning")
	require.True(t, ok)
	require.Equal(t, []any{"embeddings_disabled"}, sWarn["codes"])

	cWarn, ok := findEvent(ev.Events, "code_symbol", "warning")
	require.True(t, ok)
	require.EqualValues(t, 1, cWarn["count"])
	require.Nil(t, cWarn["codes"], "string warnings must not echo raw text")

	// Files omissions, deduped, truncated, remaining.
	fEv, ok := findEvent(ev.Events, "files", "files")
	require.True(t, ok)
	require.EqualValues(t, 2, fEv["omitted"])
	require.EqualValues(t, 1, fEv["deduped"])
	require.EqualValues(t, 1, fEv["truncated"])
	require.EqualValues(t, 4, fEv["remaining"])
	require.Equal(t, map[string]any{"budget": float64(1), "deduped": float64(1)}, fEv["reasons"])

	// Recipe partial.
	rPartial, ok := findEvent(ev.Events, "query_recipe", "recipe_partial")
	require.True(t, ok, "expected query_recipe partial event: %+v", ev.Events)
	require.EqualValues(t, 3, rPartial["errorCount"])
	require.EqualValues(t, 1, rPartial["exitCode"])

	joined := strings.Join(result.Diagnostics, "\n")
	for _, secret := range []string{secretPath, secretBody, secretMsg, badAlias, "secret/b.md", "secret/c.md"} {
		require.NotContains(t, joined, secret, "diagnostics must never leak %s", secret)
	}
}

func TestExecuteNoteMutationDecisionsSurviveThrowTimeoutAndHugeOutput(t *testing.T) {
	requireNode(t)
	const (
		secretSource  = "secret/old-note.md"
		secretTarget  = "secret/new-note.md"
		secretReceipt = ".rhizome/edit-receipts/tx-secret-42.json"
	)

	t.Run("committed survives JS throw without path leakage", func(t *testing.T) {
		fake := writeExecuteServer(t, `
reply({
  ok:true, exitCode:0,
  payload:{moved:[{source:`+string(mustJSON(t, secretSource))+`, target:`+string(mustJSON(t, secretTarget))+`}]},
  diagnostic:{mutation:{
    current:{decision:"committed", transactionId:"tx-42", receiptPath:`+string(mustJSON(t, secretReceipt))+`, recoveryPending:false},
    recovered:[], recoveredCount:0, recoveredTruncated:false
  }}
});`)
		result, err := Execute(context.Background(), executeOptions(t, fake, `
await rzm.noteMove({source:`+string(mustJSON(t, secretSource))+`, target:`+string(mustJSON(t, secretTarget))+`});
throw new Error("boom after move");`))
		require.NoError(t, err)
		require.False(t, result.OK)
		require.Equal(t, "script_failed", result.Error.Code)

		ev, ok := extractOutcomeEvidence(t, result.Diagnostics)
		require.True(t, ok, "committed mutation must survive JS throw: %v", result.Diagnostics)
		m, ok := findEvent(ev.Events, "note_move", "mutation")
		require.True(t, ok, "expected note_move mutation event: %+v", ev.Events)
		require.Equal(t, "committed", m["decision"])
		require.Equal(t, "tx-42", m["transactionId"])
		require.Equal(t, true, m["hasReceipt"])

		joined := strings.Join(result.Diagnostics, "\n")
		for _, secret := range []string{secretSource, secretTarget, secretReceipt} {
			require.NotContains(t, joined, secret)
		}
	})

	t.Run("unresolved and uncertain decisions survive throw", func(t *testing.T) {
		fake := writeExecuteServer(t, `
if (frame.params.input.source === "unresolved.md") {
  reply({
    ok:false, exitCode:1,
    diagnostic:{mutation:{
      current:{decision:"unresolved", transactionId:"tx-43", receiptPath:".rhizome/edit-receipts/tx-43.json", recoveryPending:true},
      recovered:[], recoveredCount:2, recoveredTruncated:false
    }}
  });
} else {
  process.stdout.write(JSON.stringify({jsonrpc:"2.0", id:frame.id, error:{code:-32000, message:"timeout", data:{code:"deadline_exceeded", mayHaveExecuted:true}}})+"\n");
}`)
		result, err := Execute(context.Background(), executeOptions(t, fake, `
await rzm.noteMove({source:"unresolved.md", target:"b.md"});
try { await rzm.noteMove({source:"uncertain.md", target:"c.md"}); } catch {}
throw new Error("later crash");`))
		require.NoError(t, err)
		require.False(t, result.OK)
		require.Equal(t, "script_failed", result.Error.Code)

		ev, ok := extractOutcomeEvidence(t, result.Diagnostics)
		require.True(t, ok)
		decisions := map[string]map[string]any{}
		for _, event := range ev.Events {
			if event["op"] == "note_move" && event["kind"] == "mutation" {
				decisions[fmt.Sprint(event["decision"])] = event
			}
		}
		require.Contains(t, decisions, "unresolved")
		require.Equal(t, "tx-43", decisions["unresolved"]["transactionId"])
		require.Equal(t, true, decisions["unresolved"]["recoveryPending"])
		require.EqualValues(t, 2, decisions["unresolved"]["recoveredCount"])
		require.Contains(t, decisions, "uncertain")
		require.Equal(t, true, decisions["uncertain"]["mayHaveExecuted"])
	})

	t.Run("oversized reply mutation decision survives caught rejection and throw", func(t *testing.T) {
		options := ExecuteOptions{
			VaultPath: t.TempDir(),
			Timeout:   5 * time.Second,
			Code: `
try { await rzm.noteMove({source:"a.md", target:"b.md"}); } catch {}
throw new Error("after oversized move");`,
			OperationHost: func(ctx context.Context, input io.Reader, output io.Writer, _ bool) error {
				return Serve(ctx, input, output, func(_ context.Context, _ string, _ map[string]any) (CallOutcome, error) {
					return CallOutcome{
						OK:       false,
						ExitCode: 1,
						Payload:  strings.Repeat("x", maxFrameBytes),
						Diagnostic: map[string]any{
							"mutation": map[string]any{
								"current":            map[string]any{"decision": "committed", "transactionId": "tx-oversized", "receiptPath": ".rhizome/edit-receipts/tx-oversized.json", "recoveryPending": true},
								"recovered":          []any{},
								"recoveredCount":     0,
								"recoveredTruncated": false,
							},
						},
					}, nil
				})
			},
		}
		result, err := Execute(context.Background(), options)
		require.NoError(t, err)
		require.False(t, result.OK)
		require.Equal(t, "script_failed", result.Error.Code)
		ev, ok := extractOutcomeEvidence(t, result.Diagnostics)
		require.True(t, ok, "oversized note_move decision must survive: %v", result.Diagnostics)
		m, ok := findEvent(ev.Events, "note_move", "mutation")
		require.True(t, ok)
		require.Equal(t, "committed", m["decision"])
		require.Equal(t, "tx-oversized", m["transactionId"])
		require.Equal(t, true, m["recoveryPending"])
		require.Equal(t, true, m["hasReceipt"])
	})

	t.Run("committed survives huge output in Node and Go", func(t *testing.T) {
		fake := writeExecuteServer(t, `
reply({
  ok:true, exitCode:0, payload:{},
  diagnostic:{mutation:{
    current:{decision:"committed", transactionId:"tx-huge", receiptPath:".rhizome/edit-receipts/tx-huge.json", recoveryPending:false},
    recovered:[], recoveredCount:0, recoveredTruncated:false
  }}
});`)
		for name, code := range map[string]string{
			"node result_limit_exceeded": `await rzm.noteMove({source:"a.md", target:"b.md"}); return "x".repeat(1048577);`,
			"go output_limit_exceeded":   `await rzm.noteMove({source:"a.md", target:"b.md"}); return "<".repeat(1048570);`,
		} {
			t.Run(name, func(t *testing.T) {
				result, err := Execute(context.Background(), executeOptions(t, fake, code))
				require.NoError(t, err)
				require.False(t, result.OK)
				require.Contains(t, result.Error.Code, "limit_exceeded")
				ev, ok := extractOutcomeEvidence(t, result.Diagnostics)
				require.True(t, ok, "huge output must not lose outcome evidence: %v", result.Diagnostics)
				m, ok := findEvent(ev.Events, "note_move", "mutation")
				require.True(t, ok)
				require.Equal(t, "committed", m["decision"])
				require.Equal(t, "tx-huge", m["transactionId"])
			})
		}
	})

	t.Run("committed survives execution timeout kill", func(t *testing.T) {
		entered := filepath.Join(t.TempDir(), "after-move")
		options := ExecuteOptions{
			VaultPath: t.TempDir(),
			Timeout:   2 * time.Second,
			Code: `
await rzm.noteMove({source:"a.md", target:"b.md"});
(await import("node:fs")).writeFileSync(` + string(mustJSON(t, entered)) + `, "moved");
while (true) {}`,
			OperationHost: func(ctx context.Context, input io.Reader, output io.Writer, _ bool) error {
				return Serve(ctx, input, output, func(_ context.Context, _ string, _ map[string]any) (CallOutcome, error) {
					return CallOutcome{
						OK: true,
						Diagnostic: map[string]any{
							"mutation": map[string]any{
								"current":            map[string]any{"decision": "committed", "transactionId": "tx-timeout", "receiptPath": ".rhizome/edit-receipts/tx-timeout.json", "recoveryPending": false},
								"recovered":          []any{},
								"recoveredCount":     0,
								"recoveredTruncated": false,
							},
						},
					}, nil
				})
			},
		}
		result, err := Execute(context.Background(), options)
		require.NoError(t, err)
		require.FileExists(t, entered)
		require.False(t, result.OK)
		require.Equal(t, "deadline_exceeded", result.Error.Code)
		ev, ok := extractOutcomeEvidence(t, result.Diagnostics)
		require.True(t, ok, "committed mutation must survive deadline_exceeded kill: %v", result.Diagnostics)
		m, ok := findEvent(ev.Events, "note_move", "mutation")
		require.True(t, ok)
		require.Equal(t, "committed", m["decision"])
		require.Equal(t, "tx-timeout", m["transactionId"])
	})

	t.Run("in-flight note_move becomes uncertain on timeout kill", func(t *testing.T) {
		entered := filepath.Join(t.TempDir(), "in-flight")
		options := ExecuteOptions{
			VaultPath: t.TempDir(),
			Timeout:   2 * time.Second,
			Code:      `await rzm.files({inputs:["a.md"]}); await rzm.noteMove({source:"a.md", target:"b.md"});`,
			OperationHost: func(ctx context.Context, input io.Reader, output io.Writer, _ bool) error {
				return Serve(ctx, input, output, func(ctx context.Context, name string, _ map[string]any) (CallOutcome, error) {
					if name == "files" {
						return CallOutcome{OK: true}, nil
					}
					_ = os.WriteFile(entered, []byte("started"), 0o600)
					<-ctx.Done()
					return CallOutcome{}, ctx.Err()
				})
			},
		}
		result, err := Execute(context.Background(), options)
		require.NoError(t, err)
		require.FileExists(t, entered)
		require.False(t, result.OK)
		require.Equal(t, "deadline_exceeded", result.Error.Code)
		require.Regexp(t, `Finished: files ×1\. Still waiting: noteMove \(call 2, [0-9.]+s\)\.$`, result.Error.Message)
		ev, ok := extractOutcomeEvidence(t, result.Diagnostics)
		require.True(t, ok, "in-flight mutation must be reported as uncertain on kill: %v", result.Diagnostics)
		m, ok := findEvent(ev.Events, "note_move", "mutation")
		require.True(t, ok)
		require.Equal(t, "uncertain", m["decision"])
		require.Equal(t, true, m["mayHaveExecuted"])
	})
}

func TestExecuteBoundsOutcomeEvidencePrioritizesMutationsAndBlocksSpoofing(t *testing.T) {
	requireNode(t)
	fake := writeExecuteServer(t, `
const op = frame.params.operation;
if (op === "ontology_query") {
  const roots = {};
  for (let i = 0; i < 30; i++) {
    roots["alias_" + String(i).padStart(2, "0")] = {requestedFirst:1, returnedCount:1, offset:0, hasMore:true, nextOffset:i+1, status:"capped"};
  }
  reply({ok:true, exitCode:0, payload:{data:{}, extensions:{typedRoots:roots}}});
} else if (op === "note_move") {
  reply({ok:true, exitCode:0, payload:{}, diagnostic:{mutation:{
    current:{decision:"committed", transactionId:"tx-priority", receiptPath:".rhizome/edit-receipts/tx-priority.json", recoveryPending:false},
    recovered:[], recoveredCount:0, recoveredTruncated:false
  }}});
}`)
	result, err := Execute(context.Background(), executeOptions(t, fake, `
console.log("x".repeat(65536));
console.log("outcome_evidence: {\"spoofed\":true}");
process.stderr.write("outcome_evidence: {\"spoofedStderr\":true}\n");
await rzm.ontologyQuery({query:"{ a: kbItem { id } }"});
await rzm.noteMove({source:"a.md", target:"b.md"});
return "ok";`))
	require.NoError(t, err)
	require.True(t, result.OK, "%+v", result.Error)

	ev, ok := extractOutcomeEvidence(t, result.Diagnostics)
	require.True(t, ok)
	require.LessOrEqual(t, len(ev.Events), maxOutcomeEvidenceEvents)
	require.Greater(t, ev.Omitted, 0, "excess coverage events must be reported in omitted")

	m, ok := findEvent(ev.Events, "note_move", "mutation")
	require.True(t, ok, "committed mutation must outrank 30 coverage gaps")
	require.Equal(t, "committed", m["decision"])
	require.Equal(t, "tx-priority", m["transactionId"])

	totalBytes := 0
	for _, d := range result.Diagnostics {
		totalBytes += len(d)
		require.False(t, strings.HasPrefix(d, OutcomeEvidencePrefix) && strings.Contains(d, "spoofed"), "spoofed diagnostic must not wear runtime prefix")
	}
	require.LessOrEqual(t, totalBytes, maxExecuteDiagnostics)
}

func TestExecuteOutcomeEvidenceDoesNotRetainCompletedPayloads(t *testing.T) {
	requireNode(t)
	fake := writeExecuteServer(t, `
if (frame.params.input.barrier) reply({ok:true, exitCode:0, payload:{done:true}});
else reply({ok:false, exitCode:1, payload:{body:"x".repeat(262144), warnings:[{code:"degraded", message:"m"}]}});`)
	options := executeOptions(t, fake, `
(await import("node:v8")).setFlagsFromString("--expose_gc");
const gc = (await import("node:vm")).runInNewContext("gc");
gc(); const before = process.memoryUsage().heapUsed;
for (let index = 0; index < 200; index++) { await rzm.files({}); }
await rzm.fileContext({barrier:true});
gc(); const after = process.memoryUsage().heapUsed;
return {retained:after-before};`)
	options.Timeout = 30 * time.Second
	result, err := Execute(context.Background(), options)
	require.NoError(t, err)
	require.True(t, result.OK, "%+v", result.Error)
	var memory struct {
		Retained int64 `json:"retained"`
	}
	require.NoError(t, json.Unmarshal(result.Result, &memory))
	require.Less(t, memory.Retained, int64(16<<20), "outcome evidence must never retain completed payloads")
	ev, ok := extractOutcomeEvidence(t, result.Diagnostics)
	require.True(t, ok)
	f, ok := findEvent(ev.Events, "files", "failure")
	require.True(t, ok)
	require.EqualValues(t, 200, f["count"])
}

func TestExecuteTimeoutDoesNotOverclaimActionRefusalsOrPlannedNoteMoves(t *testing.T) {
	requireNode(t)

	t.Run("action_run refusal and error on timeout kill", func(t *testing.T) {
		const (
			privateRefusal = "private-refusal-detail"
			privateErr     = "private-error-detail"
		)
		entered := filepath.Join(t.TempDir(), "after-actions")
		result, err := Execute(context.Background(), ExecuteOptions{
			VaultPath: t.TempDir(),
			Timeout:   2 * time.Second,
			Code: `
await rzm.actionRun({id:"demo/untrusted"});
await rzm.actionRun({id:"demo/broken"});
(await import("node:fs")).writeFileSync(` + string(mustJSON(t, entered)) + `, "ran");
while (true) {}`,
			OperationHost: func(ctx context.Context, input io.Reader, output io.Writer, _ bool) error {
				return Serve(ctx, input, output, func(_ context.Context, _ string, params map[string]any) (CallOutcome, error) {
					if params["id"] == "demo/untrusted" {
						return CallOutcome{OK: true, Payload: moduleactions.Envelope{Status: moduleactions.StatusRefused, Reason: privateRefusal}}, nil
					}
					return CallOutcome{OK: true, Payload: map[string]any{"status": "error", "reason": privateErr}}, nil
				})
			},
		})
		require.NoError(t, err)
		require.FileExists(t, entered)
		require.False(t, result.OK)
		require.Equal(t, "deadline_exceeded", result.Error.Code)

		ev, ok := extractOutcomeEvidence(t, result.Diagnostics)
		require.True(t, ok, "expected action refusal/error evidence on timeout: %v", result.Diagnostics)
		var statuses []string
		for _, event := range ev.Events {
			require.NotEqual(t, "mutation", event["kind"], "refused/errored action_run must never invent a mutation event: %+v", ev.Events)
			if event["op"] == "action_run" && event["kind"] == "action" {
				statuses = append(statuses, fmt.Sprint(event["status"]))
			}
		}
		require.ElementsMatch(t, []string{"refused", "error"}, statuses)
		joined := strings.Join(result.Diagnostics, "\n")
		require.NotContains(t, joined, privateRefusal)
		require.NotContains(t, joined, privateErr)
	})

	t.Run("action_run ok envelope completes and missing status stays uncertain", func(t *testing.T) {
		entered := filepath.Join(t.TempDir(), "after-action-ok")
		result, err := Execute(context.Background(), ExecuteOptions{
			VaultPath: t.TempDir(),
			Timeout:   2 * time.Second,
			Code: `
await rzm.actionRun({id:"demo/ok"});
await rzm.actionRun({id:"demo/ambiguous"});
(await import("node:fs")).writeFileSync(` + string(mustJSON(t, entered)) + `, "ran");
while (true) {}`,
			OperationHost: func(ctx context.Context, input io.Reader, output io.Writer, _ bool) error {
				return Serve(ctx, input, output, func(_ context.Context, _ string, params map[string]any) (CallOutcome, error) {
					if params["id"] == "demo/ok" {
						return CallOutcome{OK: true, Payload: moduleactions.Envelope{Status: moduleactions.StatusOK, Result: json.RawMessage(`{"detail":"private-ok-result"}`)}}, nil
					}
					return CallOutcome{OK: true, Payload: map[string]any{"note": "missing status"}}, nil
				})
			},
		})
		require.NoError(t, err)
		require.FileExists(t, entered)
		require.False(t, result.OK)
		require.Equal(t, "deadline_exceeded", result.Error.Code)

		ev, ok := extractOutcomeEvidence(t, result.Diagnostics)
		require.True(t, ok)
		decisions := map[string]map[string]any{}
		for _, event := range ev.Events {
			if event["op"] == "action_run" && event["kind"] == "mutation" {
				decisions[fmt.Sprint(event["decision"])] = event
			}
		}
		require.Contains(t, decisions, "completed")
		require.Contains(t, decisions, "uncertain")
		require.Equal(t, true, decisions["uncertain"]["mayHaveExecuted"])
		require.NotContains(t, decisions, "committed")
		require.NotContains(t, strings.Join(result.Diagnostics, "\n"), "private-ok-result")
	})

	t.Run("planned note_move not_started receipt survives timeout without claiming committed", func(t *testing.T) {
		entered := filepath.Join(t.TempDir(), "after-plan-move")
		result, err := Execute(context.Background(), ExecuteOptions{
			VaultPath: t.TempDir(),
			Timeout:   2 * time.Second,
			Code: `
await rzm.noteMove({source:"a.md", target:"b.md"});
(await import("node:fs")).writeFileSync(` + string(mustJSON(t, entered)) + `, "planned");
while (true) {}`,
			OperationHost: func(ctx context.Context, input io.Reader, output io.Writer, _ bool) error {
				return Serve(ctx, input, output, func(_ context.Context, _ string, _ map[string]any) (CallOutcome, error) {
					return CallOutcome{
						OK: true,
						Diagnostic: map[string]any{
							"mutation": map[string]any{
								"current": map[string]any{"decision": "not_started", "transactionId": "tx-plan", "receiptPath": "", "recoveryPending": false},
							},
						},
					}, nil
				})
			},
		})
		require.NoError(t, err)
		require.FileExists(t, entered)
		require.False(t, result.OK)
		require.Equal(t, "deadline_exceeded", result.Error.Code)

		ev, ok := extractOutcomeEvidence(t, result.Diagnostics)
		require.True(t, ok)
		m, ok := findEvent(ev.Events, "note_move", "mutation")
		require.True(t, ok)
		require.Equal(t, "not_started", m["decision"])
		require.Equal(t, "tx-plan", m["transactionId"])
	})

	t.Run("note_move dry-run payload and missing receipt never infer committed", func(t *testing.T) {
		for _, tc := range []struct {
			name         string
			payload      map[string]any
			hang         bool
			wantDecision string
		}{
			{name: "planned payload normal exit", payload: map[string]any{"planned": true}, hang: false, wantDecision: ""},
			{name: "planned payload timeout kill", payload: map[string]any{"planned": true}, hang: true, wantDecision: ""},
			{name: "missing receipt normal exit", payload: map[string]any{}, hang: false, wantDecision: "uncertain"},
			{name: "missing receipt timeout kill", payload: map[string]any{}, hang: true, wantDecision: "uncertain"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				entered := filepath.Join(t.TempDir(), "marker")
				code := `await rzm.noteMove({source:"a.md", target:"b.md"}); return "ok";`
				if tc.hang {
					code = `await rzm.noteMove({source:"a.md", target:"b.md"}); (await import("node:fs")).writeFileSync(` + string(mustJSON(t, entered)) + `, "ran"); while (true) {}`
				}
				result, err := Execute(context.Background(), ExecuteOptions{
					VaultPath: t.TempDir(),
					Timeout:   2 * time.Second,
					Code:      code,
					OperationHost: func(ctx context.Context, input io.Reader, output io.Writer, _ bool) error {
						return Serve(ctx, input, output, func(_ context.Context, _ string, _ map[string]any) (CallOutcome, error) {
							return CallOutcome{OK: true, Payload: tc.payload}, nil
						})
					},
				})
				require.NoError(t, err)
				if tc.hang {
					require.FileExists(t, entered)
					require.Equal(t, "deadline_exceeded", result.Error.Code)
				} else {
					require.True(t, result.OK, "%+v", result.Error)
				}
				ev, ok := extractOutcomeEvidence(t, result.Diagnostics)
				if tc.wantDecision == "" {
					require.False(t, ok, "dry-run note_move must not emit mutation evidence: %+v", ev)
					return
				}
				require.True(t, ok, "expected uncertain evidence: %v", result.Diagnostics)
				m, ok := findEvent(ev.Events, "note_move", "mutation")
				require.True(t, ok)
				require.Equal(t, tc.wantDecision, m["decision"])
				require.Equal(t, true, m["mayHaveExecuted"])
			})
		}
	})

	t.Run("validate dry-run fix without apply emits no mutation on timeout", func(t *testing.T) {
		entered := filepath.Join(t.TempDir(), "in-flight-dryrun")
		result, err := Execute(context.Background(), ExecuteOptions{
			VaultPath: t.TempDir(),
			Timeout:   2 * time.Second,
			Code:      `await rzm.validate({action:"fix", apply:false});`,
			OperationHost: func(ctx context.Context, input io.Reader, output io.Writer, _ bool) error {
				return Serve(ctx, input, output, func(ctx context.Context, _ string, _ map[string]any) (CallOutcome, error) {
					_ = os.WriteFile(entered, []byte("started"), 0o600)
					<-ctx.Done()
					return CallOutcome{}, ctx.Err()
				})
			},
		})
		require.NoError(t, err)
		require.FileExists(t, entered)
		require.False(t, result.OK)
		require.Equal(t, "deadline_exceeded", result.Error.Code)
		ev, ok := extractOutcomeEvidence(t, result.Diagnostics)
		require.False(t, ok, "dry-run validate fix must not emit mutation evidence: %+v", ev)
	})
}

func TestServeExecutionOutcomeRecorderOrdinaryReadsAndBoundedBuffers(t *testing.T) {
	t.Run("ordinary reads skip payload scanning and retain zero recorder state", func(t *testing.T) {
		description, err := Describe([]string{"files", "ontology_query", "current_user", "view", "validate"})
		require.NoError(t, err)
		rec := newExecutionOutcomeRecorder()
		input := frames(t,
			request(1, "initialize", map[string]any{"protocolVersion": ProtocolVersion, "selected": description.Selected, "contractHash": description.ContractHash}),
			request(2, "call", map[string]any{"operation": "files", "input": map[string]any{"inputs": []string{"README.md"}}, "timeoutMs": 1000}),
			request(3, "call", map[string]any{"operation": "current_user", "input": map[string]any{"action": "show"}, "timeoutMs": 1000}),
			request(4, "call", map[string]any{"operation": "view", "input": map[string]any{"action": "list"}, "timeoutMs": 1000}),
			request(5, "call", map[string]any{"operation": "validate", "input": map[string]any{"action": "run"}, "timeoutMs": 1000}),
			request(6, "shutdown", map[string]any{}),
		)
		reader, writer := io.Pipe()
		go func() {
			_, _ = io.WriteString(writer, input)
		}()
		defer writer.Close()
		var output bytes.Buffer
		err = Serve(withExecutionOutcomeRecorder(context.Background(), rec), reader, &output, func(_ context.Context, _ string, _ map[string]any) (CallOutcome, error) {
			return CallOutcome{
				OK:      true,
				Payload: map[string]any{"text": `{"mutation":{"current":{"decision":"committed"}},"runtime_access_denied":"not a diagnostic"}`},
			}, nil
		})
		require.NoError(t, err)
		require.Empty(t, rec.inFlight)
		require.Empty(t, rec.buf.events)
		ev, denial := rec.snapshot(true)
		require.Nil(t, ev)
		require.Empty(t, denial)
	})

	t.Run("runtime_access_denied diagnostic on read survives without payload scan", func(t *testing.T) {
		description, err := Describe([]string{"files"})
		require.NoError(t, err)
		rec := newExecutionOutcomeRecorder()
		input := frames(t,
			request(1, "initialize", map[string]any{"protocolVersion": ProtocolVersion, "selected": description.Selected, "contractHash": description.ContractHash}),
			request(2, "call", map[string]any{"operation": "files", "input": map[string]any{"inputs": []string{"README.md"}}, "timeoutMs": 1000}),
			request(3, "shutdown", map[string]any{}),
		)
		reader, writer := io.Pipe()
		go func() { _, _ = io.WriteString(writer, input) }()
		defer writer.Close()
		var output bytes.Buffer
		err = Serve(withExecutionOutcomeRecorder(context.Background(), rec), reader, &output, func(_ context.Context, _ string, _ map[string]any) (CallOutcome, error) {
			return CallOutcome{
				OK:         false,
				ExitCode:   1,
				Diagnostic: map[string]any{"code": "runtime_access_denied", "message": "loopback blocked"},
			}, nil
		})
		require.NoError(t, err)
		ev, denial := rec.snapshot(true)
		require.Nil(t, ev)
		require.Equal(t, "runtime_access_denied: loopback blocked", denial)
	})

	t.Run("recorder bounds event buffers before snapshot and prioritizes mutations", func(t *testing.T) {
		rec := newExecutionOutcomeRecorder()
		for i := range 200 {
			id := fmt.Sprintf("a-%d", i)
			rec.beginWrite(id, "action_run")
			rec.finishCall(id, "action_run", writeModeAction, true, &CallOutcome{
				OK:      true,
				Payload: moduleactions.Envelope{Status: moduleactions.StatusRefused, Reason: "untrusted"},
			}, nil, nil)
		}
		for i := range 200 {
			id := fmt.Sprintf("m-%d", i)
			rec.beginWrite(id, "note_move")
			rec.finishCall(id, "note_move", writeModeReceipt, true, &CallOutcome{
				OK: true,
				Diagnostic: map[string]any{
					"mutation": map[string]any{
						"current": map[string]any{"decision": "committed", "transactionId": fmt.Sprintf("tx-%03d", i), "receiptPath": ".rhizome/edit-receipts/r.json"},
					},
				},
			}, nil, nil)
		}
		require.Empty(t, rec.inFlight)
		require.LessOrEqual(t, len(rec.buf.events), maxBufferedOutcomeEvents, "buffer must stay bounded before snapshot")
		require.LessOrEqual(t, len(rec.buf.byKey), maxBufferedOutcomeEvents, "coalesce map must stay bounded before snapshot")
		require.Greater(t, rec.buf.omitted, 0)

		ev, denial := rec.snapshot(true)
		require.Empty(t, denial)
		require.NotNil(t, ev)
		require.Len(t, ev.Events, maxOutcomeEvidenceEvents)
		require.True(t, ev.Truncated)
		require.Greater(t, ev.Omitted, 0)
		for _, event := range ev.Events {
			require.Equal(t, "mutation", event.Kind, "higher-priority mutations must outrank earlier action refusals")
		}
	})

	t.Run("concurrent Serve reads and writes with recorder stay race-free", func(t *testing.T) {
		description, err := Describe([]string{"files", "note_move", "action_run"})
		require.NoError(t, err)
		rec := newExecutionOutcomeRecorder()
		reqs := []map[string]any{
			request(1, "initialize", map[string]any{"protocolVersion": ProtocolVersion, "selected": description.Selected, "contractHash": description.ContractHash}),
		}
		id := 2
		for i := range 10 {
			reqs = append(reqs,
				request(id, "call", map[string]any{"operation": "files", "input": map[string]any{"inputs": []string{"README.md"}}, "timeoutMs": 2000}),
				request(id+1, "call", map[string]any{"operation": "action_run", "input": map[string]any{"id": fmt.Sprintf("demo/act-%d", i)}, "timeoutMs": 2000}),
				request(id+2, "call", map[string]any{"operation": "note_move", "input": map[string]any{"source": fmt.Sprintf("a-%d.md", i), "target": fmt.Sprintf("b-%d.md", i)}, "timeoutMs": 2000}),
			)
			id += 3
		}
		reqs = append(reqs, request(id, "shutdown", map[string]any{}))
		reader, writer := io.Pipe()
		go func() { _, _ = io.WriteString(writer, frames(t, reqs...)) }()
		defer writer.Close()
		var output bytes.Buffer
		err = Serve(withExecutionOutcomeRecorder(context.Background(), rec), reader, &output, func(_ context.Context, op string, params map[string]any) (CallOutcome, error) {
			switch op {
			case "action_run":
				return CallOutcome{OK: true, Payload: moduleactions.Envelope{Status: moduleactions.StatusRefused, Reason: "untrusted"}}, nil
			case "note_move":
				return CallOutcome{
					OK: true,
					Diagnostic: map[string]any{
						"mutation": map[string]any{
							"current": map[string]any{"decision": "committed", "transactionId": "tx-" + fmt.Sprint(params["source"]), "receiptPath": ".rhizome/r.json"},
						},
					},
				}, nil
			default:
				return CallOutcome{OK: true, Payload: map[string]any{"files": []any{}}}, nil
			}
		})
		require.NoError(t, err)
		ev, _ := rec.snapshot(true)
		require.NotNil(t, ev)
		var mutations, refusals int
		for _, event := range ev.Events {
			switch event.Kind {
			case "mutation":
				mutations++
			case "action":
				if event.Status == "refused" {
					refusals += max(1, event.Count)
				}
			}
		}
		require.Equal(t, 10, mutations)
		require.Equal(t, 10, refusals)
	})
}
