package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/pkg/app/agentcode"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/stretchr/testify/require"
)

func TestAgentCodeSpillPreservesOutcomeEvidenceWithoutSilentLoss(t *testing.T) {
	evidence := agentcode.OutcomeEvidencePrefix + `{"events":[{"op":"note_move","kind":"mutation","decision":"committed","transactionId":"tx-spill","hasReceipt":true},{"op":"ontology_query","kind":"coverage","alias":"items","status":"capped","nextOffset":10},{"op":"files","kind":"files","omitted":2,"deduped":1,"truncated":1,"remaining":3}],"omitted":4}`

	t.Run("normal spill keeps full evidence in file and valid JSON in stdout", func(t *testing.T) {
		vault := t.TempDir()
		res := spillTestResult(t, bigSpillValue())
		res.Diagnostics = []string{
			"log: line 1", "log: line 2", "log: line 3", "log: line 4", "log: line 5", "log: line 6",
			evidence,
		}
		envelope := spill(t, res, vault, spillDefaults)

		// Spill file keeps full untruncated evidence.
		data, err := os.ReadFile(envelope.OutputFile)
		require.NoError(t, err)
		var spilled struct {
			Diagnostics []string `json:"diagnostics"`
		}
		require.NoError(t, json.Unmarshal(data, &spilled))
		require.Contains(t, spilled.Diagnostics, evidence)

		// Stdout envelope keeps valid JSON outcome_evidence even with 6 preceding logs.
		var found string
		for _, d := range envelope.Diagnostics {
			if agentcode.IsOutcomeEvidenceDiagnostic(d) {
				found = d
			}
		}
		require.NotEmpty(t, found, "stdout spill envelope must retain outcome_evidence: %v", envelope.Diagnostics)
		var parsed map[string]any
		require.NoError(t, json.Unmarshal([]byte(strings.TrimPrefix(found, agentcode.OutcomeEvidencePrefix)), &parsed), found)
		require.Contains(t, found, `"tx-spill"`)
	})

	t.Run("worst-case spill at minimal detail still preserves bounded evidence and denial", func(t *testing.T) {
		value := map[string]any{}
		for i := range 200 {
			value[fmt.Sprintf("field%03d", i)+strings.Repeat("k", 300)] = strings.Repeat("<&>", 500)
		}
		value["warnings"] = []any{strings.Repeat("w", 20000)}
		value["errors"] = []any{strings.Repeat("e", 20000)}
		res := spillTestResult(t, value)
		res.OK = false
		res.Error = &agentcode.ExecuteError{
			Code:    strings.Repeat("c", 8000),
			Message: strings.Repeat("m", 5000),
			Details: map[string]any{"mayHaveExecuted": true, "blob": strings.Repeat("d", 9000)},
		}
		// Add noisy logs + huge evidence + runtime denial.
		var bigEvents []string
		bigEvents = append(bigEvents, `{"op":"note_move","kind":"mutation","decision":"committed","transactionId":"tx-must-keep"}`)
		for i := range 15 {
			bigEvents = append(bigEvents, fmt.Sprintf(`{"op":"ontology_query","kind":"coverage","alias":"alias_%02d","status":"capped","nextOffset":%d}`, i, i+1))
		}
		bigEvidence := agentcode.OutcomeEvidencePrefix + `{"events":[` + strings.Join(bigEvents, ",") + `]}`
		res.Diagnostics = []string{
			strings.Repeat("d", 5000),
			strings.Repeat("d", 5000),
			bigEvidence,
			"runtime_access_denied: loopback denied",
		}
		var stdout bytes.Buffer
		require.NoError(t, writeAgentCodeResult(&stdout, res, t.TempDir(), spillDefaults, spillTestNow))
		envelope := decodeSpillEnvelope(t, stdout.Bytes())

		var foundEvidence, foundDenial string
		for _, d := range envelope.Diagnostics {
			if agentcode.IsOutcomeEvidenceDiagnostic(d) {
				foundEvidence = d
			}
			if strings.HasPrefix(d, "runtime_access_denied: ") {
				foundDenial = d
			}
		}
		require.NotEmpty(t, foundEvidence, "minimal spill envelope must never silently drop outcome_evidence: %v", envelope.Diagnostics)
		require.NotEmpty(t, foundDenial, "minimal spill envelope must preserve runtime_access_denied: %v", envelope.Diagnostics)

		var parsed struct {
			Events    []map[string]any `json:"events"`
			Omitted   int              `json:"omitted"`
			Truncated bool             `json:"truncated"`
		}
		require.NoError(t, json.Unmarshal([]byte(strings.TrimPrefix(foundEvidence, agentcode.OutcomeEvidencePrefix)), &parsed), foundEvidence)
		if len(parsed.Events) < 16 {
			require.Greater(t, parsed.Omitted, 0, "condensed spill evidence must report omitted count explicitly")
		}
		if len(parsed.Events) > 0 {
			require.Equal(t, "tx-must-keep", parsed.Events[0]["transactionId"], "highest-priority mutation must survive condensation")
		}
	})
}

func TestAgentCodeExecuteCLIRetainsEvidenceAcrossProjectionAndSpill(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Node.js is required for JavaScript execution")
	}
	vault := setupAgentTestVault(t, map[string]string{
		"README.md":        "# Fixture\n",
		"secret/sample.md": "# Private\n\nSECRET_CLI_BODY_88\n",
	})
	ctx := vaultconfig.WithEnv(context.Background(), vault.env)
	// First read delivers content; second read in same session dedupes; invalid_input is caught;
	// script projects away both outcomes and emits a large payload that spills.
	code := `
await rzm.files({inputs: ["secret/sample.md"]});
const second = await rzm.files({inputs: ["secret/sample.md"]});
try { await rzm.files({}); } catch {}
return {dedupedHidden: second.payload.files.length, pad: "x".repeat(9000)};`
	stdout, stderr, err := runRootCLI(t, ctx, []string{"agent", "code", "execute", "--vault", vault.name, "--session-id", "evidence-cli-session", "--code", code})
	require.NoError(t, err, stderr)
	envelope := decodeSpillEnvelope(t, []byte(stdout))
	require.True(t, envelope.OK)

	var found string
	for _, d := range envelope.Diagnostics {
		if agentcode.IsOutcomeEvidenceDiagnostic(d) {
			found = d
		}
	}
	require.NotEmpty(t, found, "CLI spill envelope must retain outcome_evidence: %v", envelope.Diagnostics)
	require.NotContains(t, found, "secret/sample.md", "evidence must not leak file paths")
	require.NotContains(t, found, "SECRET_CLI_BODY_88", "evidence must not leak file bodies")
	var parsed struct {
		Events []map[string]any `json:"events"`
	}
	require.NoError(t, json.Unmarshal([]byte(strings.TrimPrefix(found, agentcode.OutcomeEvidencePrefix)), &parsed), found)
	var sawInvalidInput, sawDeduped bool
	for _, ev := range parsed.Events {
		if ev["op"] == "files" && ev["kind"] == "failure" && ev["code"] == "invalid_input" {
			sawInvalidInput = true
		}
		if ev["op"] == "files" && ev["kind"] == "files" {
			if d, ok := ev["deduped"].(float64); ok && d >= 1 {
				sawDeduped = true
			}
		}
	}
	require.True(t, sawInvalidInput, "expected caught invalid_input in CLI evidence: %+v", parsed.Events)
	require.True(t, sawDeduped, "expected deduped file evidence in CLI evidence: %+v", parsed.Events)
}

// The longest accepted path must still leave room for both protected
// diagnostics, even when the operation failed after performing a write.
func TestSpillPreflightReservesProtectedDiagnostics(t *testing.T) {
	path := func(n int) string { return "/" + strings.Repeat("p", n) }
	limit := sort.Search(maxSpillEnvelopeBytes, func(n int) bool { return !spillEnvelopeFits(path(n)) })
	require.Greater(t, limit, 2500)
	options := agentCodeOutputOptions{OutputFile: path(limit)}
	require.ErrorContains(t, options.prepare(os.Getwd), "too long")
	result := agentcode.ExecuteResult{
		Error: &agentcode.ExecuteError{Code: strings.Repeat("x", 256), Message: strings.Repeat("!", 400), Details: map[string]any{"mayHaveExecuted": false}},
		Diagnostics: []string{
			agentcode.OutcomeEvidencePrefix + `{"events":[{"op":"note_move","kind":"mutation","decision":"committed"}]}`,
			"runtime_access_denied: " + strings.Repeat("\"", 120),
		},
	}
	line, err := buildSpillEnvelope(result, path(limit-1), bytes.Repeat([]byte("\n"), 1<<20))
	require.NoError(t, err)
	require.LessOrEqual(t, len(line), maxSpillEnvelopeBytes)
	env := decodeSpillEnvelope(t, line)
	require.Len(t, env.Diagnostics, 2)
	require.True(t, agentcode.IsOutcomeEvidenceDiagnostic(env.Diagnostics[0]))
	require.True(t, strings.HasPrefix(env.Diagnostics[1], "runtime_access_denied: "))
}
