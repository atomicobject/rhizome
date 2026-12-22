package codex

import (
	"encoding/json"

	"github.com/atomicobject/rhizome/pkg/harness"
)

type threadItemID struct {
	thread string
	item   string
}

type childThread struct {
	parentThreadID string
	parentTurnID   string
	name           string
	summary        string
	phase          string
	turnID         string
	lastTurnID     string
}

func (s *session) handleNotification(message rpcMessage) {
	if message.Method == "serverRequest/resolved" {
		s.resolveRequest(message)
		return
	}
	var event harness.Event
	var completed bool
	var itemMessagePhase string
	var params notificationEnvelope
	if (message.Method == "item/started" || message.Method == "item/completed") && json.Unmarshal(message.Params, &params) == nil {
		if s.handleCollabItem(params) {
			return
		}
		if params.Item.Type == "userMessage" && params.Item.ClientID != "" {
			s.readSteer(params.ThreadID, params.Item.ClientID)
			return
		}
		itemMessagePhase = params.Item.MessagePhase
		event, completed = mapDecodedNotification(message.Method, params)
	} else {
		event, completed = mapNotification(message)
	}
	if event.Kind == "" {
		return
	}
	s.stateMu.Lock()
	threadID := event.SessionID
	if threadID == "" {
		threadID = s.threadID
	}
	event.SessionID = s.threadID
	event.ParentItemID = s.parentItemID(threadID)
	child := s.children[threadID]
	item := threadItemID{thread: threadID, item: event.ItemID}
	switch event.Kind {
	case harness.EventAssistantTextDelta:
		if message.Method == "item/agentMessage/delta" {
			s.deltas[item] = true
		} else if message.Method == "item/completed" {
			if child != nil && event.Text != "" && itemMessagePhase != "commentary" {
				child.summary = event.Text
			}
			streamed := s.deltas[item]
			delete(s.deltas, item)
			if streamed {
				event.Kind = ""
			}
		}
	case harness.EventTurnStarted:
		if event.ParentItemID == "" {
			s.turnID = event.TurnID
		} else {
			s.startChildTurn(threadID, event.TurnID)
		}
	case harness.EventTurnCompleted:
		for id := range s.deltas {
			if id.thread == threadID {
				delete(s.deltas, id)
			}
		}
		s.cancelTurnRequests(threadID, event.TurnID)
		if child != nil {
			s.finishChildTurn(threadID, event.TurnID, event.Phase, event.Status)
		}
	}
	if event.Kind != "" {
		s.emit(event)
	}
	done := s.turnDone
	s.stateMu.Unlock()
	if completed && event.ParentItemID == "" && done != nil {
		// Complete the root turn before reading another frame or EOF.
		s.clearTurn(done)
		select {
		case done <- nil:
		default:
		}
	}
}

// parentItemID is called with stateMu held. Child thread IDs are stable across
// spawn, activity and wait items, whose own IDs name single tool invocations.
func (s *session) parentItemID(threadID string) string {
	if threadID == s.threadID {
		return ""
	}
	return threadID
}

func (s *session) childThread(threadID, parentThreadID, parentTurnID string) *childThread {
	child := s.children[threadID]
	if child == nil {
		child = &childThread{parentThreadID: parentThreadID, parentTurnID: parentTurnID}
		s.children[threadID] = child
	}
	return child
}

func (s *session) startChildTurn(threadID, turnID string) {
	child := s.childThread(threadID, s.threadID, s.turnID)
	if child.turnID == turnID {
		return
	}
	child.turnID, child.summary = turnID, ""
	if child.phase == "" {
		s.emitChild(threadID, child, harness.PhaseStarted, "running", "")
	} else if child.phase != harness.PhaseStarted {
		s.emitChild(threadID, child, harness.PhaseUpdated, "running", "")
	}
}

func (s *session) finishChildTurn(threadID, turnID, phase, status string) {
	child := s.children[threadID]
	child.turnID, child.lastTurnID = "", turnID
	if phase != harness.PhaseCompleted {
		phase = harness.PhaseFailed
	}
	s.emitChild(threadID, child, phase, status, child.summary)
}

func (s *session) emitChild(threadID string, child *childThread, phase, status, text string) {
	child.phase = phase
	s.emit(harness.Event{Kind: harness.EventSubagent, Phase: phase, SessionID: s.threadID,
		TurnID: child.parentTurnID, ParentItemID: s.parentItemID(child.parentThreadID),
		ItemID: threadID, Name: child.name, Status: status, Text: text})
}

// handleCollabItem recognizes both the older call records and the activity
// items emitted by newer app servers. A successful spawn call is not a
// successful child turn.
func (s *session) handleCollabItem(params notificationEnvelope) bool {
	item := params.Item
	if item.Type != "collabAgentToolCall" && item.Type != "subAgentActivity" {
		return false
	}
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	if item.Type == "subAgentActivity" {
		if item.AgentThreadID == "" || item.AgentThreadID == s.threadID {
			return true
		}
		child := s.childThread(item.AgentThreadID, params.ThreadID, params.TurnID)
		child.name = item.AgentPath
		switch item.ToolKind {
		case "started":
			if child.phase == "" {
				s.emitChild(item.AgentThreadID, child, harness.PhaseStarted, "running", item.AgentPath)
			}
		case "interacted":
			if child.turnID != "" {
				s.emitChild(item.AgentThreadID, child, harness.PhaseUpdated, "running", "")
			}
		case "completed", "interrupted":
			s.finishChildFromActivity(item.AgentThreadID, child, item.ToolKind, child.summary)
		}
		return true
	}
	parent := item.SenderThreadID
	if parent == "" {
		parent = params.ThreadID
	}
	for _, id := range item.ReceiverThreadIDs {
		if id == "" || id == s.threadID {
			continue
		}
		child := s.childThread(id, parent, params.TurnID)
		if child.phase == "" {
			child.name = "Codex agent"
			s.emitChild(id, child, harness.PhaseStarted, "running", item.Prompt)
		}
	}
	for id, state := range item.AgentsStates {
		if child := s.children[id]; child != nil {
			s.finishChildFromActivity(id, child, state.Status, state.Message)
		}
	}
	return true
}

func (s *session) finishChildFromActivity(id string, child *childThread, status, text string) {
	if child.turnID != "" || child.phase == harness.PhaseCompleted || child.phase == harness.PhaseFailed {
		return
	}
	switch status {
	case "completed":
		s.emitChild(id, child, harness.PhaseCompleted, status, text)
	case "errored", "interrupted", "shutdown", "notFound":
		s.emitChild(id, child, harness.PhaseFailed, status, text)
	}
}
