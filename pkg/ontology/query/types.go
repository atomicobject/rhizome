package query

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"strings"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/diag"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/search/semantic"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/vektah/gqlparser/v2/ast"
)

type PropertySource string

const (
	PropertySourceAny         PropertySource = "ANY"
	PropertySourceFrontmatter PropertySource = "FRONTMATTER"
	PropertySourceInline      PropertySource = "INLINE"
)

const nestedFieldFirstMax = 200

// publicRootFirstMax bounds root pages and residual candidate windows. A var
// only so tests can prove the boundary without indexing thousands of notes.
var publicRootFirstMax = 5000

type Error struct {
	Message    string         `json:"message"`
	Path       []string       `json:"path,omitempty"`
	Extensions map[string]any `json:"extensions,omitempty"`
}

// Warning is a non-fatal execution diagnostic in extensions.warnings: the
// selected data at Path is returned without the value it names.
type Warning struct {
	Code    string   `json:"code"`
	Message string   `json:"message"`
	Path    []string `json:"path,omitempty"`
}

type Result struct {
	Data        map[string]any `json:"data,omitempty"`
	Errors      []Error        `json:"errors,omitempty"`
	Extensions  map[string]any `json:"extensions,omitempty"`
	orderedData any
}

func (r Result) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	wrote := false
	data := any(r.Data)
	if r.orderedData != nil {
		data = r.orderedData
	}
	if data != nil {
		buf.WriteString(`"data":`)
		encoded, err := json.Marshal(data)
		if err != nil {
			return nil, err
		}
		buf.Write(encoded)
		wrote = true
	}
	if len(r.Errors) > 0 {
		if wrote {
			buf.WriteByte(',')
		}
		buf.WriteString(`"errors":`)
		encoded, err := json.Marshal(r.Errors)
		if err != nil {
			return nil, err
		}
		buf.Write(encoded)
		wrote = true
	}
	if len(r.Extensions) > 0 {
		if wrote {
			buf.WriteByte(',')
		}
		buf.WriteString(`"extensions":`)
		encoded, err := json.Marshal(r.Extensions)
		if err != nil {
			return nil, err
		}
		buf.Write(encoded)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

type orderedField struct {
	key   string
	value any
}

type orderedObject []orderedField

func (o orderedObject) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, field := range o {
		if i > 0 {
			buf.WriteByte(',')
		}
		key, err := json.Marshal(field.key)
		if err != nil {
			return nil, err
		}
		value, err := json.Marshal(field.value)
		if err != nil {
			return nil, err
		}
		buf.Write(key)
		buf.WriteByte(':')
		buf.Write(value)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

type ExecutableSchema struct {
	SDL          string
	Schema       *ast.Schema
	RootTypes    map[string]string
	RuntimeRoots map[string]RuntimeRootKind
	sourceSchema *ontoschema.Schema
	sourceHash   string
}

// MatchesOntologySchema verifies the source instance and identity captured at compilation.
func (e *ExecutableSchema) MatchesOntologySchema(schema *ontoschema.Schema) bool {
	return e != nil && schema != nil && e.sourceSchema == schema && e.sourceHash == schema.Hash
}

type PreparedQuery struct {
	Raw          string
	Document     *ast.QueryDocument
	Operation    *ast.OperationDefinition
	Variables    map[string]any
	UsesSemantic bool
	UsesSearch   bool
	// UsesLexical marks text selectors, which read the lexical index directly.
	UsesLexical   bool
	Introspection bool
	schema        *ast.Schema
	rootTypes     map[string]string
}

// ExactNotePaths returns candidate canonical note paths addressed by an
// operation containing only singular note/node roots. The application must
// still confirm current note ownership; broad, mixed, and introspection
// operations return ok=false and require the complete model.
func (p *PreparedQuery) ExactNotePaths() (notePaths []string, ok bool) {
	return p.selectedNotePaths(true)
}

// SelectedNotePaths identifies singular canonical note roots, including node
// fragments and workspace selections. These still require the complete model.
func (p *PreparedQuery) SelectedNotePaths() ([]string, bool) {
	return p.selectedNotePaths(false)
}

func (p *PreparedQuery) selectedNotePaths(rawOnly bool) (notePaths []string, ok bool) {
	if p == nil || p.Operation == nil || p.Document == nil || p.Introspection {
		return nil, false
	}
	seenFragments := map[string]bool{}
	seenPaths := map[string]struct{}{}
	ok = true
	var visit func(ast.SelectionSet)
	visit = func(set ast.SelectionSet) {
		for _, selection := range set {
			switch current := selection.(type) {
			case *ast.Field:
				if current.Name != "note" && current.Name != "node" {
					ok = false
					continue
				}
				if rawOnly && selectionNeedsCompleteModel(p.schema, p.Document, current.SelectionSet, map[string]bool{}) {
					ok = false
					continue
				}
				args := current.ArgumentMap(p.Variables)
				raw := strings.TrimSpace(stringValue(args["path"]))
				if raw == "" {
					raw = strings.TrimSpace(stringValue(args["ref"]))
				}
				if ref, parsed := noderead.ParseNodeRefJSON(raw); parsed {
					if rawOnly || isCodeNodeKind(ref.Kind) {
						ok = false
						continue
					}
					raw = ref.NotePath
				} else if hash := strings.IndexByte(raw, '#'); hash >= 0 {
					if rawOnly {
						ok = false
						continue
					}
					raw = raw[:hash]
				}
				canonical, err := paths.CleanNotePath(raw)
				if err != nil || canonical.String() != raw {
					ok = false
					continue
				}
				pathStr := canonical.String()
				if !rawOnly {
					if _, dup := seenPaths[pathStr]; dup {
						continue
					}
					seenPaths[pathStr] = struct{}{}
				}
				notePaths = append(notePaths, pathStr)
			case *ast.InlineFragment:
				visit(current.SelectionSet)
			case *ast.FragmentSpread:
				if seenFragments[current.Name] {
					continue
				}
				seenFragments[current.Name] = true
				fragment := p.Document.Fragments.ForName(current.Name)
				if fragment == nil {
					ok = false
					continue
				}
				visit(fragment.SelectionSet)
			default:
				ok = false
			}
		}
	}
	visit(p.Operation.SelectionSet)
	return notePaths, ok && len(notePaths) > 0
}

func selectionNeedsCompleteModel(schema *ast.Schema, document *ast.QueryDocument, set ast.SelectionSet, seenFragments map[string]bool) bool {
	for _, selection := range set {
		switch current := selection.(type) {
		case *ast.Field:
			if fieldNeedsCompleteModel(schema, current) || selectionNeedsCompleteModel(schema, document, current.SelectionSet, seenFragments) {
				return true
			}
		case *ast.InlineFragment:
			if current.TypeCondition != "" || selectionNeedsCompleteModel(schema, document, current.SelectionSet, seenFragments) {
				return true
			}
		case *ast.FragmentSpread:
			if seenFragments[current.Name] {
				continue
			}
			seenFragments[current.Name] = true
			fragment := document.Fragments.ForName(current.Name)
			if fragment == nil || fragment.TypeCondition != "" || selectionNeedsCompleteModel(schema, document, fragment.SelectionSet, seenFragments) {
				return true
			}
		default:
			return true
		}
	}
	return false
}

func fieldNeedsCompleteModel(schema *ast.Schema, field *ast.Field) bool {
	if field == nil {
		return true
	}
	switch field.Name {
	case "__typename", "resolvedType":
		return true
	case "workspace", "neighborhood", "localGraph", "linked", "backlinked", "connected":
		return true
	}
	if field.Name == "typeName" && field.ObjectDefinition != nil && field.ObjectDefinition.Name == "NodeRef" {
		return true
	}
	if schema == nil || field.Definition == nil || field.Definition.Type == nil {
		return true
	}
	return typeNeedsCompleteModel(schema, field.Definition.Type.Name(), map[string]bool{})
}

func typeNeedsCompleteModel(schema *ast.Schema, typeName string, seen map[string]bool) bool {
	switch typeName {
	case "Node", "Note", "NoteNode", "Section", "CodeFile", "CodeSymbol":
		return true
	}
	if seen[typeName] {
		return false
	}
	seen[typeName] = true
	definition := schema.Types[typeName]
	if definition == nil {
		return false
	}
	for _, implemented := range schema.GetImplements(definition) {
		if implemented != nil && typeNeedsCompleteModel(schema, implemented.Name, seen) {
			return true
		}
	}
	return false
}

// Store is the query executor's indexed read contract.
//
// Keep this interface read-only. Shared scoped reads and bounded source projections
// must not update ontology, metadata, or linkability while resolving a request.
type Store interface {
	noderead.ReadStore
	GraphDocNoteLinkSourcesByTargets(context.Context, []string) ([]string, error)
	OntologyAmbientEdgesByTargets(context.Context, []string, string, int) ([]semdb.OntologyEdgeRow, error)
	CurrentNotePathsByPropertyValue(context.Context, string, string, semdb.NotePropertySource) ([]string, error)
	IntelAnchorsByPath(context.Context, string) ([]codeanchor.IntelAnchor, error)
	OntologyGroupNodes(context.Context, readmodel.NodeQueryPlan) ([]semdb.OntologyGroupNode, []string, error)
	OntologyGroupKeyValues(context.Context, []string, semdb.OntologyGroupKey) (map[string][]string, error)
	OntologyGroupDateTimes(context.Context, []string, string) (map[string][]string, error)
}

type validationResultStore interface {
	GetValidationStateSnapshot(context.Context) (semdb.ValidationStateSnapshot, error)
	GetValidationDiagnosticsPage(context.Context, semdb.ValidationDiagnosticPageRequest) (semdb.ValidationDiagnosticPage, error)
	GetValidationScopeSummaries(context.Context, semdb.ValidationScopeSummaryRequest) (semdb.ValidationScopeSummaryResponse, error)
	GetValidationScopeIssueCounts(context.Context, semdb.ValidationScopeSummaryRequest) ([]int, error)
}

type SemanticSearcher interface {
	Search(context.Context, semantic.SearchRequest) ([]semantic.Result, error)
	SurveyNodesByType(context.Context, semantic.SurveyNodesByTypeRequest) ([]semantic.Result, error)
}

// NoteSearcher runs the shared unified search engine for the search root. It
// returns owning-note paths in engine rank order; the executor hydrates them.
type NoteSearcher interface {
	SearchNotes(ctx context.Context, request NoteSearchRequest) (NoteSearchResponse, error)
}

type NoteSearchRequest struct {
	Queries   []string // one facet per term; the engine aggregates facets
	NoteTypes []string // concrete owning-note type names; empty means any
	First     int      // maximum hits wanted
}

type NoteSearchHit struct {
	Path  string
	Score float64
}

type NoteSearchResponse struct {
	Hits     []NoteSearchHit
	Warnings []diag.Warning
}

type RuntimeRootKind string

const (
	RuntimeRootOntology RuntimeRootKind = "ontology"
	RuntimeRootCode     RuntimeRootKind = "code"
)

type OntologyRuntimeProvider interface {
	AuthoringGuide(context.Context, OntologyAuthoringGuideRequest) (OntologyAuthoringGuide, error)
	NextID(context.Context, OntologyNextIDRequest) (OntologyNextID, error)
	CurrentUser(context.Context) (OntologyCurrentUser, error)
}

type OntologyAuthoringGuideRequest struct {
	Type string
}

type OntologyAuthoringGuide struct {
	Type      string
	Markdown  string
	Available bool
	Warnings  []diag.Warning
}

type OntologyNextIDRequest struct {
	Type  string
	Count int
	Paths []string
}

type OntologyIDAllocation struct {
	Path          string
	ID            string
	Base          string
	Disambiguator *int
}

type OntologyNextID struct {
	Type            string
	IdentifierField string
	Strategy        ontoschema.IdentifierStrategy
	Source          string
	Prefix          string
	Separator       string
	Pad             *int
	Next            string
	IDs             []string
	Count           int
	Last            string
	CurrentMax      *int
	CurrentMaxValue string
	CurrentMaxOwner string
	OwnersScanned   int
	SharedWith      []string
	OwnersMatched   []string
	OwnersSkipped   []string
	Notes           []string
	Paths           []string
	Allocations     []OntologyIDAllocation
	Available       bool
	ErrorCode       string
	Error           string
	Warnings        []diag.Warning
}

type OntologyCurrentUser struct {
	Configured  bool
	Ref         string
	Found       bool
	ResolvedRef string
	Path        string
	Title       string
	TypeName    string
	ErrorCode   string
	Error       string
	Warnings    []diag.Warning
}

type OntologyQueryPlan struct {
	Type            string
	Root            string
	Execution       string
	Projection      string
	First           int
	PushedFilters   []string
	ResidualFilters []string
	PushedSort      []string
	ResidualSort    []string
	Warnings        []diag.Warning
}

type CodeRuntimeProvider interface {
	DocsForCode(context.Context, CodeRuntimeRequest) (CodeContextPack, error)
	CodeForNote(context.Context, CodeRuntimeRequest) (CodeContextPack, error)
	TestsForCode(context.Context, CodeRuntimeRequest) (CodeContextPack, error)
}

type CodeRuntimeRequest struct {
	Path  string
	First int
}

type RuntimePath struct {
	Path      string
	Title     string
	Kind      string
	Reason    string
	Snippet   string
	Content   string
	Line      int
	Truncated bool
}

type CodeContextPack struct {
	InputPath      string
	NormalizedPath string
	Available      bool
	Warnings       []diag.Warning
	Docs           []RuntimePath
	Notes          []RuntimePath
	Code           []RuntimePath
	Tests          []RuntimePath
}

// Deps wires the read-only GraphQL executor to vault, index, and optional
// semantic-search services.
type Deps struct {
	VaultDef                obsidian.VaultDefinition
	NoteReader              obsidian.NoteReader
	Store                   Store
	ExactNoteMetadataRows   func(context.Context, []string) (map[string]semdb.NoteMetadataRow, error)
	ExactNotePropertyValues func(context.Context, []string, []string, semdb.NotePropertySource) ([]semdb.NotePropertyValueRow, error)
	ExactNoteTags           func(context.Context, []string) ([]semdb.NoteTagRow, error)
	PathOwner               func(string) PathOwner
	SemanticSearcher        SemanticSearcher
	NoteSearcher            NoteSearcher
	OntologyRuntime         OntologyRuntimeProvider
	CodeRuntime             CodeRuntimeProvider
	ReadOverlay             *ReadOverlay
	NoteFormats             noteformat.Runtime
}

// PathOwner is the configured, exclusive owner of a vault path. GraphQL uses
// it only to decide whether a missing note may fall back to code.
type PathOwner string

const (
	PathOwnerUnknown PathOwner = ""
	PathOwnerNote    PathOwner = "note"
	PathOwnerCode    PathOwner = "code"
)

// ReadOverlay aliases noderead's request/session-local read overlay so GraphQL
// dependencies can accept staged edit-session previews without importing web.
type ReadOverlay = noderead.ReadOverlay

type noteRecord struct {
	IndexedFields          map[string][]readmodel.FieldValueRow
	Path                   string
	Title                  string
	Content                string
	Frontmatter            map[string]any
	InlineProps            map[string][]string
	Tags                   []string
	TypeName               string
	Format                 noteformat.FormatID
	SourceRepresentation   ontology.SourceRepresentation
	EvidenceRepresentation ontology.EvidenceRepresentation
	Capabilities           []noteformat.Capability
	Score                  *float64
}

type sectionRecord struct {
	Node       *ontology.SectionNode
	Projection *ontology.NodeProjection
	Note       *noteRecord
	TypeName   string

	// catalogRef carries the full NodeRef from the indexed catalog row when the
	// record was hydrated from the catalog rather than a live projection. The
	// SectionNode struct does not preserve the structural fingerprint, so
	// without this field sectionNodeRef would rebuild a Structural-less ref and
	// downstream identity matching (e.g. view hydrateRows) would miss.
	catalogTitle  string
	catalogRef    ontology.NodeRef
	catalogNodeID string

	// PropertyCase is the enclosing note type's case convention. Section types
	// themselves have no propertyCase — their inline-key derivation is driven
	// by whichever note type is referencing them, so we carry that context on
	// the record as we descend through nested sections.
	PropertyCase ontoschema.PropertyCase

	// inlineProps caches the Dataview-style `Key:: Value` pairs found inside
	// this section's own content (descendant ranges subtracted). It is
	// populated lazily on the first call to fieldValues because most queries
	// don't read section scalar fields and parsing is cheap but not free.
	inlineProps         map[string][]string
	inlinePropsLoaded   bool
	indexedFields       map[string][]readmodel.FieldValueRow
	indexedFieldsLoaded bool
}

type codeRecord struct {
	Path    string
	Title   string
	Lang    string
	Symbols []codeanchor.IntelAnchor
	Anchor  *codeanchor.IntelAnchor
}

// fieldValues returns the inline-property values for a section scalar field.
// The inline key is derived from the enclosing note type's propertyCase so
// the same section type can be reused under note types with different casing
// conventions.
func (s *sectionRecord) fieldValues(field *ontoschema.Field, propertyCase ontoschema.PropertyCase) []string {
	if s == nil || field == nil {
		return nil
	}
	if s.indexedFieldsLoaded || len(s.indexedFields) > 0 {
		if rows := s.indexedFields[strings.ToLower(strings.TrimSpace(field.Name))]; len(rows) > 0 {
			out := make([]string, 0, len(rows))
			for _, row := range rows {
				if field.Record != nil && (row.SourcePresence == "null" || row.ValueKind == "null" || row.ValueKind == "array" || row.ValueKind == "object") {
					continue
				}
				out = append(out, row.ValueText)
			}
			if field.Record != nil {
				return out
			}
			return normalizeStrings(out)
		}
		if s.indexedFieldsLoaded {
			return nil
		}
	}
	if s.Projection != nil {
		if binding, ok := s.Projection.Fields[field.Name]; ok {
			if field.Record != nil {
				return append([]string(nil), binding.Values...)
			}
			return normalizeStrings(binding.Values)
		}
	}
	s.ensureInlinePropsLoaded()
	propertyName := ontoschema.DefaultPropertyName(field.Name, propertyCase)
	values, _ := caseInsensitiveLookup(s.inlineProps, propertyName)
	return normalizeStrings(values)
}

func (s *sectionRecord) hasFieldValue(field *ontoschema.Field, propertyCase ontoschema.PropertyCase) bool {
	if s == nil || field == nil {
		return false
	}
	if s.indexedFieldsLoaded || field.Record != nil {
		if rows := s.indexedFields[strings.ToLower(strings.TrimSpace(field.Name))]; len(rows) > 0 {
			return rows[0].SourcePresence != "missing"
		}
		if s.indexedFieldsLoaded {
			return false
		}
	}
	if s.Projection != nil {
		if binding, ok := s.Projection.Fields[field.Name]; ok {
			return binding.Present || len(binding.Values) > 0
		}
	}
	s.ensureInlinePropsLoaded()
	propertyName := ontoschema.DefaultPropertyName(field.Name, propertyCase)
	_, present := caseInsensitiveLookup(s.inlineProps, propertyName)
	return present
}

func (s *sectionRecord) ensureInlinePropsLoaded() {
	if s == nil || s.inlinePropsLoaded {
		return
	}
	s.inlinePropsLoaded = true
	if s.Node == nil {
		return
	}
	s.inlineProps = ontology.SectionInlineProperties(ontology.SectionOwnContent(s.Node))
}

func (n *noteRecord) hasField(field *ontoschema.Field) bool {
	if n == nil || field == nil {
		return false
	}
	if field.SourcePath != "" {
		if len(n.IndexedFields[strings.ToLower(field.Name)]) > 0 {
			return true
		}
		_, present := ontoschema.FrontmatterPathValue(n.Frontmatter, field.SourcePath)
		return present
	}
	switch field.SourceKind {
	case ontoschema.FieldSourceInline:
		for _, name := range ontoschema.FieldSourceNames(field) {
			if _, present := caseInsensitiveLookup(n.InlineProps, name); present {
				return true
			}
		}
		return false
	default:
		for _, name := range ontoschema.FieldSourceNames(field) {
			if _, present := caseInsensitiveLookup(n.Frontmatter, name); present {
				return true
			}
		}
		return false
	}
}

func (n *noteRecord) cloneFrontmatter() map[string]any {
	if len(n.Frontmatter) == 0 {
		return nil
	}
	out := make(map[string]any, len(n.Frontmatter))
	for k, v := range n.Frontmatter {
		out[k] = v
	}
	return out
}

func (n *noteRecord) cloneTags() []string {
	if len(n.Tags) == 0 {
		return []string{}
	}
	out := make([]string, len(n.Tags))
	copy(out, n.Tags)
	return out
}

func (n *noteRecord) fieldValues(field *ontoschema.Field) []string {
	if n == nil || field == nil {
		return nil
	}
	if field.SourcePath != "" {
		if rows := n.IndexedFields[strings.ToLower(field.Name)]; len(rows) > 0 {
			values := make([]string, len(rows))
			for i, row := range rows {
				values[i] = row.ValueText
			}
			return values
		}
		value, _ := ontoschema.FrontmatterPathValue(n.Frontmatter, field.SourcePath)
		return ontology.FieldTextValues(field, value)
	}
	switch field.SourceKind {
	case ontoschema.FieldSourceInline:
		for _, name := range ontoschema.FieldSourceNames(field) {
			values, _ := caseInsensitiveLookup(n.InlineProps, name)
			if normalized := normalizeStrings(values); len(normalized) > 0 {
				return normalized
			}
		}
		return nil
	default:
		for _, name := range ontoschema.FieldSourceNames(field) {
			value, present := caseInsensitiveLookup(n.Frontmatter, name)
			if present && value != nil {
				return ontology.FieldTextValues(field, value)
			}
		}
		return nil
	}
}

func caseInsensitiveLookup[T any](values map[string]T, key string) (T, bool) {
	if value, ok := values[key]; ok {
		return value, true
	}
	needle := strings.ToLower(strings.TrimSpace(key))
	for currentKey, value := range values {
		if strings.ToLower(strings.TrimSpace(currentKey)) == needle {
			return value, true
		}
	}
	var zero T
	return zero, false
}
