package agentcode

import (
	"bytes"
	"encoding/json"
	"io"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"
)

const (
	// OutcomeEvidencePrefix identifies the runtime-owned outcome evidence
	// diagnostic emitted when managed code execution observes failures,
	// incomplete reads, warnings, or writes.
	OutcomeEvidencePrefix     = "outcome_evidence: "
	runtimeAccessDeniedPrefix = "runtime_access_denied: "

	maxOutcomeEvidenceEvents  = 16
	maxOutcomeEvidenceBytes   = 4096
	maxOutcomeEvidenceCodes   = 8
	maxOutcomeEvidenceReasons = 6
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
	raw := strings.TrimPrefix(line, OutcomeEvidencePrefix)
	var parsed outcomeEvidence
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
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
	omitted := max(0, raw.Omitted)
	events := make([]outcomeEvidenceEvent, 0, len(raw.Events))
	byKey := make(map[string]int, len(raw.Events))
	for _, candidate := range raw.Events {
		clean, ok := sanitizeOutcomeEvidenceEvent(candidate)
		if !ok {
			omitted++
			continue
		}
		key := outcomeEventCoalesceKey(clean)
		if idx, exists := byKey[key]; exists {
			mergeOutcomeEvidenceEvent(&events[idx], clean)
			continue
		}
		byKey[key] = len(events)
		events = append(events, clean)
	}
	if len(events) == 0 && omitted == 0 {
		return nil
	}
	sort.SliceStable(events, func(i, j int) bool {
		return outcomeKindPriority(events[i].Kind) < outcomeKindPriority(events[j].Kind)
	})
	if len(events) > maxOutcomeEvidenceEvents {
		omitted += len(events) - maxOutcomeEvidenceEvents
		events = events[:maxOutcomeEvidenceEvents]
	}
	return &outcomeEvidence{Events: events, Omitted: omitted, Truncated: raw.Truncated || omitted > 0}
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
		decision := sanitizeDecision(in.Decision)
		if decision == "" {
			return outcomeEvidenceEvent{}, false
		}
		out.Decision = decision
		out.TransactionID = sanitizeTransactionID(in.TransactionID)
		out.RecoveryPending = in.RecoveryPending
		out.HasReceipt = in.HasReceipt
		if in.RecoveredCount > 0 {
			out.RecoveredCount = in.RecoveredCount
		}
		out.RecoveredTruncated = in.RecoveredTruncated
		out.MayHaveExecuted = in.MayHaveExecuted
	case "failure":
		out.Code = sanitizeCode(in.Code)
		if out.Code == "" {
			out.Code = "operation_failed"
		}
		if in.ExitCode > 0 {
			out.ExitCode = in.ExitCode
		}
		if in.ErrorCount > 0 {
			out.ErrorCount = in.ErrorCount
		}
		out.MayHaveExecuted = in.MayHaveExecuted
	case "action":
		if in.Status != "refused" && in.Status != "error" {
			return outcomeEvidenceEvent{}, false
		}
		out.Status = in.Status
	case "recipe_partial":
		if in.ExitCode > 0 {
			out.ExitCode = in.ExitCode
		}
		if in.ErrorCount > 0 {
			out.ErrorCount = in.ErrorCount
		}
	case "coverage":
		out.Status = sanitizeStatus(in.Status)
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
		if in.Count > 0 {
			out.Count = in.Count
		}
	case "files":
		out.Omitted = max(0, in.Omitted)
		out.Deduped = max(0, in.Deduped)
		out.Truncated = max(0, in.Truncated)
		out.Remaining = max(0, in.Remaining)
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
	case "files":
		return e.Kind + ":" + e.Op
	case "warning":
		return e.Kind + ":" + e.Op
	case "mutation":
		return e.Kind + ":" + e.Op + ":" + e.Decision + ":" + e.TransactionID
	case "coverage":
		next := "-"
		if e.NextOffset != nil {
			next = intKey(*e.NextOffset)
		}
		return e.Kind + ":" + e.Op + ":" + e.Alias + ":" + e.Status + ":" + next
	case "action":
		return e.Kind + ":" + e.Op + ":" + e.Status
	case "recipe_partial":
		return e.Kind + ":" + e.Op + ":" + intKey(e.ExitCode) + ":" + intKey(e.ErrorCount)
	default:
		return e.Kind + ":" + e.Op + ":" + e.Code + ":" + intKey(e.ExitCode) + ":" + boolKey(e.MayHaveExecuted)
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
					dst.Reasons["other"] += n
					continue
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
	current := outcomeEvidence{
		Events:    append([]outcomeEvidenceEvent(nil), ev.Events...),
		Omitted:   ev.Omitted,
		Truncated: ev.Truncated,
	}
	for {
		encoded, err := encodeCompactJSON(current)
		if err == nil && len(OutcomeEvidencePrefix)+len(encoded) <= maxBytes {
			return OutcomeEvidencePrefix + string(encoded)
		}
		if len(current.Events) == 0 {
			summary := outcomeEvidence{Omitted: max(1, current.Omitted), Truncated: true}
			encoded, _ := encodeCompactJSON(summary)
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
	if len(raw) == 0 || len(raw) > 64 {
		return "", false
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		isLower := c >= 'a' && c <= 'z'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isLower {
			return "", false
		}
		if !isLower && !isDigit && c != '_' {
			return "", false
		}
	}
	return raw, true
}

func sanitizeCode(raw string) string {
	return sanitizeToken(raw, 64, func(c byte) bool {
		return isAlphaNum(c) || c == '_' || c == '.' || c == '-'
	})
}

func sanitizeStatus(raw string) string {
	return sanitizeToken(raw, 40, func(c byte) bool {
		return (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_'
	})
}

func sanitizeAlias(raw string) string {
	if len(raw) == 0 || len(raw) > 64 {
		return "invalid_alias"
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		isLetter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
		isDigit := c >= '0' && c <= '9'
		if i == 0 && !isLetter {
			return "invalid_alias"
		}
		if !isLetter && !isDigit {
			return "invalid_alias"
		}
	}
	return raw
}

func sanitizeDecision(raw string) string {
	switch raw {
	case "committed", "unresolved", "restored", "not_started", "uncertain", "completed":
		return raw
	default:
		return ""
	}
}

func sanitizeTransactionID(raw string) string {
	return sanitizeToken(raw, 64, func(c byte) bool {
		return isAlphaNum(c) || c == '_' || c == '.' || c == ':' || c == '-'
	})
}

func sanitizeReasons(in map[string]int) map[string]int {
	if len(in) == 0 {
		return nil
	}
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make(map[string]int, min(len(keys), maxOutcomeEvidenceReasons))
	for _, key := range keys {
		count := in[key]
		if count <= 0 {
			continue
		}
		clean := sanitizeToken(key, 32, func(c byte) bool {
			return isAlphaNum(c) || c == '_' || c == '-'
		})
		if clean == "" {
			clean = "other"
		}
		if _, exists := out[clean]; !exists && len(out) >= maxOutcomeEvidenceReasons {
			out["other"] += count
			continue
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
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, min(len(in), maxOutcomeEvidenceCodes))
	for _, raw := range in {
		clean := sanitizeToken(raw, 48, func(c byte) bool {
			return isAlphaNum(c) || c == '_' || c == '.' || c == ':' || c == '-'
		})
		if clean == "" {
			continue
		}
		if _, exists := seen[clean]; exists {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	sort.Strings(out)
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

func intKey(v int) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	neg := v < 0
	if neg {
		v = -v
	}
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func boolKey(v bool) string {
	if v {
		return "1"
	}
	return "0"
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
			// Runtime evidence enters only via structured ev, never raw logs.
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
	if evLine := formatOutcomeEvidenceDiagnostic(sanitizeOutcomeEvidence(ev), maxOutcomeEvidenceBytes); evLine != "" {
		protected = append(protected, evLine)
	}
	if denial != "" {
		protected = append(protected, utf8Prefix(denial, maxExecuteDiagnostics))
	}

	protectedBytes := 0
	for _, p := range protected {
		protectedBytes += len(p)
	}
	remaining := max(0, maxExecuteDiagnostics-protectedBytes)
	out := make([]string, 0, len(logs)+len(protected))
	for _, line := range logs {
		if remaining <= 0 {
			break
		}
		if len(line) > remaining {
			line = utf8Prefix(line, remaining)
			if line == "" {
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

// wireEvidenceTracker observes JSON-RPC frames crossing executeTransport so
// committed or in-flight write decisions survive hard kills (timeout, cancel,
// process exit) without retaining payloads or parsing clean reads.
type wireEvidenceTracker struct {
	mu       sync.Mutex
	inFlight map[string]string
	events   []outcomeEvidenceEvent
	denial   string
}

func newWireEvidenceTracker() *wireEvidenceTracker {
	return &wireEvidenceTracker{inFlight: map[string]string{}}
}

func (t *wireEvidenceTracker) observeRequest(line []byte) {
	if !bytes.Contains(line, []byte(`"method":"call"`)) {
		return
	}
	if !bytes.Contains(line, []byte(`"note_move"`)) &&
		!bytes.Contains(line, []byte(`"action_run"`)) &&
		!bytes.Contains(line, []byte(`"current_user"`)) &&
		!bytes.Contains(line, []byte(`"view"`)) &&
		!bytes.Contains(line, []byte(`"validate"`)) {
		return
	}
	var frame struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			Operation string         `json:"operation"`
			Input     map[string]any `json:"input"`
		} `json:"params"`
	}
	if json.Unmarshal(line, &frame) != nil || frame.Method != "call" {
		return
	}
	id, ok := requestID(frame.ID)
	if !ok {
		return
	}
	if !isTrackedWireWrite(frame.Params.Operation, frame.Params.Input) {
		return
	}
	t.mu.Lock()
	t.inFlight[id] = frame.Params.Operation
	t.mu.Unlock()
}

func isTrackedWireWrite(op string, input map[string]any) bool {
	switch op {
	case "note_move", "action_run":
		return true
	case "current_user":
		action, _ := input["action"].(string)
		return action == "set"
	case "view":
		action, _ := input["action"].(string)
		return action == "eject"
	case "validate":
		action, _ := input["action"].(string)
		apply, _ := input["apply"].(bool)
		return action == "fix" && apply
	default:
		return false
	}
}

func (t *wireEvidenceTracker) observeResponseLine(line []byte) {
	t.mu.Lock()
	hasInFlight := len(t.inFlight) > 0
	t.mu.Unlock()
	if !hasInFlight && !bytes.Contains(line, []byte(`"mutation"`)) && !bytes.Contains(line, []byte(`"runtime_access_denied"`)) {
		return
	}
	var reply struct {
		ID     json.RawMessage `json:"id"`
		Result *struct {
			OK         bool `json:"ok"`
			ExitCode   int  `json:"exitCode"`
			Diagnostic any  `json:"diagnostic"`
		} `json:"result"`
		Error *struct {
			Data map[string]any `json:"data"`
		} `json:"error"`
	}
	if json.Unmarshal(line, &reply) != nil {
		return
	}
	id, hasID := requestID(reply.ID)
	t.mu.Lock()
	defer t.mu.Unlock()
	op := ""
	if hasID {
		op = t.inFlight[id]
		delete(t.inFlight, id)
	}
	if reply.Result != nil {
		if diagMap, ok := reply.Result.Diagnostic.(map[string]any); ok {
			if diagMap["code"] == "runtime_access_denied" && t.denial == "" {
				if msg, ok := diagMap["message"].(string); ok {
					t.denial = runtimeAccessDeniedPrefix + msg
				}
			}
		}
		if event, ok := mutationEventFromDiagnostic(opOrDefault(op, "note_move"), reply.Result.Diagnostic); ok {
			t.events = append(t.events, event)
			return
		}
		if op != "" && reply.Result.OK {
			decision := "committed"
			if op == "action_run" {
				decision = "completed"
			}
			t.events = append(t.events, outcomeEvidenceEvent{Op: op, Kind: "mutation", Decision: decision})
		}
		return
	}
	if reply.Error != nil && reply.Error.Data != nil {
		if outcome, ok := reply.Error.Data["outcome"].(map[string]any); ok {
			if event, ok := mutationEventFromDiagnostic(opOrDefault(op, "note_move"), outcome["diagnostic"]); ok {
				t.events = append(t.events, event)
				return
			}
		}
		if op != "" {
			if mayHave, ok := reply.Error.Data["mayHaveExecuted"].(bool); ok && mayHave {
				t.events = append(t.events, outcomeEvidenceEvent{
					Op: op, Kind: "mutation", Decision: "uncertain", MayHaveExecuted: true,
				})
			}
		}
	}
}

func opOrDefault(op, fallback string) string {
	if op != "" {
		return op
	}
	return fallback
}

func mutationEventFromDiagnostic(op string, diagnostic any) (outcomeEvidenceEvent, bool) {
	raw := boundedMutationStatus(diagnostic)
	if len(raw) == 0 {
		return outcomeEvidenceEvent{}, false
	}
	var status struct {
		Current struct {
			Decision        string `json:"decision"`
			TransactionID   string `json:"transactionId"`
			ReceiptPath     string `json:"receiptPath"`
			RecoveryPending bool   `json:"recoveryPending"`
		} `json:"current"`
		RecoveredCount     int  `json:"recoveredCount"`
		RecoveredTruncated bool `json:"recoveredTruncated"`
	}
	if json.Unmarshal(raw, &status) != nil || status.Current.Decision == "" {
		return outcomeEvidenceEvent{}, false
	}
	return outcomeEvidenceEvent{
		Op:                 op,
		Kind:               "mutation",
		Decision:           status.Current.Decision,
		TransactionID:      status.Current.TransactionID,
		RecoveryPending:    status.Current.RecoveryPending,
		HasReceipt:         status.Current.ReceiptPath != "",
		RecoveredCount:     status.RecoveredCount,
		RecoveredTruncated: status.RecoveredTruncated,
	}, true
}

func (t *wireEvidenceTracker) snapshot(includeInFlightUncertain bool) (*outcomeEvidence, string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	events := append([]outcomeEvidenceEvent(nil), t.events...)
	if includeInFlightUncertain && len(t.inFlight) > 0 {
		ids := make([]string, 0, len(t.inFlight))
		for id := range t.inFlight {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			events = append(events, outcomeEvidenceEvent{
				Op: t.inFlight[id], Kind: "mutation", Decision: "uncertain", MayHaveExecuted: true,
			})
		}
	}
	if len(events) == 0 {
		return nil, t.denial
	}
	return sanitizeOutcomeEvidence(&outcomeEvidence{Events: events}), t.denial
}

// wireResponseObserver tees OperationHost response lines to wireEvidenceTracker
// without exposing Fd() or io.Closer to the host callback.
type wireResponseObserver struct {
	mu      sync.Mutex
	writer  io.Writer
	tracker *wireEvidenceTracker
	line    []byte
	skip    bool
}

func (o *wireResponseObserver) Write(data []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	n, err := o.writer.Write(data)
	chunk := data[:n]
	for len(chunk) > 0 {
		nl := bytes.IndexByte(chunk, '\n')
		part := chunk
		if nl >= 0 {
			part = chunk[:nl]
		}
		if !o.skip {
			if len(o.line)+len(part) > maxFrameBytes {
				o.skip = true
				o.line = o.line[:0]
			} else {
				o.line = append(o.line, part...)
			}
		}
		if nl < 0 {
			break
		}
		if !o.skip && len(o.line) > 0 {
			o.tracker.observeResponseLine(o.line)
		}
		o.line = o.line[:0]
		o.skip = false
		chunk = chunk[nl+1:]
	}
	return n, err
}
