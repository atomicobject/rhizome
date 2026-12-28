package store

import (
	"context"
	"fmt"
	"testing"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	"github.com/stretchr/testify/require"
)

func TestSearchRecordNodeIDsByText(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "record-text-search.db"))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	require.NoError(t, store.ReplaceOntologyNodeReadModel(ctx, readmodel.NodeReadModel{
		NotePaths: []string{"model/services.yaml", "model/collections.yaml"},
		Nodes: []readmodel.NodeRow{
			{NodeID: "svc-high", NotePath: "model/services.yaml", NodeRefJSON: `{"notePath":"model/services.yaml","kind":"embedded","nodeId":"record-v1-high","typeName":"Service"}`, NodeKind: "embedded", TypeName: "Service", Title: "Checkout Service", SourceLocator: "model/services.yaml#record:v1:high", UpdatedAt: 1},
			{NodeID: "svc-low", NotePath: "model/services.yaml", NodeRefJSON: `{"notePath":"model/services.yaml","kind":"embedded","nodeId":"record-v1-low","typeName":"Service"}`, NodeKind: "embedded", TypeName: "Service", Title: "Billing Helper", SourceLocator: "model/services.yaml#record:v1:low", UpdatedAt: 1},
			{NodeID: "svc-partial", NotePath: "model/services.yaml", NodeRefJSON: `{"notePath":"model/services.yaml","kind":"embedded","nodeId":"record-v1-partial","typeName":"Service"}`, NodeKind: "embedded", TypeName: "Service", Title: "Auth Gateway", SourceLocator: "model/services.yaml#record:v1:partial", UpdatedAt: 1},
			{NodeID: "col-match", NotePath: "model/collections.yaml", NodeRefJSON: `{"notePath":"model/collections.yaml","kind":"embedded","nodeId":"record-v1-col","typeName":"Collection"}`, NodeKind: "embedded", TypeName: "Collection", Title: "Ledger Store", SourceLocator: "model/collections.yaml#record:v1:col", UpdatedAt: 1},
		},
		RecordSearchTexts: []readmodel.RecordSearchText{
			{NodeID: "svc-high", NotePath: "model/services.yaml", Title: "Checkout Service", Body: "idempotent ledger settlement with idempotent ledger retry"},
			{NodeID: "svc-low", NotePath: "model/services.yaml", Title: "Billing Helper", Body: "records one idempotent ledger entry per invoice"},
			{NodeID: "svc-partial", NotePath: "model/services.yaml", Title: "Auth Gateway", Body: "handles idempotent tokens only"},
			{NodeID: "col-match", NotePath: "model/collections.yaml", Title: "Ledger Store", Body: "stores idempotent ledger snapshots"},
		},
	}))
	// Add a doc_section row with the same terms to verify it never leaks into record search.
	require.NoError(t, store.ReplaceIntelDocSections(ctx, "notes/design.md", nil, nil, []codeanchor.IntelFTSRow{{
		ItemType: "doc_section", ItemID: "notes/design.md#root", Path: "notes/design.md", Title: "Design", Body: "idempotent ledger note",
	}}))

	t.Run("exact term match and BM25 ranking within type", func(t *testing.T) {
		hits, err := store.SearchRecordNodeIDsByText(ctx, "idempotent ledger", []string{"Service"}, 10)
		require.NoError(t, err)
		require.Len(t, hits, 2)
		require.Equal(t, "svc-high", hits[0].NodeID, "higher term frequency ranks first")
		require.Equal(t, "model/services.yaml", hits[0].NotePath)
		require.Equal(t, "svc-low", hits[1].NodeID)
		require.Greater(t, hits[0].Score, 0.0)
		require.Greater(t, hits[1].Score, 0.0)
		require.GreaterOrEqual(t, hits[0].Score, hits[1].Score)
	})

	t.Run("multi-word AND excludes partial match", func(t *testing.T) {
		hits, err := store.SearchRecordNodeIDsByText(ctx, "idempotent tokens", []string{"Service"}, 10)
		require.NoError(t, err)
		require.Len(t, hits, 1)
		require.Equal(t, "svc-partial", hits[0].NodeID)
	})

	t.Run("type filtering spans requested types only", func(t *testing.T) {
		colHits, err := store.SearchRecordNodeIDsByText(ctx, "idempotent ledger", []string{"Collection"}, 10)
		require.NoError(t, err)
		require.Len(t, colHits, 1)
		require.Equal(t, "col-match", colHits[0].NodeID)
		require.Equal(t, "model/collections.yaml", colHits[0].NotePath)

		bothHits, err := store.SearchRecordNodeIDsByText(ctx, "idempotent ledger", []string{"Service", "Collection"}, 10)
		require.NoError(t, err)
		require.Len(t, bothHits, 3)

		limited, err := store.SearchRecordNodeIDsByText(ctx, "idempotent ledger", []string{"Service", "Collection"}, 1)
		require.NoError(t, err)
		require.Len(t, limited, 1)
	})

	t.Run("empty punctuation metadata and zero limit never widen", func(t *testing.T) {
		for _, q := range []string{"", "   ", "-- !!", "ontology_record", "services yaml"} {
			hits, err := store.SearchRecordNodeIDsByText(ctx, q, []string{"Service", "Collection"}, 10)
			require.NoError(t, err, q)
			require.Empty(t, hits, q)
		}
		hits, err := store.SearchRecordNodeIDsByText(ctx, "idempotent", nil, 10)
		require.NoError(t, err)
		require.Empty(t, hits)

		hits, err = store.SearchRecordNodeIDsByText(ctx, "idempotent", []string{"Service"}, 0)
		require.NoError(t, err)
		require.Empty(t, hits)
	})
}

func TestSearchTextWithPendingSnapshot(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	st, err := Open(currentSchemaTestDBPath(t, "text-search-pending.db"))
	require.NoError(t, err)
	defer func() { _ = st.Close() }()

	// Steady state reports no pending publication.
	res, err := st.SearchNotePathsByTextWithPending(ctx, "qz000001", []string{"Task"}, 5)
	require.NoError(t, err)
	require.Empty(t, res.Hits)
	require.False(t, res.Pending.Unbounded)
	require.Empty(t, res.Pending.Notes)

	// Unbounded pending state when reconciliation is open with no active checkpoint.
	_, err = st.ApplyOwnershipTransitions(ctx, []OwnershipTransition{{
		Path:   "tasks/t1.md",
		Target: OwnershipTargetNote,
		Note: &NoteSourceState{
			Title:             "T1",
			FormatID:          "markdown",
			ContentHash:       "h1",
			ProviderVersion:   "v1",
			ProjectionVersion: "p1",
			Status:            NoteProjectionStatusStale,
			ObservedAt:        10,
		},
	}})
	require.NoError(t, err)

	res, err = st.SearchNotePathsByTextWithPending(ctx, "qz000001", []string{"Task"}, 5)
	require.NoError(t, err)
	require.True(t, res.Pending.Unbounded)
	require.Empty(t, res.Pending.Notes)

	recRes, err := st.SearchRecordNodeIDsByTextWithPending(ctx, "qz000001", []string{"Service"}, 5)
	require.NoError(t, err)
	require.True(t, recRes.Pending.Unbounded)

	// Wordless queries never report pending publication.
	wordless, err := st.SearchNotePathsByTextWithPending(ctx, "-- !!", []string{"Task"}, 5)
	require.NoError(t, err)
	require.False(t, wordless.Pending.Unbounded)
	require.Empty(t, wordless.Pending.Notes)

	// Matching NotesHash alone without an ontology_readiness proof still
	// reports pending publication (e.g. a revert after an interrupted publish).
	metaState := NoteMetadataState{NotesHash: "hash-1", RawNotesHash: "raw-1", LoadedAt: 20, Ready: true}
	schemaState := OntologySchemaState{SchemaHash: "schema-1", NotesHash: "hash-1", MaterializationVersion: 1, LoadedAt: 20, Ready: true}
	require.NoError(t, st.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{State: metaState}))
	require.NoError(t, st.ApplyOntologyDelta(ctx, OntologyDelta{SchemaState: &schemaState}))

	hashOnly, err := st.SearchNotePathsByTextWithPending(ctx, "qz000001", []string{"Task"}, 5)
	require.NoError(t, err)
	require.True(t, hashOnly.Pending.Unbounded)

	// Once ontology_readiness is published, pending clears even before
	// ownership reconciliation is acknowledged.
	require.NoError(t, st.ApplyOntologyDelta(ctx, OntologyDelta{
		SchemaState: &schemaState,
		Readiness: &OntologyReadinessPublication{
			SchemaState:   schemaState,
			MetadataState: metaState,
			ProviderHash:  "provider-1",
			Validate:      func(OntologyReadinessSnapshot) (bool, error) { return true, nil },
		},
	}))

	converged, err := st.SearchNotePathsByTextWithPending(ctx, "qz000001", []string{"Task"}, 5)
	require.NoError(t, err)
	require.False(t, converged.Pending.Unbounded)
	require.Empty(t, converged.Pending.Notes)

	// Overflowing the 512-path checkpoint cap clears the checkpoint and falls
	// back to an unbounded pending report.
	bulk := make([]OwnershipTransition, 0, maxCheckpointPendingPaths+1)
	for i := range maxCheckpointPendingPaths + 1 {
		bulk = append(bulk, OwnershipTransition{
			Path:   fmt.Sprintf("tasks/t%04d.md", i),
			Target: OwnershipTargetNote,
			Note: &NoteSourceState{
				Title:             "Bulk",
				FormatID:          "markdown",
				ContentHash:       fmt.Sprintf("h-%d", i),
				ProviderVersion:   "v1",
				ProjectionVersion: "p1",
				Status:            NoteProjectionStatusStale,
				ObservedAt:        30,
			},
		})
	}
	_, err = st.ApplyOwnershipTransitions(ctx, bulk)
	require.NoError(t, err)

	overflow, err := st.SearchNotePathsByTextWithPending(ctx, "qz000001", []string{"Task"}, 5)
	require.NoError(t, err)
	require.True(t, overflow.Pending.Unbounded)
	require.Empty(t, overflow.Pending.Notes)
}
