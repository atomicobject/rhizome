package indexcore

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/testutil/sqlitefixture"
	"github.com/stretchr/testify/require"
)

func TestLoadReadyDerivedWorkUnreadyGuardAppliesUnconditionallyWhileDueOnlyFiltersRetryAt(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := sqlitefixture.Open(filepath.Join(t.TempDir(), "intel.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	now := time.Now().Truncate(time.Millisecond)
	readyNotes, err := store.MarkDerivedDirty(ctx, []anchors.DerivedScope{
		{Kind: anchors.DerivedNotes, Path: "notes/due.md"},
		{Kind: anchors.DerivedNotes, Path: "notes/delayed.md"},
	})
	require.NoError(t, err)
	require.NoError(t, store.ActivateDerivedWork(ctx, readyNotes))
	for _, w := range readyNotes {
		if w.Path == "notes/delayed.md" {
			require.NoError(t, store.RetryDerivedWork(ctx, w, now.Add(time.Hour), true))
		}
	}

	// Kind with a ready sibling AND an unready (ready=0) sibling: excluded
	// regardless of dueOnly.
	readyOnto, err := store.MarkDerivedDirty(ctx, []anchors.DerivedScope{{Kind: anchors.DerivedOntology, Path: "notes/due.md"}})
	require.NoError(t, err)
	require.NoError(t, store.ActivateDerivedWork(ctx, readyOnto))
	_, err = store.MarkDerivedDirty(ctx, []anchors.DerivedScope{{Kind: anchors.DerivedOntology, Path: "notes/unready.md"}})
	require.NoError(t, err)

	// dueOnly=false returns both due and delayed ready notes, but excludes ontology.
	allReady, err := loadReadyDerivedWork(ctx, store, false, now)
	require.NoError(t, err)
	require.Len(t, allReady, 2)
	require.Equal(t, anchors.DerivedScope{Kind: anchors.DerivedNotes, Path: "notes/delayed.md"}, allReady[0].DerivedScope)
	require.Equal(t, anchors.DerivedScope{Kind: anchors.DerivedNotes, Path: "notes/due.md"}, allReady[1].DerivedScope)

	// dueOnly=true returns only the due ready note and still excludes ontology.
	dueReady, err := loadReadyDerivedWork(ctx, store, true, now)
	require.NoError(t, err)
	require.Len(t, dueReady, 1)
	require.Equal(t, anchors.DerivedScope{Kind: anchors.DerivedNotes, Path: "notes/due.md"}, dueReady[0].DerivedScope)
}

func TestOrphanedDirectSaveNotePathsIncludesInboundCodeDocLinks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := sqlitefixture.Open(filepath.Join(t.TempDir(), "intel.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	require.NoError(t, store.ReplaceDocLinksForPath(ctx, "src/app.go", []anchors.DocLink{{
		SrcType:   "code",
		SrcPath:   "src/app.go",
		DstKind:   "note",
		DstPath:   "notes/DeletedByDirectSave.md",
		UpdatedAt: 1,
	}}))

	orphans, err := orphanedDirectSaveNotePaths(ctx, store)
	require.NoError(t, err)
	require.Equal(t, []string{"notes/DeletedByDirectSave.md"}, orphans)
}
