package store

import (
	"context"
	"database/sql"
)

// OntologyAssessmentFlagsByPaths reads materialized flags only for requested notes.
func (s *Store) OntologyAssessmentFlagsByPaths(ctx context.Context, paths []string) (map[string]OntologyAssessmentFlags, error) {
	paths = normalizeNonEmptyStrings(paths)
	out := make(map[string]OntologyAssessmentFlags, len(paths))
	if err := queryPathBatches(ctx, s.db, paths, `
		SELECT note_path, has_issues, type_ambiguous FROM ontology_note_assessments WHERE note_path IN (%s)
	`, func(rows *sql.Rows) error {
		var path string
		var flags OntologyAssessmentFlags
		if err := rows.Scan(&path, &flags.HasIssues, &flags.TypeAmbiguous); err != nil {
			return err
		}
		out[path] = flags
		return nil
	}); err != nil {
		return nil, err
	}
	return out, nil
}
