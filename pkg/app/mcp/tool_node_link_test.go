package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"
)

func TestNodeLinkToolPlansDurableEmbeddedLink(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeNodeLinkTestVault(t, root, nodeLinkTestSchema, map[string]string{
		"specs/001-test/spec.md": `---
type: Spec
summary: Test
---

# Spec

## User Stories

### Story A
id:: SPEC-0023.US1
status:: TODO
`,
	})
	cfg := Config{VaultPath: root, VaultDef: obsidian.VaultDefinition{Name: "vault", Path: root}}
	resp, err := NodeLinkTool(cfg)(context.Background(), mcp.CallToolRequest{
		Params: mcp.CallToolParams{
			Name: "node_link",
			Arguments: map[string]any{
				"targets": []any{"specs/001-test/spec.md#Story A"},
				"ensure":  "plan",
			},
		},
	})
	require.NoError(t, err)
	require.False(t, resp.IsError)
	payload := nodeLinkPayload(t, resp)
	require.Equal(t, "plan", payload.Ensure)
	locator := payload.Locators["specs/001-test/spec.md#Story A"]
	require.Equal(t, ontology.NodeLocatorRequiresFix, locator.Status)
	require.NotNil(t, locator.LinkTarget)
	require.Equal(t, "[[spec#^SPEC-0023-US1]]", locator.LinkTarget.Wikilink)
	require.Equal(t, "SPEC-0023-US1", locator.LinkTarget.BlockID)
	require.True(t, locator.LinkTarget.RequiresFix)
	require.Len(t, locator.FixActions, 1)
}

func TestNodeLinkToolRefusesApplyWhenReadOnly(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeNodeLinkTestVault(t, root, nodeLinkTestSchema, nil)
	resp, err := NodeLinkTool(Config{VaultPath: root, VaultDef: obsidian.VaultDefinition{Path: root}})(context.Background(), mcp.CallToolRequest{
		Params: mcp.CallToolParams{
			Name: "node_link",
			Arguments: map[string]any{
				"targets": []any{"specs/001-test/spec.md#Story A"},
				"ensure":  "apply",
			},
		},
	})
	require.NoError(t, err)
	require.True(t, resp.IsError)
	text := resp.Content[0].(mcp.TextContent).Text
	require.Contains(t, text, "apply_requires_read_write")
}

type nodeLinkToolResponse struct {
	Ensure   string                          `json:"ensure"`
	Locators map[string]ontology.NodeLocator `json:"locators"`
}

func nodeLinkPayload(t *testing.T, resp *mcp.CallToolResult) nodeLinkToolResponse {
	t.Helper()
	require.Len(t, resp.Content, 1)
	text := resp.Content[0].(mcp.TextContent).Text
	var payload nodeLinkToolResponse
	require.NoError(t, json.Unmarshal([]byte(text), &payload))
	return payload
}

func writeNodeLinkTestVault(t *testing.T, root, schema string, files map[string]string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome", "ontology"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "config.yml"), []byte("notes:\n  includes: [\"**/*.md\"]\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "ontology", "schema.graphql"), []byte(schema), 0o644))
	for rel, body := range files {
		full := filepath.Join(root, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(body), 0o644))
	}
}

const nodeLinkTestSchema = `
type UserStory implements Section @node(locator: EMBEDDED) {
  id: ID! @field @identifier(preferred: true, derivedSuffix: "US")
  status: String @field
}

type UserStoriesSection implements Section {
  stories: [UserStory!] @contains(level: H3)
}

type Spec @node(paths: ["specs/*/spec.md"]) {
  summary: String!
  userStoriesSection: UserStoriesSection @contains(level: H2, heading: "User Stories")
}
`

func TestNodeLinkToolApplyRequiresCapabilityAndPropagatesFailure(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	source := "# Spec\n\n## User Stories\n\n### Story A\nid:: SPEC-0023.US1\nstatus:: TODO\n"
	writeNodeLinkTestVault(t, root, nodeLinkTestSchema, map[string]string{"specs/001-test/spec.md": source})
	cfg := Config{VaultPath: root, VaultDef: obsidian.VaultDefinition{Path: root}, ReadWrite: true, NoteMetadata: configuredMCPNoteMetadata(t)}
	request := mcp.CallToolRequest{Params: mcp.CallToolParams{Name: "node_link", Arguments: map[string]any{"targets": []any{"specs/001-test/spec.md#Story A"}, "ensure": "apply"}}}
	response, err := NodeLinkTool(cfg)(context.Background(), request)
	require.NoError(t, err)
	require.True(t, response.IsError)
	unchanged, err := os.ReadFile(filepath.Join(root, "specs/001-test/spec.md"))
	require.NoError(t, err)
	require.Equal(t, source, string(unchanged))
	cfg.ApplyLinkTargets = func(context.Context, string, ontology.LinkTargetRequest) (ontology.LinkTargetResult, error) {
		return ontology.LinkTargetResult{Applied: true}, fmt.Errorf("source applied; index convergence incomplete")
	}
	response, err = NodeLinkTool(cfg)(context.Background(), request)
	require.NoError(t, err)
	require.True(t, response.IsError)
	text, err := json.Marshal(response)
	require.NoError(t, err)
	require.Contains(t, string(text), "source applied; index convergence incomplete")
}

func TestNodeLinkToolOnlyReportsLinksThatResolve(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	spec := "# Spec\n\n## User Stories\n\n### Story A\nstatus:: TODO\n^story-a\n"
	writeNodeLinkTestVault(t, root, nodeLinkTestSchema, map[string]string{
		"a/Twin.md":              "# Twin\n",
		"b/Twin.md":              "# Twin\n",
		"Dup.md":                 "# Dup\n",
		"a/Dup.md":               "# Dup\n",
		"a/Only.md":              "---\naliases: [Nickname]\n---\n# Only\n",
		"specs/001-test/spec.md": spec,
	})
	cfg := Config{VaultPath: root, VaultDef: obsidian.VaultDefinition{Path: root}}
	for _, test := range []struct {
		name, input, key string
		canonical        bool
		wantPath         string
		wantWikilink     string
		wantDiagnostic   string
	}{
		{name: "exact path", input: "a/Only.md", key: "a/Only.md", wantPath: "a/Only.md", wantWikilink: "[[Only]]"},
		{name: "path without extension", input: "a/Twin", key: "a/Twin.md", wantPath: "a/Twin.md", wantWikilink: "[[a/Twin]]"},
		{name: "unique name", input: "[[Only]]", key: "Only.md", wantPath: "a/Only.md", wantWikilink: "[[Only]]"},
		{name: "alias", input: "Nickname", key: "Nickname.md", wantPath: "a/Only.md", wantWikilink: "[[Only]]"},
		{name: "embedded node in a unique name", input: "spec#^story-a", key: "spec.md#^story-a", wantPath: "specs/001-test/spec.md", wantWikilink: "[[spec#^story-a]]"},
		{name: "missing name", input: "Missing", key: "Missing.md", wantDiagnostic: "note_not_found"},
		{name: "missing canonical ref", input: "Missing.md", key: "Missing.md", canonical: true, wantDiagnostic: "note_not_found"},
		{name: "same filename in another folder", input: "wrong/Only", key: "wrong/Only.md", wantDiagnostic: "note_not_found"},
		{name: "embedded node in another folder", input: "wrong/spec.md#^story-a", key: "wrong/spec.md#^story-a", wantDiagnostic: "snapshot_load_failed"},
		{name: "name that fits two notes", input: "Twin", key: "Twin.md", wantDiagnostic: "note_ambiguous"},
		{name: "name that fits a root note and another", input: "Dup", key: "Dup.md", wantDiagnostic: "note_ambiguous"},
	} {
		t.Run(test.name, func(t *testing.T) {
			arguments := map[string]any{"targets": []any{test.input}, "ensure": "plan"}
			if test.canonical {
				arguments = map[string]any{"refs": []any{map[string]any{"notePath": test.input, "kind": "NOTE"}}, "ensure": "plan"}
			}
			response, err := NodeLinkTool(cfg)(t.Context(), mcp.CallToolRequest{Params: mcp.CallToolParams{Name: "node_link", Arguments: arguments}})
			require.NoError(t, err)
			require.False(t, response.IsError, "%+v", response.Content)
			locators := nodeLinkPayload(t, response).Locators
			require.Len(t, locators, 1)
			require.Contains(t, locators, test.key)
			locator := locators[test.key]
			if test.wantDiagnostic != "" {
				require.Equal(t, ontology.NodeLocatorUnresolved, locator.Status)
				require.Nil(t, locator.LinkTarget)
				require.Len(t, locator.Diagnostics, 1)
				require.Equal(t, test.wantDiagnostic, locator.Diagnostics[0].Code)
				return
			}
			require.Equal(t, ontology.NodeLocatorLinkable, locator.Status)
			require.Equal(t, test.wantPath, locator.Ref.NotePath)
			require.True(t, locator.LinkTarget.Exists)
			require.Equal(t, test.wantWikilink, locator.LinkTarget.Wikilink)
		})
	}
}

func TestNodeLinkToolKeepsBareNameApartFromPathInBatch(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeNodeLinkTestVault(t, root, nodeLinkTestSchema, map[string]string{"Dup.md": "# Dup\n", "a/Dup.md": "# Dup\n"})
	cfg := Config{VaultPath: root, VaultDef: obsidian.VaultDefinition{Path: root}}
	for _, targets := range [][]any{{"Dup", "Dup.md"}, {"Dup.md", "Dup"}} {
		response, err := NodeLinkTool(cfg)(t.Context(), mcp.CallToolRequest{Params: mcp.CallToolParams{Name: "node_link", Arguments: map[string]any{"targets": targets}}})
		require.NoError(t, err)
		locators := nodeLinkPayload(t, response).Locators
		require.Len(t, locators, 2)
		require.Equal(t, ontology.NodeLocatorLinkable, locators["Dup.md"].Status)
		require.Equal(t, ontology.NodeLocatorUnresolved, locators["Dup"].Status)
		require.Equal(t, "note_ambiguous", locators["Dup"].Diagnostics[0].Code)
	}
}

// cancelingNoteReader cancels its request on the first note it reads.
type cancelingNoteReader struct {
	obsidian.NoteReader
	cancel context.CancelFunc
	reads  int
}

func (r *cancelingNoteReader) GetContents(def obsidian.VaultDefinition, path string) (string, error) {
	r.reads++
	r.cancel()
	return r.NoteReader.GetContents(def, path)
}

func TestNodeLinkToolStopsReadingAliasesWhenCanceled(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeNodeLinkTestVault(t, root, nodeLinkTestSchema, map[string]string{"a.md": "# A\n", "b.md": "# B\n", "c.md": "# C\n"})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	reader := &cancelingNoteReader{NoteReader: &obsidian.Note{}, cancel: cancel}
	cfg := Config{VaultPath: root, VaultDef: obsidian.VaultDefinition{Path: root}, NoteReader: reader}
	response, err := NodeLinkTool(cfg)(ctx, mcp.CallToolRequest{Params: mcp.CallToolParams{Name: "node_link", Arguments: map[string]any{"targets": []any{"Nickname"}}}})
	require.NoError(t, err)
	require.True(t, response.IsError)
	require.Contains(t, response.Content[0].(mcp.TextContent).Text, context.Canceled.Error())
	require.Equal(t, 1, reader.reads)
}
