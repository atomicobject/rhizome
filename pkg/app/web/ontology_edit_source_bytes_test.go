package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

// editBytesFixture saves through POST /api/v1/edits and compares whole files,
// so a change anywhere else in the note fails the test too.
type editBytesFixture struct {
	t    *testing.T
	root string
	url  string
}

func newEditBytesFixture(t *testing.T, files map[string]string) editBytesFixture {
	fixture := prepareOntologyFixtureVault(t)
	schemaPath := filepath.Join(fixture.root, ".rhizome", "ontology", "schema.graphql")
	schema, err := os.ReadFile(schemaPath)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(schemaPath, append(schema, []byte(`
type Goal @node(paths: ["goals/*.html", "goals/*.md"], matches: ["type:Goal", "type:objective"], label: "Goal") {
  state: String @field
  nextStep: String @field
  labels: [String!] @field
  done: Boolean @field
  parent: Goal @link
  type: String @field(source: "category")
  nextstep: String @field
  aliases: [String!] @field(source: "other-names")
  topics: [String!] @field(source: "tags")
}

type Sprint @node(paths: ["sprints/*.html"], label: "Sprint", propertyCase: SNAKE) {
  nextStep: String @field
}

type Task implements Section @node(locator: EMBEDDED) {
  title: String!
}

type Chore @node(paths: ["chores/*.md"], label: "Chore") {
  tasks: [Task!] @contains(shape: LIST_ITEM, marker: "#task")
}
`)...), 0o644))
	f := editBytesFixture{t: t, root: fixture.root}
	for path, content := range files {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(f.root, path)), 0o755))
		f.write(path, content)
	}
	fixture.vaultDef.Root = fixture.root
	fixture.vaultDef.Includes = []string{"**/*.md", "**/*.html"}
	_, err = ontologytest.Publish(context.Background(), testkit.NoteMetadataIndexer(t), fixture.vaultDef, &obsidian.Note{}, fixture.intelStore)
	require.NoError(t, err)
	server := httptest.NewServer(newFixtureServer(t, fixture, nil).Handler())
	t.Cleanup(server.Close)
	f.url = server.URL + "/api/v1/edits"
	return f
}

func (f editBytesFixture) write(path, content string) {
	require.NoError(f.t, os.WriteFile(filepath.Join(f.root, path), []byte(content), 0o644))
}

func (f editBytesFixture) read(path string) string {
	content, err := os.ReadFile(filepath.Join(f.root, path))
	require.NoError(f.t, err)
	return string(content)
}

func (f editBytesFixture) save(status int, ops ...OntologyEditOp) OntologyEditSessionResponse {
	f.t.Helper()
	var response OntologyEditSessionResponse
	postJSONWithStatus(f.t, f.url, map[string]any{"ops": ops}, status, &response)
	return response
}

// htmlNote writes metadata as Rhizome saves it: indented, with sorted keys.
func htmlNote(metadata ...string) string {
	slices.Sort(metadata)
	return "<!doctype html>\r\n<html><head><script id=\"rhizome-metadata\" type=\"application/json\">{\n  " +
		strings.Join(metadata, ",\n  ") + "\n}</script></head><body>\r\n<p>Keep  this.</p></body></html>\n"
}

func scalarValue(value string) *OntologyEditFieldValue {
	return &OntologyEditFieldValue{Kind: "scalar", Scalar: value}
}

func TestPublicEditsCheckTheExpectedValueOfHTMLNotes(t *testing.T) {
	for name, tc := range map[string]struct {
		path, field, key string
		declared         []string
	}{
		"typed by path":                  {path: "goals/a.html", field: "state", key: "state"},
		"typed by a declared type":       {path: "notes/a.html", field: "state", key: "state", declared: []string{`"type": "Goal"`}},
		"typed by a matching type":       {path: "notes/a.html", field: "state", key: "state", declared: []string{`"type": "objective"`}},
		"typed by both":                  {path: "goals/a.html", field: "state", key: "state", declared: []string{`"type": "Goal"`}},
		"default key":                    {path: "goals/a.html", field: "nextStep", key: "next-step"},
		"default key in the type's case": {path: "sprints/a.html", field: "nextStep", key: "next_step", declared: []string{`"type": "Sprint"`}},
	} {
		t.Run(name, func(t *testing.T) {
			note := func(value string) string {
				return htmlNote(append(slices.Clone(tc.declared), `"`+tc.key+`": "`+value+`"`)...)
			}
			f := newEditBytesFixture(t, map[string]string{tc.path: note("newer")})
			op := OntologyEditOp{
				Kind: "setField", Path: tc.path, Field: tc.field, FieldValue: scalarValue("mine"),
				Expected: &OntologyEditExpected{Field: scalarValue("older")},
			}

			refused := f.save(http.StatusConflict, op)
			require.Len(t, refused.Conflicts, 1)
			require.Equal(t, ontology.ConflictKindFieldChanged, refused.Conflicts[0].Kind)
			require.Equal(t, "newer", refused.Conflicts[0].CurrentValue)
			require.Equal(t, note("newer"), f.read(tc.path))

			op.Expected.Field = &OntologyEditFieldValue{Kind: "unset"}
			f.save(http.StatusConflict, op)
			require.Equal(t, note("newer"), f.read(tc.path))

			op.Expected.Field = scalarValue("newer")
			f.save(http.StatusOK, op)
			require.Equal(t, note("mine"), f.read(tc.path))
		})
	}
}

// Pages state every relation and every removed list as a list, and scalars as text.
func TestPublicEditsAcceptTheExpectedValueAPageShows(t *testing.T) {
	list := func(items ...string) *OntologyEditFieldValue {
		return &OntologyEditFieldValue{Kind: "list", Items: items}
	}
	unset := &OntologyEditFieldValue{Kind: "unset"}
	for name, tc := range map[string]struct {
		kind, field              string
		expected, stale, desired *OntologyEditFieldValue
		html, htmlAfter          string
		md, mdAfter              string
	}{
		"single relation": {
			"setLinkField", "parent", list("[[goals/b]]"), list("[[goals/old]]"), list("[[goals/c]]"),
			`"parent": "[[goals/b]]"`, `"parent": "[[goals/c]]"`, "parent: \"[[goals/b]]\"\n", "parent: \"[[goals/c]]\"\n",
		},
		"removed list": {
			"setField", "labels", list("one"), list("old"), unset,
			"\"labels\": [\n    \"one\"\n  ]", "", "labels: [one]\n", "",
		},
		"list stored as one value": {
			"setField", "labels", list("one"), list("old"), list("two"),
			`"labels": "one"`, "\"labels\": [\n    \"two\"\n  ]", "", "",
		},
		"boolean": {
			"setField", "done", scalarValue("false"), scalarValue("true"), scalarValue("true"),
			`"done": false`, `"done": true`, "done: false\n", "done: true\n",
		},
	} {
		html := func(metadata string) string {
			if metadata == "" {
				return htmlNote(`"state": "open"`)
			}
			return htmlNote(metadata, `"state": "open"`)
		}
		md := func(metadata string) string { return "---\nstate: open\n" + metadata + "---\n# Goal\n" }
		for path, note := range map[string][2]string{
			"goals/a.html": {html(tc.html), html(tc.htmlAfter)},
			"goals/a.md":   {md(tc.md), md(tc.mdAfter)},
		} {
			if tc.md == "" && strings.HasSuffix(path, ".md") {
				continue // Markdown notes refuse to turn a single value into a list.
			}
			t.Run(name+" "+path, func(t *testing.T) {
				f := newEditBytesFixture(t, map[string]string{path: note[0], "goals/b.md": "# B\n", "goals/c.md": "# C\n"})
				op := OntologyEditOp{Kind: tc.kind, Path: path, Field: tc.field, FieldValue: tc.desired, Expected: &OntologyEditExpected{Field: tc.stale}}
				f.save(http.StatusConflict, op)
				require.Equal(t, note[0], f.read(path))
				op.Expected.Field = tc.expected
				f.save(http.StatusOK, op)
				require.Equal(t, note[1], f.read(path))
			})
		}
	}
}

func TestPublicEditsKeepLineEndingsWhenAddingABlockID(t *testing.T) {
	for name, tc := range map[string]struct{ before, after string }{
		"item with lines under it": {"- Sweep #task\n  the floor\n- Dust\n", "- Sweep #task ^sweep\n  the floor\n- Dust\n"},
		"item with a child":        {"- Sweep #task\n  - Broom\n", "- Sweep #task ^sweep\n  - Broom\n"},
		"trailing spaces":          {"- Sweep #task  \n  the floor\n", "- Sweep #task ^sweep  \n  the floor\n"},
		"single line":              {"- Sweep #task\n- Dust\n", "- Sweep #task ^sweep\n- Dust\n"},
		"end of the file":          {"- Sweep #task", "- Sweep #task ^sweep"},
	} {
		for ending, eol := range map[string]string{"LF": "\n", "CRLF": "\r\n"} {
			t.Run(name+" "+ending, func(t *testing.T) {
				const path = "chores/a.md"
				source := func(items string) string {
					return strings.ReplaceAll("---\ntype: Chore\n---\n# Chores\n\n"+items, "\n", eol)
				}
				before := source(tc.before)
				f := newEditBytesFixture(t, map[string]string{path: before})
				snapshot, err := ontology.BuildDocumentSnapshot(path, before, time.Time{})
				require.NoError(t, err)
				f.save(http.StatusOK, OntologyEditOp{
					Kind: "ensureBlockID", Path: path, NodeID: snapshot.SourceSpans[1].ID, BlockID: "sweep",
					Expected: &OntologyEditExpected{SourceHash: snapshot.ContentFingerprint, SourceContent: before},
				})
				require.Equal(t, source(tc.after), f.read(path))
			})
		}
	}
}

// The last operation on a field wins, also when it asks for the value on disk.
func TestPublicEditsApplyOperationsOnOneFieldInOrder(t *testing.T) {
	list := func(item string) *OntologyEditFieldValue {
		return &OntologyEditFieldValue{Kind: "list", Items: []string{item}}
	}
	unset := &OntologyEditFieldValue{Kind: "unset"}
	for _, target := range []struct{ kind, path, field string }{
		{"setRootMetadataList", "goals/a.html", "tags"},
		{"setField", "goals/a.html", "labels"},
		{"setField", "goals/a.md", "labels"},
	} {
		note := func(item string) string {
			switch html := strings.HasSuffix(target.path, ".html"); {
			case html && item == "":
				return htmlNote(`"state": "open"`)
			case html:
				return htmlNote(`"state": "open"`, `"`+target.field+"\": [\n    \""+item+"\"\n  ]")
			case item == "":
				return "---\nstate: open\n---\n# Goal\n"
			default:
				return "---\nstate: open\n" + target.field + ": [" + item + "]\n---\n# Goal\n"
			}
		}
		for name, tc := range map[string]struct {
			before        string
			first, second *OntologyEditFieldValue
			after         string
		}{
			"set then unset a new list":  {"", list("one"), unset, ""},
			"set then unset an old list": {"zero", list("one"), unset, ""},
			"unset then set":             {"zero", unset, list("one"), "one"},
			"set twice":                  {"", list("one"), list("two"), "two"},
			"set then restore":           {"zero", list("one"), list("zero"), "zero"},
			"unset then restore":         {"zero", unset, list("zero"), "zero"},
		} {
			t.Run(target.path+" "+target.field+" "+name, func(t *testing.T) {
				f := newEditBytesFixture(t, map[string]string{target.path: note(tc.before)})
				f.save(http.StatusOK,
					OntologyEditOp{ID: "first", Kind: target.kind, Path: target.path, Field: target.field, FieldValue: tc.first},
					OntologyEditOp{ID: "second", Kind: target.kind, Path: target.path, Field: target.field, FieldValue: tc.second},
				)
				require.Equal(t, note(tc.after), f.read(target.path))
			})
		}
	}
}

func TestPublicEditsReplaceEarlierEditsOfOneField(t *testing.T) {
	list := func(items ...string) *OntologyEditFieldValue {
		return &OntologyEditFieldValue{Kind: "list", Items: items}
	}
	unset := &OntologyEditFieldValue{Kind: "unset"}
	type edit struct {
		id              string
		value, expected *OntologyEditFieldValue
	}
	for name, tc := range map[string]struct {
		edits  []edit
		status int
		after  string
	}{
		"an operation ID returns":                {[]edit{{"a", list("one"), nil}, {"b", unset, nil}, {"a", list("three"), nil}}, http.StatusOK, "three"},
		"no operation IDs":                       {[]edit{{"", list("one"), nil}, {"", unset, nil}, {"", list("one"), nil}}, http.StatusOK, "one"},
		"expects the earlier edit":               {[]edit{{"a", list("one"), nil}, {"b", list("two"), list("one")}}, http.StatusOK, "two"},
		"each expects what it replaces":          {[]edit{{"a", list("one"), list("zero")}, {"b", list("two"), list("one")}}, http.StatusOK, "two"},
		"the first expected value is stale":      {[]edit{{"a", list("one"), list("old")}, {"b", list("two"), list("one")}}, http.StatusConflict, "zero"},
		"only the first expected value is stale": {[]edit{{"a", list("one"), list("old")}, {"b", list("two"), list("zero")}}, http.StatusConflict, "zero"},
		"both expect the value on disk":          {[]edit{{"a", list("one"), list("zero")}, {"b", list("two"), list("zero")}}, http.StatusOK, "two"},
		"a stale restore":                        {[]edit{{"a", list("one"), list("zero")}, {"b", list("zero"), list("old")}}, http.StatusConflict, "zero"},
		"the last expected value is stale":       {[]edit{{"a", list("one"), list("zero")}, {"b", list("two"), list("old")}}, http.StatusConflict, "zero"},
	} {
		for _, target := range []struct {
			kind, path, field string
			note              func(string) string
		}{
			{"setRootMetadataList", "goals/a.html", "tags", func(item string) string { return htmlNote("\"tags\": [\n    \"" + item + "\"\n  ]") }},
			{"setField", "goals/a.html", "labels", func(item string) string { return htmlNote("\"labels\": [\n    \"" + item + "\"\n  ]") }},
			{"setField", "goals/a.md", "labels", func(item string) string { return "---\nlabels: [" + item + "]\n---\n# Goal\n" }},
		} {
			t.Run(name+" "+target.path+" "+target.field, func(t *testing.T) {
				f := newEditBytesFixture(t, map[string]string{target.path: target.note("zero")})
				var ops []OntologyEditOp
				for _, edit := range tc.edits {
					op := OntologyEditOp{ID: edit.id, Kind: target.kind, Path: target.path, Field: target.field, FieldValue: edit.value}
					if edit.expected != nil {
						op.Expected = &OntologyEditExpected{Field: edit.expected}
					}
					ops = append(ops, op)
				}
				f.save(tc.status, ops...)
				require.Equal(t, target.note(tc.after), f.read(target.path))
			})
		}
	}
}

// A page shows a value it cannot display as blank, so blank must not stand for that value.
func TestPublicEditsKeepHTMLValuesThatPagesShowAsBlank(t *testing.T) {
	const path = "goals/a.html"
	for name, tc := range map[string]struct {
		field, stored     string
		expected, desired *OntologyEditFieldValue
		status            int
		after             string
	}{
		"object": {"state", `"state": {"important":"newer"}`, scalarValue(""), scalarValue("mine"), http.StatusConflict, `"state": "mine"`},
		"list with a blank": {
			"labels", `"labels": [""]`, &OntologyEditFieldValue{Kind: "list"},
			&OntologyEditFieldValue{Kind: "list", Items: []string{"mine"}}, http.StatusConflict, "\"labels\": [\n    \"mine\"\n  ]",
		},
		"null":          {"state", `"state": null`, scalarValue(""), scalarValue("mine"), http.StatusOK, `"state": "mine"`},
		"blank":         {"state", `"state": ""`, scalarValue(""), scalarValue("mine"), http.StatusOK, `"state": "mine"`},
		"empty list":    {"state", `"state": []`, scalarValue(""), scalarValue("mine"), http.StatusConflict, `"state": "mine"`},
		"blank in list": {"state", `"state": [""]`, scalarValue(""), scalarValue("mine"), http.StatusConflict, `"state": "mine"`},
	} {
		t.Run(name, func(t *testing.T) {
			f := newEditBytesFixture(t, map[string]string{path: htmlNote(tc.stored)})
			op := OntologyEditOp{Kind: "setField", Path: path, Field: tc.field, FieldValue: tc.desired, Expected: &OntologyEditExpected{Field: tc.expected}}
			response := f.save(tc.status, op)
			if tc.status == http.StatusConflict {
				require.Equal(t, htmlNote(tc.stored), f.read(path))
				// Keep mine: the page states the value that the conflict reported.
				conflict := response.Conflicts[0]
				op.Expected.Field = &OntologyEditFieldValue{Kind: conflict.CurrentValueKind, Items: conflict.CurrentValues, Scalar: conflict.CurrentValue}
				f.save(http.StatusOK, op)
			}
			require.Equal(t, htmlNote(tc.after), f.read(path))
		})
	}
}

// Fields that differ only in case, or in the kind of edit, can have separate keys.
// Two kinds of edit can write one metadata key, so the last one must stay last.
func TestPublicEditsKeepDifferentKindsOfEditInOrder(t *testing.T) {
	const markdown, html = "goals/a.md", "goals/a.html"
	field := func(path, name, value string) OntologyEditOp {
		return OntologyEditOp{Kind: "setField", Path: path, Field: name, Value: value}
	}
	frontmatter := func(value string) OntologyEditOp {
		return OntologyEditOp{Kind: "setFrontmatter", Path: markdown, Property: "state", Value: value}
	}
	topics := func(value string) OntologyEditOp {
		return OntologyEditOp{Kind: "setField", Path: html, Field: "topics", Values: []string{value}}
	}
	tags := func(value string) OntologyEditOp {
		return OntologyEditOp{Kind: "setRootMetadataList", Path: html, Field: "tags", Values: []string{value}}
	}
	markdownState := func(value string) string { return "---\nstate: " + value + "\n---\n# Goal\n" }
	htmlTags := func(value string) string { return htmlNote("\"tags\": [\n    \"" + value + "\"\n  ]") }
	for name, tc := range map[string]struct {
		path, before string
		ops          []OntologyEditOp
		after        string
	}{
		"field, frontmatter, field": {
			markdown, markdownState("zero"),
			[]OntologyEditOp{field(markdown, "state", "one"), frontmatter("two"), field(markdown, "state", "three")}, markdownState("three"),
		},
		"frontmatter, then the value on disk": {
			markdown, markdownState("zero"), []OntologyEditOp{frontmatter("two"), field(markdown, "state", "zero")}, markdownState("zero"),
		},
		"field, frontmatter, field, frontmatter": {
			markdown, markdownState("zero"),
			[]OntologyEditOp{field(markdown, "state", "one"), frontmatter("two"), field(markdown, "state", "three"), frontmatter("four")}, markdownState("four"),
		},
		"field, frontmatter, field, frontmatter as on disk": {
			markdown, markdownState("zero"),
			[]OntologyEditOp{field(markdown, "state", "one"), frontmatter("two"), field(markdown, "state", "three"), frontmatter("zero")}, markdownState("zero"),
		},
		"field, metadata, field, metadata": {
			html, htmlTags("zero"),
			[]OntologyEditOp{topics("one"), tags("two"), topics("three"), tags("four")}, htmlTags("four"),
		},
		"field, metadata, field": {
			html, htmlTags("zero"),
			[]OntologyEditOp{topics("one"), tags("two"), topics("three")}, htmlTags("three"),
		},
		"field, then metadata as on disk": {
			html, htmlTags("zero"), []OntologyEditOp{topics("one"), tags("zero")}, htmlTags("zero"),
		},
		"metadata, then field as on disk": {
			html, htmlTags("zero"), []OntologyEditOp{tags("one"), topics("zero")}, htmlTags("zero"),
		},
	} {
		for _, ids := range [][]string{{"a", "b", "c", "d"}, {"a", "b", "a", "b"}, {"", "", "", ""}} {
			t.Run(name+" ids "+strings.Join(ids, ""), func(t *testing.T) {
				f := newEditBytesFixture(t, map[string]string{tc.path: tc.before})
				ops := cloneOntologyEditOps(tc.ops)
				for index := range ops {
					ops[index].ID = ids[index]
				}
				f.save(http.StatusOK, ops...)
				require.Equal(t, tc.after, f.read(tc.path))
			})
		}
	}
}

// One edit can state the value it expects and another the page it was made on.
func TestPublicEditsCheckTheSourceOfEveryEdit(t *testing.T) {
	for path, note := range map[string]string{
		"goals/a.html": htmlNote(`"state": "newer"`),
		"goals/a.md":   "---\nstate: newer\n---\n# Goal\n",
	} {
		shown := strings.ReplaceAll(note, "newer", "older")
		snapshot, err := ontology.BuildDocumentSnapshot(path, shown, time.Time{})
		require.NoError(t, err)
		stale := OntologyEditOp{
			ID: "stale", Kind: "setField", Path: path, Field: "state", FieldValue: scalarValue("pending"),
			Expected: &OntologyEditExpected{SourceHash: snapshot.ContentFingerprint, SourceContent: shown},
		}
		current := OntologyEditOp{
			ID: "current", Kind: "setField", Path: path, Field: "state", FieldValue: scalarValue("mine"),
			Expected: &OntologyEditExpected{Field: scalarValue("newer")},
		}
		for name, ops := range map[string][]OntologyEditOp{"stale first": {stale, current}, "stale last": {current, stale}} {
			t.Run(path+" "+name, func(t *testing.T) {
				f := newEditBytesFixture(t, map[string]string{path: note})
				f.save(http.StatusConflict, ops...)
				require.Equal(t, note, f.read(path))
			})
		}
	}
}

func TestPublicEditsKeepSeparateFieldsWithLikeNames(t *testing.T) {
	const path = "goals/a.html"
	f := newEditBytesFixture(t, map[string]string{path: htmlNote(`"state": "open"`)})
	f.save(http.StatusOK,
		OntologyEditOp{Kind: "setField", Path: path, Field: "nextStep", Value: "one"},
		OntologyEditOp{Kind: "setField", Path: path, Field: "nextstep", Value: "two"},
		OntologyEditOp{Kind: "setField", Path: path, Field: "aliases", Values: []string{"three"}},
		OntologyEditOp{Kind: "setRootMetadataList", Path: path, Field: "aliases", Values: []string{"four"}},
	)
	require.Equal(t, htmlNote(`"state": "open"`, `"next-step": "one"`, `"nextstep": "two"`,
		"\"other-names\": [\n    \"three\"\n  ]", "\"aliases\": [\n    \"four\"\n  ]"), f.read(path))
}

func TestPublicEditsCheckTheAuthoredTypeOfHTMLNotes(t *testing.T) {
	const path = "goals/a.html"
	note := func(typeName string) string { return htmlNote(`"category": "objective"`, `"type": "`+typeName+`"`) }
	f := newEditBytesFixture(t, map[string]string{path: note("Goal")})
	op := OntologyEditOp{Kind: "setField", Path: path, Field: "type", FieldValue: scalarValue("Sprint"), Expected: &OntologyEditExpected{Field: scalarValue("objective")}}
	f.save(http.StatusConflict, op)
	require.Equal(t, note("Goal"), f.read(path))
	op.Expected.Field = scalarValue("Goal")
	f.save(http.StatusOK, op)
	require.Equal(t, note("Sprint"), f.read(path))
}

func TestPublicEditsCheckTheExpectedValueOfAPlainValue(t *testing.T) {
	for path, note := range map[string]func(string) string{
		"goals/a.html": func(value string) string { return htmlNote(`"state": "` + value + `"`) },
		"goals/a.md":   func(value string) string { return "---\nstate: " + value + "\n---\n# Goal\n" },
	} {
		t.Run(path, func(t *testing.T) {
			f := newEditBytesFixture(t, map[string]string{path: note("newer")})
			op := OntologyEditOp{Kind: "setField", Path: path, Field: "state", Value: "mine", Expected: &OntologyEditExpected{Field: scalarValue("older")}}
			f.save(http.StatusConflict, op)
			require.Equal(t, note("newer"), f.read(path))
			op.Expected.Field = scalarValue("newer")
			f.save(http.StatusOK, op)
			require.Equal(t, note("mine"), f.read(path))
		})
	}
}
