package indexcore_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/indexcore"
	"github.com/atomicobject/rhizome/pkg/noteformat/markdown"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/stretchr/testify/require"
)

func currentMarkdownProjectionVersion() string {
	return markdown.Provider{}.Descriptor().ProjectionVersion
}

func projectionUpgradeFixture(t *testing.T, extra ...string) *fixture {
	t.Helper()
	f := newFixture(t)
	for _, name := range extra {
		require.NoError(t, os.WriteFile(filepath.Join(f.root, "notes", name), []byte("# Extra\n"), 0600))
	}
	f.publish(t, f.request)
	_, err := f.store.DB().Exec("UPDATE note_projection_state SET projection_version=?", currentMarkdownProjectionVersion()+"-prev")
	require.NoError(t, err)
	_, err = f.store.DB().Exec("UPDATE ontology_schema_state SET materialization_version=?", ontology.OntologyMaterializationVersion-1)
	require.NoError(t, err)
	return f
}

// source.md links to the edited target.md, so it is indexed again too.
func TestProjectionUpgradeIngestsOnlyNewEditedReferringAndUnstampedNotes(t *testing.T) {
	t.Parallel()
	f := projectionUpgradeFixture(t, "stale.md", "gone.md", "plain.md")
	require.NoError(t, os.Remove(filepath.Join(f.root, "notes", "gone.md")))
	_, err := f.store.DB().Exec("UPDATE notes SET indexer_version='' WHERE path='notes/untouched.md'; UPDATE notes SET indexer_version='old' WHERE path='notes/stale.md'")
	require.NoError(t, err)
	for _, name := range []string{"target.md", "new.md"} {
		require.NoError(t, os.WriteFile(filepath.Join(f.root, "notes", name), []byte("# New content\nSee [[source]].\n"), 0600))
	}
	result := f.publish(t, f.request)
	require.True(t, result.Ontology.Rebuilt)
	require.Equal(t, 5, result.Notes.Count)
	require.Equal(t, []string{"notes/gone.md"}, result.Notes.DeletedPaths)
	require.Equal(t, 1, result.Notes.Unchanged)
	require.ElementsMatch(t, []string{"notes/source.md", "notes/target.md", "notes/untouched.md", "notes/new.md", "notes/stale.md", "notes/plain.md"}, result.Notes.ChangedPaths)
	var current int
	require.NoError(t, f.store.DB().QueryRow("SELECT count(*) FROM notes n JOIN note_projection_state p ON n.id=p.note_id WHERE p.status='current' AND p.projection_version=? AND n.indexer_version=?", currentMarkdownProjectionVersion(), anchors.NoteIndexerVersion).Scan(&current))
	require.Equal(t, 6, current)
}

func TestProjectionUpgradeInterruptedBeforeMetadataRecoversAllNotes(t *testing.T) {
	t.Parallel()
	f := projectionUpgradeFixture(t)
	ctx := t.Context()
	d, err := indexcore.Discover(ctx, f.request, f.store)
	require.NoError(t, err)
	stop := errors.New("interrupt before metadata")
	_, err = indexcore.Publish(ctx, f.lease, f.request, d, f.service, f.store, f.writer, indexcore.PublishOptions{AfterPreparedOwnershipCommit: func(context.Context) error { return stop }})
	require.ErrorIs(t, err, stop)
	var staged int
	require.NoError(t, f.store.DB().QueryRow("SELECT count(*) FROM note_projection_state WHERE status='stale' AND projection_version=?", currentMarkdownProjectionVersion()).Scan(&staged))
	require.Equal(t, 3, staged)
	state, err := f.store.GetNoteMetadataState(ctx)
	require.NoError(t, err)
	require.False(t, state.Ready)
	unready, err := f.store.HasUnreadyDerivedWork(ctx)
	require.NoError(t, err)
	require.True(t, unready)
	_, pending, err := f.store.PendingOwnershipReconciliation(ctx)
	require.NoError(t, err)
	require.True(t, pending)
	scoped := f.request
	scoped.Paths = []paths.RelPath{"notes/source.md"}
	d, err = indexcore.Discover(ctx, scoped, f.store)
	require.NoError(t, err)
	require.True(t, d.Recovery)
	require.True(t, d.FullDiscovery)
	recovered, err := indexcore.Publish(ctx, f.lease, scoped, d, f.service, f.store, f.writer, indexcore.PublishOptions{})
	require.NoError(t, err)
	unready, err = f.store.HasUnreadyDerivedWork(ctx)
	require.NoError(t, err)
	require.False(t, unready)
	require.Equal(t, 3, recovered.Notes.Count)
	_, pending, err = f.store.PendingOwnershipReconciliation(ctx)
	require.NoError(t, err)
	require.False(t, pending)
	noop := f.publish(t, f.request)
	require.Empty(t, noop.Notes.ChangedPaths)
	require.Equal(t, 3, noop.Notes.Unchanged)
	require.Zero(t, noop.Ontology.Considered)
}

func TestProviderUpgradeHonorsForceReindex(t *testing.T) {
	t.Parallel()
	for _, force := range []bool{false, true} {
		f := newFixture(t)
		f.publish(t, f.request)
		_, err := f.store.DB().Exec("UPDATE note_projection_state SET provider_version='prior-provider'")
		require.NoError(t, err)
		ctx := t.Context()
		if force {
			ctx = anchors.WithForceReindex(ctx)
		}
		d, err := indexcore.Discover(ctx, f.request, f.store)
		require.NoError(t, err)
		result, err := indexcore.Publish(ctx, f.lease, f.request, d, f.service, f.store, f.writer, indexcore.PublishOptions{})
		require.NoError(t, err)
		if force {
			require.Equal(t, 3, result.Notes.Count)
		} else {
			require.Equal(t, 3, result.Notes.Unchanged)
		}
	}
}
