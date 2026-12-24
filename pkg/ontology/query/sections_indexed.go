package query

import (
	"context"
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/vektah/gqlparser/v2/ast"
)

type catalogNodeEntry struct {
	row readmodel.NodeRow
	ref ontology.NodeRef
}

func (e *executor) loadCatalogNodesByPaths(ctx context.Context, notePaths []string) error {
	if e == nil || e.deps.Store == nil || len(notePaths) == 0 {
		return nil
	}
	if e.catalogNodesByPath == nil {
		e.catalogNodesByPath = make(map[string][]catalogNodeEntry)
		e.catalogNodesKnown = make(map[string]bool)
		e.catalogHasNoteRoot = make(map[string]bool)
	}
	missing := make([]string, 0, len(notePaths))
	seen := make(map[string]struct{}, len(notePaths))
	for _, notePath := range notePaths {
		notePath = strings.TrimSpace(notePath)
		if notePath == "" || e.catalogNodesKnown[notePath] {
			continue
		}
		if _, dup := seen[notePath]; dup {
			continue
		}
		seen[notePath] = struct{}{}
		missing = append(missing, notePath)
	}
	if len(missing) == 0 {
		return nil
	}
	rows, err := e.deps.Store.OntologyNodesByPaths(ctx, missing)
	if err != nil {
		return err
	}
	for _, notePath := range missing {
		e.catalogNodesKnown[notePath] = true
	}
	for _, row := range rows {
		if row.NodeKind == string(ontology.NodeKindNote) {
			e.catalogHasNoteRoot[row.NotePath] = true
			continue
		}
		e.catalogNodesByPath[row.NotePath] = append(e.catalogNodesByPath[row.NotePath], catalogNodeEntry{
			row: row,
			ref: nodeRefFromQueryCatalogRow(row),
		})
	}
	return nil
}

func (e *executor) loadCatalogFieldValuesByNodeIDs(ctx context.Context, nodeIDs []string, fieldNames []string) error {
	if e == nil || e.deps.Store == nil || len(nodeIDs) == 0 || len(fieldNames) == 0 {
		return nil
	}
	if e.catalogFieldValuesByNode == nil {
		e.catalogFieldValuesByNode = make(map[string]map[string][]readmodel.FieldValueRow)
		e.catalogFieldValuesLoaded = make(map[string]map[string]bool)
	}
	normFields := normalizeLowerFieldNames(fieldNames)
	if len(normFields) == 0 {
		return nil
	}
	missingNodes := make([]string, 0, len(nodeIDs))
	wantedByNode := make(map[string]map[string]bool)
	unionFields := make(map[string]struct{}, len(normFields))
	seenNodes := make(map[string]struct{}, len(nodeIDs))
	for _, nodeID := range nodeIDs {
		nodeID = strings.TrimSpace(nodeID)
		if nodeID == "" {
			continue
		}
		if _, dup := seenNodes[nodeID]; dup {
			continue
		}
		seenNodes[nodeID] = struct{}{}
		loaded := e.catalogFieldValuesLoaded[nodeID]
		var missingForNode map[string]bool
		for _, fieldName := range normFields {
			if loaded != nil && loaded[fieldName] {
				continue
			}
			if missingForNode == nil {
				missingForNode = make(map[string]bool, len(normFields))
			}
			missingForNode[fieldName] = true
			unionFields[fieldName] = struct{}{}
		}
		if len(missingForNode) > 0 {
			missingNodes = append(missingNodes, nodeID)
			wantedByNode[nodeID] = missingForNode
		}
	}
	if len(missingNodes) == 0 || len(unionFields) == 0 {
		return nil
	}
	queryFields := make([]string, 0, len(unionFields))
	for name := range unionFields {
		queryFields = append(queryFields, name)
	}
	sort.Strings(queryFields)

	rows, err := e.deps.Store.OntologyNodeFieldValuesByNodeIDs(ctx, missingNodes, queryFields)
	if err != nil {
		return err
	}
	for _, row := range rows {
		fieldName := strings.ToLower(strings.TrimSpace(row.FieldName))
		if row.NodeID == "" || fieldName == "" {
			continue
		}
		wanted := wantedByNode[row.NodeID]
		if !wanted[fieldName] {
			continue
		}
		if e.catalogFieldValuesByNode[row.NodeID] == nil {
			e.catalogFieldValuesByNode[row.NodeID] = map[string][]readmodel.FieldValueRow{}
		}
		e.catalogFieldValuesByNode[row.NodeID][fieldName] = append(e.catalogFieldValuesByNode[row.NodeID][fieldName], row)
	}
	for _, nodeID := range missingNodes {
		if e.catalogFieldValuesLoaded[nodeID] == nil {
			e.catalogFieldValuesLoaded[nodeID] = make(map[string]bool, len(wantedByNode[nodeID]))
		}
		for fieldName := range wantedByNode[nodeID] {
			e.catalogFieldValuesLoaded[nodeID][fieldName] = true
		}
	}
	return nil
}

func normalizeLowerFieldNames(names []string) []string {
	seen := make(map[string]struct{}, len(names))
	out := make([]string, 0, len(names))
	for _, name := range names {
		norm := strings.ToLower(strings.TrimSpace(name))
		if norm == "" {
			continue
		}
		if _, dup := seen[norm]; dup {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	sort.Strings(out)
	return out
}

func matchCatalogSectionRows(noteRows []catalogNodeEntry, parentStart, parentEnd int, parentNodeID string, hasParent bool, field *ontoschema.Field) []catalogNodeEntry {
	if field == nil || len(noteRows) == 0 {
		return nil
	}
	heading := strings.TrimSpace(field.SectionHeading)
	matches := make([]catalogNodeEntry, 0, 2)
	for _, entry := range noteRows {
		row := entry.row
		if row.TypeName != field.TypeName {
			continue
		}
		if heading != "" && strings.TrimSpace(row.Title) != heading {
			continue
		}
		if hasParent {
			if row.NodeID == parentNodeID {
				continue
			}
			if int(row.StartByte) < parentStart || int(row.EndByte) > parentEnd {
				continue
			}
		}
		matches = append(matches, entry)
	}
	if len(matches) > 1 {
		sort.SliceStable(matches, func(i, j int) bool {
			if matches[i].row.StartByte != matches[j].row.StartByte {
				return matches[i].row.StartByte < matches[j].row.StartByte
			}
			return matches[i].row.NodeID < matches[j].row.NodeID
		})
	}
	return matches
}

type sectionIndexSelectionPlan struct {
	valueFields     []string
	outboundSubtree []sectionSubtreeFieldPlan
	linkFields      []sectionLinkFieldPlan
	nestedSections  []sectionNestedFieldPlan
}

type sectionSubtreeFieldPlan struct {
	schemaField *ontoschema.Field
	gqlField    *ast.Field
}

type sectionLinkFieldPlan struct {
	schemaField *ontoschema.Field
	gqlField    *ast.Field
}

type sectionNestedFieldPlan struct {
	schemaField *ontoschema.Field
	gqlField    *ast.Field
}

func (e *executor) collectSectionIndexPlan(sectionType *ontoschema.NoteType, set ast.SelectionSet) sectionIndexSelectionPlan {
	plan := sectionIndexSelectionPlan{}
	if e == nil || e.schema == nil || sectionType == nil || len(set) == 0 {
		return plan
	}
	valueSet := make(map[string]struct{})
	var visit func(ast.SelectionSet, map[string]bool)
	visit = func(selSet ast.SelectionSet, seenFragments map[string]bool) {
		for _, selection := range selSet {
			switch current := selection.(type) {
			case *ast.Field:
				sf := sectionType.ByName[current.Name]
				if sf == nil {
					continue
				}
				switch sf.Kind {
				case ontoschema.FieldKindScalar, ontoschema.FieldKindEnum:
					valueSet[strings.ToLower(strings.TrimSpace(sf.Name))] = struct{}{}
				case ontoschema.FieldKindLink:
					valueSet[strings.ToLower(strings.TrimSpace(sf.Name))] = struct{}{}
					plan.linkFields = append(plan.linkFields, sectionLinkFieldPlan{schemaField: sf, gqlField: current})
				case ontoschema.FieldKindNeighbor:
					if sf.Scope == ontoschema.NeighborScopeSubtree && sf.Direction == ontoschema.NeighborDirectionOutbound {
						plan.outboundSubtree = append(plan.outboundSubtree, sectionSubtreeFieldPlan{schemaField: sf, gqlField: current})
					}
				case ontoschema.FieldKindSection:
					plan.nestedSections = append(plan.nestedSections, sectionNestedFieldPlan{schemaField: sf, gqlField: current})
				}
			case *ast.InlineFragment:
				cond := strings.TrimSpace(current.TypeCondition)
				if cond != "" && !sectionTypeMatchesCondition(e.schema, sectionType, cond) {
					continue
				}
				visit(current.SelectionSet, seenFragments)
			case *ast.FragmentSpread:
				if seenFragments[current.Name] {
					continue
				}
				fragment := e.fragments.ForName(current.Name)
				if fragment == nil {
					continue
				}
				cond := strings.TrimSpace(fragment.TypeCondition)
				if cond != "" && !sectionTypeMatchesCondition(e.schema, sectionType, cond) {
					continue
				}
				seenFragments[current.Name] = true
				visit(fragment.SelectionSet, seenFragments)
				delete(seenFragments, current.Name)
			}
		}
	}
	visit(set, map[string]bool{})
	if len(valueSet) > 0 {
		plan.valueFields = make([]string, 0, len(valueSet))
		for name := range valueSet {
			plan.valueFields = append(plan.valueFields, name)
		}
		sort.Strings(plan.valueFields)
	}
	return plan
}

func (e *executor) sectionRecordFromCatalogSectionRow(note *noteRecord, entry catalogNodeEntry) *sectionRecord {
	row := entry.row
	ref := entry.ref
	title := row.Title
	return &sectionRecord{
		Node: &ontology.SectionNode{
			ID:        ref.NodeID,
			NotePath:  ref.NotePath,
			Title:     title,
			BlockID:   row.BlockID,
			StartByte: int(row.StartByte),
			EndByte:   int(row.EndByte),
		},
		Note:                note,
		TypeName:            row.TypeName,
		catalogTitle:        title,
		catalogRef:          ref,
		catalogNodeID:       row.NodeID,
		PropertyCase:        e.propertyCaseForType(note.TypeName),
		indexedFields:       e.catalogFieldValuesByNode[row.NodeID],
		indexedFieldsLoaded: true,
	}
}

func (e *executor) matchIndexedSectionsForNoteField(ctx context.Context, note *noteRecord, field *ontoschema.Field, set ast.SelectionSet) ([]*sectionRecord, bool, error) {
	if note == nil || field == nil || e.readOverlayTouchesPath(note.Path) {
		return nil, false, nil
	}
	if err := e.loadCatalogNodesByPaths(ctx, []string{note.Path}); err != nil {
		return nil, false, err
	}
	if !e.catalogHasNoteRoot[note.Path] {
		return nil, false, nil
	}
	rows := matchCatalogSectionRows(e.catalogNodesByPath[note.Path], 0, 0, "", false, field)
	return e.hydrateIndexedSectionRows(ctx, note, field, rows, set)
}

func (e *executor) matchIndexedNestedSections(ctx context.Context, parent *sectionRecord, field *ontoschema.Field, set ast.SelectionSet) ([]*sectionRecord, bool, error) {
	if parent == nil || parent.Note == nil || parent.Node == nil || parent.catalogNodeID == "" || field == nil || e.readOverlayTouchesPath(parent.Note.Path) {
		return nil, false, nil
	}
	if err := e.loadCatalogNodesByPaths(ctx, []string{parent.Note.Path}); err != nil {
		return nil, false, err
	}
	if !e.catalogHasNoteRoot[parent.Note.Path] {
		return nil, false, nil
	}
	rows := matchCatalogSectionRows(e.catalogNodesByPath[parent.Note.Path], parent.Node.StartByte, parent.Node.EndByte, parent.catalogNodeID, true, field)
	return e.hydrateIndexedSectionRows(ctx, parent.Note, field, rows, set)
}

func (e *executor) hydrateIndexedSectionRows(ctx context.Context, note *noteRecord, field *ontoschema.Field, rows []catalogNodeEntry, set ast.SelectionSet) ([]*sectionRecord, bool, error) {
	if len(rows) == 0 {
		return nil, true, nil
	}
	sectionType := e.schema.Types[field.TypeName]
	plan := e.collectSectionIndexPlan(sectionType, set)
	if len(plan.valueFields) > 0 {
		nodeIDs := make([]string, 0, len(rows))
		for _, entry := range rows {
			if entry.row.NodeID != "" {
				nodeIDs = append(nodeIDs, entry.row.NodeID)
			}
		}
		if err := e.loadCatalogFieldValuesByNodeIDs(ctx, nodeIDs, plan.valueFields); err != nil {
			return nil, false, err
		}
	}
	out := make([]*sectionRecord, 0, len(rows))
	for _, entry := range rows {
		out = append(out, e.sectionRecordFromCatalogSectionRow(note, entry))
	}
	return out, true, nil
}

func sectionSubtreeEdgeKey(ref ontology.NodeRef, relationName string) string {
	return noderead.RefIdentityKey(ref) + "\x00" + relationName
}

func (e *executor) prefetchSectionSubtreeOutboundEdges(ctx context.Context, sectionRefs []ontology.NodeRef, field *ontoschema.Field, targetSet ast.SelectionSet, first int) error {
	if e == nil || field == nil || len(sectionRefs) == 0 {
		return nil
	}
	if e.sectionSubtreeEdges == nil {
		e.sectionSubtreeEdges = make(map[string][]semdb.OntologyEdgeRow)
		e.sectionSubtreeKnown = make(map[string]bool)
	}
	missing := make([]ontology.NodeRef, 0, len(sectionRefs))
	seen := make(map[string]struct{}, len(sectionRefs))
	for _, ref := range sectionRefs {
		key := sectionSubtreeEdgeKey(ref, field.Name)
		if e.sectionSubtreeKnown[key] {
			continue
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		missing = append(missing, ref)
	}
	if len(missing) == 0 {
		return nil
	}
	targetTypes, targetInterfaces := noderead.TargetFiltersForType(e.schema, field.TypeName)
	result, err := e.loaders.scope.Edges(ctx, noderead.NeighborhoodRequest{
		Sources:           missing,
		CanonicalSources:  true,
		Direction:         noderead.TraversalDirectionOutbound,
		RelationNames:     []string{field.Name},
		IncludeStructural: true,
		Provenance:        map[string]struct{}{"section_neighbor": {}},
		TargetTypes:       targetTypes,
		TargetInterfaces:  targetInterfaces,
	})
	if err != nil {
		return err
	}
	for _, ref := range missing {
		key := sectionSubtreeEdgeKey(ref, field.Name)
		e.sectionSubtreeKnown[key] = true
		e.sectionSubtreeEdges[key] = nil
	}
	targetPaths := make([]string, 0, len(result.Edges))
	seenTargets := make(map[string]struct{}, len(result.Edges))
	seedTypes := make(map[string]semdb.OntologyNoteTypeRow)
	for _, source := range result.Sources {
		key := sectionSubtreeEdgeKey(source.Source, field.Name)
		e.sectionSubtreeKnown[key] = true
		rows := make([]semdb.OntologyEdgeRow, 0, len(source.Edges))
		for _, edge := range source.Edges {
			rows = append(rows, edge.Edge)
		}
		deduped := dedupeOntologyEdgeRows(rows)
		e.sectionSubtreeEdges[key] = deduped
		hydrateRows := deduped
		if first > 0 {
			if ordered, ok := orderSectionNeighborRows(deduped); ok {
				hydrateRows, _ = e.firstEdgeRows(ordered, field.TypeName, first)
			} else {
				// Lacks occurrences_json; resolver will fall back to projection.
				continue
			}
		}
		for _, row := range hydrateRows {
			dst := strings.TrimSpace(row.DstPath)
			if dst == "" {
				continue
			}
			if dstType := strings.TrimSpace(row.DstType); dstType != "" {
				seedTypes[dst] = semdb.OntologyNoteTypeRow{NotePath: dst, TypeName: dstType}
			}
			if _, dup := seenTargets[dst]; !dup {
				seenTargets[dst] = struct{}{}
				targetPaths = append(targetPaths, dst)
			}
		}
	}
	if len(targetPaths) == 0 {
		return nil
	}
	e.loaders.seedNoteTypes(seedTypes)
	possibleTargets := e.possibleConcreteTypes(field.TypeName)
	targetNeeds := e.compileNoteSelectionNeeds(targetSet, possibleTargets, nil, nil)
	if targetNeeds != nil {
		targetNeeds.NeedTypes = true
	}
	if _, err := e.loaders.recordsForPathsWithFields(ctx, targetPaths, targetNeeds); err != nil {
		return err
	}
	switch e.selectionNoteAssessmentNeed(targetSet, possibleTargets) {
	case noteAssessmentFull:
		_, _ = e.loaders.assessmentsByPaths(ctx, targetPaths)
	case noteAssessmentIssuesOnly:
		_, _ = e.loaders.issueAssessmentsByPaths(ctx, targetPaths)
	}
	return nil
}

func (e *executor) indexedSectionSubtreeOutboundRecords(ctx context.Context, node *sectionRecord, field *ontoschema.Field, set ast.SelectionSet, first int) ([]*noteRecord, bool, bool, error) {
	ref := e.sectionNodeRef(node)
	key := sectionSubtreeEdgeKey(ref, field.Name)
	if !e.sectionSubtreeKnown[key] {
		if err := e.prefetchSectionSubtreeOutboundEdges(ctx, []ontology.NodeRef{ref}, field, set, first); err != nil {
			return nil, false, false, err
		}
	}
	ordered, ok := orderSectionNeighborRows(e.sectionSubtreeEdges[key])
	if !ok {
		return nil, false, false, nil
	}
	rows, clipped := e.firstEdgeRows(ordered, field.TypeName, first)
	if len(rows) == 0 {
		return []*noteRecord{}, false, true, nil
	}
	records, err := e.edgeRecordsWithNeeds(ctx, rows, set, field.TypeName)
	if err != nil {
		return nil, false, false, err
	}
	records, clippedRecords := firstRecords(e.filterRecordsByType(records, field.TypeName), first)
	return records, clipped || clippedRecords, true, nil
}
