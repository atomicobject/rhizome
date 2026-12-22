package llm

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type geminiRecorder struct {
	requests []*http.Request
	body     string
	err      error
}

func (g *geminiRecorder) Do(request *http.Request) (*http.Response, error) {
	g.requests = append(g.requests, request)
	if g.err != nil {
		// Go's client wraps transport failures in *url.Error, which quotes the URL.
		return nil, &url.Error{Op: request.Method, URL: request.URL.String(), Err: g.err}
	}
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(g.body))}, nil
}

func TestGeminiSendsKeyInHeaderNeverURL(t *testing.T) {
	const key = "secret-gemini-key"
	request := Request{Model: "gemini-flash", Messages: []Message{{Role: "user", Content: "hi"}}}

	complete := &geminiRecorder{body: `{"candidates":[{"content":{"parts":[{"text":"ok"}]}}]}`}
	_, err := (&GeminiProvider{apiKey: key, client: complete}).Complete(context.Background(), request)
	require.NoError(t, err)

	stream := &geminiRecorder{body: "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"ok\"}]}}]}\n\n"}
	_, err = (&GeminiProvider{apiKey: key, client: stream}).StreamComplete(context.Background(), request, StreamCallbacks{})
	require.NoError(t, err)

	failed := &geminiRecorder{err: errors.New("connection refused")}
	_, err = (&GeminiProvider{apiKey: key, client: failed}).Complete(context.Background(), request)
	require.Error(t, err)
	require.NotContains(t, err.Error(), key)

	for _, sent := range []*http.Request{complete.requests[0], stream.requests[0], failed.requests[0]} {
		require.Equal(t, key, sent.Header.Get("x-goog-api-key"))
		require.NotContains(t, sent.URL.String(), key)
	}
	require.Equal(t, "/v1beta/models/gemini-flash:generateContent", complete.requests[0].URL.Path)
	require.Equal(t, "alt=sse", stream.requests[0].URL.RawQuery)
}
