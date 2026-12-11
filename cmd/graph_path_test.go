package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

func TestRunGraphPathUsesOntologyOnlyFacts(t *testing.T) {
	ctx := context.Background()
	root := testkit.Vault(t, map[string]string{
		".rhizome/config.yml": "notes:\n  includes: [\"**/*.md\"]\n",
		"docs/effort.md":      "# Effort\n",
		"docs/spec.md":        "# Spec\n",
	})

	store, err := semdb.Open(repoconfig.UnifiedIndexPath(root, ""))
	require.NoError(t, err)
	storyRef := ontology.NodeRef{NotePath: "docs/spec.md", Kind: ontology.NodeKindEmbedded, TypeName: "UserStory", NodeID: "story-a", Fragment: "^story-a"}
	storyJSON, err := json.Marshal(storyRef)
	require.NoError(t, err)
	require.NoError(t, store.ReplaceOntologySnapshot(ctx, semdb.OntologySnapshot{
		Edges: []semdb.OntologyEdgeRow{
			{SrcPath: "docs/effort.md", RelationName: "frozenSpecs", DstPath: "docs/spec.md", DstType: "TechnicalSpec", Provenance: "field", Structural: true},
			{SrcPath: "docs/effort.md", RelationName: "selectedStories", DstPath: "docs/spec.md", DstNodeID: "story-a", DstType: "UserStory", Provenance: "field", Structural: true},
		},
		SchemaState: semdb.OntologySchemaState{SchemaHash: "schema", NotesHash: "notes", LoadedAt: 1, Ready: true},
	}))
	require.NoError(t, store.ReplaceOntologyNodes(ctx, []string{"docs/spec.md"}, []readmodel.NodeRow{{
		NodeID: ontology.OntologyNodeID(storyRef), NotePath: "docs/spec.md", NodeRefJSON: string(storyJSON),
		NodeKind: string(ontology.NodeKindEmbedded), TypeName: "UserStory", DisplayLabel: "Story A",
		SourceLocator: "docs/spec.md#^story-a", BlockID: "story-a", LocatorStatus: string(ontology.NodeLocatorLinkable), UpdatedAt: 1,
	}}))
	require.NoError(t, store.Close())

	commandOptions := graphInvocationOptions{
		vaultCommandOptions: &vaultCommandOptions{vaultName: root},
		graphPathMaxHops:    4,
	}

	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	require.NoError(t, commandOptions.runGraphPath(cmd, []string{"effort", "docs/spec.md"}))
	require.Contains(t, out.String(), "Shortest path (1 hop)")
	require.Contains(t, out.String(), "frozenSpecs")
	out.Reset()
	require.NoError(t, commandOptions.runGraphPath(cmd, []string{"docs/effort.md", "story-a"}))
	require.Contains(t, out.String(), "Shortest path (1 hop)")
	require.Contains(t, out.String(), "selectedStories")
	require.Contains(t, out.String(), "embedded:")
}
