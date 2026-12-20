package indexcore_test

import (
	"context"
	"errors"

	"os"
	"path/filepath"
	"testing"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/indexcore"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/paths"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/stretchr/testify/require"
)

func TestScopedNoteEditMatchesFreshRebuild(t *testing.T) {
	t.Parallel()
	const plain = "# Target\n\n## Details\n\nSome text.\n"
	const linked = "# Source\nSee [[target#Details]].\n"
	for _, tt := range []struct {
		name, source, before, after string
	}{
		{"body", linked, plain, "# Target\n\n## Details\n\nNew text.\n"},
		{"editor replacement", linked, plain, "# Target\n\n## Details\n\nReplacement text.\n"},
		{"aliases", "# Source\nSee [[Old Alias]], [[New Alias]].\n", "---\naliases: [Old Alias]\n---\n" + plain, "---\naliases: [New Alias]\n---\n" + plain},
		{"fragment targets", linked, plain, "# Target\n\n## Summary\n\nSome text.\n"},
		{"outgoing graph links", linked, plain + "See [[untouched]].\n", plain + "See [[source]].\n"},
		{"typed relation", linked, plain, "---\npeer: source\n---\n" + plain},
		{"resolved type", "---\npeer: target\n---\n" + linked, plain, "---\ntype: Alternate\n---\n" + plain},
		{"retirement", linked, plain, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f, fresh := newFixture(t), newFixture(t)
			for _, fixture := range []*fixture{f, fresh} {
				writeFixtureNote(t, fixture, ".rhizome/ontology/schema.graphql", `
type Record @node(paths: ["notes/*.md"]) {
  title: String
  peer: Record @link(inverse: "peer")
}
type Alternate @node(matches: ["type:Alternate"]) { title: String }
`)
				writeFixtureNote(t, fixture, "notes/source.md", tt.source)
			}
			writeFixtureNote(t, f, "notes/target.md", tt.before)
			initial := f.publish(t, f.request)
			for _, w := range initial.DerivedWork {
				require.NoError(t, f.store.AckDerivedWork(t.Context(), []anchors.DerivedWork{w}))
			}
			for _, fixture := range []*fixture{f, fresh} {
				if tt.after == "" {
					require.NoError(t, os.Remove(filepath.Join(fixture.root, "notes/target.md")))
				} else if tt.name == "editor replacement" {
					writeFixtureNote(t, fixture, "notes/target.md.tmp", tt.after)
					require.NoError(t, os.Rename(filepath.Join(fixture.root, "notes/target.md.tmp"), filepath.Join(fixture.root, "notes/target.md")))
				} else {
					writeFixtureNote(t, fixture, "notes/target.md", tt.after)
				}
			}
			scoped := f.request
			scoped.Paths = []paths.RelPath{"notes/target.md"}
			if tt.name == "editor replacement" {
				scoped.Paths = append(scoped.Paths, "notes/target.md.tmp")
			}
			result := f.publish(t, scoped)
			require.False(t, result.FullDiscovery)
			for _, w := range result.DerivedWork {
				require.NotEqual(t, anchors.DerivedCode, w.Kind, "note edit without code-anchor doc-link changes must not queue DerivedCode work (got path=%q)", w.Path)
			}
			hasCodeWork, err := f.store.HasDerivedWork(t.Context(), anchors.DerivedCode)
			require.NoError(t, err)
			require.False(t, hasCodeWork, "note edit without code-anchor doc-link changes must not leave DerivedCode tickets in store")
			if tt.name == "body" || tt.name == "editor replacement" {
				require.Equal(t, 1, result.Ontology.Assessed)
			}
			if tt.name == "resolved type" {
				resolved, err := f.store.OntologyTypesByPaths(t.Context(), []string{"notes/target.md"})
				require.NoError(t, err)
				require.Equal(t, "Alternate", resolved["notes/target.md"].TypeName)
			}
			if tt.name == "typed relation" {
				require.Greater(t, result.Ontology.Assessed, 1)
			}
			fresh.publish(t, fresh.request)
			requireSamePublishedStructure(t, f, fresh)
		})
	}
}

func TestInPlaceNoteEditRecoversInterruptedPublication(t *testing.T) {
	t.Parallel()
	for _, afterMetadata := range []bool{false, true} {
		name := "before ingestion"
		if afterMetadata {
			name = "after metadata"
		}
		t.Run(name, func(t *testing.T) {
			f, fresh := newFixture(t), newFixture(t)
			ctx := t.Context()
			f.publish(t, f.request)
			priorEdges, err := f.store.AllGraphDocEdgesWithConfidence(ctx)
			require.NoError(t, err)
			for _, fixture := range []*fixture{f, fresh} {
				writeFixtureNote(t, fixture, "notes/target.md", "# Target\nUpdated. See [[source]].\n")
			}
			scoped := f.request
			scoped.Paths = []paths.RelPath{"notes/target.md"}
			discovery, err := indexcore.Discover(ctx, scoped, f.store)
			require.NoError(t, err)
			failed := errors.New("interrupted structural publication")
			var writer indexcore.Writer = f.writer
			var options indexcore.PublishOptions
			if afterMetadata {
				writer = stopBeforeOntology{Writer: writer, err: failed}
			} else {
				options.AfterPreparedOwnershipCommit = func(_ context.Context) error { return failed }
			}
			_, err = indexcore.Publish(ctx, f.lease, scoped, discovery, f.service, f.store, writer, options)
			require.ErrorIs(t, err, failed)
			_, pending, err := f.store.PendingOwnershipReconciliation(ctx)
			require.NoError(t, err)
			require.True(t, pending)
			metadata, err := f.store.GetNoteMetadataState(ctx)
			require.NoError(t, err)
			require.Equal(t, afterMetadata, metadata.Ready)
			retainedEdges, err := f.store.AllGraphDocEdgesWithConfidence(ctx)
			require.NoError(t, err)
			require.Equal(t, priorEdges, retainedEdges)

			recovered := f.publish(t, scoped)
			require.True(t, recovered.FullDiscovery)
			fresh.publish(t, fresh.request)
			requireSamePublishedStructure(t, f, fresh)
		})
	}
}

type stopBeforeOntology struct {
	indexcore.Writer
	err error
}

func (w stopBeforeOntology) SubmitOntologyDelta(context.Context, sqlite.OntologyDelta) error {
	return w.err
}

func TestInPlaceNoteEditRepairsStaleOntologyWitness(t *testing.T) {
	t.Parallel()
	f, fresh := newFixture(t), newFixture(t)
	f.publish(t, f.request)
	require.NoError(t, f.store.UpsertOntologyNoteStates(t.Context(), []sqlite.OntologyNoteStateRow{
		{NotePath: "notes/source.md", SchemaHash: "stale", InputFingerprint: "stale"},
	}))
	for _, fixture := range []*fixture{f, fresh} {
		writeFixtureNote(t, fixture, "notes/target.md", "# Target\nUpdated. See [[source]].\n")
	}
	scoped := f.request
	scoped.Paths = []paths.RelPath{"notes/target.md"}
	require.Greater(t, f.publish(t, scoped).Ontology.Assessed, 1)
	fresh.publish(t, fresh.request)
	requireSamePublishedStructure(t, f, fresh)
}

func writeFixtureNote(t *testing.T, f *fixture, path, content string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(f.root, path), []byte(content), 0600))
}

func requireSamePublishedStructure(t *testing.T, incremental, fresh *fixture) {
	t.Helper()
	ctx := t.Context()
	edges, err := incremental.store.AllGraphDocEdgesWithConfidence(ctx)
	require.NoError(t, err)
	freshEdges, err := fresh.store.AllGraphDocEdgesWithConfidence(ctx)
	require.NoError(t, err)
	require.Equal(t, freshEdges, edges)
	snapshot := func(f *fixture) sqlite.OntologyReadinessSnapshot {
		t.Helper()
		formats, err := f.request.NoteMetadata.FormatRuntime()
		require.NoError(t, err)
		readiness, err := f.store.GetOntologyReadiness(ctx, ontology.OntologyProviderHash(formats))
		require.NoError(t, err)
		require.True(t, readiness.Ready, readiness.SchemaState.ErrorJSON)
		_, pending, err := f.store.PendingOwnershipReconciliation(ctx)
		require.NoError(t, err)
		require.False(t, pending)
		v, err := f.store.OntologyReadinessSnapshot(ctx)
		require.NoError(t, err)
		v.MetadataState.LoadedAt, v.SchemaState.LoadedAt = 0, 0
		v.MetadataState.NotesHash, v.SchemaState.NotesHash = "", ""
		for i := range v.Metadata {
			row := &v.Metadata[i]
			row.NoteID, row.IndexedAt, row.Mtime, row.Projection.UpdatedAt = 0, 0, 0, 0
		}
		for p, row := range v.NoteStates {
			row.UpdatedAt = 0
			v.NoteStates[p] = row
		}
		for p, row := range v.Assessments {
			row.UpdatedAt = 0
			v.Assessments[p] = row
		}
		for i := range v.Nodes {
			v.Nodes[i].UpdatedAt = 0
		}
		for i := range v.FieldValues {
			v.FieldValues[i].UpdatedAt = 0
		}
		for i := range v.NoteTypes {
			v.NoteTypes[i].UpdatedAt = 0
		}
		for i := range v.Edges {
			v.Edges[i].UpdatedAt = 0
		}
		for i := range v.LinkDependencies {
			v.LinkDependencies[i].UpdatedAt = 0
		}
		for i := range v.TypePolicies {
			v.TypePolicies[i].UpdatedAt = 0
		}
		return v
	}
	require.Equal(t, snapshot(fresh), snapshot(incremental))
	targets := func(f *fixture) []sqlite.NoteFragmentTargetRow {
		t.Helper()
		rows, err := f.store.CurrentNoteFragmentTargets(ctx, nil, "", "")
		require.NoError(t, err)
		for i := range rows {
			rows[i].NoteID = 0
		}
		return rows
	}
	require.Equal(t, targets(fresh), targets(incremental))
}
