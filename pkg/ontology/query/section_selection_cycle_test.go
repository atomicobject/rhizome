package query

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/stretchr/testify/require"
	"github.com/vektah/gqlparser/v2/ast"
)

// Seven section types that all contain each other have thousands of paths
// between them. Planning a read must not visit them all.
func TestSectionSelectionPlanningStaysBoundedOnDenseCycle(t *testing.T) {
	const types = 7
	var body strings.Builder
	body.WriteString("type Doc @node(paths: [\"docs/*.md\"]) {\n  root: S0 @contains(level: H2, heading: \"Root\")\n}\n")
	for i := range types {
		fmt.Fprintf(&body, "type S%d implements Section {\n", i)
		for j := range types {
			if i != j {
				fmt.Fprintf(&body, "  to%d: S%d @contains(level: H3, heading: \"Topic %d\")\n", j, j, j)
			}
		}
		body.WriteString("}\n")
	}
	root := t.TempDir()
	dir := filepath.Join(root, ".rhizome", "ontology")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "schema.graphql"), []byte(body.String()), 0o644))
	schema, err := ontoschema.LoadSchema(root)
	require.NoError(t, err)

	doc := &ast.Definition{Name: "Doc"}
	field := &ast.Field{Name: "root", SelectionSet: ast.SelectionSet{&ast.Field{Name: "title"}}}
	allocations := testing.AllocsPerRun(1, func() {
		require.False(t, SectionSelectionReadsIndexOnly(schema, nil, doc, field))
	})
	require.Less(t, allocations, 1000.0)
}
