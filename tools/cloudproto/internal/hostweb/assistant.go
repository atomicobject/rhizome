package hostweb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

type SyntheticAssistant struct {
	baseURL      string
	sessionToken string
	client       *http.Client
}

func NewSyntheticAssistant(baseURL, sessionToken string) (*SyntheticAssistant, error) {
	u, err := url.Parse(baseURL)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || u.Port() == "" {
		return nil, errors.New("baseURL must be http://127.0.0.1:<port>")
	}
	return &SyntheticAssistant{
		baseURL:      fmt.Sprintf("http://127.0.0.1:%s", u.Port()),
		sessionToken: sessionToken,
		client:       &http.Client{Timeout: 5 * time.Second},
	}, nil
}

func (a *SyntheticAssistant) request(ctx context.Context, method, path string, body any, extraHeaders map[string]string) (int, map[string]any, error) {
	var bodyReader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		bodyReader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.baseURL+path, bodyReader)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Cookie", fmt.Sprintf("%s=%s", SessionCookieName, a.sessionToken))
	req.Header.Set("Origin", a.baseURL)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range extraHeaders {
		req.Header.Set(k, v)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, MaxNoteBytes+64*1024))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	parsed := map[string]any{}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &parsed)
	}
	return resp.StatusCode, parsed, nil
}

func (a *SyntheticAssistant) DiscoverTools(ctx context.Context) (int, map[string]any, error) {
	return a.request(ctx, http.MethodGet, "/assistant/tools", nil, nil)
}

func (a *SyntheticAssistant) CallTool(ctx context.Context, tool string, arguments, extraPayload map[string]any, extraHeaders map[string]string) (int, map[string]any, error) {
	payload := map[string]any{"tool": tool, "arguments": arguments}
	for k, v := range extraPayload {
		payload[k] = v
	}
	return a.request(ctx, http.MethodPost, "/assistant/call", payload, extraHeaders)
}

func (a *SyntheticAssistant) Search(ctx context.Context, generation int64, query string) (int, map[string]any, error) {
	return a.CallTool(ctx, "search", map[string]any{"generation": generation, "query": query}, nil, nil)
}

func (a *SyntheticAssistant) Read(ctx context.Context, generation int64, handle string) (int, map[string]any, error) {
	return a.CallTool(ctx, "read", map[string]any{"generation": generation, "handle": handle}, nil, nil)
}
