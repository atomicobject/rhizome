package agentcode

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	moduleactions "github.com/atomicobject/rhizome/pkg/app/actions"
	"github.com/atomicobject/rhizome/pkg/app/validationrun"
)

type writeOutcomeMode string

const (
	writeModeRepair  writeOutcomeMode = "repair"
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
	{Operation: "validate", Action: "fix", Apply: true, Mode: writeModeRepair},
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
	// started, running and finished tell a deadline error where the time went.
	started  int
	running  map[string]runningCall
	finished map[string]int
}

type runningCall struct {
	op    string
	order int
	since time.Time
}

func newExecutionOutcomeRecorder() *executionOutcomeRecorder {
	return &executionOutcomeRecorder{
		inFlight: map[string]string{},
		running:  map[string]runningCall{},
		finished: map[string]int{},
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

func (r *executionOutcomeRecorder) beginCall(id, op string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.started++
	r.running[id] = runningCall{op: camelCase(op), order: r.started, since: time.Now()}
}

func (r *executionOutcomeRecorder) endCall(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.finished[r.running[id].op]++
	delete(r.running, id)
}

// deadlineMessage names what finished and what was still waiting, so the
// caller can tell a slow operation from a slow script or too much work.
func (r *executionOutcomeRecorder) deadlineMessage(timeout time.Duration) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	message := fmt.Sprintf("execution exceeded its %s deadline; --timeout sets a longer one.", timeout)
	var parts []string
	for _, op := range slices.Sorted(maps.Keys(r.finished)) {
		parts = append(parts, fmt.Sprintf("%s ×%d", op, r.finished[op]))
	}
	if len(parts) > 0 {
		message += " Finished: " + strings.Join(parts, ", ") + "."
	}
	waiting := slices.SortedFunc(maps.Values(r.running), func(a, b runningCall) int { return a.order - b.order })
	if len(waiting) == 0 {
		return message + " No Rhizome operation was waiting; the script itself was still running."
	}
	parts = nil
	for _, call := range waiting {
		parts = append(parts, fmt.Sprintf("%s (call %d, %s)", call.op, call.order, time.Since(call.since).Round(100*time.Millisecond)))
	}
	return message + " Still waiting: " + strings.Join(parts, ", ") + "."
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
		case completion != nil && mode == writeModeRepair && completion.Payload != nil:
			// The validation exit code includes remaining findings and cannot tell
			// us whether this invocation applied changes.
			if result, ok := completion.Payload.(validationrun.ValidationResult); ok {
				fix := result.FixExecution
				if fix != nil && (fix.AppliedTransactions > 0 || fix.AppliedWrites > 0) {
					event, hasEvent = outcomeEvidenceEvent{Op: op, Kind: "mutation", Decision: "committed"}, true
				} else if fix != nil && len(fix.Failed) > 0 {
					event, hasEvent = outcomeEvidenceEvent{Op: op, Kind: "mutation", Decision: "uncertain", MayHaveExecuted: true}, true
				}
			} else {
				event, hasEvent = outcomeEvidenceEvent{Op: op, Kind: "mutation", Decision: "uncertain", MayHaveExecuted: true}, true
			}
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
		case completion != nil && completion.OK:
			if !isDryRunPayload(completion.Payload) {
				if mode == writeModeCommit {
					event, hasEvent = outcomeEvidenceEvent{Op: op, Kind: "mutation", Decision: "committed"}, true
				} else {
					event, hasEvent = outcomeEvidenceEvent{Op: op, Kind: "mutation", Decision: "uncertain", MayHaveExecuted: true}, true
				}
			}
		case callErr != nil || ctxErr != nil:
			event, hasEvent = outcomeEvidenceEvent{Op: op, Kind: "mutation", Decision: "uncertain", MayHaveExecuted: true}, true
		}
	}
	r.record(id, true, denial, event, hasEvent)
}

func isHostOwnedOutcomeKind(kind string) bool {
	return kind == "mutation" || kind == "action"
}

func (r *executionOutcomeRecorder) recordCheckpoint(checkpoint outcomeEvidence) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if checkpoint.Omitted > 0 {
		r.buf.omitted += checkpoint.Omitted
		r.buf.truncated = true
	}
	if checkpoint.Truncated {
		r.buf.truncated = true
	}
	for _, candidate := range checkpoint.Events {
		if isHostOwnedOutcomeKind(candidate.Kind) {
			continue
		}
		r.buf.add(candidate)
	}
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
