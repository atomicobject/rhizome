package ontology

import (
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
)

func recordSearchText(node *NodeProjection, row readmodel.NodeRow) (readmodel.RecordSearchText, bool) {
	text := readmodel.RecordSearchText{NodeID: row.NodeID, NotePath: row.NotePath}
	if node.Record != nil {
		text.Title = row.Title
		text.Body = recordSearchBody(node)
		return text, true
	}

	// Markdown doc sections start at the first heading. A headingless note
	// already has a whole-file section. Keep the introduction separate from
	// headings and exclude filename fallbacks and unrelated frontmatter.
	snapshot := node.Snapshot
	if node.Ref.Kind != NodeKindNote || IsFallbackNoteProjection(node) || snapshot == nil || len(snapshot.Sections) == 0 {
		return text, false
	}
	text.NoteIntroduction = true
	text.Title = firstNonEmpty(titleRoleValue(node), markdownsyntax.FrontmatterTitle(snapshot.Frontmatter))
	text.Body = strings.TrimSpace(snapshot.Content[snapshot.FrontmatterRange.End:snapshot.Sections[0].StartByte])
	return text, text.Title != "" || text.Body != ""
}

// recordSearchBody is a record's own lexical evidence: its bound scalar and
// enum values, then the unbound source text its semantic chunks embed
// (NodeBodyParts). Field names, ancestors, and siblings stay out, so a record
// matches only on values it owns.
func recordSearchBody(projection *NodeProjection) string {
	names := make([]string, 0, len(projection.Fields))
	for name := range projection.Fields {
		names = append(names, name)
	}
	sort.Strings(names)
	var lines []string
	for _, name := range names {
		if projection.Type == nil {
			break
		}
		if def := projection.Type.ByName[name]; def == nil || (def.Kind != ontoschema.FieldKindScalar && def.Kind != ontoschema.FieldKindEnum) {
			continue
		}
		lines = append(lines, projection.Fields[name].Values...)
	}
	// Record parts split only at the byte budget, so joining restores the text.
	lines = append(lines, strings.Join(NodeBodyParts(projection, 0), ""))
	return strings.TrimSpace(strings.Join(lines, "\n"))
}
