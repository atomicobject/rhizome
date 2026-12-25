package query

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	codeanchorsqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/stretchr/testify/require"
)

const malformedSchema = `interface Work { rank: Int }
type Task implements Work @node(paths:["notes/*.md"]) { due: Date @field rank: Int @field size: Int @field(sourceKind: INLINE) steps: Step @contains(level: H2, heading: "Steps") }
type Dated @node(paths:["dated/*.md"]) { updatedAt: Date @field(source: "updated") }
type Page @node(paths:["pages/*.html"]) { rank: Int @field }
type Titled @node(paths:["titled/*.html"]) { rank: Int @field }
type Project @node(paths:["projects/*.md"]) { name: String @field }
type Tagged @node(matches:["tags AND tag:task"]) { rank: Int @field log: Entry @contains(level: H2, heading: "Log") }
type Untagged @node(matches:["open AND NOT tag:closed"]) { rank: Int @field }
type Step implements Section @node(locator: EMBEDDED) { note: String @field(sourceKind: INLINE) }
type Entry implements Section @node(locator: EMBEDDED) { note: String @field(sourceKind: INLINE) }
type Row @node(locator:EMBEDDED) @source(shape:RECORD,paths:["model/*.yaml"],select:"rows",key:{field:"id"},title:["id"],space:"test",logicalKind:"row") { id: String! @field(path:"id") }
`

func malformedNotes() map[string]string {
	broken := "---\ntype: Task\nrank: 5\nname: [oops\n---\n# Broken\n"
	page := `<head><script id="rhizome-metadata" type="application/json">%s</script></head><body><a href="http://[">bad link</a></body>`
	return map[string]string{
		"dated/Good.md":     "---\nupdated: 2026-12-01\n---\n# Good\n",
		"dated/Broken.md":   "---\nupdated: 2026-12-02\nname: [oops\n---\n# Broken\n",
		"pages/Good.html":   fmt.Sprintf(page, `{"rank":5}`),
		"pages/Broken.html": fmt.Sprintf(page, `{"rank":`),
		"titled/Page.html":  fmt.Sprintf(page, `{"rank":5,"title":7}`),
		"notes/Good.md":     "---\ntype: Task\nrank: 5\n---\n# Good\n",
		"notes/Broken.md":   broken + "size:: 3\n## Steps\nnote:: a\n",
		"projects/Ok.md":    "---\nname: Alpha\n---\n# Ok\n",
		"tags/Good.md":      "---\ntags: [task]\nrank: 5\n---\n# Good\n",
		"tags/Broken.md":    broken + "## Log\nnote:: a\n",
		"open/Broken.md":    broken,
		"model/rows.yaml":   "rows:\n  - id: A\n",
		"model/broken.yaml": "rows: [\n",
		"elsewhere/Bad.md":  broken,
	}
}

type malformedCountingStore struct {
	*codeanchorsqlite.Store
	reads atomic.Int32
}

func (s *malformedCountingStore) MalformedNoteSources(ctx context.Context) ([]codeanchorsqlite.MalformedNoteSource, error) {
	s.reads.Add(1)
	return s.Store.MalformedNoteSources(ctx)
}

func malformedWarnings(result Result) map[string]string {
	out := map[string]string{}
	warnings, _ := result.Extensions["warnings"].([]Warning)
	for _, warning := range warnings {
		if warning.Code == warningMalformedSource {
			out[strings.Join(warning.Path, ".")] = warning.Message
		}
	}
	return out
}

func TestTypedReadsWarnAboutMalformedSources(t *testing.T) {
	env := newConfiguredQueryTestEnv(t, malformedSchema, malformedNotes(), []string{"**/*.md", "**/*.html", "model/*.yaml"})
	rank := `filters:[{field:"rank",op:gt,value:"2"}]`
	for _, tc := range []struct{ name, root, want string }{
		{"filter at the exact path", `task(path:"notes/Broken.md",` + rank + `){path}`, "notes/Broken.md"},
		{"broad filter", `task(` + rank + `){path}`, "notes/Broken.md"},
		{"interface filter", `work(` + rank + `){rank}`, "notes/Broken.md"},
		{"property selector", `task(property:{name:"rank",value:"5"}){path}`, "notes/Broken.md"},
		{"counts under a filter", `groupCounts(type:"Task",by:[{field:"size"}],` + rank + `){total}`, "notes/Broken.md"},
		{"counts by a lost field", `groupCounts(type:"Task",by:[{field:"rank"}]){total}`, "notes/Broken.md"},
		{"sorted page", `task(first:1,sort:[{field:"rank",direction:desc}]){path}`, "notes/Broken.md"},
		{"filter by an authored updatedAt", `dated(filters:[{field:"updatedAt",op:gt,value:"2026-01-01"}]){path}`, "dated/Broken.md"},
		{"counts by an authored updatedAt", `groupCounts(type:"Dated",by:[{field:"updatedAt"}]){total}`, "dated/Broken.md"},
		{"HTML metadata", `page(` + rank + `){path}`, "pages/Broken.html"},
		{"tag decides the type", `tagged{path}`, "tags/Broken.md"},
		{"tag decides the type at the exact path", `tagged(path:"tags/Broken.md"){path}`, "tags/Broken.md"},
		{"sections of a note that lost its type", `entry{title}`, "tags/Broken.md"},
		{"a lost tag could exclude the returned note", `untagged{path}`, "open/Broken.md"},
		{"find reads a lost title", `task(find:"Quarterly"){path}`, "notes/Broken.md"},
		{"a lost title could rank higher on a cut page", `task(first:1,find:"good broken report"){path}`, "notes/Broken.md"},
		{"unread records", `row{id}`, "model/broken.yaml"},

		{"broken note is returned", `task{path}`, ""},
		{"path sort returns it", `task(first:1,sort:[{field:"path"}]){path}`, ""},
		{"modification time still reads", `task(first:1,sort:[{field:"updatedAt"}]){path}`, ""},
		{"HTML title of the wrong type loses no field", `titled(` + rank + `){path}`, ""},
		{"complete sort returns it", `task(sort:[{field:"rank"}]){path}`, ""},
		{"inline field still reads", `task(filters:[{field:"size",op:eq,value:"3"}]){path}`, ""},
		{"counts by an inline field", `groupCounts(type:"Task",by:[{field:"size"}]){total}`, ""},
		{"healthy exact path", `task(path:"notes/Good.md",` + rank + `){path}`, ""},
		{"healthy path filter", `task(filters:[{field:"path",op:eq,value:"notes/Good.md"},{field:"rank",op:gt,value:"2"}]){path}`, ""},
		{"path prefix outside", `task(filters:[{field:"notePath",op:contains,value:"Good"},{field:"rank",op:gt,value:"2"}]){path}`, ""},
		{"other type", `project(filters:[{field:"name",op:eq,value:"Alpha"}]){path}`, ""},
		{"sections of a note that kept its type", `step{title}`, ""},
		{"inline property selector", `task(property:{name:"size",value:"3",source:INLINE}){path}`, ""},
		{"find that matches the path", `task(find:"Broken"){path}`, ""},
		{"find with one word in the path", `task(find:"broken report"){path}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prepared, errs := Prepare(env.execSchema, `{ r: `+tc.root+` }`)
			require.Empty(t, errs)
			result := Execute(t.Context(), env.deps(nil), env.schema, prepared)
			require.Empty(t, result.Errors)
			message, warned := malformedWarnings(result)["r"]
			require.Equal(t, tc.want != "", warned, message)
			if tc.want != "" {
				require.Contains(t, message, "1 malformed source(s)")
				require.True(t, strings.HasSuffix(message, ": "+tc.want), message)
			}
		})
	}
}

func TestMalformedSourceMembershipFollowsTheSchema(t *testing.T) {
	broken := "---\ntags: [pub, a]\nname: [oops\n---\n# Broken\n"
	for _, tc := range []struct {
		name, schema, root string
		notes              map[string]string
		want               bool
	}{
		{"admitted default type", `type Doc @node(default:true) @admit(matches:["tag:pub"]) { rank: Int @field }`, `doc{path}`, map[string]string{"a/Bad.md": broken}, true},
		{"counts of an admitted default type", `type Doc @node(default:true) @admit(matches:["tag:pub"]) { size: Int @field(sourceKind: INLINE) }`, `groupCounts(type:"Doc",by:[{field:"size"}]){total}`, map[string]string{"a/Bad.md": broken}, true},
		{"plain default type", `type Doc @node(default:true) { rank: Int @field }`, `doc{path}`, map[string]string{"a/Bad.md": broken}, false},
		{"default type another type could have claimed", `type Doc @node(default:true) { rank: Int @field }
type Task @node(matches:["tag:task"]) { rank: Int @field }`, `doc{path}`, map[string]string{"a/Bad.md": broken}, true},
		{"path type a more specific type could have claimed", `type Doc @node(matches:["notes"]) { rank: Int @field }
type Task @node(matches:["notes AND tag:pub"]) { rank: Int @field }`, `doc{path}`, map[string]string{"notes/Bad.md": broken}, true},
		{"default type no other path allows", `type Doc @node(default:true) { rank: Int @field }
type Task @node(paths:["tasks/*.md"]) { rank: Int @field }`, `doc{path}`, map[string]string{"a/Bad.md": broken}, false},
		{"sections lost by falling back to another host", `type A @node(matches:["tag:a"]) { log: E @contains(level: H2, heading: "Log") }
type B @node(paths:["b/*.md"]) { other: E @contains(level: H2, heading: "Other") }
type E implements Section @node(locator: EMBEDDED) { note: String @field(sourceKind: INLINE) }`, `e{title}`, map[string]string{"b/Bad.md": broken + "## Log\nnote:: x\n"}, true},
		{"items an unread YAML file cannot hold", `type Doc @node(default:true) { rank: Int @field }
type Item implements Section @node(locator:EMBEDDED) @source(shape:CHECKBOX_ITEM,marker:"#item") { due: Date @field(sourceKind: INLINE) }`, `item{title}`, map[string]string{"ops/broken.yaml": "rows: [\n"}, false},
		{"interface field the note's own type reads inline", `interface Sized { size: Int }
type A implements Sized @node(paths:["a/*.md"]) { size: Int @field(sourceKind: INLINE) }
type B implements Sized @node(paths:["b/*.md"]) { size: Int @field }`, `sized(filters:[{field:"size",op:eq,value:"3"}]){size}`, map[string]string{"a/Bad.md": broken + "size:: 3\n"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newConfiguredQueryTestEnv(t, tc.schema, tc.notes, []string{"**/*.md", "ops/*.yaml"})
			prepared, errs := Prepare(env.execSchema, `{ r: `+tc.root+` }`)
			require.Empty(t, errs)
			result := Execute(t.Context(), env.deps(nil), env.schema, prepared)
			require.Empty(t, result.Errors)
			message, warned := malformedWarnings(result)["r"]
			require.Equal(t, tc.want, warned, message)
		})
	}
}

// unreadNoteStore reports one note as unread, as after its file lost read permission.
type unreadNoteStore struct {
	*codeanchorsqlite.Store
	path string
}

func (s unreadNoteStore) MalformedNoteSources(context.Context) ([]codeanchorsqlite.MalformedNoteSource, error) {
	return []codeanchorsqlite.MalformedNoteSource{{Path: s.path, Fatal: true}}, nil
}

func TestUnreadNoteWarnsForItsListItems(t *testing.T) {
	for _, tc := range []struct {
		source, unread string
		want           bool
	}{
		{``, "a/Unread.md", true},
		{`,paths:["**/*.md"]`, "a/Unread.md", true},
		{`,paths:["b/*.md"]`, "a/Unread.md", false},
		{``, "a/unread.html", false},
		{``, "a/unread.yaml", false},
	} {
		env := newCustomQueryTestEnv(t, `type Item implements Section @node(locator:EMBEDDED) @source(shape:CHECKBOX_ITEM,marker:"#item"`+tc.source+`) { due: Date @field(sourceKind: INLINE) }`,
			map[string]string{"b/Good.md": "# Good\n- [ ] Call #item\n"})
		deps := env.deps(nil)
		deps.Store = unreadNoteStore{env.store, tc.unread}
		prepared, errs := Prepare(env.execSchema, `{ item{title} groupCounts(type:"Item",by:[{field:"due"}]){total} }`)
		require.Empty(t, errs)
		result := Execute(t.Context(), deps, env.schema, prepared)
		require.Empty(t, result.Errors)
		require.Len(t, result.Data["item"], 1)
		warnings := malformedWarnings(result)
		require.Equal(t, tc.want, warnings["item"] != "", tc)
		require.Equal(t, tc.want, warnings["groupCounts"] != "", tc)
	}
}

func TestMalformedSourceWarningLeavesPaginationCompleteAndReadsOnce(t *testing.T) {
	env := newConfiguredQueryTestEnv(t, malformedSchema, malformedNotes(), []string{"**/*.md", "**/*.html", "model/*.yaml"})
	store := &malformedCountingStore{Store: env.store}
	deps := env.deps(nil)
	deps.Store = store
	prepared, errs := Prepare(env.execSchema, `{
		a: task(filters:[{field:"rank",op:gt,value:"2"}]){path}
		b: tagged{path}
		c: project{path}
		d: groupCounts(type:"Task",by:[{field:"rank"}]){total}
	}`)
	require.Empty(t, errs)
	result := Execute(t.Context(), deps, env.schema, prepared)
	require.Empty(t, result.Errors)
	require.EqualValues(t, 1, store.reads.Load(), "one index read serves every root")

	raw, err := json.Marshal(result)
	require.NoError(t, err)
	var response struct {
		Data       map[string]any
		Extensions struct {
			TypedRoots map[string]struct{ Status string }
			Warnings   []Warning
		}
	}
	require.NoError(t, json.Unmarshal(raw, &response))
	require.Equal(t, []any{map[string]any{"path": "notes/Good.md"}}, response.Data["a"])
	require.Equal(t, "complete", response.Extensions.TypedRoots["a"].Status)
	require.Len(t, response.Extensions.Warnings, 3)
}

func TestMalformedSourceWarningCoversAPageWithAnUnknownEnd(t *testing.T) {
	env := newConfiguredQueryTestEnv(t, malformedSchema, malformedNotes(), []string{"**/*.md", "**/*.html", "model/*.yaml"})
	lowerPublicRootFirstMax(t, 1)
	prepared, errs := Prepare(env.execSchema, `{ task(first:1,sort:[{field:"rank",direction:desc}]){path} }`)
	require.Empty(t, errs)
	result := Execute(t.Context(), env.deps(nil), env.schema, prepared)
	require.Empty(t, result.Errors)
	require.Contains(t, malformedWarnings(result)["task"], "notes/Broken.md")
}

func TestMalformedSourceWarningIsBounded(t *testing.T) {
	notes := map[string]string{}
	for i := range 40 {
		notes[fmt.Sprintf("notes/Broken%02d.md", i)] = "---\nname: [oops\n---\n# Broken\n"
	}
	env := newCustomQueryTestEnv(t, `type Task @node(paths:["notes/*.md"]) { rank: Int @field }`, notes)
	prepared, errs := Prepare(env.execSchema, `{ task(filters:[{field:"rank",op:gt,value:"2"}]){path} }`)
	require.Empty(t, errs)
	result := Execute(t.Context(), env.deps(nil), env.schema, prepared)
	message := malformedWarnings(result)["task"]
	require.Contains(t, message, "40 malformed source(s)")
	require.True(t, strings.HasSuffix(message, "notes/Broken04.md, and 35 more"), message)
}

func TestMalformedSourceWarningFollowsRepairs(t *testing.T) {
	env := newCustomQueryTestEnv(t, `type Task @node(paths:["notes/*.md"]) { rank: Int @field }`, map[string]string{
		"notes/Broken.md": "---\nrank: 5\nname: [oops\n---\n# Broken\n",
	})
	prepared, errs := Prepare(env.execSchema, `{ task(filters:[{field:"rank",op:gt,value:"2"}]){path} }`)
	require.Empty(t, errs)
	require.Contains(t, malformedWarnings(Execute(t.Context(), env.deps(nil), env.schema, prepared)), "task")

	fixed := "---\nrank: 5\nname: oops\n---\n# Broken\n"
	staged := env.deps(nil)
	staged.ReadOverlay = &ReadOverlay{SourceFormat: "markdown", UpdatedContentByPath: map[string]string{"notes/Broken.md": fixed}, Status: "dirty"}
	result := Execute(t.Context(), staged, env.schema, prepared)
	require.Empty(t, malformedWarnings(result), "a staged repair replaces the indexed diagnosis")
	require.Len(t, result.Data["task"], 1)

	writeQueryTestNote(t, env.root, "notes/Broken.md", fixed)
	env.reindex(t)
	result = Execute(t.Context(), env.deps(nil), env.schema, prepared)
	require.Empty(t, malformedWarnings(result))
	require.Len(t, result.Data["task"], 1)
}
