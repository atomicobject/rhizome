package schema

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDeclaredTypeAliasCompileContract(t *testing.T) {
	for _, tc := range []struct{ name, sdl, code string }{
		{"another type's name", `type Raw @node(paths:["raw/*.md"], declaredTypes:["decision"]){a:String}
type Decision @node(paths:["decisions/*.md"]){a:String}`, "declared_type_alias_conflict"},
		{"default type", `type Reference @node(default: true, declaredTypes:["reference-doc"]){a:String}`, "declared_type_alias_role"},
		{"extension", `type Raw @node(paths:["raw/*.md"]){a:String}
extend type Raw @node(declaredTypes:["raw-file"])`, "declared_types_extension"},
		{"embedded type", `type Item implements Section @node(locator:EMBEDDED, declaredTypes:["item"]){extra:String}`, "declared_type_alias_role"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := recordSchema(t, tc.sdl)
			requireCompileError(t, err, tc.code)
		})
	}

	schema, err := recordSchema(t, `type B @node(paths:["b/*.md"], declaredTypes:["shared", "b"]){a:String}
type A @node(paths:["a/*.md"], declaredTypes:["shared"]){a:String}`)
	require.NoError(t, err)
	require.Equal(t, []string{"A", "B"}, schema.TypesDeclaredAs("Shared"))
	require.Empty(t, schema.TypesDeclaredAs("sha-red"))
}
