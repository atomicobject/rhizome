package publisher

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func manifestMap(entries []hosted.Entry) map[string]hosted.Entry {
	out := make(map[string]hosted.Entry, len(entries))
	for _, e := range entries {
		out[e.Path] = e
	}
	return out
}

func manifestPaths(entries []hosted.Entry) []string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Path
	}
	return out
}

func uniqueIDs(entries []hosted.Entry) int {
	seen := make(map[string]struct{}, len(entries))
	for _, e := range entries {
		seen[e.ID] = struct{}{}
	}
	return len(seen)
}

func TestCleanFastForwardIncrementalProjectionAndPersistentWatcher(t *testing.T) {
	t.Parallel()
	requirePOSIX(t)
	ctx := context.Background()
	h := newHarness(t)

	c1 := h.commitFiles(map[string][]byte{
		"alpha.md":          []byte("# Alpha\n\nfirstmarker orchard\n"),
		"sub/beta.md":       []byte("# Beta\n\nworldmarker\n"),
		"vendor/ignored.md": []byte("# Vendor\n\nvendorcanary\n"),
		"CONTEXT.md":        []byte("# System Context\n\ncontextcanary\n"),
	})

	p, err := New(h.root, h.origin, h.branch, sharedArtifactsDir, "vault-alpha")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer func() { _ = p.Close() }()

	if st, err := p.Status(ctx); err != nil || st != StatusClean {
		t.Fatalf("initial status = (%q, %v), want clean", st, err)
	}
	if p.WatcherPID() != 0 {
		t.Fatalf("WatcherPID before first Build = %d, want 0", p.WatcherPID())
	}

	cfgBefore, err := os.ReadFile(filepath.Join(p.ProjectionDir(), ".rhizome", "config.yml"))
	if err != nil {
		t.Fatalf("read projection config: %v", err)
	}

	snap1, err := p.Build(ctx, c1, nil)
	if err != nil {
		t.Fatalf("Build c1: %v", err)
	}
	pid1 := p.WatcherPID()
	if pid1 <= 0 {
		t.Fatalf("WatcherPID after Build c1 = %d, want > 0", pid1)
	}
	if got := manifestPaths(snap1.Manifest); !reflect.DeepEqual(got, []string{"notes/alpha.md", "notes/sub/beta.md"}) {
		t.Fatalf("c1 manifest paths = %v", got)
	}
	if uniqueIDs(snap1.Manifest) != 2 {
		t.Fatalf("c1 unique IDs = %d, want 2", uniqueIDs(snap1.Manifest))
	}
	for _, entry := range snap1.Manifest {
		if !isValidSHA256Hex(entry.SHA256) || !isValidNoteIDHex(entry.ID) {
			t.Fatalf("invalid manifest entry: %+v", entry)
		}
		diskBytes, readErr := os.ReadFile(filepath.Join(p.ProjectionDir(), filepath.FromSlash(entry.Path)))
		if readErr != nil {
			t.Fatalf("read projected note %s: %v", entry.Path, readErr)
		}
		sum := sha256.Sum256(diskBytes)
		if hex.EncodeToString(sum[:]) != entry.SHA256 {
			t.Fatalf("sha256 mismatch for %s", entry.Path)
		}
	}

	err = filepath.WalkDir(h.root, func(_ string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.Name() == "note_ids.json" {
			t.Fatalf("unexpected legacy note_ids.json persisted under root")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk root: %v", err)
	}

	r1 := openSnapshotForTest(t, "vault-alpha", snap1)
	if hits := searchSnapshotForTest(t, r1, "firstmarker"); len(hits) != 1 {
		t.Fatalf("c1 search firstmarker hits = %v, want 1", hits)
	} else if body := readSnapshotForTest(t, r1, hits[0]); !bytes.Equal(body, []byte("# Alpha\n\nfirstmarker orchard\n")) {
		t.Fatalf("c1 alpha body mismatch: %q", body)
	}
	if hits := searchSnapshotForTest(t, r1, "vendorcanary"); len(hits) != 0 {
		t.Fatalf("infrastructure vendor note leaked into index: %v", hits)
	}
	if hits := searchSnapshotForTest(t, r1, "contextcanary"); len(hits) != 0 {
		t.Fatalf("CONTEXT.md leaked into index: %v", hits)
	}

	alphaPath := filepath.Join(p.ProjectionDir(), "notes", "alpha.md")
	inoBefore, mtimeBefore := statInodeAndMtime(t, alphaPath)
	time.Sleep(20 * time.Millisecond)

	c2 := h.commitFiles(map[string][]byte{
		"sub/beta.md": []byte("# Beta v2\n\nupdatedmarker\n"),
		"gamma.md":    []byte("# Gamma\n\ngammamarker\n"),
	})
	if anc, err := p.Ancestor(ctx, c1, c2); err != nil || !anc {
		t.Fatalf("Ancestor(c1, c2) = (%v, %v), want true", anc, err)
	}
	if anc, err := p.Ancestor(ctx, c2, c1); err != nil || anc {
		t.Fatalf("Ancestor(c2, c1) = (%v, %v), want false", anc, err)
	}

	snap2, err := p.Build(ctx, c2, snap1.Manifest)
	if err != nil {
		t.Fatalf("Build c2: %v", err)
	}
	if got := p.WatcherPID(); got != pid1 {
		t.Fatalf("projectionwatch restarted across builds: pid1=%d pid2=%d", pid1, got)
	}
	if obs, err := p.Observe(ctx); err != nil || obs.Head != c2 || obs.Status != StatusClean {
		t.Fatalf("post-c2 observe = (%+v, %v), want head=%s clean", obs, err, c2)
	}
	if got, err := os.ReadFile(filepath.Join(p.Tree(), "gamma.md")); err != nil || string(got) != "# Gamma\n\ngammamarker\n" {
		t.Fatalf("working tree missing gamma.md: %q, %v", got, err)
	}

	inoAfter, mtimeAfter := statInodeAndMtime(t, alphaPath)
	if inoAfter != inoBefore || mtimeAfter != mtimeBefore {
		t.Fatalf("unchanged alpha.md was rewritten: ino %d->%d mtime %d->%d", inoBefore, inoAfter, mtimeBefore, mtimeAfter)
	}

	m1 := manifestMap(snap1.Manifest)
	m2 := manifestMap(snap2.Manifest)
	if m2["notes/alpha.md"].ID != m1["notes/alpha.md"].ID {
		t.Fatalf("alpha stable ID changed")
	}
	if m2["notes/sub/beta.md"].ID != m1["notes/sub/beta.md"].ID {
		t.Fatalf("modified beta stable ID changed")
	}
	if m2["notes/sub/beta.md"].SHA256 == m1["notes/sub/beta.md"].SHA256 {
		t.Fatalf("modified beta sha256 did not update")
	}
	if m2["notes/gamma.md"].ID == m1["notes/alpha.md"].ID || m2["notes/gamma.md"].ID == m1["notes/sub/beta.md"].ID {
		t.Fatalf("new gamma reused existing ID")
	}

	r2 := openSnapshotForTest(t, "vault-alpha", snap2)
	if body := readSnapshotForTest(t, r2, "s_"+m2["notes/sub/beta.md"].ID); string(body) != "# Beta v2\n\nupdatedmarker\n" {
		t.Fatalf("stable handle read mismatch: %q", body)
	}
	if hits := searchSnapshotForTest(t, r2, "worldmarker"); len(hits) != 0 {
		t.Fatalf("stale term remained after update: %v", hits)
	}
	if hits := searchSnapshotForTest(t, r2, "updatedmarker"); len(hits) != 1 {
		t.Fatalf("updated term missing: %v", hits)
	}

	if cfgAfter, err := os.ReadFile(filepath.Join(p.ProjectionDir(), ".rhizome", "config.yml")); err != nil || !bytes.Equal(cfgAfter, cfgBefore) {
		t.Fatalf("projection config mutated")
	}

	c3 := h.commitFiles(map[string][]byte{
		"alpha.md":    nil,
		"sub/beta.md": nil,
		"gamma.md":    nil,
	})
	snap3, err := p.Build(ctx, c3, snap2.Manifest)
	if err != nil {
		t.Fatalf("Build empty c3: %v", err)
	}
	if got := p.WatcherPID(); got != pid1 {
		t.Fatalf("projectionwatch restarted on empty vault build: pid1=%d pid3=%d", pid1, got)
	}
	if len(snap3.Manifest) != 0 {
		t.Fatalf("empty vault manifest = %v, want empty", snap3.Manifest)
	}
	if entries, err := os.ReadDir(filepath.Join(p.ProjectionDir(), "notes")); err != nil || len(entries) != 0 {
		t.Fatalf("projection/notes not empty after deleting all notes: %v, %v", entries, err)
	}
	r3 := openSnapshotForTest(t, "vault-alpha", snap3)
	if hits := searchSnapshotForTest(t, r3, "firstmarker"); len(hits) != 0 {
		t.Fatalf("empty snapshot still returned search hits: %v", hits)
	}

	if err := p.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if p.WatcherPID() != 0 {
		t.Fatalf("WatcherPID after Close = %d, want 0", p.WatcherPID())
	}
	if err := p.Close(); err != nil {
		t.Fatalf("second Close not idempotent: %v", err)
	}
	if _, err := os.Stat(p.Tree()); err != nil {
		t.Fatalf("Close deleted working tree: %v", err)
	}
	if _, err := p.Build(ctx, c3, nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("Build after Close = %v, want ErrClosed", err)
	}
}

func TestWatcherRecoversAfterUnexpectedProcessExit(t *testing.T) {
	t.Parallel()
	requirePOSIX(t)
	ctx := context.Background()
	h := newHarness(t)
	c1 := h.commitFiles(map[string][]byte{"a.md": []byte("# A\n\none\n")})
	p := h.newPublisher()

	snap1, err := p.Build(ctx, c1, nil)
	if err != nil {
		t.Fatalf("Build c1: %v", err)
	}
	pid1 := p.WatcherPID()
	if pid1 <= 0 {
		t.Fatalf("expected active watcher pid, got %d", pid1)
	}
	proc, err := os.FindProcess(pid1)
	if err != nil {
		t.Fatalf("FindProcess: %v", err)
	}
	if err := proc.Kill(); err != nil {
		t.Fatalf("Kill watcher: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for p.WatcherPID() != 0 && time.Now().Before(deadline) {
		time.Sleep(15 * time.Millisecond)
	}
	if p.WatcherPID() != 0 {
		t.Fatalf("dead watcher still reported pid %d", p.WatcherPID())
	}

	c2 := h.commitFiles(map[string][]byte{"a.md": []byte("# A\n\ntwo\n")})
	snap2, err := p.Build(ctx, c2, snap1.Manifest)
	if err != nil {
		t.Fatalf("Build after watcher death: %v", err)
	}
	pid2 := p.WatcherPID()
	if pid2 <= 0 || pid2 == pid1 {
		t.Fatalf("expected fresh watcher pid after crash, pid1=%d pid2=%d", pid1, pid2)
	}
	r2 := openSnapshotForTest(t, "vault-alpha", snap2)
	if hits := searchSnapshotForTest(t, r2, "two"); len(hits) != 1 {
		t.Fatalf("search after watcher restart = %v, want 1", hits)
	}
}

func TestUnbornOriginAndFileDirReplacement(t *testing.T) {
	t.Parallel()
	requirePOSIX(t)
	ctx := context.Background()
	h := newHarness(t)
	p := h.newPublisher()

	obs, err := p.Observe(ctx)
	if err != nil || obs.Head != "" || obs.OriginHead != "" || obs.Status != StatusClean {
		t.Fatalf("unborn observe = (%+v, %v), want empty clean", obs, err)
	}

	c1 := h.commitFiles(map[string][]byte{"topic.md": []byte("single file\n")})
	snap1, err := p.Build(ctx, c1, nil)
	if err != nil {
		t.Fatalf("Build c1: %v", err)
	}
	pid1 := p.WatcherPID()
	if got := manifestPaths(snap1.Manifest); !reflect.DeepEqual(got, []string{"notes/topic.md"}) {
		t.Fatalf("c1 paths = %v", got)
	}

	h.commitFiles(map[string][]byte{"topic.md": nil})
	c3 := h.commitFiles(map[string][]byte{"topic.md/child.md": []byte("nested\n")})
	snap3, err := p.Build(ctx, c3, snap1.Manifest)
	if err != nil {
		t.Fatalf("Build file->dir c3: %v", err)
	}
	if p.WatcherPID() != pid1 {
		t.Fatalf("watcher restarted on file->dir replacement: pid1=%d got=%d", pid1, p.WatcherPID())
	}
	if got := manifestPaths(snap3.Manifest); !reflect.DeepEqual(got, []string{"notes/topic.md/child.md"}) {
		t.Fatalf("c3 paths = %v", got)
	}
	r3 := openSnapshotForTest(t, "vault-alpha", snap3)
	if hits := searchSnapshotForTest(t, r3, "nested"); len(hits) != 1 {
		t.Fatalf("c3 search nested hits = %v, want 1", hits)
	}

	h.commitFiles(map[string][]byte{"topic.md/child.md": nil})
	c5 := h.commitFiles(map[string][]byte{"topic.md": []byte("back to file\n")})
	snap5, err := p.Build(ctx, c5, snap3.Manifest)
	if err != nil {
		t.Fatalf("Build dir->file c5: %v", err)
	}
	if p.WatcherPID() != pid1 {
		t.Fatalf("watcher restarted on dir->file replacement: pid1=%d got=%d", pid1, p.WatcherPID())
	}
	if got := manifestPaths(snap5.Manifest); !reflect.DeepEqual(got, []string{"notes/topic.md"}) {
		t.Fatalf("c5 paths = %v", got)
	}
	r5 := openSnapshotForTest(t, "vault-alpha", snap5)
	if hits := searchSnapshotForTest(t, r5, "back"); len(hits) != 1 {
		t.Fatalf("c5 search back hits = %v, want 1", hits)
	}
	if anc, err := p.Ancestor(ctx, c1, c5); err != nil || !anc {
		t.Fatalf("Ancestor(c1, c5) = (%v, %v), want true", anc, err)
	}
}

func TestStableIDsRenamesAmbiguityFailedCandidatesAndManifestValidation(t *testing.T) {
	t.Parallel()
	requirePOSIX(t)
	ctx := context.Background()
	h := newHarness(t)

	var longBuf strings.Builder
	for i := range 30 {
		fmt.Fprintf(&longBuf, "Line %d: unique architectural detail %d\n", i, i*17)
	}
	longBody := longBuf.String()

	var baseBuf strings.Builder
	for i := range 25 {
		fmt.Fprintf(&baseBuf, "Paragraph %d: shared content block %d\n", i, i)
	}
	baseBody := baseBuf.String()

	c1 := h.commitFiles(map[string][]byte{
		"keep.md":              []byte("# Keep\nunchanged\n"),
		"deleted_then_back.md": []byte("# Ephemeral\noriginal body\n"),
		"exact.md":             []byte("# Exact Rename\nidentical content\n"),
		"edited.md":            []byte(longBody),
		"split.md":             []byte("# Split Source\nsame content\n"),
		"merge1.md":            []byte("# Merge Source\nidentical pair\n"),
		"merge2.md":            []byte("# Merge Source\nidentical pair\n"),
		"swap1.md":             []byte("# Swap Pair\ntwin text\n"),
		"swap2.md":             []byte("# Swap Pair\ntwin text\n"),
		"sim_src.md":           []byte(baseBody),
		"near1.md":             []byte(baseBody + "tail one\n"),
		"near2.md":             []byte(baseBody + "tail two\n"),
		"empty1.md":            []byte(""),
		"empty2.md":            []byte(""),
		"ephemeral.md":         []byte("# Will Delete\n"),
	})

	p := h.newPublisher()
	snap1, err := p.Build(ctx, c1, nil)
	if err != nil {
		t.Fatalf("Build c1: %v", err)
	}
	m1 := manifestMap(snap1.Manifest)
	if uniqueIDs(snap1.Manifest) != len(snap1.Manifest) {
		t.Fatalf("duplicate IDs in c1")
	}

	keepPath := filepath.Join(p.ProjectionDir(), "notes", "keep.md")
	keepIno, keepMtime := statInodeAndMtime(t, keepPath)
	time.Sleep(20 * time.Millisecond)

	cFailed := h.commitFiles(map[string][]byte{
		"deleted_then_back.md": nil,
		"exact.md":             nil,
		"edited.md":            nil,
		"candidate_only.md":    []byte("# Never Committed\n"),
	})
	snapFailed, err := p.Build(ctx, cFailed, snap1.Manifest)
	if err != nil {
		t.Fatalf("Build failed candidate: %v", err)
	}
	mFailed := manifestMap(snapFailed.Manifest)
	if _, err := os.Stat(filepath.Join(p.ProjectionDir(), "notes", "edited.md")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected edited.md removed from projection after cFailed")
	}

	if err := p.Close(); err != nil {
		t.Fatalf("Close before restart: %v", err)
	}
	p = h.newPublisher()

	editedV2 := strings.Replace(longBody, "Line 5: unique architectural detail 85", "Line 5: minor edit", 1)
	c2 := h.commitFiles(map[string][]byte{
		"deleted_then_back.md": []byte("# Ephemeral\nrestored after failed delete\n"),
		"moved/exact.md":       []byte("# Exact Rename\nidentical content\n"),
		"moved/edited.md":      []byte(editedV2),
		"split.md":             nil,
		"split_a.md":           []byte("# Split Source\nsame content\n"),
		"split_b.md":           []byte("# Split Source\nsame content\n"),
		"merge1.md":            nil,
		"merge2.md":            nil,
		"merged.md":            []byte("# Merge Source\nidentical pair\n"),
		"swap1.md":             nil,
		"swap2.md":             nil,
		"moved_swap1.md":       []byte("# Swap Pair\ntwin text\n"),
		"moved_swap2.md":       []byte("# Swap Pair\ntwin text\n"),
		"sim_src.md":           nil,
		"dst1.md":              []byte(baseBody + "variant A\n"),
		"dst2.md":              []byte(baseBody + "variant B\n"),
		"near1.md":             nil,
		"near2.md":             nil,
		"combined.md":          []byte(baseBody + "tail combined\n"),
		"empty1.md":            nil,
		"empty_moved.md":       []byte(""),
		"ephemeral.md":         nil,
	})

	snap2, err := p.Build(ctx, c2, snap1.Manifest)
	if err != nil {
		t.Fatalf("Build c2 against last-committed m1: %v", err)
	}
	m2 := manifestMap(snap2.Manifest)

	keepIno2, keepMtime2 := statInodeAndMtime(t, keepPath)
	if keepIno2 != keepIno || keepMtime2 != keepMtime {
		t.Fatalf("keep.md inode/mtime changed across failed candidate and restart")
	}
	if m2["notes/keep.md"].ID != m1["notes/keep.md"].ID {
		t.Fatalf("keep.md ID changed")
	}
	if m2["notes/deleted_then_back.md"].ID != m1["notes/deleted_then_back.md"].ID {
		t.Fatalf("restored note lost last-committed ID")
	}
	if m2["notes/moved/exact.md"].ID != m1["notes/exact.md"].ID {
		t.Fatalf("exact rename lost stable ID")
	}
	if m2["notes/moved/edited.md"].ID != m1["notes/edited.md"].ID {
		t.Fatalf("edited rename after deleted projection failed to recover stable ID from history")
	}
	if m2["notes/candidate_only.md"].ID == mFailed["notes/candidate_only.md"].ID {
		t.Fatalf("uncommitted candidate_only.md ID leaked into committed build")
	}

	if m2["notes/split_a.md"].ID == m1["notes/split.md"].ID || m2["notes/split_b.md"].ID == m1["notes/split.md"].ID {
		t.Fatalf("1->2 exact split reused source ID")
	}
	if m2["notes/merged.md"].ID == m1["notes/merge1.md"].ID || m2["notes/merged.md"].ID == m1["notes/merge2.md"].ID {
		t.Fatalf("2->1 exact merge reused source ID")
	}
	if m2["notes/moved_swap1.md"].ID == m1["notes/swap1.md"].ID || m2["notes/moved_swap1.md"].ID == m1["notes/swap2.md"].ID ||
		m2["notes/moved_swap2.md"].ID == m1["notes/swap1.md"].ID || m2["notes/moved_swap2.md"].ID == m1["notes/swap2.md"].ID {
		t.Fatalf("2->2 identical swap reused source ID")
	}
	if m2["notes/dst1.md"].ID == m1["notes/sim_src.md"].ID || m2["notes/dst2.md"].ID == m1["notes/sim_src.md"].ID {
		t.Fatalf("ambiguous similarity split reused source ID")
	}
	if m2["notes/combined.md"].ID == m1["notes/near1.md"].ID || m2["notes/combined.md"].ID == m1["notes/near2.md"].ID {
		t.Fatalf("ambiguous similarity merge reused source ID")
	}
	if m2["notes/empty_moved.md"].ID == m1["notes/empty1.md"].ID {
		t.Fatalf("ambiguous empty file move reused ID when multiple empty files existed")
	}
	if uniqueIDs(snap2.Manifest) != len(snap2.Manifest) {
		t.Fatalf("duplicate IDs in c2 manifest")
	}

	c3 := h.commitFiles(map[string][]byte{"ephemeral.md": []byte("# Will Delete\n")})
	snap3, err := p.Build(ctx, c3, snap2.Manifest)
	if err != nil {
		t.Fatalf("Build c3: %v", err)
	}
	if manifestMap(snap3.Manifest)["notes/ephemeral.md"].ID == m1["notes/ephemeral.md"].ID {
		t.Fatalf("re-added deleted note reused prior ID")
	}

	freshRoot := filepath.Join(t.TempDir(), "fresh-pub")
	freshPub, err := New(freshRoot, h.origin, h.branch, sharedArtifactsDir, "vault-alpha")
	if err != nil {
		t.Fatalf("fresh New: %v", err)
	}
	defer func() { _ = freshPub.Close() }()
	snapFresh, err := freshPub.Build(ctx, c2, snap1.Manifest)
	if err != nil {
		t.Fatalf("fresh Build c2 with m1: %v", err)
	}
	mFresh := manifestMap(snapFresh.Manifest)
	for _, k := range []string{"notes/keep.md", "notes/deleted_then_back.md", "notes/moved/exact.md", "notes/moved/edited.md"} {
		if mFresh[k].ID != m2[k].ID {
			t.Fatalf("fresh publisher ID mismatch for %s: got %s want %s", k, mFresh[k].ID, m2[k].ID)
		}
	}

	badManifests := [][]hosted.Entry{
		{{Path: "wrong/prefix.md", SHA256: strings.Repeat("a", 64), ID: strings.Repeat("1", 32)}},
		{{Path: "notes/../escape.md", SHA256: strings.Repeat("a", 64), ID: strings.Repeat("1", 32)}},
		{{Path: "notes/ok.md", SHA256: "bad", ID: strings.Repeat("1", 32)}},
		{{Path: "notes/ok.md", SHA256: strings.Repeat("a", 64), ID: "bad"}},
		{
			{Path: "notes/ok.md", SHA256: strings.Repeat("a", 64), ID: strings.Repeat("1", 32)},
			{Path: "notes/ok.md", SHA256: strings.Repeat("b", 64), ID: strings.Repeat("2", 32)},
		},
		{
			{Path: "notes/a.md", SHA256: strings.Repeat("a", 64), ID: strings.Repeat("1", 32)},
			{Path: "notes/b.md", SHA256: strings.Repeat("b", 64), ID: strings.Repeat("1", 32)},
		},
	}
	for i, bad := range badManifests {
		if _, err := p.Build(ctx, c3, bad); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("bad manifest #%d = %v, want ErrInvalidInput", i, err)
		}
	}
}

func TestMultiBatchCatFileAndInodePreservation(t *testing.T) {
	t.Parallel()
	requirePOSIX(t)
	ctx := context.Background()
	h := newHarness(t)

	for i := range 550 {
		target := filepath.Join(h.pusher, fmt.Sprintf("d%d", i/100), fmt.Sprintf("n%04d.md", i))
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, fmt.Appendf(nil, "# Note %d\nbody %d\n", i, i), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	runGitRepo(t, h.pusher, nil, true, "add", ".")
	runGitRepo(t, h.pusher, nil, true, "commit", "-q", "-m", "bulk 550")
	out, _ := runGitRepo(t, h.pusher, nil, true, "rev-parse", "HEAD")
	c1 := strings.TrimSpace(string(out))
	runGitRepo(t, h.pusher, nil, true, "push", "-q", "origin", "main")

	p := h.newPublisher()
	snap1, err := p.Build(ctx, c1, nil)
	if err != nil {
		t.Fatalf("Build 550 notes: %v", err)
	}
	if len(snap1.Manifest) != 550 || uniqueIDs(snap1.Manifest) != 550 {
		t.Fatalf("unexpected c1 manifest count=%d unique=%d", len(snap1.Manifest), uniqueIDs(snap1.Manifest))
	}
	pid1 := p.WatcherPID()
	m1 := manifestMap(snap1.Manifest)

	type fileStat struct {
		ino   uint64
		mtime int64
	}
	beforeStats := make(map[string]fileStat, len(m1))
	for pathKey := range m1 {
		ino, mtime := statInodeAndMtime(t, filepath.Join(p.ProjectionDir(), filepath.FromSlash(pathKey)))
		beforeStats[pathKey] = fileStat{ino: ino, mtime: mtime}
	}
	time.Sleep(20 * time.Millisecond)

	c2 := h.commitFiles(map[string][]byte{
		"d0/n0001.md": []byte("# Note 1\nbody 1 updated\n"),
		"d0/n0002.md": nil,
		"d0/n0003.md": nil,
		"renamed.md":  []byte("# Note 3\nbody 3\n"),
		"n9999.md":    []byte("# Note 9999\nbrand new\n"),
	})

	snap2, err := p.Build(ctx, c2, snap1.Manifest)
	if err != nil {
		t.Fatalf("Build c2: %v", err)
	}
	if p.WatcherPID() != pid1 {
		t.Fatalf("watcher restarted on incremental 550-note update")
	}
	if len(snap2.Manifest) != 550 {
		t.Fatalf("c2 manifest len = %d, want 550", len(snap2.Manifest))
	}
	m2 := manifestMap(snap2.Manifest)
	if m2["notes/d0/n0001.md"].ID != m1["notes/d0/n0001.md"].ID {
		t.Fatalf("updated note lost ID")
	}
	if m2["notes/renamed.md"].ID != m1["notes/d0/n0003.md"].ID {
		t.Fatalf("renamed note lost ID")
	}
	if _, exists := m2["notes/d0/n0002.md"]; exists {
		t.Fatalf("deleted note remained in manifest")
	}

	changed := []string{"notes/d0/n0001.md", "notes/d0/n0002.md", "notes/d0/n0003.md"}
	unchangedChecked := 0
	for pathKey, before := range beforeStats {
		if slices.Contains(changed, pathKey) {
			continue
		}
		ino, mtime := statInodeAndMtime(t, filepath.Join(p.ProjectionDir(), filepath.FromSlash(pathKey)))
		if ino != before.ino || mtime != before.mtime {
			t.Fatalf("unchanged note %s was rewritten", pathKey)
		}
		if m2[pathKey].ID != m1[pathKey].ID {
			t.Fatalf("unchanged note %s changed ID", pathKey)
		}
		unchangedChecked++
	}
	if unchangedChecked != 547 {
		t.Fatalf("unchangedChecked = %d, want 547", unchangedChecked)
	}
}
