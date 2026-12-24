package agentcode

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	moduleactions "github.com/atomicobject/rhizome/pkg/app/actions"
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
)

type writeOutcomeMode string

const (
	writeModeReceipt writeOutcomeMode = "receipt"
	writeModeAction  writeOutcomeMode = "action"
	writeModeCommit  writeOutcomeMode = "commit"
)

type writeCallRule struct {
	Operation string           `json:"op"`
	Action    string           `json:"action,omitempty"`
	Apply     bool             `json:"apply,omitempty"`
	Mode      writeOutcomeMode `json:"mode"`
}

// trackedWriteRules is the single write-classification owner shared between
// server dispatch observation and the managed JavaScript runner.
var trackedWriteRules = []writeCallRule{
	{Operation: "note_move", Mode: writeModeReceipt},
	{Operation: "action_run", Mode: writeModeAction},
	{Operation: "current_user", Action: "set", Mode: writeModeCommit},
	{Operation: "view", Action: "eject", Mode: writeModeCommit},
	{Operation: "validate", Action: "fix", Apply: true, Mode: writeModeCommit},
}

type outcomeEvidence struct {
	Events    []outcomeEvidenceEvent `json:"events,omitempty"`
	Omitted   int                    `json:"omitted,omitempty"`
	Truncated bool                   `json:"truncated,omitempty"`
}

type outcomeEvidenceEvent struct {
	Op                 string         `json:"op"`
	Kind               string         `json:"kind"`
	Code               string         `json:"code,omitempty"`
	Status             string         `json:"status,omitempty"`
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
			delete(b.byKey, outcomeEventCoalesceKey(b.events[worstIdx]))
			b.events[worstIdx] = clean
			b.byKey[key] = worstIdx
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
		return e.Kind + ":" + e.Op + ":" + e.Alias + ":" + e.Status + ":" + next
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

// mergeDiagnosticsWithProtected combines ordinary script/stderr logs with
// runtime-owned outcome evidence and runtime denial diagnostics inside
// maxExecuteDiagnostics. Protected diagnostics are never evicted by noisy logs.
func mergeDiagnosticsWithProtected(scriptLogs, stderrLogs []string, ev *outcomeEvidence, extraDenial string) []string {
	var logs []string
	var denial string
	for _, line := range scriptLogs {
		switch {
		case strings.HasPrefix(line, runtimeAccessDeniedPrefix):
			if denial == "" {
				denial = line
			}
		case IsOutcomeEvidenceDiagnostic(line):
			logs = append(logs, "log: "+line)
		default:
			logs = append(logs, line)
		}
	}
	for _, line := range stderrLogs {
		if IsOutcomeEvidenceDiagnostic(line) || strings.HasPrefix(line, runtimeAccessDeniedPrefix) {
			line = "stderr: " + line
		}
		logs = append(logs, line)
	}
	if denial == "" && strings.HasPrefix(extraDenial, runtimeAccessDeniedPrefix) {
		denial = extraDenial
	}

	var protected []string
	protectedBytes := 0
	if evLine := formatOutcomeEvidenceDiagnostic(sanitizeOutcomeEvidence(ev), maxOutcomeEvidenceBytes); evLine != "" {
		protected = append(protected, evLine)
		protectedBytes += len(evLine)
	}
	if denial != "" {
		denial = utf8Prefix(denial, maxExecuteDiagnostics)
		protected = append(protected, denial)
		protectedBytes += len(denial)
	}

	remaining := max(0, maxExecuteDiagnostics-protectedBytes)
	out := make([]string, 0, len(logs)+len(protected))
	for _, line := range logs {
		if remaining <= 0 {
			break
		}
		if len(line) > remaining {
			if line = utf8Prefix(line, remaining); line == "" {
				break
			}
		}
		out = append(out, line)
		remaining -= len(line)
	}
	out = append(out, protected...)
	if len(out) == 0 {
		return nil
	}
	return out
}

func protectedDiagnosticsOnly(diagnostics []string) []string {
	var out []string
	for _, line := range diagnostics {
		if IsOutcomeEvidenceDiagnostic(line) || strings.HasPrefix(line, runtimeAccessDeniedPrefix) {
			out = append(out, line)
		}
	}
	return out
}

func utf8Prefix(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	if limit <= 0 {
		return ""
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

type executionOutcomeRecorderKey struct{}

func withExecutionOutcomeRecorder(ctx context.Context, recorder *executionOutcomeRecorder) context.Context {
	if recorder == nil {
		return ctx
	}
	return context.WithValue(ctx, executionOutcomeRecorderKey{}, recorder)
}

func executionOutcomeRecorderFromContext(ctx context.Context) *executionOutcomeRecorder {
	if ctx == nil {
		return nil
	}
	recorder, _ := ctx.Value(executionOutcomeRecorderKey{}).(*executionOutcomeRecorder)
	return recorder
}

// executionOutcomeRecorder observes typed dispatch in Serve during managed
// execution so in-flight writes and mutation receipts survive hard kills
// without copying or scanning serialized responses.
type executionOutcomeRecorder struct {
	mu       sync.Mutex
	inFlight map[string]string
	buf      outcomeEvidenceBuffer
	denial   string
}

func newExecutionOutcomeRecorder() *executionOutcomeRecorder {
	return &executionOutcomeRecorder{
		inFlight: map[string]string{},
		buf:      outcomeEvidenceBuffer{limit: maxBufferedOutcomeEvents},
	}
}

func classifyWriteCall(op string, input map[string]any) (writeOutcomeMode, bool) {
	for _, rule := range trackedWriteRules {
		if rule.Operation != op {
			continue
		}
		if isDryRunMap(input) {
			return "", false
		}
		if rule.Action != "" {
			if action, _ := input["action"].(string); action != rule.Action {
				return "", false
			}
		}
		if rule.Apply {
			if apply, _ := input["apply"].(bool); !apply {
				return "", false
			}
		}
		return rule.Mode, true
	}
	return "", false
}

func isDryRunMap(m map[string]any) bool {
	if len(m) == 0 {
		return false
	}
	for _, key := range []string{"dryRun", "dry_run", "plan", "planned", "planOnly"} {
		if b, _ := m[key].(bool); b {
			return true
		}
	}
	for _, key := range []string{"apply", "applied"} {
		if b, ok := m[key].(bool); ok && !b {
			return true
		}
	}
	mode, _ := m["mode"].(string)
	return mode == "plan" || mode == "dry_run"
}

func isDryRunPayload(payload any) bool {
	switch p := payload.(type) {
	case map[string]any:
		return isDryRunMap(p)
	case json.RawMessage:
		var f struct {
			DryRun, Plan, Planned, PlanOnly bool
			DryRunSC                        bool `json:"dry_run"`
			Apply, Applied                  *bool
			Mode                            string
		}
		return json.Unmarshal(p, &f) == nil && (f.DryRun || f.DryRunSC || f.Plan || f.Planned || f.PlanOnly ||
			(f.Apply != nil && !*f.Apply) || (f.Applied != nil && !*f.Applied) ||
			f.Mode == "plan" || f.Mode == "dry_run")
	}
	return false
}

func actionPayloadStatus(payload any) string {
	switch p := payload.(type) {
	case moduleactions.Envelope:
		return p.Status
	case *moduleactions.Envelope:
		if p != nil {
			return p.Status
		}
	case map[string]any:
		status, _ := p["status"].(string)
		return status
	case json.RawMessage:
		var env struct{ Status string }
		if json.Unmarshal(p, &env) == nil {
			return env.Status
		}
	}
	return ""
}

func (r *executionOutcomeRecorder) beginWrite(id, op string) {
	r.mu.Lock()
	r.inFlight[id] = op
	r.mu.Unlock()
}

func (r *executionOutcomeRecorder) finishCall(id, op string, mode writeOutcomeMode, isWrite bool, completion *CallOutcome, callErr, ctxErr error) {
	if !isWrite {
		if completion == nil || completion.Diagnostic == nil {
			return
		}
		denial := extractRuntimeDenial(completion)
		mutEvent, hasMut := mutationEventFromDiagnostic(op, completion.Diagnostic)
		if denial != "" || hasMut {
			r.record(id, false, denial, mutEvent, hasMut)
		}
		return
	}

	var denial string
	var event outcomeEvidenceEvent
	var hasEvent bool
	if completion != nil && completion.Diagnostic != nil {
		denial = extractRuntimeDenial(completion)
		event, hasEvent = mutationEventFromDiagnostic(op, completion.Diagnostic)
	}
	if !hasEvent {
		switch {
		case completion != nil && completion.OK && mode == writeModeAction:
			switch status := actionPayloadStatus(completion.Payload); status {
			case "refused", "error":
				event, hasEvent = outcomeEvidenceEvent{Op: op, Kind: "action", Status: status}, true
			case "ok":
				if !isDryRunPayload(completion.Payload) {
					event, hasEvent = outcomeEvidenceEvent{Op: op, Kind: "mutation", Decision: "completed"}, true
				}
			default:
				event, hasEvent = outcomeEvidenceEvent{Op: op, Kind: "mutation", Decision: "uncertain", MayHaveExecuted: true}, true
			}
		case callErr != nil || ctxErr != nil:
			event, hasEvent = outcomeEvidenceEvent{Op: op, Kind: "mutation", Decision: "uncertain", MayHaveExecuted: true}, true
		case completion != nil && completion.OK:
			if !isDryRunPayload(completion.Payload) {
				if mode == writeModeCommit {
					event, hasEvent = outcomeEvidenceEvent{Op: op, Kind: "mutation", Decision: "committed"}, true
				} else {
					event, hasEvent = outcomeEvidenceEvent{Op: op, Kind: "mutation", Decision: "uncertain", MayHaveExecuted: true}, true
				}
			}
		case completion != nil && op == "validate" && mode == writeModeCommit && completion.Payload != nil:
			event, hasEvent = outcomeEvidenceEvent{Op: op, Kind: "mutation", Decision: "uncertain", MayHaveExecuted: true}, true
		}
	}
	r.record(id, true, denial, event, hasEvent)
}

func (r *executionOutcomeRecorder) record(id string, isWrite bool, denial string, event outcomeEvidenceEvent, hasEvent bool) {
	r.mu.Lock()
	if isWrite {
		delete(r.inFlight, id)
	}
	if denial != "" && r.denial == "" {
		r.denial = denial
	}
	if hasEvent {
		r.buf.add(event)
	}
	r.mu.Unlock()
}

func extractRuntimeDenial(completion *CallOutcome) string {
	if completion == nil || completion.OK {
		return ""
	}
	diagMap, ok := completion.Diagnostic.(map[string]any)
	if !ok || diagMap["code"] != "runtime_access_denied" {
		return ""
	}
	if msg, _ := diagMap["message"].(string); msg != "" {
		return utf8Prefix(runtimeAccessDeniedPrefix+msg, maxExecuteDiagnostics)
	}
	return ""
}

func mutationEventFromDiagnostic(op string, diagnostic any) (outcomeEvidenceEvent, bool) {
	fields, ok := diagnostic.(map[string]any)
	if !ok {
		return outcomeEvidenceEvent{}, false
	}
	status, ok := fields["mutation"].(map[string]any)
	if !ok {
		return outcomeEvidenceEvent{}, false
	}
	current, ok := status["current"].(map[string]any)
	if !ok {
		return outcomeEvidenceEvent{}, false
	}
	decision, _ := current["decision"].(string)
	switch decision {
	case "not_started", "restored", "committed", "unresolved":
	default:
		return outcomeEvidenceEvent{}, false
	}
	txID, _ := current["transactionId"].(string)
	receiptPath, _ := current["receiptPath"].(string)
	recoveryPending, _ := current["recoveryPending"].(bool)
	recoveredCount, _ := mutationRecoveredCount(status["recoveredCount"])
	recoveredTruncated, _ := status["recoveredTruncated"].(bool)
	return outcomeEvidenceEvent{
		Op: op, Kind: "mutation", Decision: decision, TransactionID: txID,
		RecoveryPending: recoveryPending, HasReceipt: receiptPath != "",
		RecoveredCount: recoveredCount, RecoveredTruncated: recoveredTruncated,
	}, true
}

func (r *executionOutcomeRecorder) snapshot(includeInFlightUncertain bool) (*outcomeEvidence, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !includeInFlightUncertain || len(r.inFlight) == 0 {
		return r.buf.snapshot(maxOutcomeEvidenceEvents), r.denial
	}
	buf := outcomeEvidenceBuffer{limit: maxBufferedOutcomeEvents, omitted: r.buf.omitted, truncated: r.buf.truncated}
	for _, ev := range r.buf.events {
		buf.add(ev)
	}
	for _, id := range slices.Sorted(maps.Keys(r.inFlight)) {
		buf.add(outcomeEvidenceEvent{Op: r.inFlight[id], Kind: "mutation", Decision: "uncertain", MayHaveExecuted: true})
	}
	return buf.snapshot(maxOutcomeEvidenceEvents), r.denial
}
