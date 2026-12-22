package web

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestCommittedFieldLineageSupportsAnotherEditAfterMultipleItemOffsetsShift(t *testing.T) {
	ctx := context.Background()
	fixture := prepareOntologyFixtureVault(t)
	schemaPath := filepath.Join(fixture.root, ".rhizome/ontology/schema.graphql")
	schema, err := os.ReadFile(schemaPath)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(schemaPath, []byte(strings.Replace(string(schema), "  summary: String! @field(sourceKind: ITEM_SUMMARY)\n", "  summary: String! @field(sourceKind: ITEM_SUMMARY)\n  verification: String @field\n", 1)), 0o644))
	path := filepath.Join(fixture.root, "specs/100-demo/spec.md")
	source, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, []byte(strings.ReplaceAll(string(source), "- Story tied to validation checks.\n", "- Story tied to validation checks.\n  verification:: initial\n")+"- Untouched sibling.\n"), 0o644))
	_, err = ontologytest.Publish(ctx, testkit.NoteMetadataIndexer(t), fixture.vaultDef, &obsidian.Note{}, fixture.intelStore)
	require.NoError(t, err)
	srv := newFixtureServer(t, fixture, nil)
	defs, err := srv.ontologyDefinitions()
	require.NoError(t, err)
	listed, err := srv.nodeReadScope(ctx, defs).TypeInstances(ctx, noderead.TypeInstancesRequest{TypeName: "Criterion"})
	require.NoError(t, err)
	require.Len(t, listed.Items, 3)
	var first, second, untouched ontology.NodeRef
	for _, item := range listed.Items {
		switch item.Title {
		case "Story tied to validation checks.":
			first = item.Ref
		case "Follow [[plan]] while validating.":
			second = item.Ref
		case "Untouched sibling.":
			untouched = item.Ref
		}
	}
	op := func(ref ontology.NodeRef, value string) OntologyEditOp {
		return OntologyEditOp{Kind: "setField", Path: ref.String(), NodeID: ref.NodeID, Structural: ref.Structural, Field: "verification", Value: value}
	}
	created, err := srv.createOntologyEditSessionResponse(ctx, OntologyEditSessionCreateRequest{Ops: []OntologyEditOp{
		op(first, "First criterion has a much longer summary."), op(second, "Second criterion changed."),
	}})
	require.NoError(t, err)
	request := OntologyEditSessionCommitRequest{RequestID: "item-lineage", ExpectedRevision: created.Revision}
	committed, err := srv.commitOntologyEditSessionResponse(ctx, created.SessionID, request)
	require.NoError(t, err)
	require.Equal(t, ontology.CommitOutcomeCommitted, committed.Outcome)
	require.Empty(t, committed.Warnings)
	require.Len(t, committed.RefLineage, 2)
	var mapped ontology.NodeRef
	for _, entry := range committed.RefLineage {
		require.NotEqual(t, entry.Original.Structural, entry.Preview.Structural)
		if entry.Original.Structural == second.Structural {
			mapped = entry.Preview
		}
	}
	require.NotEmpty(t, mapped.Structural)
	require.NotEqual(t, second.NodeID, mapped.NodeID)
	replay, err := srv.commitOntologyEditSessionResponse(ctx, created.SessionID, request)
	require.NoError(t, err)
	require.Equal(t, committed.RefLineage, replay.RefLineage)
	_, err = srv.createOntologyEditSessionResponse(ctx, OntologyEditSessionCreateRequest{Ops: []OntologyEditOp{op(second, "Must not retarget.")}})
	require.ErrorContains(t, err, "structural fingerprint did not resolve")
	following, err := srv.createOntologyEditSessionResponse(ctx, OntologyEditSessionCreateRequest{Ops: []OntologyEditOp{
		op(mapped, "Second edited again."), op(untouched, "Untouched sibling edited after moving."),
	}})
	require.NoError(t, err, "a moved unchanged sibling still resolves through its strong fingerprint")
	final, err := srv.commitOntologyEditSessionResponse(ctx, following.SessionID, OntologyEditSessionCommitRequest{})
	require.NoError(t, err)
	require.Equal(t, ontology.CommitOutcomeCommitted, final.Outcome)
	require.Empty(t, final.Warnings)
	bytes, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Contains(t, string(bytes), "- Story tied to validation checks.\n  verification:: First criterion has a much longer summary.")
	require.Regexp(t, `- Follow \[\[plan\]\] while validating\.\n\s*verification:: Second edited again\.`, string(bytes))
	require.Regexp(t, `- Untouched sibling\.\n\s*verification:: Untouched sibling edited after moving\.`, string(bytes))
	require.False(t, strings.Contains(string(bytes), "Must not retarget."))
}

// The note page names an item without a block ID by its offset and fingerprint.
// Its offset can be another item's by the time the edit arrives, and the edit
// must still change the item that was clicked.
func TestFieldEditFollowsItemWhoseOffsetAnotherItemTook(t *testing.T) {
	const alpha, bravo, zulu = "- Alpha\n  verification:: no\n", "- Bravo\n  verification:: no\n", "- Zulu1\n  verification:: no\n"
	require.Len(t, bravo, len(alpha))
	require.Len(t, zulu, len(alpha))
	const done = "- Alpha\n  verification:: yes\n"

	setup := func(t *testing.T) (*Server, string, string, map[string]ontology.NodeRef) {
		ctx := context.Background()
		fixture := prepareOntologyFixtureVault(t)
		schemaPath := filepath.Join(fixture.root, ".rhizome/ontology/schema.graphql")
		schema, err := os.ReadFile(schemaPath)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(schemaPath, []byte(strings.Replace(string(schema), "  summary: String! @field(sourceKind: ITEM_SUMMARY)\n", "  summary: String! @field(sourceKind: ITEM_SUMMARY)\n  verification: String @field\n", 1)), 0o644))
		path := filepath.Join(fixture.root, "specs/100-demo/spec.md")
		source, err := os.ReadFile(path)
		require.NoError(t, err)
		content := strings.TrimRight(string(source), "\n") + "\n" + zulu + alpha + bravo
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
		_, err = ontologytest.Publish(ctx, testkit.NoteMetadataIndexer(t), fixture.vaultDef, &obsidian.Note{}, fixture.intelStore)
		require.NoError(t, err)
		srv := newFixtureServer(t, fixture, nil)
		defs, err := srv.ontologyDefinitions()
		require.NoError(t, err)
		listed, err := srv.nodeReadScope(ctx, defs).TypeInstances(ctx, noderead.TypeInstancesRequest{TypeName: "Criterion"})
		require.NoError(t, err)
		refs := map[string]ontology.NodeRef{}
		for _, item := range listed.Items {
			refs[item.Title] = item.Ref
		}
		require.Contains(t, refs, "Alpha")
		require.Contains(t, refs, "Bravo")
		require.Contains(t, refs, "Zulu1")
		return srv, path, content, refs
	}
	edit := func(ref ontology.NodeRef, value string) OntologyEditOp {
		path := ref.NotePath + "#struct:" + ref.Structural
		return OntologyEditOp{ID: "field:" + path, Kind: "setField", Path: path, NodeID: ref.NodeID, Structural: ref.Structural, Field: "verification", Value: value}
	}
	save := func(t *testing.T, srv *Server, path string, ops ...OntologyEditOp) string {
		ctx := context.Background()
		created, err := srv.createOntologyEditSessionResponse(ctx, OntologyEditSessionCreateRequest{Ops: ops})
		require.NoError(t, err)
		committed, err := srv.commitOntologyEditSessionResponse(ctx, created.SessionID, OntologyEditSessionCommitRequest{})
		require.NoError(t, err)
		require.Equal(t, ontology.CommitOutcomeCommitted, committed.Outcome)
		saved, err := os.ReadFile(path)
		require.NoError(t, err)
		return string(saved)
	}

	t.Run("another program inserted an item", func(t *testing.T) {
		srv, path, content, refs := setup(t)
		inserted := strings.Replace(zulu, "Zulu1", "Yanke", 1)
		changed := strings.Replace(content, zulu, inserted+zulu, 1)
		require.NoError(t, os.WriteFile(path, []byte(changed), 0o644))
		require.Equal(t, strings.Replace(changed, alpha, done, 1), save(t, srv, path, edit(refs["Alpha"], "yes")))
	})
	t.Run("an earlier edit in the session moved it", func(t *testing.T) {
		srv, path, content, refs := setup(t)
		longer := "no" + strings.Repeat("o", len(alpha))
		want := strings.Replace(content, zulu, strings.Replace(zulu, "no", longer, 1), 1)
		want = strings.Replace(want, alpha, done, 1)
		// The page reads Alpha with the first edit staged, one item further on.
		moved := refs["Alpha"]
		moved.NodeID = refs["Bravo"].NodeID
		require.Equal(t, want, save(t, srv, path, edit(refs["Zulu1"], longer), edit(moved, "yes")))
	})
}
