package store

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestApplyNoteMetadataDeltaClearsIndexerVersionOnProjectionOrProvenanceChangeWithIdenticalBytes(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "metadata-stamp.db"))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	baseRow := NoteMetadataRow{
		Path:        "notes/doc.md",
		Title:       "Doc",
		ContentHash: "same-hash",
		Mtime:       10,
		Size:        100,
		FormatID:    "markdown",
		Projection: NoteProjectionState{
			ProviderVersion:   "provider-v1",
			ProjectionVersion: "proj-v1",
			SourceContentHash: "same-hash",
			Status:            NoteProjectionStatusCurrent,
			UpdatedAt:         10,
		},
	}
	require.NoError(t, store.ReplaceNoteMetadataSnapshot(ctx, NoteMetadataSnapshot{
		State: NoteMetadataState{NotesHash: "nh-1", RawNotesHash: "rh-1", LoadedAt: 10, Ready: true},
		Notes: []NoteMetadataRow{baseRow},
	}))
	require.NoError(t, store.StampNoteIndexerVersion(ctx, []string{"notes/doc.md"}, "v1.0"))

	rowVersion := func() string {
		t.Helper()
		rows, err := store.CurrentNoteMetadataRowsByPaths(ctx, []string{"notes/doc.md"})
		require.NoError(t, err)
		return rows["notes/doc.md"].IndexerVersion
	}
	require.Equal(t, "v1.0", rowVersion())

	// 1. Identical bytes, format, status, and provider provenance retain the stamp.
	sameProv := baseRow
	sameProv.Mtime = 20
	require.NoError(t, store.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
		State: NoteMetadataState{NotesHash: "nh-1", RawNotesHash: "rh-1", LoadedAt: 20, Ready: true},
		Notes: []NoteMetadataRow{sameProv},
	}))
	require.Equal(t, "v1.0", rowVersion(), "unchanged projection status and provenance must keep indexer_version")

	// 2. Identical bytes projected as fatal (even with same provider/projection version) must clear the stamp.
	fatalSameBytes := baseRow
	fatalSameBytes.Projection = NoteProjectionState{
		ProviderVersion:   "provider-v1",
		ProjectionVersion: "proj-v1",
		SourceContentHash: "same-hash",
		Status:            NoteProjectionStatusFatal,
		DiagnosticCode:    "fatal_parse",
		DiagnosticDetail:  "fatal on identical bytes",
		UpdatedAt:         30,
	}
	require.NoError(t, store.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
		State: NoteMetadataState{NotesHash: "nh-2", RawNotesHash: "rh-1", LoadedAt: 30, Ready: true},
		Notes: []NoteMetadataRow{fatalSameBytes},
	}))
	require.Empty(t, rowVersion(), "current->fatal transition with identical bytes must clear indexer_version")

	// 3. Re-stamp as fatal, then recover to current on provider upgrade with identical bytes -> must clear stamp.
	require.NoError(t, store.StampNoteIndexerVersion(ctx, []string{"notes/doc.md"}, "v1.0"))
	require.Equal(t, "v1.0", rowVersion())
	upgradedCurrent := baseRow
	upgradedCurrent.Projection.ProviderVersion = "provider-v2"
	upgradedCurrent.Projection.UpdatedAt = 40
	require.NoError(t, store.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
		State: NoteMetadataState{NotesHash: "nh-3", RawNotesHash: "rh-1", LoadedAt: 40, Ready: true},
		Notes: []NoteMetadataRow{upgradedCurrent},
	}))
	require.Empty(t, rowVersion(), "fatal->current transition with identical bytes must clear indexer_version")

	// 4. Current -> current with changed ProviderVersion on identical bytes must clear stamp.
	require.NoError(t, store.StampNoteIndexerVersion(ctx, []string{"notes/doc.md"}, "v1.0"))
	provBump := upgradedCurrent
	provBump.Projection.ProviderVersion = "provider-v3"
	provBump.Projection.UpdatedAt = 50
	require.NoError(t, store.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
		State: NoteMetadataState{NotesHash: "nh-4", RawNotesHash: "rh-1", LoadedAt: 50, Ready: true},
		Notes: []NoteMetadataRow{provBump},
	}))
	require.Empty(t, rowVersion(), "provider_version change with identical bytes must clear indexer_version")

	// 5. Current -> current with changed ProjectionVersion on identical bytes must clear stamp.
	require.NoError(t, store.StampNoteIndexerVersion(ctx, []string{"notes/doc.md"}, "v1.0"))
	projBump := provBump
	projBump.Projection.ProjectionVersion = "proj-v2"
	projBump.Projection.UpdatedAt = 60
	require.NoError(t, store.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
		State: NoteMetadataState{NotesHash: "nh-5", RawNotesHash: "rh-1", LoadedAt: 60, Ready: true},
		Notes: []NoteMetadataRow{projBump},
	}))
	require.Empty(t, rowVersion(), "projection_version change with identical bytes must clear indexer_version")
}

func TestReplaceNoteMetadataSnapshotPreservesOrClearsIndexerVersion(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "metadata-snapshot-stamp.db"))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	baseRow := NoteMetadataRow{
		Path:        "notes/doc.md",
		Title:       "Doc",
		ContentHash: "same-hash",
		Mtime:       10,
		Size:        100,
		FormatID:    "markdown",
		Projection: NoteProjectionState{
			ProviderVersion:   "provider-v1",
			ProjectionVersion: "proj-v1",
			SourceContentHash: "same-hash",
			Status:            NoteProjectionStatusCurrent,
			UpdatedAt:         10,
		},
	}
	require.NoError(t, store.ReplaceNoteMetadataSnapshot(ctx, NoteMetadataSnapshot{
		State: NoteMetadataState{NotesHash: "nh-1", RawNotesHash: "rh-1", LoadedAt: 10, Ready: true},
		Notes: []NoteMetadataRow{baseRow},
	}))
	require.NoError(t, store.StampNoteIndexerVersion(ctx, []string{"notes/doc.md"}, "v1.0"))

	rowVersion := func() string {
		t.Helper()
		rows, err := store.CurrentNoteMetadataRowsByPaths(ctx, []string{"notes/doc.md"})
		require.NoError(t, err)
		return rows["notes/doc.md"].IndexerVersion
	}

	// 1. Full snapshot replace with identical bytes, format, status, and provenance preserves indexer_version.
	sameProv := baseRow
	sameProv.Mtime = 20
	require.NoError(t, store.ReplaceNoteMetadataSnapshot(ctx, NoteMetadataSnapshot{
		State: NoteMetadataState{NotesHash: "nh-2", RawNotesHash: "rh-1", LoadedAt: 20, Ready: true},
		Notes: []NoteMetadataRow{sameProv},
	}))
	require.Equal(t, "v1.0", rowVersion(), "ReplaceNoteMetadataSnapshot must preserve indexer_version for unchanged projection provenance")

	// 2. Full snapshot replace with changed provider_version on identical bytes clears indexer_version.
	upgraded := sameProv
	upgraded.Projection.ProviderVersion = "provider-v2"
	upgraded.Projection.UpdatedAt = 30
	require.NoError(t, store.ReplaceNoteMetadataSnapshot(ctx, NoteMetadataSnapshot{
		State: NoteMetadataState{NotesHash: "nh-3", RawNotesHash: "rh-1", LoadedAt: 30, Ready: true},
		Notes: []NoteMetadataRow{upgraded},
	}))
	require.Empty(t, rowVersion(), "ReplaceNoteMetadataSnapshot must clear indexer_version when provider_version changes")

	// 3. Full snapshot replace with current -> fatal on identical bytes clears indexer_version.
	require.NoError(t, store.StampNoteIndexerVersion(ctx, []string{"notes/doc.md"}, "v1.0"))
	fatalRow := upgraded
	fatalRow.Projection.Status = NoteProjectionStatusFatal
	fatalRow.Projection.DiagnosticCode = "fatal_parse"
	fatalRow.Projection.DiagnosticDetail = "fatal on snapshot replace"
	fatalRow.Projection.UpdatedAt = 40
	require.NoError(t, store.ReplaceNoteMetadataSnapshot(ctx, NoteMetadataSnapshot{
		State: NoteMetadataState{NotesHash: "nh-4", RawNotesHash: "rh-1", LoadedAt: 40, Ready: true},
		Notes: []NoteMetadataRow{fatalRow},
	}))
	require.Empty(t, rowVersion(), "ReplaceNoteMetadataSnapshot must clear indexer_version on current->fatal transition")
}
