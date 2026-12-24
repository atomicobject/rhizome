package obsidian

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestResolveMdLinkCandidatesPreservesAuthoredAdmission(t *testing.T) {
	cache := BuildNotePathCacheWithAliases([]string{
		"specs/product.md", "archive/product.md",
		"a:b/Final.md", "Notes/a:b/Final.md", "a:b/Choice.md", "A:B/CHOICE.md",
		"https:/example.test/specs/product.md", "Notes/https:/example.test/specs/product.md",
	}, map[string][]string{"specs/product.md": {
		"ALIAS", "mailto:ALIAS", "custom+v1:ALIAS", "C:ALIAS", "a:b/ALIAS",
	}})
	for _, source := range []string{"Source.md", "Notes/Source.md"} {
		for _, target := range []string{
			"https://example.test/specs/product.md", "https%3A//example.test/specs/product.md",
			"https://example.test/../../specs/product.md", "https%3A//example.test/../../specs/product.md",
			"HTTPS%3a%2f%2fexample.test%2f..%2f..%2fspecs%2fproduct.md",
			"//example.test/../../specs/product.md", "%2F%2Fexample.test/../../specs/product.md",
			"\\\\example.test\\..\\..\\specs\\product.md", "/\\example.test/../../specs/product.md",
			"C:/../specs/product.md", "C%3A/../specs/product.md", "C%3A%2F%2E%2E%2Fspecs/product.md",
			"C:/specs/product.md", "C:product", "C%3Aproduct",
			"mailto:product", "mailto%3Aproduct", "custom+v1:product", "custom+v1%3Aproduct",
			"mailto:ALIAS", "custom+v1:ALIAS", "C:ALIAS", "a:b/ALIAS",
			"a:b/../specs/product.md", "a%3Ab/../specs/product.md", "a:b/./Final.md",
			"../specs/product.md/../../../../specs/product.md",
		} {
			t.Run(source+"/"+target, func(t *testing.T) {
				require.Empty(t, cache.ResolveMdLinkCandidates(target, source))
				got, ok := cache.ResolveMdLinkTarget(target, source)
				require.False(t, ok)
				require.Equal(t, ResolvedNoteTarget{}, got)
			})
		}
	}
	for _, tc := range []struct{ target, source, path string }{
		{"a:b/Final.md", "Source.md", "a:b/Final.md"},
		{"a%3Ab/Final", "Source.md", "a:b/Final.md"},
		{"a:b/Final.md", "Notes/Source.md", "Notes/a:b/Final.md"},
		{"a%3Ab/Final", "Notes/Source.md", "Notes/a:b/Final.md"},
		{"../a%3Ab/Final.md", "Notes/Source.md", "a:b/Final.md"},
		{"../specs/product.md", "Notes/Source.md", "specs/product.md"},
		{"ALIAS", "Source.md", "specs/product.md"},
		{"ALIAS", "Notes/Source.md", "specs/product.md"},
		{"/specs/product.md", "Notes/Source.md", "specs/product.md"},
	} {
		t.Run(tc.source+"/"+tc.target, func(t *testing.T) {
			require.Equal(t, []ResolvedNoteTarget{{Path: tc.path, Fragment: "heading"}}, cache.ResolveMdLinkCandidates(tc.target+"#heading", tc.source))
		})
	}
	require.Empty(t, cache.ResolveMdLinkCandidates("../ALIAS", "Notes/Source.md"))
	require.Empty(t, cache.ResolveMdLinkCandidates("../ALIAS#heading", "Notes/Source.md"))
	require.Empty(t, cache.ResolveMdLinkCandidates("./ALIAS", "Notes/Source.md"))
	require.Empty(t, cache.ResolveMdLinkCandidates("/ALIAS", "Notes/Source.md"))
	require.Empty(t, cache.ResolveMdLinkCandidates("../specs/product.md", "Source.md"))
	ambiguous := BuildNotePathCache([]string{"specs/product.md", "archive/product.md"})
	require.ElementsMatch(t, []ResolvedNoteTarget{{Path: "specs/product.md"}, {Path: "archive/product.md"}}, ambiguous.ResolveMdLinkCandidates("product", "Notes/Source.md"))
	cache.AddOrUpdate("Notes/ALIAS.md", nil)
	require.Equal(t, []ResolvedNoteTarget{{Path: "Notes/ALIAS.md"}}, cache.ResolveMdLinkCandidates("ALIAS", "Notes/Source.md"))
	require.ElementsMatch(t, []ResolvedNoteTarget{{Path: "a:b/Choice.md"}, {Path: "A:B/CHOICE.md"}}, cache.ResolveMdLinkCandidates("a:b/choice.md", "Source.md"))
	require.ElementsMatch(t, []ResolvedNoteTarget{{Path: "a:b/Choice.md"}, {Path: "A:B/CHOICE.md"}}, cache.ResolveMdLinkCandidates("a:b/choice", "Source.md"))
	_, ok := cache.ResolveMdLinkTarget("a:b/choice.md", "Source.md")
	require.False(t, ok)
}

func TestResolveMdLinkCandidatesSeparatesExplicitPathsFromBasenamesAndAliases(t *testing.T) {
	cache := BuildNotePathCacheWithAliases([]string{
		"docs/engineering/architecture.md",
		"docs/engineering/README.md",
		"docs/specs.md",
		"docs/specs/technical/experiences.md",
		"docs/specs/technical/design-system-parity.md",
		"docs/efforts/2026-12-23-07-01-kb-concept-evolution/materials/design.md",
		"docs/decisions/README.md",
		"docs/guides/README.md",
		"effort/plan.md",
		"effort/plan.html",
		"Notes/Choice.md",
		"Notes/CHOICE.md",
		"Notes/Local.md",
		"Notes.md",
		"RootOnly.md",
	}, map[string][]string{
		"docs/specs/technical/design-system-parity.md": {"DESIGN-ALIAS", "SPEC-0125"},
		"docs/specs/technical/experiences.md":          {"EXPERIENCE-ALIAS"},
	})

	// Explicit relative, root-anchored, and directory-qualified Markdown paths
	// must never fall back to unrelated basenames, ambiguity sets, or aliases.
	for _, tc := range []struct{ name, source, target string }{
		{
			name:   "parent path into absent pkg tree must not match docs experiences",
			source: "docs/engineering/architecture.md",
			target: "../../pkg/app/cli/init/templates/skills/markdown/rhizome/references/custom-views/experiences.md#change-an-experience-as-one-unit",
		},
		{
			name:   "parent path to absent root DESIGN.md must not match nested design.md",
			source: "docs/specs/technical/design-system-parity.md",
			target: "../../../DESIGN.md",
		},
		{
			name:   "parent path to absent root README.md must not produce basename ambiguity",
			source: "docs/specs/technical/design-system-parity.md",
			target: "../../../README.md#install",
		},
		{
			name:   "parent path to absent nested README.md must not produce basename ambiguity",
			source: "docs/engineering/architecture.md",
			target: "../../pkg/app/cli/init/templates/starters/README.md",
		},
		{
			name:   "dot-relative missing sibling must not fall back to root note",
			source: "docs/engineering/architecture.md",
			target: "./RootOnly.md",
		},
		{
			name:   "dot-relative missing subpath must not fall back to basename",
			source: "docs/engineering/architecture.md",
			target: "./missing/experiences.md",
		},
		{
			name:   "root-anchored missing file must not fall back to nested basename",
			source: "docs/engineering/architecture.md",
			target: "/DESIGN.md",
		},
		{
			name:   "root-anchored missing README must not produce basename ambiguity",
			source: "docs/engineering/architecture.md",
			target: "/README.md",
		},
		{
			name:   "directory-qualified missing path must not strip folder to basename",
			source: "docs/engineering/architecture.md",
			target: "missing/experiences.md",
		},
		{
			name:   "directory-qualified missing README must not produce basename ambiguity",
			source: "docs/engineering/architecture.md",
			target: "missing/README.md",
		},
		{
			name:   "embedded dot segment cannot fall back to vault root",
			source: "docs/engineering/architecture.md",
			target: "sub/../RootOnly.md",
		},
		{
			name:   "parent-relative extensionless name must not resolve frontmatter alias",
			source: "docs/specs/technical/design-system-parity.md",
			target: "../../../DESIGN-ALIAS",
		},
		{
			name:   "root-anchored extensionless name must not resolve frontmatter alias",
			source: "docs/engineering/architecture.md",
			target: "/EXPERIENCE-ALIAS",
		},
		{
			name:   "directory-only targets never match notes",
			source: "docs/engineering/architecture.md",
			target: "../specs/",
		},
		{
			name:   "parent dot-only target never matches note",
			source: "Notes/Local.md",
			target: "..",
		},
		{
			name:   "root-anchored path never falls back to suffix match",
			source: "Notes/Local.md",
			target: "/technical/experiences.md",
		},
		{
			name:   "dot-relative path never falls back to suffix match",
			source: "Notes/Local.md",
			target: "./technical/experiences.md",
		},
		{
			name:   "parent-relative path never falls back to suffix match",
			source: "docs/engineering/architecture.md",
			target: "../technical/experiences.md",
		},
		{
			name:   "non-anchored subpath never crosses file formats",
			source: "Notes/Local.md",
			target: "technical/experiences.html",
		},
		{
			name:   "current dot-only target never matches same-named note",
			source: "Notes/Local.md",
			target: ".",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.Empty(t, cache.ResolveMdLinkCandidates(tc.target, tc.source))
			_, ok := cache.ResolveMdLinkTarget(tc.target, tc.source)
			require.False(t, ok)
		})
	}

	// Legitimate exact paths (relative, root-anchored, vault-root directory paths,
	// extensionless exact paths) and bare filename/alias fallbacks still work.
	for _, tc := range []struct{ name, source, target, wantPath, wantFragment string }{
		{
			name:         "exact parent-relative path with fragment",
			source:       "docs/engineering/architecture.md",
			target:       "../specs/technical/experiences.md#overview",
			wantPath:     "docs/specs/technical/experiences.md",
			wantFragment: "overview",
		},
		{
			name:     "exact dot-relative sibling path",
			source:   "docs/engineering/architecture.md",
			target:   "./README.md",
			wantPath: "docs/engineering/README.md",
		},
		{
			name:     "exact parent-relative extensionless path",
			source:   "docs/engineering/architecture.md",
			target:   "../../RootOnly",
			wantPath: "RootOnly.md",
		},
		{
			name:     "exact root-anchored path",
			source:   "docs/specs/technical/design-system-parity.md",
			target:   "/docs/engineering/README.md",
			wantPath: "docs/engineering/README.md",
		},
		{
			name:     "vault-root directory-qualified path wins over basename ambiguity",
			source:   "docs/specs/technical/design-system-parity.md",
			target:   "docs/engineering/README.md",
			wantPath: "docs/engineering/README.md",
		},
		{
			name:     "non-anchored directory subpath matches unique path-boundary suffix",
			source:   "",
			target:   "technical/experiences.md",
			wantPath: "docs/specs/technical/experiences.md",
		},
		{
			name:     "non-anchored extensionless directory subpath matches unique suffix",
			source:   "Notes/Local.md",
			target:   "engineering/architecture",
			wantPath: "docs/engineering/architecture.md",
		},
		{
			name:     "bare filename resolves unique basename across folders",
			source:   "docs/engineering/architecture.md",
			target:   "RootOnly.md",
			wantPath: "RootOnly.md",
		},
		{
			name:         "bare author-chosen alias resolves with fragment",
			source:       "docs/engineering/architecture.md",
			target:       "SPEC-0125#tokens",
			wantPath:     "docs/specs/technical/design-system-parity.md",
			wantFragment: "tokens",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := cache.ResolveMdLinkTarget(tc.target, tc.source)
			require.True(t, ok)
			require.Equal(t, ResolvedNoteTarget{Path: tc.wantPath, Fragment: tc.wantFragment}, got)
		})
	}

	// Canonical exact-path ambiguity (case fold and mixed format) is preserved.
	require.ElementsMatch(t, []ResolvedNoteTarget{
		{Path: "effort/plan.html", Fragment: "s"},
		{Path: "effort/plan.md", Fragment: "s"},
	}, cache.ResolveMdLinkCandidates("../../effort/plan#s", "docs/engineering/architecture.md"))
	require.ElementsMatch(t, []ResolvedNoteTarget{
		{Path: "Notes/CHOICE.md"},
		{Path: "Notes/Choice.md"},
	}, cache.ResolveMdLinkCandidates("./choice.md", "Notes/Local.md"))

	// Wikilink resolution remains explicitly separate from Markdown path rules.
	got, ok := cache.ResolveNote("missing/experiences.md")
	require.True(t, ok)
	require.Equal(t, "docs/specs/technical/experiences.md", got)
	got, ok = cache.ResolveNote("DESIGN-ALIAS")
	require.True(t, ok)
	require.Equal(t, "docs/specs/technical/design-system-parity.md", got)
}
