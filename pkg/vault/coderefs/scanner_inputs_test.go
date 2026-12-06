package coderefs

import (
	"testing"

	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestScanFileWithInputs_ExtractsResolvedAndUnresolvedKeys(t *testing.T) {
	cache := obsidian.BuildNotePathCacheWithAliases(
		[]string{"docs/Existing.md", "docs/Budget#USD.md"},
		map[string][]string{"docs/Existing.md": {"SPEC-001"}},
	)

	src := `package demo
// Resolved: [[SPEC-001#Requirements]] and [budget](docs/Budget%23USD.md#cap) and @Existing
// Unresolved: [[Future/NewSpec.md#Intro|Custom]] and [later](notes/Missing%20Note.md#sec) and @FutureMention
// Ignored links: [web](https://example.com/a.md) [http](http://example.com/b.md) [mail](mailto:dev@example.com) [local](#anchor) [empty]() [proto](//cdn.example.com/x.md)
// Non-mention email: user@example.com
func Demo() {}
`

	refs, keys, err := ScanFileWithInputs("src/demo.go", []byte(src), cache)
	require.NoError(t, err)
	require.Len(t, refs, 3)

	// Resolved refs and unresolved candidates are all present, normalized with paths.LinkKey.
	require.Contains(t, keys, "spec-001")
	require.Contains(t, keys, "existing")
	require.Contains(t, keys, "existing.md")
	require.Contains(t, keys, "budget#usd")
	require.Contains(t, keys, "budget#usd.md")
	require.Contains(t, keys, "newspec")
	require.Contains(t, keys, "newspec.md")
	require.Contains(t, keys, "missing note")
	require.Contains(t, keys, "missing note.md")
	require.Contains(t, keys, "futuremention")

	// External URLs, fragment-only links, empty links, and emails must not pollute keys.
	require.NotContains(t, keys, "a.md")
	require.NotContains(t, keys, "b.md")
	require.NotContains(t, keys, "dev@example.com")
	require.NotContains(t, keys, "anchor")
	require.NotContains(t, keys, "x.md")
	require.NotContains(t, keys, "example.com")

	// Nil noteCache still extracts all candidate keys with zero resolved refs.
	nilRefs, nilKeys, err := ScanFileWithInputs("src/demo.go", []byte(src), nil)
	require.NoError(t, err)
	require.Empty(t, nilRefs)
	require.Contains(t, nilKeys, "spec-001")
	require.Contains(t, nilKeys, "newspec")
	require.Contains(t, nilKeys, "missing note")
	require.Contains(t, nilKeys, "futuremention")
}
