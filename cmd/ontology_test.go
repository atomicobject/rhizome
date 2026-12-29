package cmd

import vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/bootstrap"
	"github.com/atomicobject/rhizome/pkg/app/queryengine/runtimeproviders"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/noteformat/builtin"
	"github.com/atomicobject/rhizome/pkg/noteformat/markdown"
	ontologyquery "github.com/atomicobject/rhizome/pkg/ontology/query"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestOntologyValidateCommandReportsInvalidSchema(t *testing.T) {
	vault := setupAgentTestVault(t, map[string]string{".rhizome/ontology/schema.graphql": "type Bad {"})

	stdout, stderr, err := runRootCLI(t, vaultconfig.WithEnv(t.Context(), vault.env), []string{"ontology", "validate", "--vault", vault.name})
	require.EqualError(t, err, "ontology validation failed with 1 issue(s)")
	require.Empty(t, stderr)
	require.Contains(t, stdout, "Issues:\n- [schema_invalid] <schema>: ")
}

func TestOntologyQueryRuntimeDocsForCodeRejectsEscapedPathBeforeRead(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	provider := queryProvidersForTest(&ontologyQueryRuntime{
		live: &bootstrap.LiveRuntime{VaultDef: obsidian.VaultDefinition{Path: root}},
	}, nil)

	pack, err := provider.DocsForCode(context.Background(), ontologyquery.CodeRuntimeRequest{Path: "../outside.go"})
	require.Error(t, err)
	require.Empty(t, pack.Docs)
	require.Empty(t, pack.Notes)
}

func TestOntologyQueryRuntimeDocsForCodeUsesIndexedCoderefs(t *testing.T) {
	anchorNote := `---
summary: anchored guidance
code-anchors:
  go:
    - label: thing-guidance
      glob: pkg/*.go
---
# Anchored guidance
`
	vault := setupAgentTestVault(t, map[string]string{
		"pkg/thing.go":     "package pkg\n\n// See [[Decision]].\n",
		"docs/Decision.md": "---\nsummary: indexed decision\n---\n\n# Decision\n",
		"docs/Anchored.md": anchorNote,
	})
	ctx := vaultconfig.WithEnv(context.Background(), vault.env)
	store, err := semdb.Open(filepath.Join(vault.path, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	require.NoError(t, store.ReplaceDocLinksForPath(ctx, "pkg/thing.go", []codeanchor.DocLink{{
		SrcType: "code",
		SrcPath: "pkg/thing.go",
		DstKind: "note",
		DstPath: "docs/Decision.md",
	}}))
	require.NoError(t, store.ReplaceNoteMetadataSnapshot(ctx, semdb.NoteMetadataSnapshot{
		State: semdb.NoteMetadataState{NotesHash: "notes", LoadedAt: 1, Ready: true},
		Notes: []semdb.NoteMetadataRow{{
			Path: "docs/Decision.md", Title: "Decision", ContentHash: "decision", Mtime: 1, Size: 1,
		}},
	}))
	anchorService := codeanchor.NewServiceWithOptions(
		store,
		nil,
		codeanchor.WithBasePath(vault.path),
		codeanchor.WithWriteAccess(),
	)
	_, err = anchorService.IngestNoteSource(ctx, testkit.NoteSource(t, "docs/Anchored.md", anchorNote, 0))
	require.NoError(t, err)
	require.NoError(t, anchorService.RecomputeAnchorScopes(ctx))
	require.NoError(t, store.Close())

	live, err := bootstrap.NewLiveRuntime(ctx, bootstrap.IndexedReadOnlyRuntimeOptions(bootstrap.LiveOptions{
		VaultName: vault.name,
	}))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, live.Close()) })
	require.NoError(t, live.WaitForCodeIndex(ctx))

	provider := queryProvidersForTest(&ontologyQueryRuntime{
		live:       live,
		noteReader: &obsidian.Note{},
	}, nil)
	pack, err := provider.DocsForCode(ctx, ontologyquery.CodeRuntimeRequest{Path: "pkg/thing.go", First: 10})
	require.NoError(t, err)
	require.Contains(t, pack.Notes, ontologyquery.RuntimePath{
		Path:    "docs/Decision.md",
		Title:   "Decision",
		Kind:    "wikilink",
		Snippet: "// See [[Decision]].",
		Line:    3,
	})
	require.Contains(t, pack.Notes, ontologyquery.RuntimePath{
		Path:  "docs/Anchored.md",
		Title: "Anchored",
		Kind:  "anchor:thing-guidance",
	})
}

func TestOntologyQueryRuntimeTestsForCodeRejectsEscapedPath(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	provider := queryProvidersForTest(&ontologyQueryRuntime{
		live: &bootstrap.LiveRuntime{VaultDef: obsidian.VaultDefinition{Path: root}},
	}, nil)

	pack, err := provider.TestsForCode(context.Background(), ontologyquery.CodeRuntimeRequest{Path: "../outside.go"})
	require.NoError(t, err)
	require.False(t, pack.Available)
	require.Equal(t, "invalid_code_path", pack.Warnings[0].Code)
	require.Empty(t, pack.Tests)
}

func TestOntologyQueryRuntimeCodeForNoteFallsBackToAuthoredAnchors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	formats, err := builtin.NewRuntime()
	require.NoError(t, err)
	notePath := filepath.Join(root, "docs", "code-anchors", "runtime.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(notePath), 0o755))
	require.NoError(t, os.WriteFile(notePath, []byte(`---
code-anchors:
  go:
    - label: runtime.execute
      symbol: github.com/atomicobject/rhizome/pkg/ontology/query.executor.resolveRuntimeRoot
    - label: runtime.files
      glob: pkg/ontology/query/*.go
---
# Runtime anchors
`), 0o644))

	provider := queryProvidersForTest(&ontologyQueryRuntime{
		live: &bootstrap.LiveRuntime{VaultDef: obsidian.VaultDefinition{Path: root}},
	}, &formats)

	pack, err := provider.CodeForNote(context.Background(), ontologyquery.CodeRuntimeRequest{
		Path:  "docs/code-anchors/runtime.md",
		First: 10,
	})
	require.NoError(t, err)
	require.True(t, pack.Available)
	require.Equal(t, "docs/code-anchors/runtime.md", pack.NormalizedPath)
	require.Contains(t, pack.Code, ontologyquery.RuntimePath{
		Path:   "github.com/atomicobject/rhizome/pkg/ontology/query.executor.resolveRuntimeRoot",
		Kind:   "function",
		Reason: "runtime.execute",
	})
	require.Contains(t, pack.Code, ontologyquery.RuntimePath{
		Path:   "pkg/ontology/query/*.go",
		Kind:   "glob",
		Reason: "runtime.files",
	})
	require.Equal(t, "code_anchor_scope_unavailable", pack.Warnings[0].Code)
}

func TestOntologyQueryRuntimeCodeForNoteWarnsWhenNoAnchorsFound(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	formats, err := builtin.NewRuntime()
	require.NoError(t, err)
	notePath := filepath.Join(root, "docs", "notes", "plain.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(notePath), 0o755))
	require.NoError(t, os.WriteFile(notePath, []byte("# Plain note\n\nNo code anchors here.\n"), 0o644))

	provider := queryProvidersForTest(&ontologyQueryRuntime{
		live: &bootstrap.LiveRuntime{VaultDef: obsidian.VaultDefinition{Path: root}},
	}, &formats)

	pack, err := provider.CodeForNote(context.Background(), ontologyquery.CodeRuntimeRequest{
		Path:  "docs/notes/plain.md",
		First: 10,
	})
	require.NoError(t, err)
	require.True(t, pack.Available)
	require.Equal(t, "docs/notes/plain.md", pack.NormalizedPath)
	require.Empty(t, pack.Code)
	require.Len(t, pack.Warnings, 1)
	require.Equal(t, "code_anchors_not_found", pack.Warnings[0].Code)
	require.Equal(t, "docs/notes/plain.md", pack.Warnings[0].Path)
}

func TestOntologyQueryRuntimeCodeForNoteFailsClosedWithoutFormatRuntime(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	notePath := filepath.Join(root, "notes", "runtime.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(notePath), 0o755))
	require.NoError(t, os.WriteFile(notePath, []byte(`---
code-anchors:
  go:
    - label: must-not-default-to-markdown
      glob: pkg/**/*.go
---
`), 0o644))

	provider := queryProvidersForTest(&ontologyQueryRuntime{
		live: &bootstrap.LiveRuntime{VaultDef: obsidian.VaultDefinition{Path: root}},
	}, nil)
	pack, err := provider.CodeForNote(context.Background(), ontologyquery.CodeRuntimeRequest{Path: "notes/runtime.md"})
	require.NoError(t, err)
	require.Empty(t, pack.Code)
	require.Len(t, pack.Warnings, 1)
	require.Equal(t, "note_format_unavailable", pack.Warnings[0].Code)
	require.Contains(t, pack.Warnings[0].Message, "note format runtime is unavailable")
}

func TestOntologyQueryRuntimeCodeForNoteFailsClosedWithInvalidFormatRuntime(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	notePath := filepath.Join(root, "notes", "runtime.md")
	require.NoError(t, os.MkdirAll(filepath.Dir(notePath), 0o755))
	require.NoError(t, os.WriteFile(notePath, []byte(`---
code-anchors:
  go:
    - label: must-not-default-to-markdown
      glob: pkg/**/*.go
---
`), 0o644))
	invalid := noteformat.Runtime{}

	provider := queryProvidersForTest(&ontologyQueryRuntime{
		live: &bootstrap.LiveRuntime{VaultDef: obsidian.VaultDefinition{Path: root}},
	}, &invalid)
	pack, err := provider.CodeForNote(context.Background(), ontologyquery.CodeRuntimeRequest{Path: "notes/runtime.md"})
	require.NoError(t, err)
	require.Empty(t, pack.Code)
	require.Len(t, pack.Warnings, 1)
	require.Equal(t, "note_format_unavailable", pack.Warnings[0].Code)
}

func TestOntologyQueryRuntimeCodeForNoteDoesNotParseConfiguredHTMLFallback(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	notePath := filepath.Join(root, "notes", "runtime.html")
	require.NoError(t, os.MkdirAll(filepath.Dir(notePath), 0o755))
	require.NoError(t, os.WriteFile(notePath, []byte(`---
code-anchors:
  go:
    - label: must-not-parse
      glob: pkg/**/*.go
---
`), 0o644))
	formats, err := builtin.NewRuntime()
	require.NoError(t, err)

	provider := queryProvidersForTest(&ontologyQueryRuntime{
		live: &bootstrap.LiveRuntime{VaultDef: obsidian.VaultDefinition{Root: root, Includes: []string{"notes/*.html"}}},
	}, &formats)
	pack, err := provider.CodeForNote(context.Background(), ontologyquery.CodeRuntimeRequest{Path: "notes/runtime.html"})
	require.NoError(t, err)
	require.Empty(t, pack.Code)
	require.Equal(t, "code_anchor_fallback_unsupported_format", pack.Warnings[0].Code)
	require.Contains(t, pack.Warnings[0].Message, `format "html"`)
}

func TestOntologyQueryRuntimeCodeForNoteDoesNotParseFutureProjectableFormat(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	notePath := filepath.Join(root, "notes", "runtime.future")
	require.NoError(t, os.MkdirAll(filepath.Dir(notePath), 0o755))
	require.NoError(t, os.WriteFile(notePath, []byte(`---
code-anchors:
  go:
    - label: must-not-parse
      glob: pkg/**/*.go
---
`), 0o644))
	descriptor := futureNoteDescriptor()
	projector := &futureNoteProjector{descriptor: descriptor}
	registry, err := noteformat.NewRegistry(markdown.New(), projector)
	require.NoError(t, err)
	formats, err := noteformat.NewRuntime(registry, markdown.New(), projector)
	require.NoError(t, err)

	provider := queryProvidersForTest(&ontologyQueryRuntime{
		live: &bootstrap.LiveRuntime{VaultDef: obsidian.VaultDefinition{Root: root, Includes: []string{"notes/*.future"}}},
	}, &formats)
	pack, err := provider.CodeForNote(context.Background(), ontologyquery.CodeRuntimeRequest{Path: "notes/runtime.future"})
	require.NoError(t, err)
	require.Empty(t, pack.Code)
	require.Equal(t, "code_anchor_fallback_unsupported_format", pack.Warnings[0].Code)
	require.Contains(t, pack.Warnings[0].Message, `format "future"`)
}

type futureNoteProjector struct {
	descriptor noteformat.Descriptor
}

func (p *futureNoteProjector) Descriptor() noteformat.Descriptor { return p.descriptor }

func (p *futureNoteProjector) Project(_ noteformat.AuthoredSource) (noteformat.Projection, error) {
	return noteformat.NewProjectionWithFacts(
		p.descriptor.ProviderVersion,
		p.descriptor.ProjectionVersion,
		noteformat.ProjectionStatusCurrent,
		nil,
		p.descriptor.Capabilities,
		noteformat.ProjectionFacts{},
	)
}

func futureNoteDescriptor() noteformat.Descriptor {
	return noteformat.Descriptor{
		ID:                "future",
		Extensions:        []string{".future"},
		ProviderVersion:   "future-provider-v1",
		ProjectionVersion: "future-projection-v1",
		OwnershipPolicy:   noteformat.OwnershipExplicitInclude,
		Capabilities: noteformat.MustCapabilities(
			noteformat.CapabilitySourceReading,
			noteformat.CapabilityRootMetadataReading,
			noteformat.CapabilityAuthoredLinkExtraction,
		),
	}
}

func TestOntologyQueryRuntimeAuthoringGuideRequiresType(t *testing.T) {
	t.Parallel()

	provider := queryProvidersForTest(&ontologyQueryRuntime{}, nil)
	guide, err := provider.AuthoringGuide(context.Background(), ontologyquery.OntologyAuthoringGuideRequest{Type: ""})
	require.NoError(t, err)
	require.False(t, guide.Available)
	require.Equal(t, "type_required", guide.Warnings[0].Code)
}

func queryProvidersForTest(rt *ontologyQueryRuntime, formatOverride *noteformat.Runtime) *runtimeproviders.Providers {
	deps := ontologyquery.Deps{NoteReader: rt.noteReader}
	var anchors *codeanchor.Service
	if rt.live != nil {
		deps.VaultDef = rt.live.VaultDef
		if store := rt.live.IntelStore(); store != nil {
			deps.Store = store
		}
		anchors = rt.live.CodeAnchorService()
		if formats, err := rt.live.NoteMetadataIndexer().FormatRuntime(); err == nil {
			deps.NoteFormats = formats
		}
	}
	if rt.runtime != nil && rt.runtime.Store != nil {
		deps.Store = rt.runtime.Store
	}
	if formatOverride != nil {
		deps.NoteFormats = *formatOverride
	}
	return runtimeproviders.New(rt.schema, rt.execSchema, deps, anchors)
}
