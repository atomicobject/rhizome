package hostweb

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

type searchResult struct {
	Handle       string `json:"handle"`
	StableHandle string `json:"stableHandle"`
	Path         string `json:"path"`
}

type searchResponse struct {
	Generation int64          `json:"generation"`
	Query      string         `json:"query"`
	Handles    []string       `json:"handles"`
	Results    []searchResult `json:"results"`
}

type readResponse struct {
	Generation   int64  `json:"generation"`
	Handle       string `json:"handle"`
	StableHandle string `json:"stableHandle"`
	Path         string `json:"path"`
	Content      string `json:"content"`
	ContentType  string `json:"contentType"`
}

func (s *Server) callStatus(ctx context.Context, subject string) (hosted.Status, *requestError) {
	st, err := s.backend.Status(ctx, subject)
	if err != nil {
		return hosted.Status{}, mapBackendError(err)
	}
	if st.Generation < 0 {
		return hosted.Status{}, mapBackendError(fmt.Errorf("negative generation %d", st.Generation))
	}
	return st, nil
}

func (s *Server) executeSearch(ctx context.Context, subject string, payload map[string]json.RawMessage) (searchResponse, *requestError) {
	spec := operationsByName["search"]
	if reqErr := checkAllowedKeys(payload, spec.InputFields); reqErr != nil {
		return searchResponse{}, reqErr
	}
	if reqErr := checkRequiredKeys(payload, spec.RequiredFields); reqErr != nil {
		return searchResponse{}, reqErr
	}
	generation, reqErr := parseGeneration(payload["generation"])
	if reqErr != nil {
		return searchResponse{}, reqErr
	}
	query, reqErr := parseQuery(payload["query"])
	if reqErr != nil {
		return searchResponse{}, reqErr
	}
	handles, err := s.backend.Search(ctx, subject, generation, query)
	if err != nil {
		return searchResponse{}, mapBackendError(err)
	}
	validated := make([]string, 0, len(handles))
	results := make([]searchResult, 0, len(handles))
	for _, h := range handles {
		if !NoteHandlePattern.MatchString(h) {
			return searchResponse{}, mapBackendError(fmt.Errorf("invalid backend handle"))
		}
		stable, err := StableHandleFor(h)
		if err != nil {
			return searchResponse{}, mapBackendError(err)
		}
		validated = append(validated, h)
		results = append(results, searchResult{
			Handle:       h,
			StableHandle: stable,
			Path:         s.backend.Label(generation, stable),
		})
	}
	return searchResponse{
		Generation: generation,
		Query:      query,
		Handles:    validated,
		Results:    results,
	}, nil
}

func (s *Server) executeRead(ctx context.Context, subject string, payload map[string]json.RawMessage) (readResponse, *requestError) {
	spec := operationsByName["read"]
	if reqErr := checkAllowedKeys(payload, spec.InputFields); reqErr != nil {
		return readResponse{}, reqErr
	}
	if reqErr := checkRequiredKeys(payload, spec.RequiredFields); reqErr != nil {
		return readResponse{}, reqErr
	}
	generation, reqErr := parseGeneration(payload["generation"])
	if reqErr != nil {
		return readResponse{}, reqErr
	}
	handle, stable, reqErr := parseReadHandle(payload["handle"])
	if reqErr != nil {
		return readResponse{}, reqErr
	}
	raw, err := s.backend.Read(ctx, subject, generation, handle)
	if err != nil {
		return readResponse{}, mapBackendError(err)
	}
	if len(raw) > MaxNoteBytes {
		return readResponse{}, mapBackendError(fmt.Errorf("note body exceeds maximum size"))
	}
	return readResponse{
		Generation:   generation,
		Handle:       handle,
		StableHandle: stable,
		Path:         s.backend.Label(generation, stable),
		Content:      strings.ToValidUTF8(string(raw), "\uFFFD"),
		ContentType:  "text/markdown; charset=utf-8",
	}, nil
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request, subject string) {
	st, reqErr := s.callStatus(r.Context(), subject)
	if reqErr != nil {
		s.writeError(w, reqErr)
		return
	}
	s.writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleCapabilities(w http.ResponseWriter, r *http.Request, subject string) {
	if _, reqErr := s.callStatus(r.Context(), subject); reqErr != nil {
		s.writeError(w, reqErr)
		return
	}
	s.writeJSON(w, http.StatusOK, CapabilitiesPayload())
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request, subject string) {
	payload, reqErr := readJSONObject(w, r)
	if reqErr != nil {
		s.writeError(w, reqErr)
		return
	}
	res, reqErr := s.executeSearch(r.Context(), subject, payload)
	if reqErr != nil {
		s.writeError(w, reqErr)
		return
	}
	s.writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleRead(w http.ResponseWriter, r *http.Request, subject string) {
	payload, reqErr := readJSONObject(w, r)
	if reqErr != nil {
		s.writeError(w, reqErr)
		return
	}
	res, reqErr := s.executeRead(r.Context(), subject, payload)
	if reqErr != nil {
		s.writeError(w, reqErr)
		return
	}
	s.writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleAssistantTools(w http.ResponseWriter, r *http.Request, subject string) {
	if _, reqErr := s.callStatus(r.Context(), subject); reqErr != nil {
		s.writeError(w, reqErr)
		return
	}
	s.writeJSON(w, http.StatusOK, AssistantToolsPayload())
}

func (s *Server) handleAssistantCall(w http.ResponseWriter, r *http.Request, subject string) {
	payload, reqErr := readJSONObject(w, r)
	if reqErr != nil {
		s.writeError(w, reqErr)
		return
	}
	if reqErr := checkAllowedKeys(payload, []string{"tool", "arguments"}); reqErr != nil {
		s.writeError(w, reqErr)
		return
	}
	if reqErr := checkRequiredKeys(payload, []string{"tool", "arguments"}); reqErr != nil {
		s.writeError(w, reqErr)
		return
	}
	tool, ok := parseJSONString(payload["tool"])
	if !ok || tool == "" {
		s.writeError(w, reject(http.StatusBadRequest, "invalid_request", "INVALID_TOOL", "tool must be a non-empty string."))
		return
	}
	if _, allowed := assistantTools[tool]; !allowed {
		s.writeError(w, reject(http.StatusForbidden, "forbidden_operation", "FORBIDDEN_OPERATION",
			fmt.Sprintf("tool '%s' is not permitted in hosted read-only mode.", tool)))
		return
	}
	args, argErr := parseJSONObject(payload["arguments"])
	if argErr != nil {
		s.writeError(w, reject(http.StatusBadRequest, "invalid_request", "INVALID_ARGUMENTS", "arguments must be a JSON object."))
		return
	}
	var result any
	switch tool {
	case "search":
		result, reqErr = s.executeSearch(r.Context(), subject, args)
	case "read":
		result, reqErr = s.executeRead(r.Context(), subject, args)
	default:
		reqErr = reject(http.StatusForbidden, "forbidden_operation", "FORBIDDEN_OPERATION",
			fmt.Sprintf("tool '%s' is not permitted in hosted read-only mode.", tool))
	}
	if reqErr != nil {
		s.writeError(w, reqErr)
		return
	}
	s.writeJSON(w, http.StatusOK, map[string]any{"tool": tool, "result": result})
}

func (s *Server) handleWebhook(rw *responseTracker, r *http.Request) {
	rawBody, reqErr := readBoundedBody(rw, r, MaxWebhookBodyBytes)
	if reqErr != nil {
		s.writeError(rw, reqErr)
		return
	}
	reqCopy := r.Clone(r.Context())
	reqCopy.Body = io.NopCloser(bytes.NewReader(rawBody))
	reqCopy.ContentLength = int64(len(rawBody))

	s.writeSecurityHeaders(rw.Header(), false)
	defer func() {
		if recover() != nil && !rw.wroteHeader {
			s.writeError(rw, reject(http.StatusInternalServerError, "webhook_error", "WEBHOOK_ERROR", "Webhook handler failed."))
		}
	}()
	s.webhook.ServeHTTP(rw, reqCopy)
}
