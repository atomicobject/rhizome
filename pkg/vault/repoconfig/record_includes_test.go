package repoconfig

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLocalConfigToDefinitionAutomaticRecordIncludes(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	ontDir := filepath.Join(root, ".rhizome", "modules", "demo", "ontology")
	require.NoError(t, os.MkdirAll(ontDir, 0o755))
	sdl := `
type DemoItem @node(locator: EMBEDDED) @source(
  shape: RECORD
  paths: ["model/**/*.yaml", "products/*/model/**/*.yaml", ".kb/private/*.yaml"]
  select: "items[]"
  key: {field: "id"}
  title: ["name", "id"]
  space: "demo"
  logicalKind: "demo_item"
) {
  aoId: String @field(path: "id")
  name: String @field(path: "name")
}
`
	require.NoError(t, os.WriteFile(filepath.Join(ontDir, "demo.graphql"), []byte(sdl), 0o644))

	t.Run("omitted notes.includes appends RECORD patterns without mutating cfg", func(t *testing.T) {
		cfg := &LocalConfig{}
		def := LocalConfigToDefinition(root, cfg)
		require.Equal(t, []string{"**/*.md", "model/**/*.yaml", "products/*/model/**/*.yaml"}, def.Includes)
		require.Empty(t, cfg.Notes.Includes)
	})

	t.Run("explicit markdown includes appends RECORD patterns", func(t *testing.T) {
		cfg := &LocalConfig{Notes: LocalVaultConfig{Includes: []string{"**/*.md"}}}
		def := LocalConfigToDefinition(root, cfg)
		require.Equal(t, []string{"**/*.md", "model/**/*.yaml", "products/*/model/**/*.yaml"}, def.Includes)
		require.Equal(t, []string{"**/*.md"}, cfg.Notes.Includes)
	})

	t.Run("narrowed markdown includes keeps markdown narrow and adds RECORD patterns", func(t *testing.T) {
		cfg := &LocalConfig{Notes: LocalVaultConfig{Includes: []string{"docs/**/*.md"}}}
		def := LocalConfigToDefinition(root, cfg)
		require.Equal(t, []string{"docs/**/*.md", "model/**/*.yaml", "products/*/model/**/*.yaml"}, def.Includes)
	})

	t.Run("deduplicates already-configured RECORD includes", func(t *testing.T) {
		cfg := &LocalConfig{Notes: LocalVaultConfig{Includes: []string{"**/*.md", "model/**/*.yaml"}}}
		def := LocalConfigToDefinition(root, cfg)
		require.Equal(t, []string{"**/*.md", "model/**/*.yaml", "products/*/model/**/*.yaml"}, def.Includes)
	})
}
