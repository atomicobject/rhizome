package agentchat

import (
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"

	"github.com/atomicobject/rhizome/pkg/harness"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
)

func (s *Service) SendMessage(ctx context.Context, sessionID, content string, view ...*ViewContext) (SendMessageResponse, error) {
	request := SendMessageRequest{Content: content}
	if len(view) > 0 {
		request.Context = view[0]
	}
	return s.Submit(ctx, sessionID, request)
}

// Submit stores the person's message with its citations and starts its turn.
// A request repeating an earlier one's ClientSubmissionID returns the chat
// as it is without sending the message again.
func (s *Service) Submit(ctx context.Context, sessionID string, request SendMessageRequest) (SendMessageResponse, error) {
	if err := request.Validate(); err != nil {
		return SendMessageResponse{}, err
	}
	session, err := s.store.GetSession(ctx, sessionID)
	if err != nil {
		return SendMessageResponse{}, sessionError(err)
	}
	settings, err := LoadSettings(vaultconfig.FromContext(s.ctx))
	if err != nil {
		return SendMessageResponse{}, err
	}
	if settings.Harnesses[session.Harness].Disabled {
		return SendMessageResponse{}, turnedOff(session.Harness)
	}
	record := makeTurn(sessionID, humanTrigger, "user", request.Content, request.Context)
	record.message.TaskRunRef = request.TaskRunRef
	record.message.Citations, record.message.ClientSubmissionID = request.Citations, request.ClientSubmissionID
	record, err = s.queueTurn(ctx, record, nil)
	if err != nil {
		return SendMessageResponse{}, sessionError(err)
	}
	switch {
	case record.replayed:
	case record.status == statusWaiting:
		s.steerOrWait(sessionID, record)
	default:
		if err := s.startQueuedTurn(session, record, settings); err != nil {
			return SendMessageResponse{}, err
		}
	}
	return s.sendResponse(sessionID)
}

// Retry runs the message of the session's last turn again when that turn
// failed or was stopped, without storing the message a second time. turnID
// names the failed turn the person saw, so a window left behind cannot rerun
// a later one; empty means the last turn.
func (s *Service) Retry(ctx context.Context, sessionID, turnID string) (SendMessageResponse, error) {
	session, err := s.store.GetSession(ctx, sessionID)
	if err != nil {
		return SendMessageResponse{}, sessionError(err)
	}
	settings, err := LoadSettings(vaultconfig.FromContext(s.ctx))
	if err != nil {
		return SendMessageResponse{}, err
	}
	if settings.Harnesses[session.Harness].Disabled {
		return SendMessageResponse{}, turnedOff(session.Harness)
	}
	s.mu.Lock()
	if s.closing || s.stopping[sessionID] {
		s.mu.Unlock()
		return SendMessageResponse{}, ErrConflict
	}
	var record turnRecord
	err = s.writeEvents(func() ([]Event, error) {
		var events []Event
		var err error
		record, events, err = s.store.QueueRetry(ctx, sessionID, turnID)
		return events, err
	})
	s.mu.Unlock()
	if err != nil {
		return SendMessageResponse{}, sessionError(err)
	}
	if err := s.startQueuedTurn(session, record, settings); err != nil {
		return SendMessageResponse{}, err
	}
	return s.sendResponse(sessionID)
}

// steerOrWait sends a message that arrived behind a running turn into that
// turn when its harness can take it. Otherwise, or when the turn ends first,
// the message waits and runs as the next turn.
func (s *Service) steerOrWait(sessionID string, record turnRecord) {
	s.mu.Lock()
	// A person's send runs the branch again after a Stop all.
	delete(s.held, sessionID)
	live := s.live[sessionID]
	s.mu.Unlock()
	if live != nil && !isSlashCommand(record.message) && s.steer(sessionID, live, record) {
		return
	}
	// No turn may be running: the one ahead ended, or a restart left
	// messages waiting.
	s.wake(sessionID)
}

// steer sends a waiting message into live's running turn and reports whether
// the harness has it. The turn's end then settles whether it was read.
func (s *Service) steer(sessionID string, live *liveSession, record turnRecord) bool {
	live.steering.Lock()
	defer live.steering.Unlock()
	s.mu.Lock()
	var steerer harness.Steerer
	claimed := false
	if s.live[sessionID] == live && live.running && live.turn != nil && live.turn.started && !live.stopped && !s.closing && !s.stopping[sessionID] {
		steerer, _ = live.session.(harness.Steerer)
	}
	if steerer != nil {
		into := live.turn.record.id
		// Claimed under s.mu, so the turn cannot finish between the check
		// and the claim; finishing it later returns an unread steer.
		err := s.writeEvents(func() ([]Event, error) {
			var events []Event
			var err error
			claimed, events, err = s.store.ClaimSteer(s.ctx, record.id, into)
			return events, err
		})
		if err != nil {
			log.Printf("agent chat: claim steer: %v", err)
		}
	}
	s.mu.Unlock()
	if !claimed {
		return false
	}
	ctx, cancel := context.WithTimeout(s.ctx, s.steerTimeout)
	defer cancel()
	err := steerer.Steer(ctx, record.id, turnText(record.message, s.currentProblems()))
	if err == nil || errors.Is(err, harness.ErrTimeout) || errors.Is(err, harness.ErrTransportClosed) {
		// Without an answer the agent may still have it.
		return true
	}
	if err := s.writeEvents(func() ([]Event, error) { return s.store.UnclaimSteer(s.ctx, record.id) }); err != nil {
		log.Printf("agent chat: return steer to the queue: %v", err)
	}
	return false
}

// slashCommand matches a message that only invokes a command, such as
// "/compact", not a path like "/src/a.ts".
var slashCommand = regexp.MustCompile(`^/[\w:-]+(?:\s|$)`)

// isSlashCommand reports a message the CLI would run in place of the turn's
// task, so it waits for a turn of its own instead of steering.
func isSlashCommand(message Message) bool {
	return len(message.Citations) == 0 && slashCommand.MatchString(strings.TrimSpace(message.Content))
}

func (s *Service) sendResponse(sessionID string) (SendMessageResponse, error) {
	updated, err := s.store.GetSession(s.ctx, sessionID)
	if err != nil {
		return SendMessageResponse{}, err
	}
	updated.TurnRunning = s.turnRunning(sessionID)
	if updated.Role == rootRole {
		updated.Subagents, err = s.store.SubagentCounts(s.ctx, sessionID)
	}
	return SendMessageResponse{Session: updated}, err
}

func (s *Service) queueTurn(ctx context.Context, record turnRecord, caller *callerTurn) (turnRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing || s.stopping[record.sessionID] {
		return turnRecord{}, ErrConflict
	}
	err := s.writeEvents(func() ([]Event, error) {
		var events []Event
		var err error
		record, events, err = s.store.QueueTurn(ctx, record, caller)
		return events, err
	})
	return record, err
}

func (s *Service) startQueuedTurn(session Session, record turnRecord, settings Settings) error {
	// A turn started directly runs the branch again, so its wakes may follow.
	if !record.claimed {
		s.mu.Lock()
		delete(s.held, session.ID)
		s.mu.Unlock()
	}
	live, turn, err := s.beginTurn(session, record, settings)
	if err != nil {
		s.failQueuedTurn(session, record, err)
		return err
	}
	text := turnText(record.message, s.currentProblems())
	if record.retryOf != "" {
		// The failed turn reached the agent, so its resumed history may
		// already hold this request and part of the work.
		text = "[Rhizome retry] Your previous turn on the request below ended before it finished. Check what is already done, then continue.\n\n" + text
	}
	if !s.startWorker(func() {
		s.sendTurn(session, live, turn, text)
	}) {
		turn.cancel()
		close(turn.sendDone)
		return context.Canceled
	}
	return nil
}

func (s *Service) beginTurn(session Session, record turnRecord, settings Settings) (*liveSession, *turnState, error) {
	driver := s.harnesses[session.Harness]
	if driver == nil {
		return nil, nil, fmt.Errorf("harness %q is unavailable", session.Harness)
	}
	configured := settings.Harnesses[session.Harness]
	if configured.Disabled {
		return nil, nil, turnedOff(session.Harness)
	}
	if session.Role == subagentRole {
		configured.PermissionMode = lowerPermission(configured.PermissionMode, session.permissionCeiling)
		// An ancestor's mode lowered after delegation lowers the child too,
		// even on another agent; the ceiling only remembers delegation time.
		for parentID := session.ParentSessionID; parentID != ""; {
			parent, err := s.store.GetSession(s.ctx, parentID)
			if err != nil {
				return nil, nil, err
			}
			configured.PermissionMode = lowerPermission(configured.PermissionMode, settings.Harnesses[parent.Harness].PermissionMode)
			// A running ancestor keeps the mode it launched with until its turn ends.
			s.mu.Lock()
			if live := s.live[parentID]; live != nil && live.permissionMode != "" {
				configured.PermissionMode = lowerPermission(configured.PermissionMode, live.permissionMode)
			}
			s.mu.Unlock()
			parentID = parent.ParentSessionID
		}
		configured.Model, configured.Effort = session.Model, session.effort
	}
	s.mu.Lock()
	live := s.live[session.ID]
	// A permission mode is a launch option (Claude Code cannot switch to full
	// access mid-session), so a changed one resumes in a new process. Another
	// window may start its own replacement while this one stops, so the
	// process found afterwards is checked again before it is reused.
	for live != nil && !live.starting && !live.running && live.permissionMode != configured.PermissionMode {
		delete(s.live, session.ID)
		s.mu.Unlock()
		if err := stopLiveSession(live); err != nil {
			return nil, nil, err
		}
		s.mu.Lock()
		live = s.live[session.ID]
	}
	if s.closing || s.stopping[session.ID] {
		s.mu.Unlock()
		return nil, nil, context.Canceled
	}
	if err := s.store.TurnQueued(s.ctx, record.id); err != nil {
		s.mu.Unlock()
		return nil, nil, err
	}
	if live != nil && (live.starting || live.running) {
		s.mu.Unlock()
		return nil, nil, fmt.Errorf("%w: a turn is already running", ErrConflict)
	}
	// A running process reuses the cached probe, even an expired one, so a
	// turn never waits on a fresh one; starting a process probes as before.
	model, effort := configured.Model, configured.Effort
	if session.Role == rootRole {
		model, effort = turnModel(configured, s.status[session.Harness].status)
	}
	if live == nil {
		page, err := newPageRelay(s.ctx)
		if err != nil {
			s.mu.Unlock()
			return nil, nil, err
		}
		startupCtx, cancelStartup := context.WithTimeout(s.ctx, s.startupTimeout)
		live = &liveSession{
			page: page, ready: make(chan struct{}), drained: make(chan struct{}), starting: true,
			startupCancel: cancelStartup, questions: make(map[string]chan RespondRequest), child: session.Role == subagentRole,
			permissionMode: configured.PermissionMode, generation: newID(""),
		}
		s.live[session.ID] = live
		origin := s.pageRelayOrigin
		s.mu.Unlock()

		status := s.harnessStatus(s.ctx, session.Harness, driver)
		if session.Role == rootRole {
			model, effort = turnModel(configured, status)
		}
		live.supportsUserInput = status.Capabilities.SupportsUserInput
		options := harness.SessionOptions{
			Cwd: s.vaultPath, Model: model, Effort: effort,
			PermissionMode: configured.PermissionMode, Resume: session.HarnessSessionID,
			Instructions: chatInstructions,
		}
		if session.Task != "" {
			options.Instructions += "\nYou are a subagent. Your delegated brief is below. Your final reply is returned to the parent agent.\n\n" + session.Task
		}
		if origin != "" {
			server, pageErr := page.server(origin, session.ID, !live.supportsUserInput)
			if pageErr != nil {
				cancelStartup()
				s.failStartup(session.ID, live)
				return nil, nil, pageErr
			}
			options.MCPServers = []harness.MCPServer{server}
		}
		harnessSession, err := driver.StartSession(startupCtx, options)
		cancelStartup()
		if err != nil {
			s.failStartup(session.ID, live)
			return nil, nil, err
		}
		live.session = harnessSession
		if harnessSession.ID() != "" {
			if err := s.store.UpdateSessionHarness(s.ctx, session.ID, session.Harness, harnessSession.ID(), ""); err != nil {
				s.failStartedSession(session.ID, live)
				return nil, nil, err
			}
		}

		s.mu.Lock()
		if s.live[session.ID] != live || s.closing {
			s.mu.Unlock()
			s.failStartedSession(session.ID, live)
			return nil, nil, context.Canceled
		}
		live.starting = false
		close(live.ready)
		go s.drainEvents(session.ID, session.Harness, live)
	}
	turnCtx, cancelTurn := context.WithCancel(s.ctx)
	record.generation = live.generation
	session.PermissionMode, session.Model = live.permissionMode, model
	if err := s.writeEvents(func() ([]Event, error) {
		return s.store.ActivateTurn(s.ctx, record, session)
	}); err != nil {
		cancelTurn()
		s.mu.Unlock()
		return nil, nil, err
	}
	turn := &turnState{record: record, model: model, effort: effort, ctx: turnCtx, cancel: cancelTurn,
		done: make(chan struct{}), sendDone: make(chan struct{})}
	live.sendDone = turn.sendDone
	live.running = true
	live.turn = turn
	s.mu.Unlock()
	return live, turn, nil
}
