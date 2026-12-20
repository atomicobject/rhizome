package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/testutil/sqlitefixture"
	"github.com/atomicobject/rhizome/pkg/vault/coderefs"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"
)

func TestMCPToolsReadCodeRefsFromSQLiteStoreWithoutCache(t *testing.T) {
	t.Parallel()
	env := testkit.Env(t)
	env.LookupEnv = os.LookupEnv
	ctx := vaultconfig.WithEnv(context.Background(), env)

	tempDir := t.TempDir()
	vaultPath := filepath.Join(tempDir, "vault")
	require.NoError(t, os.MkdirAll(filepath.Join(vaultPath, "docs"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(vaultPath, "pkg"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(vaultPath, ".rhizome"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(vaultPath, ".rhizome", "config.yml"), []byte("notes:\n  includes: [\"docs/**/*.md\"]\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(vaultPath, "docs", "Decision.md"), []byte("---\naliases: [DEC-001]\nsummary: sqlite coderef decision\n---\n# Decision\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(vaultPath, "docs", "Orphan.md"), []byte("# Orphan\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(vaultPath, "pkg", "worker.go"), []byte("package pkg\n"), 0o644))

	obsidianConfig := filepath.Join(tempDir, "obsidian.json")
	cfgBody, err := json.Marshal(map[string]any{
		"vaults": map[string]any{
			"vault": map[string]string{"path": vaultPath},
		},
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(obsidianConfig, cfgBody, 0o644))
	env.ObsidianConfigFile = obsidianConfig

	store, err := sqlitefixture.Open(filepath.Join(tempDir, "index.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	vaultDef := obsidian.VaultDefinition{Name: "vault", Root: vaultPath, Includes: []string{"docs/**/*.md"}}
	noteMeta := configuredMCPNoteMetadata(t)
	_, err = noteMeta.EnsureIndexed(ctx, vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)

	metaJSON, err := codeanchor.EncodeDocLinkOccurrences([]codeanchor.CodeNoteRefOccurrence{
		{Line: 7, Kind: string(coderefs.RefKindWikilink), RawTarget: "DEC-001", Snippet: "// See [[DEC-001]]."},
		{Line: 19, Kind: string(coderefs.RefKindMention), RawTarget: "DEC-001", Snippet: "// Also @DEC-001."},
	})
	require.NoError(t, err)
	require.NoError(t, store.ReplaceDocLinksForPath(ctx, "pkg/worker.go", []codeanchor.DocLink{{
		SrcType:  "code",
		SrcPath:  "pkg/worker.go",
		DstKind:  "note",
		DstPath:  "docs/Decision.md",
		Lang:     "go",
		Snippet:  "// See [[DEC-001]].",
		MetaJSON: metaJSON,
	}}))

	cfg := Config{
		Vault:                  &repoconfig.Vault{Env: env, Name: "vault"},
		VaultPath:              vaultPath,
		VaultDef:               vaultDef,
		IntelStore:             store,
		NoteMetadata:           noteMeta,
		IncludeCodeRefSnippets: true,
	}

	t.Run("files tool returns occurrence code links", func(t *testing.T) {
		resp, err := FilesTool(cfg)(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name: "files",
				Arguments: map[string]any{
					"inputs":           []any{"docs/Decision.md"},
					"includeBacklinks": true,
					"includeContent":   false,
				},
			},
		})
		require.NoError(t, err)
		text, ok := resp.Content[0].(mcp.TextContent)
		require.True(t, ok)

		var parsed FilesResponse
		require.NoError(t, json.Unmarshal([]byte(text.Text), &parsed))
		require.Len(t, parsed.Files, 1)
		require.Equal(t, []CodeLink{
			{File: "pkg/worker.go", Line: 7, Source: string(coderefs.RefKindWikilink), Snippet: "// See [[DEC-001]]."},
			{File: "pkg/worker.go", Line: 19, Source: string(coderefs.RefKindMention), Snippet: "// Also @DEC-001."},
		}, parsed.Files[0].CodeLinks)
	})

	t.Run("file_context tool reads code refs from store", func(t *testing.T) {
		resp, err := FileContextTool(cfg)(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name: "file_context",
				Arguments: map[string]any{
					"files": []any{"pkg/worker.go"},
				},
			},
		})
		require.NoError(t, err)
		text, ok := resp.Content[0].(mcp.TextContent)
		require.True(t, ok)

		var parsed ContextTextResponse
		require.NoError(t, json.Unmarshal([]byte(text.Text), &parsed))
		require.Contains(t, parsed.Text, "docs/Decision.md")
		require.Contains(t, parsed.Text, "sqlite coderef decision")
	})

	t.Run("vault_health tool counts code-referenced and truly orphaned notes", func(t *testing.T) {
		resp, err := VaultHealthTool(cfg)(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name:      "vault_health",
				Arguments: map[string]any{},
			},
		})
		require.NoError(t, err)
		text, ok := resp.Content[0].(mcp.TextContent)
		require.True(t, ok)

		var parsed VaultHealthResponse
		require.NoError(t, json.Unmarshal([]byte(text.Text), &parsed))
		require.Equal(t, 1, parsed.NotesWithCodeRef)
		require.Equal(t, 1, parsed.TrulyOrphanCount, "Decision.md has code refs; only Orphan.md is truly orphaned")
	})

	t.Run("vault_context tool applies store code ref counts", func(t *testing.T) {
		resp, err := VaultContextTool(cfg)(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name: "vault_context",
				Arguments: map[string]any{
					"profile":      "vault",
					"graphSummary": true,
					"files":        []any{"pkg/worker.go"},
				},
			},
		})
		require.NoError(t, err)
		text, ok := resp.Content[0].(mcp.TextContent)
		require.True(t, ok)

		var parsed ContextTextResponse
		require.NoError(t, json.Unmarshal([]byte(text.Text), &parsed))
		require.Contains(t, parsed.Text, "docs/Decision.md")
	})
}
