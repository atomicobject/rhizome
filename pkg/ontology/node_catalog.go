package ontology

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"

	"path/filepath"
	"strings"
	"time"
)

// BuildIntelOntologyNodes projects a typed note into persisted ontology-node
// catalog rows. The catalog is intentionally independent from semantic
// embeddings so locator resolution works even when embeddings are disabled.
// Docs: [[ontology-indexed-read-model-contract]]
// and [[ontology-indexed-read-model-contract#^spec-0040-noderef-json]] define
// this catalog as the indexed source of NodeRefJSON/source_locator identity.
func BuildIntelOntologyNodes(schema *ontoschema.Schema, projection *NodeProjection, now int64) ([]string, []readmodel.NodeRow, error) {
	readModel, err := BuildIntelOntologyNodeReadModel(schema, projection, now)
	if err != nil {
		return nil, nil, err
	}
	return readModel.NotePaths, readModel.Nodes, nil
}

type OntologyLinkTarget struct {
	NotePath      string
	TypeName      string
	NodeID        string
	RefJSON       string
	SourceLocator string
}

type OntologyLinkTargetResolver interface {
	ResolveOntologyLinkTarget(field *ontoschema.Field, targetInput, fromPath string) (OntologyLinkTarget, bool)
}

type OntologyLinkTargetResolverFunc func(field *ontoschema.Field, targetInput, fromPath string) (OntologyLinkTarget, bool)

func (fn OntologyLinkTargetResolverFunc) ResolveOntologyLinkTarget(field *ontoschema.Field, targetInput, fromPath string) (OntologyLinkTarget, bool) {
	if fn == nil {
		return OntologyLinkTarget{}, false
	}
	return fn(field, targetInput, fromPath)
}

type BuildIntelOntologyNodeReadModelOptions struct {
	LinkResolver OntologyLinkTargetResolver
}

func BuildIntelOntologyNodeReadModel(schema *ontoschema.Schema, projection *NodeProjection, now int64) (readmodel.NodeReadModel, error) {
	return BuildIntelOntologyNodeReadModelWithOptions(schema, projection, now, BuildIntelOntologyNodeReadModelOptions{})
}

func BuildIntelOntologyNodeReadModelWithOptions(schema *ontoschema.Schema, projection *NodeProjection, now int64, opts BuildIntelOntologyNodeReadModelOptions) (readmodel.NodeReadModel, error) {
	return buildIntelOntologyNodeReadModel(schema, projection, nil, now, opts)
}

func buildIntelOntologyNodeReadModel(schema *ontoschema.Schema, projection *NodeProjection, resolver *projectionResolver, now int64, opts BuildIntelOntologyNodeReadModelOptions) (readmodel.NodeReadModel, error) {
	if now == 0 {
		now = time.Now().Unix()
	}
	if projection == nil || (projection.Snapshot == nil && projection.RootSnapshot == nil) || schema == nil {
		return readmodel.NodeReadModel{}, nil
	}
	if projection.Prepared != nil {
		return buildPreparedNodeReadModel(projection.Prepared, projection, now, opts)
	}
	if projection.Snapshot != nil {
		prepared, err := prepareMarkdownSnapshot(projection.Snapshot, schema)
		if err != nil {
			return readmodel.NodeReadModel{}, err
		}
		return buildPreparedNodeReadModel(prepared, projection, now, opts)
	}
	rootProjection := projection
	if strings.TrimSpace(rootProjection.ResolvedType) == "" {
		if fallback, ok := AsFallbackNoteProjection(rootProjection); ok {
			rootProjection = fallback
		}
	}
	if strings.TrimSpace(rootProjection.ResolvedType) == "" {
		return readmodel.NodeReadModel{}, nil
	}
	node, err := IntelOntologyNodeForProjection(schema, rootProjection, nil, now)
	if err != nil {
		return readmodel.NodeReadModel{}, err
	}
	fields, dependencies := IntelOntologyNodeFieldReadModelForProjection(schema, rootProjection, node, now, opts)
	return readmodel.NodeReadModel{
		NotePaths:        []string{rootProjection.Ref.NotePath},
		Nodes:            []readmodel.NodeRow{node},
		FieldValues:      fields,
		LinkDependencies: dependencies,
	}, nil
}

func semanticChildParent(projection *NodeProjection, parent *NodeProjection) *NodeProjection {
	if projection == nil || projection.Type == nil {
		return parent
	}
	switch projection.Type.Role {
	case ontoschema.TypeRoleNote, ontoschema.TypeRoleEmbeddedNode:
		return projection
	default:
		return parent
	}
}

// IntelOntologyNodeForProjection creates the persisted catalog row for one projection.
func IntelOntologyNodeForProjection(schema *ontoschema.Schema, projection *NodeProjection, parent *NodeProjection, now int64) (readmodel.NodeRow, error) {
	if now == 0 {
		now = time.Now().Unix()
	}
	fragment, blockID := nodeCatalogFragments(projection)
	ref := projection.Ref
	ref.TypeName = strings.TrimSpace(firstNonEmpty(ref.TypeName, projection.ResolvedType))
	if ref.Fragment == "" && fragment != "" {
		ref.Fragment = fragment
	}
	nodeID := OntologyNodeID(ref)
	nodeRefJSON, err := json.Marshal(ref)
	if err != nil {
		return readmodel.NodeRow{}, err
	}
	recordJSON := ""
	if projection.Record != nil {
		encoded, err := json.Marshal(projection.Record)
		if err != nil {
			return readmodel.NodeRow{}, err
		}
		recordJSON = string(encoded)
	}

	parentID := ""
	parentType := ""
	if parent != nil {
		parentID = OntologyNodeID(parent.Ref)
		parentType = strings.TrimSpace(parent.ResolvedType)
	}
	sourceLocator := NodeSourceLocator(ref)
	displayLabel := nodeCatalogDisplayLabel(projection)
	return readmodel.NodeRow{
		RecordJSON:            recordJSON,
		NodeID:                nodeID,
		NotePath:              ref.NotePath,
		NodeRefJSON:           string(nodeRefJSON),
		NodeKind:              string(ref.Kind),
		TypeName:              ref.TypeName,
		ParentNodeID:          parentID,
		ParentTypeName:        parentType,
		Title:                 nodeCatalogTitle(projection),
		SourceLocator:         sourceLocator,
		Fragment:              fragment,
		BlockID:               blockID,
		DisplayLabel:          displayLabel,
		LocatorStatus:         nodeCatalogLocatorStatus(ref, blockID),
		StartByte:             int64(ref.StartByte),
		EndByte:               int64(ref.EndByte),
		StructuralFingerprint: strings.TrimSpace(ref.Structural),
		RelocationFingerprint: projection.relocationFingerprint,
		SchemaHash:            schemaHash(schema),
		UpdatedAt:             now,
	}, nil
}

func IntelOntologyNodeFieldValuesForProjection(schema *ontoschema.Schema, projection *NodeProjection, node readmodel.NodeRow, now int64) []readmodel.FieldValueRow {
	rows, _ := IntelOntologyNodeFieldReadModelForProjection(schema, projection, node, now, BuildIntelOntologyNodeReadModelOptions{})
	return rows
}

func IntelOntologyNodeFieldReadModelForProjection(schema *ontoschema.Schema, projection *NodeProjection, node readmodel.NodeRow, now int64, opts BuildIntelOntologyNodeReadModelOptions) ([]readmodel.FieldValueRow, []readmodel.LinkDependencyRow) {
	if projection == nil || projection.Type == nil || strings.TrimSpace(node.NodeID) == "" {
		return nil, nil
	}
	var out []readmodel.FieldValueRow
	var dependencies []readmodel.LinkDependencyRow
	for _, field := range projection.Type.Fields {
		if field == nil {
			continue
		}
		switch field.Kind {
		case ontoschema.FieldKindScalar, ontoschema.FieldKindEnum, ontoschema.FieldKindLink:
		case ontoschema.FieldKindSection:
			if !ontoschema.IsSectionSummary(field) {
				continue
			}
		default:
			continue
		}
		binding, ok := projection.Fields[field.Name]
		if projection.Record == nil && projection.Ref.Kind == NodeKindNote && HasWrittenTitle(field) {
			for i, value := range presentValues(binding) {
				row := ontologyNodeFieldValueForValue(schema, node, field, binding, value, i, now)
				row.FieldName = WrittenTitleField
				out = append(out, row)
			}
			if title := NodeTitle(projection); title != "" && ReadsNoteTitle(projection.Type, field) {
				binding.Values, binding.Present, binding.Presence, ok = []string{title}, true, SourcePresent, true
			}
		}
		if !ok {
			continue
		}
		if field.Record != nil && field.Record.References != nil {
			if binding.Present && len(binding.ReferenceOccurrences) == 0 {
				out = append(out, ontologyNodeFieldValueForValue(schema, node, field, binding, "", 0, now))
			}
			for _, occurrence := range binding.ReferenceOccurrences {
				row := ontologyNodeFieldValueForValue(schema, node, field, binding, occurrence.Authored, occurrence.Ordinal, now)
				row.ReferenceAt = occurrence.At
				if occurrence.Target != nil {
					ref := *occurrence.Target
					encoded, _ := json.Marshal(ref)
					row.TargetNodeID = OntologyNodeID(ref)
					row.TargetRefJSON = string(encoded)
					row.TargetNotePath = ref.NotePath
					row.TargetTypeName = ref.TypeName
					row.TargetSourceLocator = NodeSourceLocator(ref)
				}
				out = append(out, row)
			}
			continue
		}
		if ontoschema.IsSectionSummary(field) {
			binding.Values = SectionSummaryValues(projection, field)
		}
		for i, value := range presentValues(binding) {
			// Empty-binding Link fields would emit a row with empty value_norm and
			// no target identity, which leaves a stale "present but unresolved"
			// signal in the index. Skip the row instead so reads stay quiet.
			if field.Kind == ontoschema.FieldKindLink && strings.TrimSpace(value) == "" {
				continue
			}
			row, dependency := ontologyNodeFieldValueForValueWithOptions(schema, node, field, binding, value, i, now, opts)
			out = append(out, row)
			if dependency != nil {
				dependencies = append(dependencies, *dependency)
			}
		}
	}
	return out, dependencies
}

func presentValues(binding FieldBinding) []string {
	if len(binding.Values) == 0 && binding.Present {
		return []string{""}
	}
	return binding.Values
}

// FieldValueRowsForBinding converts a projected FieldBinding into the same
// materialized field rows that catalog indexing persists, preserving
// SourcePresence and ValueKind for residual evaluation and sorting.
func FieldValueRowsForBinding(field *ontoschema.Field, binding FieldBinding) []readmodel.FieldValueRow {
	if field == nil {
		return nil
	}
	values := presentValues(binding)
	if len(values) == 0 {
		return nil
	}
	rows := make([]readmodel.FieldValueRow, 0, len(values))
	for _, value := range values {
		if field.Kind == ontoschema.FieldKindLink && strings.TrimSpace(value) == "" {
			continue
		}
		rows = append(rows, ontologyFieldValueRowForBinding(field, binding, value))
	}
	return rows
}

func ontologyFieldValueRowForBinding(field *ontoschema.Field, binding FieldBinding, value string) readmodel.FieldValueRow {
	row := FieldValueRow(field, value)
	if field.Record != nil && (field.TypeName == "String" || field.Record.References != nil) {
		row.ValueText = value
	}
	row.SourcePresence = string(binding.Presence)
	row.SourceValueKind = string(binding.ValueKind)
	if binding.SourceKind == ontoschema.FieldSourceProperty && len(binding.Values) == 0 && binding.ValueKind != "" {
		row.ValueKind = string(binding.ValueKind)
	}
	return row
}

func ontologyNodeFieldValueForValue(schema *ontoschema.Schema, node readmodel.NodeRow, field *ontoschema.Field, binding FieldBinding, value string, ordinal int, now int64) readmodel.FieldValueRow {
	row, _ := ontologyNodeFieldValueForValueWithOptions(schema, node, field, binding, value, ordinal, now, BuildIntelOntologyNodeReadModelOptions{})
	return row
}

func ontologyNodeFieldValueForValueWithOptions(schema *ontoschema.Schema, node readmodel.NodeRow, field *ontoschema.Field, binding FieldBinding, value string, ordinal int, now int64, opts BuildIntelOntologyNodeReadModelOptions) (readmodel.FieldValueRow, *readmodel.LinkDependencyRow) {
	row := ontologyFieldValueRowForBinding(field, binding, value)
	row.NodeID = node.NodeID
	row.NotePath = node.NotePath
	row.TypeName = node.TypeName
	row.FieldName = strings.ToLower(strings.TrimSpace(field.Name))
	row.FieldKind = string(field.Kind)
	row.SourceKind = string(binding.SourceKind)
	row.ListOrdinal = ordinal
	row.SchemaHash = schemaHash(schema)
	row.UpdatedAt = now
	if field.Kind == ontoschema.FieldKindLink {
		targetInput := row.TargetNotePath
		row.TargetNotePath = ""
		if opts.LinkResolver == nil {
			row.TargetNotePath = targetInput
			row.TargetSourceLocator = row.TargetNotePath
		} else if target, ok := opts.LinkResolver.ResolveOntologyLinkTarget(field, targetInput, node.NotePath); ok {
			row.TargetNotePath = strings.TrimSpace(target.NotePath)
			row.TargetTypeName = strings.TrimSpace(target.TypeName)
			row.TargetNodeID = strings.TrimSpace(target.NodeID)
			row.TargetRefJSON = strings.TrimSpace(target.RefJSON)
			row.TargetSourceLocator = strings.TrimSpace(target.SourceLocator)
		}
		targetKey := readmodel.LinkDependencyKey(targetInput)
		if targetKey == "" {
			return row, nil // [[]] and [[#Heading]] name no note, so none can change them
		}
		dependency := &readmodel.LinkDependencyRow{
			SourceNotePath:         node.NotePath,
			NodeID:                 node.NodeID,
			TypeName:               node.TypeName,
			FieldName:              row.FieldName,
			TargetInput:            targetInput,
			TargetInputNorm:        targetKey,
			ResolvedTargetNotePath: row.TargetNotePath,
			ResolvedTargetTypeName: row.TargetTypeName,
			SchemaHash:             schemaHash(schema),
			UpdatedAt:              now,
		}
		return row, dependency
	}
	return row, nil
}

func normalizeOntologyFieldValue(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

// OntologyNodeID is the stable owner id used by the ontology node catalog and
// ontology-node semantic chunks.
func OntologyNodeID(ref NodeRef) string {
	if strings.HasPrefix(ref.NodeID, "record-pos-v1-") {
		return nodeCatalogHash(ref.NodeID)
	}
	return nodeCatalogHash(strings.Join([]string{
		ref.NotePath,
		string(ref.Kind),
		ref.TypeName,
		ref.NodeID,
		ref.Structural,
		ref.String(),
	}, "\x00"))
}

// NodeSourceLocator renders the canonical source locator used for indexed
// ontology-node lookup. Link rendering remains owned by NodeLinkService.
// Docs: [[ontology-indexed-read-model-contract#^spec-0040-source-locator]]
// keeps this as lookup/display identity, not the full graph/cache key.
func NodeSourceLocator(ref NodeRef) string {
	ref = normalizeLinkNodeRef(ref)
	if ref.Kind == "" || ref.Kind == NodeKindNote {
		return ref.String()
	}
	if ref.Fragment != "" {
		return ref.String()
	}
	if ref.NodeID != "" {
		if fragment := normalizeSectionFragment(ref.NodeID, ref.NotePath); fragment != "" {
			return ref.NotePath + "#" + fragment
		}
		return ref.NotePath + "#node:" + ref.NodeID
	}
	if ref.Structural != "" {
		return ref.NotePath + "#struct:" + ref.Structural
	}
	return ref.String()
}

func nodeCatalogFragments(projection *NodeProjection) (string, string) {
	if projection == nil {
		return "", ""
	}
	fragment := strings.TrimSpace(projection.Ref.Fragment)
	if fragment == "" && projection.Snapshot != nil {
		if node := projection.Snapshot.SectionsByID[projection.Ref.NodeID]; node != nil {
			fragment = strings.TrimSpace(sectionFragment(node))
		}
	}
	blockID := ""
	if strings.HasPrefix(fragment, "^") {
		blockID = strings.TrimPrefix(fragment, "^")
	}
	return fragment, blockID
}

func nodeCatalogTitle(projection *NodeProjection) string {
	if projection == nil {
		return ""
	}
	if projection.Record != nil {
		return projection.sourceTitle
	}
	if projection.Ref.Kind == NodeKindNote {
		if projection.Snapshot == nil && projection.RootSnapshot != nil && strings.TrimSpace(projection.RootSnapshot.Title) != "" {
			return strings.TrimSpace(projection.RootSnapshot.Title)
		}
		return fileStemForCatalog(projection.Ref.NotePath)
	}
	if projection.Snapshot != nil {
		if span := projection.Snapshot.SourceSpansByID[projection.Ref.NodeID]; span != nil && strings.TrimSpace(span.Title) != "" {
			return strings.TrimSpace(span.Title)
		}
		if node := projection.Snapshot.SectionsByID[projection.Ref.NodeID]; node != nil && strings.TrimSpace(node.Title) != "" {
			return strings.TrimSpace(node.Title)
		}
	}
	return fileStemForCatalog(projection.Ref.NotePath)
}

func fileStemForCatalog(path string) string {
	segment := lastPathSegmentForCatalog(path)
	return strings.TrimSuffix(segment, filepath.Ext(segment))
}

func nodeCatalogLocatorStatus(ref NodeRef, blockID string) string {
	if ref.Kind == "" || ref.Kind == NodeKindNote {
		return string(NodeLocatorLinkable)
	}
	if IsRecordSelector(ref.Fragment) {
		return string(NodeLocatorLinkable)
	}
	if ref.Kind == NodeKindEmbedded {
		if strings.TrimSpace(blockID) != "" {
			return string(NodeLocatorLinkable)
		}
		return string(NodeLocatorRequiresFix)
	}
	return string(NodeLocatorUnsupported)
}

func schemaHash(schema *ontoschema.Schema) string {
	if schema == nil {
		return ""
	}
	return schema.Hash
}

func nodeCatalogHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func lastPathSegmentForCatalog(path string) string {
	path = strings.Trim(path, "/")
	if idx := strings.LastIndex(path, "/"); idx >= 0 {
		return path[idx+1:]
	}
	return path
}
