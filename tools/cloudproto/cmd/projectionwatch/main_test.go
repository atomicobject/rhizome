package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
	"github.com/stretchr/testify/require"
)

const testProjectionConfig = `notes:
  includes: ["notes/**/*.md"]
code: {enabled: false}
noteEmbeddings: {enabled: false}
codeEmbeddings: {enabled: false}
compression: {enabled: false}
runtime: {autostart: false}
`

func TestProjectionBarrier(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("HOME", root)
	require.NoError(t, os.Mkdir(".rhizome", 0700))
	require.NoError(t, os.Mkdir("notes", 0700))
	require.NoError(t, os.WriteFile(".rhizome/config.yml", []byte(testProjectionConfig), 0600))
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

type watcherHarness struct {
	t      *testing.T
	send   *io.PipeWriter
	reader *bufio.Reader
	done   chan error
	closed bool
}

func startWatcherHarness(t *testing.T, ctx context.Context, syncTimeout time.Duration) *watcherHarness {
	t.Helper()
	requests, send := io.Pipe()
	responses, output := io.Pipe()
	done := make(chan error, 1)
	go func() {
		err := runWithTimeout(ctx, requests, output, syncTimeout)
		done <- err
		_ = output.CloseWithError(err)
		_ = requests.CloseWithError(err)
	}()
	h := &watcherHarness{
		t:      t,
		send:   send,
		reader: bufio.NewReader(responses),
		done:   done,
	}
	t.Cleanup(func() {
		if !h.closed {
			_ = h.send.Close()
			<-h.done
		}
	})
	return h
}

func (h *watcherHarness) sync() {
	h.t.Helper()
	_, err := io.WriteString(h.send, "sync\n")
	require.NoError(h.t, err)
	line, err := h.reader.ReadString('\n')
	require.NoError(h.t, err)
	require.Equal(h.t, "ready\n", line)
}

func (h *watcherHarness) closeAndWait() error {
	h.t.Helper()
	h.closed = true
	require.NoError(h.t, h.send.Close())
	return <-h.done
}

func setupProjectionDir(t *testing.T, cfg string) string {
	t.Helper()
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv("HOME", root)
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o700))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "temp"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "config.yml"), []byte(cfg), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "ignore"), []byte("/temp/\n"), 0o600))
	return root
}

func writeProjectionNote(t *testing.T, root, rel string, body []byte) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o700))
	require.NoError(t, os.WriteFile(full, body, 0o600))
}

func manifestEntryFor(rel, id string, body []byte) snapshot.ManifestEntry {
	sum := sha256.Sum256(body)
	return snapshot.ManifestEntry{
		Path:   rel,
		SHA256: hex.EncodeToString(sum[:]),
		ID:     id,
	}
}

func sealAndOpen(t *testing.T, ctx context.Context, root, revision string, manifest []snapshot.ManifestEntry) *snapshot.Reader {
	t.Helper()
	key, ct, err := snapshot.SealProjection(ctx, root, "vault-proj", revision, manifest)
	require.NoError(t, err)
	reader, _, err := snapshot.Open(ctx, "vault-proj", revision, key, ct)
	require.NoError(t, err)
	t.Cleanup(func() { _ = reader.Close() })
	return reader
}

func TestProjectionDirectoryChangeSyncAndSealLifecycle(t *testing.T) {
	root := setupProjectionDir(t, testProjectionConfig)
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()

	idAlpha := "0123456789abcdef0123456789abcdef"
	idBeta := "11111111111111112222222222222222"
	idEmpty := "33333333333333334444444444444444"
	idReborn := "55555555555555556666666666666666"

	alphaV1 := []byte("---\ntitle: Alpha\n---\n\n# Alpha\n\ninitialalpha1111\n")
	betaV1 := []byte("# Beta\n\n## Section\n\nbetauniquemarker\n")
	emptyBody := []byte("")

	writeProjectionNote(t, root, "notes/alpha.md", alphaV1)
	writeProjectionNote(t, root, "notes/sub/beta.md", betaV1)
	writeProjectionNote(t, root, "notes/empty.md", emptyBody)

	h := startWatcherHarness(t, ctx, 0)
	h.sync()

	r1 := sealAndOpen(t, ctx, root, "rev1", []snapshot.ManifestEntry{
		manifestEntryFor("notes/alpha.md", idAlpha, alphaV1),
		manifestEntryFor("notes/sub/beta.md", idBeta, betaV1),
		manifestEntryFor("notes/empty.md", idEmpty, emptyBody),
	})
	hits, err := r1.Search(ctx, "initialalpha1111")
	require.NoError(t, err)
	require.Len(t, hits, 1)
	require.True(t, strings.HasSuffix(hits[0], "_"+idAlpha))
	got, err := r1.Note(hits[0])
	require.NoError(t, err)
	require.Equal(t, alphaV1, got)

	hits, err = r1.Search(ctx, "betauniquemarker")
	require.NoError(t, err)
	require.Len(t, hits, 1)
	require.True(t, strings.HasSuffix(hits[0], "_"+idBeta))

	alphaV2 := []byte("---\ntitle: Alpha\n---\n\n# Alpha\n\nupdatedalpha2222\n")
	require.Equal(t, len(alphaV1), len(alphaV2), "same-size atomic rewrite fixture")
	origInfo, err := os.Stat(filepath.Join(root, "notes/alpha.md"))
	require.NoError(t, err)
	tmpPath := filepath.Join(root, "notes/.alpha.md.tmp")
	require.NoError(t, os.WriteFile(tmpPath, alphaV2, 0o600))
	sameSecond := origInfo.ModTime().Truncate(time.Second).Add(500 * time.Millisecond)
	if sameSecond.Equal(origInfo.ModTime()) {
		sameSecond = origInfo.ModTime().Truncate(time.Second).Add(250 * time.Millisecond)
	}
	require.NoError(t, os.Chtimes(tmpPath, sameSecond, sameSecond))
	require.NoError(t, os.Rename(tmpPath, filepath.Join(root, "notes/alpha.md")))
	h.sync()

	r2 := sealAndOpen(t, ctx, root, "rev2", []snapshot.ManifestEntry{
		manifestEntryFor("notes/alpha.md", idAlpha, alphaV2),
		manifestEntryFor("notes/sub/beta.md", idBeta, betaV1),
		manifestEntryFor("notes/empty.md", idEmpty, emptyBody),
	})
	hits, err = r2.Search(ctx, "initialalpha1111")
	require.NoError(t, err)
	require.Empty(t, hits, "atomic same-size same-second rewrite replaced prior content")
	hits, err = r2.Search(ctx, "updatedalpha2222")
	require.NoError(t, err)
	require.Len(t, hits, 1)

	require.NoError(t, os.MkdirAll(filepath.Join(root, "notes/moved"), 0o700))
	require.NoError(t, os.Rename(filepath.Join(root, "notes/sub/beta.md"), filepath.Join(root, "notes/moved/gamma.md")))
	require.NoError(t, os.Remove(filepath.Join(root, "notes/sub")))
	alphaV3 := []byte("# Alpha Replaced\n\nreplacedalphamarker\n")
	writeProjectionNote(t, root, "notes/replacement.md", alphaV3)
	require.NoError(t, os.Rename(filepath.Join(root, "notes/replacement.md"), filepath.Join(root, "notes/alpha.md")))
	h.sync()

	r3 := sealAndOpen(t, ctx, root, "rev3", []snapshot.ManifestEntry{
		manifestEntryFor("notes/alpha.md", idAlpha, alphaV3),
		manifestEntryFor("notes/moved/gamma.md", idBeta, betaV1),
		manifestEntryFor("notes/empty.md", idEmpty, emptyBody),
	})
	hits, err = r3.Search(ctx, "updatedalpha2222")
	require.NoError(t, err)
	require.Empty(t, hits, "overwrite rename retired prior alpha content")
	hits, err = r3.Search(ctx, "replacedalphamarker")
	require.NoError(t, err)
	require.Len(t, hits, 1)
	hits, err = r3.Search(ctx, "betauniquemarker")
	require.NoError(t, err)
	require.Len(t, hits, 1)
	require.True(t, strings.HasSuffix(hits[0], "_"+idBeta))

	require.NoError(t, os.Remove(filepath.Join(root, "notes/alpha.md")))
	require.NoError(t, os.Remove(filepath.Join(root, "notes/moved/gamma.md")))
	require.NoError(t, os.Remove(filepath.Join(root, "notes/moved")))
	require.NoError(t, os.Remove(filepath.Join(root, "notes/empty.md")))
	h.sync()

	r4 := sealAndOpen(t, ctx, root, "rev4", []snapshot.ManifestEntry{})
	hits, err = r4.Search(ctx, "betauniquemarker")
	require.NoError(t, err)
	require.Empty(t, hits, "deleting all notes produces an empty sealable projection")

	reborn := []byte("# Reborn\n\nrebornnotemarker\n")
	writeProjectionNote(t, root, "notes/reborn.md", reborn)
	h.sync()

	r5 := sealAndOpen(t, ctx, root, "rev5", []snapshot.ManifestEntry{
		manifestEntryFor("notes/reborn.md", idReborn, reborn),
	})
	hits, err = r5.Search(ctx, "rebornnotemarker")
	require.NoError(t, err)
	require.Len(t, hits, 1)
	require.True(t, strings.HasSuffix(hits[0], "_"+idReborn))

	require.NoError(t, h.closeAndWait())
}

func TestProjectionEmptyStartSyncAndSeal(t *testing.T) {
	root := setupProjectionDir(t, testProjectionConfig)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	h := startWatcherHarness(t, ctx, 0)
	h.sync()

	rEmpty := sealAndOpen(t, ctx, root, "rev-empty", []snapshot.ManifestEntry{})
	hits, err := rEmpty.Search(ctx, "anything")
	require.NoError(t, err)
	require.Empty(t, hits)

	idFirst := "aaaaaaaaaaaaaaaabbbbbbbbbbbbbbbb"
	first := []byte("# First\n\nfirstafterempty\n")
	writeProjectionNote(t, root, "notes/first.md", first)
	h.sync()

	rOne := sealAndOpen(t, ctx, root, "rev-one", []snapshot.ManifestEntry{
		manifestEntryFor("notes/first.md", idFirst, first),
	})
	hits, err = rOne.Search(ctx, "firstafterempty")
	require.NoError(t, err)
	require.Len(t, hits, 1)

	require.NoError(t, h.closeAndWait())
}

func TestProjectionLiveIncrementalWatchWithoutSync(t *testing.T) {
	root := setupProjectionDir(t, testProjectionConfig)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	idA := "1234567890abcdef1234567890abcdef"
	idB := "fedcba0987654321fedcba0987654321"
	writeProjectionNote(t, root, "notes/a.md", []byte("# Initial\n\nlivebeforemarker\n"))

	h := startWatcherHarness(t, ctx, 0)
	h.sync()

	db, err := sql.Open("sqlite3", "file:"+filepath.Join(root, ".rhizome", "db.sqlite")+"?mode=ro")
	require.NoError(t, err)
	defer db.Close()

	updatedA := []byte("# Updated\n\nliveaftermarker\n")
	addedB := []byte("# Added\n\nliveaddedmarker\n")
	writeProjectionNote(t, root, "notes/a.md", updatedA)
	writeProjectionNote(t, root, "notes/b.md", addedB)

	require.Eventually(t, func() bool {
		var afterHits, addedHits, beforeHits int
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM intel_fts WHERE intel_fts MATCH ?", "liveaftermarker").Scan(&afterHits); err != nil {
			return false
		}
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM intel_fts WHERE intel_fts MATCH ?", "liveaddedmarker").Scan(&addedHits); err != nil {
			return false
		}
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM intel_fts WHERE intel_fts MATCH ?", "livebeforemarker").Scan(&beforeHits); err != nil {
			return false
		}
		return afterHits == 1 && addedHits == 1 && beforeHits == 0
	}, 8*time.Second, 50*time.Millisecond, "watchhub did not incrementally index filesystem edits before sync")

	h.sync()
	r := sealAndOpen(t, ctx, root, "rev-live", []snapshot.ManifestEntry{
		manifestEntryFor("notes/a.md", idA, updatedA),
		manifestEntryFor("notes/b.md", idB, addedB),
	})
	hits, err := r.Search(ctx, "liveaddedmarker")
	require.NoError(t, err)
	require.Len(t, hits, 1)

	require.NoError(t, h.closeAndWait())
}

func TestProjectionRestartReconcilesOfflineChangesAndStaleLock(t *testing.T) {
	root := setupProjectionDir(t, testProjectionConfig)
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()

	idKeep := "10101010101010101010101010101010"
	idEdit := "20202020202020202020202020202020"
	idDrop := "30303030303030303030303030303030"
	idOffline := "40404040404040404040404040404040"

	keepBody := []byte("# Keep\n\nkeepsteady\n")
	editV1 := []byte("# Edit\n\neditbeforestop\n")
	dropBody := []byte("# Drop\n\ndropwhilestopped\n")
	writeProjectionNote(t, root, "notes/keep.md", keepBody)
	writeProjectionNote(t, root, "notes/edit.md", editV1)
	writeProjectionNote(t, root, "notes/drop.md", dropBody)

	h1 := startWatcherHarness(t, ctx, 0)
	h1.sync()
	_ = sealAndOpen(t, ctx, root, "rev-before-restart", []snapshot.ManifestEntry{
		manifestEntryFor("notes/keep.md", idKeep, keepBody),
		manifestEntryFor("notes/edit.md", idEdit, editV1),
		manifestEntryFor("notes/drop.md", idDrop, dropBody),
	})
	require.NoError(t, h1.closeAndWait())
	lockPath := filepath.Join(root, ".rhizome", runtimeLockFilename)
	_, statErr := os.Stat(lockPath)
	require.ErrorIs(t, statErr, os.ErrNotExist)

	runtimeID, err := indexlock.RuntimeIdentity()
	require.NoError(t, err)
	staleLock, err := json.Marshal(indexlock.LockData{
		PID:     99999999,
		Started: time.Now().UTC().Format(time.RFC3339Nano),
		Runtime: runtimeID,
		Role:    "runtime/election",
		Path:    lockPath,
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(lockPath, staleLock, 0o600))

	editV2 := []byte("# Edit\n\neditafterrestart\n")
	offlineBody := []byte("# Offline\n\nofflinecreatedmarker\n")
	writeProjectionNote(t, root, "notes/edit.md", editV2)
	require.NoError(t, os.Remove(filepath.Join(root, "notes/drop.md")))
	require.NoError(t, os.Rename(filepath.Join(root, "notes/keep.md"), filepath.Join(root, "notes/kept.md")))
	writeProjectionNote(t, root, "notes/offline.md", offlineBody)

	h2 := startWatcherHarness(t, ctx, 0)
	h2.sync()
	r2 := sealAndOpen(t, ctx, root, "rev-after-restart", []snapshot.ManifestEntry{
		manifestEntryFor("notes/kept.md", idKeep, keepBody),
		manifestEntryFor("notes/edit.md", idEdit, editV2),
		manifestEntryFor("notes/offline.md", idOffline, offlineBody),
	})
	hits, err := r2.Search(ctx, "dropwhilestopped")
	require.NoError(t, err)
	require.Empty(t, hits, "offline delete reconciled on restart")
	hits, err = r2.Search(ctx, "editafterrestart")
	require.NoError(t, err)
	require.Len(t, hits, 1)
	hits, err = r2.Search(ctx, "offlinecreatedmarker")
	require.NoError(t, err)
	require.Len(t, hits, 1)

	require.NoError(t, h2.closeAndWait())
}

func TestProjectionSingleOwnerElection(t *testing.T) {
	root := setupProjectionDir(t, testProjectionConfig)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	writeProjectionNote(t, root, "notes/a.md", []byte("# Single\n\nsingleownermarker\n"))
	h1 := startWatcherHarness(t, ctx, 0)
	h1.sync()

	var out strings.Builder
	err := run(ctx, strings.NewReader("sync\n"), &out)
	require.ErrorIs(t, err, errNotRuntimeOwner)
	require.Empty(t, out.String())

	h1.sync()
	require.NoError(t, h1.closeAndWait())

	h2 := startWatcherHarness(t, ctx, 0)
	h2.sync()
	require.NoError(t, h2.closeAndWait())
}

func TestProjectionTimeoutsAndUnknownCommand(t *testing.T) {
	t.Run("sync timeout while index lock is held", func(t *testing.T) {
		root := setupProjectionDir(t, testProjectionConfig)
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()

		writeProjectionNote(t, root, "notes/a.md", []byte("# Lock\n\nfirstlockmarker\n"))
		h := startWatcherHarness(t, ctx, 250*time.Millisecond)
		h.sync()

		lease, acquired, err := indexlock.TryAcquireLease(root, indexlock.AcquireOptions{Role: "test/blocker"})
		require.NoError(t, err)
		require.True(t, acquired)
		defer func() { _ = lease.Release() }()

		writeProjectionNote(t, root, "notes/a.md", []byte("# Lock\n\nblockedlockmarker\n"))
		start := time.Now()
		_, err = io.WriteString(h.send, "sync\n")
		require.NoError(t, err)

		runErr := <-h.done
		h.closed = true
		require.ErrorIs(t, runErr, context.DeadlineExceeded)
		require.Less(t, time.Since(start), 5*time.Second)
		_, statErr := os.Stat(filepath.Join(root, ".rhizome", runtimeLockFilename))
		require.ErrorIs(t, statErr, os.ErrNotExist)
	})

	t.Run("parent context cancel stops blocked sync", func(t *testing.T) {
		root := setupProjectionDir(t, testProjectionConfig)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()

		writeProjectionNote(t, root, "notes/a.md", []byte("# Cancel\n\ncancelmarker\n"))
		h := startWatcherHarness(t, ctx, 10*time.Second)
		h.sync()

		lease, acquired, err := indexlock.TryAcquireLease(root, indexlock.AcquireOptions{Role: "test/blocker"})
		require.NoError(t, err)
		require.True(t, acquired)
		defer func() { _ = lease.Release() }()

		writeProjectionNote(t, root, "notes/a.md", []byte("# Cancel\n\ncancelafter\n"))
		_, err = io.WriteString(h.send, "sync\n")
		require.NoError(t, err)
		time.Sleep(100 * time.Millisecond)
		cancel()

		runErr := <-h.done
		h.closed = true
		require.ErrorIs(t, runErr, context.Canceled)
	})

	t.Run("unknown command fails cleanly", func(t *testing.T) {
		setupProjectionDir(t, testProjectionConfig)
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()

		var out strings.Builder
		err := run(ctx, strings.NewReader("status\n"), &out)
		require.Error(t, err)
		require.Empty(t, out.String())
	})
}

func TestProjectionNoEmbeddingsOrActions(t *testing.T) {
	var embedRequests atomic.Int64
	embedServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		embedRequests.Add(1)
		http.Error(w, "embeddings must not be called", http.StatusInternalServerError)
	}))
	defer embedServer.Close()

	cfg := fmt.Sprintf(`notes:
  includes: ["notes/**/*.md"]
code: {enabled: false}
noteEmbeddings:
  enabled: true
  provider: ollama
  endpoint: %q
  model: nomic-embed-text
codeEmbeddings:
  enabled: true
  provider: ollama
  endpoint: %q
  model: nomic-embed-text
compression: {enabled: false}
runtime: {autostart: false}
`, embedServer.URL, embedServer.URL)

	root := setupProjectionDir(t, cfg)
	canaryPath := filepath.Join(root, "action-ran.txt")
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome", "actions"), 0o700))
	actionDoc := fmt.Sprintf("---\nname: canary\ntrigger: on_change\ncommand: touch %s\n---\n", canaryPath)
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "actions", "canary.md"), []byte(actionDoc), 0o600))

	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	idDoc := "abababababababababababababababab"
	docV1 := []byte("# Safe\n\nnoembedmarker1\n")
	writeProjectionNote(t, root, "notes/doc.md", docV1)

	h := startWatcherHarness(t, ctx, 0)
	h.sync()

	docV2 := []byte("# Safe\n\nnoembedmarker2\n")
	writeProjectionNote(t, root, "notes/doc.md", docV2)
	h.sync()

	r := sealAndOpen(t, ctx, root, "rev-safe", []snapshot.ManifestEntry{
		manifestEntryFor("notes/doc.md", idDoc, docV2),
	})
	hits, err := r.Search(ctx, "noembedmarker2")
	require.NoError(t, err)
	require.Len(t, hits, 1)

	require.NoError(t, h.closeAndWait())
	require.Zero(t, embedRequests.Load(), "projectionwatch must never call embedding providers")
	_, canaryErr := os.Stat(canaryPath)
	require.ErrorIs(t, canaryErr, os.ErrNotExist, "projectionwatch must never execute actions")

	db, err := sql.Open("sqlite3", "file:"+filepath.Join(root, ".rhizome", "db.sqlite")+"?mode=ro")
	require.NoError(t, err)
	defer db.Close()
	var embTables int
	require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE type='table' AND name LIKE 'emb_%'").Scan(&embTables))
	require.Zero(t, embTables, "projectionwatch must not create embedding tables")
}

func TestProjectionIgnoreRuleRetiresExcludedNote(t *testing.T) {
	root := setupProjectionDir(t, testProjectionConfig)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	writeProjectionNote(t, root, "notes/keep.md", []byte("# Keep\n\nignorekeepmarker\n"))
	writeProjectionNote(t, root, "notes/drop.md", []byte("# Drop\n\nignoredropmarker\n"))

	h := startWatcherHarness(t, ctx, 0)
	h.sync()

	db, err := sql.Open("sqlite3", "file:"+filepath.Join(root, ".rhizome", "db.sqlite")+"?mode=ro")
	require.NoError(t, err)
	defer db.Close()

	hits := func(query string) int {
		t.Helper()
		var n int
		require.NoError(t, db.QueryRowContext(ctx, "SELECT count(*) FROM intel_fts WHERE intel_fts MATCH ?", query).Scan(&n))
		return n
	}
	require.Equal(t, 1, hits("ignorekeepmarker"))
	require.Equal(t, 1, hits("ignoredropmarker"))

	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "ignore"), []byte("/temp/\nnotes/drop.md\n"), 0o600))
	h.sync()

	require.Equal(t, 1, hits("ignorekeepmarker"))
	require.Zero(t, hits("ignoredropmarker"), "newly ignored note must be retired on immediate sync")

	require.NoError(t, h.closeAndWait())
}
