package embedindex

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/ontology"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

// Text that changes is paid for again, so only a String field follows the
// written spelling. A number field keeps the text it always had.
func TestBuildOntologyNodeChunksWritesNumbersAsTheirFieldsReadThem(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write := func(name, content string) {
		path := filepath.Join(root, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
	}
	write(".rhizome/ontology/schema.graphql", `type Release @node(paths: ["*.md"]) { version: String ready: Boolean aliases: [String!] aka: [String!] @field(path: "aliases") big: Float alias: Float }`)
	write("a.md", "---\nversion: 1.10\nready: 1.0\naliases: [1.10]\nbig: 184467440737095516161\n\"\": leak\nkey: &alias other\n*alias: 7.50\nalias: 1.10\n---\n# A\n\nBody.\n")
	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)
	projection, err := ontology.ProjectNote(context.Background(), obsidian.VaultDefinition{Path: root}, &obsidian.Note{}, schema, "a.md")
	require.NoError(t, err)
	set, err := BuildOntologyNodeChunks(schema, projection, embeddings.ProviderConfig{Provider: "test", Model: "deterministic"}, 1)
	require.NoError(t, err)
	require.NotEmpty(t, set.Chunks)
	require.Contains(t, set.Texts[set.Chunks[0].ChunkID], "- aka: 1.1\n- alias: 1.1\n- aliases: 1.1\n- big: 184467440737095500000\n- ready: 1\n- version: 1.10")
}
