package noderead

import (
	"context"
	"errors"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

type typeDocReadStore struct {
	ReadStore
	countCalls         int
	countErr           error
	pathsByTypeCalls   int
	metadataByPathCall int
	flagByPathCalls    int
	allNodesCalls      int
	nodesByTypeCalls   int
}

func (s *typeDocReadStore) OntologyNoteTypeCounts(ctx context.Context, typeName, schemaHash string, version int) (int, int, bool, error) {
	s.countCalls++
	if s.countErr != nil {
		return 0, 0, false, s.countErr
	}
	return s.ReadStore.OntologyNoteTypeCounts(ctx, typeName, schemaHash, version)
}

func (s *typeDocReadStore) OntologyPathsByType(ctx context.Context, name string, limit int) ([]string, error) {
	s.pathsByTypeCalls++
	return s.ReadStore.OntologyPathsByType(ctx, name, limit)
}

func (s *typeDocReadStore) CurrentNoteMetadataRowsByPaths(ctx context.Context, paths []string) (map[string]semdb.NoteMetadataRow, error) {
	s.metadataByPathCall++
	return s.ReadStore.CurrentNoteMetadataRowsByPaths(ctx, paths)
}

func (s *typeDocReadStore) OntologyAssessmentFlagsByPaths(ctx context.Context, paths []string) (map[string]semdb.OntologyAssessmentFlags, error) {
	s.flagByPathCalls++
	return s.ReadStore.OntologyAssessmentFlagsByPaths(ctx, paths)
}

func (s *typeDocReadStore) AllOntologyNodes(ctx context.Context) ([]readmodel.NodeRow, error) {
	s.allNodesCalls++
	return s.ReadStore.AllOntologyNodes(ctx)
}

func (s *typeDocReadStore) OntologyNodesByType(ctx context.Context, name string) ([]readmodel.NodeRow, error) {
	s.nodesByTypeCalls++
	return s.ReadStore.OntologyNodesByType(ctx, name)
}

func TestScopeTypeDoc_UsesAggregateForCommittedConcreteNoteTypesAndFallsBackSafely(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	vault, store, schema := buildFixture(t, `
interface WorkItem { summary: String! }
type ProductSpec implements WorkItem @node(paths: ["specs/*.md"], keyField: "summary") {
  summary: String!
  stories: StoriesSection @contains(level: H2, heading: "Stories")
}
type TechnicalSpec implements WorkItem @node(paths: ["technical.md"]) { summary: String! }
type StoriesSection implements Section { stories: [Story!] @contains(level: H3) }
type Story implements WorkItem & Section @node(locator: EMBEDDED) { summary: String! @field }
`, "---\nsummary: Valid spec\n---\n# Valid\n\n## Stories\n\n### Story A\n^story-a\nsummary:: Story A\n")
	writeFixtureNote(t, vault.Path, "specs/broken.md", "# Missing summary\n")
	writeFixtureNote(t, vault.Path, "technical.md", "---\nsummary: Technical\n---\n# Technical\n")
	writeFixtureNote(t, vault.Path, "loose.md", "# Untyped note\n")
	_, err := ontologytest.Publish(ctx, testkit.NoteMetadataIndexer(t), vault, &obsidian.Note{}, store)
	require.NoError(t, err)

	// 1. Committed concrete note type hits aggregate count without loading instances.
	spy := &typeDocReadStore{ReadStore: store}
	scope := NewService(vault, &obsidian.Note{}, spy, schema).NewScope(ScopeOptions{})
	got, err := scope.TypeDoc(ctx, "ProductSpec")
	require.NoError(t, err)
	want, err := NewService(vault, &obsidian.Note{}, store, schema).NewScope(ScopeOptions{}).TypeInstances(ctx, TypeInstancesRequest{TypeName: "ProductSpec"})
	require.NoError(t, err)
	require.Equal(t, want.TypeDoc, got.TypeDoc)
	require.Equal(t, want.Count, got.Count)
	require.Equal(t, want.IssueCount, got.IssueCount)
	require.Equal(t, 2, got.Count)
	require.Equal(t, 1, got.IssueCount)
	require.Nil(t, got.Items)
	require.Equal(t, 1, spy.countCalls)
	require.Zero(t, spy.pathsByTypeCalls)
	require.Zero(t, spy.metadataByPathCall)
	require.Zero(t, spy.flagByPathCalls)
	require.Zero(t, spy.allNodesCalls)
	require.Zero(t, spy.nodesByTypeCalls)

	// 2. Non-concrete, interface, embedded, pseudo, internal, and unknown types fall back safely.
	for _, typeName := range []string{"WorkItem", "Story", "StoriesSection", ontology.TypeScopeAll, ontology.TypeScopeIssues, ontology.TypeScopeUntyped, ontoschema.FallbackNoteTypeName, "NoSuchType"} {
		t.Run("fallback/"+typeName, func(t *testing.T) {
			spy := &typeDocReadStore{ReadStore: store}
			got, err := NewService(vault, &obsidian.Note{}, spy, schema).NewScope(ScopeOptions{}).TypeDoc(ctx, typeName)
			want, wantErr := NewService(vault, &obsidian.Note{}, store, schema).NewScope(ScopeOptions{}).TypeInstances(ctx, TypeInstancesRequest{TypeName: typeName})
			if wantErr != nil {
				require.EqualError(t, err, wantErr.Error())
			} else {
				require.NoError(t, err)
				require.Equal(t, want.TypeDoc, got.TypeDoc)
				require.Equal(t, want.Count, got.Count)
				require.Equal(t, want.IssueCount, got.IssueCount)
				require.Nil(t, got.Items)
			}
			require.Zero(t, spy.countCalls)
		})
	}

	// 3. Staged overlay bypasses committed aggregate and reflects staged edits.
	overlay := &ReadOverlay{
		SourceFormat: "markdown",
		UpdatedContentByPath: map[string]string{
			"specs/broken.md": "---\nsummary: Fixed in session\n---\n# Fixed\n",
			"specs/added.md":  "---\nsummary: Added in session\n---\n# Added\n",
		},
	}
	overlaySpy := &typeDocReadStore{ReadStore: store}
	gotOverlay, err := NewService(vault, &obsidian.Note{}, overlaySpy, schema).NewScope(ScopeOptions{ReadOverlay: overlay}).TypeDoc(ctx, "ProductSpec")
	require.NoError(t, err)
	wantOverlay, err := NewService(vault, &obsidian.Note{}, store, schema).NewScope(ScopeOptions{ReadOverlay: overlay}).TypeInstances(ctx, TypeInstancesRequest{TypeName: "ProductSpec"})
	require.NoError(t, err)
	require.Equal(t, wantOverlay.Count, gotOverlay.Count)
	require.Equal(t, wantOverlay.IssueCount, gotOverlay.IssueCount)
	require.Equal(t, 3, gotOverlay.Count)
	require.Nil(t, gotOverlay.Items)
	require.Zero(t, overlaySpy.countCalls)

	// 4. Custom ExactNoteMetadataRows bypasses committed aggregate.
	exactSpy := &typeDocReadStore{ReadStore: store}
	exactSvc := NewService(vault, &obsidian.Note{}, exactSpy, schema)
	exactSvc.ExactNoteMetadataRows = store.CurrentNoteMetadataRowsByPaths
	gotExact, err := exactSvc.NewScope(ScopeOptions{}).TypeDoc(ctx, "ProductSpec")
	require.NoError(t, err)
	require.Equal(t, 2, gotExact.Count)
	require.Zero(t, exactSpy.countCalls)

	// 5. Store error and context cancellation propagate without fallback.
	boom := errors.New("aggregate read failed")
	errSpy := &typeDocReadStore{ReadStore: store, countErr: boom}
	_, err = NewService(vault, &obsidian.Note{}, errSpy, schema).NewScope(ScopeOptions{}).TypeDoc(ctx, "ProductSpec")
	require.ErrorIs(t, err, boom)
	require.Zero(t, errSpy.pathsByTypeCalls)

	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	cancelSpy := &typeDocReadStore{ReadStore: store}
	_, err = NewService(vault, &obsidian.Note{}, cancelSpy, schema).NewScope(ScopeOptions{}).TypeDoc(canceledCtx, "ProductSpec")
	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, cancelSpy.countCalls)

	// 6. Stale materialization version returns usable=false and falls back to TypeInstances (decoding assessments).
	state, err := store.GetOntologySchemaState(ctx)
	require.NoError(t, err)
	state.MaterializationVersion = 0
	require.NoError(t, store.UpsertOntologySchemaState(ctx, state))

	staleSpy := &typeDocReadStore{ReadStore: store}
	gotStale, err := NewService(vault, &obsidian.Note{}, staleSpy, schema).NewScope(ScopeOptions{}).TypeDoc(ctx, "ProductSpec")
	require.NoError(t, err)
	require.Equal(t, 2, gotStale.Count)
	require.Equal(t, 1, gotStale.IssueCount)
	require.Equal(t, 1, staleSpy.countCalls)
	require.Equal(t, 1, staleSpy.pathsByTypeCalls)
}
