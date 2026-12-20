package notemeta

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"github.com/atomicobject/rhizome/pkg/testutil/sqlitefixture"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

type sourceReadCounter struct {
	fakeNoteReader
	reads map[string]int
	mu    sync.Mutex
}

func (r *sourceReadCounter) GetContents(v obsidian.VaultDefinition, p string) (string, error) {
	r.mu.Lock()
	r.reads[p]++
	r.mu.Unlock()
	return r.fakeNoteReader.GetContents(v, p)
}

func TestNamespaceDeltaReadsOnlyChangedAndDependentSources(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := sqlitefixture.Open(filepath.Join(t.TempDir(), "intel.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	reader := &sourceReadCounter{fakeNoteReader: fakeNoteReader{notes: map[string]string{"source.md": "[[Target]]", "other.md": "[[Unrelated]]"}}, reads: map[string]int{}}
	for i := 0; i < 200; i++ {
		reader.notes[fmt.Sprintf("untouched-%d.md", i)] = "# Unrelated"
	}
	vault := obsidian.VaultDefinition{Path: t.TempDir()}
	_, err = testIndexer(t).EnsureIndexed(ctx, vault, reader, store)
	require.NoError(t, err)
	reader.reads = map[string]int{}
	reader.notes["Target.md"] = "# Target"
	require.NoError(t, testIndexer(t).SyncPaths(ctx, vault, reader, store, []string{"Target.md"}, nil))
	t.Logf("add target read %d source files", len(reader.reads))
	require.Len(t, reader.reads, 2, "only Target.md and its unresolved inbound source require projection")
	require.Equal(t, 1, reader.reads["source.md"])
	require.Equal(t, 1, reader.reads["Target.md"])
	edges, err := store.GraphDocNoteEdges(ctx)
	require.NoError(t, err)
	require.Len(t, edges, 1)
	require.Equal(t, "source.md", edges[0].SrcPath)
	require.Equal(t, "Target.md", edges[0].DstPath)
}

func TestBuildPathDeltaAndBaselineExposeAffectedLinkKeys(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := sqlitefixture.Open(filepath.Join(t.TempDir(), "intel.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })

	reader := &fakeNoteReader{notes: map[string]string{
		"docs/Auth.md": "---\naliases:\n  - AUTH-1\n---\n# Auth\n",
	}}
	vault := obsidian.VaultDefinition{Path: t.TempDir()}
	idx := testIndexer(t)

	// Bootstrap delta reports FullLinkRebuild.
	bootstrap, err := idx.BuildPathDelta(ctx, vault, reader, store, []string{"docs/Auth.md"}, nil)
	require.NoError(t, err)
	require.NotNil(t, bootstrap)
	require.True(t, bootstrap.FullLinkRebuild)
	require.NoError(t, store.ApplyNoteMetadataDelta(ctx, *bootstrap))

	// Content-only edit produces no AffectedLinkKeys and FullLinkRebuild=false.
	reader.notes["docs/Auth.md"] = "---\naliases:\n  - AUTH-1\n---\n# Auth updated\n"
	contentDelta, err := idx.BuildPathDelta(ctx, vault, reader, store, []string{"docs/Auth.md"}, nil)
	require.NoError(t, err)
	require.NotNil(t, contentDelta)
	require.False(t, contentDelta.FullLinkRebuild)
	require.Empty(t, contentDelta.AffectedLinkKeys)
	require.NoError(t, store.ApplyNoteMetadataDelta(ctx, *contentDelta))

	// Alias change exposes both old and new alias lookup keys.
	reader.notes["docs/Auth.md"] = "---\naliases:\n  - AUTH-2\n---\n# Auth updated\n"
	aliasDelta, err := idx.BuildPathDelta(ctx, vault, reader, store, []string{"docs/Auth.md"}, nil)
	require.NoError(t, err)
	require.NotNil(t, aliasDelta)
	require.False(t, aliasDelta.FullLinkRebuild)
	require.Contains(t, aliasDelta.AffectedLinkKeys, "auth-1")
	require.Contains(t, aliasDelta.AffectedLinkKeys, "auth-2")
	require.NoError(t, store.ApplyNoteMetadataDelta(ctx, *aliasDelta))

	// PublishedBaseline.LinkTopologyChanges matches create, delete, and alias diff.
	baseline, err := idx.CapturePublishedBaseline(ctx, vault, store)
	require.NoError(t, err)
	require.True(t, baseline.Eligible())

	noChange, full := baseline.LinkTopologyChanges([]string{"docs/Auth.md"}, map[string][]string{"docs/Auth.md": {"AUTH-2"}})
	require.False(t, full)
	require.Empty(t, noChange)

	keys, full := baseline.LinkTopologyChanges(
		[]string{"docs/Auth.md", "docs/NewNote.md"},
		map[string][]string{"docs/Auth.md": {"AUTH-2", "AUTH-3"}},
	)
	require.False(t, full)
	require.Contains(t, keys, "newnote")
	require.Contains(t, keys, "newnote.md")
	require.Contains(t, keys, "auth-3")

	// Ineligible baseline falls back to fullRebuild=true.
	_, full = (PublishedBaseline{}).LinkTopologyChanges(nil, nil)
	require.True(t, full)
}
