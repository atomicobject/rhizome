package web

import (
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/pkg/app/agentchat"
	"github.com/stretchr/testify/require"
)

func TestAgentAttachments(t *testing.T) {
	vault := t.TempDir()
	service, err := agentchat.NewService(t.Context(), vault, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, service.Close()) })
	server := &Server{cfg: Config{VaultPath: vault}, agentService: service, mux: http.NewServeMux()}
	server.registerRoutes()
	upload := func(name string, body io.Reader, status int) []byte {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "http://localhost/api/agent/attachments?name="+url.QueryEscape(name), body)
		req.RemoteAddr = "127.0.0.1:1234"
		w := httptest.NewRecorder()
		server.Handler().ServeHTTP(w, req)
		require.Equal(t, status, w.Code, w.Body.String())
		if status != http.StatusOK {
			var failure ErrorResponse
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &failure))
			require.NotEmpty(t, failure.Error)
		}
		return w.Body.Bytes()
	}
	const name = "Pilot & review.pdf"
	const content = "binary\x00\xff"
	var saved struct {
		Name string
		Size int
		Path string
	}
	require.NoError(t, json.Unmarshal(upload(name, strings.NewReader(content), http.StatusOK), &saved))
	require.Equal(t, name, saved.Name)
	require.Equal(t, len(content), saved.Size)
	require.Regexp(t, `^\.rhizome/agent/attachments/[^/]+/Pilot & review\.pdf$`, saved.Path)
	file := filepath.Join(vault, saved.Path)
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	require.Equal(t, content, string(data))
	dir := filepath.Dir(file)
	store := filepath.Dir(dir)
	// Windows reports every mode as 0777 and ignores a directory's read-only bit.
	unix := runtime.GOOS != "windows"
	if unix {
		for path, mode := range map[string]os.FileMode{store: 0o700, dir: 0o700, file: 0o600} {
			info, err := os.Stat(path)
			require.NoError(t, err)
			require.Equal(t, mode, info.Mode().Perm())
		}
	}

	for _, bad := range []string{"", " ", ".", "..", "a/b", "/file", `a\b`, "a\x00b", strings.Repeat("é", 128), "\xff"} {
		upload(bad, nil, http.StatusBadRequest)
	}
	upload(name, io.LimitReader(rand.Reader, (50<<20)+1), http.StatusRequestEntityTooLarge)
	if unix {
		require.NoError(t, os.Chmod(vault, 0o555))
		t.Cleanup(func() { require.NoError(t, os.Chmod(vault, 0o700)) })
		upload(name, strings.NewReader("new content"), http.StatusForbidden)
	}
	entries, err := os.ReadDir(store)
	require.NoError(t, err)
	require.Len(t, entries, 1, "failed uploads leave no partial files or directories")
}
