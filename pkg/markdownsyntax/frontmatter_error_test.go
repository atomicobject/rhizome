package markdownsyntax

import "testing"

func TestFrontmatterErrorLocation(t *testing.T) {
	cases := []struct {
		name, content string
		line          int
		field         string
	}{
		{"colon in value", "---\ntype: Effort\nsummary: with `space: \"kb\"` inside\n---\nbody\n", 3, "summary"},
		{"no frontmatter", "just text\n", 0, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ExtractFrontmatter(tc.content)
			message := ""
			if err != nil {
				message = err.Error()
			}
			line, field := FrontmatterErrorLocation(tc.content, message)
			if line != tc.line || field != tc.field {
				t.Fatalf("got line %d field %q (%s), want line %d field %q", line, field, message, tc.line, tc.field)
			}
		})
	}
}

func TestFrontmatterErrorLocationFindsEnclosingTopLevelKey(t *testing.T) {
	content := "---\ntitle: ok\ntags:\n  - a\n  - b: c: d\n---\n"
	line, field := FrontmatterErrorLocation(content, "yaml: line 4: mapping values are not allowed in this context")
	if line != 5 || field != "tags" {
		t.Fatalf("got line %d field %q", line, field)
	}
}
