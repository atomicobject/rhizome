package main

import (
	"bufio"
	"context"
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestProjectionBarrier(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("HOME", root)
	require.NoError(t, os.Mkdir(".rhizome", 0700))
	require.NoError(t, os.Mkdir("notes", 0700))
	require.NoError(t, os.WriteFile(".rhizome/config.yml", []byte(`notes:
  includes: ["notes/**/*.md"]
code: {enabled: false}
noteEmbeddings: {enabled: false}
codeEmbeddings: {enabled: false}
compression: {enabled: false}
runtime: {autostart: false}
`), 0600))
	require.NoError(t, os.WriteFile("notes/a.md", []byte("# Before\n\nfirstmarker\n"), 0600))
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	requests, send := io.Pipe()
	responses, output := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := run(ctx, requests, output)
		done <- err
		_ = output.CloseWithError(err)
		_ = requests.CloseWithError(err)
	}()
	defer send.Close()
	reader := bufio.NewReader(responses)
	sync := func() {
		t.Helper()
		_, err := io.WriteString(send, "sync\n")
		require.NoError(t, err)
		line, err := reader.ReadString('\n')
		require.NoError(t, err)
		require.Equal(t, "ready\n", line)
	}
	sync()
	db, err := sql.Open("sqlite3", "file:"+filepath.Join(root, ".rhizome", "db.sqlite")+"?mode=ro")
	require.NoError(t, err)
	defer db.Close()
	hits := func(query string) int {
		t.Helper()
		var n int
		require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM intel_fts WHERE intel_fts MATCH ?", query).Scan(&n))
		return n
	}
	require.Equal(t, 1, hits("firstmarker"))
	require.NoError(t, os.WriteFile("notes/b.md", []byte("# After\n\nsecondmarker\n"), 0600))
	require.NoError(t, os.Rename("notes/b.md", "notes/a.md"))
	sync()
	require.Zero(t, hits("firstmarker"))
	require.Equal(t, 1, hits("secondmarker"))
	require.NoError(t, os.Remove("notes/a.md"))
	sync()
	require.Zero(t, hits("secondmarker"))
	require.NoError(t, send.Close())
	require.NoError(t, <-done)
}
