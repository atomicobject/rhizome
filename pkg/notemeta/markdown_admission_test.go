package notemeta

import (
	"context"
	"path/filepath"
	"testing"

	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/testutil/sqlitefixture"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestMarkdownPublicationPreservesResolverRejection(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	for name, body := range map[string]string{
		"Source.md":       "[bad](C%3A/Other/Only.md)",
		"Notes/Source.md": "[bad](C%3A/Other/Only.md)",
		"Notes/Valid.md":  "[good](../Other/Only.md)",
		"Other/Only.md":   "# Target",
	} {
		writePublishedTestFile(t, root, name, body)
	}
	vault := obsidian.VaultDefinition{Path: root, Links: obsidian.LinkTypeBoth}
	reader := &obsidian.Note{}
	store := openPublishedMetadataStore(t, root)
	indexer := testIndexer(t)
	_, err := indexer.EnsureIndexed(ctx, vault, reader, store)
	require.NoError(t, err)
	edges, err := store.GraphDocNoteLinkEdges(ctx)
	require.NoError(t, err)
	require.Equal(t, []semdb.GraphDocEdgeRow{{
		SrcPath: "Notes/Valid.md", DstPath: "Other/Only.md", Kind: "note_link:mdlink:basic",
		Confidence: semdb.EdgeConfidenceExtracted, ConfidenceScore: 0.9,
	}}, edges)
	for _, source := range []string{"Source.md", "Notes/Source.md"} {
		writePublishedTestFile(t, root, source, "[bad](a%3Ab/Only.md)")
	}
	err = indexer.SyncPaths(ctx, vault, reader, store, []string{"Source.md", "Notes/Source.md"}, nil)
	require.NoError(t, err)
	after, err := store.GraphDocNoteLinkEdges(ctx)
	require.NoError(t, err)
	require.Equal(t, edges, after)
	fresh := openPublishedMetadataStore(t, t.TempDir())
	_, err = indexer.EnsureIndexed(ctx, vault, reader, fresh)
	require.NoError(t, err)
	snapshot, err := fresh.GraphDocNoteLinkEdges(ctx)
	require.NoError(t, err)
	require.Equal(t, edges, snapshot)
}

func TestAngleDestinationsPublishEdgesFreshAndAfterProjectionUpgrade(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	for name, body := range map[string]string{
		"Notes/Source.md": `[space](<My Spec.md>)

[anchor](<../Other/Deep Dive.md#Part One> "Read this")

![block](<Budget%23USD plan.md#^b1> (T))

[titled](Plain.md 'T')
`,
		"Notes/Rejected.md": `[url](<https://example.test/Notes/My Spec.md>) [mail](<mailto:Plain>) [host](<//example.test/Notes/Plain.md>)

[escape](<../../Other/Deep Dive.md>) [encoded](<%2e%2e/%2e%2e/Other/Deep Dive.md> "T") [drive](<C:/Other/Deep Dive.md>)

[attached](<Plain.md>"T") [trailing](<Plain.md> junk) [empty](<>) [blank](<  >)
`,
		"Notes/My Spec.md": "# Spec", "Notes/Plain.md": "# Plain", "Notes/Budget#USD plan.md": "Text ^b1", "Other/Deep Dive.md": "# Part One", "Notes.md": "# Folder note",
	} {
		writePublishedTestFile(t, root, name, body)
	}
	vault := obsidian.VaultDefinition{Path: root, Links: obsidian.LinkTypeBoth}
	reader := &obsidian.Note{}
	edges := func(store *semdb.Store) []string {
		t.Helper()
		rows, err := store.GraphDocNoteLinkEdges(ctx)
		require.NoError(t, err)
		var out []string
		for _, row := range rows {
			out = append(out, row.SrcPath+" -> "+row.DstPath+" "+row.Kind)
		}
		return out
	}
	want := []string{
		"Notes/Source.md -> Notes/Budget#USD plan.md note_link:mdlink:embed",
		"Notes/Source.md -> Notes/My Spec.md note_link:mdlink:basic",
		"Notes/Source.md -> Notes/Plain.md note_link:mdlink:basic",
		"Notes/Source.md -> Other/Deep Dive.md note_link:mdlink:heading",
	}

	fresh := openPublishedMetadataStore(t, t.TempDir())
	_, err := testIndexer(t).EnsureIndexed(ctx, vault, reader, fresh)
	require.NoError(t, err)
	require.Equal(t, want, edges(fresh))

	runtime, err := runtimeForProjector(legacyMarkdownProjector{version: "markdown-projection-v9"})
	require.NoError(t, err)
	v9, err := NewIndexer(runtime)
	require.NoError(t, err)
	dbPath := filepath.Join(t.TempDir(), "metadata.db")
	reopen := func(indexer Indexer) (*EnsureResult, []string) {
		t.Helper()
		store, err := sqlitefixture.Open(dbPath)
		require.NoError(t, err)
		defer func() { require.NoError(t, store.Close()) }()
		result, err := indexer.EnsureIndexed(ctx, vault, reader, store)
		require.NoError(t, err)
		return result, edges(store)
	}
	reopen(v9)
	// The v9 resolver left these destinations unresolved, so its stores hold no edges for them.
	store, err := sqlitefixture.Open(dbPath)
	require.NoError(t, err)
	_, err = store.DB().ExecContext(ctx, `DELETE FROM graph_doc_edges`)
	require.NoError(t, err)
	require.NoError(t, store.Close())
	result, got := reopen(v9)
	require.False(t, result.Dirty)
	require.Empty(t, got, "an unchanged projection version keeps the stored edges")

	result, got = reopen(testIndexer(t))
	require.True(t, result.Dirty)
	require.Equal(t, want, got)
	result, got = reopen(testIndexer(t))
	require.False(t, result.Dirty)
	require.Equal(t, want, got)
}

func TestMarkdownPublicationRejectsExplicitPathBasenameFallback(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	for name, body := range map[string]string{
		"docs/engineering/architecture.md":             "[skill](../../pkg/app/cli/init/templates/skills/markdown/rhizome/references/custom-views/experiences.md#change-an-experience-as-one-unit)\n[starter](../../pkg/app/cli/init/templates/starters/README.md)\n[ok](../specs/technical/experiences.md)\n",
		"docs/specs/technical/design-system-parity.md": "---\naliases: [DESIGN-ALIAS]\n---\n[design](../../../DESIGN.md)\n[alias](../../../DESIGN-ALIAS)\n[readme](../../../README.md)\n",
		"docs/specs/technical/experiences.md":          "# Experiences\n",
		"docs/efforts/materials/design.md":             "# Design\n",
		"docs/decisions/README.md":                     "# Decisions\n",
		"docs/guides/README.md":                        "# Guides\n",
	} {
		writePublishedTestFile(t, root, name, body)
	}
	vault := obsidian.VaultDefinition{Path: root, Links: obsidian.LinkTypeBoth}
	reader := &obsidian.Note{}
	store := openPublishedMetadataStore(t, root)
	indexer := testIndexer(t)
	_, err := indexer.EnsureIndexed(ctx, vault, reader, store)
	require.NoError(t, err)
	edges, err := store.GraphDocNoteLinkEdges(ctx)
	require.NoError(t, err)
	require.Equal(t, []semdb.GraphDocEdgeRow{{
		SrcPath: "docs/engineering/architecture.md", DstPath: "docs/specs/technical/experiences.md",
		Kind: "note_link:mdlink:basic", Confidence: semdb.EdgeConfidenceExtracted, ConfidenceScore: 0.9,
	}}, edges)

	// Incremental SyncPaths must match full EnsureIndexed when a bare alias link is added.
	writePublishedTestFile(t, root, "docs/specs/technical/experiences.md", "# Experiences\nSee [bare](DESIGN-ALIAS) and [[missing/design.md]].\n")
	require.NoError(t, indexer.SyncPaths(ctx, vault, reader, store, []string{"docs/specs/technical/experiences.md"}, nil))
	afterSync, err := store.GraphDocNoteLinkEdges(ctx)
	require.NoError(t, err)
	fresh := openPublishedMetadataStore(t, t.TempDir())
	_, err = indexer.EnsureIndexed(ctx, vault, reader, fresh)
	require.NoError(t, err)
	afterRebuild, err := fresh.GraphDocNoteLinkEdges(ctx)
	require.NoError(t, err)
	require.Equal(t, afterRebuild, afterSync)
	require.Equal(t, []semdb.GraphDocEdgeRow{
		{
			SrcPath: "docs/engineering/architecture.md", DstPath: "docs/specs/technical/experiences.md",
			Kind: "note_link:mdlink:basic", Confidence: semdb.EdgeConfidenceExtracted, ConfidenceScore: 0.9,
		},
		{
			SrcPath: "docs/specs/technical/experiences.md", DstPath: "docs/efforts/materials/design.md",
			Kind: "note_link:wikilink:basic", Confidence: semdb.EdgeConfidenceExtracted, ConfidenceScore: 1,
		},
		{
			SrcPath: "docs/specs/technical/experiences.md", DstPath: "docs/specs/technical/design-system-parity.md",
			Kind: "note_link:mdlink:basic", Confidence: semdb.EdgeConfidenceExtracted, ConfidenceScore: 0.9,
		},
	}, afterSync)
}
