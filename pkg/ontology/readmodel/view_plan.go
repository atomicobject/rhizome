package readmodel

import "context"

// ViewBucketOp selects a single grouping bucket in SQL.
type ViewBucketOp string

const (
	ViewBucketEq          ViewBucketOp = "eq"
	ViewBucketBool        ViewBucketOp = "bool"
	ViewBucketMonthPrefix ViewBucketOp = "month"
	ViewBucketMissing     ViewBucketOp = "missing"
)

// ViewBucketFilter constrains page retrieval to one grouping bucket.
type ViewBucketFilter struct {
	FieldName     string
	ValueKind     string
	Op            ViewBucketOp
	IsMonthBucket bool
	Value         string
	ValueNorm     string
	BoolValue     bool
	MonthStart    string // inclusive YYYY-MM-DD
	MonthEnd      string // exclusive YYYY-MM-DD
}

// ViewFieldFillSpec describes one indexed schema field whose non-empty fill
// count is needed for ExecutionStats.Fields.
type ViewFieldFillSpec struct {
	Key       string
	FieldName string
	List      bool
	MayRepeat bool
	CheckText bool // count non-empty value_text (e.g. malformed identifier "^" with empty value_norm)
}

// ViewReverseFillSpec describes a note-scoped @reverse count field whose
// non-zero count across matched notes is needed for ExecutionStats.Fields.
type ViewReverseFillSpec struct {
	Key          string
	RelationName string
	TargetTypes  []string
}

// ViewObservedProp describes an undeclared note property observed on matched notes.
type ViewObservedProp struct {
	Name   string
	Source int // 1=frontmatter, 2=inline
	IsList bool
}

// ViewSnapshotMeta captures snapshot alignment and change generation for
// index-backed page-first view execution.
type ViewSnapshotMeta struct {
	WriteGeneration int64
	NotesHash       string
	OntologyLoaded  int64
	SummaryReady    bool
}

// ViewMatchedCounts holds bounded row and type counts before probing
// assessments, ambiguity, or group aggregates.
type ViewMatchedCounts struct {
	Total  int
	Capped bool
	Kinds  map[string]int
}

// ViewMatchedSummary holds matched count, cap status, issue count, embedded
// ambiguity status, and type breakdown.
type ViewMatchedSummary struct {
	Total                int
	Capped               bool
	IssueCount           int
	HasAmbiguousEmbedded bool
	Kinds                map[string]int
}

// ViewGroupCountRequest configures one indexed group or lifecycle count query.
type ViewGroupCountRequest struct {
	FieldName           string
	ValueKind           string
	IsMonthBucket       bool
	NoteOnly            bool
	MayHaveMultiRow     bool
	AllowNormFastPath   bool
	KnownValues         map[string]string
	MaxBuckets          int
	PageBuckets         int
	ActiveValues        []string
	StaleBefore         int64
	UseCatalogUpdatedAt bool
}

// ViewGroupCounts holds per-bucket counts, distinct matched node count,
// multi-bucket/high-cardinality/format-fallback detection, and optional stale count.
type ViewGroupCounts struct {
	Counts               map[string]int
	MatchedNodes         int
	HasMultiBucketNode   bool
	ExceededBucketLimit  bool
	HasUnsupportedFormat bool
	StaleCount           int
}

// ViewDateRange holds min/max dates and monthly bucket counts.
type ViewDateRange struct {
	First                string
	Last                 string
	Months               map[string]int
	HasUnsupportedFormat bool
}

// ViewEditCandidateRow is one lightweight candidate row for a link field picker.
type ViewEditCandidateRow struct {
	NotePath  string
	Title     string
	TypeName  string
	PropLabel string
}

// ViewPlanReader executes index-only aggregate and page queries within one
// consistent read-only snapshot transaction. Callers must not issue separate
// Store queries while a WithOntologyViewRead callback is running.
type ViewPlanReader interface {
	SnapshotMeta(ctx context.Context, schemaHash string, materializationVersion int) (ViewSnapshotMeta, error)
	MatchedCounts(ctx context.Context, plan NodeQueryPlan, capLimit int) (ViewMatchedCounts, error)
	MatchedDetails(ctx context.Context, plan NodeQueryPlan, noteOnly bool) (issueCount int, hasAmbiguousEmbedded bool, err error)
	MatchedSummary(ctx context.Context, plan NodeQueryPlan, capLimit int, noteOnly bool) (ViewMatchedSummary, error)
	GroupExceedsLimit(ctx context.Context, plan NodeQueryPlan, req ViewGroupCountRequest) (exceeded bool, mayExceedPage bool, err error)
	GroupCounts(ctx context.Context, plan NodeQueryPlan, req ViewGroupCountRequest) (ViewGroupCounts, error)
	FieldFillCounts(ctx context.Context, plan NodeQueryPlan, regular []ViewFieldFillSpec, reverse []ViewReverseFillSpec) (map[string]int, error)
	DateRange(ctx context.Context, plan NodeQueryPlan, fieldName string, isDateTime, mayHaveMultiRow bool) (ViewDateRange, error)
	UndeclaredNoteProps(ctx context.Context, plan NodeQueryPlan, excludedFrontmatter, excludedInline, singularFrontmatter, strictStringFrontmatter []string, matchedTotal int) (props []ViewObservedProp, needsFallback bool, err error)
	ObservedEmbeddedFields(ctx context.Context, plan NodeQueryPlan) ([]string, error)
	DistinctTags(ctx context.Context, plan NodeQueryPlan, limit int) ([]string, error)
	DistinctFieldValues(ctx context.Context, plan NodeQueryPlan, fieldName string, knownValues map[string]string, allowNormFastPath bool, limit int) ([]string, error)
	DistinctNotePropertyValues(ctx context.Context, plan NodeQueryPlan, propName string, source int, limit int) (values []string, hasNonString bool, err error)
	RelationLaneDensity(ctx context.Context, plan NodeQueryPlan, fieldName string) (filled int, targets int, err error)
	PageNodes(ctx context.Context, plan NodeQueryPlan, bucket *ViewBucketFilter, allowSortCutoff bool) ([]NodeRow, error)
}

// ViewPlanStore is an optional store capability for index-backed, page-first
// configured view execution.
type ViewPlanStore interface {
	WithOntologyViewRead(ctx context.Context, fn func(ViewPlanReader) error) error
	// OntologyViewEditCandidates returns up to limit matches in title/ref order.
	// A nil matcher accepts all rows and lets the store limit before the property join.
	OntologyViewEditCandidates(ctx context.Context, typeName, labelField string, limit int, match func(ViewEditCandidateRow) bool) ([]ViewEditCandidateRow, bool, error)
}
