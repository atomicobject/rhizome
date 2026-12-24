package query

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
)

const (
	schemaMapMaxDescriptionRunes      = 120
	schemaMapMaxEnumValues            = 16
	schemaMapMaxFieldsPerType         = 32
	schemaMapMaxRelationsPerDirection = 32
	schemaMapExampleFirst             = 5
	schemaMapMaxSuggestions           = 5
)

// SchemaMap is a compact, budget-bounded projection of the compiled ontology
// vocabulary, roots, field capabilities, relationships, and runnable examples.
type SchemaMap struct {
	Types        []SchemaMapType `json:"types"`
	TotalTypes   int             `json:"totalTypes"`
	MatchedCount int             `json:"matchedCount,omitempty"`
	OmittedCount int             `json:"omittedCount,omitempty"`
	Suggestions  []string        `json:"suggestions,omitempty"`
}

type SchemaMapType struct {
	Name             string              `json:"name"`
	Kind             string              `json:"kind"`
	Role             string              `json:"role,omitempty"`
	Label            string              `json:"label,omitempty"`
	Aliases          []string            `json:"aliases,omitempty"`
	Description      string              `json:"description,omitempty"`
	KeyField         string              `json:"keyField,omitempty"`
	Implements       []string            `json:"implements,omitempty"`
	Implementors     []string            `json:"implementors,omitempty"`
	Root             *SchemaMapRoot      `json:"root,omitempty"`
	Fields           []SchemaMapField    `json:"fields,omitempty"`
	OmittedFields    int                 `json:"omittedFields,omitempty"`
	Outbound         []SchemaMapRelation `json:"outbound,omitempty"`
	Inbound          []SchemaMapRelation `json:"inbound,omitempty"`
	OmittedRelations int                 `json:"omittedRelations,omitempty"`
	Example          string              `json:"example,omitempty"`
}

type SchemaMapRoot struct {
	Name               string   `json:"name"`
	MaxFirst           int      `json:"maxFirst"`
	ExclusiveSelectors []string `json:"exclusiveSelectors,omitempty"`
	SupportsFilters    bool     `json:"supportsFilters,omitempty"`
	SupportsSort       bool     `json:"supportsSort,omitempty"`
	SupportsOffset     bool     `json:"supportsOffset,omitempty"`
}

type SchemaMapField struct {
	Name              string   `json:"name"`
	Type              string   `json:"type"`
	Kind              string   `json:"kind,omitempty"`
	Required          bool     `json:"required,omitempty"`
	List              bool     `json:"list,omitempty"`
	Identifier        bool     `json:"identifier,omitempty"`
	PreferredID       bool     `json:"preferredId,omitempty"`
	EnumValues        []string `json:"enumValues,omitempty"`
	IndexedFilterOps  []string `json:"indexedFilterOps,omitempty"`
	ResidualFilterOps []string `json:"residualFilterOps,omitempty"`
	Sortable          bool     `json:"sortable,omitempty"`
	Groupable         bool     `json:"groupable,omitempty"`
}

type SchemaMapRelation struct {
	Field            string   `json:"field,omitempty"`
	ViaField         string   `json:"viaField,omitempty"`
	Target           string   `json:"target,omitempty"`
	Source           string   `json:"source,omitempty"`
	Kind             string   `json:"kind"`
	Direction        string   `json:"direction,omitempty"`
	List             bool     `json:"list,omitempty"`
	Required         bool     `json:"required,omitempty"`
	HasFirstArg      bool     `json:"hasFirstArg,omitempty"`
	CountField       string   `json:"countField,omitempty"`
	IndexedFilterOps []string `json:"indexedFilterOps,omitempty"`
	Inverse          string   `json:"inverse,omitempty"`
	TargetKeys       []string `json:"targetKeys,omitempty"`
}

type inboundSchemaEdge struct {
	source           string
	viaField         string
	kind             string
	list             bool
	indexedFilterOps []string
	targetKeys       []string
}

type schemaMapIndex struct {
	schema       *ontoschema.Schema
	exec         *ExecutableSchema
	rootsByType  map[string]*SchemaMapRoot
	implementors map[string][]string
	domainTypes  []string
	inboundLinks map[string][]inboundSchemaEdge
	entries      map[string]SchemaMapType
}

func (options SchemaDiscoveryOptions) mapSelection() ([]string, string, int, error) {
	about := strings.TrimSpace(options.About)
	if !options.Map {
		return nil, "", 0, fmt.Errorf("map is required with about")
	}
	if options.Depth < 0 || options.Depth > SchemaDiscoveryMaxDepth {
		return nil, "", 0, fmt.Errorf("depth must be between 0 and %d", SchemaDiscoveryMaxDepth)
	}
	if options.MaxBytes < 0 || options.MaxBytes > SchemaDiscoveryMaxBytes {
		return nil, "", 0, fmt.Errorf("maxBytes must be between 1 and %d, or 0 for the default", SchemaDiscoveryMaxBytes)
	}
	names := map[string]bool{}
	if name := strings.TrimSpace(options.Type); name != "" {
		if len(options.Types) > 0 {
			return nil, "", 0, fmt.Errorf("type and types cannot be combined")
		}
		names[name] = true
	}
	for _, raw := range options.Types {
		name := strings.TrimSpace(raw)
		if name == "" {
			return nil, "", 0, fmt.Errorf("types must contain nonempty type names")
		}
		names[name] = true
	}
	if len(names) > SchemaDiscoveryMaxTypes {
		return nil, "", 0, fmt.Errorf("select at most %d types", SchemaDiscoveryMaxTypes)
	}
	if about != "" && len(names) > 0 {
		return nil, "", 0, fmt.Errorf("about cannot be combined with type or types")
	}
	if len(names) == 0 && about == "" && options.Depth != 0 {
		return nil, "", 0, fmt.Errorf("type, types, or about is required with depth")
	}
	maxBytes := options.MaxBytes
	if maxBytes == 0 {
		maxBytes = SchemaDiscoveryDefaultMaxBytes
	}
	return sortedDiscoveryNames(names), about, maxBytes, nil
}

func discoverSchemaMap(schema *ontoschema.Schema, exec *ExecutableSchema, options SchemaDiscoveryOptions) (SchemaDiscovery, error) {
	names, about, maxBytes, err := options.mapSelection()
	if err != nil {
		return SchemaDiscovery{}, err
	}
	idx := newSchemaMapIndex(schema, exec)
	limits := &SchemaDiscoveryLimits{Depth: options.Depth, MaxBytes: maxBytes, MaxTypes: SchemaDiscoveryMaxTypes}

	if len(names) > 0 {
		return idx.discoverFocusedMap(options, names, limits)
	}
	if about != "" {
		return idx.discoverAboutMap(options, about, limits)
	}
	return idx.discoverOverviewMap(options, limits)
}

func newSchemaMapIndex(schema *ontoschema.Schema, exec *ExecutableSchema) *schemaMapIndex {
	idx := &schemaMapIndex{
		schema:       schema,
		exec:         exec,
		rootsByType:  map[string]*SchemaMapRoot{},
		implementors: map[string][]string{},
		inboundLinks: map[string][]inboundSchemaEdge{},
		entries:      map[string]SchemaMapType{},
	}
	if exec.Schema.Query != nil {
		for _, field := range exec.Schema.Query.Fields {
			typeName := exec.RootTypes[field.Name]
			if typeName == "" || !publicDiscoveryType(typeName) {
				continue
			}
			root := &SchemaMapRoot{
				Name:            field.Name,
				MaxFirst:        publicRootFirstMax,
				SupportsFilters: field.Arguments.ForName("filters") != nil,
				SupportsSort:    field.Arguments.ForName("sort") != nil,
				SupportsOffset:  field.Arguments.ForName("offset") != nil,
			}
			for _, arg := range []string{"path", "find", "property", "semantic", "text"} {
				if field.Arguments.ForName(arg) != nil {
					root.ExclusiveSelectors = append(root.ExclusiveSelectors, arg)
				}
			}
			idx.rootsByType[typeName] = root
		}
	}

	for iface, impls := range ontoschema.InterfaceImplementors(schema) {
		if !publicDiscoveryType(iface) || exec.Schema.Types[iface] == nil {
			continue
		}
		for _, impl := range impls {
			if publicDiscoveryType(impl) && exec.Schema.Types[impl] != nil {
				idx.implementors[iface] = append(idx.implementors[iface], impl)
			}
		}
		sort.Strings(idx.implementors[iface])
	}

	domainSet := map[string]bool{}
	for name := range schema.Types {
		if publicDiscoveryType(name) && exec.Schema.Types[name] != nil {
			domainSet[name] = true
		}
	}
	for name := range schema.Interfaces {
		if publicDiscoveryType(name) && exec.Schema.Types[name] != nil {
			domainSet[name] = true
		}
	}
	idx.domainTypes = sortedDiscoveryNames(domainSet)

	idx.collectInboundEdges()
	return idx
}

func (idx *schemaMapIndex) discoverFocusedMap(options SchemaDiscoveryOptions, names []string, limits *SchemaDiscoveryLimits) (SchemaDiscovery, error) {
	for _, name := range names {
		if idx.exec.Schema.Types[name] == nil || !publicDiscoveryType(name) {
			return SchemaDiscovery{}, unknownPublicTypeError(idx.schema, idx.exec, name)
		}
	}
	selectedOrder := append([]string(nil), names...)
	includedSet := map[string]bool{}
	for _, name := range selectedOrder {
		includedSet[name] = true
	}
	reasons := map[string]bool{}
	omittedSet := map[string]bool{}

	resp, size, err := idx.assembleBoundedMap(options, selectedOrder, includedSet, omittedSet, reasons, limits, 0, nil)
	if err != nil {
		return SchemaDiscovery{}, err
	}
	if size > limits.MaxBytes {
		return SchemaDiscovery{}, fmt.Errorf("selected map types require %d bytes; maxBytes is %d: select fewer types or raise maxBytes (maximum %d)", size, limits.MaxBytes, SchemaDiscoveryMaxBytes)
	}

	selectedOrder = idx.expandMapFrontier(options, selectedOrder, includedSet, omittedSet, reasons, limits, 0, options.Depth)

	for len(selectedOrder) > len(names) {
		resp, size, err = idx.assembleBoundedMap(options, selectedOrder, includedSet, omittedSet, reasons, limits, 0, nil)
		if err != nil {
			return SchemaDiscovery{}, err
		}
		if size <= limits.MaxBytes {
			return resp, nil
		}
		last := selectedOrder[len(selectedOrder)-1]
		selectedOrder = selectedOrder[:len(selectedOrder)-1]
		delete(includedSet, last)
		omittedSet[last] = true
		reasons["maxBytes"] = true
	}

	resp, size, err = idx.assembleBoundedMap(options, selectedOrder, includedSet, omittedSet, reasons, limits, 0, nil)
	if err != nil {
		return SchemaDiscovery{}, err
	}
	if size > limits.MaxBytes {
		return SchemaDiscovery{}, fmt.Errorf("selected map types require %d bytes; maxBytes is %d: select fewer types or raise maxBytes (maximum %d)", size, limits.MaxBytes, SchemaDiscoveryMaxBytes)
	}
	return resp, nil
}

func (idx *schemaMapIndex) discoverAboutMap(options SchemaDiscoveryOptions, about string, limits *SchemaDiscoveryLimits) (SchemaDiscovery, error) {
	ranked := idx.rankTypesAbout(about)
	if len(ranked) == 0 {
		suggestions := nearbyPublicTypes(idx.schema, idx.exec, about, schemaMapMaxSuggestions)
		resp, size, err := idx.assembleBoundedMap(options, nil, map[string]bool{}, map[string]bool{}, map[string]bool{}, limits, 0, suggestions)
		if err != nil {
			return SchemaDiscovery{}, err
		}
		if size > limits.MaxBytes {
			resp, size, err = idx.assembleBoundedMap(options, nil, map[string]bool{}, map[string]bool{}, map[string]bool{"maxBytes": true}, limits, 0, nil)
			if err != nil {
				return SchemaDiscovery{}, err
			}
			if size > limits.MaxBytes {
				return SchemaDiscovery{}, fmt.Errorf("map requires at least %d bytes; maxBytes is %d: raise maxBytes (maximum %d)", size, limits.MaxBytes, SchemaDiscoveryMaxBytes)
			}
		}
		return resp, nil
	}
	return idx.packCandidates(options, ranked, limits, len(ranked), options.Depth)
}

func (idx *schemaMapIndex) discoverOverviewMap(options SchemaDiscoveryOptions, limits *SchemaDiscoveryLimits) (SchemaDiscovery, error) {
	var rooted, otherInterfaces, otherTypes []string
	for _, name := range idx.domainTypes {
		if idx.rootsByType[name] != nil {
			rooted = append(rooted, name)
		} else if idx.schema.Interfaces[name] != nil {
			otherInterfaces = append(otherInterfaces, name)
		} else {
			otherTypes = append(otherTypes, name)
		}
	}
	candidates := make([]string, 0, len(idx.domainTypes))
	candidates = append(candidates, rooted...)
	candidates = append(candidates, otherInterfaces...)
	candidates = append(candidates, otherTypes...)
	if len(candidates) == 0 {
		resp, size, err := idx.assembleBoundedMap(options, nil, map[string]bool{}, map[string]bool{}, map[string]bool{}, limits, 0, nil)
		if err != nil {
			return SchemaDiscovery{}, err
		}
		if size > limits.MaxBytes {
			return SchemaDiscovery{}, fmt.Errorf("map requires at least %d bytes; maxBytes is %d: raise maxBytes (maximum %d)", size, limits.MaxBytes, SchemaDiscoveryMaxBytes)
		}
		return resp, nil
	}
	return idx.packCandidates(options, candidates, limits, 0, 0)
}

func (idx *schemaMapIndex) packCandidates(options SchemaDiscoveryOptions, candidates []string, limits *SchemaDiscoveryLimits, matchedCount int, depth int) (SchemaDiscovery, error) {
	var selectedOrder []string
	includedSet := map[string]bool{}
	omittedSet := map[string]bool{}
	reasons := map[string]bool{}
	firstSize := 0

	for i, name := range candidates {
		if len(includedSet) >= SchemaDiscoveryMaxTypes {
			reasons["maxTypes"] = true
			for _, rem := range candidates[i:] {
				omittedSet[rem] = true
			}
			break
		}
		trialOrder := append(append([]string(nil), selectedOrder...), name)
		includedSet[name] = true
		trialOmitted := map[string]bool{}
		for _, rem := range candidates[i+1:] {
			trialOmitted[rem] = true
		}
		trialReasons := cloneBoolMap(reasons)
		if len(trialOmitted) > 0 && len(trialOrder) == SchemaDiscoveryMaxTypes {
			trialReasons["maxTypes"] = true
		}
		_, size, err := idx.assembleBoundedMap(options, trialOrder, includedSet, trialOmitted, trialReasons, limits, matchedCount, nil)
		if err != nil {
			return SchemaDiscovery{}, err
		}
		if size > limits.MaxBytes {
			delete(includedSet, name)
			if len(selectedOrder) == 0 {
				firstSize = size
				break
			}
			reasons["maxBytes"] = true
			for _, rem := range candidates[i:] {
				omittedSet[rem] = true
			}
			break
		}
		selectedOrder = trialOrder
	}

	if len(selectedOrder) == 0 {
		return SchemaDiscovery{}, fmt.Errorf("map requires at least %d bytes; maxBytes is %d: narrow selection or raise maxBytes (maximum %d)", firstSize, limits.MaxBytes, SchemaDiscoveryMaxBytes)
	}

	if depth > 0 && !reasons["maxBytes"] && !reasons["maxTypes"] {
		selectedOrder = idx.expandMapFrontier(options, selectedOrder, includedSet, omittedSet, reasons, limits, matchedCount, depth)
	}

	for len(selectedOrder) > 0 {
		finalResp, finalSize, err := idx.assembleBoundedMap(options, selectedOrder, includedSet, omittedSet, reasons, limits, matchedCount, nil)
		if err != nil {
			return SchemaDiscovery{}, err
		}
		if finalSize <= limits.MaxBytes {
			return finalResp, nil
		}
		firstSize = finalSize
		last := selectedOrder[len(selectedOrder)-1]
		selectedOrder = selectedOrder[:len(selectedOrder)-1]
		delete(includedSet, last)
		omittedSet[last] = true
		reasons["maxBytes"] = true
	}
	return SchemaDiscovery{}, fmt.Errorf("map requires at least %d bytes; maxBytes is %d: narrow selection or raise maxBytes (maximum %d)", firstSize, limits.MaxBytes, SchemaDiscoveryMaxBytes)
}

func (idx *schemaMapIndex) expandMapFrontier(
	options SchemaDiscoveryOptions,
	selectedOrder []string,
	includedSet map[string]bool,
	omittedSet map[string]bool,
	reasons map[string]bool,
	limits *SchemaDiscoveryLimits,
	matchedCount int,
	depth int,
) []string {
	blocked := map[string]bool{}
	for hop := 0; hop < depth; hop++ {
		changed := false
		for _, ref := range idx.referencedTypes(selectedOrder, includedSet) {
			if blocked[ref] || includedSet[ref] {
				continue
			}
			if len(includedSet) >= SchemaDiscoveryMaxTypes {
				reasons["maxTypes"] = true
				blocked[ref] = true
				omittedSet[ref] = true
				continue
			}
			trialOrder := append(append([]string(nil), selectedOrder...), ref)
			includedSet[ref] = true
			_, size, err := idx.assembleBoundedMap(options, trialOrder, includedSet, omittedSet, reasons, limits, matchedCount, nil)
			if err != nil || size > limits.MaxBytes {
				delete(includedSet, ref)
				reasons["maxBytes"] = true
				blocked[ref] = true
				omittedSet[ref] = true
				continue
			}
			selectedOrder = trialOrder
			changed = true
		}
		if !changed {
			break
		}
	}
	return selectedOrder
}

func (idx *schemaMapIndex) assembleBoundedMap(
	options SchemaDiscoveryOptions,
	selectedOrder []string,
	includedSet map[string]bool,
	omittedSet map[string]bool,
	reasons map[string]bool,
	limits *SchemaDiscoveryLimits,
	matchedCount int,
	suggestions []string,
) (SchemaDiscovery, int, error) {
	entries := make([]SchemaMapType, 0, len(selectedOrder))
	for _, name := range selectedOrder {
		entries = append(entries, idx.entry(name))
	}
	cleanOmitted := map[string]bool{}
	for name := range omittedSet {
		if !includedSet[name] {
			cleanOmitted[name] = true
		}
	}
	omittedNames := sortedDiscoveryNames(cleanOmitted)
	referencedNames := idx.referencedTypes(selectedOrder, includedSet)
	effReasons := cloneBoolMap(reasons)

	build := func(omitted, referenced []string, reasonSet map[string]bool) SchemaDiscovery {
		resp := SchemaDiscovery{
			Scope:           "map",
			Type:            strings.TrimSpace(options.Type),
			About:           strings.TrimSpace(options.About),
			SchemaHash:      idx.schema.Hash,
			ReferencedTypes: referenced,
			IncludedTypes:   sortedDiscoveryNames(includedSet),
			OmittedTypes:    omitted,
			Map: &SchemaMap{
				Types:        entries,
				TotalTypes:   len(idx.domainTypes),
				MatchedCount: matchedCount,
				OmittedCount: len(cleanOmitted),
				Suggestions:  suggestions,
			},
			Limits:       limits,
			Truncated:    len(reasonSet) > 0,
			LimitReasons: sortedDiscoveryNames(reasonSet),
		}
		if len(options.Types) > 0 {
			names := map[string]bool{}
			for _, raw := range options.Types {
				if trimmed := strings.TrimSpace(raw); trimmed != "" {
					names[trimmed] = true
				}
			}
			resp.Types = sortedDiscoveryNames(names)
		}
		return resp
	}

	resp := build(omittedNames, referencedNames, effReasons)
	encoded, err := json.Marshal(resp)
	if err != nil {
		return SchemaDiscovery{}, 0, err
	}
	if len(encoded) <= limits.MaxBytes {
		return resp, len(encoded), nil
	}

	// Keep the exact omitted count, but trim long omitted/referenced lists if
	// they alone push an otherwise-fitting map past maxBytes.
	if len(omittedNames) > 0 {
		effReasons["maxBytes"] = true
		for len(omittedNames) > 0 {
			omittedNames = omittedNames[:len(omittedNames)/2]
			resp = build(omittedNames, referencedNames, effReasons)
			encoded, err = json.Marshal(resp)
			if err != nil {
				return SchemaDiscovery{}, 0, err
			}
			if len(encoded) <= limits.MaxBytes {
				return resp, len(encoded), nil
			}
		}
	}
	if len(referencedNames) > 0 {
		effReasons["maxBytes"] = true
		for len(referencedNames) > 0 {
			referencedNames = referencedNames[:len(referencedNames)/2]
			resp = build(nil, referencedNames, effReasons)
			encoded, err = json.Marshal(resp)
			if err != nil {
				return SchemaDiscovery{}, 0, err
			}
			if len(encoded) <= limits.MaxBytes {
				return resp, len(encoded), nil
			}
		}
	}
	return resp, len(encoded), nil
}

func (idx *schemaMapIndex) referencedTypes(selectedOrder []string, includedSet map[string]bool) []string {
	refs := map[string]bool{}
	add := func(name string) {
		if name == "" || includedSet[name] || !publicDiscoveryType(name) {
			return
		}
		if idx.exec.Schema.Types[name] == nil {
			return
		}
		// Keep domain references clean; only include built-in Note/Section if authored or explicitly linked.
		if name == "Node" || name == "NoteNode" {
			return
		}
		refs[name] = true
	}
	for _, name := range selectedOrder {
		entry := idx.entry(name)
		for _, rel := range entry.Outbound {
			add(rel.Target)
		}
		for _, rel := range entry.Inbound {
			add(rel.Source)
		}
		for _, iface := range entry.Implements {
			add(iface)
		}
		for _, impl := range entry.Implementors {
			add(impl)
		}
	}
	return sortedDiscoveryNames(refs)
}

func cloneBoolMap(src map[string]bool) map[string]bool {
	out := make(map[string]bool, len(src))
	for k, v := range src {
		if v {
			out[k] = true
		}
	}
	return out
}
