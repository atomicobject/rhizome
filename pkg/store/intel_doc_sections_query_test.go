package store

import (
	"context"
	"fmt"
	"strings"
	"testing"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/stretchr/testify/require"
)

func TestIntelDocSectionIDsByPathPreservesOrderedContentReader(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "section-ids.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	path := "notes/ordered.md"
	sections := []codeanchor.IntelDocSection{
		{SectionID: "z", Path: path, Title: "Z", Level: 2, StartByte: 10, EndByte: 20, Content: "z content", Fingerprint: "z-fingerprint", UpdatedAt: 101},
		{SectionID: "first", Path: path, Title: "First", Level: 1, StartByte: 0, EndByte: 10, Content: "first content", Fingerprint: "first-fingerprint", UpdatedAt: 102},
		{SectionID: "a", Path: path, Title: "A", Level: 3, StartByte: 10, EndByte: 20, Content: "a content", Fingerprint: "a-fingerprint", UpdatedAt: 103},
	}
	require.NoError(t, store.ReplaceIntelDocSections(ctx, path, sections, nil, nil))
	require.NoError(t, store.ReplaceIntelDocSections(ctx, "notes/other.md", []codeanchor.IntelDocSection{
		{SectionID: "unrelated", Path: "notes/other.md", Title: "Other", Level: 1, Content: "other body", Fingerprint: "other"},
	}, nil, nil))
	ids, err := store.IntelDocSectionIDsByPath(ctx, path)
	require.NoError(t, err)
	require.Equal(t, []string{"first", "a", "z"}, ids)
	full, err := store.IntelDocSectionsByPath(ctx, path)
	require.NoError(t, err)
	require.Equal(t, []codeanchor.IntelDocSection{sections[1], sections[2], sections[0]}, full,
		"the content-bearing reader keeps all existing fields and the same order")
	ids, err = store.IntelDocSectionIDsByPath(ctx, "notes/missing.md")
	require.NoError(t, err)
	require.Empty(t, ids)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	ids, err = store.IntelDocSectionIDsByPath(canceled, path)
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, ids)
}

func TestIntelNotePathsAndHasIntelDocSectionsUseCoveringIndex(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "note-paths-plan.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	has, err := store.HasIntelDocSections(ctx)
	require.NoError(t, err)
	require.False(t, has)
	emptyPaths, err := store.IntelNotePaths(ctx)
	require.NoError(t, err)
	require.Empty(t, emptyPaths)

	const noteCount = 40
	const sectionsPerNote = 6
	largeBody := strings.Repeat("section-body-", 512)
	reps := make([]codeanchor.IntelDocReplace, 0, noteCount)
	wantPaths := make([]string, 0, noteCount)
	for i := range noteCount {
		p := fmt.Sprintf("notes/n-%03d.md", i)
		wantPaths = append(wantPaths, p)
		secs := make([]codeanchor.IntelDocSection, 0, sectionsPerNote)
		for j := range sectionsPerNote {
			secs = append(secs, codeanchor.IntelDocSection{
				SectionID:   fmt.Sprintf("%s#s%d", p, j),
				Path:        p,
				Title:       fmt.Sprintf("S%d", j),
				Level:       2,
				StartByte:   int64(j * 100),
				EndByte:     int64((j + 1) * 100),
				Content:     largeBody,
				Fingerprint: fmt.Sprintf("fp-%d-%d", i, j),
				UpdatedAt:   100,
			})
		}
		reps = append(reps, codeanchor.IntelDocReplace{Path: p, Sections: secs})
	}
	require.NoError(t, store.ReplaceIntelDocSectionsBatch(ctx, reps))

	has, err = store.HasIntelDocSections(ctx)
	require.NoError(t, err)
	require.True(t, has)

	gotPaths, err := store.IntelNotePaths(ctx)
	require.NoError(t, err)
	require.Equal(t, wantPaths, gotPaths)

	for _, analyzed := range []bool{false, true} {
		if analyzed {
			_, err := store.db.ExecContext(ctx, `ANALYZE`)
			require.NoError(t, err)
		}
		t.Run(fmt.Sprintf("analyzed=%v", analyzed), func(t *testing.T) {
			pathsPlan := explainQueryPlan(t, store, intelNotePathsSQL, nil)
			require.Contains(t, pathsPlan, "USING COVERING INDEX idx_intel_doc_sections_path",
				"IntelNotePaths must scan covering path index without reading section rows:\n%s", pathsPlan)
			require.NotContains(t, pathsPlan, "USE TEMP B-TREE", "IntelNotePaths should not allocate a temp B-tree:\n%s", pathsPlan)
			require.NotContains(t, pathsPlan, "AUTOMATIC", "IntelNotePaths should not build an automatic index:\n%s", pathsPlan)

			hasPlan := explainQueryPlan(t, store, hasIntelDocSectionsSQL, nil)
			require.Contains(t, hasPlan, "USING COVERING INDEX idx_intel_doc_sections_path",
				"HasIntelDocSections must probe covering path index:\n%s", hasPlan)
			require.NotContains(t, hasPlan, "USE TEMP B-TREE", "HasIntelDocSections should not allocate a temp B-tree:\n%s", hasPlan)
			require.NotContains(t, hasPlan, "AUTOMATIC", "HasIntelDocSections should not build an automatic index:\n%s", hasPlan)
		})
	}

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = store.IntelNotePaths(canceled)
	require.ErrorIs(t, err, context.Canceled)
	_, err = store.HasIntelDocSections(canceled)
	require.ErrorIs(t, err, context.Canceled)
}
