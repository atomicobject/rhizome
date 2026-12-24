package operations

import (
	"context"
	"github.com/atomicobject/rhizome/internal/testkit"
	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	vaultgraph "github.com/atomicobject/rhizome/pkg/graph"
	graphindex "github.com/atomicobject/rhizome/pkg/graph/index"
	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/testutil/sqlitefixture"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/mattn/go-sqlite3"
	"github.com/stretchr/testify/require"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

type memoryNoteReader struct {
	entries []testNoteEntry
}

func (n *memoryNoteReader) GetContents(_ obsidian.VaultDefinition, notePath string) (string, error) {
	for _, entry := range n.entries {
		if entry.Path == notePath {
			return entry.Content, nil
		}
	}
	return "", os.ErrNotExist
}

func (n *memoryNoteReader) GetNotesList(_ obsidian.VaultDefinition) ([]string, error) {
	out := make([]string, 0, len(n.entries))
	for _, entry := range n.entries {
		out = append(out, entry.Path)
	}
	return out, nil
}

func (n *memoryNoteReader) GetModTime(_ obsidian.VaultDefinition, notePath string) (time.Time, error) {
	for _, entry := range n.entries {
		if entry.Path == notePath {
			return entry.ModTime, nil
		}
	}
	return time.Time{}, os.ErrNotExist
}

func (n *memoryNoteReader) Title(path string) (string, bool) {
	base := filepath.Base(path)
	return strings.TrimSuffix(base, filepath.Ext(base)), true
}

func TestPersistedGraphSnapshotSupportsMarkdownBacklinksAndSuppressedTags(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "config.yml"), []byte("notes: {}\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "target.md"), []byte("# Target\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "ref-keep.md"), []byte("[target](target.md)\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "ref-hide.md"), []byte("#no-prompt\n[target](target.md)\n"), 0o644))
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()
	_, err = testkit.NoteMetadataIndexer(t).EnsureIndexed(context.Background(), obsidian.VaultDefinition{Name: "vault", Path: root, Links: obsidian.LinkTypeBoth}, &obsidian.Note{}, store)
	require.NoError(t, err)

	vaultDef := obsidian.VaultDefinition{Name: "vault", Path: root, Links: obsidian.LinkTypeBoth}
	persisted, cleanup, err := loadPersistedGraphSnapshotWithStore(vaultDef, &obsidian.Note{}, testkit.NoteMetadataIndexer(t), store, MetadataStoreFallbackOpen)
	require.NoError(t, err)
	require.NotNil(t, persisted)
	if cleanup != nil {
		defer cleanup()
	}

	backlinks := vaultgraph.CollectBacklinksFromGraph(persisted, []string{"target.md"}, []string{"no-prompt"})
	require.Contains(t, backlinks, "target.md")
	require.Len(t, backlinks["target.md"], 1)
	require.Equal(t, "ref-keep.md", backlinks["target.md"][0].Referrer)
	require.Equal(t, markdownsyntax.BacklinkTypeBasic, backlinks["target.md"][0].LinkType)
}

func TestGraphAnalysisPersistedConsumerMatchesLiveStructure(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	vault := &fixedVault{
		def:  obsidian.VaultDefinition{Name: "vault", Path: root, Links: obsidian.LinkTypeBoth},
		name: "vault",
	}
	note := &memoryNoteReader{
		entries: []testNoteEntry{
			{Path: "alpha.md", Content: "[[beta]]", ModTime: time.Unix(10, 0)},
			{Path: "beta.md", Content: "[[alpha]]", ModTime: time.Unix(11, 0)},
			{Path: "orphan.md", Content: "", ModTime: time.Unix(12, 0)},
		},
	}
	store := seedGraphMetadataStore(t, root, note)
	defer func() { _ = store.Close() }()

	persisted, err := GraphAnalysis(vault, note, GraphAnalysisParams{SessionStore: store, NoteMetadata: testkit.NoteMetadataIndexer(t)})
	require.NoError(t, err)
	live, err := vaultgraph.ComputeGraphAnalysis(vault.def, note, vaultgraph.GraphAnalysisOptions{
		WikilinkOptions:    markdownsyntax.DefaultWikilinkOptions,
		IncludeDocsInGraph: true,
		DocMinBytes:        200,
		RecencyCascade:     true,
		RecencyCascadeSet:  true,
	})
	require.NoError(t, err)

	require.Equal(t, live.Stats, persisted.Stats)
	require.Equal(t, 1, persisted.Nodes["alpha.md"].Outbound)
	require.Equal(t, 1, persisted.Nodes["beta.md"].Inbound)
	require.Equal(t, 0, persisted.Nodes["orphan.md"].Outbound)
	for path, liveNode := range live.Nodes {
		persistedNode, ok := persisted.Nodes[path]
		require.True(t, ok, path)
		require.Equal(t, liveNode.Inbound, persistedNode.Inbound, path)
		require.Equal(t, liveNode.Outbound, persistedNode.Outbound, path)
		require.Equal(t, liveNode.Neighbors, persistedNode.Neighbors, path)
	}
}

func TestGraphAnalysisUsesSuppliedManagedReadOnlySnapshot(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	vault := &fixedVault{
		def:  obsidian.VaultDefinition{Name: "vault", Path: root, Links: obsidian.LinkTypeBoth},
		name: "vault",
	}
	indexed := &memoryNoteReader{entries: []testNoteEntry{
		{Path: "alpha.md", Content: "[[beta]]", ModTime: time.Unix(10, 0)},
		{Path: "beta.md", Content: "", ModTime: time.Unix(11, 0)},
	}}
	store := seedGraphMetadataStore(t, root, indexed)
	require.NoError(t, store.Close())

	indexPath := filepath.Join(root, ".rhizome", "db.sqlite")
	before, err := os.ReadFile(indexPath)
	require.NoError(t, err)
	readOnly, err := semdb.OpenReadOnlyExisting(indexPath, ctx, sqliteutil.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = readOnly.Close() })

	live := &memoryNoteReader{entries: []testNoteEntry{
		{Path: "alpha.md", Content: "", ModTime: time.Unix(20, 0)},
		{Path: "beta.md", Content: "", ModTime: time.Unix(21, 0)},
	}}
	analysis, err := GraphAnalysis(vault, live, GraphAnalysisParams{
		SessionStore:          readOnly,
		NoteMetadata:          testkit.NoteMetadataIndexer(t),
		MetadataStoreFallback: MetadataStoreFallbackLive,
	})
	require.NoError(t, err)
	require.Equal(t, 1, analysis.Nodes["alpha.md"].Outbound, "must use the supplied persisted snapshot instead of live notes")
	require.Equal(t, 1, analysis.Nodes["beta.md"].Inbound)
	after, err := os.ReadFile(indexPath)
	require.NoError(t, err)
	require.Equal(t, before, after, "managed read-only graph analysis must not write the index")
}

func TestGraphAnalysisManagedReaderWithoutSnapshotFallsBackToLive(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	vault := &fixedVault{def: obsidian.VaultDefinition{Name: "vault", Path: root, Links: obsidian.LinkTypeBoth}, name: "vault"}
	store, err := sqlitefixture.Open(filepath.Join(root, "graph.sqlite"))
	require.NoError(t, err)
	require.NoError(t, store.Close())
	before, err := os.ReadFile(filepath.Join(root, "graph.sqlite"))
	require.NoError(t, err)
	readOnly, err := semdb.OpenReadOnlyExisting(filepath.Join(root, "graph.sqlite"), ctx, sqliteutil.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = readOnly.Close() })

	live := &memoryNoteReader{entries: []testNoteEntry{
		{Path: "alpha.md", Content: "[[beta]]", ModTime: time.Unix(10, 0)},
		{Path: "beta.md", Content: "", ModTime: time.Unix(11, 0)},
	}}
	analysis, err := GraphAnalysis(vault, live, GraphAnalysisParams{
		SessionStore:          readOnly,
		NoteMetadata:          testkit.NoteMetadataIndexer(t),
		MetadataStoreFallback: MetadataStoreFallbackLive,
	})
	require.NoError(t, err)
	require.NotNil(t, analysis)
	require.Contains(t, analysis.Nodes, "alpha.md")
	require.Equal(t, 1, analysis.Nodes["alpha.md"].Outbound)
	require.Equal(t, 1, analysis.Nodes["beta.md"].Inbound)
	after, err := os.ReadFile(filepath.Join(root, "graph.sqlite"))
	require.NoError(t, err)
	require.Equal(t, before, after, "live fallback must not write the managed store")
}

func TestGraphAnalysisManagedReaderLoadErrorReturnsUnavailable(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	vault := &fixedVault{def: obsidian.VaultDefinition{Name: "vault", Path: root, Links: obsidian.LinkTypeBoth}, name: "vault"}
	store, err := sqlitefixture.Open(filepath.Join(root, "graph.sqlite"))
	require.NoError(t, err)
	require.NoError(t, store.Close())

	analysis, err := GraphAnalysis(vault, &memoryNoteReader{}, GraphAnalysisParams{
		SessionStore:          store,
		NoteMetadata:          testkit.NoteMetadataIndexer(t),
		MetadataStoreFallback: MetadataStoreFallbackLive,
	})
	require.Nil(t, analysis)
	require.ErrorIs(t, err, ErrManagedGraphSnapshotUnavailable)
}

func TestGraphAnalysisWithoutManagedReaderFallsBackToLive(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	vault := &fixedVault{def: obsidian.VaultDefinition{Name: "vault", Path: root, Links: obsidian.LinkTypeBoth}, name: "vault"}
	live := &memoryNoteReader{entries: []testNoteEntry{
		{Path: "alpha.md", Content: "[[beta]]", ModTime: time.Unix(10, 0)},
		{Path: "beta.md", Content: "", ModTime: time.Unix(11, 0)},
	}}
	analysis, err := GraphAnalysis(vault, live, GraphAnalysisParams{MetadataStoreFallback: MetadataStoreFallbackLive})
	require.NoError(t, err)
	require.Equal(t, 1, analysis.Nodes["alpha.md"].Outbound)
}

func TestDocGraphAnalysisManagedReadOnlySkipsMaterializationForDriftedEntries(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "config.yml"), []byte("notes: {}\n"), 0o644))
	alphaPath := filepath.Join(root, "Alpha.md")
	require.NoError(t, os.WriteFile(alphaPath, []byte("# Alpha\n\nOriginal indexed entry.\n"), 0o644))
	vault := &fixedVault{def: obsidian.VaultDefinition{Name: "vault", Path: root}, name: "vault"}

	indexPath := filepath.Join(root, ".rhizome", "db.sqlite")
	writable, err := sqlitefixture.Open(indexPath)
	require.NoError(t, err)
	require.NoError(t, writable.ReplaceGraphDocScores(ctx, []semdb.GraphDocScore{{
		DocPath: "Alpha.md", DocType: "note", Authority: 1,
	}}))
	require.NoError(t, writable.Close())
	require.NoError(t, os.WriteFile(alphaPath, []byte("# Alpha\n\nThis entry changed after graph scoring.\n"), 0o644))
	before, err := os.ReadFile(indexPath)
	require.NoError(t, err)

	readOnly, err := semdb.OpenReadOnlyExisting(indexPath, ctx, sqliteutil.Options{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = readOnly.Close() })
	analysis, err := DocGraphAnalysis(ctx, vault, &obsidian.Note{}, DocGraphAnalysisParams{
		NoteMetadata:          testkit.NoteMetadataIndexer(t),
		IntelStore:            readOnly,
		MetadataStoreFallback: MetadataStoreFallbackLive,
		WikilinkOptions:       markdownsyntax.DefaultWikilinkOptions,
	})
	require.NoError(t, err)
	require.Contains(t, analysis.Nodes, "Alpha.md")
	after, err := os.ReadFile(indexPath)
	require.NoError(t, err)
	require.Equal(t, before, after, "managed read-only community analysis must not materialize graph scores")
}

func TestApplyCodeRefAuthorityBoostUsesOccurrenceCounts(t *testing.T) {
	t.Parallel()
	analysis := &vaultgraph.GraphAnalysis{
		Nodes: map[string]vaultgraph.GraphNode{
			"docs/spec.md":  {Path: "docs/spec.md", Authority: 2.0},
			"docs/other.md": {Path: "docs/other.md", Authority: 2.0},
		},
	}
	boosted := ApplyCodeRefAuthorityBoost(analysis, map[string]int{
		"docs/spec.md":    3,
		"docs/other.md":   0,
		"docs/missing.md": 5,
	})
	require.Equal(t, 1, boosted)
	require.Equal(t, 3, analysis.Nodes["docs/spec.md"].ExternalRefCount)
	require.InDelta(t, 2.0*(1.0+0.1*math.Log1p(3)), analysis.Nodes["docs/spec.md"].Authority, 1e-9)
	require.Equal(t, 0, analysis.Nodes["docs/other.md"].ExternalRefCount)
	require.InDelta(t, 2.0, analysis.Nodes["docs/other.md"].Authority, 1e-9)
}

func seedGraphMetadataStore(t *testing.T, root string, note obsidian.NoteReader) *semdb.Store {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "config.yml"), []byte("notes: {}\n"), 0o644))
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	_, err = testkit.NoteMetadataIndexer(t).EnsureIndexed(context.Background(), obsidian.VaultDefinition{Name: "vault", Path: root, Links: obsidian.LinkTypeBoth}, note, store)
	require.NoError(t, err)
	return store
}

func TestEnsureDocScoresDoesNotReadSectionBodiesWhenSectionsExist(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	note := &memoryNoteReader{
		entries: []testNoteEntry{
			{Path: "alpha.md", Content: "# Alpha\n\n[[beta]]\n", ModTime: time.Unix(10, 0)},
			{Path: "beta.md", Content: "# Beta\n\nBody.\n", ModTime: time.Unix(11, 0)},
		},
	}
	store := seedGraphMetadataStore(t, root, note)
	t.Cleanup(func() { _ = store.Close() })

	largeBody := strings.Repeat("x", 16*1024)
	require.NoError(t, store.ReplaceIntelDocSections(ctx, "alpha.md", []codeanchor.IntelDocSection{{
		SectionID: "alpha.md#s0", Path: "alpha.md", Title: "Alpha", Level: 1,
		StartByte: 0, EndByte: int64(len(largeBody)), Content: largeBody, Fingerprint: "fp-a", UpdatedAt: 10,
	}}, nil, nil))
	require.NoError(t, store.ReplaceIntelDocSections(ctx, "beta.md", []codeanchor.IntelDocSection{{
		SectionID: "beta.md#s0", Path: "beta.md", Title: "Beta", Level: 1,
		StartByte: 0, EndByte: int64(len(largeBody)), Content: largeBody, Fingerprint: "fp-b", UpdatedAt: 11,
	}}, nil, nil))

	store.DB().SetMaxOpenConns(1)
	conn, err := store.DB().Conn(ctx)
	require.NoError(t, err)
	var (
		mu       sync.Mutex
		readCols = map[string]struct{}{}
	)
	require.NoError(t, conn.Raw(func(driverConn any) error {
		sc, ok := driverConn.(*sqlite3.SQLiteConn)
		require.True(t, ok)
		sc.RegisterAuthorizer(func(action int, arg1, arg2, _ string) int {
			if action == sqlite3.SQLITE_READ && strings.EqualFold(arg1, "intel_doc_sections") && arg2 != "" {
				mu.Lock()
				readCols[strings.ToLower(arg2)] = struct{}{}
				mu.Unlock()
			}
			return sqlite3.SQLITE_OK
		})
		return nil
	}))
	require.NoError(t, conn.Close())
	t.Cleanup(func() {
		if c, err := store.DB().Conn(context.Background()); err == nil {
			_ = c.Raw(func(driverConn any) error {
				if sc, ok := driverConn.(*sqlite3.SQLiteConn); ok {
					sc.RegisterAuthorizer(nil)
				}
				return nil
			})
			_ = c.Close()
		}
	})

	vaultDef := obsidian.VaultDefinition{Name: "vault", Path: root, Links: obsidian.LinkTypeBoth}
	require.NoError(t, EnsureDocScores(ctx, testkit.NoteMetadataIndexer(t), vaultDef, note, store, graphindex.DocScoresOptions{
		WikilinkOptions: markdownsyntax.DefaultWikilinkOptions,
		VaultRoot:       root,
	}))

	mu.Lock()
	cols := make([]string, 0, len(readCols))
	for c := range readCols {
		cols = append(cols, c)
	}
	mu.Unlock()
	sort.Strings(cols)
	require.Contains(t, cols, "path", "authorizer must observe intel_doc_sections.path read")
	for _, col := range cols {
		require.True(t, slices.Contains([]string{"id", "path"}, col),
			"EnsureDocScores read disallowed intel_doc_sections column %q (all read columns: %v)", col, cols)
	}

	scores, err := store.GraphDocScoresByPaths(ctx, []string{"alpha.md", "beta.md"})
	require.NoError(t, err)
	require.Contains(t, scores, "alpha.md")
	require.Contains(t, scores, "beta.md")
	require.Equal(t, 1, scores["alpha.md"].Outbound)
	require.Equal(t, 1, scores["beta.md"].Inbound)

	// When intel_doc_sections is empty, EnsureDocScores ingests entries before computing scores.
	emptyRoot := t.TempDir()
	emptyStore := seedGraphMetadataStore(t, emptyRoot, note)
	t.Cleanup(func() { _ = emptyStore.Close() })
	has, err := emptyStore.HasIntelDocSections(ctx)
	require.NoError(t, err)
	require.False(t, has)
	emptyVaultDef := obsidian.VaultDefinition{Name: "vault", Path: emptyRoot, Links: obsidian.LinkTypeBoth}
	require.NoError(t, EnsureDocScores(ctx, testkit.NoteMetadataIndexer(t), emptyVaultDef, note, emptyStore, graphindex.DocScoresOptions{
		WikilinkOptions: markdownsyntax.DefaultWikilinkOptions,
		VaultRoot:       emptyRoot,
	}))
	has, err = emptyStore.HasIntelDocSections(ctx)
	require.NoError(t, err)
	require.True(t, has)
	emptyScores, err := emptyStore.GraphDocScoresByPaths(ctx, []string{"alpha.md", "beta.md"})
	require.NoError(t, err)
	require.Contains(t, emptyScores, "alpha.md")
	require.Contains(t, emptyScores, "beta.md")
}
