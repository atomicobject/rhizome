package validate

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolveScopeCoversOnlyTheFileOrFolderNamed(t *testing.T) {
	root := t.TempDir()
	write := func(path string) {
		full := filepath.Join(root, path)
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte("# Note\n"), 0o644))
	}
	write("a.md")
	write("docs/other.md")
	write("docs/sub/deep.md")

	covered := map[string][]string{
		"a":              {"a.md"},
		"./a.md":         {"a.md"},
		"docs":           {"docs"},
		"docs/":          {"docs"},
		"docs//sub/.":    {"docs/sub"},
		"docs/../a.md":   {"a.md"},
		`docs\other.md`:  {"docs/other.md"},
		`docs\sub\deep`:  {"docs/sub/deep.md"},
		".":              nil,
		"docs/..":        nil,
		"docs/sub/../..": nil,
	}
	refused := []string{"a.md/", "a.md/.", "a.md/..", "a/", "missing/..", "missing/../a.md", "docs/other.md/../sub", `missing\..`, `a.md\`}
	// Windows cannot store these names.
	if runtime.GOOS != "windows" {
		write("docs /named.md")
		write("lone /named.md")
		write(`docs\both.md`)
		write("docs/both.md")
		require.NoError(t, os.Symlink("docs/sub", filepath.Join(root, "link")))
		covered["docs /named"] = []string{"docs /named.md"}
		refused = append(refused, "docs /", "docs /./", "docs /../docs /", "lone /", `docs\both.md`, "link/..", "link/../a.md")
	}

	for input, want := range covered {
		for _, spelling := range []string{input, root + "/" + input} {
			got, err := ResolveScope(root, []string{spelling})
			require.NoError(t, err, spelling)
			assert.Equal(t, want, got, spelling)
		}
	}
	for _, input := range refused {
		for _, spelling := range []string{input, root + "/" + input} {
			got, err := ResolveScope(root, []string{"docs", spelling})
			assert.ErrorContains(t, err, "in the vault at", "%q covers %q", spelling, got)
		}
	}
}
