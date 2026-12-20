package publisher

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

type cancelAfterNErrChecksCtx struct {
	context.Context
	remaining int
	cancelErr error
}

func (c *cancelAfterNErrChecksCtx) Err() error {
	if c.remaining <= 0 {
		return c.cancelErr
	}
	c.remaining--
	return nil
}

func makeRepetitiveNote(line string, targetBytes int) []byte {
	count := targetBytes / len(line)
	if count < 1 {
		count = 1
	}
	return bytes.Repeat([]byte(line), count)
}

func editOneLineNearMiddle(data []byte, replacement string) []byte {
	mid := len(data) / 2
	nl := bytes.IndexByte(data[mid:], '\n')
	if nl < 0 {
		return append(bytes.Clone(data), []byte(replacement)...)
	}
	lineStart := mid + nl + 1
	nextNL := bytes.IndexByte(data[lineStart:], '\n')
	if nextNL < 0 {
		out := make([]byte, 0, lineStart+len(replacement))
		out = append(out, data[:lineStart]...)
		out = append(out, replacement...)
		return out
	}
	lineEnd := lineStart + nextNL + 1
	out := make([]byte, 0, len(data)-(lineEnd-lineStart)+len(replacement))
	out = append(out, data[:lineStart]...)
	out = append(out, replacement...)
	out = append(out, data[lineEnd:]...)
	return out
}

func sha256HexBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestTextSimilarityExactAndNormalEdits(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	res, err := textSimilarity(ctx, nil, nil, nil)
	if err != nil || res.bounded || res.score != 1.0 || res.upperBound != 1.0 {
		t.Fatalf("empty/empty = (%+v, %v), want exact 1.0", res, err)
	}
	res, err = textSimilarity(ctx, []byte("a\n"), nil, nil)
	if err != nil || res.bounded || res.score != 0.0 || res.upperBound != 0.0 {
		t.Fatalf("nonempty/empty = (%+v, %v), want exact 0.0", res, err)
	}
	res, err = textSimilarity(ctx, []byte("same\r\nline\r"), []byte("same\r\nline\r"), nil)
	if err != nil || res.bounded || res.score != 1.0 || res.upperBound != 1.0 {
		t.Fatalf("identical = (%+v, %v), want exact 1.0", res, err)
	}

	var orig strings.Builder
	for i := range 40 {
		fmt.Fprintf(&orig, "Line %02d: unique paragraph content %d\n", i, i*13)
	}
	edited := strings.Replace(orig.String(), "Line 20: unique paragraph content 260\n", "Line 20: revised sentence\n", 1)
	res, err = textSimilarity(ctx, []byte(orig.String()), []byte(edited), nil)
	if err != nil {
		t.Fatalf("ordinary edit error: %v", err)
	}
	if res.bounded {
		t.Fatalf("ordinary edit unexpectedly bounded: %+v", res)
	}
	want := 2.0 * 39.0 / 80.0
	if math.Abs(res.score-want) > 1e-9 || res.upperBound != res.score {
		t.Fatalf("ordinary edit = %+v, want exact %.6f", res, want)
	}

	unrelated := []byte("completely\ndifferent\nnote\ncontent\n")
	res, err = textSimilarity(ctx, []byte(orig.String()), unrelated, nil)
	if err != nil || res.bounded || res.upperBound >= similarityAmbiguousFloor {
		t.Fatalf("unrelated = (%+v, %v), want unbounded < %.2f", res, err, similarityAmbiguousFloor)
	}
}

func TestTextSimilarityRepetitiveLargeNotesBounded(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	cases := []struct {
		name string
		line string
		size int
	}{
		{name: "4MiB_repeated_20B_line", line: "repeated line text!\n", size: DefaultMaxNoteBytes - 1024},
		{name: "4MiB_blank_lines", line: "\n", size: DefaultMaxNoteBytes - 1024},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := makeRepetitiveNote(tc.line, tc.size)
			b := editOneLineNearMiddle(a, "single edited line!\n")

			start := time.Now()
			res1, err := textSimilarity(ctx, a, b, nil)
			elapsed := time.Since(start)
			if err != nil {
				t.Fatalf("textSimilarity err: %v", err)
			}
			if !res1.bounded {
				t.Fatalf("expected repetitive %s note to hit work bound, got %+v", tc.name, res1)
			}
			if res1.upperBound < similarityRenameMin || res1.upperBound > 1.0 {
				t.Fatalf("unexpected conservative upperBound: %+v", res1)
			}
			if elapsed > 5*time.Second {
				t.Fatalf("repetitive comparison took too long: %v", elapsed)
			}

			res2, err := textSimilarity(ctx, a, b, nil)
			if err != nil {
				t.Fatalf("second textSimilarity err: %v", err)
			}
			if res1 != res2 {
				t.Fatalf("non-deterministic similarity result: %+v != %+v", res1, res2)
			}
		})
	}
}

func TestTextSimilarityAggregateBudgetBoundsMultiplePairs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	budget := &similarityBudget{
		totalRemaining: 4000,
		maxPairWork:    2000,
		maxDocLines:    1000,
	}

	// Build a moderately repetitive pair whose first-pass work fits within maxPairWork
	// (~30*30 + 20 = 920 steps) so repeated comparisons deterministically exhaust totalRemaining.
	var base strings.Builder
	for i := range 30 {
		if i%3 == 0 {
			fmt.Fprintf(&base, "unique-%d\n", i)
		}
		base.WriteString("repeat\n")
	}
	aBytes := []byte(base.String())
	bBytes := []byte(strings.Replace(base.String(), "unique-15\n", "edited-15\n", 1))

	docA, err := newSimilarityDoc(ctx, aBytes)
	if err != nil {
		t.Fatal(err)
	}
	docB, err := newSimilarityDoc(ctx, bBytes)
	if err != nil {
		t.Fatal(err)
	}

	exactCount := 0
	boundedCount := 0
	for range 10 {
		res, err := compareSimilarityDocs(ctx, docA, docB, budget)
		if err != nil {
			t.Fatalf("compareSimilarityDocs err: %v", err)
		}
		if res.bounded {
			boundedCount++
			if res.upperBound < similarityRenameMin {
				t.Fatalf("bounded pair lost conservative upperBound: %+v", res)
			}
		} else {
			exactCount++
			if res.score < similarityRenameMin {
				t.Fatalf("expected high similarity on unbounded pair, got %+v", res)
			}
		}
	}
	if exactCount == 0 || boundedCount == 0 {
		t.Fatalf("expected aggregate budget to allow initial pairs then bound later ones: exact=%d bounded=%d", exactCount, boundedCount)
	}
}

func TestTextSimilarityCancellation(t *testing.T) {
	t.Parallel()
	aLarge := makeRepetitiveNote("repeated line text!\n", DefaultMaxNoteBytes-1024)
	bLarge := editOneLineNearMiddle(aLarge, "edited line!\n")

	// Pre-cancelled context must fail immediately even on identical or large inputs.
	preCanceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := textSimilarity(preCanceled, aLarge, aLarge, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-cancelled identical textSimilarity = %v, want context.Canceled", err)
	}
	if _, err := textSimilarity(preCanceled, aLarge, bLarge, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-cancelled large textSimilarity = %v, want context.Canceled", err)
	}

	// Mid-count cancellation during large 4 MiB line scan.
	midCountCtx := &cancelAfterNErrChecksCtx{
		Context:   context.Background(),
		remaining: 2,
		cancelErr: context.DeadlineExceeded,
	}
	if _, err := textSimilarity(midCountCtx, aLarge, bLarge, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("mid-count cancellation = %v, want context.DeadlineExceeded", err)
	}

	// Mid-comparison cancellation inside Ratcliff/Obershelp inner loop.
	var dpBase strings.Builder
	for i := range 200 {
		fmt.Fprintf(&dpBase, "unique-%03d\n", i)
		dpBase.WriteString("common-line\n")
	}
	dpA := []byte(dpBase.String())
	dpB := []byte(strings.Replace(dpBase.String(), "unique-100\n", "edited-100\n", 1))
	midDPCtx := &cancelAfterNErrChecksCtx{
		Context:   context.Background(),
		remaining: 10,
		cancelErr: context.DeadlineExceeded,
	}
	if _, err := textSimilarity(midDPCtx, dpA, dpB, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("mid-DP cancellation = %v, want context.DeadlineExceeded", err)
	}
}

func TestAssignStableIDsConservativeAmbiguityFallback(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmp := t.TempDir()
	projNotes := filepath.Join(tmp, "notes")
	if err := os.MkdirAll(projNotes, 0o700); err != nil {
		t.Fatal(err)
	}
	p := &Publisher{
		projNotes: projNotes,
		limits:    DefaultLimits(),
	}

	// Build a source note with 720 repeated lines + 280 unique lines (1000 lines total):
	// - dst_exact keeps 450 repeated lines + 280 unique lines (firstPassWork = 720*450 + 280 = 324,280 <= 500,000)
	//   so exact similarity completes (~0.844 >= 0.70).
	// - dst_bounded keeps 720 repeated lines + 279 unique lines + 1 edit (firstPassWork = 720*720 + 279 = 518,679 > 500,000)
	//   so comparison hits the per-pair bound with quickRatio = 0.999 >= threshold.
	// Conservative fallback must treat dst_bounded as competing so dst_exact does NOT reuse src's ID.
	var srcBuf, exactBuf, boundedBuf strings.Builder
	for i := range 280 {
		line := fmt.Sprintf("Unique section %03d with distinct text %d\n", i, i*17)
		srcBuf.WriteString(line)
		exactBuf.WriteString(line)
		if i == 140 {
			boundedBuf.WriteString("Unique section 140 edited once\n")
		} else {
			boundedBuf.WriteString(line)
		}
	}
	for range 720 {
		srcBuf.WriteString("shared-repeat-line\n")
		boundedBuf.WriteString("shared-repeat-line\n")
	}
	for range 450 {
		exactBuf.WriteString("shared-repeat-line\n")
	}

	srcBytes := []byte(srcBuf.String())
	exactBytes := []byte(exactBuf.String())
	boundedBytes := []byte(boundedBuf.String())

	// Sanity-check our crafted pair properties directly.
	if res, err := textSimilarity(ctx, srcBytes, exactBytes, nil); err != nil || res.bounded || res.score < similarityRenameMin {
		t.Fatalf("crafted exact pair = (%+v, %v), want unbounded >= %.2f", res, err, similarityRenameMin)
	}
	if res, err := textSimilarity(ctx, srcBytes, boundedBytes, nil); err != nil || !res.bounded || res.upperBound < similarityRenameMin {
		t.Fatalf("crafted bounded pair = (%+v, %v), want bounded with upperBound >= %.2f", res, err, similarityRenameMin)
	}

	// 1 -> 2 ambiguous split (one exact, one bounded).
	if err := os.WriteFile(filepath.Join(projNotes, "src.md"), srcBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	srcID := strings.Repeat("a", 32)
	prev := map[string]hosted.Entry{
		"notes/src.md": {Path: "notes/src.md", SHA256: sha256HexBytes(srcBytes), ID: srcID},
	}
	curr := map[string]currNoteMeta{
		"notes/dst_exact.md":   {oid: "oid-exact", sha256: sha256HexBytes(exactBytes), size: int64(len(exactBytes))},
		"notes/dst_bounded.md": {oid: "oid-bounded", sha256: sha256HexBytes(boundedBytes), size: int64(len(boundedBytes))},
	}
	blobs := map[string][]byte{
		"oid-exact":   exactBytes,
		"oid-bounded": boundedBytes,
	}
	assigned, err := p.assignStableIDs(ctx, prev, curr, "", blobs, map[string]struct{}{"src.md": {}})
	if err != nil {
		t.Fatalf("assignStableIDs split: %v", err)
	}
	if assigned["notes/dst_exact.md"] == srcID {
		t.Fatalf("dst_exact.md reused src ID despite competing bounded dst_bounded.md")
	}
	if assigned["notes/dst_bounded.md"] == srcID {
		t.Fatalf("dst_bounded.md reused src ID despite hitting work bound")
	}
	if assigned["notes/dst_exact.md"] == assigned["notes/dst_bounded.md"] {
		t.Fatalf("duplicate fresh IDs assigned in split")
	}

	// 2 -> 1 ambiguous merge (one exact removed source, one bounded removed source).
	if err := os.WriteFile(filepath.Join(projNotes, "src_exact.md"), exactBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projNotes, "src_bounded.md"), boundedBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	exactSrcID := strings.Repeat("b", 32)
	boundedSrcID := strings.Repeat("c", 32)
	prevMerge := map[string]hosted.Entry{
		"notes/src_exact.md":   {Path: "notes/src_exact.md", SHA256: sha256HexBytes(exactBytes), ID: exactSrcID},
		"notes/src_bounded.md": {Path: "notes/src_bounded.md", SHA256: sha256HexBytes(boundedBytes), ID: boundedSrcID},
	}
	currMerge := map[string]currNoteMeta{
		"notes/dst.md": {oid: "oid-dst", sha256: sha256HexBytes(srcBytes), size: int64(len(srcBytes))},
	}
	blobsMerge := map[string][]byte{"oid-dst": srcBytes}
	assignedMerge, err := p.assignStableIDs(ctx, prevMerge, currMerge, "", blobsMerge, map[string]struct{}{
		"src_exact.md":   {},
		"src_bounded.md": {},
	})
	if err != nil {
		t.Fatalf("assignStableIDs merge: %v", err)
	}
	if assignedMerge["notes/dst.md"] == exactSrcID || assignedMerge["notes/dst.md"] == boundedSrcID {
		t.Fatalf("dst.md reused source ID despite competing bounded source: got %s", assignedMerge["notes/dst.md"])
	}

	// Oversized line-count note (4 MiB of '\n', > similarityMaxDocLines) falls back conservatively
	// while an unrelated normal edited rename in the same pass preserves its stable ID.
	blankV1 := makeRepetitiveNote("\n", DefaultMaxNoteBytes-1024)
	blankV2 := editOneLineNearMiddle(blankV1, "x\n")
	var normBuf strings.Builder
	for i := range 30 {
		fmt.Fprintf(&normBuf, "Normal line %02d with unique text %d\n", i, i*23)
	}
	normV1 := []byte(normBuf.String())
	normV2 := []byte(strings.Replace(normBuf.String(), "Normal line 10 with unique text 230\n", "Normal line 10 revised\n", 1))
	if err := os.WriteFile(filepath.Join(projNotes, "a_blank.md"), blankV1, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projNotes, "z_norm.md"), normV1, 0o600); err != nil {
		t.Fatal(err)
	}
	blankID := strings.Repeat("e", 32)
	normID := strings.Repeat("f", 32)
	prevMix := map[string]hosted.Entry{
		"notes/a_blank.md": {Path: "notes/a_blank.md", SHA256: sha256HexBytes(blankV1), ID: blankID},
		"notes/z_norm.md":  {Path: "notes/z_norm.md", SHA256: sha256HexBytes(normV1), ID: normID},
	}
	currMix := map[string]currNoteMeta{
		"notes/a_blank_moved.md": {oid: "oid-blank", sha256: sha256HexBytes(blankV2), size: int64(len(blankV2))},
		"notes/z_norm_moved.md":  {oid: "oid-norm", sha256: sha256HexBytes(normV2), size: int64(len(normV2))},
	}
	blobsMix := map[string][]byte{
		"oid-blank": blankV2,
		"oid-norm":  normV2,
	}
	assignedMix, err := p.assignStableIDs(ctx, prevMix, currMix, "", blobsMix, map[string]struct{}{
		"a_blank.md": {},
		"z_norm.md":  {},
	})
	if err != nil {
		t.Fatalf("assignStableIDs blank+normal mix: %v", err)
	}
	if assignedMix["notes/a_blank_moved.md"] == blankID {
		t.Fatalf("4 MiB blank-line edited rename should fall back conservatively to a fresh ID")
	}
	if assignedMix["notes/z_norm_moved.md"] != normID {
		t.Fatalf("normal edited rename lost stable ID alongside 4 MiB blank-line note")
	}
}

func TestAssignStableIDsCancellation(t *testing.T) {
	t.Parallel()
	tmp := t.TempDir()
	projNotes := filepath.Join(tmp, "notes")
	if err := os.MkdirAll(projNotes, 0o700); err != nil {
		t.Fatal(err)
	}
	p := &Publisher{
		projNotes: projNotes,
		limits:    DefaultLimits(),
	}

	var base strings.Builder
	for i := range 200 {
		fmt.Fprintf(&base, "unique-%03d\n", i)
		base.WriteString("common-line\n")
	}
	oldBytes := []byte(base.String())
	newBytes := []byte(strings.Replace(base.String(), "unique-100\n", "edited-100\n", 1))
	if err := os.WriteFile(filepath.Join(projNotes, "old.md"), oldBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	prev := map[string]hosted.Entry{
		"notes/old.md": {Path: "notes/old.md", SHA256: sha256HexBytes(oldBytes), ID: strings.Repeat("d", 32)},
	}
	curr := map[string]currNoteMeta{
		"notes/new.md": {oid: "oid-new", sha256: sha256HexBytes(newBytes), size: int64(len(newBytes))},
	}
	blobs := map[string][]byte{"oid-new": newBytes}
	existing := map[string]struct{}{"old.md": {}}

	preCanceled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := p.assignStableIDs(preCanceled, prev, curr, "", blobs, existing); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-cancelled assignStableIDs = %v, want context.Canceled", err)
	}

	midCtx := &cancelAfterNErrChecksCtx{
		Context:   context.Background(),
		remaining: 15,
		cancelErr: context.DeadlineExceeded,
	}
	if _, err := p.assignStableIDs(midCtx, prev, curr, "", blobs, existing); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("mid-comparison cancelled assignStableIDs = %v, want context.DeadlineExceeded", err)
	}
}

func TestStableIDRepetitiveNoteFallbackPreservesUnchangedAndNormalRenames(t *testing.T) {
	t.Parallel()
	requirePOSIX(t)
	h := newHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// ~4 MiB repetitive note (just under DefaultMaxNoteBytes) that will be renamed with one edited line.
	repEditedV1 := makeRepetitiveNote("repeated line text!\n", DefaultMaxNoteBytes-1024)
	repEditedV2 := editOneLineNearMiddle(repEditedV1, "single edited line!\n")

	// Large repetitive notes for unchanged path (with edit) and exact rename (no edit).
	repUnchangedV1 := makeRepetitiveNote("unchanged repeated!\n", 256<<10)
	repUnchangedV2 := editOneLineNearMiddle(repUnchangedV1, "in-place edited line!\n")
	repExact := makeRepetitiveNote("exact move repeated!\n", 256<<10)

	var normalBuf strings.Builder
	for i := range 30 {
		fmt.Fprintf(&normalBuf, "Section %02d: distinct architecture note content %d\n", i, i*19)
	}
	normalV1 := normalBuf.String()
	normalV2 := strings.Replace(normalV1, "Section 12: distinct architecture note content 228\n", "Section 12: updated summary\n", 1)
	ordinaryExact := []byte("# Ordinary Exact\nunchanged body for exact rename\n")

	c1 := h.commitFiles(map[string][]byte{
		"a_rep_edited.md":    repEditedV1,
		"rep_unchanged.md":   repUnchangedV1,
		"rep_exact.md":       repExact,
		"z_normal_edited.md": []byte(normalV1),
		"z_normal_exact.md":  ordinaryExact,
	})

	p := h.newPublisher()
	snap1, err := p.Build(ctx, c1, nil)
	if err != nil {
		t.Fatalf("Build c1: %v", err)
	}
	m1 := manifestMap(snap1.Manifest)

	c2 := h.commitFiles(map[string][]byte{
		"a_rep_edited.md":          nil,
		"moved/a_rep_edited.md":    repEditedV2,
		"rep_unchanged.md":         repUnchangedV2,
		"rep_exact.md":             nil,
		"moved/rep_exact.md":       repExact,
		"z_normal_edited.md":       nil,
		"moved/z_normal_edited.md": []byte(normalV2),
		"z_normal_exact.md":        nil,
		"moved/z_normal_exact.md":  ordinaryExact,
	})

	buildStart := time.Now()
	snap2, err := p.Build(ctx, c2, snap1.Manifest)
	if err != nil {
		t.Fatalf("Build c2: %v", err)
	}
	if elapsed := time.Since(buildStart); elapsed > 20*time.Second {
		t.Fatalf("Build c2 with 4 MiB repetitive edited rename took too long: %v", elapsed)
	}
	m2 := manifestMap(snap2.Manifest)

	if uniqueIDs(snap2.Manifest) != len(snap2.Manifest) {
		t.Fatalf("duplicate IDs in c2 manifest")
	}
	if m2["notes/rep_unchanged.md"].ID != m1["notes/rep_unchanged.md"].ID {
		t.Fatalf("unchanged repetitive path lost stable ID")
	}
	if m2["notes/moved/rep_exact.md"].ID != m1["notes/rep_exact.md"].ID {
		t.Fatalf("exact repetitive rename lost stable ID")
	}
	if m2["notes/moved/a_rep_edited.md"].ID == m1["notes/a_rep_edited.md"].ID {
		t.Fatalf("4 MiB repetitive edited rename should fall back conservatively to a fresh ID")
	}
	if m2["notes/moved/z_normal_exact.md"].ID != m1["notes/z_normal_exact.md"].ID {
		t.Fatalf("ordinary exact rename lost stable ID")
	}
	if m2["notes/moved/z_normal_edited.md"].ID != m1["notes/z_normal_edited.md"].ID {
		t.Fatalf("ordinary unambiguous edited rename lost stable ID alongside repetitive note")
	}
}

func textSimilarity(ctx context.Context, a, b []byte, budget *similarityBudget) (similarityResult, error) {
	docA, err := newSimilarityDoc(ctx, a)
	if err != nil {
		return similarityResult{}, err
	}
	docB, err := newSimilarityDoc(ctx, b)
	if err != nil {
		return similarityResult{}, err
	}
	return compareSimilarityDocs(ctx, docA, docB, budget)
}
