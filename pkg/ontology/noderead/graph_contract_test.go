package noderead

import (
	"context"
	"fmt"
	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/testutil/sqlitefixture"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
	"path/filepath"
	"testing"
)

func TestScopeGraphMergesOntologyEmbeddedAndUntypedEdges(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	storyRef := ontology.NodeRef{NotePath: "docs/spec.md", Kind: ontology.NodeKindEmbedded, TypeName: "UserStory", NodeID: "story-a", Fragment: "^story-a"}
	criteriaSectionRef := ontology.NodeRef{NotePath: "docs/spec.md", Kind: ontology.NodeKindSection, TypeName: "AcceptanceCriteriaSection", NodeID: "criteria-section", Fragment: "Acceptance Criteria"}
	criterionRef := ontology.NodeRef{NotePath: "docs/spec.md", Kind: ontology.NodeKindEmbedded, TypeName: "AcceptanceCriterion", NodeID: "criterion-a", Fragment: "^criterion-a"}
	specRef := ontology.NodeRef{NotePath: "docs/spec.md", Kind: ontology.NodeKindNote, TypeName: "TechnicalSpec"}
	storyRefJSON := mustNodeRefJSON(t, storyRef)
	criteriaSectionRefJSON := mustNodeRefJSON(t, criteriaSectionRef)
	criterionRefJSON := mustNodeRefJSON(t, criterionRef)
	specRefJSON := mustNodeRefJSON(t, specRef)
	require.NoError(t, store.ReplaceOntologySnapshot(ctx, semdb.OntologySnapshot{
		Edges: []semdb.OntologyEdgeRow{
			{SrcPath: "docs/effort.md", RelationName: "frozenSpecs", DstPath: "docs/spec.md", DstType: "TechnicalSpec", Provenance: "field", Structural: true},
			{SrcPath: "docs/effort.md", RelationName: "frozenStories", DstPath: "docs/spec.md", DstNodeID: ontology.OntologyNodeID(storyRef), DstType: "UserStory", Provenance: "field", Structural: true},
			{SrcPath: "docs/spec.md", SrcNodeID: "story-a", RelationName: "owner", DstPath: "docs/person.md", DstType: "ReferenceDoc", Provenance: "field", Structural: true},
		},
		SchemaState: semdb.OntologySchemaState{SchemaHash: "schema", NotesHash: "n1", LoadedAt: 1, Ready: true},
	}))
	require.NoError(t, store.ReplaceOntologyNodes(ctx, []string{"docs/spec.md"}, []readmodel.NodeRow{
		{NodeID: ontology.OntologyNodeID(specRef), NotePath: "docs/spec.md", NodeRefJSON: specRefJSON, NodeKind: string(ontology.NodeKindNote), TypeName: "TechnicalSpec", DisplayLabel: "Spec", SourceLocator: "docs/spec.md", LocatorStatus: string(ontology.NodeLocatorLinkable), UpdatedAt: 1},
		{NodeID: ontology.OntologyNodeID(storyRef), NotePath: "docs/spec.md", NodeRefJSON: storyRefJSON, NodeKind: string(ontology.NodeKindEmbedded), TypeName: "UserStory", ParentNodeID: ontology.OntologyNodeID(specRef), DisplayLabel: "Story A", SourceLocator: "docs/spec.md#Story A", Fragment: "Story A", BlockID: "story-a", LocatorStatus: string(ontology.NodeLocatorLinkable), UpdatedAt: 1},
		{NodeID: ontology.OntologyNodeID(criteriaSectionRef), NotePath: "docs/spec.md", NodeRefJSON: criteriaSectionRefJSON, NodeKind: string(ontology.NodeKindSection), TypeName: "AcceptanceCriteriaSection", ParentNodeID: ontology.OntologyNodeID(storyRef), DisplayLabel: "Acceptance Criteria", SourceLocator: "docs/spec.md#Acceptance Criteria", Fragment: "Acceptance Criteria", LocatorStatus: string(ontology.NodeLocatorLinkable), UpdatedAt: 1},
		{NodeID: ontology.OntologyNodeID(criterionRef), NotePath: "docs/spec.md", NodeRefJSON: criterionRefJSON, NodeKind: string(ontology.NodeKindEmbedded), TypeName: "AcceptanceCriterion", ParentNodeID: ontology.OntologyNodeID(criteriaSectionRef), DisplayLabel: "Criterion A", SourceLocator: "docs/spec.md#^criterion-a", Fragment: "^criterion-a", BlockID: "criterion-a", LocatorStatus: string(ontology.NodeLocatorLinkable), UpdatedAt: 1},
	}))
	require.NoError(t, store.ReplaceGraphDocEdgesForPath(ctx, "docs/untyped.md", semdb.GraphDocEdgeKindWikilink, []string{"docs/spec.md"}))
	require.NoError(t, store.ReplaceGraphDocEdgesForPath(ctx, "docs/effort.md", semdb.GraphDocEdgeKindWikilink, []string{"docs/spec.md"}))

	scope := NewService(obsidian.VaultDefinition{Path: root}, nil, store, nil).NewScope(ScopeOptions{})
	graph, err := scope.Graph(ctx, GraphRequest{
		Sources:     []ontology.NodeRef{{NotePath: "docs/spec.md", Kind: ontology.NodeKindNote}, {NotePath: "docs/effort.md", Kind: ontology.NodeKindNote}, {NotePath: "docs/untyped.md", Kind: ontology.NodeKindNote}},
		Profile:     GraphProfileNotesOnly,
		Diagnostics: true,
	})
	require.NoError(t, err)
	storyEndpoint := "embedded:" + ontology.OntologyNodeID(storyRef)
	criterionEndpoint := "embedded:" + ontology.OntologyNodeID(criterionRef)
	require.Contains(t, graphEndpointIDs(graph.Nodes), "embedded:"+ontology.OntologyNodeID(storyRef))
	require.Contains(t, graphEndpointIDs(graph.Nodes), criterionEndpoint)
	require.Contains(t, graphEndpointIDs(graph.Nodes), "note:docs/untyped.md")
	require.Contains(t, graphEdgeKinds(graph.Edges), "embeds")
	require.Contains(t, graphEdgePairKinds(graph.Edges), storyEndpoint+"|"+criterionEndpoint+"|embeds")
	require.NotContains(t, graphEdgePairKinds(graph.Edges), "note:docs/spec.md|"+criterionEndpoint+"|embeds")
	require.Contains(t, graphEdgeRelationNames(graph.Edges), "frozenStories")
	require.Contains(t, graphEdgeRelationNames(graph.Edges), "frozenSpecs")
	require.Contains(t, graphEdgeRelationNames(graph.Edges), "owner")
	require.Contains(t, graphEdgePairKinds(graph.Edges), "embedded:"+ontology.OntologyNodeID(storyRef)+"|note:docs/person.md|ontology")
	require.NotContains(t, graphEdgePairKinds(graph.Edges), "note:docs/effort.md|note:docs/spec.md|wikilink")
	require.Contains(t, graphEdgePairKinds(graph.Edges), "note:docs/untyped.md|note:docs/spec.md|wikilink")
	require.Equal(t, "docs/spec.md#^story-a", graphEndpointByID(graph.Nodes, "embedded:"+ontology.OntologyNodeID(storyRef)).SourceLocator)
	require.NotNil(t, graph.Diagnostics)
	require.NotEmpty(t, graph.Diagnostics.Nodes)
	require.NotEmpty(t, graph.Diagnostics.Edges)
	require.NotEmpty(t, graph.Diagnostics.Dedupe)
}

func TestScopeGraphFactsCarriesTypedEmbeddedAndDocEdgeMetadata(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	storyRef := ontology.NodeRef{NotePath: "docs/spec.md", Kind: ontology.NodeKindEmbedded, TypeName: "UserStory", NodeID: "story-a", Fragment: "^story-a"}
	specRef := ontology.NodeRef{NotePath: "docs/spec.md", Kind: ontology.NodeKindNote, TypeName: "TechnicalSpec"}
	require.NoError(t, store.ReplaceOntologySnapshot(ctx, semdb.OntologySnapshot{
		Edges: []semdb.OntologyEdgeRow{
			{SrcPath: "docs/effort.md", RelationName: "frozenStories", DstPath: "docs/spec.md", DstNodeID: "story-a", DstType: "UserStory", Provenance: "field", Structural: true},
		},
		SchemaState: semdb.OntologySchemaState{SchemaHash: "schema", NotesHash: "n1", LoadedAt: 1, Ready: true},
	}))
	require.NoError(t, store.ReplaceOntologyNodes(ctx, []string{"docs/spec.md"}, []readmodel.NodeRow{
		{NodeID: ontology.OntologyNodeID(specRef), NotePath: "docs/spec.md", NodeRefJSON: mustNodeRefJSON(t, specRef), NodeKind: string(ontology.NodeKindNote), TypeName: "TechnicalSpec", DisplayLabel: "Spec", SourceLocator: "docs/spec.md", LocatorStatus: string(ontology.NodeLocatorLinkable), UpdatedAt: 1},
		{NodeID: ontology.OntologyNodeID(storyRef), NotePath: "docs/spec.md", NodeRefJSON: mustNodeRefJSON(t, storyRef), NodeKind: string(ontology.NodeKindEmbedded), TypeName: "UserStory", ParentNodeID: ontology.OntologyNodeID(specRef), DisplayLabel: "Story A", SourceLocator: "docs/spec.md#^story-a", BlockID: "story-a", LocatorStatus: string(ontology.NodeLocatorLinkable), UpdatedAt: 1},
	}))
	require.NoError(t, store.ReplaceGraphDocEdgesForPath(ctx, "docs/untyped.md", semdb.GraphDocEdgeKindWikilink, []string{"docs/spec.md"}))

	scope := NewService(obsidian.VaultDefinition{Path: root}, nil, store, nil).NewScope(ScopeOptions{})
	facts, err := scope.GraphFacts(ctx, GraphFactsRequest{
		Paths:           []string{"docs/effort.md", "docs/spec.md", "docs/untyped.md"},
		IncludeOntology: true,
		IncludeDocLinks: true,
		IncludeEmbedded: true,
	})
	require.NoError(t, err)

	storyEndpoint := "embedded:" + ontology.OntologyNodeID(storyRef)
	require.Contains(t, graphFactPairKinds(facts.Edges), "note:docs/effort.md|"+storyEndpoint+"|ontology")
	require.Contains(t, graphFactPairKinds(facts.Edges), "note:docs/spec.md|"+storyEndpoint+"|embeds")
	require.Contains(t, graphFactPairKinds(facts.Edges), "note:docs/untyped.md|note:docs/spec.md|wikilink")
	frozen := graphFactByPairKind(facts.Edges, "note:docs/effort.md", storyEndpoint, "ontology")
	require.Equal(t, "frozenStories", frozen.RelationName)
	require.Equal(t, ontology.NodeKindEmbedded, frozen.TargetRef.Kind)
	require.Equal(t, "docs/spec.md#^story-a", frozen.TargetLocator)
	require.Equal(t, 1.0, frozen.Confidence)
}

func TestScopeGraphDoesNotLetEmbeddedRowsOverwriteNoteEndpoint(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	embeddedRef := ontology.NodeRef{NotePath: "docs/spec.md", Kind: ontology.NodeKindEmbedded, TypeName: "UserStory", NodeID: "aaa-story", Fragment: "^story-a"}
	noteRef := ontology.NodeRef{NotePath: "docs/spec.md", Kind: ontology.NodeKindNote, TypeName: "TechnicalSpec"}
	require.NoError(t, store.ReplaceOntologySnapshot(ctx, semdb.OntologySnapshot{
		SchemaState: semdb.OntologySchemaState{SchemaHash: "schema", NotesHash: "n1", LoadedAt: 1, Ready: true},
	}))
	require.NoError(t, store.ReplaceOntologyNodes(ctx, []string{"docs/spec.md"}, []readmodel.NodeRow{
		{
			NodeID:        "aaa-embedded",
			NotePath:      "docs/spec.md",
			NodeRefJSON:   mustNodeRefJSON(t, embeddedRef),
			NodeKind:      string(ontology.NodeKindEmbedded),
			TypeName:      "UserStory",
			ParentNodeID:  "zzz-note",
			DisplayLabel:  "Story A",
			SourceLocator: "docs/spec.md#^story-a",
			BlockID:       "story-a",
			LocatorStatus: string(ontology.NodeLocatorLinkable),
			UpdatedAt:     1,
		},
		{
			NodeID:        "zzz-note",
			NotePath:      "docs/spec.md",
			NodeRefJSON:   mustNodeRefJSON(t, noteRef),
			NodeKind:      string(ontology.NodeKindNote),
			TypeName:      "TechnicalSpec",
			DisplayLabel:  "Spec",
			SourceLocator: "docs/spec.md",
			LocatorStatus: string(ontology.NodeLocatorLinkable),
			UpdatedAt:     1,
		},
	}))

	scope := NewService(obsidian.VaultDefinition{Path: root}, nil, store, nil).NewScope(ScopeOptions{})
	graph, err := scope.Graph(ctx, GraphRequest{
		Sources: []ontology.NodeRef{{NotePath: "docs/spec.md", Kind: ontology.NodeKindNote}},
		Profile: GraphProfileNotesOnly,
	})
	require.NoError(t, err)

	note := graphEndpointByID(graph.Nodes, "note:docs/spec.md")
	require.Equal(t, "TechnicalSpec", note.TypeName)
	require.Equal(t, "zzz-note", note.NodeID)
	require.Equal(t, ontology.NodeKindNote, note.Ref.Kind)
	require.Equal(t, "docs/spec.md", note.SourceLocator)
}

func TestScopeGraphEmbeddedSourceIsEndpointScoped(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	storyRef := ontology.NodeRef{NotePath: "docs/spec.md", Kind: ontology.NodeKindEmbedded, TypeName: "UserStory", NodeID: "story-a", Fragment: "^story-a"}
	specRef := ontology.NodeRef{NotePath: "docs/spec.md", Kind: ontology.NodeKindNote, TypeName: "TechnicalSpec"}
	require.NoError(t, store.ReplaceOntologySnapshot(ctx, semdb.OntologySnapshot{
		Edges: []semdb.OntologyEdgeRow{
			{SrcPath: "docs/spec.md", RelationName: "related", DstPath: "docs/whole-note.md", DstType: "ReferenceDoc", Provenance: "field", Structural: true},
			{SrcPath: "docs/spec.md", SrcNodeID: "story-a", RelationName: "owner", DstPath: "docs/person.md", DstType: "ReferenceDoc", Provenance: "field", Structural: true},
		},
		SchemaState: semdb.OntologySchemaState{SchemaHash: "schema", NotesHash: "n1", LoadedAt: 1, Ready: true},
	}))
	require.NoError(t, store.ReplaceOntologyNodes(ctx, []string{"docs/spec.md"}, []readmodel.NodeRow{
		{NodeID: ontology.OntologyNodeID(specRef), NotePath: "docs/spec.md", NodeRefJSON: mustNodeRefJSON(t, specRef), NodeKind: string(ontology.NodeKindNote), TypeName: "TechnicalSpec", DisplayLabel: "Spec", SourceLocator: "docs/spec.md", LocatorStatus: string(ontology.NodeLocatorLinkable), UpdatedAt: 1},
		{NodeID: ontology.OntologyNodeID(storyRef), NotePath: "docs/spec.md", NodeRefJSON: mustNodeRefJSON(t, storyRef), NodeKind: string(ontology.NodeKindEmbedded), TypeName: "UserStory", ParentNodeID: ontology.OntologyNodeID(specRef), DisplayLabel: "Story A", SourceLocator: "docs/spec.md#^story-a", BlockID: "story-a", LocatorStatus: string(ontology.NodeLocatorLinkable), UpdatedAt: 1},
	}))
	require.NoError(t, store.ReplaceGraphDocEdgesForPath(ctx, "docs/spec.md", semdb.GraphDocEdgeKindWikilink, []string{"docs/parent-link.md"}))

	scope := NewService(obsidian.VaultDefinition{Path: root}, nil, store, nil).NewScope(ScopeOptions{})
	graph, err := scope.Graph(ctx, GraphRequest{
		Sources: []ontology.NodeRef{storyRef},
		Profile: GraphProfileCodeAware,
	})
	require.NoError(t, err)

	pairs := graphEdgePairKinds(graph.Edges)
	storyEndpoint := "embedded:" + ontology.OntologyNodeID(storyRef)
	require.Contains(t, pairs, storyEndpoint+"|note:docs/person.md|ontology")
	require.Contains(t, pairs, "note:docs/spec.md|"+storyEndpoint+"|embeds")
	require.NotContains(t, pairs, "note:docs/spec.md|note:docs/whole-note.md|ontology")
	require.NotContains(t, pairs, "note:docs/spec.md|note:docs/parent-link.md|wikilink")
}

func TestScopeGraphStructuredRecordEndpointsHydrateRemoteTargets(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	svcARef := ontology.NodeRef{NotePath: "model/services.yaml", Kind: ontology.NodeKindEmbedded, TypeName: "Service", NodeID: "record-v1-svca", Fragment: "record:v1:svca", Structural: "svca"}
	svcBRef := ontology.NodeRef{NotePath: "model/services.yaml", Kind: ontology.NodeKindEmbedded, TypeName: "Service", NodeID: "record-v1-svcb", Fragment: "record:v1:svcb", Structural: "svcb"}
	colRef := ontology.NodeRef{NotePath: "model/collections.yaml", Kind: ontology.NodeKindEmbedded, TypeName: "Collection", NodeID: "record-v1-col1", Fragment: "record:v1:col1", Structural: "col1"}
	svcAID := ontology.OntologyNodeID(svcARef)
	svcBID := ontology.OntologyNodeID(svcBRef)
	colID := ontology.OntologyNodeID(colRef)

	require.NoError(t, store.ReplaceOntologySnapshot(ctx, semdb.OntologySnapshot{
		Edges: []semdb.OntologyEdgeRow{
			{SrcPath: "model/services.yaml", SrcNodeID: svcARef.NodeID, RelationName: "calls", DstPath: "model/services.yaml", DstNodeID: svcBRef.NodeID, DstType: "Service", Provenance: "field", Structural: true},
			{SrcPath: "model/services.yaml", SrcNodeID: svcARef.NodeID, RelationName: "owns", DstPath: "model/collections.yaml", DstNodeID: colRef.NodeID, DstType: "Collection", Provenance: "field", Structural: true},
			{SrcPath: "model/services.yaml", SrcNodeID: svcARef.NodeID, RelationName: "evidence", DstPath: "docs/evidence.md", DstType: "Evidence", Provenance: "field", Structural: true},
			{SrcPath: "model/services.yaml", SrcNodeID: svcBRef.NodeID, RelationName: "unrelated", DstPath: "docs/other.md", DstType: "Evidence", Provenance: "field", Structural: true},
		},
		SchemaState: semdb.OntologySchemaState{SchemaHash: "schema", NotesHash: "n1", LoadedAt: 1, Ready: true},
	}))
	require.NoError(t, store.ReplaceOntologyNodes(ctx, []string{"model/services.yaml", "model/collections.yaml"}, []readmodel.NodeRow{
		{NodeID: svcAID, NotePath: "model/services.yaml", NodeRefJSON: mustNodeRefJSON(t, svcARef), NodeKind: string(ontology.NodeKindEmbedded), TypeName: "Service", Title: "Service A", DisplayLabel: "Service A", SourceLocator: "model/services.yaml#record:v1:svca", Fragment: "record:v1:svca", StructuralFingerprint: "svca", LocatorStatus: string(ontology.NodeLocatorLinkable), UpdatedAt: 1},
		{NodeID: svcBID, NotePath: "model/services.yaml", NodeRefJSON: mustNodeRefJSON(t, svcBRef), NodeKind: string(ontology.NodeKindEmbedded), TypeName: "Service", Title: "Service B", DisplayLabel: "Service B", SourceLocator: "model/services.yaml#record:v1:svcb", Fragment: "record:v1:svcb", StructuralFingerprint: "svcb", LocatorStatus: string(ontology.NodeLocatorLinkable), UpdatedAt: 1},
		{NodeID: colID, NotePath: "model/collections.yaml", NodeRefJSON: mustNodeRefJSON(t, colRef), NodeKind: string(ontology.NodeKindEmbedded), TypeName: "Collection", Title: "Orders", DisplayLabel: "Orders", SourceLocator: "model/collections.yaml#record:v1:col1", Fragment: "record:v1:col1", StructuralFingerprint: "col1", LocatorStatus: string(ontology.NodeLocatorLinkable), UpdatedAt: 1},
	}))
	require.NoError(t, store.ReplaceGraphDocEdgesForPath(ctx, "model/services.yaml", semdb.GraphDocEdgeKindWikilink, []string{"docs/host-noise.md"}))

	for _, tc := range []struct {
		name   string
		source ontology.NodeRef
	}{
		{name: "full record ref with structural fingerprint", source: svcARef},
		{name: "fragment-only record ref", source: ontology.NodeRef{NotePath: "model/services.yaml", Kind: ontology.NodeKindEmbedded, Fragment: "record:v1:svca"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scope := NewService(obsidian.VaultDefinition{Path: root}, nil, store, nil).NewScope(ScopeOptions{})
			graph, err := scope.Graph(ctx, GraphRequest{
				Sources: []ontology.NodeRef{tc.source},
				Profile: GraphProfileOntologyNative,
			})
			require.NoError(t, err)

			aEp := "embedded:" + svcAID
			bEp := "embedded:" + svcBID
			cEp := "embedded:" + colID
			pairs := graphEdgePairKinds(graph.Edges)
			require.Contains(t, pairs, aEp+"|"+bEp+"|ontology")
			require.Contains(t, pairs, aEp+"|"+cEp+"|ontology")
			require.Contains(t, pairs, aEp+"|note:docs/evidence.md|ontology")
			require.Contains(t, pairs, "note:model/services.yaml|"+aEp+"|embeds")
			require.NotContains(t, pairs, bEp+"|note:docs/other.md|ontology")
			require.NotContains(t, pairs, "note:model/services.yaml|note:docs/host-noise.md|wikilink")

			colNode := graphEndpointByID(graph.Nodes, cEp)
			require.Equal(t, GraphEndpointEmbedded, colNode.Kind)
			require.Equal(t, "Collection", colNode.TypeName)
			require.Equal(t, "model/collections.yaml", colNode.NotePath)
			require.Equal(t, "model/collections.yaml#record:v1:col1", colNode.SourceLocator)

			bNode := graphEndpointByID(graph.Nodes, bEp)
			require.Equal(t, GraphEndpointEmbedded, bNode.Kind)
			require.Equal(t, "Service", bNode.TypeName)
		})
	}
}

func TestScopeGraphUnresolvedEndpointSourceDoesNotWidenScope(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	require.NoError(t, store.ReplaceOntologySnapshot(ctx, semdb.OntologySnapshot{
		Edges: []semdb.OntologyEdgeRow{
			{SrcPath: "docs/spec.md", RelationName: "related", DstPath: "docs/whole-note.md", DstType: "ReferenceDoc", Provenance: "field", Structural: true},
		},
		SchemaState: semdb.OntologySchemaState{SchemaHash: "schema", NotesHash: "n1", LoadedAt: 1, Ready: true},
	}))
	require.NoError(t, store.ReplaceGraphDocEdgesForPath(ctx, "docs/spec.md", semdb.GraphDocEdgeKindWikilink, []string{"docs/parent-link.md"}))

	scope := NewService(obsidian.VaultDefinition{Path: root}, nil, store, nil).NewScope(ScopeOptions{})
	graph, err := scope.Graph(ctx, GraphRequest{
		Sources: []ontology.NodeRef{{NotePath: "docs/spec.md", Kind: ontology.NodeKindEmbedded, NodeID: "missing-story"}},
		Profile: GraphProfileCodeAware,
	})
	require.NoError(t, err)
	require.Empty(t, graph.Edges)
}

func TestScopeGraphFactsAppliesLimitsAfterKindFiltering(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	require.NoError(t, store.ReplaceOntologySnapshot(ctx, semdb.OntologySnapshot{
		Edges: []semdb.OntologyEdgeRow{
			{SrcPath: "docs/a.md", RelationName: "typed", DstPath: "docs/b.md", DstType: "Spec", Provenance: "field", Structural: true},
		},
		SchemaState: semdb.OntologySchemaState{SchemaHash: "schema", NotesHash: "n1", LoadedAt: 1, Ready: true},
	}))
	require.NoError(t, store.ReplaceGraphDocEdgesForPath(ctx, "docs/c.md", semdb.GraphDocEdgeKindWikilink, []string{"docs/d.md"}))

	scope := NewService(obsidian.VaultDefinition{Path: root}, nil, store, nil).NewScope(ScopeOptions{})
	facts, err := scope.GraphFacts(ctx, GraphFactsRequest{
		IncludeOntology: false,
		IncludeDocLinks: true,
		EdgeLimit:       1,
	})
	require.NoError(t, err)
	require.Len(t, facts.Edges, 1)
	require.Equal(t, "wikilink", facts.Edges[0].Kind)
	require.Equal(t, "docs/c.md", facts.Edges[0].SourcePath)
}

func TestScopeCodeGraphLinksReadsIncidentCodeLinks(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	require.NoError(t, store.ReplaceDocLinksForPath(ctx, "pkg/app.go", []codeanchor.DocLink{
		{
			SrcType: "code",
			SrcPath: "pkg/app.go",
			DstKind: "note",
			DstPath: "docs/spec.md",
		},
	}))
	require.NoError(t, store.ReplaceGraphDocEdgesForPath(ctx, "docs/spec.md", semdb.GraphDocEdgeKindWikilink, []string{"docs/related.md"}))

	scope := NewService(obsidian.VaultDefinition{Path: root}, nil, store, nil).NewScope(ScopeOptions{})
	links, err := scope.CodeGraphLinks(ctx, ontology.NodeRef{NotePath: "docs/spec.md", Kind: ontology.NodeKindNote}, 50)
	require.NoError(t, err)
	require.Len(t, links, 1)
	require.Equal(t, GraphCodeLink{
		Path:       "pkg/app.go",
		Kind:       "coderef",
		Provenance: "coderef",
		Weight:     1,
	}, links[0])
}

func TestScopeGraphFactsIncludesCodeCodeEdgesOnlyWhenCallsIncluded(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	require.NoError(t, store.ReplaceIntelCodeFile(ctx, "pkg/a.go", []codeanchor.IntelAnchor{{
		AnchorID:    "a1",
		Lang:        codeanchor.LangGo,
		Kind:        "function",
		Path:        "pkg/a.go",
		Symbol:      "A",
		FQN:         "pkg.A",
		Fingerprint: "fp-a",
	}}, nil, nil))
	require.NoError(t, store.ReplaceIntelCodeFile(ctx, "pkg/b.go", []codeanchor.IntelAnchor{{
		AnchorID:    "b1",
		Lang:        codeanchor.LangGo,
		Kind:        "function",
		Path:        "pkg/b.go",
		Symbol:      "B",
		FQN:         "pkg.B",
		Fingerprint: "fp-b",
	}}, []codeanchor.IntelEdge{{
		SrcID: "b1",
		DstID: "a1",
		Kind:  "calls",
	}}, nil))
	require.NoError(t, store.ReplaceIntelDocSections(ctx, "docs/spec.md", []codeanchor.IntelDocSection{{
		SectionID:   "s1",
		Path:        "docs/spec.md",
		Title:       "Spec",
		Level:       1,
		Content:     "Calls A",
		Fingerprint: "fp-section",
	}}, []codeanchor.IntelEdge{{
		SrcID: "s1",
		DstID: "a1",
		Kind:  "mentions",
	}}, nil))

	scope := NewService(obsidian.VaultDefinition{Path: root}, nil, store, nil).NewScope(ScopeOptions{})
	withoutCalls, err := scope.GraphFacts(ctx, GraphFactsRequest{
		Paths:           []string{"docs/spec.md", "pkg/a.go", "pkg/b.go"},
		IncludeDocLinks: true,
		IncludeCode:     true,
	})
	require.NoError(t, err)
	require.Contains(t, graphFactPairKinds(withoutCalls.Edges), "note:docs/spec.md|code:pkg/a.go|mentions")
	require.NotContains(t, graphFactPairKinds(withoutCalls.Edges), "code:pkg/b.go|code:pkg/a.go|calls")

	withCalls, err := scope.GraphFacts(ctx, GraphFactsRequest{
		Paths:           []string{"docs/spec.md", "pkg/a.go", "pkg/b.go"},
		IncludeDocLinks: true,
		IncludeCode:     true,
		IncludeCalls:    true,
	})
	require.NoError(t, err)
	require.Contains(t, graphFactPairKinds(withCalls.Edges), "code:pkg/b.go|code:pkg/a.go|calls")
}

type batchRecordingGraphStore struct {
	ReadStore
	selectorBatchSizes []int
}

func (s *batchRecordingGraphStore) GraphOntologyNodes(ctx context.Context, query readmodel.GraphNodeQuery) ([]readmodel.GraphNodeRow, error) {
	if len(query.EndpointSelectors) > 0 {
		s.selectorBatchSizes = append(s.selectorBatchSizes, len(query.EndpointSelectors))
	}
	return s.ReadStore.GraphOntologyNodes(ctx, query)
}

func TestScopeGraphHydratesLargeReferencedEndpointBatchesWithoutSQLiteErrors(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	const remoteCount = 1050
	srcRef := ontology.NodeRef{
		NotePath:   "model/hub.yaml",
		Kind:       ontology.NodeKindEmbedded,
		TypeName:   "Service",
		NodeID:     "record-v1-hub",
		Fragment:   "record:v1:hub",
		Structural: "hub",
	}
	srcID := ontology.OntologyNodeID(srcRef)

	edges := make([]semdb.OntologyEdgeRow, 0, remoteCount)
	remoteNodes := make([]readmodel.NodeRow, 0, remoteCount)
	expectedTargets := make([]string, 0, remoteCount)
	for i := 0; i < remoteCount; i++ {
		rawID := fmt.Sprintf("record-v1-target-%04d", i)
		frag := fmt.Sprintf("record:v1:target-%04d", i)
		structural := fmt.Sprintf("target-%04d", i)
		dstRef := ontology.NodeRef{
			NotePath:   "model/targets.yaml",
			Kind:       ontology.NodeKindEmbedded,
			TypeName:   "Collection",
			NodeID:     rawID,
			Fragment:   frag,
			Structural: structural,
		}
		dstID := ontology.OntologyNodeID(dstRef)
		expectedTargets = append(expectedTargets, "embedded:"+dstID)
		edges = append(edges, semdb.OntologyEdgeRow{
			SrcPath:      "model/hub.yaml",
			SrcNodeID:    srcRef.NodeID,
			RelationName: "owns",
			DstPath:      "model/targets.yaml",
			DstNodeID:    dstRef.NodeID,
			DstType:      "Collection",
			Provenance:   "field",
			Structural:   true,
		})
		remoteNodes = append(remoteNodes, readmodel.NodeRow{
			NodeID:                dstID,
			NotePath:              "model/targets.yaml",
			NodeRefJSON:           mustNodeRefJSON(t, dstRef),
			NodeKind:              string(ontology.NodeKindEmbedded),
			TypeName:              "Collection",
			Title:                 fmt.Sprintf("Target %04d", i),
			DisplayLabel:          fmt.Sprintf("Target %04d", i),
			SourceLocator:         "model/targets.yaml#" + frag,
			Fragment:              frag,
			StructuralFingerprint: structural,
			LocatorStatus:         string(ontology.NodeLocatorLinkable),
			UpdatedAt:             1,
		})
	}

	require.NoError(t, store.ReplaceOntologySnapshot(ctx, semdb.OntologySnapshot{
		Edges:       edges,
		SchemaState: semdb.OntologySchemaState{SchemaHash: "schema", NotesHash: "n1", LoadedAt: 1, Ready: true},
	}))
	require.NoError(t, store.ReplaceOntologyNodes(ctx, []string{"model/hub.yaml"}, []readmodel.NodeRow{
		{
			NodeID:                srcID,
			NotePath:              "model/hub.yaml",
			NodeRefJSON:           mustNodeRefJSON(t, srcRef),
			NodeKind:              string(ontology.NodeKindEmbedded),
			TypeName:              "Service",
			Title:                 "Hub",
			DisplayLabel:          "Hub",
			SourceLocator:         "model/hub.yaml#record:v1:hub",
			Fragment:              "record:v1:hub",
			StructuralFingerprint: "hub",
			LocatorStatus:         string(ontology.NodeLocatorLinkable),
			UpdatedAt:             1,
		},
	}))
	require.NoError(t, store.ReplaceOntologyNodes(ctx, []string{"model/targets.yaml"}, remoteNodes))

	recordingStore := &batchRecordingGraphStore{ReadStore: store}
	scope := NewService(obsidian.VaultDefinition{Path: root}, nil, recordingStore, nil).NewScope(ScopeOptions{})
	graph, err := scope.Graph(ctx, GraphRequest{
		Sources: []ontology.NodeRef{srcRef},
		Profile: GraphProfileOntologyNative,
		Limit:   remoteCount + 10,
	})
	require.NoError(t, err)

	// First call loads the single source endpoint; remote hydration chunks 1050 targets into batches of at most 200.
	require.Equal(t, []int{1, 200, 200, 200, 200, 200, 50}, recordingStore.selectorBatchSizes)

	nodesByID := make(map[string]GraphEndpoint, len(graph.Nodes))
	for _, node := range graph.Nodes {
		nodesByID[node.ID] = node
	}
	for _, targetID := range expectedTargets {
		target, ok := nodesByID[targetID]
		require.True(t, ok, "missing hydrated remote endpoint %s", targetID)
		require.Equal(t, GraphEndpointEmbedded, target.Kind)
		require.Equal(t, "Collection", target.TypeName)
		require.Equal(t, "model/targets.yaml", target.NotePath)
	}
}
