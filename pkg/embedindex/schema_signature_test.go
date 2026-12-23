package embedindex

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
)

// A label or documentation edit leaves the published ontology in place, so the persisted
// signature must equal the one a fresh rebuild would store.
func TestEmbeddingSchemaSignatureIgnoresPresentationAndDocumentation(t *testing.T) {
	signature := func(header, field string) string {
		t.Helper()
		root := t.TempDir()
		dir := ontoschema.OntologyDir(root)
		require.NoError(t, os.MkdirAll(dir, 0o755))
		sdl := `type Place @node(paths: ["places/*.md"]) ` + header + " { " + field + " }\n"
		require.NoError(t, os.WriteFile(filepath.Join(dir, "schema.graphql"), []byte(sdl), 0o644))
		schema, err := ontoschema.LoadSchema(root)
		require.NoError(t, err)
		return EmbeddingSchemaSignature(schema, "Place", "", "")
	}
	plain := signature("", "name: String")
	require.Equal(t, plain, signature(`@display(singular: "Spot")`, "name: String"))
	require.Equal(t, plain, signature(`@guidance(meaning: "Where")`, `"A name." name: String @guidance(agentImplications: "Ask")`))
	require.NotEqual(t, plain, signature("", "name: String!"))
}
