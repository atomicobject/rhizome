package agentcode

import (
	"bytes"
	"cmp"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	// OutcomeEvidencePrefix identifies the runtime-owned outcome evidence
	// diagnostic emitted when managed code execution observes failures,
	// incomplete reads, warnings, or writes.
	OutcomeEvidencePrefix     = "outcome_evidence: "
	runtimeAccessDeniedPrefix = "runtime_access_denied: "

	maxOutcomeEvidenceEvents  = 16
	maxBufferedOutcomeEvents  = 64
	maxOutcomeEvidenceBytes   = 4096
	maxOutcomeEvidenceCodes   = 8
	maxOutcomeEvidenceReasons = 6
	maxOutcomeEvidenceMessage = 240
)

type outcomeEvidence struct {
	Events    []outcomeEvidenceEvent `json:"events,omitempty"`
	Omitted   int                    `json:"omitted,omitempty"`
	Truncated bool                   `json:"truncated,omitempty"`
}

type outcomeEvidenceEvent struct {
	Op                 string         `json:"op"`
	Kind               string         `json:"kind"`
	Code               string         `json:"code,omitempty"`
	Message            string         `json:"message,omitempty"`
	Status             string         `json:"status,omitempty"`
	Path               []string       `json:"path,omitempty"`
	Alias              string         `json:"alias,omitempty"`
	NextOffset         *int           `json:"nextOffset,omitempty"`
	ReturnedCount      *int           `json:"returnedCount,omitempty"`
	Decision           string         `json:"decision,omitempty"`
	TransactionID      string         `json:"transactionId,omitempty"`
	RecoveryPending    bool           `json:"recoveryPending,omitempty"`
	HasReceipt         bool           `json:"hasReceipt,omitempty"`
	RecoveredCount     int            `json:"recoveredCount,omitempty"`
	RecoveredTruncated bool           `json:"recoveredTruncated,omitempty"`
	ExitCode           int            `json:"exitCode,omitempty"`
	ErrorCount         int            `json:"errorCount,omitempty"`
	MayHaveExecuted    bool           `json:"mayHaveExecuted,omitempty"`
	Omitted            int            `json:"omitted,omitempty"`
	Deduped            int            `json:"deduped,omitempty"`
	Truncated          int            `json:"truncated,omitempty"`
	Remaining          int            `json:"remaining,omitempty"`
	Reasons            map[string]int `json:"reasons,omitempty"`
	Codes              []string       `json:"codes,omitempty"`
	Count              int            `json:"count,omitempty"`
}

// IsOutcomeEvidenceDiagnostic reports whether line is a runtime-owned outcome
// evidence diagnostic.
func IsOutcomeEvidenceDiagnostic(line string) bool {
	return strings.HasPrefix(line, OutcomeEvidencePrefix)
}

// BoundOutcomeEvidenceDiagnostic re-bounds an outcome evidence diagnostic so
// its UTF-8 encoding fits within maxBytes while remaining valid JSON and
// keeping an explicit omission count whenever events are shed.
func BoundOutcomeEvidenceDiagnostic(line string, maxBytes int) string {
	if !IsOutcomeEvidenceDiagnostic(line) {
		return line
	}
	var parsed outcomeEvidence
	if json.Unmarshal([]byte(strings.TrimPrefix(line, OutcomeEvidencePrefix)), &parsed) != nil {
		return OutcomeEvidencePrefix + `{"omitted":1,"truncated":true}`
	}
	normalized := sanitizeOutcomeEvidence(&parsed)
	if normalized == nil {
		return OutcomeEvidencePrefix + `{"omitted":1,"truncated":true}`
	}
	return formatOutcomeEvidenceDiagnostic(normalized, maxBytes)
}

func sanitizeOutcomeEvidence(raw *outcomeEvidence) *outcomeEvidence {
	if raw == nil {
		return nil
	}
	buf := outcomeEvidenceBuffer{limit: maxBufferedOutcomeEvents, omitted: max(0, raw.Omitted), truncated: raw.Truncated}
	for _, candidate := range raw.Events {
		buf.add(candidate)
	}
	return buf.snapshot(maxOutcomeEvidenceEvents)
}

type outcomeEvidenceBuffer struct {
	limit     int
	events    []outcomeEvidenceEvent
	byKey     map[string]int
	omitted   int
	truncated bool
}

func (b *outcomeEvidenceBuffer) add(candidate outcomeEvidenceEvent) {
	clean, ok := sanitizeOutcomeEvidenceEvent(candidate)
	if !ok {
		b.omitted++
		b.truncated = true
		return
	}
	key := outcomeEventCoalesceKey(clean)
	if idx, exists := b.byKey[key]; exists {
		mergeOutcomeEvidenceEvent(&b.events[idx], clean)
		return
	}
	limit := b.limit
	if limit <= 0 {
		limit = maxBufferedOutcomeEvents
	}
	if len(b.events) >= limit {
		worstIdx, worstPriority := -1, outcomeKindPriority(clean.Kind)
		for i := len(b.events) - 1; i >= 0; i-- {
			if p := outcomeKindPriority(b.events[i].Kind); p > worstPriority {
				worstIdx, worstPriority = i, p
			}
		}
		if worstIdx >= 0 {
			// Match the runner's insertion order after eviction. Otherwise
			// a second late failure would precede the first on interruption.
			b.events = slices.Delete(b.events, worstIdx, worstIdx+1)
			// A merged event's error count can differ from its original key.
			for k, i := range b.byKey {
				if i == worstIdx {
					delete(b.byKey, k)
				} else if i > worstIdx {
					b.byKey[k] = i - 1
				}
			}
			b.byKey[key] = len(b.events)
			b.events = append(b.events, clean)
		}
		b.omitted++
		b.truncated = true
		return
	}
	if b.byKey == nil {
		b.byKey = make(map[string]int, min(limit, 16))
	}
	b.byKey[key] = len(b.events)
	b.events = append(b.events, clean)
}

func (b *outcomeEvidenceBuffer) snapshot(maxEvents int) *outcomeEvidence {
	if len(b.events) == 0 && b.omitted == 0 {
		return nil
	}
	events := append([]outcomeEvidenceEvent(nil), b.events...)
	slices.SortStableFunc(events, func(a, b outcomeEvidenceEvent) int {
		return cmp.Compare(outcomeKindPriority(a.Kind), outcomeKindPriority(b.Kind))
	})
	omitted := b.omitted
	if len(events) > maxEvents {
		omitted += len(events) - maxEvents
		events = events[:maxEvents]
	}
	return &outcomeEvidence{Events: events, Omitted: omitted, Truncated: b.truncated || omitted > 0}
}

func sanitizeOutcomeEvidenceEvent(in outcomeEvidenceEvent) (outcomeEvidenceEvent, bool) {
	op, ok := sanitizeOpName(in.Op)
	if !ok {
		return outcomeEvidenceEvent{}, false
	}
	out := outcomeEvidenceEvent{Op: op, Kind: in.Kind}
	if in.Count > 1 {
		out.Count = in.Count
	}
	switch in.Kind {
	case "mutation":
		switch in.Decision {
		case "committed", "unresolved", "restored", "not_started", "uncertain", "completed":
			out.Decision = in.Decision
		default:
			return outcomeEvidenceEvent{}, false
		}
		out.TransactionID = sanitizeToken(in.TransactionID, 64, func(c byte) bool {
			return isAlphaNum(c) || c == '_' || c == '.' || c == ':' || c == '-'
		})
		out.RecoveryPending, out.HasReceipt = in.RecoveryPending, in.HasReceipt
		out.RecoveredCount, out.RecoveredTruncated = max(0, in.RecoveredCount), in.RecoveredTruncated
		out.MayHaveExecuted = in.MayHaveExecuted
	case "failure":
		out.Code = sanitizeToken(in.Code, 64, func(c byte) bool {
			return isAlphaNum(c) || c == '_' || c == '.' || c == '-'
		})
		if out.Code == "" {
			out.Code = "operation_failed"
		}
		if op == "ontology_query" {
			out.Message = utf8Prefix(strings.Join(strings.Fields(in.Message), " "), maxOutcomeEvidenceMessage)
		}
		out.ExitCode, out.ErrorCount, out.MayHaveExecuted = max(0, in.ExitCode), max(0, in.ErrorCount), in.MayHaveExecuted
	case "action":
		if in.Status != "refused" && in.Status != "error" {
			return outcomeEvidenceEvent{}, false
		}
		out.Status = in.Status
	case "recipe_partial":
		out.ExitCode, out.ErrorCount = max(0, in.ExitCode), max(0, in.ErrorCount)
	case "coverage":
		out.Status = sanitizeToken(in.Status, 40, func(c byte) bool {
			return (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_'
		})
		if out.Status == "" {
			out.Status = "incomplete"
		}
		out.Remaining = max(0, in.Remaining)
		for _, segment := range in.Path[:min(8, len(in.Path))] {
			if value := sanitizeAlias(segment); value != "" {
				out.Path = append(out.Path, value)
			}
		}
		if in.Alias != "" {
			out.Alias = sanitizeAlias(in.Alias)
		}
		if in.ReturnedCount != nil && *in.ReturnedCount >= 0 {
			v := *in.ReturnedCount
			out.ReturnedCount = &v
		}
		if in.NextOffset != nil && *in.NextOffset >= 0 {
			v := *in.NextOffset
			out.NextOffset = &v
		}
		out.Count = max(0, in.Count)
	case "files":
		out.Omitted, out.Deduped, out.Truncated, out.Remaining = max(0, in.Omitted), max(0, in.Deduped), max(0, in.Truncated), max(0, in.Remaining)
		out.Reasons = sanitizeReasons(in.Reasons)
		if out.Omitted == 0 && out.Deduped == 0 && out.Truncated == 0 && out.Remaining == 0 && len(out.Reasons) == 0 {
			return outcomeEvidenceEvent{}, false
		}
	case "warning":
		out.Count = max(1, in.Count)
		out.Codes = sanitizeWarningCodes(in.Codes)
	default:
		return outcomeEvidenceEvent{}, false
	}
	return out, true
}

func outcomeKindPriority(kind string) int {
	switch kind {
	case "mutation":
		return 1
	case "failure", "action", "recipe_partial":
		return 2
	case "coverage", "files":
		return 3
	case "warning":
		return 4
	default:
		return 5
	}
}

func outcomeEventCoalesceKey(e outcomeEvidenceEvent) string {
	switch e.Kind {
	case "files", "warning":
		return e.Kind + ":" + e.Op
	case "mutation":
		return e.Kind + ":" + e.Op + ":" + e.Decision + ":" + e.TransactionID
	case "coverage":
		next := "-"
		if e.NextOffset != nil {
			next = strconv.Itoa(*e.NextOffset)
		}
		return e.Kind + ":" + e.Op + ":" + e.Alias + ":" + strings.Join(e.Path, ".") + ":" + e.Status + ":" + next + ":" + strconv.Itoa(e.Remaining)
	case "action":
		return e.Kind + ":" + e.Op + ":" + e.Status
	case "recipe_partial":
		return e.Kind + ":" + e.Op + ":" + strconv.Itoa(e.ExitCode) + ":" + strconv.Itoa(e.ErrorCount)
	default:
		return e.Kind + ":" + e.Op + ":" + e.Code + ":" + strconv.Itoa(e.ExitCode) + ":" + strconv.FormatBool(e.MayHaveExecuted)
	}
}

func mergeOutcomeEvidenceEvent(dst *outcomeEvidenceEvent, src outcomeEvidenceEvent) {
	switch dst.Kind {
	case "files":
		dst.Omitted += src.Omitted
		dst.Deduped += src.Deduped
		dst.Truncated += src.Truncated
		dst.Remaining += src.Remaining
		if len(src.Reasons) > 0 {
			if dst.Reasons == nil {
				dst.Reasons = map[string]int{}
			}
			for reason, n := range src.Reasons {
				if _, exists := dst.Reasons[reason]; !exists && len(dst.Reasons) >= maxOutcomeEvidenceReasons {
					reason = "other"
				}
				dst.Reasons[reason] += n
			}
		}
		dst.Count = max(1, dst.Count) + max(1, src.Count)
	case "warning":
		dst.Count += max(1, src.Count)
		if len(src.Codes) > 0 {
			dst.Codes = sanitizeWarningCodes(append(dst.Codes, src.Codes...))
		}
	case "mutation":
		dst.RecoveryPending = dst.RecoveryPending || src.RecoveryPending
		dst.HasReceipt = dst.HasReceipt || src.HasReceipt
		dst.RecoveredCount = max(dst.RecoveredCount, src.RecoveredCount)
		dst.RecoveredTruncated = dst.RecoveredTruncated || src.RecoveredTruncated
		dst.MayHaveExecuted = dst.MayHaveExecuted || src.MayHaveExecuted
		dst.Count = max(1, dst.Count) + max(1, src.Count)
	default:
		dst.Message = cmp.Or(dst.Message, src.Message)
		dst.ErrorCount += src.ErrorCount
		dst.Count = max(1, dst.Count) + max(1, src.Count)
	}
}

func formatOutcomeEvidenceDiagnostic(ev *outcomeEvidence, maxBytes int) string {
	if ev == nil || (len(ev.Events) == 0 && ev.Omitted == 0) {
		return ""
	}
	if maxBytes <= 0 {
		maxBytes = maxOutcomeEvidenceBytes
	}
	current := outcomeEvidence{Events: append([]outcomeEvidenceEvent(nil), ev.Events...), Omitted: ev.Omitted, Truncated: ev.Truncated}
	for {
		if encoded, err := encodeCompactJSON(current); err == nil && len(OutcomeEvidencePrefix)+len(encoded) <= maxBytes {
			return OutcomeEvidencePrefix + string(encoded)
		}
		if len(current.Events) == 0 {
			encoded, _ := encodeCompactJSON(outcomeEvidence{Omitted: max(1, current.Omitted), Truncated: true})
			return OutcomeEvidencePrefix + string(encoded)
		}
		// The fact that something failed outlasts the reason for it.
		if i := slices.IndexFunc(current.Events, func(e outcomeEvidenceEvent) bool { return e.Message != "" }); i >= 0 {
			for ; i < len(current.Events); i++ {
				current.Events[i].Message = ""
			}
			continue
		}
		current.Events = current.Events[:len(current.Events)-1]
		current.Omitted++
		current.Truncated = true
	}
}

func encodeCompactJSON(value any) ([]byte, error) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

func sanitizeOpName(raw string) (string, bool) {
	if len(raw) == 0 || raw[0] < 'a' || raw[0] > 'z' {
		return "", false
	}
	s := sanitizeToken(raw, 64, func(c byte) bool {
		return (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_'
	})
	return s, s != ""
}

func sanitizeAlias(raw string) string {
	if len(raw) == 0 || !((raw[0] >= 'a' && raw[0] <= 'z') || (raw[0] >= 'A' && raw[0] <= 'Z') || raw[0] == '_') {
		return "invalid_alias"
	}
	if s := sanitizeToken(raw, 64, func(c byte) bool { return isAlphaNum(c) || c == '_' }); s != "" {
		return s
	}
	return "invalid_alias"
}

func sanitizeReasons(in map[string]int) map[string]int {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]int, min(len(in), maxOutcomeEvidenceReasons))
	for _, key := range slices.Sorted(maps.Keys(in)) {
		count := in[key]
		if count <= 0 {
			continue
		}
		clean := sanitizeToken(key, 32, func(c byte) bool { return isAlphaNum(c) || c == '_' || c == '-' })
		if clean == "" {
			clean = "other"
		}
		if _, exists := out[clean]; !exists && len(out) >= maxOutcomeEvidenceReasons {
			clean = "other"
		}
		out[clean] += count
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func sanitizeWarningCodes(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, min(len(in), maxOutcomeEvidenceCodes))
	for _, raw := range in {
		if clean := sanitizeToken(raw, 48, func(c byte) bool {
			return isAlphaNum(c) || c == '_' || c == '.' || c == ':' || c == '-'
		}); clean != "" {
			out = append(out, clean)
		}
	}
	slices.Sort(out)
	out = slices.Compact(out)
	if len(out) > maxOutcomeEvidenceCodes {
		out = out[:maxOutcomeEvidenceCodes]
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func sanitizeToken(raw string, maxLen int, allow func(byte) bool) string {
	if len(raw) == 0 || len(raw) > maxLen || !utf8.ValidString(raw) {
		return ""
	}
	for i := 0; i < len(raw); i++ {
		if !allow(raw[i]) {
			return ""
		}
	}
	return raw
}

func isAlphaNum(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}
