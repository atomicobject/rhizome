package views

import (
	"context"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
)

// hydrateParentNoteTitles names the note each embedded row is written in, in
// one read of the page's notes.
func hydrateParentNoteTitles(ctx context.Context, scope *noderead.Scope, rows []TableRow) ([]TableRow, error) {
	var refs []ontology.NodeRef
	seen := map[string]bool{}
	for _, row := range rows {
		if row.Ref.Kind == ontology.NodeKindEmbedded && !seen[row.Ref.NotePath] {
			seen[row.Ref.NotePath] = true
			refs = append(refs, ontology.NodeRef{NotePath: row.Ref.NotePath, Kind: ontology.NodeKindNote})
		}
	}
	if len(refs) == 0 {
		return rows, nil
	}
	notes, err := scope.Hydrate(ctx, refs, noderead.HydrateOptions{
		Profile:    noderead.HydrateSummary,
		NoteFields: &noderead.NoteHydrateFields{NeedMetadata: true, NeedTypes: true, NeedTitleRole: true},
	})
	if err != nil {
		return rows, err
	}
	titles := make(map[string]string, len(notes))
	for _, note := range notes {
		titles[note.Ref.NotePath] = note.Title
	}
	out := append([]TableRow(nil), rows...)
	for i := range out {
		if out[i].Ref.Kind == ontology.NodeKindEmbedded {
			out[i].NoteTitle = titles[out[i].Ref.NotePath]
		}
	}
	return out, nil
}

// labelNoteGroups labels a page's groups of parent notes with those notes'
// titles. Every group on a page holds one of its rows.
func labelNoteGroups(groups []TableGroup, rows []TableRow) []TableGroup {
	titles := make(map[string]string, len(rows))
	for _, row := range rows {
		titles[row.Ref.NotePath] = row.NoteTitle
		if row.Ref.Kind != ontology.NodeKindEmbedded {
			titles[row.Ref.NotePath] = row.Title
		}
	}
	out := append([]TableGroup(nil), groups...)
	for i := range out {
		if out[i].Field == parentNoteField {
			out[i].Label = firstNonEmpty(titles[out[i].Value], out[i].Label)
		}
	}
	return out
}
