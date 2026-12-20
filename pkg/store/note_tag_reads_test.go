package store

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCurrentProjectedNoteTagsReadinessAndProjectionFiltering(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "tags.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	currentNote := NoteMetadataRow{
		Path:        "notes/current.md",
		Title:       "Current",
		ContentHash: "hash-current",
		Mtime:       1,
		Size:        10,
		FormatID:    "markdown",
		Projection: NoteProjectionState{
			ProviderVersion:   "md-v1",
			ProjectionVersion: "proj-v1",
			SourceContentHash: "hash-current",
			Status:            NoteProjectionStatusCurrent,
			UpdatedAt:         1,
		},
	}
	staleNote := NoteMetadataRow{
		Path:        "notes/stale.md",
		Title:       "Stale",
		ContentHash: "hash-stale",
		Mtime:       1,
		Size:        10,
		FormatID:    "markdown",
		Projection: NoteProjectionState{
			Status:    NoteProjectionStatusStale,
			UpdatedAt: 1,
		},
	}
	fatalNote := NoteMetadataRow{
		Path:        "notes/fatal.md",
		Title:       "Fatal",
		ContentHash: "hash-fatal",
		Mtime:       1,
		Size:        10,
		FormatID:    "markdown",
		Projection: NoteProjectionState{
			ProviderVersion:   "md-v1",
			ProjectionVersion: "proj-v1",
			SourceContentHash: "hash-fatal",
			Status:            NoteProjectionStatusFatal,
			DiagnosticCode:    "parse_error",
			DiagnosticDetail:  "invalid frontmatter",
			UpdatedAt:         1,
		},
	}
	hashDriftNote := currentNote
	hashDriftNote.Path = "notes/hash-drift.md"
	hashDriftNote.ContentHash = "hash-new"
	hashDriftNote.Projection.SourceContentHash = "hash-new"

	unindexedNote := currentNote
	unindexedNote.Path = "notes/unindexed.md"
	unindexedNote.ContentHash = "hash-unindexed"
	unindexedNote.Projection.SourceContentHash = "hash-unindexed"

	payloadNote := currentNote
	payloadNote.Path = "notes/with-payload.md"
	payloadNote.ContentHash = "hash-payload"
	payloadNote.Projection.SourceContentHash = "hash-payload"

	require.NoError(t, store.ReplaceNoteMetadataSnapshot(ctx, NoteMetadataSnapshot{
		State: NoteMetadataState{NotesHash: "h1", RawNotesHash: "r1", LoadedAt: 100, Ready: true},
		Notes: []NoteMetadataRow{currentNote, payloadNote, staleNote, fatalNote, hashDriftNote, unindexedNote},
		ProjectionPayloads: []NoteProjectionPayloadRow{
			{NotePath: payloadNote.Path, JSON: `{"Tags":["#Topic","Topic"]}`},
		},
		Tags: []NoteTagRow{
			{NotePath: currentNote.Path, TagNorm: "alpha"},
			{NotePath: currentNote.Path, TagNorm: "alpha/sub"},
			{NotePath: payloadNote.Path, TagNorm: "topic"},
			{NotePath: payloadNote.Path, TagNorm: "extra-tag"},
			{NotePath: staleNote.Path, TagNorm: "stale-tag"},
			{NotePath: fatalNote.Path, TagNorm: "fatal-tag"},
			{NotePath: hashDriftNote.Path, TagNorm: "drift-tag"},
			{NotePath: unindexedNote.Path, TagNorm: "unindexed-tag"},
		},
	}))

	// Simulate post-publication content hash drift and an unindexed row.
	_, err = store.db.ExecContext(ctx, `UPDATE notes SET content_hash = 'hash-changed' WHERE path = ?`, hashDriftNote.Path)
	require.NoError(t, err)
	_, err = store.db.ExecContext(ctx, `UPDATE notes SET indexed_at = 0 WHERE path = ?`, unindexedNote.Path)
	require.NoError(t, err)

	got, err := store.CurrentProjectedNoteTags(ctx)
	require.NoError(t, err)
	// Two fallback tag rows for notes/current.md (no payload) plus one payload row for notes/with-payload.md.
	require.Len(t, got, 3)
	var fallbackTags []string
	var payloadRows []ProjectedNoteTagRow
	for _, row := range got {
		require.Equal(t, "markdown", row.FormatID)
		require.Equal(t, "md-v1", row.ProviderVersion)
		require.Equal(t, "proj-v1", row.ProjectionVersion)
		require.Positive(t, row.NoteID)
		if row.NotePath == payloadNote.Path {
			require.True(t, row.HasPayload)
			require.Equal(t, `{"Tags":["#Topic","Topic"]}`, row.PayloadJSON)
			require.Empty(t, row.TagNorm)
			payloadRows = append(payloadRows, row)
		} else {
			require.Equal(t, currentNote.Path, row.NotePath)
			require.False(t, row.HasPayload)
			require.Empty(t, row.PayloadJSON)
			fallbackTags = append(fallbackTags, row.TagNorm)
		}
	}
	require.Len(t, payloadRows, 1)
	require.ElementsMatch(t, []string{"alpha", "alpha/sub"}, fallbackTags)

	// A newer unready metadata state row must block reads even if an older ready row exists.
	_, err = store.db.ExecContext(ctx, `INSERT INTO note_metadata_state(notes_hash, raw_notes_hash, loaded_at, ready) VALUES ('h2', 'r2', 200, 0)`)
	require.NoError(t, err)
	got, err = store.CurrentProjectedNoteTags(ctx)
	require.NoError(t, err)
	require.Empty(t, got)

	// A ready row with loaded_at = 0 must also stay gated.
	_, err = store.db.ExecContext(ctx, `DELETE FROM note_metadata_state`)
	require.NoError(t, err)
	_, err = store.db.ExecContext(ctx, `INSERT INTO note_metadata_state(notes_hash, raw_notes_hash, loaded_at, ready) VALUES ('h3', 'r3', 0, 1)`)
	require.NoError(t, err)
	got, err = store.CurrentProjectedNoteTags(ctx)
	require.NoError(t, err)
	require.Empty(t, got)

	// Clearing metadata readiness via an ownership transition blocks bulk reads.
	_, err = store.db.ExecContext(ctx, `DELETE FROM note_metadata_state`)
	require.NoError(t, err)
	got, err = store.CurrentProjectedNoteTags(ctx)
	require.NoError(t, err)
	require.Empty(t, got)

	canceled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = store.CurrentProjectedNoteTags(canceled)
	require.ErrorIs(t, err, context.Canceled)
}

func TestCurrentProjectedNoteTagsUsesIndexedQueryPlan(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "tags-plan.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	const totalNotes = 500
	notes := make([]NoteMetadataRow, 0, totalNotes)
	payloads := make([]NoteProjectionPayloadRow, 0, totalNotes)
	tags := make([]NoteTagRow, 0, totalNotes/2)
	for i := range totalNotes {
		p := fmt.Sprintf("notes/n-%04d.md", i)
		h := fmt.Sprintf("hash-%04d", i)
		notes = append(notes, NoteMetadataRow{
			Path:        p,
			Title:       p,
			ContentHash: h,
			Mtime:       1,
			Size:        10,
			FormatID:    "markdown",
			Projection: NoteProjectionState{
				ProviderVersion:   "md-v1",
				ProjectionVersion: "proj-v1",
				SourceContentHash: h,
				Status:            NoteProjectionStatusCurrent,
				UpdatedAt:         1,
			},
		})
		if i%2 == 0 {
			tag := fmt.Sprintf("topic/t%02d", i%20)
			tags = append(tags, NoteTagRow{NotePath: p, TagNorm: tag})
			payloads = append(payloads, NoteProjectionPayloadRow{NotePath: p, JSON: fmt.Sprintf(`{"Tags":[%q]}`, tag)})
		} else {
			payloads = append(payloads, NoteProjectionPayloadRow{NotePath: p, JSON: `{}`})
		}
	}
	require.NoError(t, store.ReplaceNoteMetadataSnapshot(ctx, NoteMetadataSnapshot{
		State:              NoteMetadataState{NotesHash: "plan", RawNotesHash: "raw-plan", LoadedAt: 1, Ready: true},
		Notes:              notes,
		ProjectionPayloads: payloads,
		Tags:               tags,
	}))

	for _, analyzed := range []bool{false, true} {
		if analyzed {
			_, err := store.db.ExecContext(ctx, "ANALYZE")
			require.NoError(t, err)
		}
		t.Run(fmt.Sprintf("analyzed=%v", analyzed), func(t *testing.T) {
			plan := explainQueryPlan(t, store, currentProjectedNoteTagsSQL, []any{NoteProjectionStatusCurrent})
			t.Log(plan)
			require.Contains(t, plan, "idx_note_metadata_state_loaded")
			require.Contains(t, plan, "INTEGER PRIMARY KEY")
			require.NotContains(t, plan, "AUTOMATIC")
			require.NotContains(t, plan, "USE TEMP B-TREE")
			rows, err := store.CurrentProjectedNoteTags(ctx)
			require.NoError(t, err)
			require.Len(t, rows, len(tags))
		})
	}
}
