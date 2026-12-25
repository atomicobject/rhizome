package store

import "context"

// MalformedNoteSource is an indexed note whose authored metadata, or whole
// source when Fatal, did not parse, so its rows can lack its type and fields.
type MalformedNoteSource struct {
	Path string
	// TypeName is the type the note resolved to without that metadata; empty when none.
	TypeName string
	Fatal    bool
}

// CROSS JOIN keeps the malformed notes driving; the planner otherwise scans every note.
const malformedNoteSourcesSQL = `
	WITH malformed AS (
		SELECT note_id FROM note_projection_diagnostics WHERE affected_operation = 'metadata_read'
		UNION
		SELECT note_id FROM note_projection_state WHERE status = 'fatal'
	)
	SELECT n.path, COALESCE(t.type_name, ''), p.status = 'fatal'
	FROM malformed m
	CROSS JOIN note_projection_state p ON p.note_id = m.note_id
	CROSS JOIN notes n ON n.id = m.note_id
	LEFT JOIN ontology_note_types t ON t.note_path = n.path
	WHERE n.indexed_at > 0
	ORDER BY n.path`

// MalformedNoteSources lists every such note by path. It reads the recorded
// projection diagnostics, so its cost follows the malformed notes, not the vault.
func (s *Store) MalformedNoteSources(ctx context.Context) ([]MalformedNoteSource, error) {
	rows, err := s.db.QueryContext(ctx, malformedNoteSourcesSQL)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MalformedNoteSource
	for rows.Next() {
		var source MalformedNoteSource
		if err := rows.Scan(&source.Path, &source.TypeName, &source.Fatal); err != nil {
			return nil, err
		}
		out = append(out, source)
	}
	return out, rows.Err()
}
