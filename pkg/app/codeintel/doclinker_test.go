package codeintel

import (
	"context"
	"path/filepath"
	"testing"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/paths"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/stretchr/testify/require"
)

func TestDocLinkerPersistsMixedCaseAuthoredNotePath(t *testing.T) {
	root := t.TempDir()
	linker, err := NewDocLinkerFromNotePaths([]paths.NotePath{"Decision.MD"}, nil)
	require.NoError(t, err)
	require.NotNil(t, linker)
	links := linker.LinksForCode("src/main.go", []byte("package main\n// See [[Decision]]\n"), codeanchor.FileContext{})
	require.Len(t, links, 1)
	require.Equal(t, "Decision.MD", links[0].DstPath)

	store, err := semdb.Open(filepath.Join(root, "db.sqlite"))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()
	require.NoError(t, store.ReplaceDocLinksForPath(context.Background(), "src/main.go", links))

	persisted, err := store.DocLinksForNote(context.Background(), "Decision.MD", 10)
	require.NoError(t, err)
	require.Len(t, persisted, 1)
	require.Equal(t, "Decision.MD", persisted[0].DstPath)
	require.NotEqual(t, "Decision.MD.md", persisted[0].DstPath)
}

func TestDocLinkerFromNotePathsResolvesSuppliedPathsAndStoredAliases(t *testing.T) {
	store, err := semdb.Open(filepath.Join(t.TempDir(), "aliases.db"))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()
	require.NoError(t, store.ReplaceNoteMetadataSnapshot(context.Background(), semdb.NoteMetadataSnapshot{
		State: semdb.NoteMetadataState{NotesHash: "notes-hash", LoadedAt: 42, Ready: true},
		Notes: []semdb.NoteMetadataRow{
			{Path: "Notes/Decision.MD", Title: "Decision", ContentHash: "a", Mtime: 1, Size: 1},
			{Path: "stale.md", Title: "Stale", ContentHash: "b", Mtime: 1, Size: 1},
		},
		PropertyValues: []semdb.NotePropertyValueRow{
			{NotePath: "Notes/Decision.MD", PropertyName: "aliases", Source: semdb.NotePropertySourceFrontmatter, ValueText: "DEC-001", ValueNorm: "dec-001", ValueKind: semdb.NotePropertyValueString, IsList: true},
			{NotePath: "stale.md", PropertyName: "aliases", Source: semdb.NotePropertySourceFrontmatter, ValueText: "STALE", ValueNorm: "stale", ValueKind: semdb.NotePropertyValueString, IsList: true},
		},
	}))

	linker, err := NewDocLinkerFromNotePaths([]paths.NotePath{"Notes/Decision.MD"}, store)
	require.NoError(t, err)
	require.NotNil(t, linker)

	links := linker.LinksForCode("src/main.go", []byte("package main\n// See [[Decision]] and [[DEC-001]] and [[STALE]]\n"), codeanchor.FileContext{})
	require.Len(t, links, 1)
	require.Equal(t, "Notes/Decision.MD", links[0].DstPath)
	require.Equal(t, "go", links[0].Lang)
	occurrences := codeanchor.DecodeDocLinkOccurrences(links[0].MetaJSON)
	require.Len(t, occurrences, 2)
	require.Equal(t, "Decision", occurrences[0].RawTarget)
	require.Equal(t, "DEC-001", occurrences[1].RawTarget)
	require.Equal(t, 2, occurrences[0].Line)
	require.Equal(t, 2, occurrences[1].Line)
}

func TestDocLinkerFromNotePathsRejectsNonCanonicalPath(t *testing.T) {
	linker, err := NewDocLinkerFromNotePaths([]paths.NotePath{"./notes/decision.md"}, nil)
	require.Nil(t, linker)
	require.Error(t, err)
}

func TestDocLinkerGroupsMultipleOccurrencesAndExtractsUnresolvedInputs(t *testing.T) {
	linker, err := NewDocLinkerFromNotePathsAndAliases(
		[]paths.NotePath{"docs/Spec.md"},
		map[string][]string{"docs/Spec.md": {"SPEC-42"}},
	)
	require.NoError(t, err)

	src := `package sample
// Line two references [[Spec#Intro]] and [spec link](docs/Spec.md#^block-1)
// Line three mentions @SPEC-42 and unresolved [[FutureNote]]
func Sample() {}
`
	links, inputs := linker.LinksAndInputsForCode("src/sample.go", []byte(src), codeanchor.FileContext{})
	require.Len(t, links, 1)
	require.Equal(t, "docs/Spec.md", links[0].DstPath)
	require.Equal(t, "go", links[0].Lang)
	require.Equal(t, "// Line two references [[Spec#Intro]] and [spec link](docs/Spec.md#^block-1)", links[0].Snippet)

	occs := codeanchor.DecodeDocLinkOccurrences(links[0].MetaJSON)
	require.Len(t, occs, 3)
	require.Equal(t, codeanchor.CodeNoteRefOccurrence{
		Line:      2,
		Kind:      "wikilink",
		Fragment:  "Intro",
		RawTarget: "Spec#Intro",
		Snippet:   "// Line two references [[Spec#Intro]] and [spec link](docs/Spec.md#^block-1)",
	}, occs[0])
	require.Equal(t, codeanchor.CodeNoteRefOccurrence{
		Line:      2,
		Kind:      "mdlink",
		Fragment:  "^block-1",
		RawTarget: "docs/Spec.md#^block-1",
		Snippet:   "// Line two references [[Spec#Intro]] and [spec link](docs/Spec.md#^block-1)",
	}, occs[1])
	require.Equal(t, codeanchor.CodeNoteRefOccurrence{
		Line:      3,
		Kind:      "mention",
		Fragment:  "",
		RawTarget: "SPEC-42",
		Snippet:   "// Line three mentions @SPEC-42 and unresolved [[FutureNote]]",
	}, occs[2])

	require.Contains(t, inputs, "spec")
	require.Contains(t, inputs, "spec-42")
	require.Contains(t, inputs, "futurenote")

	// WithExcludes suppresses both resolved doc links and candidate link inputs.
	filtered := linker.WithExcludes([]string{"src/sample.go"})
	excludedLinks, excludedInputs := filtered.LinksAndInputsForCode("src/sample.go", []byte(src), codeanchor.FileContext{})
	require.Empty(t, excludedLinks)
	require.Empty(t, excludedInputs)
	keptLinks, keptInputs := filtered.LinksAndInputsForCode("src/other.go", []byte(src), codeanchor.FileContext{})
	require.Len(t, keptLinks, 1)
	require.NotEmpty(t, keptInputs)
}
