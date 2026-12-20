package publisher

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPreservationMatrixOverlappingUnrelatedRewriteAndRestart(t *testing.T) {
	t.Parallel()
	requirePOSIX(t)
	cases := []struct {
		scenario       string
		expectedStatus string
	}{
		{"unstaged", StatusDirty},
		{"staged", StatusDirty},
		{"untracked", StatusDirty},
		{"hidden_untracked", StatusDirty},
		{"ignored_collision", StatusDirty},
		{"local_commit", StatusDiverged},
		{"unmerged", StatusDirty},
		{"assume_unchanged_flag_only", StatusDirty},
		{"assume_unchanged_modified", StatusDirty},
		{"skip_worktree", StatusDirty},
		{"hidden_same_size_same_mtime", StatusDirty},
	}

	for _, tc := range cases {
		t.Run(tc.scenario, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			h := newHarness(t)
			c1 := h.commitFiles(map[string][]byte{
				".gitignore": []byte("draft.md\n*.local\n"),
				"shared.md":  []byte("AAAA\n"),
				"other.md":   []byte("original other\n"),
			})
			p := h.newPublisher()
			snap1, err := p.Build(ctx, c1, nil)
			if err != nil {
				t.Fatalf("Build c1: %v", err)
			}
			if st, err := p.Status(ctx); err != nil || st != StatusClean {
				t.Fatalf("baseline status = (%q, %v), want clean", st, err)
			}

			switch tc.scenario {
			case "unstaged":
				if err := os.WriteFile(filepath.Join(p.Tree(), "shared.md"), []byte("LOCAL UNSTAGED\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "staged":
				if err := os.WriteFile(filepath.Join(p.Tree(), "shared.md"), []byte("LOCAL STAGED\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				runGitRepo(t, p.Tree(), nil, true, "add", "shared.md")
			case "untracked":
				if err := os.WriteFile(filepath.Join(p.Tree(), "scratch.md"), []byte("UNTRACKED NOTE\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "hidden_untracked":
				if err := os.WriteFile(filepath.Join(p.Tree(), ".secret-draft.md"), []byte("HIDDEN DRAFT\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "ignored_collision":
				if err := os.WriteFile(filepath.Join(p.Tree(), "draft.md"), []byte("LOCAL IGNORED DRAFT\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "local_commit":
				if err := os.WriteFile(filepath.Join(p.Tree(), "shared.md"), []byte("LOCAL COMMITTED\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				runGitRepo(t, p.Tree(), nil, true, "add", "shared.md")
				runGitRepo(t, p.Tree(), nil, true, "commit", "-q", "-m", "local work")
			case "unmerged":
				blobOut, _ := runGitRepo(t, p.Tree(), nil, true, "rev-parse", "HEAD:shared.md")
				oid := strings.TrimSpace(string(blobOut))
				input := fmt.Sprintf("100644 %s 1\tshared.md\n100644 %s 2\tshared.md\n", oid, oid)
				runGitRepo(t, p.Tree(), []byte(input), true, "update-index", "--index-info")
			case "assume_unchanged_flag_only":
				runGitRepo(t, p.Tree(), nil, true, "update-index", "--assume-unchanged", "shared.md")
			case "assume_unchanged_modified":
				runGitRepo(t, p.Tree(), nil, true, "update-index", "--assume-unchanged", "shared.md")
				if err := os.WriteFile(filepath.Join(p.Tree(), "shared.md"), []byte("HIDDEN ASSUME EDIT\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "skip_worktree":
				runGitRepo(t, p.Tree(), nil, true, "update-index", "--skip-worktree", "shared.md")
				if err := os.WriteFile(filepath.Join(p.Tree(), "shared.md"), []byte("SKIP WORKTREE EDIT\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			case "hidden_same_size_same_mtime":
				target := filepath.Join(p.Tree(), "shared.md")
				info, err := os.Stat(target)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(target, []byte("ZZZZ\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(target, info.ModTime(), info.ModTime()); err != nil {
					t.Fatal(err)
				}
			}

			if st, err := p.Status(ctx); err != nil || st != tc.expectedStatus {
				t.Fatalf("status = (%q, %v), want %q", st, err, tc.expectedStatus)
			}
			before := snapshotWorkingTree(t, p.Tree())

			c2 := h.commitFiles(map[string][]byte{"unrelated.md": []byte("upstream unrelated\n")})
			res2, err := p.Sync(ctx, c2)
			if err != nil || res2.Updated {
				t.Fatalf("unrelated Sync = (%+v, %v), want updated=false", res2, err)
			}
			assertTreeUnchanged(t, p.Tree(), before)

			snap2, err := p.Build(ctx, c2, snap1.Manifest)
			if err != nil {
				t.Fatalf("Build c2: %v", err)
			}
			assertTreeUnchanged(t, p.Tree(), before)
			if _, ok := manifestMap(snap2.Manifest)["notes/unrelated.md"]; !ok {
				t.Fatalf("unrelated.md missing from projection manifest")
			}
			if got, err := os.ReadFile(filepath.Join(p.ProjectionDir(), "notes", "shared.md")); err != nil || string(got) != "AAAA\n" {
				t.Fatalf("local edit leaked into projection: %q, %v", got, err)
			}
			if _, err := os.Stat(filepath.Join(p.ProjectionDir(), "notes", "scratch.md")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("untracked scratch.md leaked into projection")
			}
			if _, err := os.Stat(filepath.Join(p.ProjectionDir(), "notes", "draft.md")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("ignored draft.md leaked into projection")
			}

			c3 := h.commitFiles(map[string][]byte{
				"shared.md":  []byte("UPSTREAM OVERLAP\n"),
				"draft.md":   []byte("UPSTREAM DRAFT\n"),
				"scratch.md": []byte("UPSTREAM SCRATCH\n"),
			}, commitOpts{forceAdd: true})
			snap3, err := p.Build(ctx, c3, snap2.Manifest)
			if err != nil {
				t.Fatalf("Build overlapping c3: %v", err)
			}
			assertTreeUnchanged(t, p.Tree(), before)
			if got, err := os.ReadFile(filepath.Join(p.ProjectionDir(), "notes", "shared.md")); err != nil || string(got) != "UPSTREAM OVERLAP\n" {
				t.Fatalf("projection did not advance to c3: %q", got)
			}
			if len(snap3.Manifest) < 4 {
				t.Fatalf("expected >= 4 notes in c3 manifest, got %d", len(snap3.Manifest))
			}

			c4 := h.rewriteBranch(map[string][]byte{"rewritten.md": []byte("new lineage\n")})
			snap4, err := p.Build(ctx, c4, nil)
			if err != nil {
				t.Fatalf("Build rewrite c4: %v", err)
			}
			assertTreeUnchanged(t, p.Tree(), before)
			if got := manifestPaths(snap4.Manifest); !slices.Equal(got, []string{"notes/rewritten.md"}) {
				t.Fatalf("rewrite manifest paths = %v", got)
			}

			if err := p.Close(); err != nil {
				t.Fatalf("Close before restart: %v", err)
			}
			p2 := h.newPublisher()
			assertTreeUnchanged(t, p2.Tree(), before)
			if st, err := p2.Status(ctx); err != nil || (st != StatusDirty && st != StatusDiverged) {
				t.Fatalf("post-restart status = (%q, %v), want dirty or diverged", st, err)
			}
			snap4After, err := p2.Build(ctx, c4, snap4.Manifest)
			if err != nil {
				t.Fatalf("post-restart Build c4: %v", err)
			}
			assertTreeUnchanged(t, p2.Tree(), before)
			if got := manifestPaths(snap4After.Manifest); !slices.Equal(got, []string{"notes/rewritten.md"}) {
				t.Fatalf("post-restart manifest paths = %v", got)
			}
		})
	}
}

func TestCRLFConversionGitattributesAndAutocrlf(t *testing.T) {
	t.Parallel()
	requirePOSIX(t)
	ctx := context.Background()

	h := newHarness(t)
	c1 := h.commitFiles(map[string][]byte{
		".gitattributes": []byte("*.md text eol=crlf\n"),
		"note.md":        []byte("line1\nline2\n"),
	})
	p := h.newPublisher()
	if got, err := os.ReadFile(filepath.Join(p.Tree(), "note.md")); err != nil || !bytes.Equal(got, []byte("line1\r\nline2\r\n")) {
		t.Fatalf("working tree note.md = %q, want CRLF", got)
	}
	if st, err := p.Status(ctx); err != nil || st != StatusClean {
		t.Fatalf("initial CRLF status = (%q, %v), want clean", st, err)
	}

	snap1, err := p.Build(ctx, c1, nil)
	if err != nil {
		t.Fatalf("Build c1: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(p.ProjectionDir(), "notes", "note.md")); err != nil || !bytes.Equal(got, []byte("line1\nline2\n")) {
		t.Fatalf("projection note.md = %q, want raw LF blob", got)
	}

	c2 := h.commitFiles(map[string][]byte{"note.md": []byte("line1\nline2\nline3\n")})
	snap2, err := p.Build(ctx, c2, snap1.Manifest)
	if err != nil {
		t.Fatalf("Build c2: %v", err)
	}
	if obs, err := p.Observe(ctx); err != nil || obs.Head != c2 || obs.Status != StatusClean {
		t.Fatalf("post-c2 observe = (%+v, %v), want head=%s clean", obs, err, c2)
	}
	if got, err := os.ReadFile(filepath.Join(p.Tree(), "note.md")); err != nil || !bytes.Equal(got, []byte("line1\r\nline2\r\nline3\r\n")) {
		t.Fatalf("fast-forwarded tree note.md = %q, want CRLF", got)
	}

	notePath := filepath.Join(p.Tree(), "note.md")
	info, err := os.Stat(notePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(notePath, []byte("line1\nline2\nline3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(notePath, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if st, err := p.Status(ctx); err != nil || st != StatusDirty {
		t.Fatalf("CRLF->LF flip status = (%q, %v), want dirty", st, err)
	}
	before := snapshotWorkingTree(t, p.Tree())

	c3 := h.commitFiles(map[string][]byte{"note.md": []byte("upstream\nchange\n")})
	if _, err := p.Build(ctx, c3, snap2.Manifest); err != nil {
		t.Fatalf("Build c3: %v", err)
	}
	assertTreeUnchanged(t, p.Tree(), before)
	if got, err := os.ReadFile(filepath.Join(p.ProjectionDir(), "notes", "note.md")); err != nil || !bytes.Equal(got, []byte("upstream\nchange\n")) {
		t.Fatalf("projection c3 = %q, want raw upstream LF", got)
	}

	h2 := newHarness(t)
	h2.commitFiles(map[string][]byte{"doc.md": []byte("hello\nworld\n")})
	p2 := h2.newPublisher()
	runGitRepo(t, p2.Tree(), nil, true, "config", "core.autocrlf", "true")
	if err := os.WriteFile(filepath.Join(p2.Tree(), "doc.md"), []byte("hello\r\nworld\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if st, err := p2.Status(ctx); err != nil || st != StatusDirty {
		t.Fatalf("autocrlf=true LF->CRLF edit status = (%q, %v), want dirty", st, err)
	}
	before2 := snapshotWorkingTree(t, p2.Tree())
	cB2 := h2.commitFiles(map[string][]byte{"doc.md": []byte("updated\nworld\n")})
	if _, err := p2.Build(ctx, cB2, nil); err != nil {
		t.Fatalf("Build cB2: %v", err)
	}
	assertTreeUnchanged(t, p2.Tree(), before2)
}

func TestWR08GitattributesInterruptedMergeAndMissingBaseline(t *testing.T) {
	t.Parallel()
	requirePOSIX(t)
	ctx := context.Background()

	h := newHarness(t)
	h.commitFiles(map[string][]byte{
		".gitattributes": []byte("*.md text eol=crlf\n"),
		"note.md":        []byte("line1\nline2\n"),
	})
	p := h.newPublisher()

	c2 := h.commitFiles(map[string][]byte{"note.md": []byte("line1\nline2\nline3\n")})
	p.saveBaselineHook = func(string, map[string]string) error {
		return errors.New("simulated crash before baseline save")
	}
	if _, err := p.Sync(ctx, c2); err == nil || !strings.Contains(err.Error(), "simulated crash") {
		t.Fatalf("Sync with simulated crash = %v, want crash error", err)
	}
	p.saveBaselineHook = nil

	notePath := filepath.Join(p.Tree(), "note.md")
	// With text eol=crlf, Git normalizes both versions to the same blob.
	// This hides a real byte change without relying on filesystem timestamp precision.
	localBytes := []byte("line1\nline2\nline3\n")
	if original, err := os.ReadFile(notePath); err != nil || !bytes.Equal(original, []byte("line1\r\nline2\r\nline3\r\n")) {
		t.Fatalf("expected CRLF checkout before editing, got %q (%v)", original, err)
	}
	if err := os.WriteFile(notePath, localBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	runGitRepo(t, p.Tree(), nil, true, "add", "--renormalize", "--", "note.md")
	if rawStatus, _ := runGitRepo(t, p.Tree(), nil, true, "status", "--porcelain=v2", "-z"); len(rawStatus) != 0 {
		t.Fatalf("expected Git to normalize the EOL edit, got %q", rawStatus)
	}

	obs, err := p.Observe(ctx)
	if err != nil || obs.Status != StatusDirty || !slices.Contains(obs.Reasons, "baseline_mismatch") {
		t.Fatalf("interrupted merge observe = (%+v, %v), want dirty baseline_mismatch", obs, err)
	}
	before := snapshotWorkingTree(t, p.Tree())

	c3 := h.commitFiles(map[string][]byte{"note.md": []byte("upstream\nv3\n")})
	res3, err := p.Sync(ctx, c3)
	if err != nil || res3.Updated || res3.Reason != "baseline_mismatch" {
		t.Fatalf("Sync with baseline_mismatch = (%+v, %v), want refused", res3, err)
	}
	assertTreeUnchanged(t, p.Tree(), before)

	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	p = h.newPublisher()
	if st, err := p.Status(ctx); err != nil || st != StatusDirty {
		t.Fatalf("post-restart WR-08 status = (%q, %v), want dirty", st, err)
	}
	if _, err := p.Build(ctx, c3, nil); err != nil {
		t.Fatalf("Build c3 with dirty CRLF tree: %v", err)
	}
	assertTreeUnchanged(t, p.Tree(), before)

	retained, err := p.Recover(ctx, "")
	if err != nil {
		t.Fatalf("Recover: %v", err)
	}
	assertTreeUnchanged(t, retained, before)
	if got, err := os.ReadFile(filepath.Join(retained, "note.md")); err != nil || !bytes.Equal(got, localBytes) {
		t.Fatalf("retained note.md mismatch: %q", got)
	}
	if st, err := p.Status(ctx); err != nil || st != StatusClean {
		t.Fatalf("post-recover status = (%q, %v), want clean", st, err)
	}

	if err := os.WriteFile(notePath, []byte("upstream\nv3\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGitRepo(t, p.Tree(), nil, true, "add", "note.md")
	if err := os.Remove(p.baselinePath); err != nil {
		t.Fatal(err)
	}
	obsMissing, err := p.Observe(ctx)
	if err != nil || obsMissing.Status != StatusDirty || !slices.Contains(obsMissing.Reasons, "baseline_missing") {
		t.Fatalf("missing baseline observe = (%+v, %v), want dirty baseline_missing", obsMissing, err)
	}
	beforeMissing := snapshotWorkingTree(t, p.Tree())

	c4 := h.commitFiles(map[string][]byte{"note.md": []byte("after\nrecovery\n")})
	if res4, err := p.Sync(ctx, c4); err != nil || res4.Updated || res4.Reason != "baseline_missing" {
		t.Fatalf("Sync with baseline_missing = (%+v, %v), want refused", res4, err)
	}
	assertTreeUnchanged(t, p.Tree(), beforeMissing)

	retained2, err := p.Recover(ctx, "")
	if err != nil {
		t.Fatalf("second Recover: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(retained2, "note.md")); err != nil || !bytes.Equal(got, []byte("upstream\nv3\n")) {
		t.Fatalf("retained2 note.md = %q", got)
	}
	c5 := h.commitFiles(map[string][]byte{"note.md": []byte("final\nclean\n")})
	if res5, err := p.Sync(ctx, c5); err != nil || !res5.Updated || res5.Status != StatusClean {
		t.Fatalf("post-recovery Sync c5 = (%+v, %v), want updated clean", res5, err)
	}

	hNested := newHarness(t)
	hNested.commitFiles(map[string][]byte{
		".gitignore":         []byte("draft.md\n"),
		"sub/.gitattributes": []byte("*.md text eol=crlf\n"),
		"sub/note.md":        []byte("alpha\nbeta\n"),
	})
	pNested := hNested.newPublisher()
	if err := os.Remove(pNested.baselinePath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pNested.Tree(), "draft.md"), []byte("LOCAL IGNORED\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	beforeNested := snapshotWorkingTree(t, pNested.Tree())
	cN2 := hNested.commitFiles(map[string][]byte{"sub/note.md": []byte("up\n"), "draft.md": []byte("UP DRAFT\n")}, commitOpts{forceAdd: true})
	if res, err := pNested.Sync(ctx, cN2); err != nil || res.Updated {
		t.Fatalf("nested gitattributes missing baseline Sync = (%+v, %v), want refused", res, err)
	}
	assertTreeUnchanged(t, pNested.Tree(), beforeNested)

	hPlain := newHarness(t)
	hPlain.commitFiles(map[string][]byte{"plain.md": []byte("AAAA\n")})
	pPlain := hPlain.newPublisher()
	if err := os.Remove(pPlain.baselinePath); err != nil {
		t.Fatal(err)
	}
	if st, err := pPlain.Status(ctx); err != nil || st != StatusClean {
		t.Fatalf("plain missing baseline clean status = (%q, %v), want clean", st, err)
	}
	plainTarget := filepath.Join(pPlain.Tree(), "plain.md")
	plainInfo, err := os.Stat(plainTarget)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plainTarget, []byte("ZZZZ\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(plainTarget, plainInfo.ModTime(), plainInfo.ModTime()); err != nil {
		t.Fatal(err)
	}
	if obsPlain, err := pPlain.Observe(ctx); err != nil || obsPlain.Status != StatusDirty || !slices.Contains(obsPlain.Reasons, "hidden_edit") {
		t.Fatalf("plain hidden edit observe = (%+v, %v), want dirty hidden_edit", obsPlain, err)
	}
	if err := os.WriteFile(plainTarget, []byte("AAAA\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cP2 := hPlain.commitFiles(map[string][]byte{"plain.md": []byte("BBBB\n")})
	if res, err := pPlain.Sync(ctx, cP2); err != nil || !res.Updated {
		t.Fatalf("plain healed Sync = (%+v, %v), want updated", res, err)
	}
	if _, err := os.Stat(pPlain.baselinePath); err != nil {
		t.Fatalf("expected healed clean_baseline.json: %v", err)
	}
}

func TestUnbornBranchRefusesIgnoredCollision(t *testing.T) {
	t.Parallel()
	requirePOSIX(t)
	ctx := context.Background()
	h := newHarness(t)
	p := h.newPublisher()

	if err := os.WriteFile(filepath.Join(p.Tree(), ".git", "info", "exclude"), []byte("a.md\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.Tree(), "a.md"), []byte("local unborn ignored draft\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if st, err := p.Status(ctx); err != nil || st != StatusDirty {
		t.Fatalf("unborn ignored status = (%q, %v), want dirty", st, err)
	}
	before := snapshotWorkingTree(t, p.Tree())

	c1 := h.commitFiles(map[string][]byte{"a.md": []byte("upstream a\n")})
	snap1, err := p.Build(ctx, c1, nil)
	if err != nil {
		t.Fatalf("Build c1: %v", err)
	}
	assertTreeUnchanged(t, p.Tree(), before)
	if got := manifestPaths(snap1.Manifest); !slices.Equal(got, []string{"notes/a.md"}) {
		t.Fatalf("unborn projection paths = %v", got)
	}
}

func TestSoleWriterLockRefusesInPlaceUpdates(t *testing.T) {
	t.Parallel()
	requirePOSIX(t)
	ctx := context.Background()
	h := newHarness(t)
	c1 := h.commitFiles(map[string][]byte{"a.md": []byte("v1\n")})
	p := h.newPublisher()
	snap1, err := p.Build(ctx, c1, nil)
	if err != nil {
		t.Fatal(err)
	}
	c2 := h.commitFiles(map[string][]byte{"a.md": []byte("v2\n")})

	unlock, err := p.AcquireWriterLock(ctx, false)
	if err != nil {
		t.Fatalf("AcquireWriterLock: %v", err)
	}
	if res, err := p.Sync(ctx, c2); err != nil || res.Updated || res.Reason != "locked" {
		t.Fatalf("Sync under in-process lock = (%+v, %v), want locked", res, err)
	}
	if _, err := p.Recover(ctx, ""); !errors.Is(err, ErrLocked) {
		t.Fatalf("Recover under in-process lock = %v, want ErrLocked", err)
	}
	snap2, err := p.Build(ctx, c2, snap1.Manifest)
	if err != nil {
		t.Fatalf("Build under writer lock should still project: %v", err)
	}
	if obs, err := p.Observe(ctx); err != nil || obs.Head != c1 {
		t.Fatalf("locked tree advanced to %q, want %q", obs.Head, c1)
	}
	if got, err := os.ReadFile(filepath.Join(p.ProjectionDir(), "notes", "a.md")); err != nil || string(got) != "v2\n" {
		t.Fatalf("projection under lock = %q, want v2", got)
	}
	if len(snap2.Manifest) != 1 {
		t.Fatalf("manifest len = %d, want 1", len(snap2.Manifest))
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}

	releaseFlock := holdOSFlock(t, p.LockPath())
	if res, err := p.Sync(ctx, c2); err != nil || res.Updated || res.Reason != "locked" {
		releaseFlock()
		t.Fatalf("Sync under OS flock = (%+v, %v), want locked", res, err)
	}
	if _, err := p.Recover(ctx, ""); !errors.Is(err, ErrLocked) {
		releaseFlock()
		t.Fatalf("Recover under OS flock = %v, want ErrLocked", err)
	}
	releaseFlock()

	if res, err := p.Sync(ctx, c2); err != nil || !res.Updated || res.Head != c2 {
		t.Fatalf("Sync after lock release = (%+v, %v), want updated", res, err)
	}
}

func TestCompetingEditsDuringFastForward(t *testing.T) {
	t.Parallel()
	requirePOSIX(t)
	ctx := context.Background()

	h1 := newHarness(t)
	c1 := h1.commitFiles(map[string][]byte{"a.md": []byte("v1\n")})
	p1 := h1.newPublisher()
	c2 := h1.commitFiles(map[string][]byte{"a.md": []byte("v2\n")})
	p1.beforeMergeHook = func() {
		_ = os.WriteFile(filepath.Join(p1.Tree(), "a.md"), []byte("RACE EDIT\n"), 0o600)
	}
	if res, err := p1.Sync(ctx, c2); err != nil || res.Updated || res.Reason != "merge_refused" || res.Head != c1 {
		t.Fatalf("overlapping race Sync = (%+v, %v), want merge_refused at c1", res, err)
	}
	if got, _ := os.ReadFile(filepath.Join(p1.Tree(), "a.md")); string(got) != "RACE EDIT\n" {
		t.Fatalf("overlapping race edit lost: %q", got)
	}

	h2 := newHarness(t)
	cI1 := h2.commitFiles(map[string][]byte{".gitignore": []byte("draft.md\n"), "base.md": []byte("base\n")})
	p2 := h2.newPublisher()
	cI2 := h2.commitFiles(map[string][]byte{"draft.md": []byte("upstream draft\n")}, commitOpts{forceAdd: true})
	p2.beforeMergeHook = func() {
		_ = os.WriteFile(filepath.Join(p2.Tree(), "draft.md"), []byte("RACE IGNORED\n"), 0o600)
	}
	if res, err := p2.Sync(ctx, cI2); err != nil || res.Updated || res.Reason != "merge_refused" || res.Head != cI1 {
		t.Fatalf("ignored collision race Sync = (%+v, %v), want merge_refused", res, err)
	}
	if got, _ := os.ReadFile(filepath.Join(p2.Tree(), "draft.md")); string(got) != "RACE IGNORED\n" {
		t.Fatalf("ignored race edit lost: %q", got)
	}

	h3 := newHarness(t)
	h3.commitFiles(map[string][]byte{"a.md": []byte("keep\n"), "b.md": []byte("v1\n")})
	p3 := h3.newPublisher()
	cU2 := h3.commitFiles(map[string][]byte{"b.md": []byte("v2\n")})
	p3.beforeMergeHook = func() {
		_ = os.WriteFile(filepath.Join(p3.Tree(), "a.md"), []byte("RACE UNRELATED\n"), 0o600)
	}
	res3, err := p3.Sync(ctx, cU2)
	if err != nil {
		t.Fatalf("unrelated race Sync error: %v", err)
	}
	if got, _ := os.ReadFile(filepath.Join(p3.Tree(), "a.md")); string(got) != "RACE UNRELATED\n" {
		t.Fatalf("unrelated race edit lost: %q", got)
	}
	if st, err := p3.Status(ctx); err != nil || st != StatusDirty || res3.Status != StatusDirty {
		t.Fatalf("unrelated race poisoned clean baseline: status=%q res.Status=%q", st, res3.Status)
	}

	h4 := newHarness(t)
	h4.commitFiles(map[string][]byte{"a.md": []byte("v1\n")})
	p4 := h4.newPublisher()
	cT2 := h4.commitFiles(map[string][]byte{"a.md": []byte("v2\n")})
	entered := make(chan struct{})
	release := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		unlock, lockErr := p4.AcquireWriterLock(ctx, true)
		if lockErr != nil {
			t.Errorf("goroutine lock: %v", lockErr)
			return
		}
		close(entered)
		<-release
		_ = os.WriteFile(filepath.Join(p4.Tree(), "a.md"), []byte("WRITER LOCKED EDIT\n"), 0o600)
		_ = unlock()
	}()
	<-entered
	if res, err := p4.Sync(ctx, cT2); err != nil || res.Reason != "locked" {
		close(release)
		wg.Wait()
		t.Fatalf("Sync while goroutine held lock = (%+v, %v), want locked", res, err)
	}
	close(release)
	wg.Wait()
	if res, err := p4.Sync(ctx, cT2); err != nil || res.Updated {
		t.Fatalf("Sync after locked edit = (%+v, %v), want updated=false", res, err)
	}
	if got, _ := os.ReadFile(filepath.Join(p4.Tree(), "a.md")); string(got) != "WRITER LOCKED EDIT\n" {
		t.Fatalf("writer-locked edit lost: %q", got)
	}
}

func TestWorkingTreeWatcherTransitions(t *testing.T) {
	requirePOSIX(t)
	h := newHarness(t)
	h.commitFiles(map[string][]byte{".gitignore": []byte("*.tmp\n"), "a.md": []byte("v1\n")})
	p := h.newPublisher(Options{WatchInterval: 20 * time.Millisecond})

	var mu sync.Mutex
	var seen []Observation
	p.OnObservation(func(obs Observation) {
		mu.Lock()
		seen = append(seen, obs)
		mu.Unlock()
	})

	tmpNote := filepath.Join(p.Tree(), "notes.tmp")
	if err := os.WriteFile(tmpNote, []byte("local tmp\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	waitCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	obsDirty, err := p.WaitForStatus(waitCtx, StatusDirty)
	cancel()
	if err != nil || !slices.Contains(obsDirty.Reasons, "ignored") {
		t.Fatalf("WaitForStatus(dirty) = (%+v, %v), want ignored", obsDirty, err)
	}

	if err := os.Remove(tmpNote); err != nil {
		t.Fatal(err)
	}
	waitCtx, cancel = context.WithTimeout(context.Background(), 3*time.Second)
	obsClean, err := p.WaitForStatus(waitCtx, StatusClean)
	cancel()
	if err != nil || len(obsClean.Reasons) != 0 {
		t.Fatalf("WaitForStatus(clean) = (%+v, %v), want no reasons", obsClean, err)
	}

	h.rewriteBranch(map[string][]byte{"a.md": []byte("rewritten\n")})
	waitCtx, cancel = context.WithTimeout(context.Background(), 3*time.Second)
	obsDiv, err := p.WaitForStatus(waitCtx, StatusDiverged)
	cancel()
	if err != nil || !slices.Contains(obsDiv.Reasons, "rewritten") {
		t.Fatalf("WaitForStatus(diverged) = (%+v, %v), want rewritten", obsDiv, err)
	}

	mu.Lock()
	count := len(seen)
	mu.Unlock()
	if count < 3 {
		t.Fatalf("expected >= 3 watcher callbacks, got %d", count)
	}
}
