package store

import (
	"context"

	"github.com/atomicobject/rhizome/pkg/indexprogress"
)

// countOntologyRows starts progress for the rows delta inserts. One delta can
// hold a write for most of a minute, so the insert loops report through the
// returned context's counter. Without a tracked run it counts nothing.
func countOntologyRows(ctx context.Context, delta OntologyDelta) (context.Context, *indexprogress.Counter) {
	if !indexprogress.Tracked(ctx) {
		return ctx, nil
	}
	total := len(delta.Assessments) + len(delta.NoteStates) + len(delta.NoteTypes) + len(delta.Edges) + len(delta.TypePolicies)
	for _, model := range delta.ReadModels {
		total += len(model.Nodes) + len(model.RecordSearchTexts) + len(model.FieldValues) + len(model.LinkDependencies)
	}
	rows := indexprogress.Count(ctx, indexprogress.StepRecords, total)
	return indexprogress.WithCounter(ctx, rows), rows
}
