package mcp

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	ontologyquery "github.com/atomicobject/rhizome/pkg/ontology/query"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"
)

func TestOntologyQuerySchemaHandlerSharesSelectedContract(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	dir := filepath.Join(root, ".rhizome", "ontology")
	require.NoError(t, os.MkdirAll(dir, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "schema.graphql"), []byte(`type Project @node(paths: ["projects/*.md"]) { status: String! }`), 0644))
	handler := OntologyQuerySchemaTool(Config{VaultPath: root})
	call := func(value any) *mcp.CallToolResult {
		t.Helper()
		result, err := handler(context.Background(), mcp.CallToolRequest{Params: mcp.CallToolParams{Arguments: map[string]any{"type": value}}})
		require.NoError(t, err)
		return result
	}
	type payload struct {
		Schema          string   `json:"schema"`
		Type            string   `json:"type"`
		Scope           string   `json:"scope"`
		ReferencedTypes []string `json:"referencedTypes"`
		Roots           []struct {
			Name string `json:"name"`
		} `json:"roots"`
	}
	decode := func(result *mcp.CallToolResult) payload {
		t.Helper()
		require.False(t, result.IsError)
		var out payload
		require.NoError(t, json.Unmarshal([]byte(result.Content[0].(mcp.TextContent).Text), &out))
		return out
	}

	full := decode(call(""))
	require.Empty(t, full.Type)
	require.Contains(t, full.Schema, "type Project implements NoteNode & Node & Note {")
	require.Contains(t, full.Schema, "type CodeSymbol implements Node {")
	require.Contains(t, full.Schema, "type Query {")

	selected := decode(call("Project"))
	require.Equal(t, "Project", selected.Type)
	require.Equal(t, "type-fragment", selected.Scope)
	require.Len(t, selected.Roots, 1)
	require.Equal(t, "project", selected.Roots[0].Name)
	require.Contains(t, selected.ReferencedTypes, "NodeRef")
	require.Contains(t, selected.Schema, "type Project implements NoteNode & Node & Note {")
	require.Contains(t, selected.Schema, "status: String!")
	require.NotContains(t, selected.Schema, "type CodeSymbol")
	require.NotContains(t, selected.Schema, "type NodeRefResolution")

	for value, message := range map[any]string{
		"Missing": `public query type "Missing" not found`,
		3:         "type must be a string",
	} {
		result := call(value)
		require.True(t, result.IsError)
		require.Contains(t, result.Content[0].(mcp.TextContent).Text, message)
	}
}

func TestOntologyQuerySchemaHandlerExpandsAndValidatesOptions(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	dir := filepath.Join(root, ".rhizome", "ontology")
	require.NoError(t, os.MkdirAll(dir, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "schema.graphql"), []byte(`
type Project @node(paths: ["projects/*.md"]) { owner: Person @link }
type Person @node(paths: ["people/*.md"]) { name: String! team: Team @link }
type Team @node(paths: ["teams/*.md"]) { name: String! }
`), 0644))
	handler := OntologyQuerySchemaTool(Config{VaultPath: root})
	call := func(args map[string]any) *mcp.CallToolResult {
		t.Helper()
		result, err := handler(context.Background(), mcp.CallToolRequest{Params: mcp.CallToolParams{Arguments: args}})
		require.NoError(t, err)
		return result
	}
	for _, args := range []map[string]any{
		{"type": "Project", "depth": float64(1), "maxBytes": float64(131072)},
		{"types": []any{"Project", "Person"}},
	} {
		result := call(args)
		require.False(t, result.IsError)
		var payload ontologyquery.SchemaDiscovery
		require.NoError(t, json.Unmarshal([]byte(result.Content[0].(mcp.TextContent).Text), &payload))
		require.Contains(t, payload.IncludedTypes, "Project")
		require.Contains(t, payload.IncludedTypes, "Person")
		require.Contains(t, payload.ReferencedTypes, "Team")
		require.NotContains(t, payload.IncludedTypes, "Team")
		require.Contains(t, payload.Schema, "type Person")
	}
	for _, args := range []map[string]any{
		{"type": 3},
		{"types": "Project"},
		{"types": []any{"Project", 3}},
		{"type": "Project", "types": []any{"Person"}},
		{"depth": float64(1)},
		{"type": "Project", "depth": float64(1.5)},
		{"type": "Project", "depth": float64(3)},
		{"type": "Project", "maxBytes": float64(-1)},
		{"map": "true"},
		{"about": "project"},
		{"map": true, "about": 42},
		{"map": true, "type": "Project", "about": "project"},
	} {
		require.True(t, call(args).IsError, "%v", args)
	}
}

func TestOntologyQuerySchemaHandlerSupportsMapAndAbout(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	dir := filepath.Join(root, ".rhizome", "ontology")
	require.NoError(t, os.MkdirAll(dir, 0755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "schema.graphql"), []byte(`
"""Tracks shipments waiting for QA approval."""
type Dispatch @node(paths: ["dispatches/*.md"]) { approval: [ShippingRelease!] @link }
"""QA approval for outgoing shipments."""
type ShippingRelease @node(paths: ["releases/*.md"]) { outgoing: [Dispatch!]! @reverse(field: "approval") }
type Person @node(paths: ["people/*.md"]) { name: String! }
`), 0644))
	handler := OntologyQuerySchemaTool(Config{VaultPath: root})
	call := func(args map[string]any) *mcp.CallToolResult {
		t.Helper()
		result, err := handler(context.Background(), mcp.CallToolRequest{Params: mcp.CallToolParams{Arguments: args}})
		require.NoError(t, err)
		return result
	}

	res := call(map[string]any{"map": true, "about": "approval"})
	require.False(t, res.IsError)
	var mapped ontologyquery.SchemaDiscovery
	require.NoError(t, json.Unmarshal([]byte(res.Content[0].(mcp.TextContent).Text), &mapped))
	require.Equal(t, "map", mapped.Scope)
	require.Equal(t, "approval", mapped.About)
	require.NotEmpty(t, mapped.SchemaHash)
	require.Empty(t, mapped.Schema)
	require.NotNil(t, mapped.Map)
	require.Equal(t, []string{"Dispatch", "ShippingRelease"}, mapped.IncludedTypes)

	typo := call(map[string]any{"map": true, "type": "ShipingRelease"})
	require.True(t, typo.IsError)
	require.Contains(t, typo.Content[0].(mcp.TextContent).Text, "ShippingRelease")
}
