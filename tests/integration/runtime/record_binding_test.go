//go:build integration

package integration

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A single watched edit keeps RECORD references bound to the vault as it is:
// renamed, re-keyed, created and deleted targets and host edits each reach the
// row without an explicit index.
func TestRuntimeRebindsRecordReferencesAfterSingleEdits(t *testing.T) {
	t.Parallel()
	vault := newRuntimeVault(t, "")
	write := func(rel, contents string) {
		path := filepath.Join(vault.root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(contents), 0o644))
	}
	write(".rhizome/config.yml", "notes:\n  includes:\n    - \"**/*.md\"\n    - \"model/*.yaml\"\n  links: wikilinks\n")
	write(".rhizome/ontology/schema.graphql", `interface Evidence { aoId: String }
type Assertion implements Evidence @node(matches: ["evidence"]) { aoId: String @field(source: "id") }
type Row @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["model/*.yaml"], select: "rows", key: {field: "id"}, title: ["id"], space: "test", logicalKind: "row") {
  id: ID @field(path: "id")
  evidence: [Evidence!] @field(path: "evidence") @references(to: ["Evidence"], targetKey: ["$fileStem", "aoId"], mode: TOLERANT, values: ELEMENTS, edge: {name: "evidenced-by"})
}
`)
	write("model/a.yaml", "rows: [{id: A, evidence: [a-1, a-2]}]\n")
	write("evidence/one.md", "---\nid: a-1\n---\n# One\n")
	write("evidence/two.md", "---\nid: a-2\n---\n# Two\n")
	indexed := vault.run(nil, "index")
	require.NoError(t, indexed.err, "stdout=%s stderr=%s", indexed.stdout, indexed.stderr)
	vault.requireLiveRuntime(t)

	targets := func() []string {
		result := vault.run(nil, "ontology", "query", "--query", `{ row(first: 10) { evidence { ... on Assertion { path } } } }`)
		if result.err != nil {
			return []string{"error: " + result.stderr}
		}
		var response struct {
			Data struct {
				Row []struct{ Evidence []struct{ Path string } }
			}
		}
		if err := json.Unmarshal([]byte(result.stdout), &response); err != nil || len(response.Data.Row) != 1 {
			return []string{"unexpected: " + result.stdout}
		}
		paths := []string{}
		for _, target := range response.Data.Row[0].Evidence {
			paths = append(paths, target.Path)
		}
		return paths
	}
	require.Equal(t, []string{"evidence/one.md", "evidence/two.md"}, targets())

	for _, step := range []struct {
		name string
		edit func()
		want []string
	}{
		{"renamed target keeps its key", func() {
			require.NoError(t, os.Rename(filepath.Join(vault.root, "evidence", "two.md"), filepath.Join(vault.root, "evidence", "moved.md")))
		}, []string{"evidence/one.md", "evidence/moved.md"}},
		{"target key changed", func() { write("evidence/one.md", "---\nid: a-9\n---\n# One\n") }, []string{"evidence/moved.md"}},
		{"created target", func() { write("evidence/new.md", "---\nid: a-1\n---\n# New\n") }, []string{"evidence/new.md", "evidence/moved.md"}},
		{"host record edit", func() { write("model/a.yaml", "rows: [{id: A, evidence: [moved, one]}]\n") }, []string{"evidence/moved.md", "evidence/one.md"}},
		{"deleted target", func() { require.NoError(t, os.Remove(filepath.Join(vault.root, "evidence", "moved.md"))) }, []string{"evidence/one.md"}},
	} {
		step.edit()
		require.EventuallyWithT(t, func(c *assert.CollectT) {
			assert.Equal(c, step.want, targets())
		}, 90*time.Second, time.Second, "%s: the runtime's watcher rebinds the row", step.name)
	}
}

// Retyping or deleting one of two notes that share a RECORD lookup key resolves
// the previously ambiguous reference on the next production index without
// editing the host.
func TestIndexInProcessRebindsAmbiguousRecordTargetRetypedOut(t *testing.T) {
	t.Parallel()
	vault := newRuntimeVault(t, "")
	write := func(rel, contents string) {
		path := filepath.Join(vault.root, filepath.FromSlash(rel))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(contents), 0o644))
	}
	write(".rhizome/config.yml", "notes:\n  includes:\n    - \"**/*.md\"\n    - \"model/*.yaml\"\n  links: wikilinks\n")
	write(".rhizome/ontology/schema.graphql", `type Plain @node(default: true) { title: String }
type Assertion @node(matches: ["evidence AND kind:assertion"]) { aoId: String @field(source: "id") }
type Row @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["model/*.yaml"], select: "rows", key: {field: "id"}, title: ["id"], space: "test", logicalKind: "row") {
  id: ID @field(path: "id")
  evidence: [Assertion!] @field(path: "evidence") @references(to: ["Assertion"], targetKey: ["aoId"], mode: TOLERANT, values: ELEMENTS, edge: {name: "evidenced-by"})
}
`)
	write("model/a.yaml", "rows: [{id: A, evidence: [dup-1, dup-2]}]\n")
	write("evidence/one.md", "---\nkind: assertion\nid: dup-1\n---\n# One\n")
	write("evidence/two.md", "---\nkind: assertion\nid: dup-1\n---\n# Two\n")
	write("evidence/three.md", "---\nkind: assertion\nid: dup-2\n---\n# Three\n")
	write("evidence/four.md", "---\nkind: assertion\nid: dup-2\n---\n# Four\n")

	indexInProcess := func() {
		res := vault.run(nil, "index", "--in-process")
		require.NoError(t, res.err, "stdout=%s stderr=%s", res.stdout, res.stderr)
	}
	targets := func() []string {
		res := vault.run(nil, "ontology", "query", "--query", `{ row(first: 10) { evidence { path } } }`)
		require.NoError(t, res.err, "stdout=%s stderr=%s", res.stdout, res.stderr)
		var response struct {
			Data struct {
				Row []struct{ Evidence []struct{ Path string } }
			}
		}
		require.NoError(t, json.Unmarshal([]byte(res.stdout), &response))
		require.Len(t, response.Data.Row, 1)
		paths := []string{}
		for _, target := range response.Data.Row[0].Evidence {
			paths = append(paths, target.Path)
		}
		return paths
	}

	indexInProcess()
	require.Empty(t, targets(), "both references start ambiguous")

	// Retype one duplicate out of the target type without touching the host.
	write("evidence/one.md", "---\nkind: other\nid: dup-1\n---\n# One\n")
	indexInProcess()
	require.Equal(t, []string{"evidence/two.md"}, targets())

	// Delete one duplicate of the second key without touching the host.
	require.NoError(t, os.Remove(filepath.Join(vault.root, "evidence", "three.md")))
	indexInProcess()
	require.Equal(t, []string{"evidence/two.md", "evidence/four.md"}, targets())
}
