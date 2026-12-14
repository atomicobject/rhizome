package web

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/atomicobject/rhizome/pkg/diagnostics"
	"github.com/stretchr/testify/require"
)

func TestMissingDocumentNavigationGetsReadableNotFoundPage(t *testing.T) {
	root := t.TempDir()
	recorder, err := diagnostics.Open(root, diagnostics.Options{Level: slog.LevelError})
	require.NoError(t, err)
	s := &Server{
		mux:         http.NewServeMux(),
		diagnostics: recorder,
		assets: fstest.MapFS{
			"index.html":    {Data: []byte("<!doctype html>app shell")},
			"assets/app.js": {Data: []byte("// app")},
		},
	}
	s.registerRoutes()
	handler := s.observeRequest(s.mux)
	get := func(target, accept string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("Accept", accept)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	const browser = "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"

	rec := get("/sources/example.md", browser)
	require.Equal(t, http.StatusNotFound, rec.Code)
	require.Equal(t, "text/html; charset=utf-8", rec.Header().Get("Content-Type"))
	require.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
	body := rec.Body.String()
	require.Contains(t, body, `<html lang="en"`)
	require.Contains(t, body, `<h1`)
	require.Contains(t, body, `href="/notes"`)
	require.Contains(t, body, "404")
	require.NotContains(t, body, "<script")
	require.NotContains(t, body, "example.md", "the requested path is never reflected")

	// Asset, fetch and API misses keep their existing bodies.
	rec = get("/assets/missing.js", "*/*")
	require.Equal(t, http.StatusNotFound, rec.Code)
	require.Empty(t, rec.Body.String())
	rec = get("/api/v1/missing", browser)
	require.Equal(t, http.StatusNotFound, rec.Code)
	require.Contains(t, rec.Header().Get("Content-Type"), "application/json")

	// Present files and SPA routes are unchanged.
	rec = get("/assets/app.js", browser)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "// app", rec.Body.String())
	rec = get("/notes/issues", browser)
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "<!doctype html>app shell", rec.Body.String())

	require.NoError(t, recorder.Close())
	events, err := diagnostics.ReadEvents(root, diagnostics.Filter{})
	require.NoError(t, err)
	var finished *diagnostics.Event
	for i := range events.Events {
		event := &events.Events[i]
		if event.Name == "http.request.finished" && event.OperationID != "" && strings.Contains(body, event.OperationID) {
			finished = event
			break
		}
	}
	require.NotNil(t, finished, "the miss is logged as an http.request.finished event")
	require.Equal(t, "/", finished.Attributes["route"])
	require.Equal(t, float64(http.StatusNotFound), finished.Attributes["http_status"])
}
