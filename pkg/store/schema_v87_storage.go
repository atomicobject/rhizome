package store

import (
	"context"
	"database/sql"
	"fmt"
)

// rowidStorageTables hold about a kilobyte of text per row. WITHOUT ROWID keeps
// whole rows in the primary key's b-tree, where a row that long spills into a
// 4 KB page of its own, so these two tables used three times their data in pages.
var rowidStorageTables = []struct{ name, columns, definition string }{
	{
		name:    "ontology_note_assessments",
		columns: "note_path, declared_type, resolved_type, assessment_json, schema_hash, updated_at, has_issues, type_ambiguous",
		definition: `(
			note_path TEXT NOT NULL PRIMARY KEY,
			declared_type TEXT NOT NULL,
			resolved_type TEXT NOT NULL,
			assessment_json TEXT NOT NULL,
			schema_hash TEXT NOT NULL,
			updated_at INTEGER NOT NULL,
			has_issues INTEGER NOT NULL DEFAULT 0 CHECK (has_issues IN (0, 1)),
			type_ambiguous INTEGER NOT NULL DEFAULT 0 CHECK (type_ambiguous IN (0, 1))
		) STRICT`,
	},
	{
		name:    "note_search_regions",
		columns: "note_id, ordinal, origin, region_kind, region_text, media_type, range_present, start_byte, end_byte",
		definition: `(
			note_id INTEGER NOT NULL,
			ordinal INTEGER NOT NULL CHECK (ordinal >= 0),
			origin TEXT NOT NULL CHECK (origin IN ('authored', 'derived')),
			region_kind TEXT NOT NULL CHECK (region_kind IN ('visible', 'supplemental')),
			region_text TEXT NOT NULL CHECK (region_text != ''),
			media_type TEXT NOT NULL CHECK (media_type != ''),
			range_present INTEGER NOT NULL CHECK (range_present IN (0, 1)),
			start_byte INTEGER NOT NULL CHECK (start_byte >= 0),
			end_byte INTEGER NOT NULL CHECK (end_byte >= start_byte),
			PRIMARY KEY(note_id, ordinal),
			CHECK (range_present = 1 OR (start_byte = 0 AND end_byte = 0)),
			FOREIGN KEY(note_id) REFERENCES notes(id) ON DELETE CASCADE
		) STRICT`,
	},
}

// migrateCompactIndexStorage rewrites the tables above with rowids and drops
// indexes that no query needs. Three repeat the first columns of a primary key
// in the same row order. Two, and those the old tables had, start with a column
// that nothing searches.
func migrateCompactIndexStorage(ctx context.Context, tx *sql.Tx) error {
	var statements []string
	for _, index := range []string{
		"idx_note_search_terms_note", "idx_graph_doc_edges_src", "idx_intel_fts_rowid_item",
		"idx_graph_doc_edges_confidence", "idx_ontology_note_state_schema",
	} {
		statements = append(statements, "DROP INDEX IF EXISTS "+index)
	}
	for _, table := range rowidStorageTables {
		// Not ALTER TABLE RENAME, which fails when a view names the table.
		old := table.name + "_v86"
		statements = append(statements,
			"DROP TABLE IF EXISTS "+old,
			fmt.Sprintf("CREATE TABLE %s AS SELECT %s FROM %s", old, table.columns, table.name),
			"DROP TABLE "+table.name,
			"CREATE TABLE "+table.name+table.definition,
			fmt.Sprintf("INSERT INTO %s(%s) SELECT %s FROM %s", table.name, table.columns, table.columns, old),
			"DROP TABLE "+old)
	}
	// Dropping a table drops its triggers. Copied rows are not a change, so the
	// readiness triggers return only after the copy.
	for _, event := range []string{"INSERT", "UPDATE", "DELETE"} {
		statements = append(statements, ontologyReadinessTriggerSQL("ontology_note_assessments", event))
	}
	for _, statement := range statements {
		_, err := tx.ExecContext(ctx, statement)
		if isStoredDataError(err) {
			// Rows or views that already broke the old schema stop the copy. Drift
			// resets the domain, which rebuilds these tables and keeps paid vectors.
			return intelSchemaDrift("compact index storage: %w", err)
		}
		if err != nil {
			return fmt.Errorf("compact index storage: %w", err)
		}
	}
	return nil
}
