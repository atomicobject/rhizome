package query

import (
	"context"
	"fmt"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"strconv"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/vektah/gqlparser/v2/ast"
)

func (e *executor) resolveSectionStructuralField(ctx context.Context, node *sectionRecord, field *ontoschema.Field, set ast.SelectionSet, path []string, first int) (any, bool) {
	if node == nil {
		return nil, true
	}
	if field.Record != nil && field.Record.References != nil {
		return &pendingRecordReferences{node: node, field: field, set: set, path: append([]string(nil), path...), first: first}, true
	}
	values := node.fieldValues(field, node.PropertyCase)
	if field.Required && len(values) == 0 && (!field.List || !node.hasFieldValue(field, node.PropertyCase)) {
		e.addError(path, fmt.Sprintf("required relation %s.%s is missing", node.TypeName, field.Name))
		return nil, false
	}
	if !field.List && len(values) > 1 {
		e.addError(path, fmt.Sprintf("field %s.%s has multiple values but is declared as singular", node.TypeName, field.Name))
		return nil, false
	}
	targetTypes := e.possibleConcreteTypes(field.TypeName)
	targetNeeds := e.compileNoteSelectionNeeds(set, targetTypes, nil, nil)
	if targetNeeds != nil {
		targetNeeds.NeedTypes = true
	}

	// For catalog-backed sections, reuse indexed target resolution when present
	// and batch-hydrate targets with selective needs, while still preserving
	// exact link_target_missing and wrong_target_type warnings.
	var indexedRows []readmodel.FieldValueRow
	if node.indexedFieldsLoaded && (e.deps.ReadOverlay == nil || e.deps.ReadOverlay.Empty()) {
		indexedRows = node.indexedFields[strings.ToLower(strings.TrimSpace(field.Name))]
	}
	resolvedPaths := make([]string, len(values))
	seedTypes := make(map[string]semdb.OntologyNoteTypeRow)
	needCache := false
	for i, raw := range values {
		targetPath := ""
		if len(indexedRows) > 0 {
			for _, row := range indexedRows {
				if strings.TrimSpace(row.ValueText) == raw && strings.TrimSpace(row.TargetNotePath) != "" {
					targetPath = strings.TrimSpace(row.TargetNotePath)
					if dstType := strings.TrimSpace(row.TargetTypeName); dstType != "" {
						seedTypes[targetPath] = semdb.OntologyNoteTypeRow{NotePath: targetPath, TypeName: dstType}
					}
					break
				}
			}
		}
		resolvedPaths[i] = targetPath
		if targetPath == "" {
			needCache = true
		}
	}
	if needCache {
		cache, err := e.notePathCacheForSections(ctx)
		if err != nil {
			e.addError(path, err.Error())
			return nil, false
		}
		for i, raw := range values {
			if resolvedPaths[i] != "" {
				continue
			}
			if target, ok := ontology.ResolveLinkValue(cache, raw, node.Note.Path); ok {
				resolvedPaths[i] = target.Path
			}
		}
	}

	// Resolve candidate identities and types first so capped link lists (first)
	// and wrong-type targets never hydrate properties, tags, or catalog fields
	// for targets that will be discarded.
	candidatePaths := make([]string, 0, len(resolvedPaths))
	for _, targetPath := range resolvedPaths {
		if targetPath != "" {
			candidatePaths = append(candidatePaths, targetPath)
		}
	}
	e.loaders.seedNoteTypes(seedTypes)
	typeByPath := make(map[string]*noteRecord, len(candidatePaths))
	if len(candidatePaths) > 0 {
		if stored, err := e.loaders.scope.StoredNotePaths(ctx, candidatePaths); err == nil {
			idx := 0
			for i, targetPath := range resolvedPaths {
				if targetPath != "" {
					resolvedPaths[i] = stored[idx]
					candidatePaths[idx] = stored[idx]
					idx++
				}
			}
		}
		typeRecords, err := e.loaders.recordsForPathsWithFields(ctx, candidatePaths, &noderead.NoteHydrateFields{NeedTypes: true})
		if err != nil {
			e.addError(path, err.Error())
			return nil, false
		}
		for _, rec := range typeRecords {
			if rec != nil {
				typeByPath[rec.Path] = rec
			}
		}
	}

	// A value that is missing, untyped or another type is left out with a
	// warning, as note-level links are; workspace links keep its outcome.
	selectedPaths := make([]string, 0, len(values))
	truncated := false
	for i, raw := range values {
		targetPath := resolvedPaths[i]
		if field.List && first > 0 && len(selectedPaths) == first {
			if targetPath != "" {
				if record := typeByPath[targetPath]; record != nil && sectionLinkTypeMatchesOrImplements(e.schema, record.TypeName, field.TypeName) {
					truncated = true
					break
				}
			}
			continue
		}
		if targetPath == "" {
			e.addWarning(path, "link_target_missing", fmt.Sprintf("field %s.%s target %q does not resolve to a note", node.TypeName, field.Name, raw))
			continue
		}
		record := typeByPath[targetPath]
		resolvedType := ""
		if record != nil {
			resolvedType = strings.TrimSpace(record.TypeName)
		}
		if record == nil || !sectionLinkTypeMatchesOrImplements(e.schema, record.TypeName, field.TypeName) {
			if resolvedType == "" {
				resolvedType = "untyped note"
			}
			e.addWarning(path, "wrong_target_type", fmt.Sprintf("field %s.%s expects %s but %q resolves to %s", node.TypeName, field.Name, field.TypeName, raw, resolvedType))
			continue
		}
		selectedPaths = append(selectedPaths, targetPath)
	}

	hydratedByPath := typeByPath
	if len(selectedPaths) > 0 && noteHydrateFieldsNeedsMoreThanTypes(targetNeeds) {
		hydrated, err := e.loaders.recordsForPathsWithFields(ctx, selectedPaths, targetNeeds)
		if err != nil {
			e.addError(path, err.Error())
			return nil, false
		}
		hydratedByPath = make(map[string]*noteRecord, len(hydrated))
		for _, rec := range hydrated {
			if rec != nil {
				hydratedByPath[rec.Path] = rec
			}
		}
	}

	records := make([]*noteRecord, 0, len(selectedPaths))
	for _, targetPath := range selectedPaths {
		if rec := hydratedByPath[targetPath]; rec != nil {
			records = append(records, rec)
		}
	}
	if field.List {
		if first > 0 && truncated {
			e.addTruncation(path, len(records), first)
		}
		return e.resolveNodeList(ctx, records, set, path), true
	}
	if len(records) == 0 {
		if field.Required {
			e.addError(path, fmt.Sprintf("required relation %s.%s has no %s target", node.TypeName, field.Name, field.TypeName))
			return nil, false
		}
		return nil, true
	}
	return e.resolveNodeSelectionSet(ctx, records[0], set, path), true
}

func noteHydrateFieldsNeedsMoreThanTypes(f *noderead.NoteHydrateFields) bool {
	if f == nil {
		return true
	}
	return f.NeedMetadata || f.AllProperties || len(f.OnlyProperties) > 0 ||
		f.NeedTags || f.NeedIssues || f.NeedTitleRole || len(f.CatalogFields) > 0
}

// resolveSectionScalarField reads an inline-property scalar/enum declared on a
// section type. It honors enum membership against the schema and mirrors the
// "required when missing" error shape used by resolveScalarField for note
// fields, but it does not consult the assessment cache — section scalar
// issues already surface via assessNestedSectionIssues at index time, and
// reusing the assessment here would require a nested lookup path.
func (e *executor) resolveSectionScalarField(ctx context.Context, node *sectionRecord, field *ontoschema.Field, path []string) (any, bool) {
	if node == nil {
		return nil, true
	}
	values, err := e.sectionScalarValues(ctx, node, field)
	if err != nil {
		e.addError(path, err.Error())
		return nil, false
	}
	if field.Required && len(values) == 0 && (!field.List || !node.hasFieldValue(field, node.PropertyCase)) {
		e.addError(path, fmt.Sprintf("required field %s.%s is missing", node.TypeName, field.Name))
		return nil, false
	}
	if !field.List && len(values) > 1 {
		e.addError(path, fmt.Sprintf("field %s.%s has multiple values but is declared as singular", node.TypeName, field.Name))
		return nil, false
	}
	validValues, invalidValue, hasInvalid := validateSectionScalarValues(values, field, e.schema)
	if hasInvalid {
		if field.Required {
			e.addError(path, fmt.Sprintf("field %s value %q does not match %s", field.Name, invalidValue, field.TypeName))
			return nil, false
		}
		return nil, true
	}
	return fieldValue(field, validValues), true
}

// sectionScalarValues reads an identifier of a section matched from source text
// through the projection that also builds the index. The projection derives an
// unwritten identifier and normalizes a written one, which the text alone cannot.
func (e *executor) sectionScalarValues(ctx context.Context, node *sectionRecord, field *ontoschema.Field) ([]string, error) {
	if field.IsIdentifier && node.Projection == nil && node.catalogRef.IsZero() {
		projection, err := e.projectSectionRecord(ctx, node)
		if err != nil {
			return nil, err
		}
		// An ambiguous schema can project the section as another type.
		if projection != nil && projection.ResolvedType == node.TypeName {
			return normalizeStrings(projection.Fields[field.Name].Values), nil
		}
	}
	return node.fieldValues(field, node.PropertyCase), nil
}

// validateSectionScalarValues mirrors the note-field assessment rules for
// section inline properties: any invalid raw value suppresses the field for
// optional selections and becomes a GraphQL error for required selections.
func validateSectionScalarValues(values []string, field *ontoschema.Field, schema *ontoschema.Schema) ([]string, string, bool) {
	if len(values) == 0 || field == nil {
		return values, "", false
	}
	valid := make([]string, 0, len(values))
	for _, raw := range values {
		if !(field.Record != nil && (field.TypeName == "String" || field.TypeName == "ID")) && !sectionScalarValueMatchesType(raw, field, schema) {
			return nil, raw, true
		}
		valid = append(valid, raw)
	}
	return valid, "", false
}

func sectionScalarValueMatchesType(raw string, field *ontoschema.Field, schema *ontoschema.Schema) bool {
	raw = strings.TrimSpace(raw)
	switch field.Kind {
	case ontoschema.FieldKindEnum:
		if schema == nil {
			return true
		}
		members := ontoschema.EnumValuesSet(schema, field.TypeName)
		if len(members) == 0 {
			return true
		}
		_, ok := members[raw]
		return ok
	case ontoschema.FieldKindScalar:
		switch field.TypeName {
		case "String", "ID":
			return raw != ""
		case "URL":
			return obsidian.AnalyzePropertyValue(raw).ValueType == "url"
		case "Date":
			return obsidian.AnalyzePropertyValue(raw).ValueType == "date"
		case "DateTime":
			return obsidian.AnalyzePropertyValue(raw).ValueType == "datetime"
		case "Int":
			_, err := strconv.ParseInt(raw, 10, 64)
			return err == nil
		case "Float":
			_, ok := ontoschema.ParseScalar(field, raw)
			return ok
		case "Boolean":
			_, err := strconv.ParseBool(strings.ToLower(raw))
			return err == nil
		default:
			return raw != ""
		}
	default:
		return true
	}
}

func (e *executor) resolveScalarField(ctx context.Context, node *noteRecord, field *ontoschema.Field, path []string) (any, bool) {
	values := node.fieldValues(field)
	var fieldAssessment ontology.FieldAssessment
	var hasFieldAssessment bool
	if e.readOverlayTouchesPath(node.Path) || (node.TypeName == "" && field.Kind == ontoschema.FieldKindScalar && field.TypeName == "Float") {
		if field.SourcePath != "" {
			raw, present := ontoschema.FrontmatterPathValue(node.Frontmatter, field.SourcePath)
			fieldAssessment = ontology.AssessScalarFieldSource(node.Path, node.TypeName, field, e.schema, raw, present)
		} else {
			fieldAssessment = ontology.AssessScalarFieldValues(node.Path, node.TypeName, field, e.schema, values, node.hasField(field))
		}
		hasFieldAssessment = true
	} else {
		assessment := e.noteIssueAssessment(ctx, node.Path)
		fieldAssessment, hasFieldAssessment = assessment.Field(field.Name)
	}
	if hasFieldAssessment && len(fieldAssessment.ValidValues) > 0 {
		values = append([]string(nil), fieldAssessment.ValidValues...)
	}
	if hasFieldAssessment && len(fieldAssessment.Issues) > 0 {
		if field.Required {
			e.addError(path, fieldAssessment.Issues[0].Message)
			return nil, false
		}
		return nil, true
	}
	if field.Required && len(values) == 0 && (!field.List || !node.hasField(field)) {
		e.addError(path, fmt.Sprintf("required field %s.%s is missing", node.TypeName, field.Name))
		return nil, false
	}
	return fieldValue(field, values), true
}

func (e *executor) readOverlayTouchesPath(notePath string) bool {
	overlay := e.deps.ReadOverlay
	if overlay == nil {
		return false
	}
	path := strings.TrimSpace(notePath)
	if path == "" {
		return false
	}
	if _, ok := overlay.Notes[path]; ok {
		return true
	}
	if _, ok := overlay.UpdatedContentByPath[path]; ok {
		return true
	}
	for _, touched := range overlay.TouchedPaths {
		if strings.TrimSpace(touched) == path {
			return true
		}
	}
	return false
}

func (e *executor) resolveStructuralField(ctx context.Context, node *noteRecord, field *ontoschema.Field, set ast.SelectionSet, path []string, first int) (any, bool) {
	// Docs: [[ontology-graphql-query-contract]] keeps
	// @link fields on structural ontology edges instead of ambient note links.
	var rawRows []semdb.OntologyEdgeRow
	truncated := false
	if prefetched, ok := e.structuralRelations[node.Path][relationCacheName(field.Name, first)]; ok {
		rawRows = prefetched.rows
		truncated = prefetched.truncated
	} else {
		grouped, err := e.loaders.structuralEdges(ctx, []string{node.Path}, field.Name)
		if err != nil {
			e.addError(path, err.Error())
			return nil, false
		}
		rawRows = grouped[node.Path]
	}
	rows, clipped := e.firstEdgeRows(dedupeOntologyEdgeRows(rawRows), field.TypeName, first)
	truncated = truncated || clipped
	records, err := e.edgeRecordsWithNeeds(ctx, rows, set, field.TypeName)
	if err != nil {
		e.addError(path, err.Error())
		return nil, false
	}
	records = e.filterRecordsByType(records, field.TypeName)
	var relationAssessment ontology.RelationAssessment
	var hasRelationAssessment bool
	if field.Required && len(records) == 0 {
		assessment := e.noteIssueAssessment(ctx, node.Path)
		relationAssessment, hasRelationAssessment = assessment.Relation(field.Name)
	}
	if field.List {
		if field.Required && len(records) == 0 && relationAssessmentHasStrictIssue(hasRelationAssessment, relationAssessment) {
			e.addError(path, relationAssessment.Issues[0].Message)
			return nil, false
		}
		if field.Required && len(records) == 0 && !node.hasField(field) {
			e.addError(path, fmt.Sprintf("required relation %s.%s is missing", node.TypeName, field.Name))
			return nil, false
		}
		if first > 0 && truncated {
			e.addTruncation(path, len(records), first)
		}
		return e.resolveNodeList(ctx, records, set, path), true
	}
	if len(records) == 0 {
		if field.Required && relationAssessmentHasStrictIssue(hasRelationAssessment, relationAssessment) {
			e.addError(path, relationAssessment.Issues[0].Message)
			return nil, false
		}
		if field.Required {
			e.addError(path, fmt.Sprintf("required relation %s.%s is missing", node.TypeName, field.Name))
			return nil, false
		}
		return nil, true
	}
	return e.resolveNodeSelectionSet(ctx, records[0], set, path), true
}
