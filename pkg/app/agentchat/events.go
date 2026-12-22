package agentchat

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/mattn/go-sqlite3"
)

const eventPersistAttempts = 3

func (s *Service) drainEvents(sessionID string, kind harness.Kind, live *liveSession) {
	defer live.drainOnce.Do(func() { close(live.drained) })
	for incoming := range live.session.Events() {
		s.handleHarnessEvent(sessionID, kind, live, incoming)
	}
	// Everything this process reported is stored; a replacement's events come later.
	through, throughErr := s.store.LastEventID(s.ctx, sessionID)

	s.mu.Lock()
	live.page.close()
	remaining := live.turn
	var transportErr error
	var remainingID string
	if remaining != nil {
		transportErr, remainingID = remaining.transportErr, remaining.record.eventID()
	}
	if s.live[sessionID] == live {
		delete(s.live, sessionID)
	}
	s.mu.Unlock()
	if remaining != nil {
		if transportErr == nil {
			transportErr = harness.Phase(harness.ErrTransportClosed, errors.New("harness event stream closed during turn"))
		}
		if finished, woken := s.finishLiveTurn(live, remaining, turnOutcome{
			status: statusFailed, failure: transportErr.Error(), requestStatus: requestExpired,
		}, failedEnd(sessionID, remainingID)); finished {
			if !s.errorShown(remaining) {
				s.persistHarnessError(sessionID, remainingID, kind, transportErr)
			}
			// A follow-up queued behind this turn runs next; a delivery turn's
			// results wait for review rather than going again.
			s.wakeAfterFailure(remaining.record, woken)
			s.wakeParent(woken)
		}
	}
	err := s.writeEvents(func() ([]Event, error) {
		return s.store.CancelRequests(s.ctx, "r.session_id = ? AND r.process_generation = ? AND r.status IN ('pending', 'answering')",
			requestExpired, sessionID, live.generation)
	})
	if err != nil && s.ctx.Err() == nil {
		s.publishPersistenceError(Event{SessionID: sessionID, Type: "request expiry"}, err)
	}
	if throughErr != nil {
		err = throughErr
	} else {
		err = s.writeEvents(func() ([]Event, error) {
			return s.store.FinishNativeNodes(s.ctx, sessionID, "The agent's process ended", through)
		})
	}
	if err != nil && s.ctx.Err() == nil {
		s.publishPersistenceError(Event{SessionID: sessionID, Type: "subagent expiry"}, err)
	}
}

func (s *Service) handleHarnessEvent(sessionID string, kind harness.Kind, live *liveSession, incoming harness.Event) {
	rawTurnID := incoming.TurnID
	if rawTurnID != "" {
		incoming.TurnID = live.generation + ":" + rawTurnID
	}
	s.mu.Lock()
	if live.stopped {
		s.mu.Unlock()
		return
	}
	turn := live.turn
	if turn != nil && incoming.ParentItemID == "" && incoming.Kind != harness.EventSubagent && incoming.TurnID != "" {
		if turn.record.providerID == "" {
			turn.record.providerID = incoming.TurnID
			if err := s.writeEvents(func() ([]Event, error) {
				return s.store.BindProviderTurn(s.ctx, turn.record, incoming.TurnID)
			}); err != nil {
				s.publishPersistenceError(Event{SessionID: sessionID, Type: "turn binding"}, err)
			}
		} else if turn.record.providerID != incoming.TurnID {
			s.mu.Unlock()
			return
		}
	}
	var caller callerTurn
	if turn != nil {
		caller = callerTurn{sessionID: sessionID, turnID: turn.record.id, generation: live.generation}
		if incoming.TurnID == "" || incoming.ParentItemID != "" || incoming.Kind == harness.EventSubagent {
			incoming.TurnID = turn.record.providerID
		}
		// A turn that ends before the provider names it still says which one
		// it was, so Retry cannot run another.
		if incoming.TurnID == "" && incoming.ParentItemID == "" &&
			(incoming.Kind == harness.EventTurnCompleted || incoming.Kind == harness.EventError && incoming.Status != "retrying") {
			incoming.TurnID = turn.record.id
		}
	}
	if turn != nil && incoming.Kind == harness.EventAssistantTextDelta && incoming.ParentItemID == "" {
		if incoming.ItemID != turn.assistantItem && turn.assistant.Len() > 0 {
			turn.assistant.WriteString("\n\n")
			turn.finalOffset = turn.assistant.Len()
		}
		turn.assistantItem = incoming.ItemID
		turn.assistant.WriteString(incoming.Text)
	}
	s.mu.Unlock()

	if incoming.ParentItemID == "" && incoming.Kind != harness.EventSubagent && (incoming.SessionID != "" || rawTurnID != "") {
		_ = s.store.UpdateSessionHarness(s.ctx, sessionID, kind, incoming.SessionID, rawTurnID)
	}
	projected := EventFromHarness(sessionID, incoming)
	switch incoming.Kind {
	case harness.EventSteer:
		if turn != nil {
			if err := s.writeEvents(func() ([]Event, error) {
				return s.store.ReadSteer(s.ctx, incoming.ItemID, turn.record.id)
			}); err != nil {
				s.publishPersistenceError(Event{SessionID: sessionID, Type: "steer"}, err)
			}
		}
	case harness.EventDiagnostic:
		projected.ID = -s.transientEventID.Add(1)
		projected.CreatedAt = time.Now().UTC()
		s.broker.Publish(projected)
	case harness.EventApprovalRequested, harness.EventUserInputRequested:
		s.handleHarnessRequest(live, caller, projected)
	case harness.EventTurnCompleted:
		if incoming.ParentItemID != "" {
			s.persistHarnessEvent(projected)
			return
		}
		if turn == nil {
			return
		}
		outcome := completionOutcome(incoming)
		finished, woken := s.finishLiveTurn(live, turn, outcome, projected)
		if finished && outcome.status == statusFailed && !s.errorShown(turn) {
			s.persistHarnessEvent(Event{SessionID: sessionID, Type: string(harness.EventError),
				Content: providerErrorText(kind, outcome.failure, ""), Error: outcome.failure,
				Result: &EventResult{TurnID: projected.Result.TurnID, Status: "turn"}})
		}
		if finished {
			s.wakeSession(woken)
			s.wakeParent(woken)
		}
	case harness.EventError:
		// A person reads the sentence; the agent's own words stay in error.
		projected.Content, projected.Error = providerErrorText(kind, incoming.Text, incoming.Status), incoming.Text
		if turn != nil && incoming.ParentItemID == "" && incoming.Status != "retrying" {
			s.mu.Lock()
			turn.errorShown = true
			s.mu.Unlock()
		}
		s.persistHarnessEvent(projected)
	case harness.EventSubagent, harness.EventCommandExecution, harness.EventFileChange, harness.EventToolCall:
		isNative := incoming.ParentItemID != "" || incoming.Kind == harness.EventSubagent
		// A CLI's background agent can report after its owner's turn ends.
		if isNative || (turn != nil && live.child) {
			err := s.writeEvents(func() ([]Event, error) {
				return s.store.RecordActivity(s.ctx, projected, live.child, isNative)
			})
			if err != nil {
				s.publishPersistenceError(projected, err)
			}
		} else {
			s.persistHarnessEvent(projected)
		}
	default:
		s.persistHarnessEvent(projected)
	}
}

func completionOutcome(event harness.Event) turnOutcome {
	outcome := turnOutcome{status: statusCompleted, requestStatus: statusCancelled, summary: event.Text}
	switch {
	case event.Phase == harness.PhaseDeclined || event.Phase == harness.PhaseCancelled ||
		event.Status == "interrupted" || event.Status == "cancelled" || event.Status == "canceled":
		outcome.status = statusCancelled
	case event.Phase == harness.PhaseFailed || event.Status == "failed":
		outcome.status, outcome.failure = statusFailed, event.Reason
		if outcome.failure == "" {
			outcome.failure = event.Status
		}
	}
	return outcome
}

// failedEnd reports the end of a failed turn the harness did not complete. A
// window that read the turn's error while it still ran has no other sign of it.
func failedEnd(sessionID, turnID string) Event {
	return Event{SessionID: sessionID, Type: string(harness.EventTurnCompleted), Result: &EventResult{Status: statusFailed, TurnID: turnID}}
}

// turnWake is whom a finished turn wakes, with each one's stop generation
// read while the turn finished: a Stop all that lands after it must hold.
type turnWake struct {
	session, parent       string
	sessionGen, parentGen int
}

func (s *Service) errorShown(turn *turnState) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return turn.errorShown
}

func (s *Service) wakeSession(w turnWake) { s.wakeAt(w.session, w.sessionGen) }

// wakeAfterFailure runs what waits behind a failed turn. A failed delivery
// turn's results wait for review or a delayed retry, but messages a person
// queued behind it still run.
func (s *Service) wakeAfterFailure(record turnRecord, w turnWake) {
	if record.trigger != deliveryTrigger {
		s.wakeSession(w)
		return
	}
	if waiting, err := s.store.HasWaitingTurn(s.ctx, record.sessionID); err == nil && waiting {
		s.wakeSession(w)
	}
}

func (s *Service) wakeParent(w turnWake) {
	if w.parent != "" {
		s.wakeAt(w.parent, w.parentGen)
	}
}

func (s *Service) finishLiveTurn(live *liveSession, turn *turnState, outcome turnOutcome, terminal ...Event) (bool, turnWake) {
	// Declined after the lock is released (defers run in reverse).
	var unanswered []string
	defer func() {
		for _, id := range unanswered {
			_ = live.session.Respond(id, harness.DecisionDeny)
		}
	}()
	s.mu.Lock()
	defer s.mu.Unlock()
	if live.turn != turn {
		return false, turnWake{}
	}
	// The turn's end closes these; a CLI's background agent would otherwise
	// keep waiting on one. Declining one the CLI already withdrew is a no-op.
	pending, pendingErr := s.store.PendingHarnessRequests(s.ctx, turn.record.id)
	outcome.transcript = turn.assistant.String()
	// A harness's own final reply wins; Claude's deltas carry no item ids, so
	// the transcript's last segment can include its progress notes.
	if final := outcome.transcript[turn.finalOffset:]; strings.TrimSpace(outcome.summary) == "" && strings.TrimSpace(final) != "" {
		outcome.summary = final
	}
	var parent string
	err := s.writeEventsRetrying(func() ([]Event, error) {
		events, wake, err := s.store.FinishTurn(s.ctx, turn.record, outcome)
		parent = wake
		return events, err
	})
	if err != nil {
		// The harness has finished either way; holding the turn would leave the
		// chat busy and its waiters blocked. The stored turn fails at restart.
		s.publishPersistenceError(Event{SessionID: turn.record.sessionID, Type: "turn completion"}, err)
		close(turn.done)
		live.turn = nil
		live.running = false
		return false, turnWake{}
	}
	if pendingErr == nil && live.session != nil {
		unanswered = pending
	}
	for _, event := range terminal {
		s.persistHarnessEvent(event)
	}
	close(turn.done)
	live.turn = nil
	live.running = false
	sessionID := turn.record.sessionID
	return true, turnWake{session: sessionID, parent: parent,
		sessionGen: s.stopGeneration(sessionID), parentGen: s.stopGeneration(parent)}
}

func (s *Service) persistHarnessEvent(event Event) {
	if err := s.persistAndPublish(s.ctx, event); err != nil {
		s.publishPersistenceError(event, err)
	}
}

// EventFromHarness projects a harness event into the stored event shape,
// without an id or creation time.
func EventFromHarness(sessionID string, event harness.Event) Event {
	role := ""
	if event.Kind == harness.EventAssistantTextDelta {
		role = "assistant"
	}
	return Event{
		SessionID: sessionID,
		Type:      string(event.Kind),
		Role:      role,
		Content:   event.Text,
		ToolName:  event.Name,
		Result: &EventResult{
			TurnID: event.TurnID, ItemID: event.ItemID, RequestID: event.RequestID,
			ParentItemID: event.ParentItemID, Questions: event.Questions,
			Name: event.Name, Command: event.Command, Cwd: event.Cwd, Paths: event.Paths,
			Status: event.Status, Phase: event.Phase, Reason: event.Reason, AllowForSession: event.AllowForSession,
			Input: event.Input, Output: event.Output, Truncated: event.Truncated,
			ExitCode: event.ExitCode, Diff: event.Diff, Usage: EventUsage{
				InputTokens: event.Usage.InputTokens, CachedInputTokens: event.Usage.CachedInputTokens,
				OutputTokens: event.Usage.OutputTokens, ReasoningOutputTokens: event.Usage.ReasoningOutputTokens,
				TotalTokens: event.Usage.TotalTokens,
			},
		},
	}
}

func (s *Service) persistHarnessError(sessionID, turnID string, kind harness.Kind, err error) {
	phase, hint := harnessErrorDetails(err, kind, s.cachedHarnessStatus(kind))
	event := Event{
		SessionID: sessionID,
		Type:      string(harness.EventError),
		Content:   hint,
		Error:     err.Error(),
		Result:    &EventResult{TurnID: turnID, Status: phase, Reason: hint},
	}
	if err := s.persistAndPublish(s.ctx, event); err != nil {
		s.publishPersistenceError(event, err)
	}
}

// persistAndPublish stores event and publishes it inside the same critical
// section that assigns its id, so live subscribers see ids in ascending order;
// the SSE cursor skips any id at or below the last one it sent. Publish never
// blocks: a full subscriber is dropped and reconnects from its cursor.
func (s *Service) persistAndPublish(ctx context.Context, event Event) error {
	s.eventWriteMu.Lock()
	defer s.eventWriteMu.Unlock()
	var err error
	for attempt := 1; attempt <= eventPersistAttempts; attempt++ {
		var stored Event
		stored, err = s.store.AddEvent(ctx, event)
		if err == nil {
			if stored.Type == string(harness.EventAssistantTextDelta) {
				stored.Type = "message_delta"
			}
			s.broker.Publish(stored)
			return nil
		}
		log.Printf("agent chat: persist event session_id=%q type=%q attempt=%d/%d: %v", event.SessionID, event.Type, attempt, eventPersistAttempts, err)
		if attempt == eventPersistAttempts || !isTransientSQLiteError(err) {
			break
		}
		timer := time.NewTimer(time.Duration(attempt) * 25 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	return err
}

func isTransientSQLiteError(err error) bool {
	var sqliteErr sqlite3.Error
	return errors.As(err, &sqliteErr) && (sqliteErr.Code == sqlite3.ErrBusy || sqliteErr.Code == sqlite3.ErrLocked)
}

// Hold the same publication lock for all transactions that append events.
func (s *Service) writeEvents(write func() ([]Event, error)) error {
	s.eventWriteMu.Lock()
	defer s.eventWriteMu.Unlock()
	events, err := write()
	if err != nil {
		return err
	}
	for _, event := range events {
		s.broker.Publish(event)
	}
	return nil
}

func (s *Service) publishPersistenceError(failed Event, err error) {
	reason := fmt.Sprintf("Could not save %s event: %v", failed.Type, err)
	s.broker.Publish(Event{
		ID: -s.transientEventID.Add(1), SessionID: failed.SessionID,
		Type: string(harness.EventError), Content: reason, Error: err.Error(), CreatedAt: time.Now().UTC(),
		Result: &EventResult{Status: "persistence", Reason: reason},
	})
}

func harnessErrorDetails(err error, kind harness.Kind, status harness.Status) (string, string) {
	phase := "unknown"
	var phaseErr *harness.PhaseError
	if errors.As(err, &phaseErr) && phaseErr.Phase != nil {
		phase = strings.TrimPrefix(phaseErr.Phase.Error(), "harness ")
	}
	agent := harnessName(kind)
	switch {
	case errors.Is(err, harness.ErrNotInstalled):
		return phase, "Install the " + string(kind) + " CLI and try again."
	case errors.Is(err, harness.ErrNotLoggedIn):
		if strings.TrimSpace(status.LoginHint) != "" {
			return phase, status.LoginHint
		}
		return phase, "Log in to the " + string(kind) + " CLI and try again."
	case usageLimited(err.Error()):
		return phase, agent + " hit a usage limit. Retry once it resets."
	case errors.Is(err, harness.ErrTimeout):
		return phase, agent + " didn't respond in time. Retry to send the message again."
	case errors.Is(err, harness.ErrTransportClosed):
		return phase, agent + " stopped unexpectedly. Retry to send the message again."
	case errors.Is(err, harness.ErrSpawn):
		return phase, "Rhizome couldn't start " + agent + ". Check that it runs from a terminal, then retry."
	case errors.Is(err, harness.ErrInitialize), errors.Is(err, harness.ErrThreadStart):
		return phase, agent + " started but couldn't open this chat. Retry; if it keeps failing, check " + agent + " on its own."
	case errors.Is(err, harness.ErrTurnStart):
		return phase, agent + " didn't accept the message. Retry to send it again."
	case errors.Is(err, harness.ErrDecode), errors.Is(err, harness.ErrSchemaMismatch):
		return phase, "Rhizome couldn't read " + agent + "'s reply. Updating " + agent + " or Rhizome may fix this."
	default:
		return phase, agent + " stopped this turn with an error. Retry to send the message again."
	}
}

// providerErrorText is the sentence for an error the agent itself reported,
// whose raw text stays in the event's error.
func providerErrorText(kind harness.Kind, text, status string) string {
	agent := harnessName(kind)
	switch {
	case usageLimited(text):
		return agent + " hit a usage limit. Retry once it resets."
	case status == "retrying":
		return agent + " hit an error and is trying again."
	case text == runtimeRestarted:
		return "Rhizome restarted during this turn. Retry to run it again."
	default:
		return agent + " stopped this turn with an error. Retry to send the message again."
	}
}

// usageLimited matches the usage and rate limit wording Claude Code, Codex
// and Antigravity report.
func usageLimited(text string) bool {
	text = strings.ToLower(text)
	for _, marker := range []string{"usage limit", "rate limit", "rate_limit", "ratelimit", "hit your limit", "quota", "too many requests"} {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

func harnessName(kind harness.Kind) string {
	if label := harnessLabels[kind]; label != "" {
		return label
	}
	return "The agent"
}

// writeEventsRetrying retries a transient SQLite failure, so a busy database
// cannot strand a turn or a request between states. What still fails is
// settled by startup reconciliation.
func (s *Service) writeEventsRetrying(write func() ([]Event, error)) error {
	var err error
	for attempt := 1; attempt <= eventPersistAttempts; attempt++ {
		if err = s.writeEvents(write); err == nil || attempt == eventPersistAttempts || !isTransientSQLiteError(err) {
			return err
		}
		time.Sleep(time.Duration(attempt) * 25 * time.Millisecond)
	}
	return err
}
