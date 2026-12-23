package ontology

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestDeclaredTypeAliases(t *testing.T) {
	root := t.TempDir()
	writeOntologySchema(t, root, `
type RawTranscript @node(paths: ["raw/**/*.md"], declaredTypes: ["raw-transcript"]) { date: String }
type EmailThread @node(paths: ["raw/**/*.md"], declaredTypes: ["email-thread", "mail"]) { date: String }
type ClientMail @node(paths: ["raw/client/*.md"], declaredTypes: ["mail"]) { date: String }
type LegacyMail @node(matches: ["tag:legacy"], declaredTypes: ["mail"]) { date: String }
type Decision @node(paths: ["decisions/*.md"]) { date: String }
`)
	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)

	for _, tc := range []struct {
		name, path, declared string
		tags                 []string
		resolved, code       string
		message              string
		ambiguous            []string
	}{
		{name: "alias picks its type among candidates", path: "raw/a.md", declared: "raw-transcript", resolved: "RawTranscript"},
		{name: "alias ignores case", path: "raw/a.md", declared: "Raw-Transcript", resolved: "RawTranscript"},
		{name: "canonical name", path: "raw/a.md", declared: "RawTranscript", resolved: "RawTranscript"},
		{name: "canonical name ignores case", path: "raw/a.md", declared: "rawtranscript", resolved: "RawTranscript"},
		{name: "type without aliases", path: "decisions/a.md", declared: "decision", resolved: "Decision"},
		{name: "punctuation is not normalized", path: "decisions/a.md", declared: "raw_transcript", resolved: "Decision",
			code: "unknown_declared_type", message: `note declares unknown type "raw_transcript"`},
		{name: "no implicit kebab-case", path: "raw/client/a.md", declared: "client-mail", resolved: "ClientMail",
			code: "unknown_declared_type", message: `note declares unknown type "client-mail"`},
		{name: "alias needs a selector match", path: "decisions/a.md", declared: "raw-transcript", resolved: "Decision",
			code: "declared_type_mismatch", message: `note "decisions/a.md" declares raw-transcript (accepted by RawTranscript) but selectors match Decision`},
		{name: "canonical name needs a selector match too", path: "decisions/a.md", declared: "RawTranscript", resolved: "Decision",
			code: "declared_type_mismatch", message: `note "decisions/a.md" declares RawTranscript but selectors match Decision`},
		{name: "alias with no selector match at all", path: "other/a.md", declared: "raw-transcript",
			code: "declared_type_mismatch", message: `note "other/a.md" declares raw-transcript (accepted by RawTranscript) but selectors match no type`},
		{name: "shared alias takes the only selected type", path: "raw/a.md", declared: "mail", resolved: "EmailThread"},
		{name: "shared alias takes the most specific type", path: "raw/client/a.md", declared: "mail", resolved: "ClientMail"},
		{name: "shared alias without a most specific type", path: "raw/a.md", declared: "mail", tags: []string{"legacy"},
			code: "type_ambiguous", message: `note "raw/a.md" declares "mail", which several matching types accept: EmailThread, LegacyMail`,
			ambiguous: []string{"EmailThread", "LegacyMail"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveNoteAssessment(&noteDoc{Path: tc.path, TypeName: tc.declared, Tags: tc.tags}, schema)
			require.NotNil(t, got)
			require.Equal(t, tc.resolved, got.ResolvedType)
			require.Equal(t, tc.declared, got.DeclaredType, "the authored spelling is kept")
			if tc.code == "" {
				require.Empty(t, got.Issues)
				return
			}
			require.Len(t, got.Issues, 1)
			require.Equal(t, tc.code, got.Issues[0].Code)
			require.Equal(t, tc.message, got.Issues[0].Message)
			require.Equal(t, tc.ambiguous, got.Issues[0].CandidateTypes)
		})
	}
}

func TestAddingDeclaredTypeAliasRefreshesIndexedAssessments(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	vault := obsidian.VaultDefinition{Path: root}
	writeOntologyTestConfig(t, root)
	writeOntologySchema(t, root, `type RawTranscript @node(matches: ["raw AND type:raw-transcript"]) { meeting: String }`)
	writeOntologyNote(t, root, "raw/a.md", "---\ntype: raw-transcript\nmeeting: Kickoff\n---\n")

	dbPath := filepath.Join(root, ".rhizome", "db.sqlite")
	require.NoError(t, os.MkdirAll(filepath.Dir(dbPath), 0o755))
	store, err := semdb.Open(dbPath)
	require.NoError(t, err)
	defer func() { _ = store.Close() }()
	sync := func() semdb.OntologyNoteAssessmentRow {
		_, err := syncPathsForTest(ctx, testkit.NoteMetadataIndexer(t), vault, &obsidian.Note{}, store, nil, nil, nil)
		require.NoError(t, err)
		row, ok, err := store.GetOntologyAssessmentByPath(ctx, "raw/a.md")
		require.NoError(t, err)
		require.True(t, ok)
		require.Equal(t, "raw-transcript", row.DeclaredType)
		require.Equal(t, "RawTranscript", row.ResolvedType)
		return row
	}

	_, err = testkit.NoteMetadataIndexer(t).EnsureIndexed(ctx, vault, &obsidian.Note{}, store)
	require.NoError(t, err)
	before := sync()
	require.True(t, before.HasIssues)
	require.Contains(t, before.AssessmentJSON, "unknown_declared_type")

	writeOntologySchema(t, root, `type RawTranscript @node(matches: ["raw AND type:raw-transcript"], declaredTypes: ["raw-transcript"]) { meeting: String }`)
	after := sync()
	require.False(t, after.HasIssues)
	require.NotContains(t, after.AssessmentJSON, "unknown_declared_type")
}
