package store

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/stretchr/testify/require"
)

func TestNotePathsByLinkKeysAndAliasKeys(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "backlink-candidates.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	// Unready metadata state must return empty results.
	got, err := store.NotePathsByLinkKeys(ctx, []string{"foo"})
	require.NoError(t, err)
	require.Empty(t, got)
	gotAlias, err := store.NoteAliasPathsByKeys(ctx, []string{"spec-001"})
	require.NoError(t, err)
	require.Empty(t, gotAlias)

	require.NoError(t, store.ReplaceNoteMetadataSnapshot(ctx, NoteMetadataSnapshot{
		State: NoteMetadataState{Ready: true, LoadedAt: 1},
		Notes: []NoteMetadataRow{
			{Path: "a/Foo.md"},
			{Path: "b/foo.md"},
			{Path: "notes/Cafe\u0301.md"},
			{Path: "releases/v1.2.md"},
			{Path: "specs/design.md"},
			{Path: "other.md"},
		},
		PropertyValues: []NotePropertyValueRow{
			{
				NotePath:     "specs/design.md",
				PropertyName: "aliases",
				Source:       NotePropertySourceFrontmatter,
				ValueText:    "SPEC-001",
				ValueNorm:    paths.LinkKey("SPEC-001"),
				ValueKind:    NotePropertyValueString,
			},
			{
				NotePath:     "other.md",
				PropertyName: "aliases",
				Source:       NotePropertySourceInline,
				ValueText:    "SPEC-001",
				ValueNorm:    paths.LinkKey("SPEC-001"),
				ValueKind:    NotePropertyValueString,
			},
			{
				NotePath:     "other.md",
				PropertyName: "aliases",
				Source:       NotePropertySourceFrontmatter,
				ValueText:    "2024",
				ValueNorm:    paths.LinkKey("2024"),
				ValueKind:    NotePropertyValueInt,
			},
		},
	}))

	got, err = store.NotePathsByLinkKeys(ctx, []string{
		paths.LinkKey("FOO"),
		paths.LinkKey("CAFÉ"),
		paths.LinkKey("v1.2"),
	})
	require.NoError(t, err)
	require.Equal(t, []string{"a/Foo.md", "b/foo.md", "notes/Cafe\u0301.md", "releases/v1.2.md"}, got)

	gotAlias, err = store.NoteAliasPathsByKeys(ctx, []string{paths.LinkKey("SPEC-001"), paths.LinkKey("2024")})
	require.NoError(t, err)
	require.Equal(t, []string{"specs/design.md"}, gotAlias, "inline and non-string alias rows must not match frontmatter string alias lookup")

	byPath, err := store.NoteAliasesByPaths(ctx, []string{"specs/design.md", "other.md", "missing.md"})
	require.NoError(t, err)
	require.Equal(t, map[string][]string{"specs/design.md": {"SPEC-001"}}, byPath)

	allAliases, err := store.CurrentNoteAliases(ctx)
	require.NoError(t, err)
	require.Equal(t, map[string][]string{"specs/design.md": {"SPEC-001"}}, allAliases)

	existing, err := store.ExistingIndexedNotePaths(ctx, []string{"specs/design.md", "other.md", "missing.md"})
	require.NoError(t, err)
	require.Equal(t, map[string]struct{}{
		"specs/design.md": {},
		"other.md":        {},
	}, existing)
}

func TestNotePathsByLinkKeysHasNoSilentCap(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "backlink-candidates-nocap.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	const total = 620
	notes := make([]NoteMetadataRow, 0, total)
	aliases := make([]NotePropertyValueRow, 0, total)
	want := make([]string, 0, total)
	for i := 0; i < total; i++ {
		p := fmt.Sprintf("dir-%04d/shared.md", i)
		notes = append(notes, NoteMetadataRow{Path: p})
		aliases = append(aliases, NotePropertyValueRow{
			NotePath:     p,
			PropertyName: "aliases",
			Source:       NotePropertySourceFrontmatter,
			ValueText:    "COMMON-ALIAS",
			ValueNorm:    paths.LinkKey("COMMON-ALIAS"),
			ValueKind:    NotePropertyValueString,
		})
		want = append(want, p)
	}
	require.NoError(t, store.ReplaceNoteMetadataSnapshot(ctx, NoteMetadataSnapshot{
		State:          NoteMetadataState{Ready: true, LoadedAt: 1},
		Notes:          notes,
		PropertyValues: aliases,
	}))

	gotPaths, err := store.NotePathsByLinkKeys(ctx, []string{"shared"})
	require.NoError(t, err)
	require.Equal(t, want, gotPaths)

	gotAliases, err := store.NoteAliasPathsByKeys(ctx, []string{"common-alias"})
	require.NoError(t, err)
	require.Equal(t, want, gotAliases)
}

func TestBacklinkCandidateQueriesSeekIndexesAtLargeBatch(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "backlink-plans.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	const total = 1200
	notes := make([]NoteMetadataRow, 0, total)
	edges := make([]GraphDocEdgeRow, 0, total)
	aliases := make([]NotePropertyValueRow, 0, total)
	for i := 0; i < total; i++ {
		p := fmt.Sprintf("notes/n-%04d.md", i)
		dst := fmt.Sprintf("notes/n-%04d.md", (i+1)%total)
		notes = append(notes, NoteMetadataRow{Path: p})
		edges = append(edges, GraphDocEdgeRow{SrcPath: p, DstPath: dst, Kind: GraphDocEdgeKindWikilink})
		aliases = append(aliases, NotePropertyValueRow{
			NotePath:     p,
			PropertyName: "aliases",
			Source:       NotePropertySourceFrontmatter,
			ValueText:    fmt.Sprintf("ALIAS-%04d", i),
			ValueNorm:    fmt.Sprintf("alias-%04d", i),
			ValueKind:    NotePropertyValueString,
		})
	}
	require.NoError(t, store.ReplaceNoteMetadataSnapshot(ctx, NoteMetadataSnapshot{
		State:          NoteMetadataState{Ready: true, LoadedAt: 1},
		Notes:          notes,
		PropertyValues: aliases,
		WikilinkEdges:  edges,
	}))

	var propID int64
	require.NoError(t, store.db.QueryRowContext(ctx, `SELECT property_id FROM property_keys WHERE property_name = 'aliases'`).Scan(&propID))

	const batchN = 250
	holders := strings.TrimSuffix(strings.Repeat("?,", batchN), ",")
	keyArgs := make([]any, batchN)
	pathArgs := make([]any, batchN)
	aliasArgs := make([]any, 0, batchN+3)
	for i := 0; i < batchN; i++ {
		keyArgs[i] = fmt.Sprintf("n-%04d", i)
		pathArgs[i] = fmt.Sprintf("notes/n-%04d.md", i)
		aliasArgs = append(aliasArgs, fmt.Sprintf("alias-%04d", i))
	}
	aliasArgs = append(aliasArgs, propID, int(NotePropertySourceFrontmatter), int(NotePropertyValueString))

	for _, analyzed := range []bool{false, true} {
		if analyzed {
			_, err := store.db.ExecContext(ctx, "ANALYZE")
			require.NoError(t, err)
		}
		t.Run(fmt.Sprintf("analyzed=%v", analyzed), func(t *testing.T) {
			fullPlan := explainQueryPlan(t, store, notePathsByLinkKeysSQL("note_key_full", batchN), keyArgs)
			require.Contains(t, fullPlan, "SEARCH n USING INDEX idx_notes_note_key_full")
			require.NotContains(t, fullPlan, "SCAN n")
			require.NotContains(t, fullPlan, "AUTOMATIC")

			basePlan := explainQueryPlan(t, store, notePathsByLinkKeysSQL("note_key_base", batchN), keyArgs)
			require.Contains(t, basePlan, "SEARCH n USING INDEX idx_notes_note_key_base")
			require.NotContains(t, basePlan, "SCAN n")
			require.NotContains(t, basePlan, "AUTOMATIC")

			aliasPlan := explainQueryPlan(t, store, noteAliasPathsByKeysSQL(batchN), aliasArgs)
			require.Contains(t, aliasPlan, "SEARCH pv USING INDEX idx_note_property_values_lookup")
			require.NotContains(t, aliasPlan, "SCAN pv")
			require.NotContains(t, aliasPlan, "SCAN n")
			require.NotContains(t, aliasPlan, "AUTOMATIC")

			for _, nPaths := range []int{8, batchN} {
				existsPlan := explainQueryPlan(t, store, existingIndexedNotePathsSQL(nPaths), pathArgs[:nPaths])
				require.Contains(t, existsPlan, "SEARCH n USING")
				require.Contains(t, existsPlan, "(path=?)")
				require.NotContains(t, existsPlan, "idx_notes_indexed_at")
				require.NotContains(t, existsPlan, "SCAN n")
				require.NotContains(t, existsPlan, "AUTOMATIC")

				byPathArgs := make([]any, 0, nPaths+3)
				byPathArgs = append(byPathArgs, pathArgs[:nPaths]...)
				byPathArgs = append(byPathArgs, propID, int(NotePropertySourceFrontmatter), int(NotePropertyValueString))
				byPathPlan := explainQueryPlan(t, store, noteAliasesByPathsSQL(nPaths), byPathArgs)
				require.Contains(t, byPathPlan, "SEARCH n USING")
				require.Contains(t, byPathPlan, "SEARCH pv USING INDEX idx_note_property_values_note")
				require.NotContains(t, byPathPlan, "idx_note_property_values_lookup")
				require.NotContains(t, byPathPlan, "SCAN pv")
				require.NotContains(t, byPathPlan, "SCAN n")
				require.NotContains(t, byPathPlan, "AUTOMATIC")
			}

			edgePlan := explainQueryPlan(t, store, `SELECT DISTINCT src_path FROM graph_doc_edges WHERE dst_path IN (`+holders+`) AND (kind IN ('wikilink','mdlink') OR kind GLOB 'note_link:*')`, pathArgs)
			require.Contains(t, edgePlan, "SEARCH graph_doc_edges USING COVERING INDEX idx_graph_doc_edges_dst")
			require.NotContains(t, edgePlan, "SCAN graph_doc_edges")
			require.NotContains(t, edgePlan, "AUTOMATIC")
		})
	}
}
