package agentchat

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/atomicobject/rhizome/pkg/harness"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
)

func (s *Service) delegate(ctx context.Context, caller callerTurn, request DelegateRequest) (DelegateResult, error) {
	request.Task, request.Title = strings.TrimSpace(request.Task), strings.TrimSpace(request.Title)
	if request.Task == "" {
		return DelegateResult{}, errors.New("a task brief is required")
	}
	if request.Title == "" {
		first, _, _ := strings.Cut(request.Task, "\n")
		runes := []rune(first)
		request.Title = string(runes[:min(len(runes), 80)])
	}
	parent, err := s.store.GetSession(ctx, caller.sessionID)
	if err != nil {
		return DelegateResult{}, sessionError(err)
	}
	if request.Agent == "" {
		request.Agent = parent.Harness
	}
	encoded, err := json.Marshal(request)
	if err != nil {
		return DelegateResult{}, err
	}
	digest := sha256.Sum256(encoded)
	hash := hex.EncodeToString(digest[:])
	if request.ClientRequestID != "" {
		result, err := s.store.FindDelegation(ctx, parent.ID, request.ClientRequestID, hash)
		if !errors.Is(err, sql.ErrNoRows) {
			return result, err
		}
	}
	settings, err := LoadSettings(vaultconfig.FromContext(s.ctx))
	if err != nil {
		return DelegateResult{}, err
	}
	configured := settings.Harnesses[request.Agent]
	driver := s.harnesses[request.Agent]
	if driver == nil || configured.Disabled || !slices.Contains(harnessOrder, request.Agent) {
		return DelegateResult{}, fmt.Errorf("agent %q is not enabled", request.Agent)
	}
	status := s.harnessStatus(ctx, request.Agent, driver)
	if !status.Installed || !status.LoggedIn {
		return DelegateResult{}, fmt.Errorf("agent %q is not ready", request.Agent)
	}
	if request.Model != "" {
		if !slices.ContainsFunc(status.Models, func(model harness.ModelOption) bool { return model.ID == request.Model }) {
			return DelegateResult{}, fmt.Errorf("model %q is not offered by %s", request.Model, request.Agent)
		}
		configured.Model = request.Model
	}
	model, effort := turnModel(configured, status)
	if request.Effort != "" {
		var offered []string
		for _, option := range status.Models {
			if option.ID == model && len(option.Efforts) != 0 {
				offered = option.Efforts
				break
			}
		}
		if !slices.Contains(offered, request.Effort) {
			return DelegateResult{}, fmt.Errorf("effort %q is not offered for this model", request.Effort)
		}
		effort = request.Effort
	}
	create := newDelegation{caller: caller, request: request, requestHash: hash, model: model, effort: effort,
		mode: configured.PermissionMode, maxDepth: settings.SubagentMaxDepth}
	var result DelegateResult
	var record turnRecord
	s.mu.Lock()
	if s.closing {
		s.mu.Unlock()
		return DelegateResult{}, context.Canceled
	}
	err = s.writeEvents(func() ([]Event, error) {
		var events []Event
		var err error
		result, record, events, err = s.store.CreateDelegation(ctx, create)
		return events, err
	})
	s.mu.Unlock()
	if err == nil && record.id != "" {
		s.startBackgroundTurn(record)
	}
	return result, err
}

func (s *Service) Capabilities(ctx context.Context, sessionID string) (any, error) {
	session, err := s.store.GetSession(ctx, sessionID)
	if err != nil {
		return nil, sessionError(err)
	}
	settings, err := s.Settings(ctx)
	if err != nil {
		return nil, err
	}
	type agent struct {
		Agent   harness.Kind          `json:"agent"`
		Models  []harness.ModelOption `json:"models"`
		Efforts []string              `json:"efforts"`
	}
	agents := []agent{}
	for _, record := range settings.Harnesses {
		if !settings.Settings.Harnesses[record.Kind].Disabled && record.Status.Installed && record.Status.LoggedIn {
			agents = append(agents, agent{Agent: record.Kind, Models: record.Status.Models, Efforts: record.Status.Efforts})
		}
	}
	return map[string]any{"agents": agents, "depth": session.Depth, "remainingDepth": max(0, settings.Settings.SubagentMaxDepth-session.Depth),
		"maxConcurrent": maxUnfinishedChildren}, nil
}

func (s *Service) CancelSubagent(ctx context.Context, rootID, taskID string) error {
	node, err := s.store.Delegation(ctx, rootID, taskID, true)
	if err != nil {
		return err
	}
	return s.stopTree(ctx, node.SessionID, false, nil)
}

func (s *Service) StopAll(ctx context.Context, rootID string) error {
	root, err := s.store.GetSession(ctx, rootID)
	if err != nil {
		return sessionError(err)
	}
	if root.Role != rootRole {
		return ErrNotFound
	}
	return s.stopTree(ctx, rootID, false, nil)
}

func (s *Service) stopTree(ctx context.Context, sessionID string, archive bool, caller *callerTurn) error {
	s.mu.Lock()
	snapshot := make(map[string]turnOutcome)
	for _, live := range s.live {
		if turn := live.turn; turn != nil {
			assistant := turn.assistant.String()
			snapshot[turn.record.id] = turnOutcome{transcript: assistant, summary: assistant[turn.finalOffset:]}
		}
	}
	var stopped stoppedTree
	err := s.writeEvents(func() ([]Event, error) {
		var err error
		stopped, err = s.store.StopTree(ctx, sessionID, archive, caller, snapshot)
		return stopped.events, err
	})
	if err != nil {
		s.mu.Unlock()
		return sessionError(err)
	}
	ids := stopped.sessions
	for _, turn := range stopped.turns {
		ids = append(ids, turn.sessionID)
	}
	processes := make(map[string]*liveSession)
	for _, id := range ids {
		// A stopped branch's results wait for its next turn, not a retry.
		delete(s.deliveryRetries, id)
		s.held[id] = true
		s.stopMu.Lock()
		s.stopGenerations[id]++
		s.stopMu.Unlock()
		live := s.live[id]
		if live == nil {
			continue
		}
		s.stopping[id] = true
		live.stopped = true
		if live.turn != nil {
			close(live.turn.done)
			live.turn.cancel()
			live.turn = nil
		}
		live.running = false
		delete(s.live, id)
		processes[id] = live
	}
	s.mu.Unlock()
	for _, live := range processes {
		err = errors.Join(err, stopLiveSession(live))
	}
	s.mu.Lock()
	for id := range processes {
		delete(s.stopping, id)
	}
	s.mu.Unlock()
	for _, parent := range stopped.wakes {
		s.wake(parent)
	}
	return err
}
