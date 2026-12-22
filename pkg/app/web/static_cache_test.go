package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"
)

// A page load refetches every script it already holds unless the content-hashed
// files say they never change. Everything else must be asked for again.
func TestOnlyContentHashedAssetsAreImmutable(t *testing.T) {
	s := &Server{mux: http.NewServeMux(), assets: fstest.MapFS{
		"index.html":                       {Data: []byte("shell")},
		"favicon.svg":                      {Data: []byte("<svg/>")},
		"fonts/inter-var-latin.woff2":      {Data: []byte("font")},
		"assets/index-AbCd1234.js":         {Data: []byte("// app")},
		"assets/sub/chunk-AbCd1234.js":     {Data: []byte("// chunk")},
		"assets-elsewhere/app-AbCd1234.js": {Data: []byte("// not Vite's")},
	}}
	s.registerRoutes()
	get := func(target string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		return rec
	}

	rec := get("/assets/index-AbCd1234.js")
	require.Equal(t, http.StatusOK, rec.Code)
	require.Equal(t, "// app", rec.Body.String())
	require.Equal(t, "public, max-age=31536000, immutable", rec.Header().Get("Cache-Control"))

	for _, target := range []string{
		"/", "/index.html", "/notes", "/favicon.svg", "/fonts/inter-var-latin.woff2",
		"/assets/missing-AbCd1234.js", "/assets", "/assets/sub", "/assets-elsewhere/app-AbCd1234.js",
	} {
		require.Empty(t, get(target).Header().Get("Cache-Control"), target)
	}

	// Errors for a file that exists must not outlive the request either.
	for header, value := range map[string]string{"If-Match": `"stale"`, "Range": "bytes=99-"} {
		req := httptest.NewRequest(http.MethodGet, "/assets/index-AbCd1234.js", nil)
		req.Header.Set(header, value)
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)
		require.GreaterOrEqual(t, rec.Code, 400, header)
		require.Empty(t, rec.Header().Get("Cache-Control"), header)
	}
}
