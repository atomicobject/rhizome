package noderead

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

const linkCandidateSchema = `
type Spec @node(paths: ["specs/*.md"]) {
  id: String @field(source: "id") @identifier(preferred: true)
}
`

func linkCandidateFiles() map[string]string {
	return map[string]string{
		"notes/target.md":       "---\naliases:\n  - Single Alias\n  - Étude Alias\n---\n# Target\n",
		"notes/shared-a.md":     "---\naliases:\n  - Shared Alias\n  - Cased Alias\n---\n# A\n",
		"other/shared-b.md":     "---\naliases:\n  - Shared Alias\n  - CASED ALIAS\n---\n# B\n",
		"folder_a/Collision.md": "# A\n\n## Sec\n",
		"folder_b/Collision.md": "# B\n\n## Sec\n",
		"ExactShadow.md":        "# Shadow\n\n## Sec\n",
		"notes/shadowed.md":     "---\naliases:\n  - ExactShadow\n  - Collision\n---\n# Shadowed\n",
		"root.md":               "# Root\n",
		"notes/root.md":         "# Nested root\n",
		"notes/v1.2.md":         "# Dotted\n\n## Sec\n",
		"notes/C#.md":           "# C sharp\n",
		"notes/renamed.md":      "---\naliases:\n  - Old Name\n---\n# Renamed\n",
		"notes/referrer.md":     "[[Old Name]] [[New Name]]\n",
		"specs/widget.md":       "---\nid: SPEC-9001\n---\n# Widget\n\n## Details\n",
		"pages/report.html":     "<html><head><title>Report</title></head><body><h1>Report</h1></body></html>",
		"notes/num-only.md":     "---\naliases:\n  - 2024\n---\n# Numeric Alias\n",
		"notes/str-year.md":     "---\naliases:\n  - \"2025\"\n---\n# String Year\n",
		"notes/num-year.md":     "---\naliases:\n  - 2025\n---\n# Numeric Year\n",
	}
}

// resolvedAndCandidatePaths flattens a result for comparison. A target no note
// claims comes back under its authored name.
func resolvedAndCandidatePaths(result ResolveResult) (resolved, candidates []string) {
	for _, node := range result.Resolved {
		target := node.Ref.NotePath
		if node.Ref.Fragment != "" {
			target += "#" + node.Ref.Fragment
		}
		resolved = append(resolved, target)
	}
	for _, diagnostic := range result.Diagnostics {
		for _, candidate := range diagnostic.Candidates {
			candidates = append(candidates, candidate.NotePath)
		}
	}
	return resolved, candidates
}

// requireResolveMatchesFullInventory resolves one input against bounded
// candidates and against every note and alias, and requires equal results.
func requireResolveMatchesFullInventory(t *testing.T, service *Service, store *countingPathResolveStore, options ScopeOptions, fromPath, input string) ResolveResult {
	t.Helper()
	ctx := context.Background()
	request := ResolveRequest{
		Targets:  []NodeTarget{{Input: input}},
		FromPath: fromPath,
		Hydrate:  HydrateOptions{Profile: HydrateSummary},
	}
	fullScope := service.NewScope(options)
	_, err := fullScope.notePathCache(ctx)
	require.NoError(t, err)
	want, wantErr := fullScope.Resolve(ctx, request)

	store.pathCalls.Store(0)
	store.aliasCalls.Store(0)
	got, err := service.NewScope(options).Resolve(ctx, request)
	require.Equal(t, wantErr, err, "%s from %q", input, fromPath)
	require.Equal(t, want, got, "%s from %q", input, fromPath)
	require.Zero(t, store.pathCalls.Load(), "%s must not scan every note path", input)
	require.Zero(t, store.aliasCalls.Load(), "%s must not scan every alias", input)
	return got
}

func TestScopeResolveReadsLinkCandidatesWithFullInventoryParity(t *testing.T) {
	ctx := context.Background()
	vault, realStore, schema := buildMultiFileFixture(t, linkCandidateSchema, linkCandidateFiles())
	write := func(rel, content string) {
		require.NoError(t, os.WriteFile(filepath.Join(vault.Path, filepath.FromSlash(rel)), []byte(content), 0o644))
	}
	write("notes/renamed.md", "---\naliases:\n  - New Name\n---\n# Renamed\n")
	_, err := ontologytest.Publish(ctx, testkit.NoteMetadataIndexer(t), vault, &obsidian.Note{}, realStore)
	require.NoError(t, err)
	write("notes/unindexed.md", "---\naliases:\n  - Unindexed Alias\n---\n# Unindexed\n")

	store := &countingPathResolveStore{Store: realStore}
	service := NewService(vault, &obsidian.Note{}, store, schema)

	collision := []string{"folder_a/Collision.md", "folder_b/Collision.md"}
	for _, test := range []struct {
		name, from, input    string
		resolved, candidates []string
	}{
		{name: "single alias", input: "Single Alias", resolved: []string{"notes/target.md"}},
		{name: "case-folded alias", input: "[[single ALIAS]]", resolved: []string{"notes/target.md"}},
		{name: "decomposed alias", input: "[[E\u0301tude Alias]]", resolved: []string{"notes/target.md"}},
		{name: "exact path", input: "notes/target.md", resolved: []string{"notes/target.md"}},
		{name: "extensionless path", input: "[[notes/target]]", resolved: []string{"notes/target.md"}},
		{name: "missing name", input: "[[Missing]]", resolved: []string{"Missing"}},
		{name: "ambiguous alias", input: "[[Shared Alias]]", candidates: []string{"notes/shared-a.md", "other/shared-b.md"}},
		{name: "exact alias spelling", input: "[[Cased Alias]]", resolved: []string{"notes/shared-a.md"}},
		{name: "ambiguous alias case", input: "[[cased alias]]", candidates: []string{"notes/shared-a.md", "other/shared-b.md"}},
		{name: "note name collision", input: "[[Collision]]", candidates: collision},
		{name: "missing folder falls back to the name", input: "[[gone/Collision]]", candidates: collision},
		{name: "wrong case", input: "[[TARGET]]", resolved: []string{"notes/target.md"}},
		{name: "name shadows alias", input: "ExactShadow", resolved: []string{"ExactShadow.md"}},
		{name: "exact path shadows name", from: "ExactShadow.md", input: "[root](root.md)", resolved: []string{"root.md"}},
		{name: "renamed alias keeps no old target", from: "notes/referrer.md", input: "[[Old Name]]", resolved: []string{"Old Name"}},
		{name: "renamed alias from an unedited referrer", from: "notes/referrer.md", input: "[[New Name]]", resolved: []string{"notes/renamed.md"}},
		{name: "unindexed alias", input: "[[Unindexed Alias]]", resolved: []string{"Unindexed Alias"}},
		{name: "dotted name", input: "[[v1.2]]", resolved: []string{"notes/v1.2.md"}},
		{name: "dotted file name", input: "v1.2.md", resolved: []string{"notes/v1.2.md"}},
		{name: "relative Markdown link", from: "notes/target.md", input: "[a](../folder_a/Collision.md)", resolved: []string{"folder_a/Collision.md"}},
		{name: "Markdown link to an encoded hash", from: "notes/target.md", input: "[c](C%23.md)", resolved: []string{"notes/C#.md"}},
		{name: "relative wikilink", from: "notes/target.md", input: "[[../folder_b/Collision]]", resolved: []string{"folder_b/Collision.md"}},
		{name: "fragment on a shadowing name", input: "[[ExactShadow#Sec]]", resolved: []string{"ExactShadow.md#sec-10"}},
		{name: "fragment on a colliding path", input: "[[folder_a/Collision#Sec]]", resolved: []string{"folder_a/Collision.md#sec-5"}},
		{name: "fragment on an identifier", input: "[[SPEC-9001#Details]]", resolved: []string{"specs/widget.md#details-32"}},
		{name: "numeric alias is ignored", input: "[[2024]]", resolved: []string{"2024"}},
		{name: "string alias beats numeric twin", input: "[[2025]]", resolved: []string{"notes/str-year.md"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			result := requireResolveMatchesFullInventory(t, service, store, ScopeOptions{}, test.from, test.input)
			resolved, candidates := resolvedAndCandidatePaths(result)
			require.Equal(t, test.resolved, resolved)
			require.Equal(t, test.candidates, candidates)
		})
	}

	t.Run("every name in every form", func(t *testing.T) {
		names := []string{
			"Single Alias", "Étude Alias", "Shared Alias", "Cased Alias", "Old Name", "New Name", "Missing", "SPEC-9001",
			"notes/target", "Collision", "folder_a/Collision", "gone/Collision", "gone/Single Alias", "ExactShadow",
			"root", "notes/root", "v1.2", "notes/v1.2", "v1", "C#", "notes/C#", "pages/report", "report", "notes/unindexed",
		}
		forms := []string{
			"@", "@.md", "@.html", "@#Sec", "@#Sec#Sub", "@.md#Sec", "./@", "../@",
			"[[@]]", "[[@.md]]", "[[@.html]]", "[[@#Sec]]", "[[@|label]]", "[[./@]]", "[[../@.md#Sec]]",
			"[x](@)", "[x](@.md)", "[x](@.html)", "[x](/@.md)", "[x](../@.md#Sec)", "[x](<@.md>)",
		}
		for _, name := range names {
			for _, spelling := range []string{name, strings.ToUpper(name)} {
				for _, form := range forms {
					for _, from := range []string{"", "notes/referrer.md"} {
						requireResolveMatchesFullInventory(t, service, store, ScopeOptions{}, from, strings.ReplaceAll(form, "@", spelling))
					}
				}
			}
		}
	})
}

func TestScopeResolveMergesOverlayIntoLinkCandidates(t *testing.T) {
	vault, realStore, schema := buildMultiFileFixture(t, linkCandidateSchema, linkCandidateFiles())
	store := &countingPathResolveStore{Store: realStore}
	service := NewService(vault, &obsidian.Note{}, store, schema)
	options := ScopeOptions{
		SharedNotePathCache: NewSharedNotePathCache(),
		ReadOverlay: &ReadOverlay{
			SourceFormat: noteformat.FormatID("markdown"),
			Notes: map[string]ReadOverlayNote{
				"notes/renamed.md":      {Content: "---\naliases:\n  - New Name\n  - Single Alias\n---\n# Renamed\n"},
				"notes/staged.md":       {Content: "---\naliases:\n  - Staged Alias\n---\n# Staged\n"},
				"folder_a/Collision.md": {Deleted: true},
				"notes/shared-a.md":     {Deleted: true},
			},
		},
	}
	_, err := service.NewScope(ScopeOptions{SharedNotePathCache: options.SharedNotePathCache}).notePathCache(context.Background())
	require.NoError(t, err)

	for input, want := range map[string][2][]string{
		"[[Old Name]]":             {{"Old Name"}},
		"[[New Name]]":             {{"notes/renamed.md"}},
		"[[Single Alias]]":         {nil, {"notes/renamed.md", "notes/target.md"}},
		"[[staged]]":               {{"notes/staged.md"}},
		"[[Staged Alias]]":         {{"notes/staged.md"}},
		"[[Collision]]":            {{"folder_b/Collision.md"}},
		"[[Shared Alias]]":         {{"other/shared-b.md"}},
		"[[folder_a/Collision]]":   {{"folder_b/Collision.md"}},
		"[x](notes/shared-a.md)":   {},
		"[[ExactShadow#Sec]]":      {{"ExactShadow.md#sec-10"}},
		"[x](folder_b/Collision)":  {{"folder_b/Collision.md"}},
		"[x](notes/renamed.md)":    {{"notes/renamed.md"}},
		"[[notes/staged#Missing]]": {{"notes/staged.md#Missing"}},
	} {
		result := requireResolveMatchesFullInventory(t, service, store, options, "", input)
		resolved, candidates := resolvedAndCandidatePaths(result)
		slices.Sort(candidates)
		require.Equal(t, want, [2][]string{resolved, candidates}, input)
	}
}

func TestScopedNotePathCacheListsTheVaultBeforeTheFirstIndex(t *testing.T) {
	vault, _, schema := buildMultiFileFixture(t, linkCandidateSchema, linkCandidateFiles())
	empty, err := semdb.Open(filepath.Join(t.TempDir(), "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = empty.Close() })

	scope := NewService(vault, &obsidian.Note{}, empty, schema).NewScope(ScopeOptions{})
	cache, err := scope.scopedNotePathCache(context.Background(), []string{"target"})
	require.NoError(t, err)
	got, ok := cache.ResolveNote("target")
	require.True(t, ok)
	require.Equal(t, "notes/target.md", got)
}
