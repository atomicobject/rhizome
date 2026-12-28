package query

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/diag"
	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	"github.com/atomicobject/rhizome/pkg/ontology/pushdown"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/vektah/gqlparser/v2/ast"
)

func (e *executor) rootNotesWithMax(ctx context.Context, args map[string]any, maxFirst int) ([]*noteRecord, error) {
	typeFilter := strings.TrimSpace(stringValue(args["type"]))
	findArg := strings.TrimSpace(stringValue(args["find"]))
	semanticArgs := semanticArgList(args["semantic"])
	first := rootFirstMax(args, len(semanticArgs) > 0, maxFirst)

	switch {
	case findArg != "":
		return e.findTypedNotes(ctx, findArg, typeFilter, first)
	case args["property"] != nil:
		propertyArgs, _ := args["property"].(map[string]any)
		return e.propertyTypedNotes(ctx, propertyArgs, typeFilter, first)
	case len(semanticArgs) > 0:
		if typeFilter != "" {
			return e.semanticTypedNotes(ctx, semanticArgs, typeFilter, first)
		}
		return e.semanticNotes(ctx, semanticArgs, first)
	case typeFilter != "":
		if _, ok := e.schema.Interfaces[typeFilter]; ok {
			rows, err := e.loaders.selectorMetadataRows(ctx)
			if err != nil {
				return nil, err
			}
			pathsList := make([]string, 0, len(rows))
			for _, row := range rows {
				pathsList = append(pathsList, row.Path)
			}
			sort.Strings(pathsList)
			return e.filterTypedRecords(ctx, pathsList, typeFilter, first)
		}
		return e.loaders.noteRowsByType(ctx, typeFilter, first)
	default:
		return nil, fmt.Errorf("notes(...) requires at least one of type, find, property, or semantic")
	}
}

func (e *executor) rootTypedNotes(ctx context.Context, typeName string, args map[string]any, set ast.SelectionSet) (rootPage[*noteRecord], error) {
	e = e.withInterfaceLinkResolver(typeName)
	if e.schema.Interfaces[typeName] != nil {
		if err := e.validateInterfaceRootConstraints(ctx, typeName, args); err != nil {
			return rootPage[*noteRecord]{}, err
		}
	} else if err := e.validateRootFilters(ctx, typeName, args["filters"]); err != nil {
		return rootPage[*noteRecord]{}, err
	}
	pathArg := strings.TrimSpace(stringValue(args["path"]))
	findArg := strings.TrimSpace(stringValue(args["find"]))
	semanticArgs := semanticArgList(args["semantic"])
	first := rootFirst(args, len(semanticArgs) > 0)
	var page rootPage[*noteRecord]
	var err error

	switch {
	case pathArg != "":
		if intValue(args["offset"], 0) > 0 {
			return rootPage[*noteRecord]{}, nil
		}
		record, err := e.rootNote(ctx, pathArg)
		if err != nil {
			return rootPage[*noteRecord]{}, err
		}
		if record == nil || !e.typeMatchesOrImplements(record.TypeName, typeName) {
			return rootPage[*noteRecord]{}, nil
		}
		page.records = []*noteRecord{record}
	case findArg != "":
		page.records, err = e.findTypedNotes(ctx, findArg, typeName, first)
	case args["property"] != nil:
		propertyArgs, _ := args["property"].(map[string]any)
		page.records, err = e.propertyTypedNotes(ctx, propertyArgs, typeName, first)
	case len(semanticArgs) > 0:
		page.records, err = e.semanticTypedNotes(ctx, semanticArgs, typeName, first)
	case args["text"] != nil:
		page, err = e.textTypedNotes(ctx, stringValue(args["text"]), typeName, first)
	default:
		return e.indexedRootTypedNotes(ctx, typeName, args, set)
	}
	if err != nil {
		return rootPage[*noteRecord]{}, err
	}
	limited, _ := args["__selectorCandidateLimit"].(bool)
	if limited && len(page.records) >= publicRootFirstMax {
		page.candidateBound = true
	}
	page.records, err = e.applyNoteRootConstraints(ctx, page.records, args)
	return page, err
}

// filterFieldNames lists what a filter may name, for an error about one it may not.
func filterFieldNames(fields map[string]*ontoschema.Field) string {
	names := []string{"notePath", "path", "ref", "title"}
	for name, field := range fields {
		if field != nil && field.Kind != ontoschema.FieldKindNeighbor && field.Kind != ontoschema.FieldKindReverse && field.Kind != ontoschema.FieldKindSection && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return "available fields: " + strings.Join(names, ", ")
}

func (e *executor) validateRootFilters(ctx context.Context, typeName string, raw any) error {
	if warning, invalid := e.validateRootFilterWarning(ctx, typeName, raw); invalid {
		return errors.New(warning.Message)
	}
	return nil
}

func (e *executor) validateRootFilterWarning(ctx context.Context, typeName string, raw any) (diag.Warning, bool) {
	var fields map[string]*ontoschema.Field
	if noteType := e.schema.Types[typeName]; noteType != nil {
		fields = noteType.ByName
	} else if iface := e.schema.Interfaces[typeName]; iface != nil {
		fields = iface.ByName
	}
	resolvers := e.rootFilterResolvers(typeName)
	for _, filter := range rootFilterInputs(raw) {
		name := strings.TrimSpace(filter.Field)
		if name != "" && name != "title" && name != "ref" {
			if err := pushdown.FilterFieldError(name, resolvers...); err != nil {
				return diag.Warning{
					Code:    "unsupported_root_constraint",
					Message: fmt.Sprintf("%s: %s; %s", typeName, err.Error(), filterFieldNames(fields)),
					Path:    name,
				}, true
			}
		}
		if err := pushdown.FilterRangeError(filter, resolvers...); err != nil {
			return diag.Warning{
				Code:    "invalid_range_bound",
				Message: fmt.Sprintf("%s: %s", typeName, err.Error()),
				Path:    name,
			}, true
		}
		field := fields[name]
		if field == nil || field.Kind != ontoschema.FieldKindLink {
			continue
		}
		op := strings.ToLower(strings.TrimSpace(filter.Op))
		if op == "" {
			op = "eq"
		}
		if op != "eq" && op != "in" && op != "exists" {
			return diag.Warning{
				Code:    "link_filter_operator_unsupported",
				Message: fmt.Sprintf("%s.%s is a link: operator %q is unsupported; use eq or in for resolved target membership, or exists", typeName, field.Name, op),
				Path:    field.Name,
			}, true
		}
		if op == "exists" {
			continue
		}
		values := []string{filter.Value}
		if op == "in" {
			values = filter.Values
		}
		if len(values) == 0 {
			return diag.Warning{
				Code:    "link_filter_unresolved",
				Message: fmt.Sprintf("%s.%s link filter %s requires a target value", typeName, field.Name, op),
				Path:    field.Name,
			}, true
		}
		for _, value := range values {
			resolved, warning := e.linkTargetResolver.ResolveLinkTarget(ctx, field, value)
			if resolved == "" {
				code := warning.Code
				if code == "" {
					code = "unsupported_root_constraint"
				}
				path := warning.Path
				if path == "" {
					path = field.Name
				}
				return diag.Warning{
					Code:    code,
					Message: fmt.Sprintf("%s.%s: %s", typeName, field.Name, warning.Message),
					Path:    path,
				}, true
			}
		}
	}
	return diag.Warning{}, false
}

// rootFilterResolvers resolves a root's filter keys against the type, or
// against every concrete implementor of an interface root.
func (e *executor) rootFilterResolvers(typeName string) []pushdown.Resolver {
	if e.schema.Interfaces[typeName] == nil {
		return []pushdown.Resolver{pushdown.SchemaResolver{NoteType: e.schema.Types[typeName]}}
	}
	var resolvers []pushdown.Resolver
	for _, name := range e.possibleConcreteTypes(typeName) {
		resolvers = append(resolvers, pushdown.SchemaResolver{NoteType: e.schema.Types[name]})
	}
	return resolvers
}

func (e *executor) indexedRootTypedNotes(ctx context.Context, typeName string, args map[string]any, set ast.SelectionSet) (rootPage[*noteRecord], error) {
	candidateBound := false
	noteType := e.schema.Types[typeName]
	if noteType == nil && len(noteInterfaceRootTypes(e.schema, typeName)) == 0 || noteType != nil && noteType.Role != ontoschema.TypeRoleNote {
		return rootPage[*noteRecord]{}, nil
	}
	rootPlan := e.indexedOntologyNodeRootPlan(ctx, typeName, args)
	plan, residualFilters, residualSort := rootPlan.indexed, rootPlan.residual, rootPlan.sort
	offset := intValue(args["offset"], 0)
	if residualFilters == nil && residualSort == nil && (e.deps.ReadOverlay == nil || e.deps.ReadOverlay.Empty()) {
		plan.Offset = offset
	} else if offset >= publicRootFirstMax {
		return rootPage[*noteRecord]{}, fmt.Errorf("%s(...) offset must be < %d for residual filters or sort; narrow the query to continue", queryRootFieldName(typeName), publicRootFirstMax)
	}
	needs := e.compileNoteSelectionNeeds(set, e.possibleConcreteTypes(typeName), residualFilters, residualSort)
	if e.deps.ReadOverlay != nil && !e.deps.ReadOverlay.Empty() {
		overlaySort := plan.Sort
		if noteType == nil && len(plan.Predicates) == 0 && len(overlaySort) == 0 {
			// Keep plain interface reads on the bounded indexed overlay path.
			overlaySort = []readmodel.FieldSort{{FieldName: "path", ValueKind: readmodel.FieldSortBuiltin}}
		}
		result, err := e.loaders.scope.TypeInstances(ctx, noderead.TypeInstancesRequest{
			TypeName:   typeName,
			Limit:      publicRootFirstMax,
			Predicates: plan.Predicates,
			Sort:       overlaySort,
		})
		if err != nil {
			return rootPage[*noteRecord]{}, err
		}
		if len(result.Items) >= publicRootFirstMax {
			candidateBound = true
		}
		pathsList := make([]string, 0, len(result.Items))
		typeByPath := make(map[string]string, len(result.Items))
		seedTypes := make(map[string]semdb.OntologyNoteTypeRow, len(result.Items))
		for _, item := range result.Items {
			if strings.TrimSpace(item.NotePath) != "" {
				pathsList = append(pathsList, item.NotePath)
				if resolvedType := strings.TrimSpace(item.ResolvedType); resolvedType != "" {
					typeByPath[item.NotePath] = resolvedType
					seedTypes[item.NotePath] = semdb.OntologyNoteTypeRow{NotePath: item.NotePath, TypeName: resolvedType}
				}
			}
		}
		e.loaders.seedNoteTypes(seedTypes)
		records, err := e.loaders.recordsForPathsWithFields(ctx, pathsList, needs)
		if err != nil {
			return rootPage[*noteRecord]{}, err
		}
		for _, record := range records {
			if record.TypeName == "" {
				record.TypeName = typeByPath[record.Path]
			}
		}
		records, err = e.applyNoteRootConstraints(ctx, records, map[string]any{
			"filters": residualFilters,
			"sort":    residualSort,
			"first":   args["first"],
			"offset":  offset,
		})
		return rootPage[*noteRecord]{records: records, candidateBound: candidateBound}, err
	}
	rows, candidateBound, err := e.queryIndexedRootCandidates(ctx, plan, residualFilters, residualSort)
	if err != nil {
		return rootPage[*noteRecord]{}, err
	}
	records, err := e.noteRecordsFromCatalogRows(ctx, rows, needs)
	if err != nil {
		return rootPage[*noteRecord]{}, err
	}
	residualArgs := map[string]any{
		"filters": residualFilters,
		"sort":    residualSort,
		"first":   args["first"],
	}
	if plan.Offset == 0 {
		residualArgs["offset"] = offset
	}
	records, err = e.applyNoteRootConstraints(ctx, records, residualArgs)
	return rootPage[*noteRecord]{records: records, candidateBound: candidateBound}, err
}

func (e *executor) applyNoteRootConstraints(ctx context.Context, records []*noteRecord, args map[string]any) ([]*noteRecord, error) {
	if args == nil {
		return records, nil
	}
	if rawFilters := args["filters"]; rawFilters != nil {
		filters, linkTargets, err := e.resolvedNoteLinkFilters(ctx, records, rawFilters)
		if err != nil {
			return nil, err
		}
		filtered := records[:0]
		for _, record := range records {
			matches, err := e.noteMatchesRootFilters(record, filters, linkTargets)
			if err != nil {
				return nil, err
			}
			if matches {
				filtered = append(filtered, record)
			}
		}
		records = filtered
	}
	if rawSort := args["sort"]; rawSort != nil {
		e.sortRootNotes(ctx, records, rawSort)
	}
	if offset := intValue(args["offset"], 0); offset > 0 {
		if offset >= len(records) {
			return records[:0], nil
		}
		records = records[offset:]
	}
	first := rootFirst(args, false)
	if first > 0 && len(records) > first {
		records = records[:first]
	}
	return records, nil
}

func (e *executor) resolvedNoteLinkFilters(ctx context.Context, records []*noteRecord, raw any) ([]pushdown.FilterInput, map[string]map[string][]string, error) {
	filters := rootFilterInputs(raw)
	if len(filters) == 0 || len(records) == 0 {
		return filters, nil, nil
	}
	paths := make([]string, 0, len(records))
	for _, record := range records {
		paths = append(paths, record.Path)
	}
	resolved := append([]pushdown.FilterInput(nil), filters...)
	targets := map[string]map[string][]string{}
	loaded := map[string]bool{}
	for i, filter := range filters {
		fieldName := strings.TrimSpace(filter.Field)
		var field *ontoschema.Field
		for _, record := range records {
			if noteType := e.schema.Types[record.TypeName]; noteType != nil && noteType.ByName[fieldName] != nil {
				field = noteType.ByName[fieldName]
				break
			}
		}
		if field == nil || field.Kind != ontoschema.FieldKindLink {
			resolved[i] = filter
			continue
		}
		op := strings.ToLower(strings.TrimSpace(filter.Op))
		if op == "exists" {
			continue
		}
		if op == "in" {
			canonical := make([]string, 0, len(filter.Values))
			for _, value := range filter.Values {
				path, warning := e.linkTargetResolver.ResolveLinkTarget(ctx, field, value)
				if path == "" {
					return nil, nil, fmt.Errorf("%s.%s: %s", records[0].TypeName, field.Name, warning.Message)
				}
				canonical = append(canonical, path)
			}
			resolved[i].Values = canonical
		} else {
			path, warning := e.linkTargetResolver.ResolveLinkTarget(ctx, field, filter.Value)
			if path == "" {
				return nil, nil, fmt.Errorf("%s.%s: %s", records[0].TypeName, field.Name, warning.Message)
			}
			resolved[i].Value = path
		}
		if loaded[fieldName] {
			continue
		}
		loaded[fieldName] = true
		grouped, err := e.loaders.structuralEdges(ctx, paths, fieldName)
		if err != nil {
			return nil, nil, err
		}
		for path, edges := range grouped {
			if targets[path] == nil {
				targets[path] = map[string][]string{}
			}
			for _, edge := range edges {
				targets[path][fieldName] = append(targets[path][fieldName], edge.DstPath)
			}
		}
	}
	return resolved, targets, nil
}
