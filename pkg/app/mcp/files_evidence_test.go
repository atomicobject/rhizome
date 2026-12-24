package mcp

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestFilesEvidenceAfterEditAndDeletion(t *testing.T) {
	t.Parallel()
	cfg := newCodeFilesConfig(t, nil)
	path := filepath.Join(cfg.VaultPath, "Draft [x].md")
	removed := filepath.Join(cfg.VaultPath, "removed.md")
	const original = "---\nstatus: accepted\ntags: [first]\n---\nold"
	const changed = "---\nstatus: rejected\ntags: [later]\n---\nnew"
	require.NoError(t, os.WriteFile(path, []byte(original), 0o600))
	require.NoError(t, os.WriteFile(removed, []byte("past"), 0o600))
	index := func() {
		t.Helper()
		_, err := cfg.NoteMetadata.EnsureIndexed(t.Context(), cfg.VaultDef, &obsidian.Note{}, cfg.IntelStore)
		require.NoError(t, err)
	}
	index()
	require.NoError(t, os.WriteFile(path, []byte(changed), 0o600))
	require.NoError(t, os.Remove(removed))

	args := map[string]any{"inputs": []any{"./Draft [x].md", "removed.md"}, "includeFrontmatter": true}
	got := callFilesTool(t, cfg, args)
	require.Equal(t, []int{1}, got.UnmatchedInputIndexes)
	require.Equal(t, 1, got.Total)
	require.Zero(t, got.Remaining)
	require.Len(t, got.Files, 1)
	require.Equal(t, changed, got.Files[0].Content)
	require.Equal(t, "accepted", got.Files[0].Frontmatter["status"])
	require.Equal(t, "differs_from_live", got.Files[0].MetadataStatus)
	require.Len(t, got.Warnings, 2)
	require.Equal(t, "files_unmatched_inputs", got.Warnings[0].Code)
	require.Equal(t, "files_metadata_mismatch", got.Warnings[1].Code)

	args["includeContent"] = false
	require.Equal(t, "unverified", callFilesTool(t, cfg, args).Files[0].MetadataStatus)
	index()
	args["includeContent"] = true
	args["budgetChars"] = 8
	got = callFilesTool(t, cfg, args)
	require.Equal(t, []int{1}, got.UnmatchedInputIndexes)
	require.Len(t, got.Warnings, 1)
	require.Equal(t, "files_unmatched_inputs", got.Warnings[0].Code)
	require.True(t, got.Files[0].ContentTruncated)
	require.Equal(t, "matches_live", got.Files[0].MetadataStatus)
	require.Equal(t, "rejected", got.Files[0].Frontmatter["status"])
}

func TestFilesEvidenceUsesVisibleMatchesBeforePaging(t *testing.T) {
	t.Parallel()
	cfg := newCodeFilesConfig(t, map[string]string{"src/a.go": "a", "src/b.go": "b"})
	args := map[string]any{"inputs": []any{"src", "src/a.go", "src/b.go", "absent.go", "absent.go"}, "limit": 1}
	first := callFilesTool(t, cfg, args)
	require.Equal(t, []int{3, 4}, first.UnmatchedInputIndexes)
	require.Equal(t, 1, first.Remaining)
	last := callFilesTool(t, cfg, map[string]any{"continuationToken": first.ContinuationToken})
	require.Equal(t, first.UnmatchedInputIndexes, last.UnmatchedInputIndexes)
	require.Zero(t, last.Remaining)
	for _, inputs := range [][]any{{"*"}, {"src/*.go"}, {"find:other"}, {"note.md", "AND", "tag:other"}, {"NOT", "missing.md"}} {
		got := callFilesTool(t, cfg, map[string]any{"inputs": inputs})
		require.Empty(t, got.UnmatchedInputIndexes, "%v", inputs)
	}
}

func TestFilesEvidenceDoesNotDiscloseWhyAnInputWasUnmatched(t *testing.T) {
	t.Parallel()
	cfg := newCodeFilesConfig(t, nil)
	root := cfg.VaultPath
	require.NoError(t, os.WriteFile(filepath.Join(root, "hidden.md"), []byte("---\ntags: [private]\n---\nrestricted"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".gitignore"), []byte("ignored.md\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "ignored.md"), []byte("restricted"), 0o600))
	_, err := cfg.NoteMetadata.EnsureIndexed(t.Context(), cfg.VaultDef, &obsidian.Note{}, cfg.IntelStore)
	require.NoError(t, err)
	cfg.SuppressedTags = []string{"private"}
	for _, input := range []string{"hidden.md", "ignored.md", "absent.md", "Gone [x].md", "Why?.md", "unknown.xyz", "../outside.md"} {
		got := callFilesTool(t, cfg, map[string]any{"inputs": []any{input}})
		require.Empty(t, got.Files, input)
		require.Equal(t, []int{0}, got.UnmatchedInputIndexes, input)
		require.Zero(t, got.Total)
		require.Len(t, got.Warnings, 1)
		require.Equal(t, "files_unmatched_inputs", got.Warnings[0].Code)
	}
}

func TestFilesEvidenceDistinguishesUnavailableMetadataFromEmptyContent(t *testing.T) {
	t.Parallel()
	cfg := newCodeFilesConfig(t, nil)
	require.NoError(t, os.WriteFile(filepath.Join(cfg.VaultPath, "note.md"), nil, 0o600))
	got := callFilesTool(t, cfg, map[string]any{"inputs": []any{"note.md"}})
	require.Empty(t, got.UnmatchedInputIndexes)
	require.Empty(t, got.Warnings)
	require.Len(t, got.Files, 1)
	require.Empty(t, got.Files[0].ContentOmittedReason)
	require.Equal(t, "unavailable", got.Files[0].MetadataStatus)
}
