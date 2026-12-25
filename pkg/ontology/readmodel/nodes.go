package readmodel

type NodeRow struct {
	RecordJSON            string `json:",omitempty"`
	NodeID                string
	NotePath              string
	NodeRefJSON           string
	NodeKind              string
	TypeName              string
	ParentNodeID          string
	ParentTypeName        string
	Title                 string
	SourceLocator         string
	Fragment              string
	BlockID               string
	DisplayLabel          string
	LocatorStatus         string
	StartByte             int64
	EndByte               int64
	StructuralFingerprint string
	RelocationFingerprint string
	SchemaHash            string
	UpdatedAt             int64
}

// FieldValueRow is a schema-aware, node-scoped ontology field value for
// query/read-model execution. It intentionally sidecars NodeRow instead of
// note_property_values: note properties stay note-scoped metadata, while these
// rows are keyed by ontology node_id.
//
// NOTE: `FieldName` is stored lowercased at write time; the schema's
// `FieldDoc.Name` is camelCase. Callers matching field rows back to a schema
// field MUST compare case-insensitively (e.g. `strings.EqualFold`) — passing
// the camelCase name to filters works because the SQL filter is also
// case-insensitive, but the returned rows always carry the lowercased form.
type FieldValueRow struct {
	SourcePresence      string `json:",omitempty"`
	SourceValueKind     string `json:",omitempty"`
	ReferenceAt         string `json:",omitempty"`
	NodeID              string
	NotePath            string
	TypeName            string
	FieldName           string
	FieldKind           string
	SourceKind          string
	ValueKind           string
	ValueText           string
	ValueNorm           string
	ValueBool           *bool
	ValueInt            *int64
	ValueReal           *float64
	ValueDate           *string
	ValueDateTime       *string
	TargetNodeID        string
	TargetRefJSON       string
	TargetNotePath      string
	TargetTypeName      string
	TargetSourceLocator string
	ListOrdinal         int
	SchemaHash          string
	UpdatedAt           int64
}

// LinkDependencyRow records the target-resolution dependency for an indexed
// link field. It lets incremental ontology sync refresh only source notes whose
// canonical link field rows may change when aliases, note paths, or target
// types change.
type LinkDependencyRow struct {
	SourceNotePath         string
	NodeID                 string
	TypeName               string
	FieldName              string
	TargetInput            string
	TargetInputNorm        string
	ResolvedTargetNotePath string
	ResolvedTargetTypeName string
	SchemaHash             string
	UpdatedAt              int64
}

// NodeReadModel is the atomic replacement unit for ontology node identity,
// queryable field values, field-resolution dependencies, and record lexical
// search text.
type NodeReadModel struct {
	FullReplace       bool
	NotePaths         []string
	Nodes             []NodeRow
	FieldValues       []FieldValueRow
	LinkDependencies  []LinkDependencyRow
	RecordSearchTexts []RecordSearchText `json:",omitempty"`
}

// RecordSearchText holds an embedded record or a typed note's introduction.
// Both are published and retired with their owning catalog node.
type RecordSearchText struct {
	NodeID           string
	NotePath         string
	Title            string
	Body             string
	NoteIntroduction bool `json:",omitempty"`
}

type FieldOperator string

const (
	FieldOpEq     FieldOperator = "eq"
	FieldOpIn     FieldOperator = "in"
	FieldOpExists FieldOperator = "exists"
	FieldOpGT     FieldOperator = "gt"
	FieldOpGTE    FieldOperator = "gte"
	FieldOpLT     FieldOperator = "lt"
	FieldOpLTE    FieldOperator = "lte"
)

type FieldPredicate struct {
	FieldName string
	Op        FieldOperator
	Values    []FieldValueRow
}

// FieldSortBuiltin is the ValueKind of a sort on a built-in key: the note's
// path or its file's modification time. A type may declare a field with the
// same name, so readers tell the two apart by this kind, not by the name.
const FieldSortBuiltin = "builtin"

type FieldSort struct {
	FieldName             string
	ValueKind             string
	Desc                  bool
	NullsLast             bool
	ResidualNoteUpdatedAt bool
}

type NodeQueryPlan struct {
	// TypeNames scopes the query to one or more concrete type rows. Single-type
	// callers pass []string{name}; interface roots may pass multiple
	// implementor names so the SQL emits a single n.type_name IN (...) WHERE
	// clause and the offset/limit applies globally across implementors.
	TypeNames  []string
	Predicates []FieldPredicate
	Sort       []FieldSort
	Limit      int
	Offset     int
}

// NodeCandidateNarrowing holds conservative SQL narrowing hints derived from
// residual root filters. Every condition must be a necessary condition for a
// row to pass the originating residual filters (false positives are permitted
// because callers still evaluate residual filters in memory; false negatives
// are forbidden).
//
// Narrowing applies within the bounded candidate window defined by
// NodeQueryPlan: when the unnarrowed base plan reaches plan.Limit, narrowing
// filters only that top-Limit window and reports Saturated=true so callers
// preserve unknown_candidate_bound without exposing rows beyond the cap.
type NodeCandidateNarrowing struct {
	// Fragments requires ontology_nodes.fragment to equal one of these exact
	// canonical fragments (for example keyed RECORD "record:v1:..." fragments).
	Fragments []string
	// NotePathContains lists lowercased trimmed non-empty substrings that
	// note_path must contain under ASCII case folding, conservatively admitting
	// any note_path containing non-ASCII UTF-8 bytes so Go performs full
	// Unicode case folding.
	NotePathContains []string
}

// Empty reports whether no narrowing hints are present.
func (n NodeCandidateNarrowing) Empty() bool {
	return len(n.Fragments) == 0 && len(n.NotePathContains) == 0
}

// NodeCandidateResult holds candidate rows narrowed in SQL together with
// whether the unnarrowed base candidate set reached plan.Limit.
type NodeCandidateResult struct {
	Rows      []NodeRow
	Saturated bool
}
