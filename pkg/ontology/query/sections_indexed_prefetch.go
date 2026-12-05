package query

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/vektah/gqlparser/v2/ast"
)

type noteSectionFieldSelection struct {
	schemaField *ontoschema.Field
	gqlField    *ast.Field
	indexOnly   bool
}

// prefetchSectionsForNoteList batches catalog reads (ontology_nodes,
// ontology_node_field_values, ontology_edges, and target note hydration) for
// index-backed Markdown section selections, and pre-warms projections in
// parallel for non-index-backed section selections.
func (e *executor) prefetchSectionsForNoteList(ctx context.Context, records []*noteRecord, set ast.SelectionSet) {
	if e == nil || e.schema == nil || len(records) == 0 || len(set) == 0 {
		return
	}

	// Collect section selections per concrete note type present in records.
	byType := make(map[string][]*noteRecord)
	for _, record := range records {
		if record == nil || record.Path == "" || record.TypeName == "" {
			continue
		}
		byType[record.TypeName] = append(byType[record.TypeName], record)
	}
	if len(byType) == 0 {
		return
	}

	type indexedWorkItem struct {
		note        *noteRecord
		schemaField *ontoschema.Field
		gqlField    *ast.Field
	}
	var indexedWork []indexedWorkItem
	var indexedNotePaths []string
	seenIndexedNote := make(map[string]struct{})
	var projectionRefs []ontology.NodeRef
	seenProjection := make(map[string]struct{})
	addProjection := func(note *noteRecord) {
		if note == nil || note.Path == "" {
			return
		}
		if _, dup := seenProjection[note.Path]; dup {
			return
		}
		seenProjection[note.Path] = struct{}{}
		projectionRefs = append(projectionRefs, ontology.NodeRef{
			NotePath: note.Path,
			Kind:     ontology.NodeKindNote,
			TypeName: note.TypeName,
		})
	}

	for typeName, notes := range byType {
		selections := e.collectNoteSectionFieldSelections(typeName, set)
		if len(selections) == 0 {
			continue
		}
		for _, sel := range selections {
			for _, note := range notes {
				if sel.indexOnly && !e.readOverlayTouchesPath(note.Path) {
					indexedWork = append(indexedWork, indexedWorkItem{
						note:        note,
						schemaField: sel.schemaField,
						gqlField:    sel.gqlField,
					})
					if _, dup := seenIndexedNote[note.Path]; !dup {
						seenIndexedNote[note.Path] = struct{}{}
						indexedNotePaths = append(indexedNotePaths, note.Path)
					}
				} else {
					addProjection(note)
				}
			}
		}
	}

	if len(indexedWork) > 0 {
		if err := e.loadCatalogNodesByPaths(ctx, indexedNotePaths); err == nil {
			type matchedSectionWork struct {
				entry       catalogNodeEntry
				sectionType *ontoschema.NoteType
				gqlSet      ast.SelectionSet
			}
			var queue []matchedSectionWork
			for _, item := range indexedWork {
				if !e.catalogHasNoteRoot[item.note.Path] {
					addProjection(item.note)
					continue
				}
				matches := matchCatalogSectionRows(e.catalogNodesByPath[item.note.Path], 0, 0, "", false, item.schemaField)
				sectionType := e.schema.Types[item.schemaField.TypeName]
				if sectionType == nil {
					continue
				}
				for _, entry := range matches {
					queue = append(queue, matchedSectionWork{
						entry:       entry,
						sectionType: sectionType,
						gqlSet:      item.gqlField.SelectionSet,
					})
				}
			}

			// Walk matched sections breadth-first (including nested index-backed sections)
			// to collect all field-value reads, subtree outbound edges, and link targets.
			valueNodeIDs := make([]string, 0)
			valueFieldsUnion := make(map[string]struct{})
			type subtreeBatchKey struct {
				relationName string
				targetType   string
			}
			type subtreeBatch struct {
				field     *ontoschema.Field
				refs      []ontology.NodeRef
				targetSet ast.SelectionSet
				first     int
				unbounded bool
			}
			subtreeBatches := make(map[subtreeBatchKey]*subtreeBatch)
			subtreeBatchOrder := make([]subtreeBatchKey, 0)

			type linkBatch struct {
				field     *ontoschema.Field
				nodeIDs   []string
				targetSet ast.SelectionSet
				first     int
				unbounded bool
			}
			var linkBatches []*linkBatch
			linkBatchByKey := make(map[string]*linkBatch)

			for len(queue) > 0 {
				var nextQueue []matchedSectionWork
				for _, item := range queue {
					plan := e.collectSectionIndexPlan(item.sectionType, item.gqlSet)
					if len(plan.valueFields) > 0 && item.entry.row.NodeID != "" {
						valueNodeIDs = append(valueNodeIDs, item.entry.row.NodeID)
						for _, name := range plan.valueFields {
							valueFieldsUnion[name] = struct{}{}
						}
					}
					if len(plan.outboundSubtree) > 0 {
						ref := item.entry.ref
						for _, sub := range plan.outboundSubtree {
							bKey := subtreeBatchKey{
								relationName: sub.schemaField.Name,
								targetType:   sub.schemaField.TypeName,
							}
							selFirst := e.relationFirst(sub.gqlField)
							batch, ok := subtreeBatches[bKey]
							if !ok {
								batch = &subtreeBatch{
									field:     sub.schemaField,
									targetSet: append(ast.SelectionSet(nil), sub.gqlField.SelectionSet...),
									first:     selFirst,
									unbounded: selFirst <= 0,
								}
								subtreeBatches[bKey] = batch
								subtreeBatchOrder = append(subtreeBatchOrder, bKey)
							} else {
								batch.targetSet = append(batch.targetSet, sub.gqlField.SelectionSet...)
								if selFirst <= 0 {
									batch.unbounded = true
									batch.first = 0
								} else if !batch.unbounded && selFirst > batch.first {
									batch.first = selFirst
								}
							}
							batch.refs = append(batch.refs, ref)
						}
					}
					for _, lf := range plan.linkFields {
						if item.entry.row.NodeID == "" {
							continue
						}
						lKey := item.sectionType.Name + "." + lf.schemaField.Name
						selFirst := e.relationFirst(lf.gqlField)
						batch, ok := linkBatchByKey[lKey]
						if !ok {
							batch = &linkBatch{
								field:     lf.schemaField,
								targetSet: append(ast.SelectionSet(nil), lf.gqlField.SelectionSet...),
								first:     selFirst,
								unbounded: !lf.schemaField.List || selFirst <= 0,
							}
							linkBatchByKey[lKey] = batch
							linkBatches = append(linkBatches, batch)
						} else {
							batch.targetSet = append(batch.targetSet, lf.gqlField.SelectionSet...)
							if !lf.schemaField.List || selFirst <= 0 {
								batch.unbounded = true
								batch.first = 0
							} else if !batch.unbounded && selFirst > batch.first {
								batch.first = selFirst
							}
						}
						batch.nodeIDs = append(batch.nodeIDs, item.entry.row.NodeID)
					}
					for _, nested := range plan.nestedSections {
						nestedMatches := matchCatalogSectionRows(
							e.catalogNodesByPath[item.entry.row.NotePath],
							int(item.entry.row.StartByte),
							int(item.entry.row.EndByte),
							item.entry.row.NodeID,
							true,
							nested.schemaField,
						)
						nestedType := e.schema.Types[nested.schemaField.TypeName]
						if nestedType == nil {
							continue
						}
						for _, nestedEntry := range nestedMatches {
							nextQueue = append(nextQueue, matchedSectionWork{
								entry:       nestedEntry,
								sectionType: nestedType,
								gqlSet:      nested.gqlField.SelectionSet,
							})
						}
					}
				}
				queue = nextQueue
			}

			if len(valueNodeIDs) > 0 && len(valueFieldsUnion) > 0 {
				fields := make([]string, 0, len(valueFieldsUnion))
				for name := range valueFieldsUnion {
					fields = append(fields, name)
				}
				sort.Strings(fields)
				_ = e.loadCatalogFieldValuesByNodeIDs(ctx, valueNodeIDs, fields)
			}

			for _, bKey := range subtreeBatchOrder {
				batch := subtreeBatches[bKey]
				limit := batch.first
				if batch.unbounded {
					limit = 0
				}
				_ = e.prefetchSectionSubtreeOutboundEdges(ctx, batch.refs, batch.field, batch.targetSet, limit)
			}

			for _, batch := range linkBatches {
				fieldKey := strings.ToLower(strings.TrimSpace(batch.field.Name))
				seedTypes := make(map[string]semdb.OntologyNoteTypeRow)
				unknownTypePaths := make([]string, 0)
				seenUnknown := make(map[string]struct{})
				for _, nodeID := range batch.nodeIDs {
					for _, row := range e.catalogFieldValuesByNode[nodeID][fieldKey] {
						dst := strings.TrimSpace(row.TargetNotePath)
						if dst == "" {
							continue
						}
						if dstType := strings.TrimSpace(row.TargetTypeName); dstType != "" {
							seedTypes[dst] = semdb.OntologyNoteTypeRow{NotePath: dst, TypeName: dstType}
						} else if _, dup := seenUnknown[dst]; !dup {
							seenUnknown[dst] = struct{}{}
							unknownTypePaths = append(unknownTypePaths, dst)
						}
					}
				}
				e.loaders.seedNoteTypes(seedTypes)
				resolvedTypes := make(map[string]string, len(seedTypes)+len(unknownTypePaths))
				for dst, row := range seedTypes {
					resolvedTypes[dst] = row.TypeName
				}
				if len(unknownTypePaths) > 0 {
					if typeRecs, err := e.loaders.recordsForPathsWithFields(ctx, unknownTypePaths, &noderead.NoteHydrateFields{NeedTypes: true}); err == nil {
						for _, rec := range typeRecs {
							if rec != nil {
								resolvedTypes[rec.Path] = strings.TrimSpace(rec.TypeName)
							}
						}
					}
				}
				targetPaths := make([]string, 0)
				seenTarget := make(map[string]struct{})
				capped := batch.field.List && !batch.unbounded && batch.first > 0
				for _, nodeID := range batch.nodeIDs {
					selectedForNode := 0
					for _, row := range e.catalogFieldValuesByNode[nodeID][fieldKey] {
						if capped && selectedForNode == batch.first {
							break
						}
						dst := strings.TrimSpace(row.TargetNotePath)
						if dst == "" {
							continue
						}
						dstType := strings.TrimSpace(row.TargetTypeName)
						if dstType == "" {
							dstType = resolvedTypes[dst]
						}
						if dstType == "" || !sectionLinkTypeMatchesOrImplements(e.schema, dstType, batch.field.TypeName) {
							continue
						}
						selectedForNode++
						if _, dup := seenTarget[dst]; !dup {
							seenTarget[dst] = struct{}{}
							targetPaths = append(targetPaths, dst)
						}
					}
				}
				if len(targetPaths) > 0 {
					possibleTargets := e.possibleConcreteTypes(batch.field.TypeName)
					targetNeeds := e.compileNoteSelectionNeeds(batch.targetSet, possibleTargets, nil, nil)
					if targetNeeds != nil {
						targetNeeds.NeedTypes = true
					}
					_, _ = e.loaders.recordsForPathsWithFields(ctx, targetPaths, targetNeeds)
				}
			}
		}
	}

	if len(projectionRefs) > 1 && e.loaders != nil && e.loaders.scope != nil {
		_, _ = e.loaders.scope.Projections(ctx, projectionRefs)
	}
}

func (e *executor) collectNoteSectionFieldSelections(noteTypeName string, set ast.SelectionSet) []noteSectionFieldSelection {
	noteType := e.schema.Types[noteTypeName]
	if noteType == nil || len(set) == 0 {
		return nil
	}
	var out []noteSectionFieldSelection
	var visit func(ast.SelectionSet, map[string]bool)
	visit = func(selSet ast.SelectionSet, seenFragments map[string]bool) {
		for _, selection := range selSet {
			switch current := selection.(type) {
			case *ast.Field:
				if noteBuiltinFields[current.Name] {
					continue
				}
				sf := e.noteFieldForTypeName(noteTypeName, current.Name)
				if sf == nil || sf.Kind != ontoschema.FieldKindSection {
					continue
				}
				out = append(out, noteSectionFieldSelection{
					schemaField: sf,
					gqlField:    current,
					indexOnly:   e.sectionFieldReadsIndexOnly(noteTypeName, current),
				})
			case *ast.InlineFragment:
				cond := strings.TrimSpace(current.TypeCondition)
				if cond != "" && cond != "Node" && cond != "Note" && cond != "NoteNode" && !e.typeMatchesOrImplements(noteTypeName, cond) {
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
				if cond != "" && cond != "Node" && cond != "Note" && cond != "NoteNode" && !e.typeMatchesOrImplements(noteTypeName, cond) {
					continue
				}
				seenFragments[current.Name] = true
				visit(fragment.SelectionSet, seenFragments)
				delete(seenFragments, current.Name)
			}
		}
	}
	visit(set, map[string]bool{})
	return out
}

func orderSectionNeighborRows(rows []semdb.OntologyEdgeRow) ([]semdb.OntologyEdgeRow, bool) {
	if len(rows) <= 1 {
		return rows, true
	}
	type rankedRow struct {
		row     semdb.OntologyEdgeRow
		ordinal int
		index   int
	}
	ranked := make([]rankedRow, len(rows))
	for i, row := range rows {
		ordinal, ok := minSectionNeighborOrdinal(row.OccurrencesJSON)
		if !ok {
			return nil, false
		}
		ranked[i] = rankedRow{row: row, ordinal: ordinal, index: i}
	}
	sort.Slice(ranked, func(i, j int) bool {
		if ranked[i].ordinal != ranked[j].ordinal {
			return ranked[i].ordinal < ranked[j].ordinal
		}
		return ranked[i].index < ranked[j].index
	})
	out := make([]semdb.OntologyEdgeRow, len(rows))
	for i, item := range ranked {
		out[i] = item.row
	}
	return out, true
}

func minSectionNeighborOrdinal(raw string) (int, bool) {
	if strings.TrimSpace(raw) == "" {
		return 0, false
	}
	var occurrences []readmodel.RelationOccurrence
	if err := json.Unmarshal([]byte(raw), &occurrences); err != nil || len(occurrences) == 0 {
		return 0, false
	}
	best := occurrences[0].Ordinal
	for _, occ := range occurrences[1:] {
		if occ.Ordinal < best {
			best = occ.Ordinal
		}
	}
	return best, true
}
