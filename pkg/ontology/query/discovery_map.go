package query

import (
	"encoding/json"
	"fmt"
	"maps"
	"strings"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
)

const (
	schemaMapMaxDescriptionRunes      = 120
	schemaMapMaxFieldsPerType         = 32
	schemaMapMaxRelationsPerDirection = 32
	schemaMapExampleFirst             = 5
	schemaMapMaxSuggestions           = 5
)

// SchemaMap is a compact, budget-bounded projection of the compiled ontology
// vocabulary, roots, field capabilities, relationships, and runnable examples.
type SchemaMap struct {
	Next         string          `json:"next"`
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
	FieldNames       []string            `json:"fieldNames,omitempty"`
	Fields           []SchemaMapField    `json:"fields,omitempty"`
	OmittedFields    int                 `json:"omittedFields,omitempty"`
	Outbound         []SchemaMapRelation `json:"outbound,omitempty"`
	Inbound          []SchemaMapRelation `json:"inbound,omitempty"`
	OmittedRelations int                 `json:"omittedRelations,omitempty"`
	Source           *SchemaMapSource    `json:"source,omitempty"`
	Lookup           string              `json:"lookup,omitempty"`
	Example          string              `json:"example,omitempty"`
}

// SchemaMapSource identifies the declared authoring location. It is not a
// resolved file, write permission or permission to bypass a module writer.
type SchemaMapSource struct {
	Paths  []string `json:"paths,omitempty"`
	Select string   `json:"select,omitempty"`
	Key    string   `json:"key,omitempty"`
}

type SchemaMapRoot struct {
	Name               string   `json:"name"`
	MaxFirst           int      `json:"maxFirst,omitempty"`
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
	Edge             string   `json:"edge,omitempty"`
	TypedOnly        bool     `json:"typedOnly,omitempty"`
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
	source string
	schemaMapStorage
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
	// A non-nil set selects previews within an otherwise names-only index.
	previews map[string]bool
}

func discoverSchemaMap(schema *ontoschema.Schema, exec *ExecutableSchema, options SchemaDiscoveryOptions) (SchemaDiscovery, error) {
	if !options.Map {
		return SchemaDiscovery{}, fmt.Errorf("map is required with about")
	}
	about := strings.TrimSpace(options.About)
	names, maxBytes, err := options.selection()
	if err != nil {
		return SchemaDiscovery{}, err
	}
	if about != "" && len(names) > 0 {
		return SchemaDiscovery{}, fmt.Errorf("about cannot be combined with type or types")
	}
	if len(about) > 512 {
		return SchemaDiscovery{}, fmt.Errorf("about must fit in 512 bytes")
	}
	idx := newSchemaMapIndex(schema, exec)
	if len(names) > 0 || about != "" {
		idx.collectInboundEdges()
	}
	limits := &SchemaDiscoveryLimits{Depth: options.Depth, MaxBytes: maxBytes, MaxTypes: SchemaDiscoveryMaxTypes}

	for _, name := range names {
		if !publicDiscoveryType(name) || exec.Schema.Types[name] == nil {
			return SchemaDiscovery{}, unknownPublicTypeError(schema, exec, name)
		}
	}
	candidates := names
	matched := 0
	var suggestions []string
	if len(names) == 0 {
		if options.Depth == 0 {
			idx.previews = map[string]bool{}
		}
		if about == "" {
			candidates = idx.overviewNames()
		} else {
			candidates = idx.rankTypesAbout(about)
			matched = len(candidates)
			if matched == 0 {
				suggestions = nearbyPublicTypes(schema, exec, about, schemaMapMaxSuggestions)
			}
			if idx.previews != nil {
				for _, name := range candidates[:min(2, matched)] {
					idx.previews[name] = true
				}
			}
		}
	}
	return idx.pack(options, limits, candidates, len(names), matched, suggestions)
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
	// The executable schema includes built-in interfaces and validates that
	// each type lists its ancestors. Use the same membership for both directions.
	for _, name := range idx.domainTypes {
		if schema.Types[name] == nil {
			continue
		}
		for _, iface := range exec.Schema.Types[name].Interfaces {
			if schema.Interfaces[iface] != nil && domainSet[iface] {
				idx.implementors[iface] = append(idx.implementors[iface], name)
			}
		}
	}

	return idx
}

func (idx *schemaMapIndex) overviewNames() []string {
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
	return candidates
}

// Keep an ordered prefix. Explicitly selected types are mandatory. For an
// overview or search, preserve the best match before spending bytes on more
// types. References are expanded breadth first, never beyond the type limit.
func (idx *schemaMapIndex) pack(options SchemaDiscoveryOptions, limits *SchemaDiscoveryLimits, candidates []string, required, matched int, suggestions []string) (SchemaDiscovery, error) {
	order := make([]string, 0, limits.MaxTypes)
	included, omitted, reasons := map[string]bool{}, map[string]bool{}, map[string]bool{}
	add := func(names []string) {
		for _, name := range names {
			if included[name] {
				continue
			}
			if len(order) >= limits.MaxTypes {
				omitted[name] = true
				reasons["maxTypes"] = true
				continue
			}
			included[name] = true
			order = append(order, name)
		}
	}
	add(candidates)
	for range options.Depth {
		if len(omitted) > 0 {
			break
		}
		refs := idx.referencedTypes(order, included)
		if len(refs) == 0 {
			break
		}
		add(refs)
	}
	minimum := max(required, min(1, len(order)))
	for {
		response, size, err := idx.assembleBoundedMap(options, order, included, omitted, reasons, limits, matched, suggestions)
		if err != nil {
			return SchemaDiscovery{}, err
		}
		if size <= limits.MaxBytes {
			return response, nil
		}
		reasons["maxBytes"] = true
		if len(suggestions) > 0 {
			suggestions = nil
			continue
		}
		if len(order) <= minimum {
			return SchemaDiscovery{}, fmt.Errorf("selected map types require %d bytes; maxBytes is %d: narrow selection or raise maxBytes (maximum %d)", size, limits.MaxBytes, SchemaDiscoveryMaxBytes)
		}
		last := order[len(order)-1]
		order = order[:len(order)-1]
		delete(included, last)
		omitted[last] = true
	}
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
	omittedNames := sortedDiscoveryNames(omittedSet)
	referencedNames := idx.referencedTypes(selectedOrder, includedSet)
	effReasons := maps.Clone(reasons)
	for _, entry := range entries {
		if entry.OmittedFields > 0 {
			effReasons["maxFields"] = true
		}
		if entry.OmittedRelations > 0 {
			effReasons["maxRelations"] = true
		}
	}

	next := "Use type for fields, operators and links, or about for matching schema terms."
	if idx.previews == nil {
		next = "Use ontologyQuery with example or lookup. For authoring use ontologyReference({type, compact:true}). Use type alone for the exact schema."
	}
	if options.About != "" && len(entries) == 0 {
		next = "No schema match. Try a type or field name. For record contents use search."
	}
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
				Next: next, Types: entries,
				TotalTypes:   len(idx.domainTypes),
				MatchedCount: matchedCount,
				OmittedCount: len(omittedSet),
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

	for {
		resp := build(omittedNames, referencedNames, effReasons)
		encoded, err := json.Marshal(resp)
		if err != nil || len(encoded) <= limits.MaxBytes || (len(omittedNames) == 0 && len(referencedNames) == 0) {
			return resp, len(encoded), err
		}
		// Keep the exact omission count even if there is no room for all names.
		effReasons["maxBytes"] = true
		if len(omittedNames) > 0 {
			omittedNames = omittedNames[:len(omittedNames)/2]
		} else {
			referencedNames = referencedNames[:len(referencedNames)/2]
		}
	}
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
