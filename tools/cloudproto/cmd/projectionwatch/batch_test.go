package main

import (
	"context"
	"database/sql"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
	"github.com/stretchr/testify/require"
)

func TestProjectionHoldsLiveIndexDuringPublisherBatch(t *testing.T) {
	root := setupProjectionDir(t, testProjectionConfig)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	before := []byte("before edit\n")
	after := []byte("after edit\n")
	moved := []byte("move between directories\n")
	writeProjectionNote(t, root, "notes/old.md", moved)
	writeProjectionNote(t, root, "notes/file.md", before)
	h := startWatcherHarness(t, ctx, 0)
	h.sync()
	db, err := sql.Open("sqlite3", "file:"+filepath.Join(root, ".rhizome", "db.sqlite")+"?mode=ro")
	require.NoError(t, err)
	defer db.Close()

	h.begin()
	require.NoError(t, os.Mkdir("notes/sub", 0o700))
	require.NoError(t, os.Rename("notes/old.md", "notes/sub/new.md"))
	// The rename wakes full discovery. Even if the second write arrives
	// several debounce periods later the first revision must remain intact.
	require.Never(t, func() bool {
		var n int
		err := db.QueryRowContext(ctx, "SELECT count(*) FROM intel_doc_sections WHERE path='notes/old.md'").Scan(&n)
		return err != nil || n != 1
	}, 4*defaultWatchDebounce, 25*time.Millisecond)
	writeProjectionNote(t, root, "notes/file.md", after)
	h.sync()
	sealAndOpen(t, ctx, root, "rev-batch", []snapshot.ManifestEntry{
		manifestEntryFor("notes/sub/new.md", "1234567890abcdef1234567890abcdef", moved),
		manifestEntryFor("notes/file.md", "fedcba0987654321fedcba0987654321", after),
	})

	// An interrupted publisher closes the pipe without syncing. Shutdown
	// must cancel a paused loop without trying to publish the partial tree.
	h.begin()
	require.NoError(t, os.Remove("notes/file.md"))
	require.NoError(t, h.closeAndWait())
	var indexed string
	require.NoError(t, db.QueryRowContext(ctx, "SELECT content FROM intel_doc_sections WHERE path='notes/file.md'").Scan(&indexed))
	require.Equal(t, string(after), indexed)
}

func (h *watcherHarness) begin() {
	t := h.t
	t.Helper()
	_, err := io.WriteString(h.send, "begin\n")
	require.NoError(t, err)
	line, err := h.reader.ReadString('\n')
	require.NoError(t, err)
	require.Equal(t, "paused\n", line)
}
