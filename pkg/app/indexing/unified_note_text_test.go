package indexing

import (
	"encoding/json"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/ontology/query"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestTypedTextFindsMarkdownBeforeFirstHeading(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	root, def := touchParityVault(t)
	writeTouchParityNote(t, root, ".rhizome/ontology/schema.graphql", `
type Assertion @node(paths: ["notes/claims/*.md"]) {
  headline: String @field(source: "headline") @display(role: TITLE)
  status: String
}
type Reference @node(paths: ["notes/*.md"]) { title: String }
`)
	const claim = "notes/claims/pathonly.md"
	writeTouchParityNote(t, root, claim, `---
headline: Pilot project
status: active
---
The rollout reached two districts.

## Sources
Districts reported quarterly.
`)
	const second = "notes/claims/second.md"
	writeTouchParityNote(t, root, second, "---\ntitle: Observatory\n---\n## Sources\nA report.\n")
	const untitled = "notes/claims/filenameonly.md"
	writeTouchParityNote(t, root, untitled, "Standalone introduction.\n\n## Sources\nAnother report.\n")
	writeTouchParityNote(t, root, "notes/claims/object.md", "---\ntitle: {id: maponly}\n---\n## Sources\nReport.\n")
	writeTouchParityNote(t, root, "notes/Source.md", "# Pilot project\nPilot rollout.\n")
	idx := testkit.NoteMetadataIndexer(t)
	opts := UnifiedOptions{VaultPath: root, VaultDef: def, NoteMetadata: idx}
	require.NoError(t, runUnifiedCoreForTest(t, ctx, opts))

	store := openTouchParityStore(t, root)
	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)
	exec, err := query.BuildExecutableSchema(schema)
	require.NoError(t, err)
	formats, err := idx.FormatRuntime()
	require.NoError(t, err)
	deps := query.Deps{VaultDef: def, Store: store, NoteFormats: formats, NoteReader: &obsidian.Note{}}
	prepared, errs := query.Prepare(exec, `{
	  assertion(text: "pilot", first: 200) { path score }
	  intro: assertion(text: "rollout", first: 200) { path score }
	  together: assertion(text: "pilot rollout", filters: [{field: "status", op: eq, value: "active"}]) { path score }
	  filtered: assertion(text: "pilot", filters: [{field: "status", op: eq, value: "closed"}]) { path }
	  titleOnly: assertion(text: "observatory") { path score }
	  proseOnly: assertion(text: "standalone") { path score }
	  repeated: assertion(text: "districts") { path score }
	  section: assertion(text: "quarterly") { path score }
	  separate: assertion(text: "rollout quarterly") { path }
	  filename: assertion(text: "pathonly") { path }
	  fallback: assertion(text: "filenameonly") { path }
	  property: assertion(text: "active") { path }
	  object: assertion(text: "maponly") { path }
	  metadata: assertion(text: "doc section") { path }
	  introKind: assertion(text: "ontology note intro") { path }
	}`)
	require.Empty(t, errs)
	result := query.Execute(ctx, deps, schema, prepared)
	require.Empty(t, result.Errors)
	var coverage map[string]struct{ Status string }
	encoded, err := json.Marshal(result.Extensions["typedRoots"])
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(encoded, &coverage))
	for field, want := range map[string]string{
		"assertion": claim, "intro": claim, "together": claim,
		"titleOnly": second, "proseOnly": untitled, "repeated": claim, "section": claim,
	} {
		t.Run(field, func(t *testing.T) {
			require.Equal(t, "complete", coverage[field].Status)
			rows := result.Data[field].([]any)
			require.Len(t, rows, 1)
			row := rows[0].(map[string]any)
			require.Equal(t, want, row["path"])
			require.Positive(t, row["score"])
		})
	}
	for _, field := range []string{"filtered", "separate", "filename", "fallback", "property", "object", "metadata", "introKind"} {
		require.Empty(t, result.Data[field], field)
	}

	// The title is neither an embedded record nor a new unified search result.
	records, err := store.SearchRecordNodeIDsByText(ctx, "pilot", []string{"Assertion"}, 10)
	require.NoError(t, err)
	require.Empty(t, records)
	hits, err := store.SearchIntelFTS(ctx, "pilot", 10)
	require.NoError(t, err)
	require.Len(t, hits, 1)
	require.Equal(t, "notes/Source.md", hits[0].Path)
}

func TestTypedTextRefreshesMarkdownIntroduction(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	root, def := touchParityVault(t)
	const path = "notes/Source.md"
	writeTouchParityNote(t, root, path, "---\ntitle: Pilot\n---\nDeployment underway.\n## Sources\nReport.\n")
	opts := UnifiedOptions{VaultPath: root, VaultDef: def, NoteMetadata: testkit.NoteMetadataIndexer(t)}
	require.NoError(t, runUnifiedCoreForTest(t, ctx, opts))
	store := openTouchParityStore(t, root)
	check := func(words string, count int) {
		t.Helper()
		hits, err := store.SearchNotePathsByText(ctx, words, []string{"Decision"}, 10)
		require.NoError(t, err)
		require.Len(t, hits, count, words)
		if count == 1 {
			require.Equal(t, path, hits[0].Path)
		}
	}

	// Recreate the v33 index for unchanged source bytes. Only the heading was searchable.
	_, err := store.DB().ExecContext(ctx, `
		DELETE FROM intel_fts_rowid WHERE fts_rowid IN (SELECT rowid FROM intel_fts WHERE path = ? AND item_type <> 'doc_section');
		DELETE FROM intel_fts WHERE path = ? AND item_type <> 'doc_section';
		UPDATE ontology_schema_state SET materialization_version = 33`, path, path)
	require.NoError(t, err)
	check("pilot deployment", 0)
	check("report", 1)
	boot := opts
	boot.AutomaticBootCatchUp = true
	boot.SkipConfigPersistence = true
	require.NoError(t, runUnifiedCoreForTest(t, ctx, boot))
	check("pilot deployment", 1)

	writeTouchParityNote(t, root, path, "---\ntitle: Launch\n---\nRollout complete.\n## Sources\nReport.\n")
	require.NoError(t, runUnifiedCoreForTest(t, ctx, opts))
	check("pilot", 0)
	check("deployment", 0)
	check("launch rollout", 1)
	check("report", 1)

	writeTouchParityNote(t, root, path, "## Sources\nReport.\n")
	require.NoError(t, runUnifiedCoreForTest(t, ctx, opts))
	check("launch", 0)
	check("rollout", 0)
	check("report", 1)
}
