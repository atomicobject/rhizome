package schema

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/noteformat/builtin"
	"github.com/stretchr/testify/require"
)

type stubNoteFormatProvider struct {
	descriptor noteformat.Descriptor
}

func (p stubNoteFormatProvider) Descriptor() noteformat.Descriptor {
	return p.descriptor
}

func TestAutomaticRecordIncludesFiltersPatterns(t *testing.T) {
	t.Parallel()

	registry, err := builtin.NewRegistry()
	require.NoError(t, err)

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
					"model/*.toml",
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
	}, s.AutomaticRecordIncludes(registry))

	require.Empty(t, s.AutomaticRecordIncludes(noteformat.Registry{}))
}

func TestAutomaticRecordIncludesUsesRegistryDescriptors(t *testing.T) {
	t.Parallel()

	registry, err := noteformat.NewRegistry(
		stubNoteFormatProvider{descriptor: noteformat.Descriptor{
			ID:                "custom",
			Extensions:        []string{".cst", ".custom"},
			ProviderVersion:   "v1",
			ProjectionVersion: "v1",
			OwnershipPolicy:   noteformat.OwnershipExplicitInclude,
			Capabilities:      noteformat.MustCapabilities(noteformat.CapabilitySourceReading),
		}},
		stubNoteFormatProvider{descriptor: noteformat.Descriptor{
			ID:                "defaultfmt",
			Extensions:        []string{".def"},
			ProviderVersion:   "v1",
			ProjectionVersion: "v1",
			OwnershipPolicy:   noteformat.OwnershipDefault,
			Capabilities:      noteformat.MustCapabilities(noteformat.CapabilitySourceReading),
		}},
	)
	require.NoError(t, err)

	s := &Schema{
		Types: map[string]*NoteType{
			"Custom": {
				Name:        "Custom",
				Record:      &RecordSourceBinding{},
				SourceShape: EmbeddedSourceShapeRecord,
				SourcePaths: []string{
					"records/*.cst",
					"records/*.{cst,custom}",
					"records/*.{cst,def}",
					"records/*.def",
					"records/*.yaml",
				},
			},
		},
	}

	require.Equal(t, []string{
		"records/*.cst",
		"records/*.{cst,custom}",
	}, s.AutomaticRecordIncludes(registry))
}

func TestLoadAutomaticRecordIncludes(t *testing.T) {
	t.Parallel()

	registry, err := builtin.NewRegistry()
	require.NoError(t, err)

	t.Run("missing ontology returns nil", func(t *testing.T) {
		require.Nil(t, LoadAutomaticRecordIncludes(t.TempDir(), registry))
		require.Nil(t, LoadAutomaticRecordIncludes("", registry))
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
		}, LoadAutomaticRecordIncludes(root, registry))
	})

	t.Run("invalid SDL fails soft with nil", func(t *testing.T) {
		root := t.TempDir()
		dir := filepath.Join(root, ".rhizome", "ontology")
		require.NoError(t, os.MkdirAll(dir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "broken.graphql"), []byte("type Broken { "), 0o644))

		require.Nil(t, LoadAutomaticRecordIncludes(root, registry))
	})
}
