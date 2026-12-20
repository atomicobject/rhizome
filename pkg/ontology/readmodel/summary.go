package readmodel

import "context"

// SummaryRow contains only the indexed facts needed to count and rank a type's examples.
type SummaryRow struct {
	Node          NodeRow
	MetadataTitle string
	MetadataMtime int64
	HasIssues     bool
}

// SummaryCandidate is a preview row with the title and ref sort keys SQL used
// to select it, so readers can confirm SQL ranked it as they would.
type SummaryCandidate struct {
	SummaryRow
	SortTitle, SortRef string
}

// SummaryRead holds bounded counts and preview candidates for type summaries.
type SummaryRead struct {
	// TypeRows counts NOTE and EMBEDDED rows per concrete type.
	TypeRows map[string]int
	// IssueHosts lists distinct note paths with issues per concrete type.
	IssueHosts map[string][]string
	// Previews lists each type's rows outside Shared in title and ref order,
	// through the limit-th row and every row tied with it on both keys.
	Previews map[string][]SummaryCandidate
	// Shared holds every row whose note, kind and structural selector match
	// another requested row, so it may share that row's node identity.
	Shared []SummaryRow
	// Unranked means streaming the requested rows costs less than ranking
	// them: small types hold most rows, or over a quarter of rows are shared.
	// Nothing else is filled.
	Unranked bool
}

type SummaryTotals struct {
	Notes, Typed, Issues, Ambiguous int
}

type SummaryStore interface {
	VisitOntologySummaryRows(context.Context, []string, int, func(SummaryRow) error) (bool, error)
	OntologySummaryRead(ctx context.Context, types []string, version, limit int) (SummaryRead, bool, error)
	OntologySummaryTotals(context.Context, int) (SummaryTotals, bool, error)
}
