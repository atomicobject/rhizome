package cmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/atomicobject/rhizome/pkg/app/agentcode"
)

// maxSpillEnvelopeBytes bounds the stdout summary for a spilled result,
// including its trailing newline.
const maxSpillEnvelopeBytes = 4 << 10
const spillErrorCodeBytes = 64

const spillHint = "outputFile holds the full execution envelope ({ok, result, timing, ...}); your script's return value is under .result (e.g. jq '.result' <outputFile>). Read outputFile with a file read (by line range when large) or query it with jq; rerun with --inline to print it all on stdout."

// spillPreservedKeys are top-level result keys an agent must see even when the
// rest of the result is spilled: they qualify the evidence in the file.
var spillPreservedKeys = []string{"warnings", "errors", "error", "coverage", "truncated", "outputTruncated", "omitted", "truncatedFiles", "unembeddedCount", "narrowingHint"}

type agentCodeSpillEnvelope struct {
	OK              bool           `json:"ok"`
	Spilled         bool           `json:"spilled"`
	OutputFile      string         `json:"outputFile"`
	OutputBytes     int            `json:"outputBytes"`
	OutputLines     int            `json:"outputLines"`
	MayHaveExecuted *bool          `json:"mayHaveExecuted,omitempty"`
	Summary         any            `json:"summary,omitempty"`
	Preserved       map[string]any `json:"preserved,omitempty"`
	Error           map[string]any `json:"error,omitempty"`
	Diagnostics     []string       `json:"diagnostics,omitempty"`
	Hint            string         `json:"hint"`
}

// spillDetail sets how much the stdout envelope previews; byte limits are
// JSON-encoded sizes. Levels shed detail until the envelope fits, and the
// last levels keep file facts, ok, mayHaveExecuted, error, and bounded
// runtime outcome evidence / access denial when present.
type spillDetail struct {
	summaryFields, scalarBytes, preservedBytes, diagnostics, diagnosticBytes, evidenceBytes, denialBytes, omissionItems, errorBytes, detailsBytes int
	minimal                                                                                                                                       bool
}

var spillDetailLevels = []spillDetail{
	{summaryFields: 30, scalarBytes: 120, preservedBytes: 600, diagnostics: 5, diagnosticBytes: 240, evidenceBytes: 1200, denialBytes: 240, omissionItems: 8, errorBytes: 1000, detailsBytes: 600},
	{summaryFields: 12, scalarBytes: 80, preservedBytes: 200, diagnostics: 2, diagnosticBytes: 160, evidenceBytes: 600, denialBytes: 160, omissionItems: 3, errorBytes: 400, detailsBytes: 200},
	{summaryFields: 0, scalarBytes: 60, preservedBytes: 80, evidenceBytes: 300, denialBytes: 160, errorBytes: 200},
	{evidenceBytes: 160, denialBytes: 120, errorBytes: 200, minimal: true},
	{evidenceBytes: 96, denialBytes: 80, errorBytes: 200, minimal: true},
}

// Reserve the largest minimal summary before running a possibly mutating
// script. The runtime emits at most one evidence record and one denial.
// Evidence is compact JSON embedded in a JSON string, so quotes and
// backslashes can double its byte count. Other limits already include quotes.
func spillEnvelopeFits(path string) bool {
	detail := spillDetailLevels[len(spillDetailLevels)-1]
	mayHaveExecuted := false // "false" takes one more byte than "true".
	probe := agentCodeSpillEnvelope{
		Spilled: true, OutputFile: path, Hint: spillHint,
		OutputBytes: math.MaxInt, OutputLines: math.MaxInt,
		MayHaveExecuted: &mayHaveExecuted,
		Error: map[string]any{
			"code":    strings.Repeat("x", spillErrorCodeBytes-2),
			"message": strings.Repeat("x", detail.errorBytes-2),
		},
		Diagnostics: []string{
			strings.Repeat(`\`, detail.evidenceBytes),
			strings.Repeat("x", detail.denialBytes-2),
		},
	}
	line, err := encodeJSONLine(probe)
	return err == nil && len(line) <= maxSpillEnvelopeBytes
}

// buildSpillEnvelope returns the stdout line for a spilled result, at most
// maxSpillEnvelopeBytes long, or errEnvelopeLarge when even the minimal
// envelope cannot fit.
func buildSpillEnvelope(result agentcode.ExecuteResult, path string, data []byte) ([]byte, error) {
	var value any
	decoder := json.NewDecoder(bytes.NewReader(result.Result))
	decoder.UseNumber()
	parsed := decoder.Decode(&value) == nil
	scan := &omissionScan{}
	if parsed {
		scan.walk(value, "$", 0)
	}
	mayHaveExecuted := detailsMayHaveExecuted(result.Error)
	logDiagnostics, evidenceDiagnostics, denialDiagnostics := partitionSpillDiagnostics(result.Diagnostics)
	for _, detail := range spillDetailLevels {
		envelope := agentCodeSpillEnvelope{
			OK: result.OK, Spilled: true, OutputFile: path, OutputBytes: len(data), OutputLines: bytes.Count(data, []byte("\n")),
			MayHaveExecuted: mayHaveExecuted, Hint: spillHint,
		}
		if !detail.minimal {
			if parsed {
				envelope.Summary = summarizeSpillValue(value, detail)
				envelope.Preserved = preservedSpillFields(value, scan, detail)
			} else {
				envelope.Summary = map[string]any{"type": "unparsed"}
			}
			for i := max(0, len(logDiagnostics)-detail.diagnostics); i < len(logDiagnostics); i++ {
				envelope.Diagnostics = append(envelope.Diagnostics, truncateJSONString(logDiagnostics[i], detail.diagnosticBytes))
			}
		}
		for _, ev := range evidenceDiagnostics {
			envelope.Diagnostics = append(envelope.Diagnostics, agentcode.BoundOutcomeEvidenceDiagnostic(ev, detail.evidenceBytes))
		}
		for _, denial := range denialDiagnostics {
			envelope.Diagnostics = append(envelope.Diagnostics, truncateJSONString(denial, detail.denialBytes))
		}
		if result.Error != nil {
			envelope.Error = map[string]any{
				"code":    truncateJSONString(result.Error.Code, spillErrorCodeBytes),
				"message": truncateJSONString(result.Error.Message, detail.errorBytes),
			}
			if result.Error.Details != nil && detail.detailsBytes > 0 {
				envelope.Error["details"] = boundedSpillValue(result.Error.Details, detail.detailsBytes)
			}
		}
		encoded, err := encodeJSONLine(envelope)
		if err != nil {
			return nil, err
		}
		if len(encoded) <= maxSpillEnvelopeBytes {
			return encoded, nil
		}
	}
	return nil, errEnvelopeLarge
}

func partitionSpillDiagnostics(diagnostics []string) (logs, evidence, denials []string) {
	for _, line := range diagnostics {
		switch {
		case agentcode.IsOutcomeEvidenceDiagnostic(line):
			evidence = append(evidence, line)
		case strings.HasPrefix(line, "runtime_access_denied: "):
			denials = append(denials, line)
		default:
			logs = append(logs, line)
		}
	}
	return logs, evidence, denials
}

func detailsMayHaveExecuted(executeError *agentcode.ExecuteError) *bool {
	if executeError == nil || executeError.Details == nil {
		return nil
	}
	encoded, err := json.Marshal(executeError.Details)
	if err != nil {
		return nil
	}
	var details struct {
		MayHaveExecuted *bool `json:"mayHaveExecuted"`
	}
	if json.Unmarshal(encoded, &details) != nil {
		return nil
	}
	return details.MayHaveExecuted
}

func summarizeSpillValue(value any, detail spillDetail) any {
	switch v := value.(type) {
	case map[string]any:
		summary := map[string]any{"type": "object", "keyCount": len(v)}
		if detail.summaryFields == 0 {
			return summary
		}
		keys := sortedKeys(v)
		if len(keys) > detail.summaryFields {
			keys = keys[:detail.summaryFields]
			summary["keysOmitted"] = len(v) - detail.summaryFields
		}
		fields := make(map[string]any, len(keys))
		for _, key := range keys {
			fields[truncateJSONString(key, 64)] = previewSpillValue(v[key], detail.scalarBytes)
		}
		summary["fields"] = fields
		return summary
	case []any:
		summary := map[string]any{"type": "array", "length": len(v)}
		if len(v) > 0 && detail.summaryFields > 0 {
			summary["first"] = previewSpillValue(v[0], detail.scalarBytes)
		}
		return summary
	default:
		return previewSpillValue(value, detail.scalarBytes)
	}
}

// previewSpillValue renders scalars (strings truncated) and replaces
// containers with their sizes.
func previewSpillValue(value any, limit int) any {
	switch v := value.(type) {
	case string:
		return truncateJSONString(v, limit)
	case map[string]any:
		return fmt.Sprintf("{object: %d keys}", len(v))
	case []any:
		return fmt.Sprintf("[array: %d items]", len(v))
	case bool, nil:
		return v
	case json.Number:
		if len(v) <= limit {
			return v
		}
	}
	encoded, _ := encodeJSONLine(value)
	return truncateJSONString(string(bytes.TrimSpace(encoded)), limit)
}

// boundedSpillValue keeps value whole when its JSON fits limit and otherwise
// replaces it with a truncated preview and its size.
func boundedSpillValue(value any, limit int) any {
	encoded, err := encodeJSONLine(value)
	if err != nil {
		return nil
	}
	encoded = bytes.TrimSpace(encoded)
	if len(encoded) <= limit {
		return value
	}
	return map[string]any{"preview": truncateJSONString(string(encoded), limit/2), "bytes": len(encoded)}
}

func preservedSpillFields(value any, scan *omissionScan, detail spillDetail) map[string]any {
	preserved := map[string]any{}
	if object, ok := value.(map[string]any); ok {
		for _, key := range spillPreservedKeys {
			if field, ok := object[key]; ok {
				preserved[key] = boundedSpillValue(field, detail.preservedBytes)
			}
		}
	}
	if scan.count > 0 {
		items := scan.items[:min(len(scan.items), detail.omissionItems)]
		preserved["fileOmissions"] = map[string]any{
			"count":           scan.count,
			"sampleTruncated": scan.count > len(items),
			"items":           items,
			"note":            "Check rzm.files for unmatched inputs, unread or clipped bodies and metadata that differs from live content. remaining > 0 means unread files.",
		}
	}
	if len(preserved) == 0 {
		return nil
	}
	return preserved
}

const (
	maxOmissionSamples = 8
	maxWalkDepth       = 32
	maxWalkPathBytes   = 160
)

// omissionScan samples file entries and batches with incomplete or
// conflicting evidence. It stops descending at maxWalkDepth.
type omissionScan struct {
	items []map[string]any
	count int
}

func (s *omissionScan) walk(value any, at string, depth int) {
	if depth > maxWalkDepth {
		return
	}
	switch v := value.(type) {
	case map[string]any:
		item := map[string]any{}
		if reason, ok := v["contentOmittedReason"].(string); ok && reason != "" {
			item["contentOmittedReason"] = truncateJSONString(reason, 60)
		}
		if truncated, ok := v["contentTruncated"].(bool); ok && truncated {
			item["contentTruncated"] = true
		}
		if v["metadataStatus"] == "differs_from_live" {
			item["metadataStatus"] = v["metadataStatus"]
		}
		if _, isFiles := v["files"].([]any); isFiles {
			if indexes, ok := v["unmatchedInputIndexes"].([]any); ok && len(indexes) > 0 {
				item["unmatchedInputIndexes"] = boundedSpillValue(indexes, 120)
			}
			if remaining, ok := v["remaining"].(json.Number); ok {
				if n, err := remaining.Float64(); err == nil && n > 0 {
					item["remaining"] = remaining
				}
			}
		}
		if len(item) > 0 {
			s.count++
			if len(s.items) < maxOmissionSamples {
				item["at"] = at
				if path, ok := v["path"].(string); ok {
					item["path"] = truncateJSONString(path, 160)
				}
				s.items = append(s.items, item)
			}
		}
		for _, key := range sortedKeys(v) {
			s.walk(v[key], walkPath(at, "."+key), depth+1)
		}
	case []any:
		for i, element := range v {
			s.walk(element, walkPath(at, fmt.Sprintf("[%d]", i)), depth+1)
		}
	}
}

// walkPath appends segment to a JSON path, capping its length.
func walkPath(at, segment string) string {
	if strings.HasSuffix(at, "…") {
		return at
	}
	if len(at)+len(segment) > maxWalkPathBytes {
		return at + "…"
	}
	return at + segment
}

func sortedKeys(object map[string]any) []string {
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// encodeJSONLine encodes v as one JSON line without HTML escaping, so paths
// and prose keep their size.
func encodeJSONLine(v any) ([]byte, error) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// jsonStringBytes is the encoded size of text as a JSON string, quotes included.
func jsonStringBytes(text string) int {
	encoded, _ := encodeJSONLine(text)
	return len(encoded) - 1
}

// truncateJSONString shortens text, ending it with "…", so its JSON encoding
// takes at most limit bytes.
func truncateJSONString(text string, limit int) string {
	if jsonStringBytes(text) <= limit {
		return text
	}
	if limit < len(`"…"`) {
		return ""
	}
	cut := min(len(text), limit)
	for cut > 0 && cut < len(text) && !utf8.RuneStart(text[cut]) {
		cut--
	}
	runes := []rune(text[:cut])
	low, high := 0, len(runes)
	for low < high {
		mid := (low + high + 1) / 2
		if jsonStringBytes(string(runes[:mid])+"…") <= limit {
			low = mid
		} else {
			high = mid - 1
		}
	}
	return string(runes[:low]) + "…"
}
