package ontology

import (
	"context"
	"errors"
	"fmt"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	mdstructure "github.com/atomicobject/rhizome/pkg/markdownsyntax/structure"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

var ErrAmbiguousSourceSpanIdentity = errors.New("ambiguous source span identity")

type ByteRange struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// Len returns the byte width of the range.
func (r ByteRange) Len() int {
	if r.End <= r.Start {
		return 0
	}
	return r.End - r.Start
}

// Valid reports whether the range fits inside content of the given length.
func (r ByteRange) Valid(max int) bool {
	return r.Start >= 0 && r.End >= r.Start && r.End <= max
}

type NodeKind string

const (
	NodeKindNote     NodeKind = "NOTE"
	NodeKindSection  NodeKind = "SECTION"
	NodeKindEmbedded NodeKind = "EMBEDDED"
)

type BindingKind string

const (
	BindingKindSourceField      BindingKind = "SOURCE_FIELD"
	BindingKindFrontmatterField BindingKind = "FRONTMATTER_FIELD"
	BindingKindInlineField      BindingKind = "INLINE_FIELD"
	BindingKindCheckboxField    BindingKind = "CHECKBOX_FIELD"
	BindingKindSectionField     BindingKind = "SECTION_FIELD"
	BindingKindSectionList      BindingKind = "SECTION_LIST"
)

// NodeRef identifies a note-, section-, or embedded-node projection within a markdown file.
// Docs: [[structural-node-model-and-ontology-read-path]] owns the identity contract, and [[ontology-browser-workspace#^spec-0014-us2-ac1]] is the product reason browser paths cannot collapse this back to note path alone.
type NodeRef struct {
	NotePath   string   `json:"notePath"`
	Fragment   string   `json:"fragment,omitempty"`
	NodeID     string   `json:"nodeId,omitempty"`
	TypeName   string   `json:"typeName,omitempty"`
	Kind       NodeKind `json:"kind"`
	StartByte  int      `json:"startByte,omitempty"`
	EndByte    int      `json:"endByte,omitempty"`
	ParentID   string   `json:"parentId,omitempty"`
	Structural string   `json:"structuralFingerprint,omitempty"`
}

// String returns the canonical note-or-fragment locator for the ref.
//
// It is intentionally author-facing, not a complete cache/write identity:
// callers that care about embedded nodes must also carry NodeID, Kind, and the
// structural fingerprint.
func (r NodeRef) String() string {
	if strings.TrimSpace(r.Fragment) == "" {
		return strings.TrimSpace(r.NotePath)
	}
	return strings.TrimSpace(r.NotePath) + "#" + strings.TrimPrefix(strings.TrimSpace(r.Fragment), "#")
}

// IsZero reports whether the ref points at anything.
func (r NodeRef) IsZero() bool {
	return strings.TrimSpace(r.NotePath) == ""
}

type preparedSchemaKey struct {
	schema *ontoschema.Schema
	hash   string
}

// documentSnapshotMemo holds lazily computed root and prepared-document caches
// for a DocumentSnapshot. Stored behind a pointer so shallow copies (such as
// edit-session fingerprint overrides) never copy a mutex value.
type documentSnapshotMemo struct {
	mu           sync.Mutex
	root         *RootDocumentSnapshot
	preparedKey  preparedSchemaKey
	prepared     *PreparedDocument
	preparedMore map[preparedSchemaKey]*PreparedDocument
	prepareCount atomic.Int64
}

// DocumentSnapshot preserves the raw markdown plus the syntax ranges needed to
// project and minimally edit ontology-backed nodes.
type DocumentSnapshot struct {
	structure            *noteformat.StructureFacts
	memo                 *documentSnapshotMemo
	NotePath             string
	Content              string
	Frontmatter          map[string]any
	FrontmatterRange     ByteRange
	Sections             []*SectionNode
	SectionsByID         map[string]*SectionNode
	SourceSpans          []*MarkdownSourceSpan
	SourceSpansByID      map[string]*MarkdownSourceSpan
	ModTime              time.Time
	ContentFingerprint   string
	StructureFingerprint string
	selectorFacts        *ontoschema.Subject
}

// InlineFieldSpan captures one Dataview-style inline property and its byte ranges.
type InlineFieldSpan struct {
	Key            string
	Value          string
	LineRange      ByteRange
	KeyRange       ByteRange
	ValueRange     ByteRange
	WholeRange     ByteRange
	PropertyKey    string
	AuthoringStyle ontoschema.FieldAuthoringStyle
}

// FieldBinding describes where an ontology field is authored inside a snapshot.
type FieldBinding struct {
	FieldName   string
	Kind        BindingKind
	SourceKind  ontoschema.FieldSource
	Present     bool
	Range       ByteRange
	ValueRanges []ByteRange
	// ValueRangesExact reports that ValueRanges maps 1:1 to Values in authored
	// order. False means the semantic values remain readable, but their YAML or
	// Markdown spelling is not safe for source patching.
	ValueRangesExact     bool
	Values               []string
	ReferenceOccurrences []RecordReferenceOccurrence  `json:",omitempty"`
	ReferenceTargets     []NodeRef                    `json:",omitempty"`
	SourceValues         []SourceValueOccurrence      `json:",omitempty"`
	Presence             SourcePresence               `json:",omitempty"`
	ValueKind            noteformat.MetadataValueKind `json:",omitempty"`
	InlineSpans          []InlineFieldSpan
	ChildRefs            []NodeRef `json:"SectionNodes"`
	// Derived is true when Values were synthesized from structure rather than
	// authored in source — currently only set for derivable preferred-identifier
	// fields (SPEC-0023.US8).
	Derived bool
}

// CollectionItem identifies one ordered member of a projected collection.
type CollectionItem struct {
	Ref   NodeRef
	Range ByteRange
}

// CollectionBinding captures the authored order and text span for a list-like field.
type CollectionBinding struct {
	FieldName        string
	Kind             BindingKind
	Range            ByteRange
	Items            []CollectionItem
	OrderFingerprint string
}

// NodeProjection is the source-preserving ontology view over a single node ref.
type NodeProjection struct {
	Record   *RecordIdentity     `json:",omitempty"`
	Prepared *PreparedDocument   `json:"-"`
	OwnerKey noteformat.OwnerKey `json:"-"`
	Ref      NodeRef
	Snapshot *DocumentSnapshot
	// RootSnapshot is present for every provider-backed note root. Structural
	// projections retain Snapshot; root-only providers deliberately do not.
	RootSnapshot          *RootDocumentSnapshot
	ResolvedType          string
	Type                  *ontoschema.NoteType
	Assessment            *NoteAssessment
	PropertyCase          ontoschema.PropertyCase
	Fields                map[string]FieldBinding
	Collections           map[string]CollectionBinding
	sourceTitle           string
	relocationFingerprint string
}

type projectionResolver struct {
	prepared         *PreparedDocument
	snapshot         *DocumentSnapshot
	schema           *ontoschema.Schema
	noteDoc          *noteDoc
	assessment       *NoteAssessment
	noteType         *ontoschema.NoteType
	sectionTypeByID  map[string]string
	parentIDByID     map[string]string
	propertyCaseByID map[string]ontoschema.PropertyCase
	// fingerprintMu guards sourceSpanFingerprintByID for concurrent readers sharing a PreparedDocument.
	fingerprintMu sync.RWMutex
	// sourceSpanFingerprintByID keeps recursive parent identity lookup linear.
	sourceSpanFingerprintByID map[string]string
	// sourceSpansOnce builds sourceSpansByStructural once on first structural lookup.
	sourceSpansOnce sync.Once
	// sourceSpansByStructural makes relocation and ambiguity checks linear per snapshot.
	sourceSpansByStructural map[string][]*MarkdownSourceSpan
}

// LoadDocumentSnapshot reads and parses one markdown file into a reusable syntax snapshot.
func LoadDocumentSnapshot(ctx context.Context, vaultDef obsidian.VaultDefinition, noteMgr obsidian.NoteReader, notePath string) (*DocumentSnapshot, error) {
	if noteMgr == nil {
		return nil, fmt.Errorf("note reader is required")
	}
	content, err := noteMgr.GetContents(vaultDef, notePath)
	if err != nil {
		return nil, err
	}
	modTime, err := noteMgr.GetModTime(vaultDef, notePath)
	if err != nil {
		modTime = time.Time{}
	}
	return BuildDocumentSnapshot(notePath, content, modTime)
}

// BuildDocumentSnapshot parses already-loaded markdown into a syntax snapshot.
func BuildDocumentSnapshot(notePath, content string, modTime time.Time) (*DocumentSnapshot, error) {
	fm, err := markdownsyntax.ExtractFrontmatter(content)
	if err != nil {
		// Malformed YAML should not make ontology projection unavailable for the
		// whole document. Treat invalid frontmatter as absent and continue
		// projecting headings/embedded nodes from the markdown body.
		fm = nil
	}
	return markdownSnapshotFromStructure(notePath, content, modTime, mdstructure.Parse(notePath, content), fm), nil
}

// ProjectNote resolves the file-backed note node for the given path.
func ProjectNote(ctx context.Context, vaultDef obsidian.VaultDefinition, noteMgr obsidian.NoteReader, schema *ontoschema.Schema, notePath string) (*NodeProjection, error) {
	return ProjectNode(ctx, vaultDef, noteMgr, schema, NodeRef{NotePath: notePath, Kind: NodeKindNote})
}

// ProjectNode resolves a note, section, or embedded-node ref against the current file contents.
// Docs: [[ontology-browser-workspace#^spec-0014-us2-ac1]] and [[linkable-embedded-node-identifiers#^spec-0023-us1-ac2]] explain why callers should preserve the resolved ref and locator-capable identity.
func ProjectNode(ctx context.Context, vaultDef obsidian.VaultDefinition, noteMgr obsidian.NoteReader, schema *ontoschema.Schema, ref NodeRef) (*NodeProjection, error) {
	if schema == nil {
		return nil, fmt.Errorf("ontology schema is required")
	}
	snapshot, err := LoadDocumentSnapshot(ctx, vaultDef, noteMgr, ref.NotePath)
	if err != nil {
		return nil, err
	}
	return ProjectNodeFromSnapshot(snapshot, schema, ref)
}

// ProjectNodeFromSnapshot resolves a node ref against an existing document snapshot.
//
// Prefer this in batch/read paths that already loaded markdown. It avoids a
// second filesystem read and guarantees parent/child projections share the same
// content and structural fingerprint.
func ProjectNodeFromSnapshot(snapshot *DocumentSnapshot, schema *ontoschema.Schema, ref NodeRef) (*NodeProjection, error) {
	if snapshot == nil {
		return nil, fmt.Errorf("document snapshot is required")
	}
	if schema == nil {
		return nil, fmt.Errorf("ontology schema is required")
	}
	prepared, err := prepareMarkdownSnapshot(snapshot, schema)
	if err != nil {
		return nil, err
	}
	return prepared.Project(ref)
}

// ProjectBoundNodeFromSnapshot projects a ref emitted by a projection over the
// same snapshot. The caller must prove that provenance. Exact byte ranges and
// structural identity are both verified; callers must use ProjectNodeFromSnapshot
// for catalog results, external input, or replayed refs.
func ProjectBoundNodeFromSnapshot(snapshot *DocumentSnapshot, schema *ontoschema.Schema, ref NodeRef) (*NodeProjection, error) {
	if snapshot == nil {
		return nil, fmt.Errorf("document snapshot is required")
	}
	if schema == nil {
		return nil, fmt.Errorf("ontology schema is required")
	}
	prepared, err := prepareMarkdownSnapshot(snapshot, schema)
	if err != nil {
		return nil, err
	}
	return prepared.ProjectBound(ref)
}

// ProjectNodesFromSnapshot resolves multiple refs against one parsed document
// snapshot and one projection resolver.
func ProjectNodesFromSnapshot(snapshot *DocumentSnapshot, schema *ontoschema.Schema, refs []NodeRef) ([]*NodeProjection, error) {
	if snapshot == nil {
		return nil, fmt.Errorf("document snapshot is required")
	}
	if schema == nil {
		return nil, fmt.Errorf("ontology schema is required")
	}
	prepared, err := prepareMarkdownSnapshot(snapshot, schema)
	if err != nil {
		return nil, err
	}
	out := make([]*NodeProjection, 0, len(refs))
	for _, ref := range refs {
		node, err := prepared.Project(ref)
		if err != nil {
			return nil, err
		}
		out = append(out, node)
	}
	return out, nil
}

// GlobalSourceNodeRefsFromSnapshot returns embedded-node refs declared by
// object-level @source directives, independent of any containing note field.
func GlobalSourceNodeRefsFromSnapshot(snapshot *DocumentSnapshot, schema *ontoschema.Schema) ([]NodeRef, error) {
	if snapshot == nil {
		return nil, fmt.Errorf("document snapshot is required")
	}
	if schema == nil {
		return nil, fmt.Errorf("ontology schema is required")
	}
	prepared, err := prepareMarkdownSnapshot(snapshot, schema)
	if err != nil {
		return nil, err
	}
	if prepared.markdown == nil {
		return nil, nil
	}
	return prepared.markdown.globalSourceNodeRefs(), nil
}

func (r *projectionResolver) globalSourceNodeRefs() []NodeRef {
	out := make([]NodeRef, 0)
	for _, span := range r.snapshot.SourceSpans {
		if span == nil || span.Shape == ontoschema.EmbeddedSourceShapeSection {
			continue
		}
		typeName := r.sectionTypeByID[span.ID]
		noteType := r.schema.Types[typeName]
		if noteType == nil || noteType.SourceShape == "" {
			continue
		}
		out = append(out, r.sourceSpanNodeRef(span))
	}
	return out
}

// SemanticParentRef returns the nearest authored ontology-node parent for a ref.
// Wrapper sections are structural containers, not semantic parents: embedded
// nodes belong to the nearest enclosing embedded node, or the note root when no
// enclosing embedded node exists.
func SemanticParentRef(snapshot *DocumentSnapshot, schema *ontoschema.Schema, ref NodeRef) (NodeRef, bool, error) {
	if snapshot == nil {
		return NodeRef{}, false, fmt.Errorf("document snapshot is required")
	}
	if schema == nil {
		return NodeRef{}, false, fmt.Errorf("ontology schema is required")
	}
	prepared, err := prepareMarkdownSnapshot(snapshot, schema)
	if err != nil {
		return NodeRef{}, false, err
	}
	if prepared.markdown == nil {
		return NodeRef{}, false, nil
	}
	return semanticMarkdownParent(prepared.markdown, ref)
}

func semanticMarkdownParent(resolver *projectionResolver, ref NodeRef) (NodeRef, bool, error) {
	snapshot := resolver.snapshot
	schema := resolver.schema
	if span, _, ok, resolveErr := resolver.resolveSourceSpanRef(ref); resolveErr != nil {
		return NodeRef{}, false, resolveErr
	} else if ok && span.Shape != ontoschema.EmbeddedSourceShapeSection {
		for parentID := strings.TrimSpace(resolver.parentIDByID[span.ID]); parentID != ""; parentID = strings.TrimSpace(resolver.parentIDByID[parentID]) {
			parentSpan := snapshot.SourceSpansByID[parentID]
			if parentSpan == nil {
				continue
			}
			parentTypeName := resolver.sectionTypeByID[parentID]
			parentType := schema.Types[parentTypeName]
			if parentType != nil && parentType.Role == ontoschema.TypeRoleEmbeddedNode {
				return resolver.sourceSpanNodeRef(parentSpan), true, nil
			}
		}
		if resolver.noteType == nil {
			return NodeRef{}, false, nil
		}
		return NodeRef{
			NotePath:   snapshot.NotePath,
			Kind:       NodeKindNote,
			TypeName:   resolver.noteType.Name,
			StartByte:  0,
			EndByte:    len(snapshot.Content),
			Structural: snapshot.StructureFingerprint,
		}, true, nil
	}
	node, _, err := resolver.resolveSectionRef(ref)
	if err != nil {
		return NodeRef{}, false, err
	}
	for parentID := strings.TrimSpace(resolver.parentIDByID[node.ID]); parentID != ""; parentID = strings.TrimSpace(resolver.parentIDByID[parentID]) {
		parentNode := snapshot.SectionsByID[parentID]
		if parentNode == nil {
			continue
		}
		parentTypeName := resolver.sectionTypeByID[parentID]
		parentType := schema.Types[parentTypeName]
		if parentType != nil && parentType.Role == ontoschema.TypeRoleEmbeddedNode {
			return resolver.sectionNodeRef(parentNode), true, nil
		}
	}
	if resolver.noteType == nil {
		return NodeRef{}, false, nil
	}
	return NodeRef{
		NotePath:   snapshot.NotePath,
		Kind:       NodeKindNote,
		TypeName:   resolver.noteType.Name,
		StartByte:  0,
		EndByte:    len(snapshot.Content),
		Structural: snapshot.StructureFingerprint,
	}, true, nil
}

func newProjectionResolver(snapshot *DocumentSnapshot, schema *ontoschema.Schema) (*projectionResolver, error) {
	doc := noteDocFromSnapshot(snapshot)
	return newProjectionResolverForDoc(snapshot, schema, doc, resolveNoteAssessment(doc, schema))
}

func newProjectionResolverForDoc(snapshot *DocumentSnapshot, schema *ontoschema.Schema, doc *noteDoc, assessment *NoteAssessment) (*projectionResolver, error) {
	resolvedDoc := *doc
	doc = &resolvedDoc
	var noteType *ontoschema.NoteType
	if assessment != nil && assessment.ResolvedType != "" {
		noteType = schema.Types[assessment.ResolvedType]
		doc.TypeName = assessment.ResolvedType
	}
	resolver := &projectionResolver{
		snapshot:         snapshot,
		schema:           schema,
		noteDoc:          doc,
		assessment:       assessment,
		noteType:         noteType,
		sectionTypeByID:  map[string]string{},
		parentIDByID:     map[string]string{},
		propertyCaseByID: map[string]ontoschema.PropertyCase{},
	}
	if noteType != nil {
		resolver.indexSectionTypesForNote(noteType)
	}
	resolver.indexGlobalSourceTypes()
	return resolver, nil
}
