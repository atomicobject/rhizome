package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/pkg/app/agentchat"
	"github.com/atomicobject/rhizome/pkg/app/tasks"
	"github.com/atomicobject/rhizome/pkg/harness"
)

func (s *Server) handleAgentSkills(w http.ResponseWriter, r *http.Request) {
	if s.agentService == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("agent service unavailable"))
		return
	}
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
		return
	}
	kind := harness.Kind(strings.TrimSpace(r.URL.Query().Get("harness")))
	response, err := s.agentService.Skills(r.Context(), kind)
	if err != nil {
		writeAgentError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) handleAgentSettings(w http.ResponseWriter, r *http.Request) {
	if s.agentService == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("agent service unavailable"))
		return
	}
	switch r.Method {
	case http.MethodGet:
		// Check again in the chat setup card asks for a fresh probe, so a
		// harness installed or signed in moments ago shows at once.
		if r.URL.Query().Has("refresh") {
			s.agentService.ForgetHarnessStatus()
		}
		response, err := s.agentService.Settings(r.Context())
		if err != nil {
			writeAgentError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, response)
	case http.MethodPut:
		// Saves the composer's choice: the agent and its model, effort, and
		// permission mode. Other agents and the Settings switches stay as stored.
		defer r.Body.Close()
		var req struct {
			Settings agentchat.Settings `json:"settings"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		response, err := s.agentService.SaveChoice(r.Context(), req.Settings)
		if err != nil {
			writeAgentError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, response)
	default:
		writeError(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
	}
}

func (s *Server) handleAgentSessions(w http.ResponseWriter, r *http.Request) {
	if s.agentService == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("agent service unavailable"))
		return
	}
	switch r.Method {
	case http.MethodGet:
		sessions, err := s.agentService.ListSessions(r.Context())
		if err != nil {
			writeAgentError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"sessions": sessions})
	case http.MethodPost:
		defer r.Body.Close()
		var req agentchat.CreateSessionRequest
		// An empty body is fine. A malformed one must not drop its submission id.
		if r.Body != nil {
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
				writeError(w, http.StatusBadRequest, err)
				return
			}
		}
		resp, err := s.agentService.CreateSession(r.Context(), req.Title, req.ClientSubmissionID)
		if err != nil {
			writeAgentError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, resp)
	default:
		writeError(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
	}
}

func (s *Server) handleAgentSessionByID(w http.ResponseWriter, r *http.Request) {
	if s.agentService == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("agent service unavailable"))
		return
	}
	sessionID, action, err := parseAgentSessionPath(r.URL.Path)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	switch {
	case r.Method == http.MethodGet && action == "":
		resp, err := s.agentService.GetSession(r.Context(), sessionID)
		if err != nil {
			writeAgentError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, resp)
	case r.Method == http.MethodGet && action == "tree":
		tree, err := s.agentService.Tree(r.Context(), sessionID)
		if err != nil {
			writeAgentError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, tree)
	case r.Method == http.MethodPost && action == "bridge":
		s.handleAgentBridge(w, r, sessionID)
	case r.Method == http.MethodPost && strings.HasPrefix(action, "requests/"):
		s.handleAgentInputResponse(w, r, sessionID, strings.TrimPrefix(action, "requests/"))
	case r.Method == http.MethodPost && strings.HasPrefix(action, "subagents/") && strings.HasSuffix(action, "/cancel"):
		taskID := strings.TrimSuffix(strings.TrimPrefix(action, "subagents/"), "/cancel")
		if err := s.agentService.CancelSubagent(r.Context(), sessionID, taskID); err != nil {
			writeAgentError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"cancelled": true})
	case r.Method == http.MethodPost && action == "stop-all":
		if err := s.agentService.StopAll(r.Context(), sessionID); err != nil {
			writeAgentError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"stopped": true})
	case r.Method == http.MethodDelete && action == "":
		if err := s.agentService.DeleteSession(r.Context(), sessionID); err != nil {
			writeAgentError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"deleted": true})
	case r.Method == http.MethodPost && action == "messages":
		defer r.Body.Close()
		var req agentchat.SendMessageRequest
		// Citations are capped well below this; the message text is not.
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<20)).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		if err := req.Validate(); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		if req.TaskRunRef != nil {
			ref, status, err := s.hydrateTaskRef(r.Context(), sessionID, *req.TaskRunRef)
			if err != nil {
				writeError(w, status, err)
				return
			}
			req.TaskRunRef = ref
		}
		resp, err := s.agentService.Submit(r.Context(), sessionID, req)
		if err != nil {
			writeAgentError(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, resp)
	case r.Method == http.MethodPost && action == "retry":
		defer r.Body.Close()
		var req agentchat.RetryRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		resp, err := s.agentService.Retry(r.Context(), sessionID, req.TurnID)
		if err != nil {
			writeAgentError(w, err)
			return
		}
		writeJSON(w, http.StatusAccepted, resp)
	case r.Method == http.MethodPost && action == "page-relay":
		s.handleAgentPageRelay(w, r, sessionID)
	case r.Method == http.MethodPost && strings.HasPrefix(action, "page-relay/"):
		s.handleAgentPageReply(w, r, sessionID, strings.TrimPrefix(action, "page-relay/"))
	case r.Method == http.MethodGet && action == "events":
		s.handleAgentEvents(w, r, sessionID)
	case r.Method == http.MethodPost && strings.HasPrefix(action, "approvals/"):
		defer r.Body.Close()
		requestID := strings.TrimSpace(strings.TrimPrefix(action, "approvals/"))
		var req agentchat.ApprovalRequest
		if requestID == "" {
			writeError(w, http.StatusBadRequest, errors.New("approval request id is required"))
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		if err := s.agentService.RespondToApproval(sessionID, requestID, req.Decision); err != nil {
			writeAgentError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"responded": true})
	case r.Method == http.MethodPost && action == "interrupt":
		if err := s.agentService.Interrupt(r.Context(), sessionID); err != nil {
			writeAgentError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"interrupted": true})
	default:
		writeError(w, http.StatusMethodNotAllowed, errors.New("method not allowed"))
	}
}

func (s *Server) handleAgentEvents(w http.ResponseWriter, r *http.Request, sessionID string) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, errors.New("streaming unsupported"))
		return
	}
	if err := s.agentService.CheckSession(r.Context(), sessionID); err != nil {
		writeAgentError(w, err)
		return
	}
	stream, err := newAgentEventStream(r.Context(), s.agentService, sessionID, agentEventCursor(r))
	if err != nil {
		writeAgentError(w, err)
		return
	}
	defer stream.close()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	flusher.Flush()
	for event, ok := stream.next(r.Context()); ok; event, ok = stream.next(r.Context()) {
		writeAgentSSE(w, event)
		flusher.Flush()
	}
}

type agentEventSource interface {
	EventsAfter(context.Context, string, int64) ([]agentchat.Event, error)
	Subscribe(string) (<-chan agentchat.Event, func())
}

type agentEventStream struct {
	replay      []agentchat.Event
	replayIndex int
	live        <-chan agentchat.Event
	unsubscribe func()
	cursor      int64
}

func newAgentEventStream(ctx context.Context, source agentEventSource, sessionID string, after int64) (*agentEventStream, error) {
	live, unsubscribe := source.Subscribe(sessionID)
	replay, err := source.EventsAfter(ctx, sessionID, after)
	if err != nil {
		unsubscribe()
		return nil, err
	}
	return &agentEventStream{replay: replay, live: live, unsubscribe: unsubscribe, cursor: after}, nil
}

func (s *agentEventStream) close() {
	if s.unsubscribe != nil {
		s.unsubscribe()
		s.unsubscribe = nil
	}
}

func (s *agentEventStream) next(ctx context.Context) (agentchat.Event, bool) {
	for {
		var event agentchat.Event
		if s.replayIndex < len(s.replay) {
			event = s.replay[s.replayIndex]
			s.replayIndex++
		} else {
			select {
			case <-ctx.Done():
				return agentchat.Event{}, false
			case next, ok := <-s.live:
				if !ok {
					return agentchat.Event{}, false
				}
				event = next
			}
		}
		if event.ID > 0 {
			if event.ID <= s.cursor {
				continue
			}
			s.cursor = event.ID
		}
		return event, true
	}
}

func agentEventCursor(r *http.Request) int64 {
	for _, raw := range []string{r.Header.Get("Last-Event-ID"), r.URL.Query().Get("after")} {
		if parsed, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64); err == nil && parsed > 0 {
			return parsed
		}
	}
	return 0
}

func parseAgentSessionPath(urlPath string) (sessionID, action string, err error) {
	const prefix = "/api/agent/sessions/"
	if !strings.HasPrefix(urlPath, prefix) {
		return "", "", errors.New("invalid agent session route")
	}
	rest := strings.Trim(strings.TrimPrefix(urlPath, prefix), "/")
	if rest == "" {
		return "", "", errors.New("agent session id is required")
	}
	parts := strings.Split(rest, "/")
	if len(parts) > 4 || (len(parts) == 4 && (parts[1] != "subagents" || parts[2] == "" || parts[3] != "cancel")) {
		return "", "", errors.New("invalid agent session route")
	}
	sessionID = strings.TrimSpace(parts[0])
	if sessionID == "" {
		return "", "", errors.New("agent session id is required")
	}
	if len(parts) >= 2 {
		action = strings.TrimSpace(strings.Join(parts[1:], "/"))
	}
	return sessionID, action, nil
}

func writeAgentError(w http.ResponseWriter, err error) {
	writeError(w, agentErrorStatus(err), err)
}

func agentErrorStatus(err error) int {
	switch {
	case errors.Is(err, agentchat.ErrConflict):
		return http.StatusConflict
	case errors.Is(err, agentchat.ErrNotFound):
		return http.StatusNotFound
	default:
		return http.StatusBadRequest
	}
}

func writeAgentSSE(w http.ResponseWriter, event agentchat.Event) {
	data, err := json.Marshal(event)
	if err != nil {
		data = []byte(`{"error":"marshal failed"}`)
	}
	if event.ID > 0 {
		_, _ = fmt.Fprintf(w, "id: %d\n", event.ID)
	}
	_, _ = fmt.Fprintln(w, "event: agent_event")
	_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
}

// Only the scope and IDs come from the client. Rebuild the evidence from
// the same vault's private run history or shared definition.
func (s *Server) hydrateTaskRef(ctx context.Context, sessionID string, request agentchat.TaskRunRef) (*agentchat.TaskRunRef, int, error) {
	if !tasks.ValidID(request.TaskID) || (request.Scope == "run" && !taskRunIDPattern.MatchString(request.RunID)) {
		return nil, http.StatusBadRequest, errors.New("invalid task or run id")
	}
	session, err := s.agentService.GetSession(ctx, sessionID)
	if err != nil {
		return nil, agentErrorStatus(err), err
	}
	if id := session.Session.ScheduledTaskID; id != "" && id != request.TaskID {
		return nil, http.StatusBadRequest, errors.New("task does not match this chat")
	}
	if s.cfg.TasksOpener == nil {
		return nil, http.StatusServiceUnavailable, errors.New("tasks unavailable")
	}
	api, err := s.cfg.TasksOpener(ctx, s.cfg.VaultPath)
	if err != nil {
		return nil, http.StatusServiceUnavailable, err
	}
	ref := &agentchat.TaskRunRef{TaskID: request.TaskID, Scope: request.Scope}
	if request.Scope == "future" {
		ref.DefinitionPath, ref.PrimaryRef, ref.Summary, err = api.TaskDefinitionSummary(ctx, request.TaskID)
		if err == nil {
			if report, statusErr := api.Status(ctx); statusErr == nil {
				ref.DefaultLand = report.DefaultLand
			}
		}
	} else {
		var detail tasks.RunDetail
		detail, err = api.RunDetail(request.RunID, 0)
		if err == nil {
			run := detail.Run
			if run.Task != request.TaskID {
				return nil, http.StatusBadRequest, errors.New("run belongs to a different task")
			}
			ref.RunID, ref.Outcome = request.RunID, run.Outcome
			if !run.At.IsZero() {
				ref.At = run.At.Format(time.RFC3339Nano)
			}
			ref.Commit, ref.Landed, ref.Pushed, ref.Destination = run.Commit, run.Landed, run.Pushed, run.Destination
			ref.Branch, ref.PR, ref.Worktree = run.Branch, run.PR, run.Worktree
			if run.Worktree != "" {
				info, statErr := os.Stat(run.Worktree)
				if statErr == nil || errors.Is(statErr, os.ErrNotExist) {
					exists := statErr == nil && info.IsDir()
					ref.WorktreeExists = &exists
				}
			}
			ref.Changed, ref.Left, ref.Test, ref.SourceCheckout = run.Changed, run.Left, run.Test, run.SourceCheckout
			ref.Summary = run.Message
			if run.Result != nil && strings.TrimSpace(run.Result.Summary) != "" {
				ref.Summary = run.Result.Summary
			}
		}
	}
	if errors.Is(err, tasks.ErrRunNotFound) || errors.Is(err, os.ErrNotExist) {
		return nil, http.StatusNotFound, err
	}
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}
	if len(ref.Summary) > 4096 {
		ref.Summary = strings.ToValidUTF8(ref.Summary[:4096], "")
	}
	return ref, http.StatusOK, nil
}
