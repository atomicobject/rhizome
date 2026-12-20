package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	actions "github.com/atomicobject/rhizome/pkg/app/operations"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/repoconfig"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"
)

type noSourceReadFactsReader struct{ obsidian.Note }

func (noSourceReadFactsReader) GetContents(obsidian.VaultDefinition, string) (string, error) {
	panic("metadata enrichment read source bytes")
}
func (noSourceReadFactsReader) GetNotesList(obsidian.VaultDefinition) ([]string, error) {
	panic("metadata enrichment enumerated source files")
}
func (noSourceReadFactsReader) GetModTime(obsidian.VaultDefinition, string) (time.Time, error) {
	panic("metadata enrichment statted source file")
}

func TestProjectedNoteFactsUseLazyPersistedMetadataWithoutSourceReads(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	source := "---\nsummary: {text: nested, count: 3}\n---\n# Source\n#Planning"
	require.NoError(t, os.WriteFile(filepath.Join(root, "source.md"), []byte(source), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "unrelated.md"), []byte("# Other"), 0o644))
	store := newIntelStore(t)
	indexer := configuredMCPNoteMetadata(t)
	vault := obsidian.VaultDefinition{Path: root}
	_, err := indexer.EnsureIndexed(ctx, vault, &obsidian.Note{}, store)
	require.NoError(t, err)
	// The unrelated projection is valid JSON with the wrong payload shape. A
	// bounded lookup must not decode it while enriching source.md.
	_, err = store.DB().ExecContext(ctx, `UPDATE note_projection_payloads SET payload_json='[]' WHERE note_id=(SELECT id FROM notes WHERE path='unrelated.md')`)
	require.NoError(t, err)
	reader := withProjectedNoteFacts(ctx, Config{NoteMetadata: indexer, VaultDef: vault, IntelStore: store}, &noSourceReadFactsReader{})
	facts := actions.NoteFactsFromReader(reader)
	require.Equal(t, []string{"source.md", "unrelated.md"}, facts.Paths())
	first, ok := facts.LookupFact("source.md")
	require.True(t, ok)
	require.Equal(t, map[string]any{"text": "nested", "count": 3}, first.Frontmatter["summary"])
	require.Equal(t, []string{"Planning"}, first.Tags)
	require.Equal(t, source, first.Content)
	// Request-local cache retains one coherent projected result.
	_, err = store.DB().ExecContext(ctx, `UPDATE note_projection_payloads SET payload_json='[]' WHERE note_id=(SELECT id FROM notes WHERE path='source.md')`)
	require.NoError(t, err)
	second, ok := facts.LookupFact("source.md")
	require.True(t, ok)
	require.Equal(t, first, second)
}

func TestListTagsToolUsesPersistedBulkReadWithoutSourceReads(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(root, ".rhizome"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, ".rhizome", "config.yml"), []byte("notes:\n  includes: ['**/*.md']\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "alpha.md"), []byte("---\ntags: [Topic/Sub, Shared]\n---\n# Alpha"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(root, "beta.md"), []byte("# Beta\n#shared #topic/other"), 0o644))
	store := newIntelStore(t)
	indexer := configuredMCPNoteMetadata(t)
	vaultDef := obsidian.VaultDefinition{Name: "test", Path: root}
	_, err := indexer.EnsureIndexed(ctx, vaultDef, &obsidian.Note{}, store)
	require.NoError(t, err)

	handler := ListTagsTool(Config{
		Vault:        &repoconfig.Vault{Env: testkit.Env(t), Name: root},
		VaultDef:     vaultDef,
		VaultPath:    root,
		NoteReader:   &noSourceReadFactsReader{},
		NoteMetadata: indexer,
		IntelStore:   store,
	})
	res, err := handler(ctx, mcp.CallToolRequest{Params: mcp.CallToolParams{Name: "list_tags", Arguments: map[string]any{}}})
	require.NoError(t, err)
	require.False(t, res.IsError)
	var payload TagListResponse
	require.NoError(t, json.Unmarshal([]byte(res.Content[0].(mcp.TextContent).Text), &payload))
	require.Equal(t, []actions.TagSummary{
		{Name: "shared", IndividualCount: 2, AggregateCount: 2},
		{Name: "topic", IndividualCount: 0, AggregateCount: 2},
		{Name: "topic/other", IndividualCount: 1, AggregateCount: 1},
		{Name: "topic/sub", IndividualCount: 1, AggregateCount: 1},
	}, payload.Tags)
}
