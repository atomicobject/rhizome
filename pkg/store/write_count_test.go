package store

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	"github.com/stretchr/testify/require"
)

// Each content/graph write path SPEC-0136 R4 names must advance the counter
// that the index generation reads, including a write that changes nothing,
// while leaving the validation write sequence alone.
func TestWriteCountAdvancesForEveryWritePath(t *testing.T) {
	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "write-count.db"))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	cases := []struct {
		name  string
		write func() error
	}{
		{"index publish", func() error { return store.ReplaceNoteMetadataSnapshot(ctx, NoteMetadataSnapshot{}) }},
		{"watcher write", func() error { return store.UpsertNoteMeta(ctx, "notes/a.md", "h1", "v1", 1) }},
		{"write that changes nothing", func() error { return store.UpsertNoteMeta(ctx, "notes/a.md", "h1", "v1", 1) }},
		{"derived-graph score publish", func() error {
			return store.ReplaceGraphDocScores(ctx, []GraphDocScore{{DocPath: "notes/a.md", DocType: "note", UpdatedAt: 1}})
		}},
	}
	for _, tc := range cases {
		before := WriteSequence()
		valBefore := ValidationWriteSequence()
		counterBefore, err := store.WriteGeneration(ctx)
		require.NoError(t, err)
		require.NoError(t, tc.write(), tc.name)
		after := WriteSequence()
		counterAfter, err := store.WriteGeneration(ctx)
		require.NoError(t, err)
		require.NotEqual(t, before, after, tc.name)
		require.NotEqual(t, counterBefore, counterAfter, tc.name)
		require.False(t, WritesOpen(after), tc.name)
		require.Equal(t, valBefore, ValidationWriteSequence(), tc.name)
	}
}

// The sequence shows a write as open from before its transaction runs until
// after it commits, so no reader can pair a committed write with the
// sequence value from before it (SPEC-0136 R4).
func TestWriteSequenceIsOpenUntilTheWriteHasCommitted(t *testing.T) {
	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "write-sequence.db"))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	before := WriteSequence()
	require.False(t, WritesOpen(before))
	var inside uint64
	require.NoError(t, store.withWriteTx(ctx, func(tx *sql.Tx) error {
		inside = WriteSequence()
		_, err := tx.ExecContext(ctx, `UPDATE write_generation SET value = value`)
		return err
	}))
	after := WriteSequence()
	require.True(t, WritesOpen(inside), "a write is open while its transaction runs")
	require.NotEqual(t, before, inside)
	require.False(t, WritesOpen(after))
	require.NotEqual(t, inside, after)
	require.NotEqual(t, before, after)

	// A failed write still closes.
	require.Error(t, store.withWrite(ctx, func(context.Context, *sql.DB) error { return errors.New("boom") }))
	require.False(t, WritesOpen(WriteSequence()))
}

// The write counter moves for a store write from another handle, as from
// another process, and for a failed withWrite whose work may have committed,
// but not for a commit that bypasses the store, such as an embedding store's.
func TestWriteGenerationWitnessesStoreWritesOnly(t *testing.T) {
	ctx := context.Background()
	path := currentSchemaTestDBPath(t, "write-generation.db")
	store, err := Open(path)
	require.NoError(t, err)
	defer func() { _ = store.Close() }()
	read := func() int64 {
		value, err := store.WriteGeneration(ctx)
		require.NoError(t, err)
		return value
	}

	first := read()
	other, err := Open(path)
	require.NoError(t, err)
	defer func() { _ = other.Close() }()
	require.NoError(t, other.UpsertNoteMeta(ctx, "notes/other.md", "h1", "v1", 1))
	afterOther := read()
	require.NotEqual(t, first, afterOther, "another handle's content write")

	require.Error(t, store.withWrite(ctx, func(context.Context, *sql.DB) error { return errors.New("boom") }))
	afterFailed := read()
	require.NotEqual(t, afterOther, afterFailed, "a failed withWrite")

	require.Error(t, store.withWriteTx(ctx, func(*sql.Tx) error { return errors.New("boom") }))
	require.Equal(t, afterFailed, read(), "a rolled-back withWriteTx")

	bypass, err := sqliteutil.OpenDSN(sqliteutil.DSN(path), sqliteutil.Options{MaxOpenConns: 1})
	require.NoError(t, err)
	defer func() { _ = bypass.Close() }()
	_, err = bypass.ExecContext(ctx, `CREATE TABLE bypass (id INTEGER); INSERT INTO bypass VALUES (1)`)
	require.NoError(t, err)
	require.Equal(t, afterFailed, read(), "a commit outside the store")
}

// Validation writers run on withValidationWriteTx: they track their own
// sequence and validation_state counters without advancing writeSequence or
// write_generation, so validation churn never invalidates unrelated content
// reads (SPEC-0136 R4).
func TestValidationWritesAdvanceOnlyValidationLane(t *testing.T) {
	ctx := context.Background()
	path := currentSchemaTestDBPath(t, "validation-lane.db")
	store, err := Open(path)
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	// ValidationWritesOpen is true only while a validation write is open, and
	// never marks content WritesOpen.
	valBefore := ValidationWriteSequence()
	contentBefore := WriteSequence()
	require.False(t, ValidationWritesOpen(valBefore))
	var insideVal, insideContent uint64
	require.NoError(t, store.withValidationWriteTx(ctx, func(tx *sql.Tx) error {
		insideVal = ValidationWriteSequence()
		insideContent = WriteSequence()
		_, err := tx.ExecContext(ctx, `SELECT 1`)
		return err
	}))
	require.True(t, ValidationWritesOpen(insideVal))
	require.False(t, WritesOpen(insideContent))
	require.Equal(t, contentBefore, insideContent)
	require.False(t, ValidationWritesOpen(ValidationWriteSequence()))
	require.Error(t, store.withValidationWriteTx(ctx, func(*sql.Tx) error { return errors.New("boom") }))
	require.False(t, ValidationWritesOpen(ValidationWriteSequence()))

	// Every validation writer moves ValidationWriteSequence without moving
	// WriteSequence or WriteGeneration.
	contentGenBefore, err := store.WriteGeneration(ctx)
	require.NoError(t, err)
	contentSeqBefore := WriteSequence()

	runGen, publishedGen, err := store.ValidationGenerations(ctx)
	require.NoError(t, err)
	require.Zero(t, runGen)
	require.Zero(t, publishedGen)

	valSeq := ValidationWriteSequence()
	gen, err := store.SetValidationRunning(ctx)
	require.NoError(t, err)
	require.NotEqual(t, valSeq, ValidationWriteSequence())
	runGen, publishedGen, err = store.ValidationGenerations(ctx)
	require.NoError(t, err)
	require.Equal(t, gen, runGen)
	require.Zero(t, publishedGen)

	valSeq = ValidationWriteSequence()
	require.NoError(t, store.SetBrokenLinksJSON(ctx, "[]"))
	require.NotEqual(t, valSeq, ValidationWriteSequence())

	// Cross-process PublishValidationSnapshot updates published_generation
	// without incrementing generation; ValidationGenerations witnesses it.
	other, err := Open(path)
	require.NoError(t, err)
	defer func() { _ = other.Close() }()
	valSeq = ValidationWriteSequence()
	published, err := other.PublishValidationSnapshot(ctx, validationStoreFixture(gen, 2))
	require.NoError(t, err)
	require.True(t, published)
	require.NotEqual(t, valSeq, ValidationWriteSequence())
	runGen, publishedGen, err = store.ValidationGenerations(ctx)
	require.NoError(t, err)
	require.Equal(t, gen, runGen)
	require.Equal(t, gen, publishedGen)

	valSeq = ValidationWriteSequence()
	staleUpdated, err := store.MarkPublishedValidationStale(ctx, "inputs changed")
	require.NoError(t, err)
	require.True(t, staleUpdated)
	require.NotEqual(t, valSeq, ValidationWriteSequence())
	runGen2, publishedGen2, err := store.ValidationGenerations(ctx)
	require.NoError(t, err)
	require.Greater(t, runGen2, runGen)
	require.Equal(t, gen, publishedGen2)

	valSeq = ValidationWriteSequence()
	_, err = store.SetValidationResult(ctx, runGen2, `{}`, 5)
	require.NoError(t, err)
	require.NotEqual(t, valSeq, ValidationWriteSequence())

	contentGenAfter, err := store.WriteGeneration(ctx)
	require.NoError(t, err)
	require.Equal(t, contentGenBefore, contentGenAfter, "validation writes must not move write_generation")
	require.Equal(t, contentSeqBefore, WriteSequence(), "validation writes must not move writeSequence")
}

func TestEmbeddingWritesLeaveTheGenerationAlone(t *testing.T) {
	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "embedding-generation.db"))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	before, err := store.WriteGeneration(ctx)
	require.NoError(t, err)
	sequence := WriteSequence()
	valSeq := ValidationWriteSequence()
	valRunBefore, valPubBefore, err := store.ValidationGenerations(ctx)
	require.NoError(t, err)

	require.NoError(t, store.UpsertEmbeddingCache(ctx, []EmbeddingCacheEntry{
		{Provider: "p", Model: "m", TextHash: "h", Vector: embeddings.Embedding{0.1, 0.2}, Format: "f"},
	}))
	work, err := store.MarkDerivedDirty(ctx, []anchors.DerivedScope{{Kind: anchors.DerivedNotes, Path: "notes/a.md"}})
	require.NoError(t, err)
	require.NoError(t, store.ActivateDerivedWork(ctx, work))
	require.NoError(t, store.RetryDerivedWorkBatch(ctx, work, time.Now().Add(time.Minute), false))
	matched, err := store.AckDerivedWorkMatched(ctx, work)
	require.NoError(t, err)
	require.Len(t, matched, 1)
	require.NoError(t, store.ReplaceIntelChunks(ctx, []string{"owner-1"}, []anchors.IntelChunk{
		{ChunkID: "chunk-1", OwnerID: "owner-1", OwnerType: "doc_section", Granularity: "section", ContentHash: "h1", UpdatedAt: 1},
	}))
	require.NoError(t, store.EnsureSession(ctx, "sess-1"))
	reserved, err := store.ReserveSessionItems(ctx, "sess-1", "res-1", []SessionItem{{Key: "k1", Fingerprint: "f1"}})
	require.NoError(t, err)
	require.NoError(t, store.CommitSessionItems(ctx, "sess-1", "res-1", reserved))
	require.NoError(t, store.ReleaseSessionReservations(ctx, "sess-1", "res-1"))

	after, err := store.WriteGeneration(ctx)
	require.NoError(t, err)
	valRunAfter, valPubAfter, err := store.ValidationGenerations(ctx)
	require.NoError(t, err)
	require.Equal(t, before, after, "embedding/derived/chunk/session writes must not move write_generation")
	require.Equal(t, sequence, WriteSequence(), "embedding/derived/chunk/session writes must not move writeSequence")
	require.Equal(t, valSeq, ValidationWriteSequence(), "embedding/derived/chunk/session writes must not move validationWriteSequence")
	require.Equal(t, valRunBefore, valRunAfter)
	require.Equal(t, valPubBefore, valPubAfter)
}

func TestValidationGenerationReadsTheRunCounter(t *testing.T) {
	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "validation-generation.db"))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	generation, err := store.ValidationGeneration(ctx)
	require.NoError(t, err)
	require.Zero(t, generation)
	started, err := store.SetValidationRunning(ctx)
	require.NoError(t, err)
	generation, err = store.ValidationGeneration(ctx)
	require.NoError(t, err)
	require.Equal(t, started, generation)
}
