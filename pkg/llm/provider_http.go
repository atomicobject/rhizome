package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
)

type httpClient interface {
	Do(*http.Request) (*http.Response, error)
}

func defaultHTTPClient() httpClient {
	return &http.Client{
		// No timeout here - let the context control cancellation.
		// Setting a client timeout can interfere with context cancellation
		// and cause requests to hang longer than expected.
	}
}

func openProviderResponse(ctx context.Context, client httpClient, method, url string, headers map[string]string, body any, stream bool) (io.ReadCloser, error) {
	var reader io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(payload)
	}
	request, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return nil, err
	}
	for k, v := range headers {
		request.Header.Set(k, v)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if stream {
		request.Header.Set("Accept", "text/event-stream")
	}
	resp, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return resp.Body, nil
	}
	defer resp.Body.Close()
	message, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(string(message))
	if trimmed == "" {
		trimmed = resp.Status
	}
	return nil, fmt.Errorf("provider request failed: %s", trimmed)
}

func doJSON(ctx context.Context, client httpClient, method, url string, headers map[string]string, body any, out any) error {
	response, err := openProviderResponse(ctx, client, method, url, headers, body, false)
	if err != nil {
		return err
	}
	defer response.Close()
	payload, err := io.ReadAll(response)
	if err != nil || out == nil {
		return err
	}
	return json.Unmarshal(payload, out)
}

func doSSE(ctx context.Context, client httpClient, method, url string, headers map[string]string, body any, onEvent func(string, []byte) error) error {
	response, err := openProviderResponse(ctx, client, method, url, headers, body, true)
	if err != nil {
		return err
	}
	defer response.Close()

	scanner := bufio.NewScanner(response)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	eventName := ""
	var dataLines []string
	flush := func() error {
		if len(dataLines) == 0 {
			eventName = ""
			return nil
		}
		data := strings.Join(dataLines, "\n")
		dataLines = nil
		name := eventName
		eventName = ""
		if strings.TrimSpace(data) == "[DONE]" {
			return nil
		}
		return onEvent(name, []byte(data))
	}
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if err := flush(); err != nil {
				return err
			}
			continue
		}
		switch {
		case strings.HasPrefix(line, "event:"):
			eventName = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			dataLines = append(dataLines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	return flush()
}
