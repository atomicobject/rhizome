package harnesstest

import (
	"context"
	"sync"

	"github.com/atomicobject/rhizome/pkg/harness"
)

type Harness struct {
	mu               sync.Mutex
	StatusResult     harness.Status
	StatusError      error
	Session          *Session
	StartError       error
	GenerateResult   harness.GenerateResult
	GenerateError    error
	Skills           []harness.Skill
	SkillsError      error
	ListedSkillsDirs []string
	StartedWith      []harness.SessionOptions
	GeneratedWith    []harness.GenerateRequest
}

func (h *Harness) Status(context.Context) (harness.Status, error) {
	return h.StatusResult, h.StatusError
}

func (h *Harness) ListSkills(_ context.Context, dir string) ([]harness.Skill, error) {
	h.mu.Lock()
	h.ListedSkillsDirs = append(h.ListedSkillsDirs, dir)
	skills := append([]harness.Skill(nil), h.Skills...)
	err := h.SkillsError
	h.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return skills, nil
}

func (h *Harness) StartSession(_ context.Context, options harness.SessionOptions) (harness.Session, error) {
	h.StartedWith = append(h.StartedWith, options)
	if h.StartError != nil {
		return nil, h.StartError
	}
	if h.Session == nil {
		h.Session = NewSession()
	}
	return h.Session, nil
}

func (h *Harness) Generate(_ context.Context, request harness.GenerateRequest) (harness.GenerateResult, error) {
	h.GeneratedWith = append(h.GeneratedWith, request)
	return h.GenerateResult, h.GenerateError
}

type Turn struct {
	Prompt string
}

// ModelChange is one SetModel call.
type ModelChange struct {
	Model  string
	Effort string
}

type Response struct {
	RequestID string
	Decision  harness.Decision
	Answers   []harness.UserInputAnswer
}

type Session struct {
	mu          sync.Mutex
	events      chan harness.Event
	Turns       []Turn
	Models      []ModelChange
	Responses   []Response
	Interrupted bool
	Stopped     bool
	SendError   error
	SessionID   string
}

func NewSession() *Session {
	return &Session{events: make(chan harness.Event, 64)}
}

func (s *Session) ID() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.SessionID
}

func (s *Session) SendTurn(_ context.Context, prompt string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Turns = append(s.Turns, Turn{Prompt: prompt})
	return s.SendError
}

func (s *Session) SetModel(_ context.Context, model, effort string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Models = append(s.Models, ModelChange{Model: model, Effort: effort})
	return nil
}

func (s *Session) Interrupt(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Interrupted = true
	return nil
}

func (s *Session) Respond(requestID string, decision harness.Decision) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Responses = append(s.Responses, Response{RequestID: requestID, Decision: decision})
	return nil
}

func (s *Session) RespondUserInput(requestID string, answers []harness.UserInputAnswer) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Responses = append(s.Responses, Response{RequestID: requestID, Answers: answers})
	return nil
}

func (s *Session) Events() <-chan harness.Event { return s.events }

func (s *Session) Emit(event harness.Event) { s.events <- event }

func (s *Session) Stop() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.Stopped {
		s.Stopped = true
		close(s.events)
	}
	return nil
}
