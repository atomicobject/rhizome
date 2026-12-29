package readindex

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	"github.com/atomicobject/rhizome/pkg/sqliteutil/migration"
)

const (
	// Keep in lockstep with pkg/store's Intel schema plan; differential tests in
	// this package verify both constants against a live store.Open database.
	IntelSchemaVersion     = 87
	IntelSchemaFingerprint = "intel-schema-v87-2026-12-25-index-storage"
)

type NoteProjectionStatus string

const (
	NoteProjectionStatusStale   NoteProjectionStatus = "stale"
	NoteProjectionStatusCurrent NoteProjectionStatus = "current"
	NoteProjectionStatusFatal   NoteProjectionStatus = "fatal"
)

type NoteMetadataState struct {
	NotesHash    string
	RawNotesHash string
	LoadedAt     int64
	Ready        bool
}

type NoteProjectionState struct {
	ProviderVersion   string
	ProjectionVersion string
	SourceContentHash string
	Status            NoteProjectionStatus
	DiagnosticCode    string
	DiagnosticDetail  string
	UpdatedAt         int64
}

type NoteMetadataRow struct {
	NoteID         int64
	Path           string
	Title          string
	ContentHash    string
	IndexerVersion string
	Mtime          int64
	Size           int64
	IndexedAt      int64
	FormatID       string
	Projection     NoteProjectionState
}

type NoteSearchRow struct {
	Type  string
	ID    string
	Path  string
	Title string
	Score float64
}

type Index struct {
	db *sql.DB
}

func OpenReadOnlyExisting(path string, ctx context.Context, pool sqliteutil.Options) (*Index, error) {
	if path == "" {
		return nil, errors.New("sqlite path is required")
	}
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	db, err := sqliteutil.OpenDSN(sqliteutil.DSNWithOptions(path, sqliteutil.DSNOptions{
		ReadOnly:   true,
		NoBusyWait: true,
	}), pool)
	if err != nil {
		return nil, err
	}
	idx := &Index{db: db}
	if err := idx.validateExistingSchema(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return idx, nil
}

func (idx *Index) DB() *sql.DB {
	if idx == nil {
		return nil
	}
	return idx.db
}

func (idx *Index) Close() error {
	if idx == nil || idx.db == nil {
		return nil
	}
	return idx.db.Close()
}

func (idx *Index) CheckIntegrity(ctx context.Context) error {
	return sqliteutil.QuickIntegrityCheck(ctx, idx.db)
}

func (idx *Index) GetNoteMetadataState(ctx context.Context) (NoteMetadataState, error) {
	row := idx.db.QueryRowContext(ctx, `
		SELECT notes_hash, COALESCE(raw_notes_hash, ''), loaded_at, ready
		FROM note_metadata_state
		ORDER BY loaded_at DESC
		LIMIT 1
	`)
	var state NoteMetadataState
	var ready int
	err := row.Scan(&state.NotesHash, &state.RawNotesHash, &state.LoadedAt, &ready)
	if errors.Is(err, sql.ErrNoRows) {
		return NoteMetadataState{}, nil
	}
	if err != nil {
		return NoteMetadataState{}, err
	}
	state.Ready = ready != 0
	return state, nil
}

func (idx *Index) CurrentNoteMetadataRows(ctx context.Context) ([]NoteMetadataRow, error) {
	state, err := idx.GetNoteMetadataState(ctx)
	if err != nil || !state.Ready || state.LoadedAt == 0 {
		return nil, err
	}
	rows, err := idx.db.QueryContext(ctx, `
		SELECT n.id, n.path, COALESCE(n.title, ''), COALESCE(n.content_hash, ''), COALESCE(n.indexer_version, ''),
			n.mtime, n.size, n.indexed_at, COALESCE(n.format_id, 'markdown'),
			COALESCE(p.provider_version, ''), COALESCE(p.projection_version, ''), COALESCE(p.source_content_hash, ''),
			COALESCE(p.status, 'stale'), COALESCE(p.diagnostic_code, ''), COALESCE(p.diagnostic_detail, ''), COALESCE(p.updated_at, 0)
		FROM notes n
		LEFT JOIN note_projection_state p ON p.note_id = n.id
		WHERE n.indexed_at > 0
		ORDER BY n.path
	`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []NoteMetadataRow
	for rows.Next() {
		var row NoteMetadataRow
		if err := rows.Scan(
			&row.NoteID, &row.Path, &row.Title, &row.ContentHash, &row.IndexerVersion,
			&row.Mtime, &row.Size, &row.IndexedAt, &row.FormatID,
			&row.Projection.ProviderVersion, &row.Projection.ProjectionVersion, &row.Projection.SourceContentHash,
			&row.Projection.Status, &row.Projection.DiagnosticCode, &row.Projection.DiagnosticDetail, &row.Projection.UpdatedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (idx *Index) SearchNoteFTS(ctx context.Context, query string, limit int) ([]NoteSearchRow, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, fmt.Errorf("query cannot be empty")
	}
	if limit <= 0 {
		limit = 25
	}
	if err := idx.ensureIntelTables(ctx); err != nil {
		return nil, err
	}

	baseExpr, digitExpr := sqliteutil.FTS5QueryPartsFromText(query)
	if baseExpr == "" {
		return nil, nil
	}
	baseQuery := `{path title body} : (` + baseExpr + `) NOT item_type : "ontology_note_intro"`

	// Match pkg/store's note-filtered BM25 weights (path 0.15, title 1.2, body 2.5),
	// digit gating (digit credit only when a base word matches title or body),
	// supplemental region downweighting (0.55 on negative BM25 scores), and tie-breaks.
	var (
		rawCTE string
		args   []any
	)
	const noteTypesClause = `item_type IN ('doc_section', 'note_region_visible', 'note_region_supplemental', 'ontology_record')`
	if digitExpr == "" {
		rawCTE = `
		WITH raw_hits AS (
			SELECT
				rowid,
				item_type,
				item_id,
				path,
				title,
				bm25(intel_fts, 0.0, 0.0, 0.15, 1.2, 2.5) AS raw_score
			FROM intel_fts
			WHERE intel_fts MATCH ?
			  AND ` + noteTypesClause + `
		)`
		args = []any{baseQuery, limit, limit}
	} else {
		digitEligibleQuery := "({title body} : (" + baseExpr + ")) AND ({path title body} : (" + digitExpr + "))"
		baseAndDigitQuery := `{path title body} : ((` + baseExpr + `) AND (` + digitExpr + `)) NOT item_type : "ontology_note_intro"`
		rawCTE = `
		WITH digit_eligible AS MATERIALIZED (
			SELECT rowid AS id
			FROM intel_fts
			WHERE intel_fts MATCH ?
		), raw_hits AS (
			SELECT
				rowid,
				item_type,
				item_id,
				path,
				title,
				bm25(intel_fts, 0.0, 0.0, 0.15, 1.2, 2.5) AS raw_score
			FROM intel_fts
			-- Unary plus keeps each branch one FTS scan instead of restarting BM25 per rowid.
			WHERE intel_fts MATCH ?
			  AND +rowid NOT IN (SELECT id FROM digit_eligible)
			  AND ` + noteTypesClause + `
			UNION ALL
			SELECT
				rowid,
				item_type,
				item_id,
				path,
				title,
				bm25(intel_fts, 0.0, 0.0, 0.15, 1.2, 2.5) AS raw_score
			FROM intel_fts
			WHERE intel_fts MATCH ?
			  AND +rowid IN (SELECT id FROM digit_eligible)
			  AND ` + noteTypesClause + `
		)`
		args = []any{digitEligibleQuery, baseQuery, baseAndDigitQuery, limit, limit}
	}
	statement := rawCTE + `, hits AS (
			SELECT *,
				CASE item_type
					WHEN 'note_region_supplemental' THEN raw_score * 0.55
					ELSE raw_score
				END AS score
			FROM raw_hits
			ORDER BY score, path, title, item_type, item_id
			LIMIT ?
		)
		SELECT
			h.item_type,
			h.item_id,
			h.path,
			COALESCE(a.symbol, d.title, h.title) AS title,
			h.score
		FROM hits h
		LEFT JOIN intel_code_anchors a ON a.anchor_id = h.item_id
		LEFT JOIN intel_doc_sections d ON d.section_id = h.item_id
		ORDER BY h.score, h.path, title
		LIMIT ?
	`
	rows, err := idx.db.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []NoteSearchRow
	for rows.Next() {
		var row NoteSearchRow
		if err := rows.Scan(&row.Type, &row.ID, &row.Path, &row.Title, &row.Score); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

func (idx *Index) validateExistingSchema(ctx context.Context) error {
	plan := migration.DomainPlan{
		Domain:            migration.DomainIntel,
		Target:            IntelSchemaVersion,
		SchemaFingerprint: IntelSchemaFingerprint,
	}
	valid, _, err := migration.ProbeValidatedDomain(ctx, idx.db, plan)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) || isSchemaError(err) || sqliteutil.IsCorruptError(err) {
			return &migration.ErrSchemaDrift{Domain: migration.DomainIntel, Err: err}
		}
		// Operational errors such as cancellation or SQLITE_DENY do not prove schema drift.
		return err
	}
	if !valid {
		return &migration.ErrSchemaDrift{
			Domain: migration.DomainIntel,
			Err:    errors.New("current validated schema proof is unavailable"),
		}
	}
	return nil
}

func (idx *Index) ensureIntelTables(ctx context.Context) error {
	if _, err := idx.db.ExecContext(ctx, `SELECT 1 FROM intel_code_anchors LIMIT 1`); err != nil {
		return fmt.Errorf("intel tables unavailable (run `rzm index`): %w", err)
	}
	if _, err := idx.db.ExecContext(ctx, `SELECT 1 FROM intel_edges LIMIT 1`); err != nil {
		return fmt.Errorf("intel edges unavailable (run `rzm index`): %w", err)
	}
	if _, err := idx.db.ExecContext(ctx, `SELECT 1 FROM intel_fts LIMIT 1`); err != nil {
		return fmt.Errorf("intel FTS unavailable (run `rzm index`): %w", err)
	}
	return nil
}

func isSchemaError(err error) bool {
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "no such column"),
		strings.Contains(msg, "no such table"),
		strings.Contains(msg, "malformed database schema"),
		strings.Contains(msg, "views may not be indexed"),
		strings.Contains(msg, "cannot add a column"),
		strings.Contains(msg, "cannot alter table"),
		strings.Contains(msg, "is a view"):
		return true
	default:
		return false
	}
}
