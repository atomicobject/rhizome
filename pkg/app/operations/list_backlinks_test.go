package operations

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/testutil/sqlitefixture"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

type countingBacklinkNoteReader struct {
	inner        obsidian.NoteReader
	listCalls    atomic.Int64
	contentCalls atomic.Int64
	filterCalls  atomic.Int64
	failPath     string
	failErr      error
}

func (c *countingBacklinkNoteReader) FilterAdmittedNotes(def obsidian.VaultDefinition, among []string) ([]string, error) {
	c.filterCalls.Add(1)
	if filter, ok := c.inner.(admittedNotesFilter); ok {
		return filter.FilterAdmittedNotes(def, among)
	}
	return among, nil
}

func (c *countingBacklinkNoteReader) GetNotesListMatchingPaths(def obsidian.VaultDefinition, inputs []string) ([]string, error) {
	return obsidian.NotesListMatchingPaths(def, c.inner, inputs)
}

func (c *countingBacklinkNoteReader) GetContents(def obsidian.VaultDefinition, path string) (string, error) {
	c.contentCalls.Add(1)
	if c.failPath != "" && path == c.failPath {
		return "", c.failErr
	}
	return c.inner.GetContents(def, path)
}

func (c *countingBacklinkNoteReader) GetNotesList(def obsidian.VaultDefinition) ([]string, error) {
	c.listCalls.Add(1)
	return c.inner.GetNotesList(def)
}

func (c *countingBacklinkNoteReader) GetModTime(def obsidian.VaultDefinition, path string) (time.Time, error) {
	return c.inner.GetModTime(def, path)
}

func (c *countingBacklinkNoteReader) Title(path string) (string, bool) {
	return c.inner.Title(path)
}

func writeVaultFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		full := filepath.Join(root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(body), 0o644))
	}
}

func indexFixtureVault(t *testing.T, root string, vaultDef obsidian.VaultDefinition) *semdb.Store {
	t.Helper()
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	_, err = testkit.NoteMetadataIndexer(t).EnsureIndexed(context.Background(), vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)
	return store
}

func TestListFilesBacklinksStoreParityWithLive(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeVaultFiles(t, root, map[string]string{
		".rhizome/config.yml": "notes:\n  links: both\n",
		".rhizome/ignore":     "ignored/\n",
		"notes/target.md":     "# Target\n\n## Section One\n\nBody ^blk-1\n\nSelf [[target]]\n",
		"notes/nolinks.md":    "# No Links\n",
		"notes/Decision.MD":   "# Mixed Case Extension\n",
		"notes/v1.2.md":       "# Dotted Filename\n",
		"notes/My Note.md":    "# Space Filename\n",
		"notes/Hash#Note.md":  "# Hash Filename\n\n## Frag\n",
		"a/dup.md":            "# Dup A\n",
		"b/dup.md":            "# Dup B\n",
		"refs/wiki-mix.md": strings.Join([]string{
			"Basic [[target]], alias [[target|Custom]], heading [[target#Section One]],",
			"block [[target#^blk-1]], embed ![[target]], embed-head ![[target#Section One]],",
			"md-heading [md](../notes/target.md#Section%20One), md-basic [plain](../notes/target.md),",
			"mixed-case [[Decision.MD]], dotted [[v1.2#Part]],",
			"encoded-space [space](../notes/My%20Note.md), encoded-hash [hash](../notes/Hash%23Note.md#Frag),",
			"ambiguous [[dup]], explicit [[a/dup#Top]].",
			"Inline code `[[target#IgnoredCode]]`.",
			"```markdown",
			"[[target#IgnoredFence]]",
			"[fence](../notes/target.md#IgnoredFence)",
			"```",
		}, "\n"),
		"refs/md-only.md":            "[heading](../notes/target.md#Alpha) and [second](../notes/target.md#Beta) and ![img](../notes/target.md)\n",
		"refs/prefer-wiki.md":        "[md](../notes/target.md) and [[target|Preferred]]\n",
		"refs/suppressed-fm.md":      "---\ntags:\n  - no-prompt\n---\nLinks to [[target]]\n",
		"refs/suppressed-inline.md":  "#no-prompt\nLinks to [[target#Inline]]\n",
		"ignored/secret-referrer.md": "Should never appear: [[target]]\n",
	})

	targets := []string{
		"notes/target.md",
		"notes/nolinks.md",
		"notes/Decision.MD",
		"notes/v1.2.md",
		"notes/My Note.md",
		"notes/Hash#Note.md",
		"a/dup.md",
		"b/dup.md",
	}
	inputs := make([]ListInput, 0, len(targets))
	for _, target := range targets {
		inputs = append(inputs, ListInput{Type: InputTypeFile, Value: target})
	}

	for _, linkMode := range []string{obsidian.LinkTypeBoth, obsidian.LinkTypeWikilinks, obsidian.LinkTypeMarkdown} {
		vaultDef := obsidian.VaultDefinition{Name: "parity", Path: root, Links: linkMode}
		store := indexFixtureVault(t, root, vaultDef)
		vault := &fixedVault{def: vaultDef, name: "parity"}

		for _, opts := range []markdownsyntax.WikilinkOptions{
			{SkipAnchors: false, SkipEmbeds: false},
			{SkipAnchors: true, SkipEmbeds: false},
			{SkipAnchors: false, SkipEmbeds: true},
			{SkipAnchors: true, SkipEmbeds: true},
		} {
			for _, suppressed := range [][]string{nil, {"no-prompt"}} {
				name := fmt.Sprintf("links=%s/skipA=%v/skipE=%v/suppress=%d", linkMode, opts.SkipAnchors, opts.SkipEmbeds, len(suppressed))
				t.Run(name, func(t *testing.T) {
					liveBacklinks := map[string][]obsidian.Backlink{}
					_, err := ListFiles(vault, &obsidian.Note{}, ListParams{
						Inputs:                inputs,
						IncludeBacklinks:      true,
						Backlinks:             &liveBacklinks,
						SuppressedTags:        suppressed,
						WikilinkOptions:       opts,
						MetadataStoreFallback: MetadataStoreFallbackLive,
					})
					require.NoError(t, err)

					storeBacklinks := map[string][]obsidian.Backlink{}
					_, err = ListFiles(vault, &obsidian.Note{}, ListParams{
						Inputs:                inputs,
						IncludeBacklinks:      true,
						Backlinks:             &storeBacklinks,
						SuppressedTags:        suppressed,
						WikilinkOptions:       opts,
						SessionStore:          store,
						MetadataStoreFallback: MetadataStoreFallbackLive,
					})
					require.NoError(t, err)
					require.Equal(t, liveBacklinks, storeBacklinks)
				})
			}
		}
	}
}

func TestListFilesBacklinksStoreAliasResolutionAndCompetition(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeVaultFiles(t, root, map[string]string{
		".rhizome/config.yml":  "notes:\n  links: both\n",
		"specs/target.md":      "---\naliases:\n  - SPEC-001\n  - ShadowAlias\n  - SharedAlias\n  - CaseAlias\n---\n# Target\n",
		"notes/ShadowAlias.md": "# Real File Beats Alias\n",
		"specs/competitor.md":  "---\naliases:\n  - SharedAlias\n  - casealias\n---\n# Competitor\n",
		"refs/referrer.md": strings.Join([]string{
			"Unique alias: [[SPEC-001#Details]]",
			"Shadowed alias (resolves to ShadowAlias.md, not target): [[ShadowAlias#Shadow]]",
			"Ambiguous alias (must not resolve): [[SharedAlias#Ambig]]",
			"Exact-case NFC alias tie-break (resolves to target): [[CaseAlias#ExactCase]]",
		}, "\n"),
	})

	vaultDef := obsidian.VaultDefinition{Name: "aliases", Path: root, Links: obsidian.LinkTypeBoth}
	store := indexFixtureVault(t, root, vaultDef)
	vault := &fixedVault{def: vaultDef, name: "aliases"}

	backlinks := map[string][]obsidian.Backlink{}
	_, err := ListFiles(vault, &obsidian.Note{}, ListParams{
		Inputs:                []ListInput{{Type: InputTypeFind, Value: "SPEC-001"}},
		IncludeBacklinks:      true,
		Backlinks:             &backlinks,
		SessionStore:          store,
		MetadataStoreFallback: MetadataStoreFallbackLive,
	})
	require.NoError(t, err)
	require.Equal(t, []obsidian.Backlink{
		{Referrer: "refs/referrer.md", LinkType: markdownsyntax.BacklinkTypeHeading, Fragment: "Details"},
		{Referrer: "refs/referrer.md", LinkType: markdownsyntax.BacklinkTypeHeading, Fragment: "ExactCase"},
	}, backlinks["specs/target.md"])
}

func TestListFilesBacklinksStoreSourceRelativeMarkdownShadowParity(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeVaultFiles(t, root, map[string]string{
		".rhizome/config.yml":  "notes:\n  links: both\n",
		"target.md":            "---\naliases:\n  - Foo\n  - Bar\n---\n# Target\n",
		"other.md":             "---\naliases:\n  - refs/Foo\n---\n# Other\n",
		"refs/Bar.md":          "# Local Bar Shadows Alias\n",
		"refs/guide.html":      "<h1>Local Guide Shadows Root Guide</h1>\n",
		"refs/docs/guide.html": "<h1>Source-Relative Dir Guide Shadows Vault-Root Guide</h1>\n",
		"docs/guide.html":      "<h1>Guide</h1>\n",
		"refs/ref.md": strings.Join([]string{
			"Real wikilink: [[target#Real]]",
			"Bare alias not shadowed by directory-qualified alias refs/Foo: [other](Foo#TargetAlias)",
			"Shadowed by source-relative file refs/Bar.md: [bar](Bar#WrongFile)",
			"Shadowed by source-relative file refs/guide.html: [guide](guide.html#WrongHTML)",
			"Shadowed by source-relative dir path refs/docs/guide.html: [dir-guide](docs/guide.html#WrongDirHTML)",
			"Real HTML link: [real-guide](../docs/guide.html#RealHTML)",
		}, "\n"),
	})

	vaultDef := obsidian.VaultDefinition{Name: "relshadow", Path: root, Links: obsidian.LinkTypeBoth}
	store := indexFixtureVault(t, root, vaultDef)
	vault := &fixedVault{def: vaultDef, name: "relshadow"}
	inputs := []ListInput{
		{Type: InputTypeFile, Value: "target.md"},
		{Type: InputTypeFile, Value: "docs/guide.html"},
	}

	indexedBacklinks := map[string][]obsidian.Backlink{}
	_, err := ListFiles(vault, &obsidian.Note{}, ListParams{
		Inputs:                inputs,
		IncludeBacklinks:      true,
		Backlinks:             &indexedBacklinks,
		SessionStore:          store,
		MetadataStoreFallback: MetadataStoreFallbackLive,
	})
	require.NoError(t, err)

	liveBacklinks := map[string][]obsidian.Backlink{}
	_, err = ListFiles(vault, &obsidian.Note{}, ListParams{
		Inputs:                inputs,
		IncludeBacklinks:      true,
		Backlinks:             &liveBacklinks,
		MetadataStoreFallback: MetadataStoreFallbackLive,
	})
	require.NoError(t, err)

	require.Equal(t, liveBacklinks, indexedBacklinks)
	require.Equal(t, []obsidian.Backlink{
		{Referrer: "refs/ref.md", LinkType: markdownsyntax.BacklinkTypeHeading, Fragment: "Real"},
		{Referrer: "refs/ref.md", LinkType: markdownsyntax.BacklinkTypeHeading, Fragment: "TargetAlias"},
	}, indexedBacklinks["target.md"])
	require.Equal(t, []obsidian.Backlink{
		{Referrer: "refs/ref.md", LinkType: markdownsyntax.BacklinkTypeHeading, Fragment: "RealHTML"},
	}, indexedBacklinks["docs/guide.html"])
}

func TestListFilesBacklinksStoreIgnoresNonStringAliases(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		files map[string]string
		want  []obsidian.Backlink
	}{
		{
			name: "numeric alias on target does not create extra backlink",
			files: map[string]string{
				".rhizome/config.yml": "notes:\n  links: both\n",
				"target.md":           "---\naliases:\n  - 2024\n---\n# Target\n",
				"r.md":                "Direct [[target#A]] and numeric [[2024#B]]\n",
			},
			want: []obsidian.Backlink{
				{Referrer: "r.md", LinkType: markdownsyntax.BacklinkTypeHeading, Fragment: "A"},
			},
		},
		{
			name: "numeric alias on other note does not shadow string alias when only alias is linked",
			files: map[string]string{
				".rhizome/config.yml": "notes:\n  links: both\n",
				"target.md":           "---\naliases:\n  - \"2024\"\n---\n# Target\n",
				"other.md":            "---\naliases:\n  - 2024\n---\n# Other\n",
				"r.md":                "Alias only [[2024#B]]\n",
			},
			want: []obsidian.Backlink{
				{Referrer: "r.md", LinkType: markdownsyntax.BacklinkTypeHeading, Fragment: "B"},
			},
		},
		{
			name: "numeric alias on other note does not shadow string alias alongside direct link",
			files: map[string]string{
				".rhizome/config.yml": "notes:\n  links: both\n",
				"target.md":           "---\naliases:\n  - \"2024\"\n---\n# Target\n",
				"other.md":            "---\naliases:\n  - 2024\n---\n# Other\n",
				"r.md":                "Direct [[target#A]] and alias [[2024#B]]\n",
			},
			want: []obsidian.Backlink{
				{Referrer: "r.md", LinkType: markdownsyntax.BacklinkTypeHeading, Fragment: "A"},
				{Referrer: "r.md", LinkType: markdownsyntax.BacklinkTypeHeading, Fragment: "B"},
			},
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			writeVaultFiles(t, root, tc.files)

			vaultDef := obsidian.VaultDefinition{Name: "nonstring", Path: root, Links: obsidian.LinkTypeBoth}
			store := indexFixtureVault(t, root, vaultDef)
			vault := &fixedVault{def: vaultDef, name: "nonstring"}
			inputs := []ListInput{{Type: InputTypeFile, Value: "target.md"}}

			indexedBacklinks := map[string][]obsidian.Backlink{}
			_, err := ListFiles(vault, &obsidian.Note{}, ListParams{
				Inputs:                inputs,
				IncludeBacklinks:      true,
				Backlinks:             &indexedBacklinks,
				SessionStore:          store,
				MetadataStoreFallback: MetadataStoreFallbackLive,
			})
			require.NoError(t, err)

			liveBacklinks := map[string][]obsidian.Backlink{}
			_, err = ListFiles(vault, &obsidian.Note{}, ListParams{
				Inputs:                inputs,
				IncludeBacklinks:      true,
				Backlinks:             &liveBacklinks,
				MetadataStoreFallback: MetadataStoreFallbackLive,
			})
			require.NoError(t, err)

			require.Equal(t, liveBacklinks, indexedBacklinks)
			require.Equal(t, tc.want, indexedBacklinks["target.md"])
		})
	}
}

func TestListFilesBacklinksStoreHasNoSilentCap(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	files := map[string]string{
		".rhizome/config.yml": "notes:\n  links: both\n",
		"notes/hub.md":        "# Hub\n",
	}
	const referrerCount = 600
	for i := 0; i < referrerCount; i++ {
		files[fmt.Sprintf("refs/r-%04d.md", i)] = fmt.Sprintf("Links to [[hub#Sec-%04d]]\n", i)
	}
	writeVaultFiles(t, root, files)

	vaultDef := obsidian.VaultDefinition{Name: "nocap", Path: root, Links: obsidian.LinkTypeBoth}
	store := indexFixtureVault(t, root, vaultDef)
	vault := &fixedVault{def: vaultDef, name: "nocap"}

	backlinks := map[string][]obsidian.Backlink{}
	_, err := ListFiles(vault, &obsidian.Note{}, ListParams{
		Inputs:                []ListInput{{Type: InputTypeFile, Value: "notes/hub.md"}},
		IncludeBacklinks:      true,
		Backlinks:             &backlinks,
		SessionStore:          store,
		MetadataStoreFallback: MetadataStoreFallbackLive,
	})
	require.NoError(t, err)
	require.Len(t, backlinks["notes/hub.md"], referrerCount)
	require.Equal(t, "refs/r-0000.md", backlinks["notes/hub.md"][0].Referrer)
	require.Equal(t, "Sec-0000", backlinks["notes/hub.md"][0].Fragment)
	require.Equal(t, fmt.Sprintf("refs/r-%04d.md", referrerCount-1), backlinks["notes/hub.md"][referrerCount-1].Referrer)
}

func TestListFilesBacklinksStoreFreshnessAndErrors(t *testing.T) {
	t.Parallel()

	t.Run("unindexed new target falls back to live scan", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		writeVaultFiles(t, root, map[string]string{
			".rhizome/config.yml": "notes:\n  links: both\n",
			"notes/existing.md":   "# Existing\n",
			"notes/ref.md":        "Future link [[fresh-note#Intro]]\n",
		})
		vaultDef := obsidian.VaultDefinition{Name: "fresh", Path: root, Links: obsidian.LinkTypeBoth}
		store := indexFixtureVault(t, root, vaultDef)
		// Create new target on disk without reindexing.
		writeVaultFiles(t, root, map[string]string{
			"notes/fresh-note.md": "# Fresh\n",
		})
		vault := &fixedVault{def: vaultDef, name: "fresh"}
		backlinks := map[string][]obsidian.Backlink{}
		matches, err := ListFiles(vault, &obsidian.Note{}, ListParams{
			Inputs:                []ListInput{{Type: InputTypeFile, Value: "notes/fresh-note.md"}},
			IncludeBacklinks:      true,
			Backlinks:             &backlinks,
			SessionStore:          store,
			MetadataStoreFallback: MetadataStoreFallbackLive,
		})
		require.NoError(t, err)
		require.Equal(t, []string{"notes/fresh-note.md"}, matches)
		require.Equal(t, []obsidian.Backlink{
			{Referrer: "notes/ref.md", LinkType: markdownsyntax.BacklinkTypeHeading, Fragment: "Intro"},
		}, backlinks["notes/fresh-note.md"])
	})

	t.Run("live edits and deletions on indexed referrers are reflected", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		writeVaultFiles(t, root, map[string]string{
			".rhizome/config.yml": "notes:\n  links: both\n",
			"notes/target.md":     "# Target\n",
			"notes/edited.md":     "Old [[target#Old]]\n",
			"notes/removed.md":    "Removed [[target]]\n",
			"notes/deleted.md":    "Deleted [[target]]\n",
			"notes/suppressed.md": "Visible [[target]]\n",
		})
		vaultDef := obsidian.VaultDefinition{Name: "edits", Path: root, Links: obsidian.LinkTypeBoth}
		store := indexFixtureVault(t, root, vaultDef)

		// Mutate referrers on disk without reindexing.
		writeVaultFiles(t, root, map[string]string{
			"notes/edited.md":     "Updated [[target#NewHeading]]\n",
			"notes/removed.md":    "No longer links here\n",
			"notes/suppressed.md": "#no-prompt\nStill links [[target]]\n",
		})
		require.NoError(t, os.Remove(filepath.Join(root, "notes", "deleted.md")))

		vault := &fixedVault{def: vaultDef, name: "edits"}
		backlinks := map[string][]obsidian.Backlink{}
		_, err := ListFiles(vault, &obsidian.Note{}, ListParams{
			Inputs:                []ListInput{{Type: InputTypeFile, Value: "notes/target.md"}},
			IncludeBacklinks:      true,
			Backlinks:             &backlinks,
			SuppressedTags:        []string{"no-prompt"},
			SessionStore:          store,
			MetadataStoreFallback: MetadataStoreFallbackLive,
		})
		require.NoError(t, err)
		require.Equal(t, []obsidian.Backlink{
			{Referrer: "notes/edited.md", LinkType: markdownsyntax.BacklinkTypeHeading, Fragment: "NewHeading"},
		}, backlinks["notes/target.md"])
	})

	t.Run("read error on candidate referrer propagates", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		writeVaultFiles(t, root, map[string]string{
			".rhizome/config.yml": "notes:\n  links: both\n",
			"notes/target.md":     "# Target\n",
			"notes/ref.md":        "Links [[target]]\n",
		})
		vaultDef := obsidian.VaultDefinition{Name: "err", Path: root, Links: obsidian.LinkTypeBoth}
		store := indexFixtureVault(t, root, vaultDef)
		vault := &fixedVault{def: vaultDef, name: "err"}

		boom := errors.New("permission denied")
		reader := &countingBacklinkNoteReader{
			inner:    &obsidian.Note{},
			failPath: "notes/ref.md",
			failErr:  boom,
		}
		backlinks := map[string][]obsidian.Backlink{}
		_, err := ListFiles(vault, reader, ListParams{
			Inputs:                []ListInput{{Type: InputTypeFind, Value: "target"}},
			IncludeBacklinks:      true,
			Backlinks:             &backlinks,
			SessionStore:          store,
			MetadataStoreFallback: MetadataStoreFallbackLive,
		})
		require.ErrorIs(t, err, boom)
	})

	t.Run("referrer added to .rhizome/ignore after indexing is excluded", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		writeVaultFiles(t, root, map[string]string{
			".rhizome/config.yml": "notes:\n  links: both\n",
			"notes/target.md":     "# Target\n",
			"notes/keep.md":       "Keep [[target#A]]\n",
			"notes/secret.md":     "Hide [[target#B]]\n",
		})
		vaultDef := obsidian.VaultDefinition{Name: "ignore", Path: root, Links: obsidian.LinkTypeBoth}
		store := indexFixtureVault(t, root, vaultDef)
		writeVaultFiles(t, root, map[string]string{
			".rhizome/ignore": "notes/secret.md\n",
		})

		vault := &fixedVault{def: vaultDef, name: "ignore"}
		backlinks := map[string][]obsidian.Backlink{}
		_, err := ListFiles(vault, &obsidian.Note{}, ListParams{
			Inputs:                []ListInput{{Type: InputTypeFile, Value: "notes/target.md"}},
			IncludeBacklinks:      true,
			Backlinks:             &backlinks,
			SessionStore:          store,
			MetadataStoreFallback: MetadataStoreFallbackLive,
		})
		require.NoError(t, err)
		require.Equal(t, []obsidian.Backlink{
			{Referrer: "notes/keep.md", LinkType: markdownsyntax.BacklinkTypeHeading, Fragment: "A"},
		}, backlinks["notes/target.md"])
	})

	t.Run("mixed indexed and unindexed targets preserve alias backlinks on live fallback", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		writeVaultFiles(t, root, map[string]string{
			".rhizome/config.yml": "notes:\n  links: both\n",
			"specs/indexed.md":    "---\naliases:\n  - SPEC-42\n---\n# Indexed\n",
			"notes/ref.md":        "Alias [[SPEC-42#Details]] and fresh [[unindexed#Top]]\n",
		})
		vaultDef := obsidian.VaultDefinition{Name: "mixed", Path: root, Links: obsidian.LinkTypeBoth}
		store := indexFixtureVault(t, root, vaultDef)
		writeVaultFiles(t, root, map[string]string{
			"specs/unindexed.md": "# Unindexed\n",
		})

		vault := &fixedVault{def: vaultDef, name: "mixed"}
		backlinks := map[string][]obsidian.Backlink{}
		_, err := ListFiles(vault, &obsidian.Note{}, ListParams{
			Inputs: []ListInput{
				{Type: InputTypeFile, Value: "specs/indexed.md"},
				{Type: InputTypeFile, Value: "specs/unindexed.md"},
			},
			IncludeBacklinks:      true,
			Backlinks:             &backlinks,
			SessionStore:          store,
			MetadataStoreFallback: MetadataStoreFallbackLive,
		})
		require.NoError(t, err)
		require.Equal(t, []obsidian.Backlink{
			{Referrer: "notes/ref.md", LinkType: markdownsyntax.BacklinkTypeHeading, Fragment: "Details"},
		}, backlinks["specs/indexed.md"])
		require.Equal(t, []obsidian.Backlink{
			{Referrer: "notes/ref.md", LinkType: markdownsyntax.BacklinkTypeHeading, Fragment: "Top"},
		}, backlinks["specs/unindexed.md"])
	})

	t.Run("outer SkipAnchors and SkipEmbeds fields apply to backlinks", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		writeVaultFiles(t, root, map[string]string{
			".rhizome/config.yml": "notes:\n  links: both\n",
			"notes/target.md":     "# Target\n",
			"notes/ref.md":        "Basic [[target]], heading [[target#Sec]], embed ![[target]]\n",
		})
		vaultDef := obsidian.VaultDefinition{Name: "outer-opts", Path: root, Links: obsidian.LinkTypeBoth}
		store := indexFixtureVault(t, root, vaultDef)
		vault := &fixedVault{def: vaultDef, name: "outer-opts"}

		for _, withStore := range []bool{false, true} {
			params := ListParams{
				Inputs:                []ListInput{{Type: InputTypeFile, Value: "notes/target.md"}},
				SkipAnchors:           true,
				SkipEmbeds:            true,
				IncludeBacklinks:      true,
				MetadataStoreFallback: MetadataStoreFallbackLive,
			}
			if withStore {
				params.SessionStore = store
			}
			backlinks := map[string][]obsidian.Backlink{}
			params.Backlinks = &backlinks
			_, err := ListFiles(vault, &obsidian.Note{}, params)
			require.NoError(t, err)
			require.Equal(t, []obsidian.Backlink{
				{Referrer: "notes/ref.md", LinkType: markdownsyntax.BacklinkTypeBasic},
			}, backlinks["notes/target.md"], "withStore=%v", withStore)
		}
	})

	t.Run("indexed ready store boundary trusts graph_doc_edges without scanning unrelated notes", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		writeVaultFiles(t, root, map[string]string{
			".rhizome/config.yml": "notes:\n  links: both\n",
			"notes/target.md":     "# Target\n",
			"notes/unrelated.md":  "# Unrelated\n",
		})
		vaultDef := obsidian.VaultDefinition{Name: "indexed-boundary", Path: root, Links: obsidian.LinkTypeBoth}
		store := indexFixtureVault(t, root, vaultDef)

		// Add a new link in a previously unrelated note without reindexing.
		writeVaultFiles(t, root, map[string]string{
			"notes/unrelated.md": "Added without reindex [[target#Later]]\n",
		})

		vault := &fixedVault{def: vaultDef, name: "indexed-boundary"}
		reader := &countingBacklinkNoteReader{inner: &obsidian.Note{}}
		indexedBacklinks := map[string][]obsidian.Backlink{}
		_, err := ListFiles(vault, reader, ListParams{
			Inputs:                []ListInput{{Type: InputTypeFind, Value: "target"}},
			IncludeBacklinks:      true,
			Backlinks:             &indexedBacklinks,
			SessionStore:          store,
			MetadataStoreFallback: MetadataStoreFallbackLive,
		})
		require.NoError(t, err)
		require.Empty(t, indexedBacklinks["notes/target.md"])
		require.Zero(t, reader.listCalls.Load())
		require.Zero(t, reader.contentCalls.Load())

		// Live read without a ready store sees the unindexed edit.
		liveBacklinks := map[string][]obsidian.Backlink{}
		_, err = ListFiles(vault, &obsidian.Note{}, ListParams{
			Inputs:                []ListInput{{Type: InputTypeFile, Value: "notes/target.md"}},
			IncludeBacklinks:      true,
			Backlinks:             &liveBacklinks,
			MetadataStoreFallback: MetadataStoreFallbackLive,
		})
		require.NoError(t, err)
		require.Equal(t, []obsidian.Backlink{
			{Referrer: "notes/unrelated.md", LinkType: markdownsyntax.BacklinkTypeHeading, Fragment: "Later"},
		}, liveBacklinks["notes/target.md"])
	})
}

func TestListFilesBacklinksWorkBoundedToReferrers(t *testing.T) {
	t.Parallel()

	for _, population := range []int{50, 500} {
		population := population
		t.Run(fmt.Sprintf("notes=%d", population), func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			files := map[string]string{
				".rhizome/config.yml": "notes:\n  links: both\n",
				"notes/target.md":     "---\naliases:\n  - UNIQUE-TARGET\n---\n# Target\n",
				"notes/ref-1.md":      "See [[UNIQUE-TARGET#Details]] and [[bg-0001]]\n",
				"notes/ref-2.md":      "Embed ![[target#^b1]] and [[bg-0002]]\n",
			}
			for i := 0; i < population; i++ {
				next1 := (i + 1) % population
				next2 := (i + 3) % population
				files[fmt.Sprintf("notes/bg-%04d.md", i)] = fmt.Sprintf("Links [[bg-%04d]] and [[bg-%04d]]\n", next1, next2)
			}
			writeVaultFiles(t, root, files)

			vaultDef := obsidian.VaultDefinition{Name: "bounded", Path: root, Links: obsidian.LinkTypeBoth}
			store := indexFixtureVault(t, root, vaultDef)
			vault := &fixedVault{def: vaultDef, name: "bounded"}

			if runtime.GOOS != "windows" && os.Geteuid() != 0 {
				notesDir := filepath.Join(root, "notes")
				require.NoError(t, os.Chmod(notesDir, 0o111))
				t.Cleanup(func() { _ = os.Chmod(notesDir, 0o755) })
				_, readDirErr := os.ReadDir(notesDir)
				require.Error(t, readDirErr, "execute-only notes dir must block ReadDir")
			}

			reader := &countingBacklinkNoteReader{inner: &obsidian.Note{}}
			backlinks := map[string][]obsidian.Backlink{}
			matches, err := ListFiles(vault, reader, ListParams{
				Inputs:                []ListInput{{Type: InputTypeFind, Value: "UNIQUE-TARGET"}},
				IncludeBacklinks:      true,
				Backlinks:             &backlinks,
				SessionStore:          store,
				MetadataStoreFallback: MetadataStoreFallbackLive,
			})
			require.NoError(t, err)
			require.Equal(t, []string{"notes/target.md"}, matches)
			require.Equal(t, []obsidian.Backlink{
				{Referrer: "notes/ref-1.md", LinkType: markdownsyntax.BacklinkTypeHeading, Fragment: "Details"},
				{Referrer: "notes/ref-2.md", LinkType: markdownsyntax.BacklinkTypeEmbed, Fragment: "^b1"},
			}, backlinks["notes/target.md"])
			require.Zero(t, reader.listCalls.Load(), "indexed backlinks must not enumerate disk notes")
			require.Equal(t, int64(1), reader.filterCalls.Load(), "indexed backlinks must exercise direct admission filtering")
			require.Equal(t, int64(2), reader.contentCalls.Load(), "indexed backlinks must read only referring notes, independent of vault population")
		})
	}

	// Verify a flat vault root with execute-only (0111) permissions succeeds
	// end-to-end with zero ReadDir on root (including cold CasePolicyForWithHints
	// in collection mode) and reads only the referring notes.
	t.Run("flat-root-collection-no-readdir", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		files := map[string]string{
			".rhizome/config.yml": "notes:\n  links: both\n",
			"target.md":           "---\naliases:\n  - FLAT-TARGET\n---\n# Target\n",
			"ref-1.md":            "See [[FLAT-TARGET#One]]\n",
			"ref-2.md":            "See [[target#Two]]\n",
		}
		for i := 0; i < 200; i++ {
			files[fmt.Sprintf("bg-%04d.md", i)] = fmt.Sprintf("Links [[bg-%04d]]\n", (i+1)%200)
		}
		writeVaultFiles(t, root, files)

		vaultDef := obsidian.VaultDefinition{
			Name:     "flat-root",
			Root:     root,
			Includes: []string{"*.md"},
			Links:    obsidian.LinkTypeBoth,
		}
		store := indexFixtureVault(t, root, vaultDef)
		vault := &fixedVault{def: vaultDef, name: "flat-root"}

		if runtime.GOOS != "windows" && os.Geteuid() != 0 {
			require.NoError(t, os.Chmod(root, 0o111))
			t.Cleanup(func() { _ = os.Chmod(root, 0o755) })
			_, readDirErr := os.ReadDir(root)
			require.Error(t, readDirErr, "execute-only flat root must block ReadDir")
		}

		reader := &countingBacklinkNoteReader{inner: &obsidian.Note{}}
		backlinks := map[string][]obsidian.Backlink{}
		matches, err := ListFiles(vault, reader, ListParams{
			Inputs:                []ListInput{{Type: InputTypeFind, Value: "FLAT-TARGET"}},
			IncludeBacklinks:      true,
			Backlinks:             &backlinks,
			SessionStore:          store,
			MetadataStoreFallback: MetadataStoreFallbackLive,
		})
		require.NoError(t, err)
		require.Equal(t, []string{"target.md"}, matches)
		require.Equal(t, []obsidian.Backlink{
			{Referrer: "ref-1.md", LinkType: markdownsyntax.BacklinkTypeHeading, Fragment: "One"},
			{Referrer: "ref-2.md", LinkType: markdownsyntax.BacklinkTypeHeading, Fragment: "Two"},
		}, backlinks["target.md"])
		require.Zero(t, reader.listCalls.Load())
		require.Equal(t, int64(1), reader.filterCalls.Load())
		require.Equal(t, int64(2), reader.contentCalls.Load())
	})

	// With bounded explicit-file matching on main (#365), an explicit file input
	// with --include-backlinks avoids both whole-vault listing and full content reads.
	t.Run("explicit-file-input-backlink-content-reads-bounded", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		files := map[string]string{
			".rhizome/config.yml": "notes:\n  links: both\n",
			"notes/target.md":     "# Target\n",
			"notes/ref-1.md":      "See [[target#Details]]\n",
			"notes/ref-2.md":      "See [[target#More]]\n",
		}
		for i := 0; i < 200; i++ {
			files[fmt.Sprintf("notes/bg-%04d.md", i)] = fmt.Sprintf("Links [[bg-%04d]]\n", (i+1)%200)
		}
		writeVaultFiles(t, root, files)

		vaultDef := obsidian.VaultDefinition{Name: "explicit-file", Path: root, Links: obsidian.LinkTypeBoth}
		store := indexFixtureVault(t, root, vaultDef)
		vault := &fixedVault{def: vaultDef, name: "explicit-file"}

		reader := &countingBacklinkNoteReader{inner: &obsidian.Note{}}
		backlinks := map[string][]obsidian.Backlink{}
		matches, err := ListFiles(vault, reader, ListParams{
			Inputs:                []ListInput{{Type: InputTypeFile, Value: "notes/target.md"}},
			IncludeBacklinks:      true,
			Backlinks:             &backlinks,
			SessionStore:          store,
			MetadataStoreFallback: MetadataStoreFallbackLive,
		})
		require.NoError(t, err)
		require.Equal(t, []string{"notes/target.md"}, matches)
		require.Len(t, backlinks["notes/target.md"], 2)
		require.Zero(t, reader.listCalls.Load(), "explicit file input with indexed backlinks must not list the whole vault")
		require.Equal(t, int64(1), reader.filterCalls.Load())
		require.Equal(t, int64(2), reader.contentCalls.Load(), "backlink collection must read only referring notes")
	})
}
