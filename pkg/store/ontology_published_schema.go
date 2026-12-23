package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// OntologySchemaFile is one authored schema file, named by its
// repository-relative path.
type OntologySchemaFile struct {
	Path string `json:"path"`
	SDL  []byte `json:"sdl"`
}

// OntologySchemaIdentity names the authored schema that produced the published
// ontology rows. A zero SchemaHash means the index has none saved.
type OntologySchemaIdentity struct {
	SchemaHash             string
	SourceHash             string
	MaterializationVersion int
}

// PublishedOntologySchema is the authored schema behind the published rows.
type PublishedOntologySchema struct {
	OntologySchemaIdentity
	Files []OntologySchemaFile
}

// describes reports whether schema built the rows state publishes.
func (schema PublishedOntologySchema) describes(state *OntologySchemaState) bool {
	return state != nil && state.SchemaHash == schema.SchemaHash && state.MaterializationVersion == schema.MaterializationVersion
}

// OntologyPublication is the schema state and the saved schema's identity from
// one snapshot. The state describes the latest sync, which records an invalid
// schema without replacing any row. The saved schema describes the rows.
type OntologyPublication struct {
	State OntologySchemaState
	Saved OntologySchemaIdentity
	// Rewrite names the rewrite that produced the rows, so an edit that was
	// published and then undone does not look like no rewrite at all.
	Rewrite string
}

// RowsSchemaHash returns the hash of the schema the published rows were built
// with, or "" when the index cannot name it.
func (p OntologyPublication) RowsSchemaHash() string {
	if p.Saved.SchemaHash != "" {
		return p.Saved.SchemaHash
	}
	if p.State.Ready {
		return p.State.SchemaHash
	}
	return ""
}

func createOntologyPublishedSchemaTable(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS ontology_published_schema (
			id INTEGER PRIMARY KEY CHECK (id = 1),
			schema_hash TEXT NOT NULL,
			source_hash TEXT NOT NULL,
			materialization_version INTEGER NOT NULL,
			files_json TEXT NOT NULL,
			rewrite TEXT NOT NULL
		);`)
	return err
}

// GetOntologyPublication reads which schema the published rows belong to.
func (s *Store) GetOntologyPublication(ctx context.Context) (OntologyPublication, error) {
	var out OntologyPublication
	var ready int
	err := s.db.QueryRowContext(ctx, `
		SELECT COALESCE(o.schema_hash, ''), COALESCE(o.notes_hash, ''), COALESCE(o.materialization_version, 0),
			COALESCE(o.loaded_at, 0), COALESCE(o.ready, 0), COALESCE(o.error_json, ''),
			COALESCE(p.schema_hash, ''), COALESCE(p.source_hash, ''), COALESCE(p.materialization_version, 0),
			COALESCE(p.rewrite, '')
		FROM (SELECT 1)
		LEFT JOIN (SELECT * FROM ontology_schema_state ORDER BY loaded_at DESC LIMIT 1) o ON 1
		LEFT JOIN ontology_published_schema p ON p.id = 1
	`).Scan(&out.State.SchemaHash, &out.State.NotesHash, &out.State.MaterializationVersion,
		&out.State.LoadedAt, &ready, &out.State.ErrorJSON,
		&out.Saved.SchemaHash, &out.Saved.SourceHash, &out.Saved.MaterializationVersion, &out.Rewrite)
	out.State.Ready = ready != 0
	return out, err
}

// PublishedOntologySchemaFiles returns the saved files for identity, or nil
// when the index no longer holds that schema.
func (s *Store) PublishedOntologySchemaFiles(ctx context.Context, identity OntologySchemaIdentity) ([]OntologySchemaFile, error) {
	var encoded string
	err := s.db.QueryRowContext(ctx, `
		SELECT files_json FROM ontology_published_schema
		WHERE id = 1 AND schema_hash = ? AND source_hash = ? AND materialization_version = ?
	`, identity.SchemaHash, identity.SourceHash, identity.MaterializationVersion).Scan(&encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var files []OntologySchemaFile
	if err := json.Unmarshal([]byte(encoded), &files); err != nil {
		return nil, fmt.Errorf("decode published ontology schema: %w", err)
	}
	return files, nil
}

// savePublishedOntologySchemaTx saves the schema the published rows were built
// with. A full rebuild wrote those rows in this transaction. Any other save can
// arrive after a newer publication, so it must match the published state, and it
// keeps the name of the rewrite whose rows it describes.
func savePublishedOntologySchemaTx(ctx context.Context, tx *sql.Tx, schema PublishedOntologySchema, fullRebuild bool) error {
	files, err := json.Marshal(schema.Files)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT OR REPLACE INTO ontology_published_schema (id, schema_hash, source_hash, materialization_version, files_json, rewrite)
		SELECT 1, ?1, ?2, ?3, ?4,
			COALESCE((SELECT rewrite FROM ontology_published_schema WHERE id = 1 AND NOT ?5), lower(hex(randomblob(8))))
		WHERE ?5 OR EXISTS (
			SELECT 1 FROM ontology_schema_state WHERE ready = 1 AND schema_hash = ?1 AND materialization_version = ?3)
	`, schema.SchemaHash, schema.SourceHash, schema.MaterializationVersion, string(files), fullRebuild)
	return err
}

// dropReplacedOntologySchemaTx removes a saved schema that no longer describes
// the rows. An invalid schema replaces no row, so it keeps the saved one.
func dropReplacedOntologySchemaTx(ctx context.Context, tx *sql.Tx, state OntologySchemaState) error {
	if !state.Ready {
		return nil
	}
	_, err := tx.ExecContext(ctx, `
		DELETE FROM ontology_published_schema WHERE schema_hash != ? OR materialization_version != ?
	`, state.SchemaHash, state.MaterializationVersion)
	return err
}
