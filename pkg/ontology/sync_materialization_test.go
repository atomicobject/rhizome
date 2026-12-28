package ontology

import (
	"context"
	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	codeanchorsqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
	"os"
	"path/filepath"
	"testing"
)

func TestRefreshRetypesVersion29GlobSelections(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	writeOntologyTestConfig(t, root)
	writeOntologySchema(t, root, `type PublicNote @node(matches: ["notes AND NOT notes/private/**/*.md"]) { name: String }`)
	writeOntologyNote(t, root, "notes/guide.md", "# Guide\n")
	const privatePath = "notes/private/draft.md"
	writeOntologyNote(t, root, privatePath, "# Draft\n")
	store, err := codeanchorsqlite.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	indexer := testkit.NoteMetadataIndexer(t)
	vault := obsidian.VaultDefinition{Path: root}
	_, err = ensureIndexedForTest(ctx, indexer, vault, &obsidian.Note{}, store)
	require.NoError(t, err)

	// v29 treated the negated glob as a literal path. Both notes had this type.
	publicType, found, err := store.GetOntologyTypeByPath(ctx, "notes/guide.md")
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "PublicNote", publicType.TypeName)
	publicType.NotePath = privatePath
	require.NoError(t, store.UpsertOntologyTypes(ctx, []codeanchorsqlite.OntologyNoteTypeRow{publicType}))
	state, err := store.GetOntologySchemaState(ctx)
	require.NoError(t, err)
	state.MaterializationVersion = 29
	require.NoError(t, store.UpsertOntologySchemaState(ctx, state))

	refresh, err := ensureIndexedForTest(ctx, indexer, vault, &obsidian.Note{}, store)
	require.NoError(t, err)
	after, _, err := store.GetOntologyTypeByPath(ctx, privatePath)
	require.NoError(t, err)
	require.NotEqual(t, "PublicNote", after.TypeName)
	require.True(t, refresh.Rebuilt, "all v29 assessments must be checked even when their stored rows agree")
	again, err := ensureIndexedForTest(ctx, indexer, vault, &obsidian.Note{}, store)
	require.NoError(t, err)
	require.False(t, again.Dirty)
}

func TestOntologyRejectsFutureMaterializationWithoutMutation(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	store, err := codeanchorsqlite.Open(filepath.Join(root, "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	want := codeanchorsqlite.OntologySchemaState{
		SchemaHash: "future-schema", NotesHash: "future-notes",
		MaterializationVersion: OntologyMaterializationVersion + 1,
		LoadedAt:               17, Ready: true, ErrorJSON: `[{"code":"future"}]`,
	}
	require.NoError(t, store.UpsertOntologySchemaState(ctx, want))
	_, err = SyncPublishedPaths(ctx, testkit.NoteMetadataIndexer(t), obsidian.VaultDefinition{Path: root}, failingNoteReader{}, store, nil, nil, nil)
	require.ErrorIs(t, err, ErrFutureOntologyMaterialization)
	require.ErrorContains(t, err, "upgrade Rhizome")
	got, stateErr := store.GetOntologySchemaState(ctx)
	require.NoError(t, stateErr)
	require.Equal(t, want, got)
}

func TestPublishedRuntimeWithStoreDoesNotTrustUncertifiedReadyState(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	writeOntologySchema(t, root, `
type Project @node(paths: ["notes/*.md"]) {
  name: String!
}
`)
	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)
	store, err := codeanchorsqlite.Open(filepath.Join(root, "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	require.NoError(t, store.UpsertOntologySchemaState(ctx, codeanchorsqlite.OntologySchemaState{
		SchemaHash:             schema.Hash,
		NotesHash:              "notes",
		MaterializationVersion: OntologyMaterializationVersion,
		LoadedAt:               1,
		Ready:                  true,
	}))

	runtime, err := PublishedRuntimeWithStore(ctx, testkit.NoteMetadataIndexer(t), obsidian.VaultDefinition{Path: root}, store)
	require.NoError(t, err)
	require.False(t, runtime.Ready)
	require.Nil(t, runtime.Schema)
}

func TestOntologyRebuildsIncompleteMaterialization(t *testing.T) {
	root := t.TempDir()
	writeOntologyTestConfig(t, root)
	writeOntologySchema(t, root, `
type ActionItem implements Section @node(locator: EMBEDDED) @source(shape: CHECKBOX_ITEM, marker: "#action-item", paths: ["notes/**/*.md"]) {
  done: Boolean! @field(sourceKind: CHECKBOX)
}
`)
	writeOntologyNote(t, root, "notes/pizza-party-2026.md", `# Pizza

- [ ] Order extra firewood #action-item
`)

	dbPath := filepath.Join(root, ".rhizome", "db.sqlite")
	require.NoError(t, os.MkdirAll(filepath.Dir(dbPath), 0o755))
	store, err := codeanchorsqlite.Open(dbPath)
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	vaultDef := obsidian.VaultDefinition{Path: root}
	_, err = testkit.NoteMetadataIndexer(t).EnsureIndexed(ctx, vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)
	noteState, err := store.GetNoteMetadataState(ctx)
	require.NoError(t, err)
	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)

	require.NoError(t, store.ReplaceOntologySnapshot(ctx, codeanchorsqlite.OntologySnapshot{
		SchemaState: codeanchorsqlite.OntologySchemaState{
			SchemaHash:             schema.Hash,
			NotesHash:              noteState.NotesHash,
			MaterializationVersion: OntologyMaterializationVersion,
			LoadedAt:               noteState.LoadedAt,
			Ready:                  true,
		},
	}))

	result, err := syncPublishedPathsForTest(ctx, testkit.NoteMetadataIndexer(t), vaultDef, &obsidian.Note{}, store, nil, nil, nil)
	require.NoError(t, err)
	require.True(t, result.Dirty)
	require.Equal(t, 1, result.Assessed)

	nodes, err := store.OntologyNodesByPaths(ctx, []string{"notes/pizza-party-2026.md"})
	require.NoError(t, err)
	var embeddedTypes []string
	for _, node := range nodes {
		if node.NodeKind == "EMBEDDED" {
			embeddedTypes = append(embeddedTypes, node.TypeName)
		}
	}
	require.Equal(t, []string{"ActionItem"}, embeddedTypes)
	states, err := store.OntologyNoteStatesByPaths(ctx, []string{"notes/pizza-party-2026.md"})
	require.NoError(t, err)
	require.NotEmpty(t, states["notes/pizza-party-2026.md"].InputFingerprint)
}

func TestEnsureIndexedRebuildsWhenOntologyNodesAreMissingButStateIsCurrent(t *testing.T) {
	root := t.TempDir()
	writeOntologyTestConfig(t, root)
	writeOntologySchema(t, root, `
type ActionItem implements Section @node(locator: EMBEDDED) @source(shape: CHECKBOX_ITEM, marker: "#action-item", paths: ["notes/**/*.md"]) {
  done: Boolean! @field(sourceKind: CHECKBOX)
}
`)
	writeOntologyNote(t, root, "notes/pizza-party-2026.md", `# Pizza

- [ ] Order extra firewood #action-item
`)

	dbPath := filepath.Join(root, ".rhizome", "db.sqlite")
	require.NoError(t, os.MkdirAll(filepath.Dir(dbPath), 0o755))
	store, err := codeanchorsqlite.Open(dbPath)
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	vaultDef := obsidian.VaultDefinition{Path: root}
	_, err = testkit.NoteMetadataIndexer(t).EnsureIndexed(ctx, vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)
	first, err := ensureIndexedForTest(ctx, testkit.NoteMetadataIndexer(t), vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)
	require.True(t, first.Dirty)

	states, err := store.OntologyNoteStatesByPaths(ctx, []string{"notes/pizza-party-2026.md"})
	require.NoError(t, err)
	require.NotEmpty(t, states["notes/pizza-party-2026.md"].InputFingerprint)
	require.NoError(t, store.ReplaceOntologyNodeReadModel(ctx, readmodel.NodeReadModel{
		NotePaths: []string{"notes/pizza-party-2026.md"},
	}))

	result, err := ensureIndexedForTest(ctx, testkit.NoteMetadataIndexer(t), vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)
	require.True(t, result.Dirty)
	nodes, err := store.OntologyNodesByPaths(ctx, []string{"notes/pizza-party-2026.md"})
	require.NoError(t, err)
	var embeddedTypes []string
	for _, node := range nodes {
		if node.NodeKind == "EMBEDDED" {
			embeddedTypes = append(embeddedTypes, node.TypeName)
		}
	}
	require.Equal(t, []string{"ActionItem"}, embeddedTypes)
}

func TestEnsureIndexedRebuildsWhenOntologyNodeFieldRowsAreMissingButStateIsCurrent(t *testing.T) {
	root := t.TempDir()
	writeOntologyTestConfig(t, root)
	writeOntologySchema(t, root, `
type ActionItem implements Section @node(locator: EMBEDDED) @source(shape: CHECKBOX_ITEM, marker: "#action-item", paths: ["notes/**/*.md"]) {
  done: Boolean! @field(sourceKind: CHECKBOX)
}
`)
	writeOntologyNote(t, root, "notes/pizza-party-2026.md", `# Pizza

- [ ] Order extra firewood #action-item
`)

	dbPath := filepath.Join(root, ".rhizome", "db.sqlite")
	require.NoError(t, os.MkdirAll(filepath.Dir(dbPath), 0o755))
	store, err := codeanchorsqlite.Open(dbPath)
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	ctx := context.Background()
	vaultDef := obsidian.VaultDefinition{Path: root}
	_, err = testkit.NoteMetadataIndexer(t).EnsureIndexed(ctx, vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)
	first, err := ensureIndexedForTest(ctx, testkit.NoteMetadataIndexer(t), vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)
	require.True(t, first.Dirty)

	nodes, err := store.OntologyNodesByPaths(ctx, []string{"notes/pizza-party-2026.md"})
	require.NoError(t, err)
	require.NotEmpty(t, nodes)
	nodeIDs := make([]string, 0, len(nodes))
	for _, node := range nodes {
		nodeIDs = append(nodeIDs, node.NodeID)
	}
	fields, err := store.OntologyNodeFieldValuesByNodeIDs(ctx, nodeIDs, nil)
	require.NoError(t, err)
	require.NotEmpty(t, fields)

	require.NoError(t, store.ReplaceOntologyNodeReadModel(ctx, readmodel.NodeReadModel{
		NotePaths: []string{"notes/pizza-party-2026.md"},
		Nodes:     nodes,
	}))
	fields, err = store.OntologyNodeFieldValuesByNodeIDs(ctx, nodeIDs, nil)
	require.NoError(t, err)
	require.Empty(t, fields)

	result, err := ensureIndexedForTest(ctx, testkit.NoteMetadataIndexer(t), vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)
	require.True(t, result.Dirty)
	fields, err = store.OntologyNodeFieldValuesByNodeIDs(ctx, nodeIDs, nil)
	require.NoError(t, err)
	require.NotEmpty(t, fields)
}

func TestRefreshRestoresVersion44RecordStringsAndTracksWhitespaceEdits(t *testing.T) {
	const path = "model/services.yaml"
	f := newRecordInvalidationFixture(t, `type Host @node(default:true) { status:String }
type Service @node(locator:EMBEDDED) @source(shape:RECORD,paths:["model/*.yaml"],select:"services",key:{field:"id"},title:["id"],space:"test",logicalKind:"service") {
  status: String @field(path:"status")
}`, map[string]string{path: `services: [{id: a, status: " Ready "}]`})
	ctx := t.Context()
	check := func(want string) {
		t.Helper()
		var text, norm string
		err := f.store.DB().QueryRowContext(ctx, `SELECT value_text, value_norm FROM ontology_node_field_values WHERE note_path = ? AND field_name = 'status'`, path).Scan(&text, &norm)
		require.NoError(t, err)
		require.Equal(t, want, text)
		require.Equal(t, "ready", norm)
	}

	_, err := f.store.DB().ExecContext(ctx, `UPDATE ontology_node_field_values SET value_text = trim(value_text) WHERE field_name = 'status'`)
	require.NoError(t, err)
	state, err := f.store.GetOntologySchemaState(ctx)
	require.NoError(t, err)
	state.MaterializationVersion = 44
	require.NoError(t, f.store.UpsertOntologySchemaState(ctx, state))
	check("Ready")
	require.True(t, f.sync(t, nil, nil).Rebuilt)
	check(" Ready ")
	require.False(t, f.sync(t, nil, nil).Dirty)

	f.write(t, path, `services: [{id: a, status: "Ready  "}]`)
	require.False(t, f.sync(t, []string{path}, nil).Rebuilt)
	check("Ready  ")
}

func TestRefreshClearsVersion45IndentedSectionFieldIssues(t *testing.T) {
	const path = "notes/report.md"
	root := t.TempDir()
	writeOntologyTestConfig(t, root)
	writeOntologySchema(t, root, `
type Details implements Section {
  owner: String! @field
}
type Report @node(paths: ["notes/*.md"]) {
  details: Details @contains(level: H2, heading: "Details")
}
`)
	writeOntologyNote(t, root, path, "# Report\n\n## Details\n- Item\n\t[state:: open]\n\towner:: Sam\n")

	dbPath := filepath.Join(root, ".rhizome", "db.sqlite")
	require.NoError(t, os.MkdirAll(filepath.Dir(dbPath), 0o755))
	store, err := codeanchorsqlite.Open(dbPath)
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	ctx := t.Context()
	vaultDef := obsidian.VaultDefinition{Path: root}
	_, err = testkit.NoteMetadataIndexer(t).EnsureIndexed(ctx, vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)
	_, err = ensureIndexedForTest(ctx, testkit.NoteMetadataIndexer(t), vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)

	assessments, err := store.OntologyAssessmentsByPaths(ctx, []string{path})
	require.NoError(t, err)
	row := assessments[path]
	require.False(t, row.HasIssues)
	assessment, err := AssessmentFromJSON(row.AssessmentJSON)
	require.NoError(t, err)
	require.Empty(t, assessment.Issues)

	// Simulate a stale v45 assessment that missed the indented owner field.
	assessment.Issues = append(assessment.Issues, ValidationIssue{
		Code:      "missing_required_field",
		NotePath:  path,
		TypeName:  "Report",
		FieldName: "details.owner",
	})
	setAssessmentRow(&row, *assessment)
	_, err = store.DB().ExecContext(ctx, `UPDATE ontology_note_assessments SET has_issues = 1, assessment_json = ? WHERE note_path = ?`, row.AssessmentJSON, path)
	require.NoError(t, err)
	state, err := store.GetOntologySchemaState(ctx)
	require.NoError(t, err)
	state.MaterializationVersion = 45
	require.NoError(t, store.UpsertOntologySchemaState(ctx, state))

	result, err := ensureIndexedForTest(ctx, testkit.NoteMetadataIndexer(t), vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)
	require.True(t, result.Rebuilt)
	assessments, err = store.OntologyAssessmentsByPaths(ctx, []string{path})
	require.NoError(t, err)
	row = assessments[path]
	require.False(t, row.HasIssues)
	assessment, err = AssessmentFromJSON(row.AssessmentJSON)
	require.NoError(t, err)
	require.Empty(t, assessment.Issues)
}
