package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/app/agentcode"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/stretchr/testify/require"
)

type decodedTableResult struct {
	Format  string              `json:"format"`
	Columns []string            `json:"columns"`
	Rows    [][]json.RawMessage `json:"rows"`
}

func reconstructTableRows(t *testing.T, table decodedTableResult) json.RawMessage {
	t.Helper()
	var buf bytes.Buffer
	buf.WriteByte('[')
	for i, row := range table.Rows {
		require.Len(t, row, len(table.Columns), "row %d column count", i)
		if i > 0 {
			buf.WriteByte(',')
		}
		buf.WriteByte('{')
		for j, col := range table.Columns {
			if j > 0 {
				buf.WriteByte(',')
			}
			encodedCol, err := encodeJSONLine(col)
			require.NoError(t, err)
			buf.Write(bytes.TrimSuffix(encodedCol, []byte{'\n'}))
			buf.WriteByte(':')
			buf.Write(row[j])
		}
		buf.WriteByte('}')
	}
	buf.WriteByte(']')
	return json.RawMessage(buf.Bytes())
}

func TestAgentCodeTableRoundTripAndNumericPrecision(t *testing.T) {
	raw := json.RawMessage(`[
		{"kbId":"R01","status":"active","count":9007199254740993,"bigUint":18446744073709551615,"price":1.00,"negZero":-0,"sci":1e+25,"tiny":-3.5e-12,"flag":true,"validUntil":null,"note":"before\tand after\nnew line"},
		{"kbId":"R02","status":"closed","count":0,"bigUint":42,"price":2.50,"negZero":0,"sci":2e+10,"tiny":0.0000001,"flag":false,"validUntil":"2026-03-31","note":"0007"},
		{"kbId":"R03","status":"proposed","count":-9007199254740993,"bigUint":1,"price":0.00,"negZero":-0,"sci":1E-5,"tiny":1,"flag":true,"validUntil":null,"note":"\"quoted\" <a>&b"},
		{"kbId":"R04","status":"active","count":123,"bigUint":456,"price":9.99,"negZero":0,"sci":3e+5,"tiny":0.5,"flag":false,"validUntil":"2026-04-01","note":"false"},
		{"kbId":"R05","status":"active","count":789,"bigUint":1011,"price":10.00,"negZero":0,"sci":4e+5,"tiny":0.25,"flag":true,"validUntil":null,"note":"null"},
		{"kbId":"R06","status":"superseded","count":12,"bigUint":34,"price":5.00,"negZero":0,"sci":5e+5,"tiny":0.125,"flag":false,"validUntil":null,"note":""}
	]`)

	compacted := compactAgentCodeTable(raw)
	require.NotEqual(t, string(raw), string(compacted))

	var table decodedTableResult
	require.NoError(t, json.Unmarshal(compacted, &table), string(compacted))
	require.Equal(t, agentCodeTableFormat, table.Format)
	require.Equal(t, []string{"kbId", "status", "count", "bigUint", "price", "negZero", "sci", "tiny", "flag", "validUntil", "note"}, table.Columns)
	require.Len(t, table.Rows, 6)

	// Raw JSON numeric tokens and edge strings survive verbatim.
	require.Equal(t, "9007199254740993", string(table.Rows[0][2]))
	require.Equal(t, "18446744073709551615", string(table.Rows[0][3]))
	require.Equal(t, "1.00", string(table.Rows[0][4]))
	require.Equal(t, "-0", string(table.Rows[0][5]))
	require.Equal(t, "1e+25", string(table.Rows[0][6]))
	require.Equal(t, "-3.5e-12", string(table.Rows[0][7]))
	require.Equal(t, "null", string(table.Rows[0][9]))
	require.Equal(t, `"before\tand after\nnew line"`, string(table.Rows[0][10]))
	require.Equal(t, `"0007"`, string(table.Rows[1][10]))
	require.Equal(t, `"\"quoted\" <a>&b"`, string(table.Rows[2][10]))
	require.Equal(t, `"false"`, string(table.Rows[3][10]))
	require.Equal(t, `"null"`, string(table.Rows[4][10]))
	require.Equal(t, `""`, string(table.Rows[5][10]))

	reconstructed := reconstructTableRows(t, table)
	require.JSONEq(t, string(raw), string(reconstructed))

	var compactOrig bytes.Buffer
	require.NoError(t, json.Compact(&compactOrig, raw))
	require.LessOrEqual(t, len(compacted), compactOrig.Len()-minTableSavingsBytes)
	require.LessOrEqual(t, len(compacted)*100, compactOrig.Len()*(100-minTableSavingsPct))

	// Exact raw numeric tokens also survive writeAgentCodeResult inline and spilled.
	execResult := agentcode.ExecuteResult{OK: true, Result: compacted}
	var inlineBuf bytes.Buffer
	require.NoError(t, writeAgentCodeResult(&inlineBuf, execResult, t.TempDir(), spillDefaults, spillTestNow))
	for _, token := range []string{"9007199254740993", "18446744073709551615", "1.00", "-0", "1e+25", "-3.5e-12"} {
		require.Contains(t, inlineBuf.String(), token)
	}
	spilledEnv := spill(t, execResult, t.TempDir(), agentCodeOutputOptions{MaxStdoutBytes: 10})
	spilledData, err := os.ReadFile(spilledEnv.OutputFile)
	require.NoError(t, err)
	for _, token := range []string{"9007199254740993", "18446744073709551615", "1.00", "-0", "1e+25", "-3.5e-12"} {
		require.Contains(t, string(spilledData), token)
	}
}

func TestAgentCodeTableDeterministicKeysAndReorderedRows(t *testing.T) {
	raw := json.RawMessage(`[
		{"kbId":"R1","optionGroup":"Kite","status":"active","validFrom":"2026-04-01","headline":"First"},
		{"headline":"Second","validFrom":"2026-04-02","status":"closed","optionGroup":"Kite","kbId":"R2"},
		{"status":"proposed","\u006bbId":"R3","optionGroup":"Lark","headline":"Third","validFrom":"2026-04-03"},
		{"optionGroup":"Lark","kbId":"R4","headline":"Fourth","validFrom":"2026-04-04","status":"active"}
	]`)

	first := compactAgentCodeTable(raw)
	for range 20 {
		require.Equal(t, string(first), string(compactAgentCodeTable(raw)))
	}

	var table decodedTableResult
	require.NoError(t, json.Unmarshal(first, &table), string(first))
	require.Equal(t, agentCodeTableFormat, table.Format)
	require.Equal(t, []string{"kbId", "optionGroup", "status", "validFrom", "headline"}, table.Columns)
	require.JSONEq(t, string(raw), string(reconstructTableRows(t, table)))
}

func TestAgentCodeTableAllowsValidSurrogatePairKeyAndCleanSpaces(t *testing.T) {
	raw := json.RawMessage(`[
		{"First Name":"Ada","Status Flag":"active","Badge \ud83d\ude00":"ok","Option Group":"Kite"},
		{"First Name":"Grace","Status Flag":"active","Badge \ud83d\ude00":"ok","Option Group":"Kite"},
		{"First Name":"Alan","Status Flag":"closed","Badge \ud83d\ude00":"ok","Option Group":"Lark"},
		{"First Name":"Edsger","Status Flag":"active","Badge \ud83d\ude00":"ok","Option Group":"Lark"}
	]`)

	compacted := compactAgentCodeTable(raw)
	var table decodedTableResult
	require.NoError(t, json.Unmarshal(compacted, &table), string(compacted))
	require.Equal(t, agentCodeTableFormat, table.Format)
	require.Equal(t, []string{"First Name", "Status Flag", "Badge 😀", "Option Group"}, table.Columns)
	require.JSONEq(t, string(raw), string(reconstructTableRows(t, table)))
}

func TestAgentCodeTableDeclinesNonEligibleInputs(t *testing.T) {
	cases := map[string]string{
		"empty-array":      `[]`,
		"singleton":        `[{"kbId":"R1","optionGroup":"Kite","status":"active","validFrom":"2026-04-01","headline":"Only one row"}]`,
		"empty-objects":    `[{},{},{},{}]`,
		"top-level-object": `{"items":[{"kbId":"R1","status":"active"},{"kbId":"R2","status":"closed"}]}`,
		"top-level-null":   `null`,
		"top-level-scalar": `"hello"`,
		"invalid-json":     `[{"kbId":"R1"}`,
		"mixed-array-null": `[
			{"kbId":"R1","optionGroup":"Kite","status":"active","headline":"One"},
			{"kbId":"R2","optionGroup":"Kite","status":"active","headline":"Two"},
			null
		]`,
		"mixed-array-scalar": `[
			{"kbId":"R1","optionGroup":"Kite","status":"active","headline":"One"},
			42,
			{"kbId":"R3","optionGroup":"Kite","status":"active","headline":"Three"}
		]`,
		"nested-object": `[
			{"kbId":"R1","optionGroup":"Kite","status":"active","provenance":{"source":"a"}},
			{"kbId":"R2","optionGroup":"Kite","status":"active","provenance":{"source":"b"}},
			{"kbId":"R3","optionGroup":"Kite","status":"active","provenance":{"source":"c"}}
		]`,
		"nested-empty-object": `[
			{"kbId":"R1","optionGroup":"Kite","status":"active","meta":{}},
			{"kbId":"R2","optionGroup":"Kite","status":"active","meta":{}},
			{"kbId":"R3","optionGroup":"Kite","status":"active","meta":{}}
		]`,
		"nested-array": `[
			{"kbId":"R1","optionGroup":"Kite","status":"active","tags":["a"]},
			{"kbId":"R2","optionGroup":"Kite","status":"active","tags":["b"]},
			{"kbId":"R3","optionGroup":"Kite","status":"active","tags":[]}
		]`,
		"missing-key-vs-null": `[
			{"kbId":"R1","optionGroup":"Kite","status":"active","validUntil":null,"headline":"One"},
			{"kbId":"R2","optionGroup":"Kite","status":"active","headline":"Two"},
			{"kbId":"R3","optionGroup":"Kite","status":"active","validUntil":null,"headline":"Three"}
		]`,
		"extra-key-in-later-row": `[
			{"kbId":"R1","optionGroup":"Kite","status":"active","headline":"One"},
			{"kbId":"R2","optionGroup":"Kite","status":"active","headline":"Two","validUntil":null},
			{"kbId":"R3","optionGroup":"Kite","status":"active","headline":"Three"}
		]`,
		"disjoint-keys": `[
			{"kbId":"R1","optionGroup":"Kite","status":"active","alpha":"x"},
			{"kbId":"R2","optionGroup":"Kite","status":"active","beta":"y"},
			{"kbId":"R3","optionGroup":"Kite","status":"active","alpha":"z"}
		]`,
		"duplicate-key-row-0": `[
			{"kbId":"R1","optionGroup":"Kite","status":"active","kbId":"R1-dup"},
			{"kbId":"R2","optionGroup":"Kite","status":"active","kbId":"R2-dup"},
			{"kbId":"R3","optionGroup":"Kite","status":"active","kbId":"R3-dup"}
		]`,
		"duplicate-key-later-row": `[
			{"kbId":"R1","optionGroup":"Kite","status":"active","headline":"One"},
			{"kbId":"R2","optionGroup":"Kite","status":"active","headline":"Two","status":"closed"},
			{"kbId":"R3","optionGroup":"Kite","status":"active","headline":"Three"}
		]`,
		"escaped-duplicate-key": `[
			{"kbId":"R1","optionGroup":"Kite","status":"active","\u006bbId":"R1-dup"},
			{"kbId":"R2","optionGroup":"Kite","status":"active","headline":"Two"}
		]`,
		"case-colliding-keys": `[
			{"kbId":"R1","KBID":"R1","optionGroup":"Kite","status":"active"},
			{"kbId":"R2","KBID":"R2","optionGroup":"Kite","status":"active"},
			{"kbId":"R3","KBID":"R3","optionGroup":"Kite","status":"active"}
		]`,
		"empty-key": `[
			{"":"v1","optionGroup":"Kite","status":"active","headline":"One"},
			{"":"v2","optionGroup":"Kite","status":"active","headline":"Two"},
			{"":"v3","optionGroup":"Kite","status":"active","headline":"Three"}
		]`,
		"whitespace-only-key": `[
			{"   ":"v1","optionGroup":"Kite","status":"active","headline":"One"},
			{"   ":"v2","optionGroup":"Kite","status":"active","headline":"Two"},
			{"   ":"v3","optionGroup":"Kite","status":"active","headline":"Three"}
		]`,
		"padded-whitespace-key": `[
			{" kbId":"R1","optionGroup":"Kite","status":"active","headline":"One"},
			{" kbId":"R2","optionGroup":"Kite","status":"active","headline":"Two"},
			{" kbId":"R3","optionGroup":"Kite","status":"active","headline":"Three"}
		]`,
		"control-char-key": `[
			{"kb\tId":"R1","optionGroup":"Kite","status":"active","headline":"One"},
			{"kb\tId":"R2","optionGroup":"Kite","status":"active","headline":"Two"},
			{"kb\tId":"R3","optionGroup":"Kite","status":"active","headline":"Three"}
		]`,
		"lone-high-surrogate-key": `[
			{"\ud800":"R1","optionGroup":"Kite","status":"active","headline":"One"},
			{"\ud800":"R2","optionGroup":"Kite","status":"active","headline":"Two"},
			{"\ud800":"R3","optionGroup":"Kite","status":"active","headline":"Three"}
		]`,
		"lone-low-surrogate-key": `[
			{"\udc00":"R1","optionGroup":"Kite","status":"active","headline":"One"},
			{"\udc00":"R2","optionGroup":"Kite","status":"active","headline":"Two"},
			{"\udc00":"R3","optionGroup":"Kite","status":"active","headline":"Three"}
		]`,
		"tiny-not-smaller": `[{"a":1},{"a":2}]`,
		"below-min-savings-bytes": `[
			{"id":"R1","status":"active","title":"First"},
			{"id":"R2","status":"active","title":"Second"},
			{"id":"R3","status":"closed","title":"Third"}
		]`,
		"below-min-savings-pct-large-values": fmt.Sprintf(`[
			{"id":"1","status":"ok","body":%q},
			{"id":"2","status":"ok","body":%q},
			{"id":"3","status":"ok","body":%q},
			{"id":"4","status":"ok","body":%q},
			{"id":"5","status":"ok","body":%q}
		]`, strings.Repeat("a", 1200), strings.Repeat("b", 1200), strings.Repeat("c", 1200), strings.Repeat("d", 1200), strings.Repeat("e", 1200)),
		"pretty-printed-but-compact-not-smaller": "[\n  {\n    \"a\": 1,\n    \"b\": 2\n  },\n  {\n    \"a\": 3,\n    \"b\": 4\n  }\n]",
		"spill-omission-reason": `[
			{"path":"notes/a.md","contentOmittedReason":"budget","status":"active","group":"Kite"},
			{"path":"notes/b.md","contentOmittedReason":"budget","status":"active","group":"Kite"},
			{"path":"notes/c.md","contentOmittedReason":"budget","status":"active","group":"Kite"},
			{"path":"notes/d.md","contentOmittedReason":"budget","status":"active","group":"Kite"}
		]`,
		"spill-content-truncated-true": `[
			{"path":"notes/a.md","contentTruncated":true,"status":"active","group":"Kite"},
			{"path":"notes/b.md","contentTruncated":false,"status":"active","group":"Kite"},
			{"path":"notes/c.md","contentTruncated":false,"status":"active","group":"Kite"},
			{"path":"notes/d.md","contentTruncated":false,"status":"active","group":"Kite"}
		]`,
	}

	for name, input := range cases {
		t.Run(name, func(t *testing.T) {
			raw := json.RawMessage(input)
			got := compactAgentCodeTable(raw)
			require.Equal(t, string(raw), string(got))
		})
	}
}

func TestAgentCodeTableAllowsContentTruncatedFalse(t *testing.T) {
	raw := json.RawMessage(`[
		{"path":"notes/a.md","contentTruncated":false,"status":"active","optionGroup":"Kite"},
		{"path":"notes/b.md","contentTruncated":false,"status":"active","optionGroup":"Kite"},
		{"path":"notes/c.md","contentTruncated":false,"status":"active","optionGroup":"Kite"},
		{"path":"notes/d.md","contentTruncated":false,"status":"active","optionGroup":"Kite"}
	]`)
	got := compactAgentCodeTable(raw)
	var table decodedTableResult
	require.NoError(t, json.Unmarshal(got, &table), string(got))
	require.Equal(t, agentCodeTableFormat, table.Format)
	require.JSONEq(t, string(raw), string(reconstructTableRows(t, table)))
}

func TestAgentCodeTableFlagIsDiscoverable(t *testing.T) {
	commandOptions := newRuntimeOptionsForTest(t)
	selected, err := commandOptions.selectAgentSurface(vaultconfig.WithEnv(context.Background(), testkit.Env(t)), "code execute")
	require.NoError(t, err)
	payload, err := json.Marshal(selected)
	require.NoError(t, err)
	require.Contains(t, string(payload), `"name":"table"`)
}

func TestAgentCodeExecuteTableCLIAndSpillBehavior(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Node.js is required for JavaScript execution")
	}
	vault := setupAgentTestVault(t, map[string]string{"README.md": "# Fixture\n"})
	ctx := vaultconfig.WithEnv(context.Background(), vault.env)

	wideRowsScript := `
		console.log("diag-line");
		console.warn("warn-line");
		return Array.from({length: 24}, (_, i) => ({
			kbId: "R" + String(i + 1).padStart(2, "0"),
			optionGroup: i % 2 === 0 ? "Kite" : "Lark",
			subkind: "control",
			status: i % 3 === 0 ? "closed" : "active",
			validFrom: "2026-04-01",
			validUntil: i % 4 === 0 ? "2026-04-30" : null,
			headline: "Rule headline " + i,
			provenanceSource: "minutes",
			passageLocator: "L" + (i + 1)
		}));
	`
	wantDiags := []string{"log: diag-line", "warn: warn-line"}

	t.Run("default-output-untouched-and-opt-in-table-compacts-losslessly", func(t *testing.T) {
		plainOut, stderr, err := runRootCLI(t, ctx, []string{"agent", "code", "execute", "--vault", vault.name, "--inline", "--code", wideRowsScript})
		require.NoError(t, err, stderr)
		var plain agentcode.ExecuteResult
		require.NoError(t, json.Unmarshal([]byte(plainOut), &plain), plainOut)
		require.True(t, plain.OK)
		require.Equal(t, wantDiags, plain.Diagnostics)
		require.Equal(t, byte('['), bytes.TrimSpace(plain.Result)[0])

		tableOut, stderr, err := runRootCLI(t, ctx, []string{"agent", "code", "execute", "--vault", vault.name, "--table", "--inline", "--code", wideRowsScript})
		require.NoError(t, err, stderr)
		var tabular agentcode.ExecuteResult
		require.NoError(t, json.Unmarshal([]byte(tableOut), &tabular), tableOut)
		require.True(t, tabular.OK)
		require.Equal(t, wantDiags, tabular.Diagnostics)
		require.Less(t, len(tableOut), len(plainOut))

		var decoded decodedTableResult
		require.NoError(t, json.Unmarshal(tabular.Result, &decoded), string(tabular.Result))
		require.Equal(t, agentCodeTableFormat, decoded.Format)
		require.Equal(t, []string{"kbId", "optionGroup", "subkind", "status", "validFrom", "validUntil", "headline", "provenanceSource", "passageLocator"}, decoded.Columns)
		require.Len(t, decoded.Rows, 24)
		require.JSONEq(t, string(plain.Result), string(reconstructTableRows(t, decoded)))
	})

	t.Run("table-avoids-spill-when-compacted-fits-budget", func(t *testing.T) {
		// Plain output is ~5.2 KB; set --max-stdout-bytes 4000 so plain spills and --table stays inline.
		plainOut, stderr, err := runRootCLI(t, ctx, []string{"agent", "code", "execute", "--vault", vault.name, "--max-stdout-bytes", "4000", "--code", wideRowsScript})
		require.NoError(t, err, stderr)
		plainSpill := decodeSpillEnvelope(t, []byte(plainOut))
		require.True(t, plainSpill.Spilled)

		tableOut, stderr, err := runRootCLI(t, ctx, []string{"agent", "code", "execute", "--vault", vault.name, "--table", "--max-stdout-bytes", "4000", "--code", wideRowsScript})
		require.NoError(t, err, stderr)
		var tabular agentcode.ExecuteResult
		require.NoError(t, json.Unmarshal([]byte(tableOut), &tabular), tableOut)
		require.True(t, tabular.OK)
		var decoded decodedTableResult
		require.NoError(t, json.Unmarshal(tabular.Result, &decoded), string(tabular.Result))
		require.Equal(t, agentCodeTableFormat, decoded.Format)
		require.Len(t, decoded.Rows, 24)
	})

	t.Run("table-spills-cleanly-through-existing-spill-path", func(t *testing.T) {
		// Force spill with --max-stdout-bytes 1500 so even the compacted table spills.
		stdout, stderr, err := runRootCLI(t, ctx, []string{"agent", "code", "execute", "--vault", vault.name, "--table", "--max-stdout-bytes", "1500", "--code", wideRowsScript})
		require.NoError(t, err, stderr)
		envelope := decodeSpillEnvelope(t, []byte(stdout))
		require.True(t, envelope.OK)
		require.Equal(t, wantDiags, envelope.Diagnostics)
		require.Contains(t, envelope.OutputFile, filepath.Join(".rhizome", "state", "code-execute"))

		summary := envelope.Summary.(map[string]any)
		require.Equal(t, "object", summary["type"])
		fields := summary["fields"].(map[string]any)
		require.Equal(t, agentCodeTableFormat, fields["format"])

		data, err := os.ReadFile(envelope.OutputFile)
		require.NoError(t, err)
		var spilled struct {
			OK          bool            `json:"ok"`
			Result      json.RawMessage `json:"result"`
			Diagnostics []string        `json:"diagnostics"`
			Timing      map[string]any  `json:"timing"`
		}
		require.NoError(t, json.Unmarshal(data, &spilled), string(data))
		require.True(t, spilled.OK)
		require.Equal(t, wantDiags, spilled.Diagnostics)
		require.Contains(t, spilled.Timing, "scriptMs")
		var decoded decodedTableResult
		require.NoError(t, json.Unmarshal(spilled.Result, &decoded), string(spilled.Result))
		require.Equal(t, agentCodeTableFormat, decoded.Format)
		require.Len(t, decoded.Rows, 24)
	})

	t.Run("table-with-output-file-writes-table-envelope", func(t *testing.T) {
		outPath := filepath.Join(t.TempDir(), "table.json")
		stdout, stderr, err := runRootCLI(t, ctx, []string{"agent", "code", "execute", "--vault", vault.name, "--table", "--output-file", outPath, "--code", wideRowsScript})
		require.NoError(t, err, stderr)
		envelope := decodeSpillEnvelope(t, []byte(stdout))
		require.Equal(t, outPath, envelope.OutputFile)
		data, err := os.ReadFile(outPath)
		require.NoError(t, err)
		var spilled struct {
			OK     bool               `json:"ok"`
			Result decodedTableResult `json:"result"`
		}
		require.NoError(t, json.Unmarshal(data, &spilled), string(data))
		require.True(t, spilled.OK)
		require.Equal(t, agentCodeTableFormat, spilled.Result.Format)
		require.Len(t, spilled.Result.Rows, 24)
	})

	t.Run("table-preserves-file-omissions-when-spilling", func(t *testing.T) {
		omissionScript := `
			return Array.from({length: 60}, (_, i) => ({
				path: "notes/file-" + i + ".md",
				contentOmittedReason: "budget",
				optionGroup: "Kite",
				status: "active"
			}));
		`
		stdout, stderr, err := runRootCLI(t, ctx, []string{"agent", "code", "execute", "--vault", vault.name, "--table", "--max-stdout-bytes", "1500", "--code", omissionScript})
		require.NoError(t, err, stderr)
		envelope := decodeSpillEnvelope(t, []byte(stdout))
		omissions, ok := envelope.Preserved["fileOmissions"].(map[string]any)
		require.True(t, ok, "fileOmissions should be preserved on spill")
		require.EqualValues(t, 60, omissions["count"])
	})

	t.Run("table-preserves-metadata-mismatch-on-spill", func(t *testing.T) {
		script := `
			return Array.from({length: 60}, (_, i) => ({
				path: "notes/file-" + i + ".md",
				metadataStatus: i === 1 ? "differs_from_live" : "matches_live",
				optionGroup: "Kite",
				status: "active"
			}));
		`
		stdout, stderr, err := runRootCLI(t, ctx, []string{"agent", "code", "execute", "--vault", vault.name, "--table", "--max-stdout-bytes", "1500", "--code", script})
		require.NoError(t, err, stderr)
		envelope := decodeSpillEnvelope(t, []byte(stdout))
		omissions, ok := envelope.Preserved["fileOmissions"].(map[string]any)
		require.True(t, ok, "metadata mismatch must survive a table spill")
		require.EqualValues(t, 1, omissions["count"])
		require.Contains(t, omissions["items"], map[string]any{"at": "$[1]", "metadataStatus": "differs_from_live", "path": "notes/file-1.md"})
	})

	t.Run("table-preserves-failures-and-ineligible-envelopes", func(t *testing.T) {
		stdout, _, err := runRootCLI(t, ctx, []string{"agent", "code", "execute", "--vault", vault.name, "--table", "--code", `console.log("before-throw"); throw new Error("script failed");`})
		require.Error(t, err)
		var failed agentcode.ExecuteResult
		require.NoError(t, json.Unmarshal([]byte(stdout), &failed), stdout)
		require.False(t, failed.OK)
		require.NotNil(t, failed.Error)
		require.Equal(t, []string{"log: before-throw"}, failed.Diagnostics)

		wrappedScript := `return {warnings: ["partial"], items: [{kbId: "R1", status: "active"}, {kbId: "R2", status: "closed"}]};`
		stdout, stderr, err := runRootCLI(t, ctx, []string{"agent", "code", "execute", "--vault", vault.name, "--table", "--code", wrappedScript})
		require.NoError(t, err, stderr)
		var wrapped agentcode.ExecuteResult
		require.NoError(t, json.Unmarshal([]byte(stdout), &wrapped), stdout)
		require.True(t, wrapped.OK)
		require.JSONEq(t, `{"warnings":["partial"],"items":[{"kbId":"R1","status":"active"},{"kbId":"R2","status":"closed"}]}`, string(wrapped.Result))
	})
}
