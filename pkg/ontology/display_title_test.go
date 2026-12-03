package ontology

import (
	"context"
	"strings"
	"testing"
	"time"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestDisplayTitlePreservesEmbeddingInputs(t *testing.T) {
	title := "Review the complete native desktop workflow " + strings.Repeat("and its keyboard shortcuts ", 5) + "before publishing"
	content := "- [ ] " + title + " #action-item\n  assignee:: Drew\n"
	snapshot, err := BuildDocumentSnapshot("meeting.md", content, time.Time{})
	require.NoError(t, err)
	spans := snapshot.SourceSpans
	require.Len(t, spans, 1)
	span := spans[0]
	require.Equal(t, strings.TrimSpace(title[:80]), span.Title)
	require.Equal(t, title, sourceSpanDisplayTitle(content, span))
	itemTitle, summary, detail := sourceSpanItemParts(content, span)
	require.Empty(t, itemTitle)
	require.Equal(t, strings.TrimSpace(title[:80]), summary)
	require.Empty(t, detail)
	require.Equal(t, content, span.Content)
	projection := &NodeProjection{Snapshot: snapshot, Ref: NodeRef{NotePath: "meeting.md", NodeID: span.ID, Kind: NodeKindEmbedded}}
	row, err := IntelOntologyNodeForProjection(nil, projection, nil, 1)
	require.NoError(t, err)
	require.Equal(t, span.Title, row.Title)
	require.Equal(t, title, row.DisplayLabel)
	require.Equal(t, title, nodeProjectionTitle(projection))
}

func TestDisplayTitlePreservesHeadingLabel(t *testing.T) {
	snapshot, err := BuildDocumentSnapshot("meeting.md", "### Validation story\n\nBody\n", time.Time{})
	require.NoError(t, err)
	require.Equal(t, "Validation story", sourceSpanDisplayTitle(snapshot.Content, snapshot.SourceSpans[0]))
}

func TestNoteWorkspaceTitleUsesTitleRoleValue(t *testing.T) {
	root := t.TempDir()
	writeOntologyTestConfig(t, root)
	writeOntologySchema(t, root, `type Claim @node(paths: ["claims/*.md"]) { headline: String @field(source: "headline") @display(role: TITLE) }`)
	writeOntologyNote(t, root, "claims/reminders-sent-day-before.md", "---\nheadline: Reminders go out the day before\n---\nBody.\n")
	writeOntologyNote(t, root, "claims/no-headline.md", "---\nheadline: \"  \"\n---\nBody.\n")
	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)

	for path, want := range map[string]string{
		"claims/reminders-sent-day-before.md": "Reminders go out the day before",
		// A blank title value falls back to the usual note title.
		"claims/no-headline.md": "no-headline",
	} {
		workspace, err := BuildNodeWorkspace(context.Background(), obsidian.VaultDefinition{Path: root}, &obsidian.Note{}, schema, NodeRef{NotePath: path, Kind: NodeKindNote})
		require.NoError(t, err)
		require.Equal(t, want, workspace.Node.Title, path)
	}
}
