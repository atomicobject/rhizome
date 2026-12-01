package claude

import "github.com/atomicobject/rhizome/pkg/harness"

type nativeAgent struct {
	parentID     string
	turnID       string
	name         string
	terminal     bool
	streamedText bool
}

// The CLI can keep a background agent running after its initiating turn.
func (s *session) eventTurnID(parentID string) string {
	if task := s.agents[parentID]; task != nil {
		return task.turnID
	}
	return s.turnID
}

func (s *session) mapSessionMessage(msg message, turnID string) ([]harness.Event, bool) {
	if msg.SessionID == "" {
		msg.SessionID = s.sessionID
	}
	if msg.Type == "system" {
		switch msg.Subtype {
		case "task_started", "task_progress", "task_updated", "task_notification":
			return s.mapTaskFrame(msg, turnID), false
		}
	}
	task := s.agents[msg.ParentToolUseID]
	if task != nil {
		turnID = task.turnID
		if msg.Type == "stream_event" && msg.Event != nil && msg.Event.Type == "message_start" {
			task.streamedText = false
		}
	}
	events, complete := mapMessage(msg, turnID, s.items)
	kept := events[:0]
	for _, event := range events {
		if event.Kind == harness.EventSubagent {
			switch event.Phase {
			case harness.PhaseStarted:
				s.agents[event.ItemID] = &nativeAgent{parentID: event.ParentItemID, turnID: event.TurnID, name: event.Name}
			case harness.PhaseCompleted, harness.PhaseFailed:
				if agent := s.agents[event.ItemID]; agent != nil {
					if agent.terminal {
						continue
					}
					agent.terminal = true
					event.ParentItemID, event.TurnID, event.Name = agent.parentID, agent.turnID, agent.name
				}
			}
		}
		if event.Kind == harness.EventAssistantTextDelta && task != nil {
			if msg.Type == "assistant" && task.streamedText {
				continue
			}
			if msg.Type == "stream_event" {
				task.streamedText = true
			}
		}
		if event.ItemID != "" && event.ParentItemID != "" {
			switch event.Phase {
			case harness.PhaseStarted:
				s.itemParents[event.ItemID] = event.ParentItemID
			case harness.PhaseCompleted, harness.PhaseFailed:
				delete(s.itemParents, event.ItemID)
			}
		}
		kept = append(kept, event)
	}
	return kept, complete
}

func (s *session) mapTaskFrame(msg message, turnID string) []harness.Event {
	id := msg.ToolUseID
	if id == "" {
		id = s.taskItems[msg.TaskID]
	}
	if id == "" {
		return nil
	}
	if msg.TaskID != "" {
		s.taskItems[msg.TaskID] = id
	}
	task := s.agents[id]
	if task == nil {
		task = &nativeAgent{parentID: msg.ParentToolUseID, turnID: turnID, name: msg.SubagentType}
		s.agents[id] = task
		s.items[id] = harness.EventSubagent
	}
	if task.terminal {
		return nil
	}
	event := harness.Event{Kind: harness.EventSubagent, Phase: harness.PhaseUpdated, SessionID: msg.SessionID,
		TurnID: task.turnID, ParentItemID: task.parentID, ItemID: id, Name: task.name, Text: msg.Description, Status: msg.Status}
	if msg.TaskPatch != nil {
		event.Status = msg.TaskPatch.Status
	}
	if msg.Subtype == "task_notification" {
		event.Text = msg.Summary
		switch msg.Status {
		case "completed":
			event.Phase = harness.PhaseCompleted
		case "failed", "stopped", "cancelled", "canceled":
			event.Phase = harness.PhaseFailed
		}
		task.terminal = taskTerminal(event.Phase)
	}
	return []harness.Event{event}
}

func taskTerminal(phase string) bool {
	return phase == harness.PhaseCompleted || phase == harness.PhaseFailed
}
