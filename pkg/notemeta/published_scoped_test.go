package notemeta

import (
	"context"
	"errors"
	"testing"

	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/paths"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestScopedPublishedMetadataSurvivesOwnershipRemovalWithoutReadingUntouchedSources(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	writePublishedTestFile(t, root, "notes/source.md", "See [[target]].\n")
	writePublishedTestFile(t, root, "notes/target.md", "# Target\nSee [[source]].\n")
	store := openPublishedMetadataStore(t, root)
	indexer, runtime := publishedMetadataIndexer(t)
	vault := obsidian.VaultDefinition{Root: root, Includes: []string{"notes/*.md"}, Links: obsidian.LinkTypeBoth}
	all := []paths.NotePath{"notes/source.md", "notes/target.md"}
	initial, err := indexer.BuildPublishedMetadataDelta(ctx, vault, &obsidian.Note{}, store, all, nil)
	require.NoError(t, err)
	require.NoError(t, store.ApplyNoteMetadataDelta(ctx, *initial))
	baseline, err := indexer.CapturePublishedBaseline(ctx, vault, store)
	require.NoError(t, err)
	provider, ok := runtime.Provider("markdown")
	require.True(t, ok)
	source, err := noteformat.NewAuthoredSource("notes/source.md", provider.Descriptor(), []byte("Changed. See [[target]].\n"), 42)
	require.NoError(t, err)
	preparation, err := indexer.PreparePublishedMetadata(ctx, all, map[paths.NotePath]noteformat.AuthoredSource{"notes/source.md": source})
	require.NoError(t, err)
	transitions, err := preparation.OwnershipTransitions(42)
	require.NoError(t, err)
	_, err = store.ApplyOwnershipTransitions(ctx, transitions)
	require.NoError(t, err)
	pending, err := store.GetNoteMetadataState(ctx)
	require.NoError(t, err)
	require.False(t, pending.Ready)
	delta, full, err := indexer.BuildPublishedPathMetadataDeltaFromPreparation(ctx, vault, &obsidian.Note{}, store, baseline, preparation, nil)
	require.NoError(t, err)
	require.False(t, full)
	require.Len(t, delta.Notes, 1)
	require.Equal(t, "notes/source.md", delta.Notes[0].Path)
	require.NoError(t, store.ApplyNoteMetadataDelta(ctx, *delta))
	rows, err := store.CurrentNoteMetadataRowsByPaths(ctx, []string{"notes/source.md", "notes/target.md"})
	require.NoError(t, err)
	require.Equal(t, source.ContentHash(), rows["notes/source.md"].ContentHash)
	require.Equal(t, baseline.rows["notes/target.md"], rows["notes/target.md"])
	edges, err := store.GraphDocNoteEdges(ctx)
	require.NoError(t, err)
	found := false
	for _, edge := range edges {
		if edge.SrcPath == "notes/source.md" && edge.DstPath == "notes/target.md" {
			found = true
		}
	}
	require.True(t, found)
	detailed, err := store.AllGraphDocEdgesWithConfidence(ctx)
	require.NoError(t, err)
	require.Len(t, detailed, 4, "both detailed and coarse incoming and outgoing links survive")
	incoming, err := store.NoteLinkTextMatches(ctx, []string{"source"}, 0)
	require.NoError(t, err)
	require.Len(t, incoming, 1)
	require.Equal(t, "notes/target.md", incoming[0].SrcPath)
	require.Contains(t, incoming[0].LinkText, "See [[source]].", "the unchanged linking note keeps its link text")
	// Comparing a full sealed rebuild proves incremental XOR/state identity.
	target, err := noteformat.NewAuthoredSource("notes/target.md", provider.Descriptor(), []byte("# Target\nSee [[source]].\n"), baseline.rows["notes/target.md"].Mtime)
	require.NoError(t, err)
	fullPreparation, err := indexer.PreparePublishedMetadata(ctx, all, map[paths.NotePath]noteformat.AuthoredSource{"notes/source.md": source, "notes/target.md": target})
	require.NoError(t, err)
	fresh, err := indexer.BuildPublishedMetadataDeltaFromPreparation(ctx, vault, &publishedFailingReader{}, store, fullPreparation)
	require.NoError(t, err)
	require.Nil(t, fresh)
}

func TestScopedPublishedMetadataReprojectsOnlyAliasDependents(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	writePublishedTestFile(t, root, "notes/source.md", "See [[NEW]].\n")
	writePublishedTestFile(t, root, "notes/target.md", "# Target\n")
	store := openPublishedMetadataStore(t, root)
	indexer, runtime := publishedMetadataIndexer(t)
	vault := obsidian.VaultDefinition{Root: root, Includes: []string{"notes/*.md"}, Links: obsidian.LinkTypeBoth}
	all := []paths.NotePath{"notes/source.md", "notes/target.md"}
	initial, err := indexer.BuildPublishedMetadataDelta(ctx, vault, &obsidian.Note{}, store, all, nil)
	require.NoError(t, err)
	require.NoError(t, store.ApplyNoteMetadataDelta(ctx, *initial))
	baseline, err := indexer.CapturePublishedBaseline(ctx, vault, store)
	require.NoError(t, err)
	provider, _ := runtime.Provider("markdown")
	source, err := noteformat.NewAuthoredSource("notes/target.md", provider.Descriptor(), []byte("---\naliases: [NEW]\n---\n# Target\n"), 42)
	require.NoError(t, err)
	preparation, err := indexer.PreparePublishedMetadata(ctx, all, map[paths.NotePath]noteformat.AuthoredSource{"notes/target.md": source})
	require.NoError(t, err)
	transitions, err := preparation.OwnershipTransitions(42)
	require.NoError(t, err)
	_, err = store.ApplyOwnershipTransitions(ctx, transitions)
	require.NoError(t, err)
	delta, full, err := indexer.BuildPublishedPathMetadataDeltaFromPreparation(ctx, vault, &obsidian.Note{}, store, baseline, preparation, nil)
	require.NoError(t, err)
	require.False(t, full)
	require.Equal(t, []string{"notes/source.md", "notes/target.md"}, []string{delta.Notes[1].Path, delta.Notes[0].Path})
	require.Contains(t, delta.AffectedLinkKeys, "new")
	require.NoError(t, store.ApplyNoteMetadataDelta(ctx, *delta))
	edges, err := store.GraphDocNoteEdges(ctx)
	require.NoError(t, err)
	found := false
	for _, edge := range edges {
		if edge.SrcPath == "notes/source.md" && edge.DstPath == "notes/target.md" {
			found = true
		}
	}
	require.True(t, found)
}

type incidentEdgeSpyStore struct {
	Store
	calls [][]string
	err   error
}

func (s *incidentEdgeSpyStore) GraphDocEdgesWithConfidenceForPaths(ctx context.Context, targetPaths []string) ([]semdb.GraphDocEdge, error) {
	s.calls = append(s.calls, append([]string(nil), targetPaths...))
	if s.err != nil {
		return nil, s.err
	}
	return s.Store.GraphDocEdgesWithConfidenceForPaths(ctx, targetPaths)
}

func TestCapturePublishedBaselineInventoryDefersAndValidatesIncidentEdges(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	writePublishedTestFile(t, root, "notes/source.md", "See [[target|Primary]].\n")
	writePublishedTestFile(t, root, "notes/target.md", "# Target\nSee [[source]].\n")
	writePublishedTestFile(t, root, "notes/other.md", "# Other\nSee [[target]].\n")
	store := openPublishedMetadataStore(t, root)
	indexer, runtime := publishedMetadataIndexer(t)
	vault := obsidian.VaultDefinition{Root: root, Includes: []string{"notes/*.md"}, Links: obsidian.LinkTypeBoth}
	all := []paths.NotePath{"notes/source.md", "notes/target.md", "notes/other.md"}
	initial, err := indexer.BuildPublishedMetadataDelta(ctx, vault, &obsidian.Note{}, store, all, nil)
	require.NoError(t, err)
	require.NoError(t, store.ApplyNoteMetadataDelta(ctx, *initial))

	spy := &incidentEdgeSpyStore{Store: store}
	inventory, err := indexer.CapturePublishedBaselineInventory(ctx, vault, spy)
	require.NoError(t, err)
	require.True(t, inventory.Eligible())
	require.Empty(t, spy.calls, "inventory capture must not read graph_doc_edges")

	provider, ok := runtime.Provider("markdown")
	require.True(t, ok)
	edited, err := noteformat.NewAuthoredSource("notes/target.md", provider.Descriptor(), []byte("# Target\nEdited. See [[source]].\n"), 42)
	require.NoError(t, err)
	preparation, err := indexer.PreparePublishedMetadata(ctx, all, map[paths.NotePath]noteformat.AuthoredSource{"notes/target.md": edited})
	require.NoError(t, err)

	// In-place delta succeeds without incident edges and emits only target's outgoing links.
	inPlaceDelta, full, err := indexer.BuildPublishedInPlaceMetadataDeltaFromPreparation(ctx, vault, spy, inventory, preparation)
	require.NoError(t, err)
	require.False(t, full)
	require.NotNil(t, inPlaceDelta)
	require.Empty(t, spy.calls)
	require.NotEmpty(t, inPlaceDelta.WikilinkEdges)
	for _, edge := range inPlaceDelta.WikilinkEdges {
		require.Equal(t, "notes/target.md", edge.SrcPath)
	}

	// Retire-and-restore path must fail loudly rather than silently dropping incoming links.
	_, _, err = indexer.BuildPublishedPathMetadataDeltaFromPreparation(ctx, vault, &obsidian.Note{}, spy, inventory, preparation, nil)
	require.ErrorContains(t, err, "incident edges are required")

	// Failed edge capture must leave coverage unchanged so a retry succeeds.
	readErr := errors.New("edge query failed")
	spy.err = readErr
	require.ErrorIs(t, inventory.CaptureIncidentEdgesForPaths(ctx, spy, []string{"notes/target.md", "notes/unknown.md"}), readErr)
	require.Equal(t, [][]string{{"notes/target.md"}}, spy.calls, "unknown paths must be skipped")
	_, _, err = indexer.BuildPublishedPathMetadataDeltaFromPreparation(ctx, vault, &obsidian.Note{}, spy, inventory, preparation, nil)
	require.ErrorContains(t, err, "incident edges are required", "failed capture must not mark paths covered")

	// Retry captures only notes/target.md, deduplicates repeated calls, and matches full baseline.
	spy.err = nil
	require.NoError(t, inventory.CaptureIncidentEdgesForPaths(ctx, spy, []string{"notes/target.md"}))
	require.NoError(t, inventory.CaptureIncidentEdgesForPaths(ctx, spy, []string{"notes/target.md"}))
	require.Len(t, spy.calls, 2, "already-covered paths must not trigger another edge read")

	// Public CapturePublishedBaseline remains complete with all incident edges.
	fullSpy := &incidentEdgeSpyStore{Store: store}
	completeBaseline, err := indexer.CapturePublishedBaseline(ctx, vault, fullSpy)
	require.NoError(t, err)
	require.Len(t, fullSpy.calls, 1)
	require.NoError(t, completeBaseline.CaptureIncidentEdgesForPaths(ctx, fullSpy, []string{"notes/target.md"}))
	require.Len(t, fullSpy.calls, 1, "complete baseline must not reread edges")

	transitions, err := preparation.OwnershipTransitions(42)
	require.NoError(t, err)
	_, err = store.ApplyOwnershipTransitions(ctx, transitions)
	require.NoError(t, err)

	scopedDelta, scopedFull, err := indexer.BuildPublishedPathMetadataDeltaFromPreparation(ctx, vault, &obsidian.Note{}, store, inventory, preparation, nil)
	require.NoError(t, err)
	require.False(t, scopedFull)
	completeDelta, completeFull, err := indexer.BuildPublishedPathMetadataDeltaFromPreparation(ctx, vault, &obsidian.Note{}, store, completeBaseline, preparation, nil)
	require.NoError(t, err)
	require.False(t, completeFull)
	require.Equal(t, completeDelta.WikilinkEdges, scopedDelta.WikilinkEdges, "lazy per-path edge capture must restore the exact same incoming links and link_text")
	require.NoError(t, store.ApplyNoteMetadataDelta(ctx, *scopedDelta))

	incoming, err := store.NoteLinkTextMatches(ctx, []string{"Primary"}, 0)
	require.NoError(t, err)
	require.Len(t, incoming, 1)
	require.Equal(t, "notes/source.md", incoming[0].SrcPath)
	require.Contains(t, incoming[0].LinkText, "Primary")
}
