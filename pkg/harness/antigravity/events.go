package antigravity

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/atomicobject/rhizome/pkg/harness"
)

// ignoredUpdates carry session state that no consumer renders.
var ignoredUpdates = map[string]bool{
	"usage_update": true, "available_commands_update": true, "session_info_update": true,
	"current_mode_update": true, "config_option_update": true, "user_message_chunk": true,
}

func (s *session) handleUpdate(raw json.RawMessage) {
	var notification updateNotification
	if err := json.Unmarshal(raw, &notification); err != nil {
		s.emitDiagnostic(fmt.Sprintf("could not decode Antigravity session/update: %v", err))
		return
	}
	update := notification.Update
	if update.SessionUpdate == "available_commands_update" {
		s.deliverCommands(update.AvailableCommands)
		return
	}
	if update.SessionUpdate == "usage_update" {
		s.endReply()
	}
	if ignoredUpdates[update.SessionUpdate] {
		return
	}
	defer s.sendWaitingSteers()
	s.mu.Lock()
	if !s.running {
		// A resumed session replays nothing, and an update between turns has
		// no turn to belong to.
		s.mu.Unlock()
		return
	}
	s.replyOpen = s.replyOpen || update.SessionUpdate == "agent_message_chunk" || update.SessionUpdate == "agent_thought_chunk"
	event := harness.Event{SessionID: s.sessionID, TurnID: s.turnID}
	switch update.SessionUpdate {
	case "agent_message_chunk":
		// Text split by a tool call or thought becomes a new paragraph.
		if !s.messageOpen {
			s.messageSeq++
			s.messageOpen = true
		}
		event.ItemID = fmt.Sprintf("message-%d", s.messageSeq)
		event.Kind, event.Phase, event.Text = harness.EventAssistantTextDelta, harness.PhaseUpdated, chunkText(update.Content)
	case "agent_thought_chunk":
		s.messageOpen = false
		event.Kind, event.Phase, event.Text = harness.EventReasoning, harness.PhaseUpdated, chunkText(update.Content)
	case "plan":
		s.messageOpen = false
		lines := make([]string, 0, len(update.Entries))
		for _, entry := range update.Entries {
			lines = append(lines, fmt.Sprintf("- [%s] %s", entry.Status, entry.Content))
		}
		event.Kind, event.Phase, event.Text = harness.EventReasoning, harness.PhaseUpdated, strings.Join(lines, "\n")
	case "tool_call", "tool_call_update":
		s.messageOpen = false
		call := mergeToolCall(s.tools[update.ToolCallID], update.toolCall)
		s.tools[update.ToolCallID] = call
		event = toolEvent(event, call, update.Content, update.SessionUpdate == "tool_call")
	default:
		event.Kind, event.Text = harness.EventDiagnostic, "unknown Antigravity session update: "+update.SessionUpdate
	}
	s.mu.Unlock()
	s.emit(event)
}

func chunkText(raw json.RawMessage) string {
	var content textContent
	if json.Unmarshal(raw, &content) == nil && content.Type == "text" {
		return content.Text
	}
	return ""
}

func mergeToolCall(prior, update toolCall) toolCall {
	merged := prior
	merged.ToolCallID = update.ToolCallID
	for _, field := range []struct {
		dst *string
		src string
	}{
		{&merged.Name, update.Name}, {&merged.Title, update.Title}, {&merged.Kind, update.Kind}, {&merged.Status, update.Status},
	} {
		if field.src != "" {
			*field.dst = field.src
		}
	}
	if len(update.RawInput) > 0 {
		merged.RawInput = update.RawInput
	}
	if len(update.RawOutput) > 0 {
		merged.RawOutput = update.RawOutput
	}
	if len(update.Locations) > 0 {
		merged.Locations = update.Locations
	}
	return merged
}

func toolEvent(event harness.Event, call toolCall, content json.RawMessage, started bool) harness.Event {
	event.ItemID, event.Status, event.Name = call.ToolCallID, call.Status, toolName(call)
	event.Phase = toolPhase(call.Status, started)
	event.Input = append(json.RawMessage(nil), call.RawInput...)
	switch call.Kind {
	case "execute":
		event.Kind, event.Command = harness.EventCommandExecution, commandLine(call)
		var output struct {
			Output   string `json:"output"`
			ExitCode *int   `json:"exit_code"`
		}
		if json.Unmarshal(call.RawOutput, &output) == nil {
			event.ExitCode = output.ExitCode
			if output.Output != "" {
				encoded, _ := json.Marshal(output.Output)
				event.Output, event.Truncated = harness.BoundedRaw(encoded)
				// Text carries the same output, so it gets the same bound.
				event.Text = output.Output
				if len(event.Text) > harness.MaxOutputBytes {
					event.Text = strings.ToValidUTF8(event.Text[:harness.MaxOutputBytes], "")
				}
			}
		}
	case "edit", "delete", "move":
		event.Kind, event.Paths = harness.EventFileChange, locationPaths(call)
	default:
		event.Kind = harness.EventToolCall
		output := call.RawOutput
		if text := contentText(content); text != "" && (len(output) == 0 || string(output) == "{}") {
			output, _ = json.Marshal(text)
		}
		event.Output, event.Truncated = harness.BoundedRaw(output)
	}
	return event
}

// contentText joins the text blocks of a tool call's content list.
func contentText(raw json.RawMessage) string {
	var items []struct {
		Type    string      `json:"type"`
		Content textContent `json:"content"`
	}
	if json.Unmarshal(raw, &items) != nil {
		return ""
	}
	var texts []string
	for _, item := range items {
		if item.Type == "content" && item.Content.Type == "text" {
			texts = append(texts, item.Content.Text)
		}
	}
	return strings.Join(texts, "\n")
}

func toolPhase(status string, started bool) string {
	switch status {
	case "completed":
		return harness.PhaseCompleted
	case "failed":
		return harness.PhaseFailed
	}
	if started {
		return harness.PhaseStarted
	}
	return harness.PhaseUpdated
}

func toolName(call toolCall) string {
	if call.Name != "" {
		return call.Name
	}
	return call.Title
}

func commandLine(call toolCall) string {
	var input struct {
		CommandLine string `json:"CommandLine"`
	}
	if json.Unmarshal(call.RawInput, &input) == nil && input.CommandLine != "" {
		return input.CommandLine
	}
	if call.Kind == "execute" {
		return call.Title
	}
	return ""
}

func locationPaths(call toolCall) []string {
	paths := make([]string, 0, len(call.Locations))
	for _, location := range call.Locations {
		if location.Path != "" {
			paths = append(paths, location.Path)
		}
	}
	return paths
}
