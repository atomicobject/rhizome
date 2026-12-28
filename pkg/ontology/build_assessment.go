package ontology

import (
	"fmt"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"slices"
	"sort"
	"strings"

	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

func resolveNoteAssessment(doc *noteDoc, schema *ontoschema.Schema) *NoteAssessment {
	if doc == nil || schema == nil {
		return nil
	}
	candidates := matchCandidateTypes(doc, schema)
	selectorCandidates := matchSelectorCandidateTypes(doc, schema)
	declaredType := strings.TrimSpace(doc.TypeName)
	if declaredType == "" && len(candidates) == 0 {
		if schema.DefaultNoteType != "" && schema.Types[schema.DefaultNoteType].Admits(selectorSubjectForDoc(doc)) {
			return &NoteAssessment{
				NotePath:     doc.Path,
				DeclaredType: declaredType,
				ResolvedType: schema.DefaultNoteType,
			}
		}
		if len(selectorCandidates) == 0 {
			return nil
		}
		return &NoteAssessment{NotePath: doc.Path, SelectorCandidateTypes: selectorCandidates}
	}

	// A declared type that differs only in case from the one selector-matched type
	// is that type: external conventions write `type: assertion` for Assertion.
	// The assessment keeps the authored spelling.
	authoredType := declaredType
	if declaredType != "" && schema.Types[declaredType] == nil {
		folded := ""
		for _, candidate := range candidates {
			if strings.EqualFold(candidate, declaredType) {
				if folded != "" {
					folded = ""
					break
				}
				folded = candidate
			}
		}
		if folded != "" {
			declaredType = folded
		}
	}
	// An alias from @node(declaredTypes:) limits resolution to the matched types that accept it.
	eligible := candidates
	var aliased, accepting []string
	if declaredType != "" && schema.Types[declaredType] == nil {
		aliased = schema.TypesDeclaredAs(declaredType)
		for _, candidate := range candidates {
			if slices.Contains(aliased, candidate) {
				accepting = append(accepting, candidate)
			}
		}
	}
	assessment := &NoteAssessment{
		NotePath:               doc.Path,
		DeclaredType:           authoredType,
		CandidateTypes:         candidates,
		SelectorCandidateTypes: selectorCandidates,
	}
	switch {
	case len(accepting) > 0:
		eligible = accepting
	case len(aliased) > 0:
		assessment.Issues = append(assessment.Issues, declaredTypeMismatch(doc.Path, declaredType, candidates,
			fmt.Sprintf("note %q declares %s (accepted by %s) but selectors match %s", doc.Path, declaredType,
				strings.Join(aliased, ", "), firstNonEmpty(strings.Join(candidates, ", "), "no type"))))
	case declaredType != "":
		if schema.Types[declaredType] == nil {
			assessment.Issues = append(assessment.Issues, withNameVariant(ValidationIssue{
				Code:     "unknown_declared_type",
				NotePath: doc.Path,
				TypeName: declaredType,
				Message:  fmt.Sprintf("note declares unknown type %q", declaredType),
			}, declaredType))
		} else if containsString(candidates, declaredType) {
			assessment.ResolvedType = declaredType
		} else {
			assessment.Issues = append(assessment.Issues, declaredTypeMismatch(doc.Path, declaredType, candidates,
				fmt.Sprintf("note %q declares %s but selectors match %s", doc.Path, declaredType, strings.Join(candidates, ", "))))
		}
	}
	if assessment.ResolvedType == "" {
		switch len(eligible) {
		case 1:
			assessment.ResolvedType = eligible[0]
		case 0:
			// unresolved
		default:
			if winner := ontoschema.MostSpecificCandidate(selectorSubjectForDoc(doc), eligible, schema); winner != "" {
				assessment.ResolvedType = winner
			} else {
				message := fmt.Sprintf("note %q matches multiple ontology types: %s", doc.Path, strings.Join(eligible, ", "))
				if len(accepting) > 0 {
					message = fmt.Sprintf("note %q declares %q, which several matching types accept: %s", doc.Path, declaredType, strings.Join(eligible, ", "))
				}
				issue := ValidationIssue{
					Code:           "type_ambiguous",
					NotePath:       doc.Path,
					Message:        message,
					CandidateTypes: slices.Sorted(slices.Values(eligible)),
				}
				issue.VariantKey, issue.VariantLabel = candidateTypesVariant(eligible)
				assessment.Issues = append(assessment.Issues, issue)
			}
		}
	}
	return assessment
}

func declaredTypeMismatch(path, declared string, candidates []string, message string) ValidationIssue {
	issue := ValidationIssue{Code: "declared_type_mismatch", NotePath: path, TypeName: declared, Message: message}
	issue.VariantKey, issue.VariantLabel = declaredTypeVariant(declared, candidates)
	return issue
}

// matchSelectorCandidateTypes records selector evidence before the required
// identifier gate is applied. Resolution continues to use CandidateTypes; the
// broader evidence lets migration tooling distinguish a schema-strategy
// mismatch from a note that never matched the type's selectors.
func matchSelectorCandidateTypes(doc *noteDoc, schema *ontoschema.Schema) []string {
	if doc == nil || schema == nil {
		return nil
	}
	out := make([]string, 0, len(schema.Types))
	subject := selectorSubjectForDoc(doc)
	for name, noteType := range schema.Types {
		if noteType == nil || noteType.Role == ontoschema.TypeRoleEmbeddedNode || !schema.MatchDoc(name, subject) {
			continue
		}
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func matchCandidateTypes(doc *noteDoc, schema *ontoschema.Schema) []string {
	if doc == nil || schema == nil {
		return nil
	}
	declaredType := strings.TrimSpace(doc.TypeName)
	out := make([]string, 0, len(schema.Types))
	subject := selectorSubjectForDoc(doc)
	for name, noteType := range schema.Types {
		if noteType != nil && noteType.Role == ontoschema.TypeRoleEmbeddedNode {
			continue
		}
		if !schema.MatchDoc(name, subject) {
			continue
		}
		if declaredType == "" && !candidateIdentifierGateSatisfied(doc, noteType, schema) {
			continue
		}
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

func candidateIdentifierGateSatisfied(doc *noteDoc, noteType *ontoschema.NoteType, schema *ontoschema.Schema) bool {
	requiredIdentifiers := requiredIdentifierFields(noteType, schema)
	if len(requiredIdentifiers) == 0 {
		return true
	}
	for _, field := range requiredIdentifiers {
		if identifierFieldGateSatisfied(doc, field) {
			return true
		}
	}
	return false
}

func identifierFieldGateSatisfied(doc *noteDoc, field *ontoschema.Field) bool {
	values, _ := extractFieldValues(doc, field)
	if len(values) == 0 {
		return false
	}
	if field.IdentifierFormat == nil {
		return true
	}
	strategy, err := field.IdentifierFormat.StrategyContract()
	if err != nil {
		return false
	}
	for _, value := range values {
		if _, ok := strategy.Parse(value); ok {
			return true
		}
	}
	return false
}

func requiredIdentifierFields(noteType *ontoschema.NoteType, schema *ontoschema.Schema) []*ontoschema.Field {
	if noteType == nil {
		return nil
	}
	out := make([]*ontoschema.Field, 0, 1)
	seenInterfaces := make(map[string]struct{})
	for _, field := range noteType.Fields {
		if field == nil || !field.Required || !field.IsIdentifier {
			continue
		}
		out = append(out, field)
	}
	for _, ifaceName := range noteType.Implements {
		out = append(out, requiredIdentifierFieldsFromInterface(schema, ifaceName, seenInterfaces)...)
	}
	return out
}

func requiredIdentifierFieldsFromInterface(schema *ontoschema.Schema, ifaceName string, seen map[string]struct{}) []*ontoschema.Field {
	if schema == nil {
		return nil
	}
	ifaceName = strings.TrimSpace(ifaceName)
	if ifaceName == "" || ifaceName == "Section" {
		return nil
	}
	if _, ok := seen[ifaceName]; ok {
		return nil
	}
	seen[ifaceName] = struct{}{}
	iface := schema.Interfaces[ifaceName]
	if iface == nil {
		return nil
	}
	out := make([]*ontoschema.Field, 0, 1)
	for _, field := range iface.Fields {
		if field == nil || !field.Required || !field.IsIdentifier {
			continue
		}
		out = append(out, field)
	}
	for _, parentName := range iface.Implements {
		out = append(out, requiredIdentifierFieldsFromInterface(schema, parentName, seen)...)
	}
	return out
}

func appendIssuesToAssessments(assessmentByPath map[string]*NoteAssessment, issues []ValidationIssue) {
	for _, issue := range issues {
		if issue.NotePath == "" {
			continue
		}
		assessment := assessmentByPath[issue.NotePath]
		if assessment == nil {
			continue
		}
		assessment.Issues = append(assessment.Issues, issue)
	}
}

func assessScalarField(doc *noteDoc, noteType *ontoschema.NoteType, field *ontoschema.Field, schema *ontoschema.Schema) (FieldAssessment, []ValidationIssue) {
	var assessment FieldAssessment
	if field.SourcePath != "" {
		raw, present := ontoschema.FrontmatterPathValue(doc.Frontmatter, field.SourcePath)
		assessment = AssessScalarFieldSource(doc.Path, noteType.Name, field, schema, raw, present)
	} else {
		values, present := extractFieldValues(doc, field)
		assessment = AssessScalarFieldValues(doc.Path, noteType.Name, field, schema, values, present)
	}
	return assessment, assessment.Issues
}

func assessSectionField(doc *noteDoc, noteType *ontoschema.NoteType, field *ontoschema.Field, schema *ontoschema.Schema) (FieldAssessment, []ValidationIssue) {
	var nodes []*SectionNode
	if doc != nil && doc.Snapshot != nil {
		nodes = doc.Snapshot.Sections
	}
	return assessSectionFieldInNodes(doc.Path, noteType.Name, noteType.PropertyCase, field, nodes, schema, field.Name)
}

func assessSectionFieldInNodes(notePath string, typeName string, propertyCase ontoschema.PropertyCase, field *ontoschema.Field, nodes []*SectionNode, schema *ontoschema.Schema, fieldPath string) (FieldAssessment, []ValidationIssue) {
	fieldAssessment := baseFieldAssessment(field)
	matches := MatchSectionNodesForField(nodes, field)
	fieldAssessment.Present = len(matches) > 0
	for _, match := range matches {
		fieldAssessment.Values = append(fieldAssessment.Values, match.ID)
		fieldAssessment.ValidValues = append(fieldAssessment.ValidValues, match.ID)
	}

	issues := make([]ValidationIssue, 0)
	if len(matches) == 0 {
		if field.SectionRequired {
			code := "missing_required_section"
			message := fmt.Sprintf("required section %s is missing", fieldPath)
			if field.SectionHeading != "" && hasSectionHeadingAtOtherLevel(nodes, field.SectionHeading, field.SectionLevel) {
				code = "wrong_section_level"
				message = fmt.Sprintf("section %s must appear as %s heading %q", fieldPath, field.SectionLevel, field.SectionHeading)
			}
			issue := withTypeFieldVariant(ValidationIssue{
				Code:      code,
				NotePath:  notePath,
				TypeName:  typeName,
				FieldName: fieldPath,
				Message:   message,
			})
			fieldAssessment.Issues = append(fieldAssessment.Issues, issue)
			return fieldAssessment, []ValidationIssue{issue}
		}
		return fieldAssessment, nil
	}
	if !field.List && len(matches) > 1 {
		issue := withTypeFieldVariant(ValidationIssue{
			Code:      "duplicate_section",
			NotePath:  notePath,
			TypeName:  typeName,
			FieldName: fieldPath,
			Message:   fmt.Sprintf("section %s must match a single heading", fieldPath),
		})
		fieldAssessment.Issues = append(fieldAssessment.Issues, issue)
		issues = append(issues, issue)
	}
	if field.SectionRequired {
		for _, match := range matches {
			if strings.TrimSpace(SectionBody(match)) != "" {
				continue
			}
			issue := withTypeFieldVariant(ValidationIssue{
				Code:      "empty_required_section",
				NotePath:  notePath,
				TypeName:  typeName,
				FieldName: fieldPath,
				Message:   fmt.Sprintf("required section %s must not be empty", fieldPath),
			})
			fieldAssessment.Issues = append(fieldAssessment.Issues, issue)
			issues = append(issues, issue)
		}
	}
	issues = append(issues, assessNestedSectionIssues(notePath, typeName, propertyCase, field.TypeName, matches, schema, fieldPath)...)
	return fieldAssessment, issues
}

func assessNestedSectionIssues(notePath string, enclosingTypeName string, propertyCase ontoschema.PropertyCase, sectionTypeName string, matches []*SectionNode, schema *ontoschema.Schema, parentPath string) []ValidationIssue {
	if schema == nil || len(matches) == 0 {
		return nil
	}
	sectionType := schema.Types[sectionTypeName]
	if sectionType == nil || (sectionType.Role != ontoschema.TypeRoleSection && sectionType.Role != ontoschema.TypeRoleEmbeddedNode) {
		return nil
	}
	issues := make([]ValidationIssue, 0)
	for _, match := range matches {
		if match == nil {
			continue
		}
		for _, field := range sectionType.Fields {
			if field == nil {
				continue
			}
			fieldPath := parentPath + "." + field.Name
			switch field.Kind {
			case ontoschema.FieldKindSection:
				_, fieldIssues := assessSectionFieldInNodes(notePath, enclosingTypeName, propertyCase, field, match.Children, schema, fieldPath)
				issues = append(issues, fieldIssues...)
			case ontoschema.FieldKindScalar, ontoschema.FieldKindEnum:
				_, fieldIssues := assessSectionScalarField(notePath, enclosingTypeName, propertyCase, field, match, schema, fieldPath)
				issues = append(issues, fieldIssues...)
			case ontoschema.FieldKindLink:
				_, fieldIssues := assessSectionLinkField(notePath, enclosingTypeName, propertyCase, field, match, fieldPath)
				issues = append(issues, fieldIssues...)
			}
		}
	}
	return issues
}

// assessSectionScalarField validates an inline `Key:: Value` property that a
// section type declares via `@field`. The inline key is derived from the
// enclosing note type's propertyCase so the same section type can be reused
// under note types with different casing conventions.
func assessSectionScalarField(notePath string, enclosingTypeName string, propertyCase ontoschema.PropertyCase, field *ontoschema.Field, node *SectionNode, schema *ontoschema.Schema, fieldPath string) (FieldAssessment, []ValidationIssue) {
	fieldAssessment := baseFieldAssessment(field)
	if node == nil {
		return fieldAssessment, nil
	}
	propertyName := ontoschema.DefaultPropertyName(field.Name, propertyCase)
	inline, present := lookupProperty(SectionInlineProperties(SectionOwnContent(node)), propertyName)
	values := normalizeFieldValues(field, normalizeStringValues(inline))
	fieldAssessment.Present = present
	fieldAssessment.Values = append([]string(nil), values...)

	if len(values) == 0 {
		// WHY: derivable-identity fields (SPEC-0023.US8) get their semantic
		// id from structure when no `id::` line is authored. Treating a
		// missing authored line as a required-field violation would defeat
		// the lazy-`id::` lifecycle.
		if field.Required && !fieldAllowsMissingAuthoredValue(field) && (!field.List || !fieldAssessment.Present) {
			issue := withTypeFieldVariant(ValidationIssue{
				Code:      "missing_required_field",
				NotePath:  notePath,
				TypeName:  enclosingTypeName,
				FieldName: fieldPath,
				Message:   fmt.Sprintf("required field %s is missing", fieldPath),
			})
			fieldAssessment.Issues = append(fieldAssessment.Issues, issue)
			return fieldAssessment, []ValidationIssue{issue}
		}
		return fieldAssessment, nil
	}
	if !field.List && len(values) > 1 {
		issue := withTypeFieldVariant(ValidationIssue{
			Code:      "field_shape_mismatch",
			NotePath:  notePath,
			TypeName:  enclosingTypeName,
			FieldName: fieldPath,
			Message:   fmt.Sprintf("field %s expects a single value", fieldPath),
		})
		fieldAssessment.Issues = append(fieldAssessment.Issues, issue)
		return fieldAssessment, []ValidationIssue{issue}
	}

	issues := make([]ValidationIssue, 0)
	for _, raw := range values {
		if !validateScalarValue(raw, field, schema) {
			issue := withTypeFieldVariant(ValidationIssue{
				Code:      "field_type_mismatch",
				NotePath:  notePath,
				TypeName:  enclosingTypeName,
				FieldName: fieldPath,
				Message:   fmt.Sprintf("field %s value %q does not match %s", fieldPath, raw, field.TypeName),
			})
			fieldAssessment.Issues = append(fieldAssessment.Issues, issue)
			issues = append(issues, issue)
			continue
		}
		fieldAssessment.ValidValues = append(fieldAssessment.ValidValues, raw)
	}
	return fieldAssessment, issues
}

func assessSectionLinkField(notePath string, enclosingTypeName string, propertyCase ontoschema.PropertyCase, field *ontoschema.Field, node *SectionNode, fieldPath string) (FieldAssessment, []ValidationIssue) {
	fieldAssessment := baseFieldAssessment(field)
	if node == nil {
		return fieldAssessment, nil
	}
	propertyName := ontoschema.DefaultPropertyName(field.Name, propertyCase)
	inline, present := lookupProperty(SectionInlineProperties(SectionOwnContent(node)), propertyName)
	values := normalizeStringValues(inline)
	fieldAssessment.Present = present
	fieldAssessment.Values = append([]string(nil), values...)

	if len(values) == 0 {
		if field.Required && (!field.List || !fieldAssessment.Present) {
			issue := withTypeFieldVariant(ValidationIssue{
				Code:      "missing_required_field",
				NotePath:  notePath,
				TypeName:  enclosingTypeName,
				FieldName: fieldPath,
				Message:   fmt.Sprintf("required link field %s is missing", fieldPath),
			})
			fieldAssessment.Issues = append(fieldAssessment.Issues, issue)
			return fieldAssessment, []ValidationIssue{issue}
		}
		return fieldAssessment, nil
	}
	if !field.List && len(values) > 1 {
		issue := withTypeFieldVariant(ValidationIssue{
			Code:      "field_shape_mismatch",
			NotePath:  notePath,
			TypeName:  enclosingTypeName,
			FieldName: fieldPath,
			Message:   fmt.Sprintf("field %s expects a single value", fieldPath),
		})
		fieldAssessment.Issues = append(fieldAssessment.Issues, issue)
		return fieldAssessment, []ValidationIssue{issue}
	}
	fieldAssessment.ValidValues = append(fieldAssessment.ValidValues, values...)
	return fieldAssessment, nil
}

func assessLinkField(doc *noteDoc, field *ontoschema.Field, cache *obsidian.NotePathCache, resolveType func(string) string, schema *ontoschema.Schema, updatedAt int64) (FieldAssessment, RelationAssessment, []semdb.OntologyEdgeRow, []ValidationIssue) {
	values, present := extractFieldValues(doc, field)
	fieldAssessment := baseFieldAssessment(field)
	fieldAssessment.Present = present
	fieldAssessment.Values = append([]string(nil), values...)
	relationAssessment := baseRelationAssessment(field)
	relationAssessment.Present = fieldAssessment.Present
	relationAssessment.Values = append([]string(nil), values...)
	issues := make([]ValidationIssue, 0)
	if len(values) == 0 {
		if field.Required && (!field.List || !fieldAssessment.Present) {
			issue := withTypeFieldVariant(ValidationIssue{
				Code:      "missing_required_field",
				NotePath:  doc.Path,
				TypeName:  doc.TypeName,
				FieldName: field.Name,
				Message:   fmt.Sprintf("required link field %s is missing", field.Name),
			})
			fieldAssessment.Issues = append(fieldAssessment.Issues, issue)
			relationAssessment.Issues = append(relationAssessment.Issues, issue)
			issues = append(issues, issue)
		}
		return fieldAssessment, relationAssessment, nil, issues
	}
	if !field.List && len(values) > 1 {
		issue := withTypeFieldVariant(ValidationIssue{
			Code:      "field_shape_mismatch",
			NotePath:  doc.Path,
			TypeName:  doc.TypeName,
			FieldName: field.Name,
			Message:   fmt.Sprintf("field %s expects a single value", field.Name),
		})
		fieldAssessment.Issues = append(fieldAssessment.Issues, issue)
		relationAssessment.Issues = append(relationAssessment.Issues, issue)
		return fieldAssessment, relationAssessment, nil, []ValidationIssue{issue}
	}

	out := make([]semdb.OntologyEdgeRow, 0, len(values))
	for _, raw := range values {
		target, issue := assessLinkTarget(doc.Path, doc.TypeName, field, raw, cache, resolveType, schema)
		if issue != nil {
			fieldAssessment.Issues = append(fieldAssessment.Issues, *issue)
			relationAssessment.Issues = append(relationAssessment.Issues, *issue)
			issues = append(issues, *issue)
			continue
		}
		fieldAssessment.ValidValues = append(fieldAssessment.ValidValues, target.Path)
		relationAssessment.Targets = append(relationAssessment.Targets, target)
		out = append(out, semdb.OntologyEdgeRow{
			SrcPath:      doc.Path,
			RelationName: field.Name,
			DstPath:      target.Path,
			DstType:      target.TypeName,
			Provenance:   "field",
			Structural:   true,
			SchemaHash:   schema.Hash,
			UpdatedAt:    updatedAt,
		})
	}
	relationAssessment.Present = relationAssessment.Present || len(relationAssessment.Targets) > 0
	return fieldAssessment, relationAssessment, out, issues
}

func assessLinkTarget(notePath, typeName string, field *ontoschema.Field, raw string, cache *obsidian.NotePathCache, resolveType func(string) string, schema *ontoschema.Schema) (RelationTarget, *ValidationIssue) {
	resolved, ok := ResolveLinkValue(cache, raw, notePath)
	if !ok {
		issue := withTypeFieldVariant(ValidationIssue{
			Code: "link_target_missing", NotePath: notePath, TypeName: typeName, FieldName: field.Name,
			Message: fmt.Sprintf("field %s target %q does not resolve to a note", field.Name, raw),
		})
		return RelationTarget{}, &issue
	}
	dstType := resolveType(resolved.Path)
	if !ontoschema.TypeMatchesOrImplements(schema, dstType, field.TypeName) {
		issue := withTargetTypeVariant(ValidationIssue{
			Code: "wrong_target_type", NotePath: notePath, TypeName: typeName, FieldName: field.Name,
			Message: fmt.Sprintf("field %s expects %s but %s resolves to %s", field.Name, field.TypeName, raw, firstNonEmpty(dstType, "untyped note")),
		}, field.TypeName)
		return RelationTarget{}, &issue
	}
	return RelationTarget{Path: resolved.Path, TypeName: dstType, Provenance: "field", Structural: true}, nil
}

func relationHasTarget(targets []RelationTarget, edge semdb.OntologyEdgeRow) bool {
	for _, target := range targets {
		if target.Path == edge.DstPath && target.Provenance == edge.Provenance && target.Structural == edge.Structural {
			return true
		}
	}
	return false
}

func baseFieldAssessment(field *ontoschema.Field) FieldAssessment {
	return FieldAssessment{
		Name:                field.Name,
		Kind:                field.Kind,
		TypeName:            field.TypeName,
		Required:            field.Required,
		List:                field.List,
		Source:              field.Source,
		SourceAliases:       append([]string(nil), field.SourceAliases...),
		SourceKind:          field.SourceKind,
		Semantics:           field.Semantics,
		Identifier:          field.IsIdentifier,
		PreferredIdentifier: field.IsPreferredIdentifier,
	}
}

func emptyFieldAssessment(field *ontoschema.Field) FieldAssessment {
	fieldAssessment := baseFieldAssessment(field)
	fieldAssessment.Present = false
	return fieldAssessment
}

func baseRelationAssessment(field *ontoschema.Field) RelationAssessment {
	return RelationAssessment{
		Name:          field.Name,
		Kind:          field.Kind,
		TypeName:      field.TypeName,
		Required:      field.Required,
		List:          field.List,
		Source:        field.Source,
		SourceAliases: append([]string(nil), field.SourceAliases...),
		SourceKind:    field.SourceKind,
		Direction:     field.Direction,
		Semantics:     field.Semantics,
	}
}

func emptyRelationAssessment(field *ontoschema.Field) RelationAssessment {
	return baseRelationAssessment(field)
}

func containsString(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func hasSectionHeadingAtOtherLevel(nodes []*SectionNode, heading string, expected ontoschema.SectionLevel) bool {
	heading = strings.TrimSpace(heading)
	if heading == "" {
		return false
	}
	var walk func([]*SectionNode) bool
	walk = func(current []*SectionNode) bool {
		for _, node := range current {
			if node == nil {
				continue
			}
			if strings.TrimSpace(node.Title) == heading && node.Level != expected {
				return true
			}
			if walk(node.Children) {
				return true
			}
		}
		return false
	}
	return walk(nodes)
}

func fieldAllowsMissingAuthoredValue(field *ontoschema.Field) bool {
	return field != nil && field.IsPreferredIdentifier && field.IsDerivableIdentifier && field.IdentifierPopulate != ontoschema.IdentifierPopulateOnCreate
}
