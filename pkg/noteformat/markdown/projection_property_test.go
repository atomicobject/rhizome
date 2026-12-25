package markdown_test

import (
	"math/rand"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/noteformat/builtin"
	"github.com/atomicobject/rhizome/pkg/noteformat/markdown"
)

// One note that fails to project stops the index of its whole vault, so any
// text an author can save must project.
func TestProjectAcceptsOrdinaryMarkdown(t *testing.T) {
	for name, content := range map[string]string{
		"item id field under a heading":       "# A\n\n## Items\n\n- first id:: ^x\n- second\n",
		"heading comment in an item's fence":  "# C\n\n- [ ] parent\n  ```\n  # not a heading\n  ```\n  - [ ] child\n",
		"block id shared by two parent items": "- a ^x\n  - child\n- b ^x\n",
		"block id shared by nested sections":  "# A\n^x\n\n## B\n^x\n\n### C\n",
		"block id shared by item and section": "# A\n\n- a ^x\n- b\n\n^x\n",
		"block id shared by heading and item": "# T\n\n## H ^x\n\n- item ^x\n  - nested\n- two\n",
		"heading id repeated by an id field":  "# T\n\n## H ^x\n\n- id:: ^x\n- status:: open\n  - nested\n",
		"block id above a horizontal rule":    "Paragraph ^x\n---\n",
		"blank frontmatter key":               "---\n' ': blank\n\"\": empty\ntitle: T\n---\n",
	} {
		t.Run(name, func(t *testing.T) { projectMarkdown(t, "n/a.md", content) })
	}
}

func TestProjectFindsHeadingsBelowCodeInFrontmatter(t *testing.T) {
	for name, frontmatter := range map[string]string{
		"open fence":     "example: |\n  ~~~\n",
		"stray backtick": "symbol: a ` b\n",
	} {
		t.Run(name, func(t *testing.T) {
			facts := projectMarkdown(t, "n/a.md", "---\n"+frontmatter+"---\n## Real\n\nText with `code`\n").Facts
			if owners := facts.Structure.Owners; len(owners) != 2 || owners[1].Title.Value != "Real" {
				t.Fatalf("owners = %+v, want the document and Real", owners)
			}
			if targets := facts.FragmentTargets; len(targets) != 1 || targets[0].Text != "Real" {
				t.Fatalf("fragment targets = %+v, want Real", targets)
			}
		})
	}
}

func TestProjectAcceptsRandomMarkdownLines(t *testing.T) {
	lines := []string{
		"# A", "## B", "### C ^x", "####### seven", "#tag", "#", "   # indented", "    # code", "# `open",
		"- a", "- b ^x", "- c id:: ^x", "- id:: ^x", "- status:: open", "- [ ] t", "- [x] t ^y", "- [ ] id:: ^x", "- **id**:: ^x", "- ",
		" - one", "  - n", "  - [ ] n ^x", "    - deep", "\t- tab id:: ^x", "1. o", "1) o id:: ^y", "- ```", "- ```sh id:: ^x", "- [ ] ~~~", "- ```c``` id:: ^x", "```c``` id:: ^x", "- # h", "- > # q",
		"- ^(a|b)$ id:: ^x", "- [ ] ^y b id:: ^x", "```", "  ```", "````", "~~~", "``` go", "\u00a0```", "```\u00a0", "```\r", "`", "``", "a ` b",
		"^x", "id:: ^x", "key:: value", "text ^y", "text", "  text", "    text", "", "", "\r", "---", "...", "===", "> # q", "| a |", "[x]: y", "- [[L]] ^x", "é:: v\u0085",
	}
	runtime, err := builtin.NewRuntime()
	if err != nil {
		t.Fatal(err)
	}
	descriptor := markdown.New().Descriptor()
	rng := rand.New(rand.NewSource(1))
	for range 10000 {
		note := make([]string, 1+rng.Intn(8))
		for i := range note {
			note[i] = lines[rng.Intn(len(lines))]
		}
		content := strings.Join(note, "\n")
		if rng.Intn(4) == 0 {
			content = "---\ntitle: |\n  " + lines[rng.Intn(len(lines))] + "\n' ': x\n---\n" + content
		}
		source, err := noteformat.NewAuthoredSource("n/a.md", descriptor, []byte(content), 1)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := runtime.Project(source); err != nil {
			t.Fatalf("Project(%q): %v", content, err)
		}
	}
}
