package schema

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAutomaticRecordIncludesFiltersPatterns(t *testing.T) {
	t.Parallel()

	s := &Schema{
		Types: map[string]*NoteType{
			"KbItem": {
				Name:        "KbItem",
				Record:      &RecordSourceBinding{},
				SourceShape: EmbeddedSourceShapeRecord,
				SourcePaths: []string{
					"model/**/*.yaml",
					"products/*/model/**/*.yaml",
					"model/*.{yaml,yml}",
					"data/rows.json",
					"model/**/*.yaml", // duplicate
					// Must be rejected: hidden segments remain opt-in
					".kb/model/*.yaml",
					"products/.secret/model/*.yaml",
					".hidden.yaml",
					// Must be rejected: broad globs, non-structured formats, mixed families, escapes
					"**/*",
					"model/**",
					"model/*",
					"model/*.y*",
					"model/*.{yaml,json}",
					"model/*.{yaml,md}",
					"notes/**/*.md",
					"pages/*.html",
					"../outside/*.yaml",
					"/abs/model.yaml",
					"model/[bad.yaml",
					"",
				},
			},
			"ActionItem": {
				Name:        "ActionItem",
				SourceShape: EmbeddedSourceShapeCheckboxItem,
				SourcePaths: []string{"tasks/**/*.yaml"}, // non-RECORD embedded source must be ignored
			},
			"Source": {
				Name:  "Source",
				Paths: []string{"sources/**/*.yaml"}, // file-backed note type must be ignored
			},
		},
	}

	require.Equal(t, []string{
		"data/rows.json",
		"model/**/*.yaml",
		"model/*.{yaml,yml}",
		"products/*/model/**/*.yaml",
	}, s.AutomaticRecordIncludes())
}

func TestLoadAutomaticRecordIncludes(t *testing.T) {
	t.Parallel()

	t.Run("missing ontology returns nil", func(t *testing.T) {
		require.Nil(t, LoadAutomaticRecordIncludes(t.TempDir()))
		require.Nil(t, LoadAutomaticRecordIncludes(""))
	})

	t.Run("loads non-hidden RECORD paths from module ontology", func(t *testing.T) {
		root := t.TempDir()
		dir := filepath.Join(root, ".rhizome", "modules", "demo", "ontology")
		require.NoError(t, os.MkdirAll(dir, 0o755))
		sdl := `
type DemoItem @node(locator: EMBEDDED) @source(
  shape: RECORD
  paths: ["model/**/*.yaml", "products/*/model/**/*.yaml", ".kb/hidden/*.yaml"]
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
		require.NoError(t, os.WriteFile(filepath.Join(dir, "demo.graphql"), []byte(sdl), 0o644))

		require.Equal(t, []string{
			"model/**/*.yaml",
			"products/*/model/**/*.yaml",
		}, LoadAutomaticRecordIncludes(root))
	})

	t.Run("invalid SDL fails soft with nil", func(t *testing.T) {
		root := t.TempDir()
		dir := filepath.Join(root, ".rhizome", "ontology")
		require.NoError(t, os.MkdirAll(dir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "broken.graphql"), []byte("type Broken { "), 0o644))

		require.Nil(t, LoadAutomaticRecordIncludes(root))
	})
}
