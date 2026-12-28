package query

import (
	"context"
	"fmt"
	"maps"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/atomicobject/rhizome/pkg/diag"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	"github.com/atomicobject/rhizome/pkg/ontology/pushdown"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/sourceownership"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/vektah/gqlparser/v2/ast"
)

func Execute(ctx context.Context, deps Deps, schema *ontoschema.Schema, prepared *PreparedQuery) Result {
	if schema == nil {
		return Result{Errors: []Error{{Message: "ontology schema is required"}}}
	}
	// Docs: [[ontology-graphql-query-contract#^spec-0042-batching]] and
	// [[noderef-batch-traversal-read-api#^spec-0022-us1-ac1]] keep broad
	// query execution batched and read-only over indexed state plus bounded
	// projection.
	if prepared == nil || prepared.Operation == nil {
		return Result{Errors: []Error{{Message: "prepared query is required"}}}
	}
	if deps.Store == nil {
		return Result{Errors: []Error{{Message: "ontology store is required"}}}
	}
	if deps.NoteReader == nil {
		return Result{Errors: []Error{{Message: "note reader is required"}}}
	}

	var sharedPaths *noderead.SharedNotePathCache
	if deps.ReadOverlay == nil || deps.ReadOverlay.Empty() {
		sharedPaths = noderead.NewSharedNotePathCache()
	}
	loaders, err := newLoadersWithSharedPaths(deps, schema, sharedPaths)
	if err != nil {
		return Result{Errors: []Error{{Message: err.Error()}}}
	}
	exec := executor{
		schema:              schema,
		rootTypes:           prepared.rootTypes,
		executable:          prepared.schema,
		deps:                deps,
		loaders:             loaders,
		variables:           prepared.Variables,
		fragments:           prepared.Document.Fragments,
		sectionsByPath:      make(map[string][]*ontology.SectionNode),
		typedRootCoverage:   make(map[string]typedRootCoverage),
		linkTargetResolver:  pushdown.NewCatalogLinkResolver(schema, deps.Store),
		recordFactPaths:     make(map[string]struct{}),
		recordFactScopes:    make(map[semdb.ValidationScope]struct{}),
		groupReads:          newGroupReads(),
		malformedSources:    malformedSourceReader(ctx, deps),
		validationState:     sync.OnceValue(func() validationStateResult { return readValidationState(ctx, deps.Store) }),
		sharedNotePathCache: sharedPaths,
	}
	data := exec.resolveQuerySelectionSet(ctx, prepared.Operation.SelectionSet, nil)
	exec.fillRecordReferences(ctx, data)
	exec.fillRelationCounts(ctx, data)
	exec.fillRecordFacts(ctx, data)
	result := Result{
		Data:        data,
		Errors:      exec.errors,
		orderedData: orderResponseValue(data, prepared.Operation.SelectionSet, prepared.Document.Fragments),
	}
	if len(exec.typedRootCoverage) > 0 {
		result.Extensions = map[string]any{"typedRoots": exec.typedRootCoverage}
	}
	if len(exec.warnings) > 0 {
		if result.Extensions == nil {
			result.Extensions = map[string]any{}
		}
		result.Extensions["warnings"] = exec.warnings
	}
	if len(exec.truncated) > 0 {
		if result.Extensions == nil {
			result.Extensions = map[string]any{}
		}
		result.Extensions["truncated"] = exec.truncated
	}
	return result
}

// truncatedRead reports a capped read that dropped results. Declared relation
// lists without first stay uncapped and never appear here.
type truncatedRead struct {
	Path     []string `json:"path"`
	Returned int      `json:"returned"`
	Limit    int      `json:"limit"`
}

// addTruncation records the first capped occurrence at each response path;
// paths omit list indices, so one entry stands for every record there.
func (e *executor) addTruncation(path []string, returned, limit int) {
	if e.deferNodeRootReads {
		e.truncatedEvents = append(e.truncatedEvents, orderedTruncated{
			tr:    truncatedRead{Path: cloneStrings(path), Returned: returned, Limit: limit},
			order: e.nextExecOrder(),
		})
		return
	}
	e.appendTruncationUnique(path, returned, limit)
}

func (e *executor) appendTruncationUnique(path []string, returned, limit int) {
	for _, existing := range e.truncated {
		if slices.Equal(existing.Path, path) {
			return
		}
	}
	e.truncated = append(e.truncated, truncatedRead{Path: cloneStrings(path), Returned: returned, Limit: limit})
}

// ExecutePrepared dispatches ordinary GraphQL reads and schema introspection
// through the same prepared-query contract so every caller observes the same
// public GraphQL behavior.
func ExecutePrepared(ctx context.Context, deps Deps, schema *ontoschema.Schema, execSchema *ExecutableSchema, prepared *PreparedQuery) Result {
	if prepared != nil && prepared.Introspection {
		return ExecuteIntrospection(execSchema, prepared)
	}
	return Execute(ctx, deps, schema, prepared)
}

type executor struct {
	ownership      *sourceownership.Policy
	rootTypes      map[string]string
	executable     *ast.Schema
	schema         *ontoschema.Schema
	deps           Deps
	loaders        *loaders
	variables      map[string]any
	fragments      ast.FragmentDefinitionList
	errors         []Error
	warnings       []Warning
	truncated      []truncatedRead
	sectionsByPath map[string][]*ontology.SectionNode
	sourceDeleted  map[string]bool
	notePathCache  *obsidian.NotePathCache

	inboundSectionNeighbors map[string]map[string][]string

	catalogNodesByPath       map[string][]catalogNodeEntry
	catalogNodesKnown        map[string]bool
	catalogHasNoteRoot       map[string]bool
	catalogFieldValuesByNode map[string]map[string][]readmodel.FieldValueRow
	catalogFieldValuesLoaded map[string]map[string]bool
	sectionSubtreeEdges      map[string][]semdb.OntologyEdgeRow
	sectionSubtreeKnown      map[string]bool

	structuralRelations map[string]map[string]prefetchedStructuralRelation
	reverseRelations    map[string]map[string]prefetchedReverseRelation
	typedRootCoverage   map[string]typedRootCoverage
	linkTargetResolver  pushdown.LinkResolver

	// Record facts resolve after the selection tree (fillRecordFacts).
	recordFactPaths  map[string]struct{}
	recordFactScopes map[semdb.ValidationScope]struct{}

	// groupReads is shared by every root of one request.
	groupReads *groupReads
	// malformedSources reads the index's malformed notes once per request.
	malformedSources func() ([]ontoschema.MalformedSource, error)

	// Execution-local read-only sharing across concurrent root workers.
	validationState       func() validationStateResult
	sharedNotePathCache   *noderead.SharedNotePathCache
	sharedResolvePrefetch *sharedResolvePrefetch
	prefetchedTargets     map[string]prefetchedTargetResult
	prefetchedStoredPaths map[string]string
	// Request-local batching state for repeated aliased node(ref:) roots.
	deferNodeRootReads    bool
	currentRootSlot       int
	activeOrigin          []int
	nextSeq               int
	errorOrders           [][]int
	warningOrders         [][]int
	truncatedEvents       []orderedTruncated
	normalizedNotePaths   map[string]string
	pendingNeighborhoods  []*pendingNeighborhood
	pendingWorkspaceLinks []*pendingWorkspaceFieldLinks
}

// Typed roots keep their historic array shape. Coverage is keyed by the
// response alias so independently bounded roots never share page state.
type rootPage[T any] struct {
	records            []T
	candidateBound     bool
	unavailablePaths   []string
	publicationPending bool
}

type typedRootCoverage struct {
	RequestedFirst int    `json:"requestedFirst"`
	ReturnedCount  int    `json:"returnedCount"`
	Offset         int    `json:"offset"`
	HasMore        *bool  `json:"hasMore"`
	NextOffset     *int   `json:"nextOffset"`
	Status         string `json:"status"`
}

type resolvedNode struct {
	Note    *noteRecord
	Section *sectionRecord
	Code    *codeRecord
}

type scoredMatch struct {
	path  string
	score float64
}

func (m scoredMatch) getPath() string { return m.path }

func (e *executor) rootFieldUsesMetadataInventory(field *ast.Field) bool {
	if e == nil || field == nil {
		return false
	}
	name := strings.TrimSpace(field.Name)
	if field.Definition != nil && strings.TrimSpace(field.Definition.Name) != "" {
		name = strings.TrimSpace(field.Definition.Name)
	}
	switch name {
	case "notes":
		args := e.fieldArgs(field)
		if strings.TrimSpace(stringValue(args["find"])) != "" {
			return true
		}
		if args["property"] == nil && len(semanticArgList(args["semantic"])) == 0 {
			typeFilter := strings.TrimSpace(stringValue(args["type"]))
			if _, ok := e.schema.Interfaces[typeFilter]; ok {
				return true
			}
		}
		return false
	default:
		if typeName := e.rootTypes[name]; typeName != "" {
			args := e.fieldArgs(field)
			return strings.TrimSpace(stringValue(args["find"])) != ""
		}
		return false
	}
}

func (e *executor) newChildExecutor(baseOwnership *sourceownership.Policy) *executor {
	return &executor{
		ownership:             baseOwnership.ForReads(paths.NewSymlinkCache()),
		rootTypes:             e.rootTypes,
		executable:            e.executable,
		schema:                e.schema,
		deps:                  e.deps,
		loaders:               newLoadersWithVaultPaths(e.deps, e.schema, e.loaders.vaultPaths, e.sharedNotePathCache),
		variables:             e.variables,
		fragments:             e.fragments,
		sectionsByPath:        make(map[string][]*ontology.SectionNode),
		typedRootCoverage:     make(map[string]typedRootCoverage),
		linkTargetResolver:    pushdown.NewCatalogLinkResolver(e.schema, e.deps.Store),
		recordFactPaths:       make(map[string]struct{}),
		recordFactScopes:      make(map[semdb.ValidationScope]struct{}),
		groupReads:            e.groupReads,
		malformedSources:      e.malformedSources,
		validationState:       e.validationState,
		sharedNotePathCache:   e.sharedNotePathCache,
		sharedResolvePrefetch: e.sharedResolvePrefetch,
	}
}

func (e *executor) resolveQuerySelectionSet(ctx context.Context, set ast.SelectionSet, path []string) map[string]any {
	items := e.collectSelectionItems(set, path, "unsupported root selection", func(condition string) bool {
		return condition == "" || condition == "Query"
	})
	fieldIndices := make([]int, 0, len(items))
	var parallelSlots []int
	var inventorySlots []int
	var nodeRootSlots []int
	for i, item := range items {
		if item.field == nil {
			continue
		}
		slot := len(fieldIndices)
		fieldIndices = append(fieldIndices, i)
		switch {
		case e.rootFieldUsesMetadataInventory(item.field):
			inventorySlots = append(inventorySlots, slot)
		case rootFieldName(item.field) == "node":
			nodeRootSlots = append(nodeRootSlots, slot)
		default:
			parallelSlots = append(parallelSlots, slot)
		}
	}
	// A single node(ref:) root keeps the existing independent execution path.
	if len(nodeRootSlots) == 1 {
		parallelSlots = append(parallelSlots, nodeRootSlots[0])
		nodeRootSlots = nil
	}

	type rootWorkUnit struct {
		slots          []int
		batchNodeRoots bool
	}
	workUnits := make([]rootWorkUnit, 0, len(parallelSlots)+2)
	for _, slot := range parallelSlots {
		workUnits = append(workUnits, rootWorkUnit{slots: []int{slot}})
	}
	if len(inventorySlots) > 0 {
		workUnits = append(workUnits, rootWorkUnit{slots: inventorySlots})
	}
	if len(nodeRootSlots) >= 2 {
		workUnits = append(workUnits, rootWorkUnit{slots: nodeRootSlots, batchNodeRoots: true})
	}

	out := make(map[string]any, len(fieldIndices))
	// Run inline with zero goroutine overhead when there is at most one root
	// work unit (single root, inventory-only roots, or repeated node(ref:)
	// roots sharing one Scope and batched neighborhood/workspace link reads).
	if len(fieldIndices) <= 1 || len(workUnits) <= 1 {
		batchNodes := len(workUnits) == 1 && workUnits[0].batchNodeRoots
		if batchNodes {
			e.deferNodeRootReads = true
			nodeFields := make([]*ast.Field, 0, len(nodeRootSlots))
			for _, slot := range nodeRootSlots {
				nodeFields = append(nodeFields, items[fieldIndices[slot]].field)
			}
			e.prewarmNodeRoots(ctx, nodeFields)
		}
		var slotKeys []string
		var slotValues []any
		var slotOK []bool
		if batchNodes {
			slotKeys = make([]string, len(items))
			slotValues = make([]any, len(items))
			slotOK = make([]bool, len(items))
		}
		for i, item := range items {
			e.currentRootSlot = i
			if item.err != nil {
				e.appendErrorValue(*item.err)
				continue
			}
			key := responseKey(item.field)
			if value, ok := e.resolveRootField(ctx, item.field, append(cloneStrings(path), key)); ok {
				out[key] = value
				if batchNodes {
					slotKeys[i] = key
					slotValues[i] = value
					slotOK[i] = true
				}
			}
		}
		if batchNodes {
			e.fillDeferredNodeRootReads(ctx)
			for i, ok := range slotOK {
				if !ok {
					continue
				}
				e.currentRootSlot = i
				out[slotKeys[i]] = e.fillProjectedRelationCounts(ctx, slotValues[i])
			}
			e.finalizeDeferredOrders()
			e.deferNodeRootReads = false
		}
		return out
	}

	if e.deps.ReadOverlay == nil || e.deps.ReadOverlay.Empty() {
		resolveFields := make([]*ast.Field, 0, len(parallelSlots))
		for _, slot := range parallelSlots {
			resolveFields = append(resolveFields, items[fieldIndices[slot]].field)
		}
		e.sharedResolvePrefetch = e.newSharedResolvePrefetch(resolveFields)
	}

	type rootFieldResult struct {
		key               string
		value             any
		ok                bool
		errors            []Error
		warnings          []Warning
		truncated         []truncatedRead
		typedRootCoverage map[string]typedRootCoverage
		recordFactPaths   map[string]struct{}
		recordFactScopes  map[semdb.ValidationScope]struct{}
	}
	results := make([]rootFieldResult, len(fieldIndices))
	baseOwnership := e.ownership
	if baseOwnership == nil {
		baseOwnership = sourceownership.Load(e.deps.VaultDef.BasePath())
	}

	workers := min(len(workUnits), max(2, min(runtime.GOMAXPROCS(0), 4)))
	var nextUnit atomic.Int64
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for {
				unitIdx := int(nextUnit.Add(1) - 1)
				if unitIdx >= len(workUnits) {
					return
				}
				unit := workUnits[unitIdx]
				child := e.newChildExecutor(baseOwnership)
				if unit.batchNodeRoots {
					child.deferNodeRootReads = true
					nodeFields := make([]*ast.Field, 0, len(unit.slots))
					for _, slot := range unit.slots {
						nodeFields = append(nodeFields, items[fieldIndices[slot]].field)
					}
					child.prewarmNodeRoots(ctx, nodeFields)
					unitValues := make([]any, len(unit.slots))
					unitKeys := make([]string, len(unit.slots))
					unitOK := make([]bool, len(unit.slots))
					for idx, slot := range unit.slots {
						child.currentRootSlot = slot
						field := items[fieldIndices[slot]].field
						key := responseKey(field)
						unitKeys[idx] = key
						value, ok := child.resolveRootField(ctx, field, append(cloneStrings(path), key))
						unitValues[idx] = value
						unitOK[idx] = ok
					}
					child.fillDeferredNodeRootReads(ctx)
					for idx, slot := range unit.slots {
						if unitOK[idx] {
							child.currentRootSlot = slot
							unitValues[idx] = child.fillProjectedRelationCounts(ctx, unitValues[idx])
						}
					}
					child.sortDeferredDiagnostics()
					child.deferNodeRootReads = false

					errsBySlot := make(map[int][]Error)
					for i, errVal := range child.errors {
						slot := unit.slots[0]
						if i < len(child.errorOrders) && len(child.errorOrders[i]) > 0 {
							slot = child.errorOrders[i][0]
						}
						errsBySlot[slot] = append(errsBySlot[slot], errVal)
					}
					warnsBySlot := make(map[int][]Warning)
					for i, warnVal := range child.warnings {
						slot := unit.slots[0]
						if i < len(child.warningOrders) && len(child.warningOrders[i]) > 0 {
							slot = child.warningOrders[i][0]
						}
						warnsBySlot[slot] = append(warnsBySlot[slot], warnVal)
					}
					truncBySlot := make(map[int][]truncatedRead)
					for _, ev := range child.truncatedEvents {
						slot := unit.slots[0]
						if len(ev.order) > 0 {
							slot = ev.order[0]
						}
						truncBySlot[slot] = append(truncBySlot[slot], ev.tr)
					}
					for idx, slot := range unit.slots {
						res := rootFieldResult{
							key:       unitKeys[idx],
							value:     unitValues[idx],
							ok:        unitOK[idx],
							errors:    errsBySlot[slot],
							warnings:  warnsBySlot[slot],
							truncated: truncBySlot[slot],
						}
						if idx == 0 {
							cov := make(map[string]typedRootCoverage, len(child.typedRootCoverage))
							maps.Copy(cov, child.typedRootCoverage)
							factPaths := make(map[string]struct{}, len(child.recordFactPaths))
							maps.Copy(factPaths, child.recordFactPaths)
							factScopes := make(map[semdb.ValidationScope]struct{}, len(child.recordFactScopes))
							maps.Copy(factScopes, child.recordFactScopes)
							res.typedRootCoverage = cov
							res.recordFactPaths = factPaths
							res.recordFactScopes = factScopes
						}
						results[slot] = res
					}
					continue
				}
				for _, slot := range unit.slots {
					field := items[fieldIndices[slot]].field
					key := responseKey(field)
					errStart := len(child.errors)
					warnStart := len(child.warnings)
					truncStart := len(child.truncated)
					value, ok := child.resolveRootField(ctx, field, append(cloneStrings(path), key))
					if ok {
						value = child.fillProjectedRelationCounts(ctx, value)
					}
					cov := make(map[string]typedRootCoverage, len(child.typedRootCoverage))
					maps.Copy(cov, child.typedRootCoverage)
					clear(child.typedRootCoverage)
					factPaths := make(map[string]struct{}, len(child.recordFactPaths))
					maps.Copy(factPaths, child.recordFactPaths)
					clear(child.recordFactPaths)
					factScopes := make(map[semdb.ValidationScope]struct{}, len(child.recordFactScopes))
					maps.Copy(factScopes, child.recordFactScopes)
					clear(child.recordFactScopes)
					results[slot] = rootFieldResult{
						key:               key,
						value:             value,
						ok:                ok,
						errors:            append([]Error(nil), child.errors[errStart:]...),
						warnings:          append([]Warning(nil), child.warnings[warnStart:]...),
						truncated:         append([]truncatedRead(nil), child.truncated[truncStart:]...),
						typedRootCoverage: cov,
						recordFactPaths:   factPaths,
						recordFactScopes:  factScopes,
					}
				}
			}
		}()
	}
	wg.Wait()

	slot := 0
	for _, item := range items {
		if item.err != nil {
			e.errors = append(e.errors, *item.err)
			continue
		}
		res := results[slot]
		slot++
		if res.ok {
			out[res.key] = res.value
		}
		e.errors = append(e.errors, res.errors...)
		e.warnings = append(e.warnings, res.warnings...)
		for _, tr := range res.truncated {
			e.addTruncation(tr.Path, tr.Returned, tr.Limit)
		}
		for k, v := range res.typedRootCoverage {
			e.typedRootCoverage[k] = v
		}
		for p := range res.recordFactPaths {
			e.recordFactPaths[p] = struct{}{}
		}
		for sc := range res.recordFactScopes {
			e.recordFactScopes[sc] = struct{}{}
		}
	}
	return out
}

func (e *executor) fieldArgs(field *ast.Field) map[string]any {
	if field == nil {
		return nil
	}
	return field.ArgumentMap(e.variables)
}

func fieldHasArg(field *ast.Field, name string) bool {
	if field == nil {
		return false
	}
	for _, arg := range field.Arguments {
		if arg != nil && arg.Name == name {
			return true
		}
	}
	return false
}

func rootFirst(args map[string]any, semantic bool) int {
	return rootFirstMax(args, semantic, publicRootFirstMax)
}

func rootFirstMax(args map[string]any, semantic bool, maxFirst int) int {
	defaultFirst := 20
	if semantic {
		if present, _ := args["__firstPresent"].(bool); !present {
			defaultFirst = 100
		}
	}
	first := intValue(args["first"], defaultFirst)
	if first <= 0 {
		first = defaultFirst
	}
	if maxFirst > 0 && first > maxFirst {
		first = maxFirst
	}
	return first
}

func (e *executor) resolveRootField(ctx context.Context, field *ast.Field, path []string) (any, bool) {
	name := strings.TrimSpace(field.Name)
	if field.Definition != nil && strings.TrimSpace(field.Definition.Name) != "" {
		name = strings.TrimSpace(field.Definition.Name)
	}
	switch name {
	case "__typename", "__schema", "__type":
		introspection := introspectionExecutor{schema: e.executable, variables: e.variables, fragments: e.fragments}
		value := introspection.resolveField(introspectionValue{kind: "Query"}, field, path)
		for _, err := range introspection.errors {
			e.appendErrorValue(err)
		}
		return value, true
	case "node":
		args := e.fieldArgs(field)
		resolved, err := e.rootNode(ctx, stringValue(args["ref"]))
		if err != nil {
			e.addError(path, err.Error())
			return nil, false
		}
		if resolved == nil {
			return nil, true
		}
		return e.resolveAnyNodeSelectionSet(ctx, resolved, field.SelectionSet, path), true
	case "nodes":
		return e.resolveNodeBatchSelectionSet(ctx, field, path), true
	case "note":
		args := e.fieldArgs(field)
		record, err := e.rootNoteFromArgs(ctx, args)
		if err != nil {
			e.addError(path, err.Error())
			return nil, false
		}
		if record == nil || e.noteSourceDeleted(record.Path) {
			return nil, true
		}
		return e.resolveNodeSelectionSet(ctx, record, field.SelectionSet, path), true
	case "notes":
		args := e.fieldArgs(field)
		args["__firstPresent"] = fieldHasArg(field, "first")
		requestedFirst := rootFirst(args, len(semanticArgList(args["semantic"])) > 0)
		records, err := e.rootNotesWithMax(ctx, argsWithFirst(args, requestedFirst+1), requestedFirst+1)
		if err != nil {
			e.addError(path, err.Error())
			records = nil
		}
		records, truncated := trimRecordsForPage(records, requestedFirst)
		return e.resolveNoteConnectionSelectionSet(ctx, records, nil, requestedFirst, truncated, field.SelectionSet, path), true
	case "search":
		return e.resolveSearchSelectionSet(ctx, field, path), true
	case "validation":
		return e.resolveValidationSelectionSet(ctx, field, path), true
	case "groupCounts":
		return e.resolveGroupCounts(ctx, field, path)
	case "similarNodes":
		return e.resolveSimilarNodes(ctx, field, path)
	case "resolve":
		args := e.fieldArgs(field)
		return e.resolveRefSelectionSet(ctx, stringValue(args["ref"]), field.SelectionSet, path), true
	default:
		if _, ok := e.depsRuntimeRoot(name); ok {
			return e.resolveRuntimeRoot(ctx, field, path)
		}
		if typeName := e.rootTypes[name]; typeName != "" {
			args := e.fieldArgs(field)
			args["__firstPresent"] = fieldHasArg(field, "first")
			first := rootFirst(args, len(semanticArgList(args["semantic"])) > 0)
			offset := intValue(args["offset"], 0)
			fetchFirst := first + 1
			if fetchFirst > publicRootFirstMax {
				fetchFirst = publicRootFirstMax
			}
			selector := stringValue(args["find"]) != "" || args["property"] != nil || len(semanticArgList(args["semantic"])) > 0 || args["text"] != nil
			if selector {
				if offset >= publicRootFirstMax {
					e.addError(path, fmt.Sprintf("%s(...) offset must be < %d for find, property, semantic, or text selection; narrow the query to continue", name, publicRootFirstMax))
					return nil, false
				}
				fetchFirst = min(fetchFirst, publicRootFirstMax-offset)
				if args["filters"] != nil || args["sort"] != nil {
					// Filters and sort must see the full bounded selector window
					// before pagination; otherwise a later match can disappear.
					args["first"] = publicRootFirstMax
				} else {
					args["first"] = offset + fetchFirst
				}
				if intValue(args["first"], 0) == publicRootFirstMax {
					args["__selectorCandidateLimit"] = true
				}
				args["offset"] = 0 // selector results are sliced after their ranked candidate read
			} else {
				args["first"] = fetchFirst
			}
			noteType := e.schema.Types[typeName]
			isEmbeddedRoot := (noteType != nil && noteType.Role == ontoschema.TypeRoleEmbeddedNode) || (noteType == nil && len(embeddedInterfaceRootTypes(e.schema, typeName)) > 0)
			if isEmbeddedRoot {
				page, err := e.rootEmbeddedNodes(ctx, typeName, args, field.SelectionSet)
				if err != nil {
					e.addError(path, err.Error())
					return nil, false
				}
				e.warnTextSearchUnavailable(path, page.unavailablePaths, page.publicationPending)
				records, hasMore := pageTypedRootRecords(page.records, first, offset, selector)
				if selector {
					if err := e.projectEmbeddedRootRecordsIfNeeded(ctx, records, field.SelectionSet); err != nil {
						e.addError(path, err.Error())
						return nil, false
					}
				}
				coverage := newTypedRootCoverage(first, offset, len(records), hasMore, fetchFirst <= first, page.candidateBound)
				e.typedRootCoverage[path[len(path)-1]] = coverage
				e.warnMalformedSources(ctx, typeName, args, typedRootMetadataFields(args, coverage.partial()), coverage.partial(), path)
				return e.resolveSectionList(ctx, records, field.SelectionSet, path), true
			}
			page, err := e.rootTypedNotes(ctx, typeName, args, field.SelectionSet)
			if err != nil {
				e.addError(path, err.Error())
				return nil, false
			}
			e.warnTextSearchUnavailable(path, page.unavailablePaths, page.publicationPending)
			records, hasMore := pageTypedRootRecords(page.records, first, offset, selector)
			coverage := newTypedRootCoverage(first, offset, len(records), hasMore, fetchFirst <= first, page.candidateBound)
			e.typedRootCoverage[path[len(path)-1]] = coverage
			e.warnMalformedSources(ctx, typeName, args, typedRootMetadataFields(args, coverage.partial()), coverage.partial(), path)
			return e.resolveNodeList(ctx, records, field.SelectionSet, path), true
		}
		e.addError(path, fmt.Sprintf("unsupported root field %q", name))
		return nil, false
	}
}

func (e *executor) warnTextSearchUnavailable(path, missing []string, publicationPending bool) {
	if len(missing) > 0 {
		e.addWarning(path, "source_unavailable", fmt.Sprintf(
			"Text search may have missed notes with unavailable data (%d total, including %s). Retry after indexing finishes.", len(missing), sourcePathSample(missing)))
	} else if publicationPending {
		e.addWarning(path, "source_unavailable",
			"Text search ran while indexing was updating notes. Retry after indexing finishes.")
	}
}

func (e *executor) depsRuntimeRoot(name string) (RuntimeRootKind, bool) {
	roots := builtinRuntimeRoots()
	kind, ok := roots[name]
	return kind, ok
}

type nodeBatchItem struct {
	Input string
	Ref   *ontology.NodeRef
	Node  *resolvedNode
	Error *diag.Warning
}

func (e *executor) resolveNodeBatchSelectionSet(ctx context.Context, field *ast.Field, path []string) map[string]any {
	args := e.fieldArgs(field)
	first := boundedInt(args["first"], 50, nestedFieldFirstMax)
	refs := stringListValue(args["refs"])
	if len(refs) > first {
		refs = refs[:first]
		e.addTruncation(path, first, first)
	}
	noteFields, assessmentNeed := e.compileNodeBatchHydrateFields(field.SelectionSet)
	pathsList := make([]string, 0, len(refs))
	nonExplicit := make([]string, 0)
	for _, input := range refs {
		if ref, ok := explicitNodePathRefFromString(input); ok {
			if !isCodeNodeKind(ref.Kind) {
				pathsList = append(pathsList, ref.NotePath)
			}
		} else if trimmed := strings.TrimSpace(input); trimmed != "" {
			nonExplicit = append(nonExplicit, trimmed)
		}
	}
	if len(nonExplicit) > 0 {
		e.prefetchResolveTargets(ctx, nonExplicit, noteFields)
		for _, input := range nonExplicit {
			if outcome, ok := e.prefetchedTargets[input]; ok && outcome.ok && !isCodeNodeKind(outcome.ref.Kind) && outcome.ref.NotePath != "" {
				pathsList = append(pathsList, outcome.ref.NotePath)
			}
		}
	}
	if len(pathsList) > 0 {
		if canonical, err := e.loaders.scope.StoredNotePaths(ctx, pathsList); err == nil {
			if _, err := e.loaders.ontologyTypesByPaths(ctx, canonical); err == nil {
				_, _ = e.loaders.recordsForPathsWithFields(ctx, canonical, noteFields)
			}
			switch assessmentNeed {
			case noteAssessmentFull:
				_, _ = e.loaders.assessmentsByPaths(ctx, canonical)
			case noteAssessmentIssuesOnly:
				_, _ = e.loaders.issueAssessmentsByPaths(ctx, canonical)
			}
		}
	}
	items := make([]nodeBatchItem, 0, len(refs))
	unresolved := 0
	for _, ref := range refs {
		label := strings.TrimSpace(ref)
		node, err := e.rootNodeWithFields(ctx, ref, noteFields)
		item := nodeBatchItem{Input: label}
		if err != nil {
			unresolved++
			item.Error = &diag.Warning{Code: "unresolved_ref", Message: err.Error()}
			items = append(items, item)
			continue
		}
		if node == nil {
			unresolved++
			item.Error = &diag.Warning{Code: "unresolved_ref", Message: "node ref did not resolve"}
			items = append(items, item)
			continue
		}
		ref := e.resolvedNodeRef(node)
		item.Ref = &ref
		item.Node = node
		items = append(items, item)
	}
	if unresolved > 0 {
		e.addWarning(path, "unresolved_ref", fmt.Sprintf("%d of %d requested nodes could not be resolved. Inspect items.error.", unresolved, len(refs)))
	}
	out := make(map[string]any)
	for _, selection := range field.SelectionSet {
		current, ok := selection.(*ast.Field)
		if !ok {
			continue
		}
		key := responseKey(current)
		switch current.Name {
		case "__typename":
			out[key] = current.ObjectDefinition.Name
		case "items":
			rows := make([]any, 0, len(items))
			for _, item := range items {
				rows = append(rows, e.resolveNodeBatchItemSelectionSet(ctx, item, current.SelectionSet, append(path, key)))
			}
			out[key] = rows
		case "pageInfo":
			out[key] = e.resolvePageInfoSelectionSet(pageInfo{QueryShapeVersion: "v1", RequestedFirst: first, ReturnedCount: len(items), Truncated: len(stringListValue(args["refs"])) > len(items), MaxFirst: nestedFieldFirstMax}, current.SelectionSet, append(path, key))
		default:
			e.addError(append(path, key), fmt.Sprintf("field %q does not exist on NodeBatchResult", current.Name))
		}
	}
	return out
}

func (e *executor) resolveNodeBatchItemSelectionSet(ctx context.Context, item nodeBatchItem, set ast.SelectionSet, path []string) map[string]any {
	out := make(map[string]any)
	for _, selection := range set {
		field, ok := selection.(*ast.Field)
		if !ok {
			continue
		}
		key := responseKey(field)
		switch field.Name {
		case "__typename":
			out[key] = field.ObjectDefinition.Name
		case "requestedRef":
			out[key] = item.Input
		case "ref":
			if item.Ref == nil {
				out[key] = nil
			} else {
				out[key] = e.nodeRefGraphQLValue(*item.Ref, field.SelectionSet)
			}
		case "node":
			if item.Node == nil {
				out[key] = nil
			} else {
				firstError := len(e.errors)
				out[key] = e.resolveAnyNodeSelectionSet(ctx, item.Node, field.SelectionSet, append(path, key))
				for i := firstError; i < len(e.errors); i++ {
					extensions := make(map[string]any, len(e.errors[i].Extensions)+1)
					maps.Copy(extensions, e.errors[i].Extensions)
					extensions["requestedRef"] = item.Input
					e.errors[i].Extensions = extensions
				}
			}
		case "error":
			if item.Error == nil {
				out[key] = nil
			} else {
				rows := e.resolveWarnings([]diag.Warning{*item.Error}, field.SelectionSet, append(path, key))
				if len(rows) > 0 {
					out[key] = rows[0]
				} else {
					out[key] = map[string]any{}
				}
			}
		default:
			e.addError(append(path, key), fmt.Sprintf("field %q does not exist on NodeBatchItem", field.Name))
		}
	}
	return out
}
