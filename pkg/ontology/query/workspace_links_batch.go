package query

import (
	"context"
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/vektah/gqlparser/v2/ast"
)

type workspaceLinkBatchCtx struct {
	wsID           int
	workspacePath  []string
	workspaceOrder []int
	fromPath       string
	projection     *ontology.NodeProjection
}

type pendingWorkspaceFieldLinks struct {
	target         map[string]any
	targetKey      string
	wsID           int
	workspacePath  []string
	workspaceOrder []int
	fromPath       string
	projection     *ontology.NodeProjection
	item           ontology.NodeFieldState
	set            ast.SelectionSet
	path           []string
	order          []int
}

func (e *executor) fillWorkspaceFieldLinksOnce(ctx context.Context) bool {
	if len(e.pendingWorkspaceLinks) == 0 {
		return false
	}
	pending := e.pendingWorkspaceLinks
	e.pendingWorkspaceLinks = nil
	if e.loaders == nil || e.loaders.scope == nil {
		for _, p := range pending {
			e.withExecOrigin(p.order, func() {
				p.target[p.targetKey] = e.resolveWorkspaceFieldLinks(p.item, fieldLinkTargets{}, p.set, p.path)
			})
		}
		return true
	}
	scope := e.loaders.scope

	projections := make([]*ontology.NodeProjection, 0, len(pending))
	seenProj := make(map[*ontology.NodeProjection]struct{}, len(pending))
	wantsTitle := false
	for _, p := range pending {
		if p.projection != nil && e.linkField(p.item) && len(p.item.Values) > 0 {
			if _, dup := seenProj[p.projection]; !dup {
				seenProj[p.projection] = struct{}{}
				projections = append(projections, p.projection)
			}
		}
		if !wantsTitle && e.selectionHasField(p.set, "title") {
			wantsTitle = true
		}
	}

	var indexed map[string][]readmodel.FieldValueRow
	if len(projections) > 0 {
		var err error
		indexed, err = scope.IndexedFieldValues(ctx, projections)
		if err != nil {
			if ctx.Err() == nil {
				e.resolveWorkspaceFieldLinksPerWorkspace(ctx, pending)
				return true
			}
			reported := make(map[int]struct{})
			for _, p := range pending {
				if p.projection == nil || !e.linkField(p.item) || len(p.item.Values) == 0 {
					continue
				}
				if _, seen := reported[p.wsID]; !seen {
					reported[p.wsID] = struct{}{}
					e.withExecOrigin(p.workspaceOrder, func() {
						e.addError(p.workspacePath, err.Error())
					})
				}
			}
			for _, p := range pending {
				e.withExecOrigin(p.order, func() {
					p.target[p.targetKey] = e.resolveWorkspaceFieldLinks(p.item, fieldLinkTargets{}, p.set, p.path)
				})
			}
			return true
		}
	}

	type unresolvedEntry struct {
		wsID int
		key  fieldLinkKey
	}
	type unresolvedGroup struct {
		valOrder []string
		byVal    map[string][]unresolvedEntry
		wsOrder  []*pendingWorkspaceFieldLinks
		seenWS   map[int]struct{}
	}
	indexedRefs := map[fieldLinkKey]ontology.NodeRef{}
	indexedKeys := make([]fieldLinkKey, 0)
	wsHadIndexedRef := map[int]bool{}
	unresolvedByFromPath := map[string]*unresolvedGroup{}
	var fromPathOrder []string

	for _, p := range pending {
		if p.projection == nil {
			continue
		}
		rows := indexed[noderead.RefIdentityKey(p.projection.Ref)]
		field := p.item
		if e.recordReferenceField(field) {
			targets := recordReferenceValueTargets(p.projection, field, rows)
			for i := range field.Values {
				if ref, ok := targets[i]; ok {
					key := fieldLinkKeyFor(field, i)
					if _, exists := indexedRefs[key]; !exists {
						indexedKeys = append(indexedKeys, key)
					}
					indexedRefs[key] = ref
					wsHadIndexedRef[p.wsID] = true
				}
			}
			continue
		}
		if field.Capability.ValueKind != ontology.NodeFieldValueKindRelation {
			continue
		}
		for i, value := range field.Values {
			value = strings.TrimSpace(value)
			if value == "" {
				continue
			}
			key := fieldLinkKeyFor(field, i)
			row, ok := noderead.IndexedLinkRow(rows, field.Name, value)
			if !ok {
				grp := unresolvedByFromPath[p.fromPath]
				if grp == nil {
					grp = &unresolvedGroup{
						byVal:  map[string][]unresolvedEntry{},
						seenWS: map[int]struct{}{},
					}
					unresolvedByFromPath[p.fromPath] = grp
					fromPathOrder = append(fromPathOrder, p.fromPath)
				}
				if _, seenVal := grp.byVal[value]; !seenVal {
					grp.valOrder = append(grp.valOrder, value)
				}
				grp.byVal[value] = append(grp.byVal[value], unresolvedEntry{wsID: p.wsID, key: key})
				if _, seenWS := grp.seenWS[p.wsID]; !seenWS {
					grp.seenWS[p.wsID] = struct{}{}
					grp.wsOrder = append(grp.wsOrder, p)
				}
				continue
			}
			if ref, ok := noderead.IndexedLinkTargetRef(row); ok {
				if _, exists := indexedRefs[key]; !exists {
					indexedKeys = append(indexedKeys, key)
				}
				indexedRefs[key] = ref
				wsHadIndexedRef[p.wsID] = true
			}
		}
	}

	noteFields := &noderead.NoteHydrateFields{
		NeedMetadata:  true,
		NeedTypes:     true,
		NeedTitleRole: wantsTitle,
	}
	links := fieldLinkTargets{}
	wsFailed := map[int]bool{}
	if len(indexedRefs) > 0 {
		refs := make([]ontology.NodeRef, 0, len(indexedKeys))
		seen := make(map[string]struct{}, len(indexedKeys))
		for _, key := range indexedKeys {
			ref := indexedRefs[key]
			idKey := noderead.RefIdentityKey(ref)
			if _, ok := seen[idKey]; !ok {
				seen[idKey] = struct{}{}
				refs = append(refs, ref)
			}
		}
		records, err := scope.Hydrate(ctx, refs, noderead.HydrateOptions{
			Profile:    noderead.HydrateSummary,
			NoteFields: noteFields,
		})
		if err != nil {
			if ctx.Err() == nil && len(wsHadIndexedRef) > 1 {
				e.resolveWorkspaceFieldLinksPerWorkspace(ctx, pending)
				return true
			}
			reported := make(map[int]struct{})
			for _, p := range pending {
				if !wsHadIndexedRef[p.wsID] {
					continue
				}
				wsFailed[p.wsID] = true
				if _, seen := reported[p.wsID]; !seen {
					reported[p.wsID] = struct{}{}
					e.withExecOrigin(p.workspaceOrder, func() {
						e.addError(p.workspacePath, err.Error())
					})
				}
			}
		} else {
			byKey := make(map[string]noderead.NodeRecord, len(records))
			for _, record := range records {
				byKey[noderead.RefIdentityKey(record.Ref)] = record
			}
			for _, key := range indexedKeys {
				ref := indexedRefs[key]
				if record, ok := byKey[noderead.RefIdentityKey(ref)]; ok && strings.TrimSpace(record.Path) != "" {
					links[key] = fieldLinkTarget{Ref: record.Ref, Title: record.Title}
				}
			}
		}
	}

	for _, fromPath := range fromPathOrder {
		grp := unresolvedByFromPath[fromPath]
		activeWS := make([]*pendingWorkspaceFieldLinks, 0, len(grp.wsOrder))
		for _, p := range grp.wsOrder {
			if !wsFailed[p.wsID] {
				activeWS = append(activeWS, p)
			}
		}
		if len(activeWS) == 0 || len(grp.valOrder) == 0 {
			continue
		}
		targets := make([]noderead.NodeTarget, 0, len(grp.valOrder))
		for _, value := range grp.valOrder {
			hasActive := false
			for _, entry := range grp.byVal[value] {
				if !wsFailed[entry.wsID] {
					hasActive = true
					break
				}
			}
			if hasActive {
				targets = append(targets, noderead.NodeTarget{Input: value})
			}
		}
		if len(targets) == 0 {
			continue
		}
		result, err := scope.Resolve(ctx, noderead.ResolveRequest{
			IndexOnly: true,
			Targets:   targets,
			FromPath:  fromPath,
			Hydrate:   noderead.HydrateOptions{Profile: noderead.HydrateSummary, NoteFields: noteFields},
		})
		if err != nil {
			if ctx.Err() == nil && len(activeWS) > 1 {
				for _, ws := range activeWS {
					wsTargets := make([]noderead.NodeTarget, 0)
					for _, value := range grp.valOrder {
						for _, entry := range grp.byVal[value] {
							if entry.wsID == ws.wsID {
								wsTargets = append(wsTargets, noderead.NodeTarget{Input: value})
								break
							}
						}
					}
					if len(wsTargets) == 0 {
						continue
					}
					wsRes, wsErr := scope.Resolve(ctx, noderead.ResolveRequest{
						IndexOnly: true,
						Targets:   wsTargets,
						FromPath:  fromPath,
						Hydrate:   noderead.HydrateOptions{Profile: noderead.HydrateSummary, NoteFields: noteFields},
					})
					if wsErr != nil {
						e.withExecOrigin(ws.workspaceOrder, func() {
							e.addError(ws.workspacePath, wsErr.Error())
						})
						continue
					}
					for _, item := range wsRes.Resolved {
						if !item.Ref.IsZero() && strings.TrimSpace(item.Record.Path) != "" {
							for _, entry := range grp.byVal[item.Input] {
								if entry.wsID == ws.wsID {
									links[entry.key] = fieldLinkTarget{Ref: item.Ref, Title: item.Record.Title}
								}
							}
						}
					}
				}
				continue
			}
			for _, p := range activeWS {
				e.withExecOrigin(p.workspaceOrder, func() {
					e.addError(p.workspacePath, err.Error())
				})
			}
			continue
		}
		for _, item := range result.Resolved {
			if !item.Ref.IsZero() && strings.TrimSpace(item.Record.Path) != "" {
				for _, entry := range grp.byVal[item.Input] {
					if !wsFailed[entry.wsID] {
						links[entry.key] = fieldLinkTarget{Ref: item.Ref, Title: item.Record.Title}
					}
				}
			}
		}
	}

	for _, p := range pending {
		itemLinks := links
		if wsFailed[p.wsID] {
			itemLinks = fieldLinkTargets{}
		}
		e.withExecOrigin(p.order, func() {
			p.target[p.targetKey] = e.resolveWorkspaceFieldLinks(p.item, itemLinks, p.set, p.path)
		})
	}
	return true
}

// resolveWorkspaceFieldLinksPerWorkspace isolates non-cancellation batch
// failures by re-running the existing per-workspace resolver in creation order
// so staged or healthy workspaces are unaffected by a failing sibling.
func (e *executor) resolveWorkspaceFieldLinksPerWorkspace(ctx context.Context, pending []*pendingWorkspaceFieldLinks) {
	type wsGroup struct {
		first *pendingWorkspaceFieldLinks
		items []*pendingWorkspaceFieldLinks
	}
	byWS := make(map[int]*wsGroup)
	var wsOrder []int
	for _, p := range pending {
		g, ok := byWS[p.wsID]
		if !ok {
			g = &wsGroup{first: p}
			byWS[p.wsID] = g
			wsOrder = append(wsOrder, p.wsID)
		}
		g.items = append(g.items, p)
	}
	for _, wsID := range wsOrder {
		g := byWS[wsID]
		ownersByProj := make(map[*ontology.NodeProjection]int)
		owners := make([]workspaceFieldOwner, 0, len(g.items))
		for _, p := range g.items {
			if p.projection == nil {
				continue
			}
			if idx, ok := ownersByProj[p.projection]; ok {
				owners[idx].Fields = append(owners[idx].Fields, p.item)
			} else {
				ownersByProj[p.projection] = len(owners)
				owners = append(owners, workspaceFieldOwner{
					Projection: p.projection,
					Fields:     []ontology.NodeFieldState{p.item},
				})
			}
		}
		var links fieldLinkTargets
		e.withExecOrigin(g.first.workspaceOrder, func() {
			links = e.workspaceFieldLinks(ctx, g.first.fromPath, owners, g.first.workspacePath)
		})
		for _, p := range g.items {
			e.withExecOrigin(p.order, func() {
				p.target[p.targetKey] = e.resolveWorkspaceFieldLinks(p.item, links, p.set, p.path)
			})
		}
	}
}

func (e *executor) workspaceSelectionUsesLeanFastPath(set ast.SelectionSet) bool {
	selected, ok := false, true
	e.eachSelectionField(set, func(field *ast.Field) {
		selected = true
		switch field.Name {
		case "source":
		case "fields":
			if !e.selectionOnlyHasFields(field.SelectionSet, "name", "kind", "sourceKind", "present", "values", "links") {
				ok = false
			}
		default:
			ok = false
		}
	})
	return selected && ok
}

func (e *executor) resolveLeanWorkspaceSelectionSet(projection *ontology.NodeProjection, set ast.SelectionSet, path []string, linkBatch *workspaceLinkBatchCtx) map[string]any {
	var leanFields []ontology.NodeFieldState
	fieldsBuilt := false
	out := make(map[string]any)
	e.eachSelectionField(set, func(field *ast.Field) {
		key := responseKey(field)
		switch field.Name {
		case "__typename":
			out[key] = field.ObjectDefinition.Name
		case "source":
			out[key] = projection.SourceContent()
		case "fields":
			if !fieldsBuilt {
				fieldsBuilt = true
				leanFields = leanWorkspaceFieldsFromProjection(projection)
			}
			items := make([]any, 0, len(leanFields))
			for _, item := range leanFields {
				items = append(items, e.resolveWorkspaceFieldDeferred(item, fieldLinkTargets{}, linkBatch, field.SelectionSet, append(path, key)))
			}
			out[key] = items
		}
	})
	return out
}

func leanWorkspaceFieldsFromProjection(projection *ontology.NodeProjection) []ontology.NodeFieldState {
	if projection == nil || len(projection.Fields) == 0 {
		return nil
	}
	names := make([]string, 0, len(projection.Fields))
	for name := range projection.Fields {
		names = append(names, name)
	}
	sort.Strings(names)
	ownerType := firstNonEmpty(projection.ResolvedType, projection.Ref.TypeName)
	if projection.Type != nil {
		ownerType = projection.Type.Name
	}
	out := make([]ontology.NodeFieldState, 0, len(names))
	for _, name := range names {
		binding := projection.Fields[name]
		valueKind := ontology.NodeFieldValueKindText
		if projection.Type != nil {
			if f := projection.Type.ByName[name]; f != nil && f.Kind == ontoschema.FieldKindLink {
				valueKind = ontology.NodeFieldValueKindRelation
			}
		}
		out = append(out, ontology.NodeFieldState{
			Name:       name,
			Kind:       binding.Kind,
			SourceKind: binding.SourceKind,
			Present:    binding.Present,
			Values:     append([]string(nil), binding.Values...),
			Capability: ontology.NodeFieldCapability{
				OwnerRef:  projection.Ref,
				OwnerType: ownerType,
				ValueKind: valueKind,
			},
		})
	}
	return out
}
