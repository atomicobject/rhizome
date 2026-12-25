package agentcode

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/pkg/app/validationrun"
	"github.com/atomicobject/rhizome/pkg/validate"
	"github.com/stretchr/testify/require"
)

func TestProjectedRepairUsesExecutionNotValidationStatus(t *testing.T) {
	requireNode(t)
	for _, tc := range []struct {
		name      string
		ok        bool
		execution *validate.FixExecution
		decision  string
	}{
		{"nothing to repair", true, nil, ""},
		{"issues remain after commit", false, &validate.FixExecution{AppliedTransactions: 1, AppliedWrites: 2, RemainingFindings: 3}, "committed"},
		{"failed transaction", false, &validate.FixExecution{Failed: []string{"one"}}, "uncertain"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := validationrun.ValidationResult{}
			payload.FixExecution = tc.execution
			reply := CallOutcome{OK: tc.ok, Payload: payload}
			recorder := newExecutionOutcomeRecorder()
			recorder.finishCall("1", "validate", writeModeRepair, true, &reply, nil, nil)
			// Both the interrupt fallback and the normal runner see the same result.
			encoded, err := json.Marshal(reply)
			require.NoError(t, err)
			fake := writeExecuteServer(t, "reply("+string(encoded)+");")
			result, err := Execute(context.Background(), executeOptions(t, fake, `await rzm.validate({action:"fix",apply:true});return "done";`))
			require.NoError(t, err)
			require.True(t, result.OK)
			ev, _ := extractOutcomeEvidence(t, result.Diagnostics)
			got, found := findEvent(ev.Events, "validate", "mutation")
			if tc.decision == "" {
				require.False(t, found)
				require.Empty(t, recorder.buf.events)
			} else {
				require.True(t, found)
				require.Equal(t, tc.decision, got["decision"])
				require.Len(t, recorder.buf.events, 1)
				require.Equal(t, tc.decision, recorder.buf.events[0].Decision)
			}
		})
	}
}

func TestEncodingFailureKeepsReceiptsAndIncompletePaths(t *testing.T) {
	requireNode(t)
	fake := writeExecuteServer(t, `
switch (frame.params.operation) {
case "note_move": reply({ok:true,diagnostic:{mutation:{current:{decision:"committed",transactionId:"tx-one"}}}}); break;
case "semantic_query": reply({ok:true,payload:{matches:[],remaining:9}});break;
case "ontology_query": reply({ok:true,payload:{data:{},extensions:{truncated:[
 {path:["release","shipments"],returned:5,limit:5},
 {path:["release","approvals"],returned:3,limit:3}
]}}});break;
}`)
	result, err := Execute(context.Background(), executeOptions(t, fake, `
await rzm.semanticQuery({queries:["notes"],limit:1});
await rzm.ontologyQuery({query:"{ types { name } }"});
await rzm.noteMove({source:"a.md",target:"b.md"});
throw {code:"later",details:{n:1n}};`))
	require.NoError(t, err)
	require.False(t, result.OK)
	require.Equal(t, "execution_result_encoding_failed", result.Error.Code)
	ev, ok := extractOutcomeEvidence(t, result.Diagnostics)
	require.True(t, ok)
	mutation, _ := findEvent(ev.Events, "note_move", "mutation")
	require.Equal(t, "tx-one", mutation["transactionId"])
	semantic, _ := findEvent(ev.Events, "semantic_query", "coverage")
	require.EqualValues(t, 9, semantic["remaining"])
	var paths []any
	for _, event := range ev.Events {
		if event["op"] == "ontology_query" {
			paths = append(paths, event["path"])
		}
	}
	require.ElementsMatch(t, []any{[]any{"release", "shipments"}, []any{"release", "approvals"}}, paths)
}

func TestLateReadsKeepReturnedEvidenceAlongsideDeadline(t *testing.T) {
	requireNode(t)
	fake := writeExecuteServer(t, `
const result = {data:{items:["private row"]},extensions:{
  typedRoots:{items:{status:"capped",returnedCount:1,nextOffset:3}},
  truncated:[{path:["items","links"],returned:2}],
  warnings:[{code:"dropped_relation",message:"private warning"}]
}};
let outcome = {ok:true,payload:result};
if (frame.params.operation === "query_recipe") {
  result.errors = [{message:"private error"}];
  outcome = {ok:false,exitCode:1,payload:{result}};
}
if (frame.params.operation === "files") outcome = {ok:true,payload:{remaining:4}};
const data = {code:"deadline_exceeded",mayHaveExecuted:true,outcome};
process.stdout.write(JSON.stringify({jsonrpc:"2.0",id:frame.id,error:{code:-32000,message:"late",data}})+"\n");`)
	result, err := Execute(t.Context(), executeOptions(t, fake, `
await rzm.ontologyQuery({query:"{items{title}}"}).catch(() => {});
await rzm.queryRecipe({op:"run",id:"summary"}).catch(() => {});
await rzm.files({inputs:["a.md"]}).catch(() => {});
return "done";`))
	require.NoError(t, err)
	require.True(t, result.OK, "%+v", result.Error)
	require.NotContains(t, strings.Join(result.Diagnostics, "\n"), "private")
	ev, ok := extractOutcomeEvidence(t, result.Diagnostics)
	require.True(t, ok)
	for _, op := range []string{"ontology_query", "query_recipe", "files"} {
		failure, _ := findEvent(ev.Events, op, "failure")
		require.Equal(t, "deadline_exceeded", failure["code"], op)
		require.Nil(t, failure["count"], op)
	}
	for _, op := range []string{"ontology_query", "query_recipe"} {
		warning, _ := findEvent(ev.Events, op, "warning")
		require.Equal(t, []any{"dropped_relation"}, warning["codes"], op)
		page, _ := findEvent(ev.Events, op, "coverage")
		require.Equal(t, "items", page["alias"], op)
		require.EqualValues(t, 3, page["nextOffset"], op)
		require.Contains(t, ev.Events, map[string]any{
			"op": op, "kind": "coverage", "status": "truncated",
			"path": []any{"items", "links"}, "returnedCount": float64(2),
		})
	}
	partial, _ := findEvent(ev.Events, "query_recipe", "recipe_partial")
	require.EqualValues(t, 1, partial["errorCount"])
	files, _ := findEvent(ev.Events, "files", "files")
	require.EqualValues(t, 4, files["remaining"])
}

func TestRejectedRepairAndMultipleSearchTails(t *testing.T) {
	requireNode(t)
	fake := writeExecuteServer(t, `
if (frame.params.operation === "semantic_query") {
  reply({ok:true,payload:{remaining:frame.params.input.limit}});
} else {
  const payload = frame.params.input.selector === "links" ? {fixExecution:{appliedTransactions:1}} : {};
  const data = {code:"deadline_exceeded", mayHaveExecuted:true, outcome:{ok:true,payload}};
  process.stdout.write(JSON.stringify({jsonrpc:"2.0",id:frame.id,error:{code:-32000,message:"late",data}})+"\n");
}`)
	result, err := Execute(context.Background(), executeOptions(t, fake, `
for(const limit of [1,99]) await rzm.semanticQuery({queries:["notes"], limit});
for(const selector of ["links","identifiers"]) {
  try {await rzm.validate({action:"fix",apply:true,selector})} catch {}
}
return "processed";`))
	require.NoError(t, err)
	require.True(t, result.OK)
	ev, ok := extractOutcomeEvidence(t, result.Diagnostics)
	require.True(t, ok)
	var decisions, tails []any
	for _, event := range ev.Events {
		if event["kind"] == "mutation" {
			decisions = append(decisions, event["decision"])
		}
		if event["kind"] == "coverage" {
			tails = append(tails, event["remaining"])
		}
	}
	require.Equal(t, []any{"committed"}, decisions)
	require.ElementsMatch(t, []any{float64(1), float64(99)}, tails)
}

func TestOversizedRepliesKeepOneFailureAndLeaveRepairUncertain(t *testing.T) {
	requireNode(t)
	result, err := Execute(t.Context(), ExecuteOptions{
		VaultPath: t.TempDir(), ReadWrite: true,
		Code: `
await rzm.ontologyQuery({query:"{items{title}}"}).catch(() => {});
return await rzm.validate({action:"fix",apply:true}).catch(e => e.code);`,
		OperationHost: func(ctx context.Context, input io.Reader, output io.Writer, _ bool) error {
			return Serve(ctx, input, output, func(_ context.Context, op string, _ map[string]any) (CallOutcome, error) {
				if op == "ontology_query" {
					return CallOutcome{OK: false, ExitCode: 1, Stdout: strings.Repeat("x", maxFrameBytes)}, nil
				}
				return CallOutcome{OK: true, Payload: validationrun.ValidationResult{
					FixExecution: &validate.FixExecution{AppliedWrites: 1},
				}, Stdout: strings.Repeat("x", maxFrameBytes)}, nil
			})
		},
	})
	require.NoError(t, err)
	require.True(t, result.OK, "%+v", result.Error)
	require.JSONEq(t, `"output_limit_exceeded"`, string(result.Result))
	ev, ok := extractOutcomeEvidence(t, result.Diagnostics)
	require.True(t, ok)
	require.Len(t, ev.Events, 3, "one failure per call and one repair decision")
	read, _ := findEvent(ev.Events, "ontology_query", "failure")
	require.Equal(t, "output_limit_exceeded", read["code"])
	require.EqualValues(t, 1, read["exitCode"])
	require.Equal(t, true, read["mayHaveExecuted"])
	require.Nil(t, read["count"])
	mutation, found := findEvent(ev.Events, "validate", "mutation")
	require.True(t, found, "%v", ev.Events)
	require.Equal(t, "uncertain", mutation["decision"])
}

func TestCaughtActionDeadlineKeepsCompletedOutcome(t *testing.T) {
	requireNode(t)
	fake := writeExecuteServer(t, `
const status = frame.params.input.id.split("/")[1];
const payload = {status, reason:"private-action-result"};
if (status === "preview") Object.assign(payload,{status:"ok", dryRun:true});
const data = {code:"deadline_exceeded", mayHaveExecuted:true, outcome:{ok:true,payload}};
process.stdout.write(JSON.stringify({jsonrpc:"2.0",id:frame.id,error:{code:-32000,message:"late",data}})+"\n");
`)
	for _, tc := range []struct{ status, action, decision string }{
		{"refused", "refused", ""}, {"error", "error", ""}, {"ok", "", "completed"},
		{"preview", "", ""}, {"unknown", "", "uncertain"},
	} {
		t.Run(tc.status, func(t *testing.T) {
			result, err := Execute(t.Context(), executeOptions(t, fake, `
try { await rzm.actionRun({id:"demo/`+tc.status+`"}); } catch { return "caught"; }
throw Error("expected rejection");`))
			require.NoError(t, err)
			require.True(t, result.OK, "%+v", result.Error)
			require.JSONEq(t, `"caught"`, string(result.Result))
			ev, ok := extractOutcomeEvidence(t, result.Diagnostics)
			require.True(t, ok)
			failure, ok := findEvent(ev.Events, "action_run", "failure")
			require.True(t, ok)
			require.Equal(t, "deadline_exceeded", failure["code"])
			action, hasAction := findEvent(ev.Events, "action_run", "action")
			mutation, hasMutation := findEvent(ev.Events, "action_run", "mutation")
			require.Equal(t, tc.action != "", hasAction, "%v", ev.Events)
			require.Equal(t, tc.decision != "", hasMutation, "%v", ev.Events)
			if hasAction {
				require.Equal(t, tc.action, action["status"])
			}
			if hasMutation {
				require.Equal(t, tc.decision, mutation["decision"])
			}
			for _, line := range result.Diagnostics {
				require.NotContains(t, line, "private-action-result")
			}
		})
	}
}

func TestCommitWriteDeadlineKeepsKnownDecision(t *testing.T) {
	for _, tc := range []struct {
		name     string
		outcome  *CallOutcome
		decision string
	}{
		{"successful write", &CallOutcome{OK: true}, "committed"},
		{"no completion", nil, "uncertain"},
		{"preview", &CallOutcome{OK: true, Payload: map[string]any{"dryRun": true}}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requireNode(t)
			encoded, err := json.Marshal(tc.outcome)
			require.NoError(t, err)
			fake := writeExecuteServer(t, `
const data = {code:"deadline_exceeded", mayHaveExecuted:true, outcome:`+string(encoded)+`};
process.stdout.write(JSON.stringify({jsonrpc:"2.0",id:frame.id,error:{code:-32000,message:"late",data}})+"\n");`)
			result, err := Execute(t.Context(), executeOptions(t, fake, `
await rzm.currentUser({action:"set",personTitleOrRef:"Sample"}).catch(() => {});
await rzm.view({action:"eject",id:"demo/active"}).catch(() => {});
return "caught";`))
			require.NoError(t, err)
			require.True(t, result.OK, "%+v", result.Error)
			ev, ok := extractOutcomeEvidence(t, result.Diagnostics)
			require.True(t, ok)
			for _, op := range []string{"current_user", "view"} {
				failure, found := findEvent(ev.Events, op, "failure")
				require.True(t, found)
				require.Equal(t, "deadline_exceeded", failure["code"])
				mutation, found := findEvent(ev.Events, op, "mutation")
				require.Equal(t, tc.decision != "", found, "%v", ev.Events)
				if found {
					require.Equal(t, tc.decision, mutation["decision"], op)
				}
			}
		})
		t.Run(tc.name+" on host", func(t *testing.T) {
			recorder := newExecutionOutcomeRecorder()
			recorder.finishCall("1", "current_user", writeModeCommit, true, tc.outcome, nil, context.DeadlineExceeded)
			ev, _ := recorder.snapshot(true)
			if tc.decision == "" {
				require.Nil(t, ev)
				return
			}
			require.NotNil(t, ev)
			require.Len(t, ev.Events, 1)
			require.Equal(t, tc.decision, ev.Events[0].Decision)
		})
	}
}
