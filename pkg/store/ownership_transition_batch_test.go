package store

import (
	"context"
	"database/sql"
	"fmt"
	"testing"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/stretchr/testify/require"
)

func TestApplyOwnershipTransitions_BatchesCurrentOwnershipAcrossParameterBoundary(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := newOwnershipTransitionStore(t)
	const noteCount = 901
	require.NoError(t, seedOwnershipBenchmarkNotes(ctx, store, noteCount))
	_, err := store.db.ExecContext(ctx, `
		INSERT INTO files(path, lang, hash, indexer_version, parse_status, mtime)
		VALUES ('notes/bench-0450.md', 'go', 'same', 'v1', 'ok', 1)
	`)
	require.NoError(t, err)

	source := &NoteSourceState{
		FormatID: "markdown", ContentHash: "same", ProviderVersion: "md-v1", ProjectionVersion: "root-v1",
		Status: NoteProjectionStatusCurrent, ObservedAt: 2,
	}
	transitions := make([]OwnershipTransition, 0, noteCount+2)
	for i := 0; i < noteCount; i++ {
		transitions = append(transitions, OwnershipTransition{
			Path: fmt.Sprintf("notes/bench-%04d.md", i), Target: OwnershipTargetNote, Note: source,
		})
	}
	transitions = append(transitions,
		OwnershipTransition{Path: "src/cold.go", Target: OwnershipTargetCode},
		OwnershipTransition{Path: "notes/missing.md", Target: OwnershipTargetUnowned},
	)

	result, err := store.ApplyOwnershipTransitions(ctx, transitions)
	require.NoError(t, err)
	require.Equal(t, []string{"notes/bench-0450.md", "notes/missing.md", "src/cold.go"}, result.TransitionedPaths)
	require.EqualValues(t, 1, result.ReconciliationGeneration)
	var notes, codeOwners int
	require.NoError(t, store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM notes`).Scan(&notes))
	require.NoError(t, store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM files`).Scan(&codeOwners))
	require.Equal(t, noteCount, notes)
	require.Zero(t, codeOwners)
}

func TestApplyOwnershipTransitions_CleansReverseIndexWithoutOwnerRootsAndPreservesSharedTarget(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := newOwnershipTransitionStore(t)
	const retiredPath = "src/missing-owner.go"
	const retainedPath = "src/retained.go"
	require.NoError(t, store.withWriteTx(ctx, func(tx *sql.Tx) error {
		for _, statement := range []string{
			`INSERT INTO intel_symbol_ref_files(file_id, path) VALUES (1, 'src/missing-owner.go'), (2, 'src/retained.go')`,
			`INSERT INTO intel_symbol_ref_targets(target_id, dst_lang, dst_pkg, dst_name, dst_fqn) VALUES
				(1, 'go', 'pkg', 'Shared', 'pkg.Shared'), (2, 'go', 'pkg', 'Orphan', 'pkg.Orphan')`,
			`INSERT INTO intel_symbol_refs(src_file_id, owner_fqn, ref_kind, dst_target_id) VALUES
				(1, 'missing.Owner', 'calls', 1), (1, 'missing.Owner', 'calls', 2), (2, 'retained.Owner', 'calls', 1)`,
			`INSERT INTO intel_import_refs(src_path, module) VALUES ('src/missing-owner.go', 'old')`,
			`INSERT INTO intel_module_defs(src_path, lang, module) VALUES ('src/missing-owner.go', 'go', 'old')`,
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	}))

	result, err := store.ApplyOwnershipTransitions(ctx, []OwnershipTransition{{Path: retiredPath, Target: OwnershipTargetUnowned}})
	require.NoError(t, err)
	require.Equal(t, []string{retiredPath}, result.TransitionedPaths)

	var retiredRefs, retainedRefs, targets, imports, modules int
	require.NoError(t, store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM intel_symbol_ref_files WHERE path = ?`, retiredPath).Scan(&retiredRefs))
	require.NoError(t, store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM intel_symbol_ref_files WHERE path = ?`, retainedPath).Scan(&retainedRefs))
	require.NoError(t, store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM intel_symbol_ref_targets`).Scan(&targets))
	require.NoError(t, store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM intel_import_refs WHERE src_path = ?`, retiredPath).Scan(&imports))
	require.NoError(t, store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM intel_module_defs WHERE src_path = ?`, retiredPath).Scan(&modules))
	require.Zero(t, retiredRefs)
	require.Equal(t, 1, retainedRefs)
	require.Equal(t, 1, targets, "the shared target remains while the unique target is pruned")
	require.Zero(t, imports)
	require.Zero(t, modules)
}

func TestApplyOwnershipTransitions_BatchesEffectiveReverseIndexCleanupAcrossParameterBoundary(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := newOwnershipTransitionStore(t)
	const pathCount = 901
	require.NoError(t, seedOwnershipBenchmarkReverseIndex(ctx, store, pathCount))
	var sharedTargetID int64
	require.NoError(t, store.db.QueryRowContext(ctx, `
		SELECT target_id FROM intel_symbol_ref_targets WHERE dst_fqn = 'bench.Target0000'
	`).Scan(&sharedTargetID))
	err := store.db.QueryRowContext(ctx, `
		INSERT INTO intel_symbol_ref_files(path) VALUES ('src/non-transitioned.go')
		RETURNING file_id
	`).Scan(new(int64))
	require.NoError(t, err)
	_, err = store.db.ExecContext(ctx, `
		INSERT INTO intel_symbol_refs(src_file_id, owner_fqn, ref_kind, dst_target_id)
		SELECT file_id, 'retained.Owner', 'calls', ?
		FROM intel_symbol_ref_files WHERE path = 'src/non-transitioned.go'
	`, sharedTargetID)
	require.NoError(t, err)

	transitions := make([]OwnershipTransition, pathCount)
	for i := range transitions {
		transitions[i] = OwnershipTransition{
			Path: fmt.Sprintf("notes/bench-%04d.md", i), Target: OwnershipTargetUnowned,
		}
	}
	result, err := store.ApplyOwnershipTransitions(ctx, transitions)
	require.NoError(t, err)
	require.Len(t, result.TransitionedPaths, pathCount)

	var transitionedFiles, transitionedRefs, remainingTargets, retainedRefs int
	require.NoError(t, store.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM intel_symbol_ref_files WHERE path LIKE 'notes/bench-%'
	`).Scan(&transitionedFiles))
	require.NoError(t, store.db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM intel_symbol_refs r
		JOIN intel_symbol_ref_files f ON f.file_id = r.src_file_id
		WHERE f.path LIKE 'notes/bench-%'
	`).Scan(&transitionedRefs))
	require.NoError(t, store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM intel_symbol_ref_targets`).Scan(&remainingTargets))
	require.NoError(t, store.db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM intel_symbol_refs r
		JOIN intel_symbol_ref_files f ON f.file_id = r.src_file_id
		WHERE f.path = 'src/non-transitioned.go' AND r.dst_target_id = ?
	`, sharedTargetID).Scan(&retainedRefs))
	require.Zero(t, transitionedFiles)
	require.Zero(t, transitionedRefs)
	require.Equal(t, 1, remainingTargets)
	require.Equal(t, 1, retainedRefs)
}

func TestApplyOwnershipTransitions_ReverseIndexCleanupRollsBackWithPendingGeneration(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := newOwnershipTransitionStore(t)
	const path = "src/rollback-missing-owner.go"
	require.NoError(t, store.withWriteTx(ctx, func(tx *sql.Tx) error {
		for _, statement := range []string{
			`INSERT INTO intel_symbol_ref_files(file_id, path) VALUES (1, 'src/rollback-missing-owner.go')`,
			`INSERT INTO intel_symbol_ref_targets(target_id, dst_lang, dst_pkg, dst_name, dst_fqn) VALUES (1, 'go', 'pkg', 'Rollback', 'pkg.Rollback')`,
			`INSERT INTO intel_symbol_refs(src_file_id, owner_fqn, ref_kind, dst_target_id) VALUES (1, 'rollback.Owner', 'calls', 1)`,
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	}))
	require.NoError(t, createOwnershipAbortTrigger(ctx, store, "before_batched_cleanup_generation", `
		CREATE TRIGGER before_batched_cleanup_generation
		BEFORE INSERT ON index_metadata
		WHEN NEW.key = 'ownership_reconciliation_generation'
		BEGIN SELECT RAISE(ABORT, 'injected batched cleanup rollback'); END;
	`))

	_, err := store.ApplyOwnershipTransitions(ctx, []OwnershipTransition{{Path: path, Target: OwnershipTargetUnowned}})
	require.ErrorContains(t, err, "injected batched cleanup rollback")
	for _, table := range []string{"intel_symbol_ref_files", "intel_symbol_ref_targets", "intel_symbol_refs"} {
		var count int
		require.NoError(t, store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&count))
		require.Equal(t, 1, count, table)
	}
	generation, pending, err := store.PendingOwnershipReconciliation(ctx)
	require.NoError(t, err)
	require.Zero(t, generation)
	require.False(t, pending)
}

func TestOwnershipRetiresMixedOwnersAcrossBatches(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store := newOwnershipTransitionStore(t)
	const count = 603
	paths := seedOwnershipProjectionRows(t, store, count)
	require.NoError(t, seedOwnershipBenchmarkReverseIndex(ctx, store, count))
	for _, stmt := range []string{
		`INSERT INTO files(path,lang,hash,indexer_version,parse_status,mtime)
		 SELECT path,'go','old','v1','ok',1 FROM notes WHERE id<600`,
		`INSERT INTO code_ref_files(path,mtime,size,content_hash,indexer_version,updated_at)
		 SELECT path,1,1,'old','v1',1 FROM notes WHERE id=600`,
		`INSERT INTO intel_code_anchors(id,anchor_id,path,lang,kind,symbol,start_byte,end_byte,start_line,end_line,fingerprint,updated_at)
		 SELECT id,'anchor:'||path,path,'go','func','Old',0,1,1,1,'old',1 FROM notes WHERE id<=600`,
		`INSERT INTO intel_edges(src_type,src_row_id,dst_type,dst_row_id,kind)
		 SELECT 'anchor',id,'anchor',id,'calls' FROM intel_code_anchors`,
		`INSERT INTO doc_links(src_type,src_path,dst_kind,dst_id,dst_path,updated_at)
		 SELECT 'code','external.go','anchor',anchor_id,path,1 FROM intel_code_anchors`,
		`INSERT INTO graph_anchor_scores(anchor_id,pagerank,updated_at) SELECT anchor_id,1,1 FROM intel_code_anchors`,
		`INSERT INTO code_link_inputs(src_path,lookup_key) SELECT path,'old' FROM intel_code_anchors`,
		`INSERT INTO note_anchors(note_id,anchor_id) VALUES (601,1)`,
		`INSERT INTO graph_doc_edges(src_path,dst_path,kind) VALUES ('notes/bench-0602.md','notes/bench-0000.md','wikilink')`,
	} {
		_, err := store.db.ExecContext(ctx, stmt)
		require.NoError(t, err, stmt)
	}
	for _, path := range []string{paths[0], paths[399], paths[400], paths[599]} {
		require.NoError(t, store.ReplaceRationaleForPath(ctx, path, []codeanchor.Rationale{{ID: "why:" + path, Path: path, Kind: codeanchor.RationaleNote, Content: "reason", Fingerprint: "old"}}))
	}
	var transitions []OwnershipTransition
	var roots []OntologyPublishedRoot
	var anchors []int64
	for i, path := range paths {
		roots = append(roots, OntologyPublishedRoot{NotePath: path, TypeName: "Report", FormatID: "markdown", NodeRefJSON: "{}"})
		anchors = append(anchors, int64(i+1))
		transition := OwnershipTransition{Path: path}
		switch i % 3 {
		case 0:
			transition.Target = OwnershipTargetCode
		case 1:
			transition.Target = OwnershipTargetUnowned
		case 2:
			transition.Target = OwnershipTargetNote
			transition.Note = ownershipTransitionNoteSource("replacement")
			transition.Note.ObservedAt = int64(i + 1)
		}
		transitions = append(transitions, transition)
	}
	result, err := store.ApplyOwnershipTransitions(ctx, transitions)
	require.NoError(t, err)
	require.Equal(t, paths, result.TransitionedPaths)
	require.Equal(t, roots, result.RetiredOntologyRoots)
	require.Equal(t, anchors, result.AffectedAnchorIDs)
	require.Equal(t, []string{"external.go", "inbound.go", "inbound.md"}, result.AffectedSourcePaths)
	require.EqualValues(t, 1, result.ReconciliationGeneration)
	requireOwnershipTableCount(t, store, 0,
		"anchors", "note_anchors", "note_tags", "files", "code_ref_files", "intel_code_anchors", "graph_anchor_scores",
		"intel_doc_sections", "intel_edges", "doc_links", "code_link_inputs", "graph_doc_edges", "graph_doc_scores",
		"intel_fts", "intel_fts_rowid", "intel_rationale", "intel_rationale_fts", "intel_rationale_fts_rowid",
		"ontology_nodes", "intel_chunks", "intel_embeddings", "ontology_node_embedding_state", "note_metadata_state",
		"intel_symbol_refs", "intel_symbol_ref_files", "intel_symbol_ref_targets")
	requireOwnershipTableCount(t, store, count/3, "notes", "note_projection_state")
	rows, err := store.DurableNoteMetadataRowsByPaths(ctx, paths)
	require.NoError(t, err)
	require.Len(t, rows, count/3)
	for i := 2; i < count; i += 3 {
		row := rows[paths[i]]
		require.Equal(t, "replacement", row.ContentHash)
		require.EqualValues(t, i+1, row.IndexedAt)
		require.EqualValues(t, i+1, row.Projection.UpdatedAt)
	}
}
