package store

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/stretchr/testify/require"
)

func seedOwnershipProjectionRows(t *testing.T, store *Store, count int) []string {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, seedOwnershipBenchmarkNotes(ctx, store, count))
	paths := make([]string, count)
	fts := make([]codeanchor.IntelFTSRow, count)
	for i := range paths {
		paths[i] = fmt.Sprintf("notes/bench-%04d.md", i)
		fts[i] = codeanchor.IntelFTSRow{ItemType: "doc_section", ItemID: "section:" + paths[i], Path: paths[i], Body: "original"}
	}
	require.NoError(t, store.withWriteTx(ctx, func(tx *sql.Tx) error {
		for _, stmt := range []string{
			`UPDATE notes SET indexer_version='kept'`,
			`INSERT INTO note_metadata_state(notes_hash,raw_notes_hash,loaded_at,ready) VALUES ('old','raw',1,1)`,
			`INSERT INTO note_tags SELECT id,'tag' FROM notes`,
			`INSERT INTO anchors(id,label,kind) SELECT id,path,'function' FROM notes`,
			`INSERT INTO note_anchors(note_id,anchor_id) SELECT id,id FROM notes`,
			`INSERT INTO graph_doc_edges(src_path,dst_path,kind) SELECT 'inbound.md',path,'wikilink' FROM notes`,
			`INSERT INTO graph_doc_scores(doc_path,doc_type,hub,authority,community,inbound,outbound,updated_at)
			 SELECT path,'note',1,1,'test',1,1,1 FROM notes`,
			`INSERT INTO doc_links(src_type,src_path,dst_kind,dst_path,updated_at) SELECT 'code','inbound.go','note',path,1 FROM notes`,
			`INSERT INTO intel_doc_sections(id,section_id,path,title,level,start_byte,end_byte,content,fingerprint,updated_at)
			 SELECT id,'section:'||path,path,'Title',1,0,1,'original','fingerprint',1 FROM notes`,
			`INSERT INTO intel_edges(src_type,src_row_id,dst_type,dst_row_id,kind)
			 SELECT 'doc_section',id,'doc_section',id,'related' FROM notes`,
			`INSERT INTO ontology_nodes(id,node_id,note_path,node_ref_json,node_kind,type_name,start_byte,end_byte,updated_at)
			 SELECT id,'node:'||path,path,'{}','NOTE','Report',0,1,1 FROM notes`,
			`INSERT INTO intel_chunks(id,chunk_id,owner_id,owner_row_id,owner_type,chunk_family,ord,granularity,content_hash,start_byte,end_byte,updated_at)
			 SELECT id,'chunk:'||path,'node:'||path,id,'ontology_node','default',0,'node','same',0,1,1 FROM notes`,
			`INSERT INTO intel_embeddings(chunk_row_id,chunk_id,norm,dimensions,created_at)
			 SELECT id,chunk_id,1,1,1 FROM intel_chunks`,
			`INSERT INTO ontology_node_embedding_state(chunk_id,node_id,note_path,type_name,node_kind,
			 embedding_schema_signature,node_structure_fingerprint,source_content_hash,chunk_text_hash,chunk_granularity,provider,model,updated_at)
			 SELECT 'chunk:'||path,'node:'||path,path,'Report','NOTE','schema','structure','same','text','node','provider','model',1 FROM notes`,
		} {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				return fmt.Errorf("%s: %w", stmt, err)
			}
		}
		return store.upsertIntelFTSRowsTx(ctx, tx, fts)
	}))
	return paths
}

func projectionUpgrade(path string) OwnershipTransition {
	return OwnershipTransition{Path: path, Target: OwnershipTargetNote, UpgradeProjectionInPlace: true, Note: &NoteSourceState{
		FormatID: "markdown", ContentHash: "same", ProviderVersion: "md-v1", ProjectionVersion: "root-v2", Status: NoteProjectionStatusCurrent, ObservedAt: 2,
	}}
}

func requireOwnershipTableCount(t *testing.T, store *Store, want int, tables ...string) {
	t.Helper()
	for _, table := range tables {
		var got int
		require.NoError(t, store.db.QueryRow("SELECT count(*) FROM "+table).Scan(&got))
		require.Equal(t, want, got, table)
	}
}

func TestOwnershipProjectionUpgradePreservesPublishedArtifacts(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	for _, count := range []int{1, 503} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			store := newOwnershipTransitionStore(t)
			paths := seedOwnershipProjectionRows(t, store, count)
			before, err := store.DurableNoteMetadataRowsByPaths(ctx, paths)
			require.NoError(t, err)
			require.Len(t, before, count)
			batch := make([]OwnershipTransition, count)
			for i, path := range paths {
				batch[i] = projectionUpgrade(path)
				batch[i].Note.ObservedAt = int64(i + 2)
				if i%2 != 0 {
					batch[i].Note.Status = NoteProjectionStatusStale
					batch[i].Note.ProviderVersion = "md-v2"
					batch[i].Note.ProjectionVersion = "root-v1"
				}
			}
			result, err := store.ApplyOwnershipTransitions(ctx, batch)
			require.NoError(t, err)
			require.Equal(t, OwnershipTransitionResult{TransitionedPaths: paths, ReconciliationGeneration: 1}, result)
			after, err := store.DurableNoteMetadataRowsByPaths(ctx, paths)
			require.NoError(t, err)
			for _, transition := range batch {
				want := before[transition.Path]
				want.Projection.ProviderVersion = transition.Note.ProviderVersion
				want.Projection.ProjectionVersion = transition.Note.ProjectionVersion
				want.Projection.Status = NoteProjectionStatusStale
				want.Projection.UpdatedAt = transition.Note.ObservedAt
				require.Equal(t, want, after[transition.Path])
			}
			requireOwnershipTableCount(t, store, count, "notes", "note_tags", "anchors", "note_anchors", "doc_links", "graph_doc_edges", "graph_doc_scores", "intel_doc_sections", "intel_edges", "intel_fts", "intel_fts_rowid", "ontology_nodes", "intel_chunks", "intel_embeddings", "ontology_node_embedding_state")
			requireOwnershipTableCount(t, store, 0, "note_metadata_state")
			generation, pending, err := store.PendingOwnershipReconciliation(ctx)
			require.NoError(t, err)
			require.True(t, pending)
			require.Equal(t, result.ReconciliationGeneration, generation)
		})
	}
}

func TestOwnershipProjectionUpgradeRejectsOwnerChangesAtomically(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	for name, stmt := range map[string]string{
		"changed hash":    `UPDATE notes SET content_hash='different' WHERE id=2`,
		"different bytes": `UPDATE notes SET content_hash='different' WHERE id=2; UPDATE note_projection_state SET source_content_hash='different' WHERE note_id=2`,
		"fatal":           `UPDATE note_projection_state SET status='fatal',diagnostic_code='failed',diagnostic_detail='failed' WHERE note_id=2`,
		"stale":           `UPDATE note_projection_state SET status='stale' WHERE note_id=2`,
		"code owner":      `INSERT INTO files(path,lang,parse_status) SELECT path,'go','ok' FROM notes WHERE id=2`,
		"format changed":  `UPDATE notes SET format_id='html' WHERE id=2`,
		"unindexed":       `UPDATE notes SET indexed_at=0 WHERE id=2`,
		"missing":         `DELETE FROM notes WHERE id=2`,
	} {
		t.Run(name, func(t *testing.T) {
			store := newOwnershipTransitionStore(t)
			require.NoError(t, seedOwnershipBenchmarkNotes(ctx, store, 2))
			_, err := store.db.ExecContext(ctx, stmt)
			require.NoError(t, err)
			result, err := store.ApplyOwnershipTransitions(ctx, []OwnershipTransition{
				{Path: "notes/bench-0000.md", Target: OwnershipTargetUnowned}, projectionUpgrade("notes/bench-0001.md"),
			})
			require.ErrorContains(t, err, "notes/bench-0001.md")
			require.Empty(t, result)
			requireOwnershipTableCount(t, store, 1, "notes WHERE path='notes/bench-0000.md'")
			generation, pending, err := store.PendingOwnershipReconciliation(ctx)
			require.NoError(t, err)
			require.Zero(t, generation)
			require.False(t, pending)
		})
	}
}

func TestOwnershipProjectionUpgradeValidationAndFixedPoint(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := newOwnershipTransitionStore(t)
	path := seedOwnershipProjectionRows(t, store, 1)[0]
	for _, invalid := range []OwnershipTransition{
		{Path: path, Target: OwnershipTargetCode, UpgradeProjectionInPlace: true},
		{Path: path, Target: OwnershipTargetNote, UpgradeProjectionInPlace: true},
		{Path: path, Target: OwnershipTargetNote, UpgradeProjectionInPlace: true, RefreshInPlace: true, Note: projectionUpgrade(path).Note},
		{Path: path, Target: OwnershipTargetNote, UpgradeProjectionInPlace: true, Note: &NoteSourceState{
			Status: NoteProjectionStatusFatal, DiagnosticCode: "invalid", DiagnosticDetail: "invalid", FormatID: "markdown", ContentHash: "same", ProviderVersion: "md-v1", ProjectionVersion: "root-v2",
		}},
	} {
		_, err := store.ApplyOwnershipTransitions(ctx, []OwnershipTransition{invalid})
		require.Error(t, err)
	}
	same := projectionUpgrade(path)
	same.Note.ProjectionVersion = "root-v1"
	for _, status := range []NoteProjectionStatus{NoteProjectionStatusCurrent, NoteProjectionStatusStale} {
		same.Note.Status = status
		result, err := store.ApplyOwnershipTransitions(ctx, []OwnershipTransition{same})
		require.NoError(t, err)
		require.Empty(t, result)
	}
	requireOwnershipTableCount(t, store, 1, "note_metadata_state", "intel_embeddings", "note_projection_state WHERE status='current' AND updated_at=1")
}

func TestOwnershipProjectionUpgradeMixedBatchRollbackAndPromotion(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := newOwnershipTransitionStore(t)
	paths := seedOwnershipProjectionRows(t, store, 5)
	batch := []OwnershipTransition{
		projectionUpgrade(paths[0]),
		{Path: paths[1], Target: OwnershipTargetCode},
		{Path: paths[2], Target: OwnershipTargetUnowned},
		{Path: paths[3], Target: OwnershipTargetNote, Note: ownershipTransitionNoteSource("changed")},
		{Path: paths[4], Target: OwnershipTargetNote, Note: &NoteSourceState{FormatID: "markdown", ContentHash: "same", ProviderVersion: "md-v1", ProjectionVersion: "root-v2", Status: NoteProjectionStatusFatal, DiagnosticCode: "invalid", DiagnosticDetail: "invalid", ObservedAt: 7}},
	}
	_, err := store.db.ExecContext(ctx, `CREATE TRIGGER abort_upgrade BEFORE INSERT ON index_metadata
		WHEN NEW.key='ownership_reconciliation_generation' BEGIN SELECT RAISE(ABORT,'generation failed'); END`)
	require.NoError(t, err)
	_, err = store.ApplyOwnershipTransitions(ctx, batch)
	require.ErrorContains(t, err, "generation failed")
	requireOwnershipTableCount(t, store, 5, "notes", "intel_embeddings", "note_projection_state WHERE status='current' AND projection_version='root-v1'")
	requireOwnershipTableCount(t, store, 1, "note_metadata_state")
	_, err = store.db.ExecContext(ctx, "DROP TRIGGER abort_upgrade")
	require.NoError(t, err)
	result, err := store.ApplyOwnershipTransitions(ctx, batch)
	require.NoError(t, err)
	require.Equal(t, paths, result.TransitionedPaths)
	require.EqualValues(t, 1, result.ReconciliationGeneration)
	require.Equal(t, []int64{2, 3, 4, 5}, result.AffectedAnchorIDs)
	require.Equal(t, []string{"inbound.go", "inbound.md"}, result.AffectedSourcePaths)
	require.Len(t, result.RetiredOntologyRoots, 4)
	for i, root := range result.RetiredOntologyRoots {
		require.Equal(t, paths[i+1], root.NotePath)
	}
	requireOwnershipTableCount(t, store, 1, "notes WHERE id=1 AND indexer_version='kept'", "note_projection_state WHERE note_id=1 AND status='stale'", "note_projection_state WHERE status='fatal' AND updated_at=7", "notes WHERE content_hash='changed'", "intel_doc_sections", "intel_embeddings", "ontology_nodes", "note_anchors", "doc_links", "graph_doc_edges", "intel_fts")
	requireOwnershipTableCount(t, store, 3, "notes", "note_projection_state")
	promotion := projectionUpgrade(paths[0])
	promotion.UpgradeProjectionInPlace = false
	result, err = store.ApplyOwnershipTransitions(ctx, []OwnershipTransition{promotion})
	require.NoError(t, err)
	require.Equal(t, paths[:1], result.TransitionedPaths)
	require.EqualValues(t, 2, result.ReconciliationGeneration)
	requireOwnershipTableCount(t, store, 1, "note_projection_state WHERE status='current' AND projection_version='root-v2'")
}

func TestOwnershipProjectionUpgradeMetadataPublication(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := newOwnershipTransitionStore(t)
	paths := seedOwnershipProjectionRows(t, store, 1)
	path := paths[0]
	result, err := store.ApplyOwnershipTransitions(ctx, []OwnershipTransition{projectionUpgrade(path)})
	require.NoError(t, err)
	rows, err := store.CurrentNoteMetadataRowsByPaths(ctx, paths)
	require.NoError(t, err)
	require.Empty(t, rows)
	require.NoError(t, store.ApplyNoteMetadataDelta(ctx, NoteMetadataDelta{
		State: NoteMetadataState{NotesHash: "new", RawNotesHash: "raw", LoadedAt: 3, Ready: true},
		Notes: []NoteMetadataRow{{
			Path: path, Title: "New projection", FormatID: "markdown", ContentHash: "same",
			Projection: NoteProjectionState{SourceContentHash: "same", ProviderVersion: "md-v1", ProjectionVersion: "root-v2", Status: NoteProjectionStatusCurrent, UpdatedAt: 3},
		}},
	}))
	rows, err = store.CurrentNoteMetadataRowsByPaths(ctx, paths)
	require.NoError(t, err)
	require.Equal(t, "New projection", rows[path].Title)
	require.Equal(t, NoteProjectionStatusCurrent, rows[path].Projection.Status)
	require.Equal(t, "root-v2", rows[path].Projection.ProjectionVersion)
	requireOwnershipTableCount(t, store, 1, "notes WHERE id=1", "intel_doc_sections", "note_anchors", "intel_embeddings", "ontology_node_embedding_state")
	generation, pending, err := store.PendingOwnershipReconciliation(ctx)
	require.NoError(t, err)
	require.True(t, pending)
	require.Equal(t, result.ReconciliationGeneration, generation)
}

func TestOwnershipScopedRefreshStillWithdrawsChangedVectors(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := newOwnershipTransitionStore(t)
	path := seedOwnershipProjectionRows(t, store, 1)[0]
	refresh := OwnershipTransition{Path: path, Target: OwnershipTargetNote, RefreshInPlace: true, Note: &NoteSourceState{
		FormatID: "markdown", ContentHash: "changed", ProviderVersion: "md-v1", ProjectionVersion: "root-v2", Status: NoteProjectionStatusCurrent, ObservedAt: 2,
	}}
	_, err := store.ApplyOwnershipTransitions(ctx, []OwnershipTransition{refresh})
	require.Error(t, err)
	refresh.Note.ProjectionVersion = "root-v1"
	_, err = store.ApplyOwnershipTransitions(ctx, []OwnershipTransition{refresh, {Path: "other", Target: OwnershipTargetUnowned}})
	require.Error(t, err)
	result, err := store.ApplyOwnershipTransitions(ctx, []OwnershipTransition{refresh})
	require.NoError(t, err)
	require.Equal(t, []string{path}, result.TransitionedPaths)
	requireOwnershipTableCount(t, store, 1, "notes", "note_anchors", "doc_links", "ontology_nodes", "note_projection_state WHERE status='stale'")
	requireOwnershipTableCount(t, store, 0, "intel_chunks", "intel_embeddings", "ontology_node_embedding_state", "note_metadata_state")
}

func TestOwnershipProjectionUpgradeMixedBatchInvalidatesUpgradedDependent(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := newOwnershipTransitionStore(t)
	paths := seedOwnershipProjectionRows(t, store, 2)
	upgraded, retiring := paths[0], paths[1]
	_, err := store.db.ExecContext(ctx, `
		INSERT INTO property_keys(property_id, property_name, updated_at) VALUES (1, 'aliases', 1);
		INSERT INTO note_property_values(note_id, property_id, source, value_text, value_norm, value_kind, is_list, list_ordinal)
			SELECT id, 1, 1, 'Ali', 'ali', 1, 1, 0 FROM notes WHERE path = ?;
		INSERT INTO ontology_node_field_value_dependencies(source_note_path, field_name, target_input_norm, resolved_target_note_path, updated_at)
			VALUES (?, 'owner', 'ali', ?, 1);
		INSERT INTO ontology_note_state(note_path, input_fingerprint, schema_hash, resolved_type, updated_at)
			VALUES (?, 'fp', 'schema', 'Report', 1);
	`, retiring, upgraded, retiring, upgraded)
	require.NoError(t, err)

	result, err := store.ApplyOwnershipTransitions(ctx, []OwnershipTransition{
		projectionUpgrade(upgraded),
		{Path: retiring, Target: OwnershipTargetNote, Note: &NoteSourceState{
			FormatID: "markdown", ContentHash: "same", ProviderVersion: "md-v1", ProjectionVersion: "root-v2",
			Status: NoteProjectionStatusFatal, DiagnosticCode: "invalid", DiagnosticDetail: "invalid", ObservedAt: 3,
		}},
	})
	require.NoError(t, err)
	require.Contains(t, result.AffectedSourcePaths, upgraded)
	requireOwnershipTableCount(t, store, 0, "ontology_note_state WHERE note_path='"+upgraded+"'")
}
