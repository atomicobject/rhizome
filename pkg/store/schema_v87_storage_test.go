package store

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	embeddingstypes "github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/stretchr/testify/require"
)

func TestOpenV87KeepsRowsInTheRewrittenTables(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "v86.sqlite")
	old, err := openWithOptionsAtSchemaVersion(path, OpenOptions{}, 86)
	require.NoError(t, err)
	exec := func(store *Store, query string, args ...any) {
		t.Helper()
		_, err := store.db.ExecContext(ctx, query, args...)
		require.NoError(t, err)
	}
	for i := range 40 {
		note := fmt.Sprintf("notes/%02d.md", 40-i)
		text := strings.Repeat("t", 1300)
		exec(old, `INSERT INTO notes(id, path) VALUES (?, ?)`, i+1, note)
		exec(old, `INSERT INTO note_search_regions(note_id, ordinal, origin, region_kind, region_text, media_type, range_present, start_byte, end_byte)
			VALUES (?1, 0, 'authored', 'visible', ?2, 'text/markdown', 1, 0, ?1), (?1, 1, 'derived', 'supplemental', ?2, 'text/plain', 0, 0, 0)`, i+1, text)
		exec(old, `INSERT INTO ontology_note_assessments(note_path, declared_type, resolved_type, assessment_json, schema_hash, updated_at, has_issues, type_ambiguous)
			VALUES (?, 'Declared', 'Resolved', ?, 'schema', ?, ?, ?)`, note, text, i, i%2, i%3%2)
	}
	exec(old, `INSERT INTO intel_chunks(id, chunk_id, owner_id, owner_row_id, owner_type, chunk_family, ord, granularity, content_hash, start_byte, end_byte, updated_at)
		VALUES (1, 'chunk', 'notes/01.md', 40, 'doc_section', 'semantic', 0, 'section', 'hash', 0, 1, 1)`)
	require.NoError(t, old.UpsertEmbeddings(ctx, map[string]embeddingstypes.Embedding{"chunk": makeUnitEmbedding(4)}))
	exec(old, `INSERT INTO intel_embedding_cache(provider, model, dimensions, text_hash, vector, format) VALUES ('test', 'model', 2, 'text', X'0000803f00000000', 'v1')`)
	// Written last, because a change to a source table clears it.
	exec(old, `INSERT INTO ontology_readiness VALUES (1, 'schema', 'notes', 'raw', 1, 1, 1, 'provider', '')`)

	rows := func(store *Store, table, order string) []string {
		t.Helper()
		var columns string
		require.NoError(t, store.db.QueryRowContext(ctx, `SELECT group_concat('quote(' || name || ')') FROM (SELECT name FROM pragma_table_info(?) ORDER BY name)`, table).Scan(&columns))
		result, err := store.db.QueryContext(ctx, `SELECT json_array(`+columns+`) FROM `+table+` ORDER BY `+order)
		require.NoError(t, err)
		defer result.Close()
		out := []string{columns}
		for result.Next() {
			var row string
			require.NoError(t, result.Scan(&row))
			out = append(out, row)
		}
		require.NoError(t, result.Err())
		return out
	}
	tables := map[string]string{
		"note_search_regions": "note_id, ordinal", "ontology_note_assessments": "note_path",
		"ontology_readiness": "id", "intel_chunks": "id", "intel_embeddings": "chunk_id", "intel_embedding_cache": "text_hash",
	}
	before := map[string][]string{}
	for table, order := range tables {
		before[table] = rows(old, table, order)
		require.Greater(t, len(before[table]), 1, table)
	}
	require.NoError(t, old.Close())

	store, err := Open(path)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	for table, order := range tables {
		require.Equal(t, before[table], rows(store, table, order), table)
	}

	var vectors int
	require.NoError(t, store.db.QueryRowContext(ctx, `SELECT count(*) FROM intel_embeddings_vec_d4`).Scan(&vectors))
	require.Equal(t, 1, vectors)

	for range 2 {
		var dropped int
		require.NoError(t, store.db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type = 'index' AND name IN (
			'idx_note_search_terms_note', 'idx_graph_doc_edges_src', 'idx_intel_fts_rowid_item', 'idx_graph_doc_edges_confidence',
			'idx_ontology_note_state_schema', 'idx_ontology_note_assessments_resolved', 'idx_note_search_regions_kind')`).Scan(&dropped))
		require.Zero(t, dropped)
		// An open that has to validate the schema again must not bring them back.
		exec(store, `UPDATE rzm_migration_validation SET schema_fingerprint = 'outdated'`)
		require.NoError(t, store.Close())
		store, err = Open(path)
		require.NoError(t, err)
	}

	exec(store, `UPDATE ontology_note_assessments SET has_issues = 1 WHERE note_path = 'notes/01.md'`)
	require.Len(t, rows(store, "ontology_readiness", "id"), 1, "a changed assessment still clears readiness")
	exec(store, `DELETE FROM notes WHERE id = 1`)
	require.Len(t, rows(store, "note_search_regions", "note_id"), len(before["note_search_regions"])-2, "a deleted note still takes its regions")
	_, err = store.db.ExecContext(ctx, `INSERT INTO note_search_regions(note_id, ordinal, origin, region_kind, region_text, media_type, range_present, start_byte, end_byte)
		VALUES (2, 0, 'authored', 'visible', 'again', 'text/plain', 0, 0, 0)`)
	require.ErrorContains(t, err, "UNIQUE")
}
