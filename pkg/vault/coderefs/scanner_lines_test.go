package coderefs

import (
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Every fixture has one linked comment on the last line of a multi-line string
// and another on the following line. Both must report their source line.
func TestScanFileReportsSourceLineAfterMultilineStrings(t *testing.T) {
	tests := []struct {
		name   string
		paths  []string
		source string
		want   []int
	}{
		{"double-quoted, escaped newline",
			[]string{"a.c", "a.h", "a.cpp", "a.hpp", "a.cc", "a.cs", "a.rs", "a.js", "a.jsx", "a.mjs", "a.cjs", "a.ts", "a.tsx", "a.mts", "a.cts", "a.scss", "a.sass", "a.less", "a.styl", "a.php"},
			"x = \"one \\\ntwo \\\nthree\"; // [[Target]]\n// [[Target]]\n", []int{3, 4}},
		{"single-quoted, escaped newline",
			[]string{"a.js", "a.jsx", "a.ts", "a.tsx", "a.scss", "a.less"},
			"x = 'one \\\ntwo \\\nthree'; // [[Target]]\n// [[Target]]\n", []int{3, 4}},
		{"double-quoted, plain newline",
			[]string{"a.rs", "a.php"},
			"x = \"one\ntwo\nthree\"; // [[Target]]\n// [[Target]]\n", []int{3, 4}},
		{"single-quoted, plain newline",
			[]string{"a.php"},
			"$x = 'one\ntwo\nthree'; // [[Target]]\n// [[Target]]\n", []int{3, 4}},
		{"raw string holding a quoted multi-line value",
			[]string{"a.go"},
			"var q = `select 'one\ntwo\nthree'` // [[Target]]\n// [[Target]]\n", []int{3, 4}},
		{"raw string holding a trailing backslash",
			[]string{"a.go"},
			"var q = `echo \"one \\\ntwo \\\nthree\"` // [[Target]]\n// [[Target]]\n", []int{3, 4}},
		{"template literal holding a quoted multi-line value",
			[]string{"a.js", "a.jsx", "a.mjs", "a.cjs", "a.ts", "a.tsx", "a.mts", "a.cts"},
			"const q = `it's ${n}\ntwo\nthat's`; // [[Target]]\n// [[Target]]\n", []int{3, 4}},
		{"text block with escaped newline",
			[]string{"a.java"},
			"var q = \"\"\"\n  one \\\n  two \\\n  three\"\"\"; // [[Target]]\n// [[Target]]\n", []int{4, 5}},
		{"raw string literal",
			[]string{"a.cs"},
			"var q = \"\"\"\n  one 'x'\n  two \\\n  \"\"\"; // [[Target]]\n// [[Target]]\n", []int{4, 5}},
		{"verbatim string",
			[]string{"a.cs"},
			"var q = @\"C:\\one\\\ntwo\\\nthree\"; // [[Target]]\n// [[Target]]\n", []int{3, 4}},
		{"prefixed raw string",
			[]string{"a.cpp", "a.hpp", "a.cc"},
			"auto q = R\"(one \\\ntwo \\\nthree)\"; // [[Target]]\n// [[Target]]\n", []int{3, 4}},
		{"hashed raw string",
			[]string{"a.rs"},
			"let q = r#\"one \\\ntwo \\\nthree\"#; // [[Target]]\n// [[Target]]\n", []int{3, 4}},
		{"lifetimes spanning lines",
			[]string{"a.rs"},
			"fn f<'a>(\n  x: &str,\n) -> &'a str { x } // [[Target]]\n// [[Target]]\n", []int{3, 4}},
		{"block-comment languages, escaped newline",
			[]string{"a.css", "a.pcss"},
			"a { content: \"one \\\ntwo \\\nthree\"; } /* [[Target]] */\n/* [[Target]] */\n", []int{3, 4}},
		{"single-quoted CSS, escaped newline",
			[]string{"a.css", "a.pcss"},
			"a { content: 'one \\\ntwo \\\nthree'; } /* [[Target]] */\n/* [[Target]] */\n", []int{3, 4}},
		{"hash comments, double-quoted, escaped newline",
			[]string{"a.py", "a.rb", "a.sh", "a.bash", "a.zsh"},
			"x=\"one \\\ntwo \\\nthree\" # [[Target]]\n# [[Target]]\n", []int{3, 4}},
		{"hash comments, single-quoted, escaped newline",
			[]string{"a.py", "a.rb", "a.sh", "a.bash", "a.zsh"},
			"x='one \\\ntwo \\\nthree' # [[Target]]\n# [[Target]]\n", []int{3, 4}},
		{"hash comments, plain newline",
			[]string{"a.rb", "a.sh", "a.bash", "a.zsh"},
			"x='one\ntwo\nthree' # [[Target]]\n# [[Target]]\n", []int{3, 4}},
		{"triple double quotes",
			[]string{"a.py"},
			"x = \"\"\"one \\\ntwo [[Target]]\nthree\"\"\" # [[Target]]\n# [[Target]]\n", []int{2, 3, 4}},
		{"triple single quotes",
			[]string{"a.py"},
			"x = '''one \\\ntwo [[Target]]\nthree''' # [[Target]]\n# [[Target]]\n", []int{2, 3, 4}},
		{"unterminated string",
			[]string{"a.py"},
			"x = 'one\ntwo = 2 # [[Target]]\n# [[Target]]\n", []int{2, 3}},
		{"attribute, escaped newline",
			[]string{"a.html", "a.htm", "a.xhtml", "a.astro", "a.vue", "a.svelte"},
			"<p title=\"one \\\ntwo \\\nthree\"></p> <!-- [[Target]] -->\n<!-- [[Target]] -->\n", []int{3, 4}},
		{"template literal in markup, escaped newline",
			[]string{"a.html", "a.astro", "a.vue", "a.svelte"},
			"<script>x = `one \\\ntwo \\\nthree`</script> <!-- [[Target]] -->\n<!-- [[Target]] -->\n", []int{3, 4}},
	}

	cache := obsidian.BuildNotePathCache([]string{"Target.md"})
	covered := map[string]bool{}
	for _, tt := range tests {
		for _, path := range tt.paths {
			covered[DetectLanguage(path)] = true
			for ending, newline := range map[string]string{"LF": "\n", "CRLF": "\r\n"} {
				t.Run(tt.name+"/"+path+"/"+ending, func(t *testing.T) {
					refs, err := ScanFile(path, []byte(strings.ReplaceAll(tt.source, "\n", newline)), cache)
					require.NoError(t, err)
					var got []int
					for _, ref := range refs {
						got = append(got, ref.Line)
					}
					assert.Equal(t, tt.want, got)
				})
			}
		}
	}
	for language := range languageSpecsByName {
		assert.True(t, covered[language], "no multi-line string case for %s", language)
	}
}
