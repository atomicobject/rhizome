package query

import (
	"context"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"slices"
	"strconv"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/vektah/gqlparser/v2/ast"
)

func (e *executor) resolveNeighborField(ctx context.Context, node *noteRecord, field *ontoschema.Field, set ast.SelectionSet, path []string, first int) (any, bool) {
	typeFilter := field.TypeName
	if _, ok := e.schema.Interfaces[typeFilter]; ok {
		typeFilter = ""
	}
	rows, ok := e.resolveAmbientRows(ctx, node.Path, "", directionProvenance(field.Direction), typeFilter, path)
	if !ok {
		return nil, false
	}
	selectedRows, clipped := e.firstEdgeRows(rows, field.TypeName, first)
	records, err := e.edgeRecordsWithNeeds(ctx, selectedRows, set, field.TypeName)
	if err != nil {
		e.addError(path, err.Error())
		return nil, false
	}
	records, clippedRecords := firstRecords(e.filterRecordsByType(records, field.TypeName), first)
	if field.List && first > 0 && (clipped || clippedRecords) {
		e.addTruncation(path, len(records), first)
	}
	return e.resolveNodeList(ctx, records, set, path), true
}

const relationCacheSeparator = "\x00first="

// relationCacheName names a relation selection's batched read by field and
// first, so selecting one field with different limits (`all: children` and
// `children(first: 2)`) keeps each limit's targets apart.
func relationCacheName(field string, first int) string {
	if first <= 0 {
		return field
	}
	return field + relationCacheSeparator + strconv.Itoa(first)
}

// relationFirst is a list relation field's first argument, or 0 (every
// target) when it is absent or not positive.
func (e *executor) relationFirst(field *ast.Field) int {
	return max(intValue(e.fieldArgs(field)["first"], 0), 0)
}

// firstEdgeRows keeps the first rows whose target can be of the expected type
// (an untyped row may still resolve to it), so a capped relation hydrates no
// more than it returns; 0 keeps every row. It also reports whether any
// additional matching row was dropped by the limit.
func (e *executor) firstEdgeRows(rows []semdb.OntologyEdgeRow, expected string, first int) ([]semdb.OntologyEdgeRow, bool) {
	if first <= 0 {
		return rows, false
	}
	out := make([]semdb.OntologyEdgeRow, 0, min(first, len(rows)))
	for _, row := range rows {
		if len(out) == first {
			if e.edgeRowMatchesExpectedType(row, expected) {
				return out, true
			}
			continue
		}
		if row.DstType == "" || expected == "" || e.typeMatchesOrImplements(row.DstType, expected) {
			out = append(out, row)
		}
	}
	return out, false
}

func (e *executor) edgeRowMatchesExpectedType(row semdb.OntologyEdgeRow, expected string) bool {
	if expected == "" {
		return true
	}
	dstType := row.DstType
	if dstType == "" && e.loaders != nil {
		dstType = e.loaders.typeByPath[row.DstPath].TypeName
	}
	return dstType != "" && e.typeMatchesOrImplements(dstType, expected)
}

// firstRecords keeps a resolved relation's first records; 0 keeps all.
func firstRecords(records []*noteRecord, first int) ([]*noteRecord, bool) {
	if first > 0 && len(records) > first {
		return records[:first], true
	}
	return records, false
}

func (e *executor) resolveReverseField(ctx context.Context, ref ontology.NodeRef, field *ontoschema.Field, set ast.SelectionSet, path []string, first int) (any, bool) {
	cached, prefetched := e.reverseRelations[noderead.RefIdentityKey(ref)][relationCacheName(field.Name, first)]
	var refs []ontology.NodeRef
	truncated := false
	if prefetched {
		refs = cached.refs
		truncated = cached.truncated
	} else {
		result, err := e.loaders.scope.Edges(ctx, noderead.NeighborhoodRequest{
			Sources: []ontology.NodeRef{ref}, Direction: noderead.TraversalDirectionInbound,
			RelationNames: []string{field.ReverseField}, IncludeStructural: true,
		})
		if err != nil {
			e.addError(path, err.Error())
			return nil, false
		}
		refs = make([]ontology.NodeRef, 0, len(result.Edges))
		for _, edge := range result.Edges {
			refs = append(refs, edge.Target)
		}
	}
	// Keep the first targets of the field's type before hydrating any.
	refs = slices.DeleteFunc(slices.Clone(refs), func(target ontology.NodeRef) bool {
		return !e.typeMatchesOrImplements(target.TypeName, field.TypeName)
	})
	if first > 0 && len(refs) > first {
		refs = refs[:first]
		truncated = true
	}
	paths := make([]string, 0, len(refs))
	seedTypes := make(map[string]semdb.OntologyNoteTypeRow)
	for _, target := range refs {
		if target.Kind == ontology.NodeKindNote && e.typeMatchesOrImplements(target.TypeName, field.TypeName) {
			paths = append(paths, target.NotePath)
			if strings.TrimSpace(target.TypeName) != "" {
				seedTypes[target.NotePath] = semdb.OntologyNoteTypeRow{NotePath: target.NotePath, TypeName: strings.TrimSpace(target.TypeName)}
			}
		}
	}
	e.loaders.seedNoteTypes(seedTypes)
	targetNeeds := e.compileNoteSelectionNeeds(set, e.possibleConcreteTypes(field.TypeName), nil, nil)
	if targetNeeds != nil {
		targetNeeds.NeedTypes = true
	}
	records, err := e.loaders.recordsForPathsWithFields(ctx, paths, targetNeeds)
	if err != nil {
		e.addError(path, err.Error())
		return nil, false
	}
	notesByPath := make(map[string]*noteRecord, len(records))
	for _, record := range records {
		notesByPath[record.Path] = record
	}
	// Keep full refs through this step. Several embedded nodes can share one
	// note path, but each is a separate reverse relation target.
	type targetIndex struct {
		note  bool
		index int
	}
	order := make([]targetIndex, 0, len(refs))
	notes := make([]*noteRecord, 0, len(records))
	sections := make([]*sectionRecord, 0)
	for _, target := range refs {
		if !e.typeMatchesOrImplements(target.TypeName, field.TypeName) {
			continue
		}
		if target.Kind == ontology.NodeKindEmbedded || target.Kind == ontology.NodeKindSection {
			section, err := e.rootSection(ctx, target)
			if err != nil {
				e.addError(path, err.Error())
				return nil, false
			}
			if section != nil && e.typeMatchesOrImplements(section.TypeName, field.TypeName) {
				order = append(order, targetIndex{index: len(sections)})
				sections = append(sections, section)
			}
			continue
		}
		if note := notesByPath[target.NotePath]; note != nil && e.typeMatchesOrImplements(note.TypeName, field.TypeName) {
			order = append(order, targetIndex{note: true, index: len(notes)})
			notes = append(notes, note)
		}
	}
	if field.List && first > 0 && truncated {
		e.addTruncation(path, len(order), first)
	}
	noteValues := e.resolveNodeList(ctx, notes, set, path)
	sectionValues := e.resolveSectionList(ctx, sections, set, path)
	out := make([]any, 0, len(order))
	for _, target := range order {
		if target.note {
			out = append(out, noteValues[target.index])
		} else {
			out = append(out, sectionValues[target.index])
		}
	}
	return out, true
}

var noteLinkDirections = map[string]noderead.TraversalDirection{
	"linked":     noderead.TraversalDirectionOutbound,
	"backlinked": noderead.TraversalDirectionInbound,
	"connected":  noderead.TraversalDirectionBoth,
}

func (e *executor) noteLinkSelection(field *ast.Field) (noderead.RelationSelection, bool) {
	args := e.fieldArgs(field)
	first := intValue(args["first"], 20)
	if first <= 0 {
		first = 20
	}
	selection := noderead.RelationSelection{
		Name:           field.Name,
		Direction:      noteLinkDirections[field.Name],
		NoteLinks:      true,
		FirstPerSource: first,
	}
	if typeFilter := strings.TrimSpace(stringValue(args["type"])); typeFilter != "" {
		selection.TargetTypes = e.possibleConcreteTypes(typeFilter)
		if len(selection.TargetTypes) == 0 {
			return noderead.RelationSelection{}, false
		}
	}
	return selection, true
}

func (e *executor) resolveNoteLinks(ctx context.Context, node *noteRecord, field *ast.Field, path []string) (any, bool) {
	selection, matches := e.noteLinkSelection(field)
	if !matches {
		return []any{}, true
	}
	result, err := e.loaders.scope.Edges(ctx, noderead.NeighborhoodRequest{
		Sources: noteRefsForPaths([]string{node.Path}), Direction: selection.Direction, NoteLinks: selection.NoteLinks,
		TargetTypes: selection.TargetTypes, FirstPerSource: selection.FirstPerSource,
	})
	if err != nil {
		e.addError(path, err.Error())
		return nil, false
	}
	rows := make([]semdb.OntologyEdgeRow, 0, len(result.Edges))
	for _, edge := range result.Edges {
		rows = append(rows, semdb.OntologyEdgeRow{DstPath: edge.Target.NotePath, DstType: edge.TargetType})
	}
	records, err := e.edgeRecordsWithNeeds(ctx, rows, field.SelectionSet, stringValue(e.fieldArgs(field)["type"]))
	if err != nil {
		e.addError(path, err.Error())
		return nil, false
	}
	if len(result.Sources) > 0 && result.Sources[0].Truncated {
		e.addTruncation(path, len(records), selection.FirstPerSource)
	}
	return e.resolveNodeList(ctx, records, field.SelectionSet, path), true
}

func (e *executor) resolveAmbientRows(ctx context.Context, notePath, relation string, provenance map[string]struct{}, typeFilter string, path []string) ([]semdb.OntologyEdgeRow, bool) {
	grouped, err := e.loaders.ambientEdges(ctx, []string{notePath}, relation, provenance, typeFilter)
	if err != nil {
		e.addError(path, err.Error())
		return nil, false
	}
	return dedupeOntologyEdgeRows(grouped[notePath]), true
}

func (e *executor) edgeRecordsWithNeeds(ctx context.Context, rows []semdb.OntologyEdgeRow, set ast.SelectionSet, targetTypeName string) ([]*noteRecord, error) {
	pathsList := make([]string, 0, len(rows))
	byPath := make(map[string]string, len(rows))
	seedTypes := make(map[string]semdb.OntologyNoteTypeRow, len(rows))
	for _, row := range rows {
		pathsList = append(pathsList, row.DstPath)
		byPath[row.DstPath] = row.DstType
		if dstType := strings.TrimSpace(row.DstType); dstType != "" {
			seedTypes[row.DstPath] = semdb.OntologyNoteTypeRow{NotePath: row.DstPath, TypeName: dstType}
		}
	}
	e.loaders.seedNoteTypes(seedTypes)
	var needs *noderead.NoteHydrateFields
	if len(set) > 0 {
		var sourceTypes []string
		if strings.TrimSpace(targetTypeName) != "" {
			sourceTypes = e.possibleConcreteTypes(targetTypeName)
		}
		needs = e.compileNoteSelectionNeeds(set, sourceTypes, nil, nil)
		if needs != nil {
			needs.NeedTypes = true
		}
	}
	records, err := e.loaders.recordsForPathsWithFields(ctx, pathsList, needs)
	if err != nil {
		return nil, err
	}
	for _, record := range records {
		if typeName := byPath[record.Path]; typeName != "" {
			record.TypeName = typeName
		}
	}
	return records, nil
}

func (e *executor) filterRecordsByType(records []*noteRecord, expected string) []*noteRecord {
	expected = strings.TrimSpace(expected)
	if expected == "" {
		return records
	}
	out := make([]*noteRecord, 0, len(records))
	for _, record := range records {
		if record == nil || !e.typeMatchesOrImplements(record.TypeName, expected) {
			continue
		}
		out = append(out, record)
	}
	return out
}
