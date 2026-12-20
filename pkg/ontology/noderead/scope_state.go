package noderead

import (
	"context"
	"github.com/atomicobject/rhizome/pkg/ontology"
	semdb "github.com/atomicobject/rhizome/pkg/store"
)

// TypesByPaths returns cached ontology type rows for note paths.
func (s *Scope) TypesByPaths(ctx context.Context, pathsList []string) (map[string]semdb.OntologyNoteTypeRow, error) {
	if s == nil || s.service == nil || s.service.Store == nil {
		return map[string]semdb.OntologyNoteTypeRow{}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.typesByPathsLocked(ctx, pathsList)
}

func (s *Scope) typesByPathsLocked(ctx context.Context, pathsList []string) (map[string]semdb.OntologyNoteTypeRow, error) {
	pathsList = normalizeStrings(pathsList)
	missing := make([]string, 0, len(pathsList))
	out := make(map[string]semdb.OntologyNoteTypeRow, len(pathsList))
	for _, path := range pathsList {
		if s.typeRowsKnown[path] {
			s.diagnostics.TypeHits++
			if row, ok := s.typeRowsByPath[path]; ok {
				out[path] = row
			}
			continue
		}
		missing = append(missing, path)
	}
	if len(missing) > 0 {
		rows, err := s.service.Store.OntologyTypesByPaths(ctx, missing)
		if canceled := readCancellation(ctx, err); canceled != nil {
			return nil, canceled
		}
		if err != nil {
			return nil, err
		}
		s.diagnostics.TypeLoads++
		for _, path := range missing {
			s.typeRowsKnown[path] = true
			if row, ok := rows[path]; ok {
				s.typeRowsByPath[path] = row
				out[path] = row
			}
		}
	}
	return out, nil
}

// AssessmentsByPaths returns cached ontology validation assessments for note paths.
func (s *Scope) AssessmentsByPaths(ctx context.Context, pathsList []string) (map[string]*ontology.NoteAssessment, error) {
	if s == nil || s.service == nil || s.service.Store == nil {
		return map[string]*ontology.NoteAssessment{}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.assessmentsByPathsLocked(ctx, pathsList)
}

// IssueAssessmentsByPaths returns cached ontology validation assessments only
// for requested paths whose materialized has_issues flag is true (falling back
// to full assessment loading when materialized flags are unavailable or stale).
// Callers that only need field/relation issue checks skip decoding
// assessment_json for healthy notes.
func (s *Scope) IssueAssessmentsByPaths(ctx context.Context, pathsList []string) (map[string]*ontology.NoteAssessment, error) {
	if s == nil || s.service == nil || s.service.Store == nil {
		return map[string]*ontology.NoteAssessment{}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	pathsList = normalizeStrings(pathsList)
	if len(pathsList) == 0 {
		return map[string]*ontology.NoteAssessment{}, nil
	}
	if err := s.ensureIssueFlagsLocked(ctx, pathsList); err != nil {
		return nil, err
	}
	issuePaths := make([]string, 0)
	for _, path := range pathsList {
		if s.issueByPath[path] {
			issuePaths = append(issuePaths, path)
		}
	}
	if len(issuePaths) == 0 {
		return map[string]*ontology.NoteAssessment{}, nil
	}
	return s.assessmentsByPathsLocked(ctx, issuePaths)
}

// CurrentIssueAssessmentsByPaths returns assessments for requested paths that
// have issues. It reads every requested row in one batch, like
// AssessmentsByPaths, but while materialized flags are current it decodes only
// rows whose stored has_issues flag is set. Other rows stay raw in the scope,
// so a later AssessmentsByPaths call (for fix targets) decodes them from the
// same read. Stale or unavailable flags decode every requested row, and
// callers filter with ontology.AssessmentHasIssues.
func (s *Scope) CurrentIssueAssessmentsByPaths(ctx context.Context, pathsList []string) (map[string]*ontology.NoteAssessment, error) {
	if s == nil || s.service == nil || s.service.Store == nil {
		return map[string]*ontology.NoteAssessment{}, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	pathsList = normalizeStrings(pathsList)
	if len(pathsList) == 0 {
		return map[string]*ontology.NoteAssessment{}, nil
	}
	if !s.schemaStateLoaded {
		state, err := s.service.Store.GetOntologySchemaState(ctx)
		if err != nil {
			return nil, err
		}
		s.schemaState = state
		s.schemaStateLoaded = true
	}
	if !s.schemaState.Ready || s.schemaState.MaterializationVersion != ontology.OntologyMaterializationVersion {
		return s.assessmentsByPathsLocked(ctx, pathsList)
	}
	missing := make([]string, 0, len(pathsList))
	for _, path := range pathsList {
		if !s.assessmentKnown[path] {
			if _, deferred := s.deferredAssessmentRows[path]; !deferred {
				missing = append(missing, path)
			}
		}
	}
	if len(missing) > 0 {
		rows, err := s.service.Store.OntologyAssessmentsByPaths(ctx, missing)
		if canceled := readCancellation(ctx, err); canceled != nil {
			return nil, canceled
		}
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		s.diagnostics.AssessmentLoads++
		for _, path := range missing {
			if row, ok := rows[path]; ok {
				s.deferredAssessmentRows[path] = row
			} else {
				s.assessmentKnown[path] = true
			}
		}
	}
	issuePaths := make([]string, 0)
	for _, path := range pathsList {
		if row, deferred := s.deferredAssessmentRows[path]; deferred && row.HasIssues {
			issuePaths = append(issuePaths, path)
		} else if s.assessmentKnown[path] && ontology.AssessmentHasIssues(s.assessmentByPath[path]) {
			issuePaths = append(issuePaths, path)
		}
	}
	return s.assessmentsByPathsLocked(ctx, issuePaths)
}

func (s *Scope) assessmentsByPathsLocked(ctx context.Context, pathsList []string) (map[string]*ontology.NoteAssessment, error) {
	pathsList = normalizeStrings(pathsList)
	missing := make([]string, 0, len(pathsList))
	out := make(map[string]*ontology.NoteAssessment, len(pathsList))
	for _, path := range pathsList {
		if row, deferred := s.deferredAssessmentRows[path]; deferred {
			assessment, err := ontology.AssessmentFromJSON(row.AssessmentJSON)
			if err != nil {
				return nil, err
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			delete(s.deferredAssessmentRows, path)
			s.assessmentKnown[path] = true
			if assessment != nil {
				s.assessmentByPath[path] = assessment
			}
		}
		if s.assessmentKnown[path] {
			s.diagnostics.AssessmentHits++
			if assessment := s.assessmentByPath[path]; assessment != nil {
				out[path] = assessment
			}
			continue
		}
		missing = append(missing, path)
	}
	if len(missing) > 0 {
		rows, err := s.service.Store.OntologyAssessmentsByPaths(ctx, missing)
		if canceled := readCancellation(ctx, err); canceled != nil {
			return nil, canceled
		}
		if err != nil {
			return nil, err
		}
		s.diagnostics.AssessmentLoads++
		decoded := make(map[string]*ontology.NoteAssessment, len(rows))
		for _, path := range missing {
			row, ok := rows[path]
			if !ok {
				continue
			}
			assessment, err := ontology.AssessmentFromJSON(row.AssessmentJSON)
			if err != nil {
				return nil, err
			}
			decoded[path] = assessment
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		for _, path := range missing {
			s.assessmentKnown[path] = true
			if assessment := decoded[path]; assessment != nil {
				s.assessmentByPath[path] = assessment
				out[path] = assessment
			}
		}
	}
	return out, nil
}
