package indexing

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	graphindex "github.com/atomicobject/rhizome/pkg/graph/index"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestUnifiedIndexRecomputesGraphAfterCodeRetirement(t *testing.T) {
	for _, removeAll := range []bool{false, true} {
		name := "one file"
		if removeAll {
			name = "all files"
		}
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome"), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome/config.yml"), []byte("code:\n  enabled: true\n  goRoots: [src]\nnoteEmbeddings: {enabled: false}\ncodeEmbeddings: {enabled: false}\n"), 0o600))
			require.NoError(t, os.MkdirAll(filepath.Join(root, "src"), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(root, "src/caller.go"), []byte("package example\nfunc Caller() int { return Target() }\n"), 0o600))
			require.NoError(t, os.WriteFile(filepath.Join(root, "src/target.go"), []byte("package example\nfunc Target() int { return 1 }\n"), 0o600))
			run := func() {
				t.Helper()
				require.NoError(t, runUnifiedCoreForTest(t, t.Context(), UnifiedOptions{
					VaultPath: root, VaultDef: obsidian.VaultDefinition{Root: root},
					NoteMetadata: testkit.NoteMetadataIndexer(t), SkipConfigPersistence: true,
				}))
			}
			run()
			store := openTouchParityStore(t, root)
			before, err := store.GraphDocScoresByPaths(t.Context(), []string{"src/caller.go"})
			require.NoError(t, err)
			require.Contains(t, before, "src/caller.go")
			require.NoError(t, os.Remove(filepath.Join(root, "src/caller.go")))
			if removeAll {
				require.NoError(t, os.Remove(filepath.Join(root, "src/target.go")))
			}
			run()
			scores, err := store.GraphDocScoresByPaths(t.Context(), []string{"src/caller.go", "src/target.go"})
			require.NoError(t, err)
			require.NotContains(t, scores, "src/caller.go", "retired paths must not retain graph scores")
			want, err := graphindex.ComputeDerivedScores(t.Context(), store, graphindex.DocScoresOptions{VaultRoot: root})
			require.NoError(t, err)
			for _, score := range want.Documents {
				got := scores[score.DocPath]
				got.UpdatedAt = score.UpdatedAt
				require.Equal(t, score, got)
			}
			var anchorRows int
			require.NoError(t, store.DB().QueryRowContext(t.Context(), `SELECT count(*) FROM graph_anchor_scores`).Scan(&anchorRows))
			require.Len(t, want.Anchors, anchorRows)
			for _, score := range want.Anchors {
				actual, err := store.AnchorScoresByIDs(t.Context(), []string{score.AnchorID})
				require.NoError(t, err)
				require.Equal(t, score.PageRank, actual[score.AnchorID])
			}
		})
	}
}

func TestUnifiedIndexComputesGraphScoresForLargeMultiSectionNotes(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome/config.yml"), []byte("code:\n  enabled: true\n  goRoots: [src]\nnoteEmbeddings: {enabled: false}\ncodeEmbeddings: {enabled: false}\n"), 0o600))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "notes"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(root, "src"), 0o755))

	writeLargeNote := func(rel, header string) {
		t.Helper()
		var b strings.Builder
		b.WriteString(header)
		b.WriteString("\n\n")
		filler := strings.Repeat("paragraph text with details about architecture and indexing. ", 80)
		for i := range 8 {
			fmt.Fprintf(&b, "## Section %d\n\n%s\n\n", i, filler)
		}
		require.NoError(t, os.WriteFile(filepath.Join(root, rel), []byte(b.String()), 0o600))
	}
	writeLargeNote("notes/hub.md", "# Hub\n\nSee [[target]] and @Worker")
	writeLargeNote("notes/target.md", "# Target\n\nPrimary reference.")
	writeLargeNote("notes/orphan.md", "# Orphan\n\nUnlinked note.")
	require.NoError(t, os.WriteFile(filepath.Join(root, "src/worker.go"), []byte("package example\nfunc Worker() int { return 1 }\n"), 0o600))

	run := func() {
		t.Helper()
		require.NoError(t, runUnifiedCoreForTest(t, t.Context(), UnifiedOptions{
			VaultPath: root, VaultDef: obsidian.VaultDefinition{Root: root, Links: obsidian.LinkTypeBoth},
			NoteMetadata: testkit.NoteMetadataIndexer(t), SkipConfigPersistence: true,
		}))
	}
	run()

	// Edit hub.md to add a link to orphan.md and re-index on the integrated path.
	writeLargeNote("notes/hub.md", "# Hub\n\nSee [[target]], [[orphan]], and @Worker")
	run()

	store := openTouchParityStore(t, root)
	persisted, err := store.GraphDocScores(t.Context())
	require.NoError(t, err)
	want, err := graphindex.ComputeDerivedScores(t.Context(), store, graphindex.DocScoresOptions{VaultRoot: root})
	require.NoError(t, err)
	require.Len(t, persisted, len(want.Documents))

	byPath := make(map[string]int, len(persisted))
	for i := range persisted {
		byPath[persisted[i].DocPath] = i
		require.Equal(t, want.Documents[i].DocPath, persisted[i].DocPath)
		require.Equal(t, want.Documents[i].DocType, persisted[i].DocType)
		require.Equal(t, want.Documents[i].Community, persisted[i].Community)
		require.Equal(t, want.Documents[i].Inbound, persisted[i].Inbound)
		require.Equal(t, want.Documents[i].Outbound, persisted[i].Outbound)
		require.InDelta(t, want.Documents[i].Hub, persisted[i].Hub, 1e-12)
		require.InDelta(t, want.Documents[i].Authority, persisted[i].Authority, 1e-12)
	}
	require.Contains(t, byPath, "notes/hub.md")
	require.Contains(t, byPath, "notes/target.md")
	require.Contains(t, byPath, "notes/orphan.md")
	require.Contains(t, byPath, "src/worker.go")
	require.GreaterOrEqual(t, persisted[byPath["notes/hub.md"]].Outbound, 2)
	require.Equal(t, 1, persisted[byPath["notes/orphan.md"]].Inbound)
}
