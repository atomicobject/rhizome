package embedindex

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
)

// A label edit leaves the published ontology in place, so the persisted
// signature must equal the one a fresh rebuild would store.
func TestEmbeddingSchemaSignatureIgnoresDisplayLabel(t *testing.T) {
	signature := func(display string) string {
		t.Helper()
		root := t.TempDir()
		dir := ontoschema.OntologyDir(root)
		require.NoError(t, os.MkdirAll(dir, 0o755))
		sdl := `type Place @node(paths: ["places/*.md"]) ` + display + " { name: String }\n"
		require.NoError(t, os.WriteFile(filepath.Join(dir, "schema.graphql"), []byte(sdl), 0o644))
		schema, err := ontoschema.LoadSchema(root)
		require.NoError(t, err)
		return EmbeddingSchemaSignature(schema, "Place", "", "")
	}
	require.Equal(t, signature(""), signature(`@display(singular: "Spot")`))
}
