package agentchat

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/atomicobject/rhizome/pkg/app/agentchat/sessionmcp"
	"github.com/atomicobject/rhizome/pkg/harness"
)

const chatInstructions = `You are Rhizome's chat assistant. A [Rhizome view] block describes what the user is looking at and gives meaning to "this" or "here". Use rhizome_session's page_text to read the visible view. Prefer Rhizome's tools and repository notes for facts. For questions about Rhizome, setup, starters, or customization, load the rhizome skill. If the harness does not list it, read .agents/skills/rhizome/SKILL.md. If the file is missing, say Rhizome's agent guidance is not installed in this repository. Keep answers short and concrete.

Use rhizome_session's ontology_query for live citation lookups.

Use orchestrator_capabilities to discover agents, models, and limits. Use delegate_task for bounded work. Results arrive automatically in a later turn. Use task_status to check progress, task_message for follow-ups, and task_cancel to stop a task. Use ask_user for structured questions when available.`

var ErrPageUnauthorized = errors.New("invalid page relay token")

type PageText struct {
	Title string `json:"title"`
	Route string `json:"route"`
	Text  string `json:"text"`
	Error string `json:"error,omitempty"`
}

type pageRequest struct {
	reply    chan PageText
	expires  time.Time
	answered bool
}

type pageRelay struct {
	mu        sync.Mutex
	token     string
	tokenFile string
	ctx       context.Context
	cancel    context.CancelFunc
	pending   map[string]*pageRequest
}

func newPageRelay(ctx context.Context) (*pageRelay, error) {
	var token [32]byte
	if _, err := rand.Read(token[:]); err != nil {
		return nil, err
	}
	encoded := hex.EncodeToString(token[:])
	// CreateTemp makes the file readable by this user only.
	// ponytail: a killed runtime leaves its token files in the temp dir; they
	// authorize nothing once that runtime's sessions are gone.
	file, err := os.CreateTemp("", "rhizome-session-*.token")
	if err != nil {
		return nil, err
	}
	_, err = file.WriteString(encoded)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(file.Name())
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	return &pageRelay{token: encoded, tokenFile: file.Name(), ctx: ctx, cancel: cancel, pending: make(map[string]*pageRequest)}, nil
}

func (p *pageRelay) close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cancel()
	p.token = ""
	_ = os.Remove(p.tokenFile)
	clear(p.pending)
}

func (s *Service) SetPageRelayOrigin(origin string) error {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return errors.New("page relay origin must be an absolute loopback HTTP URL")
	}
	ip := net.ParseIP(u.Hostname())
	if ip == nil || !ip.IsLoopback() || u.Port() == "" {
		return errors.New("page relay origin must be an absolute loopback HTTP URL")
	}
	s.mu.Lock()
	first := s.pageRelayOrigin == ""
	s.pageRelayOrigin = strings.TrimSuffix(origin, "/")
	s.mu.Unlock()
	if first {
		destinations, err := s.store.PendingDestinations(s.ctx)
		if err != nil {
			return err
		}
		for _, id := range destinations {
			s.wake(id)
		}
	}
	return nil
}

func (p *pageRelay) server(origin, sessionID string, askUser bool) (harness.MCPServer, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	executable, err := os.Executable()
	if err != nil {
		return harness.MCPServer{}, err
	}
	env := []string{
		sessionmcp.URLEnv + "=" + origin + "/api/agent/sessions/" + url.PathEscape(sessionID) + "/bridge",
		sessionmcp.TokenFileEnv + "=" + p.tokenFile,
		// Keep the helper on the runtime executable in pinned repositories.
		"RZM_SKIP_REPO_DELEGATE=1",
	}
	if askUser {
		env = append(env, sessionmcp.AskUserEnv+"=1")
	}
	return harness.MCPServer{Name: sessionmcp.ServerName, AutoApproveTools: sessionmcp.ToolNames(askUser),
		Command: executable, Args: []string{"agent", "session-mcp"}, Env: env, ToolTimeout: sessionmcp.ToolTimeout}, nil
}

// The caller holds p.mu.
func (p *pageRelay) matchesToken(token string) bool {
	return p.token != "" && subtle.ConstantTimeCompare([]byte(p.token), []byte(token)) == 1
}

func (s *Service) RequestPage(ctx context.Context, sessionID, token string) (PageText, error) {
	s.mu.Lock()
	live := s.live[sessionID]
	var page *pageRelay
	if live != nil {
		page = live.page
	}
	timeout := s.pageTimeout
	s.mu.Unlock()
	if page == nil {
		return PageText{}, ErrPageUnauthorized
	}
	page.mu.Lock()
	if !page.matchesToken(token) {
		page.mu.Unlock()
		return PageText{}, ErrPageUnauthorized
	}
	requestID := newID("page")
	now := time.Now()
	for id, pending := range page.pending {
		if !now.Before(pending.expires) {
			delete(page.pending, id)
		}
	}
	pending := &pageRequest{reply: make(chan PageText, 1), expires: now.Add(timeout)}
	page.pending[requestID] = pending
	page.mu.Unlock()
	defer func() {
		page.mu.Lock()
		if !pending.answered {
			delete(page.pending, requestID)
		}
		page.mu.Unlock()
	}()
	event := Event{ID: 0, SessionID: sessionID, Type: "page-request", Result: &EventResult{RequestID: requestID}, CreatedAt: now.UTC()}
	if s.broker.Publish(event) == 0 {
		return PageText{}, errors.New("The chat isn't open in a Rhizome window, so the page can't be read.")
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	var err error
	select {
	case reply := <-pending.reply:
		return reply, nil
	case <-ctx.Done():
		err = ctx.Err()
	case <-page.ctx.Done():
		err = errors.New("The chat session stopped.")
	case <-timer.C:
		err = errors.New("No Rhizome window answered.")
	}
	// A reply accepted before the deadline wins over a timer observed with it.
	select {
	case reply := <-pending.reply:
		return reply, nil
	default:
		return PageText{}, err
	}
}

func (s *Service) ReplyPage(sessionID, requestID string, reply PageText) error {
	s.mu.Lock()
	live := s.live[sessionID]
	var page *pageRelay
	if live != nil {
		page = live.page
	}
	s.mu.Unlock()
	if page == nil {
		return ErrNotFound
	}
	page.mu.Lock()
	defer page.mu.Unlock()
	pending := page.pending[requestID]
	if pending == nil || !time.Now().Before(pending.expires) {
		delete(page.pending, requestID)
		return ErrNotFound
	}
	if pending.answered {
		return fmt.Errorf("%w: page request already answered", ErrConflict)
	}
	if len(reply.Text) > 60000 {
		end := 60000
		for !utf8.RuneStart(reply.Text[end]) {
			end--
		}
		reply.Text = reply.Text[:end]
	}
	pending.answered = true
	pending.reply <- reply
	return nil
}

// Page requests carry only the correlation id, without harness event fields.
func (e Event) MarshalJSON() ([]byte, error) {
	type eventJSON Event
	if e.Type != "page-request" {
		return json.Marshal(eventJSON(e))
	}
	return json.Marshal(struct {
		eventJSON
		Result struct {
			RequestID string `json:"requestId"`
		} `json:"result"`
	}{eventJSON: eventJSON(e), Result: struct {
		RequestID string `json:"requestId"`
	}{RequestID: e.Result.RequestID}})
}
