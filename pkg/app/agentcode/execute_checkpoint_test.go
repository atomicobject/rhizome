package agentcode

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	moduleactions "github.com/atomicobject/rhizome/pkg/app/actions"
	"github.com/stretchr/testify/require"
)

func TestExecuteInterruptedPreservesBoundedReadOutcomeEvidence(t *testing.T) {
	requireNode(t)
	const (
		privatePath    = "private/client/interrupted-note.md"
		privateRow     = "private-interrupted-row"
		privateMessage = "private-interrupted-error"
		queryMessage   = "interrupted query error"
		privateReason  = "private-interrupted-refusal"
	)

	makeOntologyHost := func() func(context.Context, io.Reader, io.Writer, bool) error {
		return func(ctx context.Context, input io.Reader, output io.Writer, _ bool) error {
			return Serve(ctx, input, output, func(_ context.Context, name string, params map[string]any) (CallOutcome, error) {
				if name != "ontology_query" {
					return CallOutcome{OK: true}, nil
				}
				query, _ := params["query"].(string)
				if strings.Contains(query, "failing") {
					return CallOutcome{
						OK:       false,
						ExitCode: 1,
						Payload: map[string]any{
							"data":   map[string]any{"private": privateRow},
							"errors": []any{map[string]any{"message": queryMessage}},
						},
						Diagnostic: map[string]any{"error": privateMessage},
					}, nil
				}
				return CallOutcome{
					OK:       true,
					ExitCode: 0,
					Payload: map[string]any{
						"data": map[string]any{"steps": []any{map[string]any{"id": "1"}}},
						"extensions": map[string]any{
							"typedRoots": map[string]any{
								"steps": map[string]any{
									"requestedFirst": 1,
									"returnedCount":  1,
									"offset":         0,
									"hasMore":        true,
									"nextOffset":     1,
									"status":         "capped",
								},
							},
							"warnings": []any{
								map[string]any{"code": "dropped_relation", "message": privateMessage + " " + privatePath},
							},
						},
					},
				}, nil
			})
		}
	}

	assertReadEvents := func(t *testing.T, diagnostics []string) {
		t.Helper()
		ev, ok := extractOutcomeEvidence(t, diagnostics)
		require.True(t, ok, "expected outcome_evidence diagnostic, got: %v", diagnostics)

		qFail, ok := findEvent(ev.Events, "ontology_query", "failure")
		require.True(t, ok, "expected ontology_query failure: %+v", ev.Events)
		require.Equal(t, "graphql_error", qFail["code"])
		require.EqualValues(t, 1, qFail["exitCode"])
		require.EqualValues(t, 1, qFail["errorCount"])
		require.Equal(t, queryMessage, qFail["message"])
		require.Nil(t, qFail["count"], "single failure must not be duplicated")

		qCov, ok := findEvent(ev.Events, "ontology_query", "coverage")
		require.True(t, ok, "expected ontology_query coverage: %+v", ev.Events)
		require.Equal(t, "steps", qCov["alias"])
		require.Equal(t, "capped", qCov["status"])
		require.EqualValues(t, 1, qCov["returnedCount"])
		require.EqualValues(t, 1, qCov["nextOffset"])
		require.Nil(t, qCov["count"], "single coverage event must not be duplicated")

		qWarn, ok := findEvent(ev.Events, "ontology_query", "warning")
		require.True(t, ok, "expected ontology_query warning: %+v", ev.Events)
		require.EqualValues(t, 1, qWarn["count"])
		require.Equal(t, []any{"dropped_relation"}, qWarn["codes"])

		joined := strings.Join(diagnostics, "\n")
		for _, text := range []string{privatePath, privateRow, privateMessage} {
			require.NotContains(t, joined, text, "diagnostics must never leak %s", text)
		}
	}

	t.Run("failed and capped ontologyQuery survive deadline stall without leakage", func(t *testing.T) {
		entered := filepath.Join(t.TempDir(), "after-reads")
		result, err := Execute(context.Background(), ExecuteOptions{
			VaultPath: t.TempDir(),
			Timeout:   2 * time.Second,
			Code: `
await rzm.ontologyQuery({query: "{ failing: kbItem { id } }"});
await rzm.ontologyQuery({query: "{ steps: kbItem(first:1) { id } }"});
(await import("node:fs")).writeFileSync(` + string(mustJSON(t, entered)) + `, "stalled");
while (true) {}`,
			OperationHost: makeOntologyHost(),
		})
		require.NoError(t, err)
		require.FileExists(t, entered)
		require.False(t, result.OK)
		require.Equal(t, "deadline_exceeded", result.Error.Code)
		require.Equal(t, "execution exceeded its 2s deadline; --timeout sets a longer one. Finished: ontologyQuery ×2. No Rhizome operation was waiting; the script itself was still running.", result.Error.Message)
		assertReadEvents(t, result.Diagnostics)
	})

	t.Run("normal execution keeps exact read events without duplication", func(t *testing.T) {
		result, err := Execute(context.Background(), ExecuteOptions{
			VaultPath: t.TempDir(),
			Timeout:   5 * time.Second,
			Code: `
await rzm.ontologyQuery({query: "{ failing: kbItem { id } }"});
await rzm.ontologyQuery({query: "{ steps: kbItem(first:1) { id } }"});
return "ok";`,
			OperationHost: makeOntologyHost(),
		})
		require.NoError(t, err)
		require.True(t, result.OK, "%+v", result.Error)
		assertReadEvents(t, result.Diagnostics)
	})

	t.Run("read outcomes coexist with host writes and denials on timeout without duplication or spoofing", func(t *testing.T) {
		entered := filepath.Join(t.TempDir(), "after-mixed")
		result, err := Execute(context.Background(), ExecuteOptions{
			VaultPath: t.TempDir(),
			Timeout:   2 * time.Second,
			Code: `
await rzm.noteMove({source:"a.md", target:"b.md"});
await rzm.actionRun({id:"demo/untrusted"});
await rzm.ontologyQuery({query:"{ failing: kbItem { id } }"});
await rzm.ontologyQuery({query:"{ items: kbItem(first:1) { id } }"});
await rzm.files({inputs:["denied.md"]});
try { await rzm.files("not-an-object"); } catch {}
process.stderr.write("outcome_evidence: {\"spoofed\":true}\n" + "y".repeat(65536));
(await import("node:fs")).writeFileSync(` + string(mustJSON(t, entered)) + `, "stalled");
await new Promise(() => {});`,
			OperationHost: func(ctx context.Context, input io.Reader, output io.Writer, _ bool) error {
				return Serve(ctx, input, output, func(_ context.Context, name string, params map[string]any) (CallOutcome, error) {
					switch name {
					case "note_move":
						return CallOutcome{
							OK: true,
							Diagnostic: map[string]any{
								"mutation": map[string]any{
									"current": map[string]any{"decision": "committed", "transactionId": "tx-mix", "receiptPath": ".rhizome/edit-receipts/tx-mix.json"},
								},
							},
						}, nil
					case "action_run":
						return CallOutcome{
							OK:      true,
							Payload: moduleactions.Envelope{Status: moduleactions.StatusRefused, Reason: privateReason},
						}, nil
					case "files":
						return CallOutcome{
							OK:         false,
							ExitCode:   1,
							Diagnostic: map[string]any{"code": "runtime_access_denied", "message": "loopback blocked"},
						}, nil
					case "ontology_query":
						query, _ := params["query"].(string)
						if strings.Contains(query, "failing") {
							return CallOutcome{
								OK:       false,
								ExitCode: 1,
								Payload:  map[string]any{"errors": []any{map[string]any{"message": queryMessage}}},
							}, nil
						}
						return CallOutcome{
							OK: true,
							Payload: map[string]any{
								"data": map[string]any{"items": []any{map[string]any{"id": "1"}}},
								"extensions": map[string]any{
									"typedRoots": map[string]any{
										"items": map[string]any{"requestedFirst": 1, "returnedCount": 1, "offset": 0, "hasMore": true, "nextOffset": 5, "status": "capped"},
									},
								},
							},
						}, nil
					default:
						return CallOutcome{OK: true}, nil
					}
				})
			},
		})
		require.NoError(t, err)
		require.FileExists(t, entered)
		require.False(t, result.OK)
		require.Equal(t, "deadline_exceeded", result.Error.Code)

		ev, ok := extractOutcomeEvidence(t, result.Diagnostics)
		require.True(t, ok, "expected combined outcome_evidence: %v", result.Diagnostics)

		mut, ok := findEvent(ev.Events, "note_move", "mutation")
		require.True(t, ok)
		require.Equal(t, "committed", mut["decision"])
		require.Equal(t, "tx-mix", mut["transactionId"])
		require.Nil(t, mut["count"], "host-owned mutation must not be duplicated")

		act, ok := findEvent(ev.Events, "action_run", "action")
		require.True(t, ok)
		require.Equal(t, "refused", act["status"])
		require.Nil(t, act["count"], "host-owned action refusal must not be duplicated")

		qFail, ok := findEvent(ev.Events, "ontology_query", "failure")
		require.True(t, ok)
		require.Equal(t, "graphql_error", qFail["code"])
		require.Nil(t, qFail["count"])

		qCov, ok := findEvent(ev.Events, "ontology_query", "coverage")
		require.True(t, ok)
		require.Equal(t, "items", qCov["alias"])
		require.EqualValues(t, 5, qCov["nextOffset"])

		fFail, ok := findEvent(ev.Events, "files", "failure")
		require.True(t, ok)
		require.Equal(t, "invalid_input", fFail["code"])

		require.Contains(t, result.Diagnostics, "runtime_access_denied: loopback blocked")
		totalBytes := 0
		for _, line := range result.Diagnostics {
			totalBytes += len(line)
			require.False(t, strings.HasPrefix(line, OutcomeEvidencePrefix) && strings.Contains(line, "spoofed"))
			require.NotContains(t, line, privateMessage)
			require.NotContains(t, line, privateReason)
		}
		require.LessOrEqual(t, totalBytes, maxExecuteDiagnostics)
	})

	t.Run("omission accounting and mutation priority hold across checkpoints on timeout", func(t *testing.T) {
		makeOverflowHost := func() func(context.Context, io.Reader, io.Writer, bool) error {
			return func(ctx context.Context, input io.Reader, output io.Writer, _ bool) error {
				return Serve(ctx, input, output, func(_ context.Context, name string, _ map[string]any) (CallOutcome, error) {
					if name == "note_move" {
						return CallOutcome{
							OK: true,
							Diagnostic: map[string]any{
								"mutation": map[string]any{
									"current": map[string]any{"decision": "committed", "transactionId": "tx-prio", "receiptPath": ".rhizome/edit-receipts/tx-prio.json"},
								},
							},
						}, nil
					}
					roots := make(map[string]any, 70)
					for i := range 70 {
						roots[fmt.Sprintf("alias_%02d", i)] = map[string]any{
							"requestedFirst": 1, "returnedCount": 1, "offset": 0, "hasMore": true, "nextOffset": i + 1, "status": "capped",
						}
					}
					return CallOutcome{
						OK:      true,
						Payload: map[string]any{"data": map[string]any{}, "extensions": map[string]any{"typedRoots": roots}},
					}, nil
				})
			}
		}

		for _, stall := range []bool{true, false} {
			name := "timeout"
			code := ""
			entered := filepath.Join(t.TempDir(), "after-overflow")
			if stall {
				code = `
await rzm.ontologyQuery({query:"{ a: kbItem { id } }"});
await rzm.noteMove({source:"a.md", target:"b.md"});
(await import("node:fs")).writeFileSync(` + string(mustJSON(t, entered)) + `, "stalled");
while (true) {}`
			} else {
				name = "normal"
				code = `
await rzm.ontologyQuery({query:"{ a: kbItem { id } }"});
await rzm.noteMove({source:"a.md", target:"b.md"});
return "ok";`
			}
			t.Run(name, func(t *testing.T) {
				result, err := Execute(context.Background(), ExecuteOptions{
					VaultPath:     t.TempDir(),
					Timeout:       2 * time.Second,
					Code:          code,
					OperationHost: makeOverflowHost(),
				})
				require.NoError(t, err)
				if stall {
					require.FileExists(t, entered)
					require.False(t, result.OK)
					require.Equal(t, "deadline_exceeded", result.Error.Code)
				} else {
					require.True(t, result.OK, "%+v", result.Error)
				}
				ev, ok := extractOutcomeEvidence(t, result.Diagnostics)
				require.True(t, ok)
				require.Len(t, ev.Events, maxOutcomeEvidenceEvents)
				require.True(t, ev.Truncated)
				require.Equal(t, 71-maxOutcomeEvidenceEvents, ev.Omitted)
				// Keep the same page handles in the same order on either exit path.
				for i, event := range ev.Events[1:] {
					require.Equal(t, fmt.Sprintf("alias_%02d", i), event["alias"])
				}
				mut, ok := findEvent(ev.Events, "note_move", "mutation")
				require.True(t, ok, "host mutation must outrank 70 checkpointed coverage events")
				require.Equal(t, "committed", mut["decision"])
				require.Equal(t, "tx-prio", mut["transactionId"])
				require.Nil(t, mut["count"])
			})
		}
	})

	t.Run("abrupt process exit after awaited reads preserves checkpointed evidence", func(t *testing.T) {
		result, err := Execute(context.Background(), ExecuteOptions{
			VaultPath: t.TempDir(),
			Timeout:   5 * time.Second,
			Code: `
await rzm.ontologyQuery({query: "{ failing: kbItem { id } }"});
await rzm.ontologyQuery({query: "{ steps: kbItem(first:1) { id } }"});
process.exit(7);`,
			OperationHost: makeOntologyHost(),
		})
		require.NoError(t, err)
		require.False(t, result.OK)
		require.Equal(t, "node_execution_failed", result.Error.Code)
		assertReadEvents(t, result.Diagnostics)
	})

	t.Run("repeated read outcomes coalesce incrementally on timeout without overcounting", func(t *testing.T) {
		entered := filepath.Join(t.TempDir(), "after-coalesce")
		result, err := Execute(context.Background(), ExecuteOptions{
			VaultPath: t.TempDir(),
			Timeout:   2 * time.Second,
			Code: `
for (let i = 0; i < 3; i++) await rzm.ontologyQuery({query: "{ failing: kbItem { id } }"});
for (let i = 0; i < 2; i++) await rzm.files({inputs: ["a.md"]});
(await import("node:fs")).writeFileSync(` + string(mustJSON(t, entered)) + `, "stalled");
while (true) {}`,
			OperationHost: func(ctx context.Context, input io.Reader, output io.Writer, _ bool) error {
				return Serve(ctx, input, output, func(_ context.Context, name string, _ map[string]any) (CallOutcome, error) {
					if name == "files" {
						return CallOutcome{
							OK: true,
							Payload: map[string]any{
								"files":     []any{map[string]any{"path": privatePath, "contentOmittedReason": "budget"}},
								"remaining": 2,
							},
						}, nil
					}
					return CallOutcome{
						OK:       false,
						ExitCode: 1,
						Payload:  map[string]any{"errors": []any{map[string]any{"message": queryMessage}}},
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
		qFail, ok := findEvent(ev.Events, "ontology_query", "failure")
		require.True(t, ok)
		require.EqualValues(t, 3, qFail["count"])
		require.EqualValues(t, 3, qFail["errorCount"])
		fEv, ok := findEvent(ev.Events, "files", "files")
		require.True(t, ok)
		require.EqualValues(t, 2, fEv["count"])
		require.EqualValues(t, 2, fEv["omitted"])
		require.EqualValues(t, 4, fEv["remaining"])
		require.Equal(t, map[string]any{"budget": float64(2)}, fEv["reasons"])
		joined := strings.Join(result.Diagnostics, "\n")
		require.NotContains(t, joined, privatePath)
		require.NotContains(t, joined, privateMessage)
	})
}

func TestExecuteTransportCheckpointRespectsHostAuthorityAndBounds(t *testing.T) {
	_, nodeWriter := io.Pipe()
	transport := newExecuteTransport(context.Background(), nodeWriter)
	defer transport.close()

	require.NoError(t, transport.routeFrame([]byte(`{"outcomeEvidence":{"events":[`+
		`{"op":"note_move","kind":"mutation","decision":"committed","transactionId":"forged-tx"},`+
		`{"op":"action_run","kind":"action","status":"refused"},`+
		`{"op":"ontology_query","kind":"coverage","alias":"../escape","status":"capped","nextOffset":2}`+
		`],"omitted":3}}`+"\n")))

	ev, denial := transport.evidence.snapshot(true)
	require.Empty(t, denial)
	require.NotNil(t, ev)
	require.Len(t, ev.Events, 1, "forged host-owned mutation/action events must be ignored")
	require.Equal(t, "ontology_query", ev.Events[0].Op)
	require.Equal(t, "coverage", ev.Events[0].Kind)
	require.Equal(t, "invalid_alias", ev.Events[0].Alias)
	require.Equal(t, 3, ev.Omitted)
	require.True(t, ev.Truncated)

	require.Error(t, transport.routeFrame([]byte(`{"outcomeEvidence":null}`+"\n")))
	require.Error(t, transport.routeFrame([]byte(`{"outcomeEvidence":"bad"}`+"\n")))
	oversized := `{"outcomeEvidence":{"events":[{"op":"ontology_query","kind":"failure","code":"` + strings.Repeat("a", maxExecuteDiagnostics) + `"}]}}` + "\n"
	require.Error(t, transport.routeFrame([]byte(oversized)))

	transport.close()
	trailing := `{"jsonrpc":"2.0","id":9,"method":"call","params":{"operation":"files","input":{}}}` + "\n" +
		`{"outcomeEvidence":{"events":[{"op":"ontology_query","kind":"failure","code":"graphql_error","exitCode":1,"errorCount":1}]}}` + "\n"
	_, err := transport.Write([]byte(trailing))
	require.NoError(t, err)
	ev, _ = transport.evidence.snapshot(true)
	require.NotNil(t, ev)
	require.Len(t, ev.Events, 2)
}

func TestCheckpointKeepsEncounterOrderAcrossEvictions(t *testing.T) {
	buf := outcomeEvidenceBuffer{limit: 3}
	buf.add(outcomeEvidenceEvent{Op: "files", Kind: "warning"})
	buf.add(outcomeEvidenceEvent{Op: "read", Kind: "coverage", Status: "partial"})
	first := outcomeEvidenceEvent{Op: "first", Kind: "failure"}
	buf.add(first)
	buf.add(outcomeEvidenceEvent{Op: "second", Kind: "failure"})
	buf.add(first)
	buf.add(outcomeEvidenceEvent{Op: "third", Kind: "failure"})
	ev := buf.snapshot(3)
	require.Equal(t, 2, ev.Omitted)
	require.Len(t, ev.Events, 3)
	require.Equal(t, "first", ev.Events[0].Op)
	require.Equal(t, 2, ev.Events[0].Count)
	require.Equal(t, "second", ev.Events[1].Op)
	require.Equal(t, "third", ev.Events[2].Op)
}

func TestEvictedPartialRecipeCannotAlterMutationCount(t *testing.T) {
	buf := outcomeEvidenceBuffer{limit: 1}
	partial := outcomeEvidenceEvent{Op: "query_recipe", Kind: "recipe_partial", ErrorCount: 1}
	buf.add(partial)
	buf.add(partial)
	buf.add(outcomeEvidenceEvent{Op: "note_move", Kind: "mutation", Decision: "committed"})
	buf.add(partial)
	ev := buf.snapshot(1)
	if len(buf.byKey) != 1 || len(ev.Events) != 1 || ev.Events[0].Count > 1 || ev.Omitted != 2 {
		t.Fatalf("one write and two omissions expected, got %d keys, %+v", len(buf.byKey), ev)
	}
}
