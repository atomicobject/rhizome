package noderead

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

type embeddedLookupSpyStore struct {
	*semdb.Store
	byIDCalls      int
	byLocatorCalls int
	fieldRequests  [][]string
}

func (s *embeddedLookupSpyStore) OntologyNodesByIDs(ctx context.Context, ids []string) (map[string]readmodel.NodeRow, error) {
	s.byIDCalls++
	return s.Store.OntologyNodesByIDs(ctx, ids)
}

func (s *embeddedLookupSpyStore) OntologyNodesBySourceLocators(ctx context.Context, locators []string) (map[string]readmodel.NodeRow, error) {
	s.byLocatorCalls++
	return s.Store.OntologyNodesBySourceLocators(ctx, locators)
}

func (s *embeddedLookupSpyStore) OntologyNodeFieldValuesByNodeIDs(ctx context.Context, nodeIDs []string, fieldNames []string) ([]readmodel.FieldValueRow, error) {
	s.fieldRequests = append(s.fieldRequests, append([]string(nil), fieldNames...))
	return s.Store.OntologyNodeFieldValuesByNodeIDs(ctx, nodeIDs, fieldNames)
}

func TestEmbeddedCatalogHydrationSkipsRedundantLocatorLookupAndScopesFields(t *testing.T) {
	ctx := context.Background()
	st, err := semdb.Open(filepath.Join(t.TempDir(), "index.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = st.Close() })

	ref := ontology.NodeRef{
		NotePath: "meetings/m1.md",
		Kind:     ontology.NodeKindEmbedded,
		NodeID:   "emb-1",
		TypeName: "ActionItem",
		Fragment: "item-1",
	}
	locator := ontology.NodeSourceLocator(ref)
	require.NoError(t, st.ReplaceOntologySnapshot(ctx, semdb.OntologySnapshot{
		SchemaState: semdb.OntologySchemaState{Ready: true, MaterializationVersion: ontology.OntologyMaterializationVersion},
	}))
	require.NoError(t, st.ReplaceOntologyNodeReadModel(ctx, readmodel.NodeReadModel{
		FullReplace: true,
		Nodes: []readmodel.NodeRow{
			{NodeID: "emb-1", NotePath: "meetings/m1.md", NodeRefJSON: `{"NotePath":"meetings/m1.md","Kind":"EMBEDDED","NodeID":"emb-1","TypeName":"ActionItem","Fragment":"item-1"}`, NodeKind: string(ontology.NodeKindEmbedded), TypeName: "ActionItem", Title: "Do thing", SourceLocator: locator, Fragment: "item-1", UpdatedAt: 1},
			{NodeID: "note-1", NotePath: "tasks/t1.md", NodeRefJSON: `{"NotePath":"tasks/t1.md","Kind":"NOTE","TypeName":"Task"}`, NodeKind: string(ontology.NodeKindNote), TypeName: "Task", Title: "T1", SourceLocator: "tasks/t1.md", UpdatedAt: 1},
		},
		FieldValues: []readmodel.FieldValueRow{
			{NodeID: "note-1", NotePath: "tasks/t1.md", TypeName: "Task", FieldName: "owner", ValueText: "[[people/alice]]", ValueNorm: "[[people/alice]]"},
			{NodeID: "note-1", NotePath: "tasks/t1.md", TypeName: "Task", FieldName: "summary", ValueText: "Long text", ValueNorm: "long text"},
		},
	}))

	spy := &embeddedLookupSpyStore{Store: st}
	scope := NewService(obsidian.VaultDefinition{Name: "test"}, &obsidian.Note{}, spy, nil).NewScope(ScopeOptions{})

	records, err := scope.Hydrate(ctx, []ontology.NodeRef{ref}, HydrateOptions{Profile: HydrateSummary})
	require.NoError(t, err)
	require.Len(t, records, 1)
	require.Equal(t, 1, spy.byIDCalls)
	require.Zero(t, spy.byLocatorCalls, "already-matched NodeID should not trigger a duplicate source-locator query")

	spy.fieldRequests = nil
	noteRec := NodeRecord{Ref: ontology.NodeRef{NotePath: "tasks/t1.md", Kind: ontology.NodeKindNote}}
	fields, err := scope.IndexedRecordFieldValuesForFields(ctx, []NodeRecord{noteRec}, []string{"owner"})
	require.NoError(t, err)
	require.Equal(t, [][]string{{"owner"}}, spy.fieldRequests)
	require.Len(t, fields[RefIdentityKey(noteRec.Ref)], 1)
	require.Equal(t, "owner", fields[RefIdentityKey(noteRec.Ref)][0].FieldName)
}
