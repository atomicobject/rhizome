package antigravity

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/atomicobject/rhizome/pkg/harness"
)

// openPrompt is a session/prompt request agy has not answered; steer is its
// caller's id when it steers, empty for the prompt that started the turn.
type openPrompt struct{ id, steer string }

type waitingSteer struct{ id, text string }

// steering is the running turn's steers.
type steering struct {
	supported bool
	// ended: agy gave the turn's last answer, so a later prompt would start
	// work no turn waits for.
	ended bool
	// active: agy works on the turn's first prompt. It takes concurrent
	// prompts in any order, so an earlier steer waits.
	active  bool
	waiting []waitingSteer
	// replyOpen: agy is partway through a reply, which it finishes before it
	// reads the steers it took.
	replyOpen bool
	taken     []string
}

// steersWithPrompt: agy 1.4 queues a prompt sent during a turn instead.
func steersWithPrompt(version string) bool {
	var major, minor int
	if _, err := fmt.Sscanf(version, "%d.%d", &major, &minor); err != nil {
		return false
	}
	return major > 1 || major == 1 && minor >= 5
}

// Steer sends another session/prompt into the running turn. agy answers the
// open prompt with end_turn and carries the turn on under the new one,
// leaving its tools and subagents running.
func (s *session) Steer(ctx context.Context, id, text string) error {
	s.turnWrite.Lock()
	defer s.turnWrite.Unlock()
	s.mu.Lock()
	// A prompt sent while an approval is open would pass it by.
	if !s.supported || s.stopped || !s.running || s.ended || s.cancelling || len(s.pending) > 0 {
		s.mu.Unlock()
		return harness.ErrSteerRefused
	}
	if !s.active {
		if err := ctx.Err(); err != nil {
			s.mu.Unlock()
			return harness.Phase(harness.ErrTimeout, err)
		}
		s.waiting = append(s.waiting, waitingSteer{id, text})
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()
	return s.sendSteer(ctx, id, text)
}

// sendSteer writes one steer; the caller holds turnWrite.
func (s *session) sendSteer(ctx context.Context, id, text string) error {
	requestID := json.RawMessage(fmt.Sprintf("%d", s.nextID.Add(1)))
	s.mu.Lock()
	if !s.running || s.ended || s.cancelling || len(s.pending) > 0 {
		s.mu.Unlock()
		return harness.ErrSteerRefused
	}
	// Registered before sending, so the answer it draws to the open prompt
	// does not end the turn.
	s.prompts = append(s.prompts, openPrompt{id: string(requestID), steer: id})
	sessionID := s.sessionID
	s.mu.Unlock()
	params, _ := json.Marshal(promptParams{SessionID: sessionID, Prompt: []contentBlock{{Type: "text", Text: text}}})
	if err := s.transport.Send(ctx, rpcMessage{JSONRPC: "2.0", ID: requestID, Method: "session/prompt", Params: params}); err != nil {
		// agy will not answer it, so the turn must not wait for that.
		s.mu.Lock()
		s.prompts = slices.DeleteFunc(s.prompts, func(prompt openPrompt) bool { return prompt.id == string(requestID) })
		s.mu.Unlock()
		return classifyError(ctx, harness.ErrSteerRefused, err)
	}
	return nil
}

// sendWaitingSteers sends the steers that came before agy worked on the
// turn, once it does and no approval is open.
func (s *session) sendWaitingSteers() {
	s.mu.Lock()
	first := s.running && !s.active && len(s.pending) == 0
	s.mu.Unlock()
	if !first {
		return
	}
	s.turnWrite.Lock()
	defer s.turnWrite.Unlock()
	s.mu.Lock()
	waiting := s.waiting
	s.active, s.waiting = true, nil
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(s.lifetime, s.cancelTimeout)
	defer cancel()
	for _, steer := range waiting {
		if err := s.sendSteer(ctx, steer.id, steer.text); err != nil {
			s.emitDiagnostic("could not steer Antigravity: " + err.Error())
			return
		}
	}
}

// answerPrompt takes the response to one of the running turn's prompts and
// reports whether it ends the turn: the last open one does, or a cancelled one.
func (s *session) answerPrompt(message rpcMessage) bool {
	// A steer still being written may yet fail, and then this answer ends the
	// turn.
	s.turnWrite.Lock()
	s.mu.Lock()
	at := -1
	for i, prompt := range s.prompts {
		if prompt.id == string(message.ID) {
			at = i
		}
	}
	if at < 0 {
		s.mu.Unlock()
		s.turnWrite.Unlock()
		return false
	}
	answered := s.prompts[at]
	s.prompts = append(s.prompts[:at:at], s.prompts[at+1:]...)
	var response promptResponse
	_ = json.Unmarshal(message.Result, &response)
	ends := len(s.prompts) == 0 || response.StopReason == "cancelled"
	s.ended = ends
	if message.Error == nil {
		s.takeLocked(answered.steer)
		// agy answers a prompt early because it took the next one, unless Stop
		// cancelled it.
		for i := range s.prompts {
			if s.prompts[i].steer != "" && response.StopReason != "cancelled" {
				s.takeLocked(s.prompts[i].steer)
				s.prompts[i].steer = ""
				break
			}
		}
	}
	s.mu.Unlock()
	s.turnWrite.Unlock()
	if ends {
		s.endReply()
	} else {
		s.readTaken()
		if message.Error != nil {
			s.emitDiagnostic("Antigravity refused a steer: " + message.Error.Error())
		}
	}
	return ends
}

func (s *session) takeLocked(steer string) {
	if steer != "" {
		s.taken = append(s.taken, steer)
	}
}

// endReply: agy ends each model reply with a usage_update, then reads the
// steers it took during it.
func (s *session) endReply() {
	s.mu.Lock()
	s.replyOpen = false
	s.mu.Unlock()
	s.readTaken()
}

func (s *session) readTaken() {
	s.mu.Lock()
	if s.replyOpen {
		s.mu.Unlock()
		return
	}
	taken, sessionID, turnID := s.taken, s.sessionID, s.turnID
	s.taken = nil
	s.mu.Unlock()
	for _, id := range taken {
		s.emit(harness.Event{Kind: harness.EventSteer, SessionID: sessionID, TurnID: turnID, ItemID: id, Phase: harness.PhaseCompleted})
	}
}
