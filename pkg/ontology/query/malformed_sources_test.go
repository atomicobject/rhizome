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
type Project @node(paths:["projects/*.md"]) { name: String @field }
type Tagged @node(matches:["tags AND tag:task"]) { rank: Int @field log: Entry @contains(level: H2, heading: "Log") }
type Untagged @node(matches:["open AND NOT tag:closed"]) { rank: Int @field }
type Step implements Section @node(locator: EMBEDDED) { note: String @field(sourceKind: INLINE) }
type Entry implements Section @node(locator: EMBEDDED) { note: String @field(sourceKind: INLINE) }
type Row @node(locator:EMBEDDED) @source(shape:RECORD,paths:["model/*.yaml"],select:"rows",key:{field:"id"},title:["id"],space:"test",logicalKind:"row") { id: String! @field(path:"id") }
`

func malformedNotes() map[string]string {
	broken := "---\ntype: Task\nrank: 5\nname: [oops\n---\n# Broken\n"
	return map[string]string{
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
	env := newConfiguredQueryTestEnv(t, malformedSchema, malformedNotes(), []string{"**/*.md", "model/*.yaml"})
	rank := `filters:[{field:"rank",op:gt,value:"2"}]`
	for _, tc := range []struct{ name, root, want string }{
		{"filter at the exact path", `task(path:"notes/Broken.md",` + rank + `){path}`, "notes/Broken.md"},
		{"broad filter", `task(` + rank + `){path}`, "notes/Broken.md"},
		{"interface filter", `work(` + rank + `){rank}`, "notes/Broken.md"},
		{"property selector", `task(property:{name:"rank",value:"5"}){path}`, "notes/Broken.md"},
		{"counts under a filter", `groupCounts(type:"Task",by:[{field:"size"}],` + rank + `){total}`, "notes/Broken.md"},
		{"counts by a lost field", `groupCounts(type:"Task",by:[{field:"rank"}]){total}`, "notes/Broken.md"},
		{"sorted page", `task(first:1,sort:[{field:"rank",direction:desc}]){path}`, "notes/Broken.md"},
		{"tag decides the type", `tagged{path}`, "tags/Broken.md"},
		{"tag decides the type at the exact path", `tagged(path:"tags/Broken.md"){path}`, "tags/Broken.md"},
		{"sections of a note that lost its type", `entry{title}`, "tags/Broken.md"},
		{"unread records", `row{id}`, "model/broken.yaml"},

		{"broken note is returned", `task{path}`, ""},
		{"path sort returns it", `task(first:1,sort:[{field:"path"}]){path}`, ""},
		{"complete sort returns it", `task(sort:[{field:"rank"}]){path}`, ""},
		{"inline field still reads", `task(filters:[{field:"size",op:eq,value:"3"}]){path}`, ""},
		{"counts by an inline field", `groupCounts(type:"Task",by:[{field:"size"}]){total}`, ""},
		{"healthy exact path", `task(path:"notes/Good.md",` + rank + `){path}`, ""},
		{"healthy path filter", `task(filters:[{field:"path",op:eq,value:"notes/Good.md"},{field:"rank",op:gt,value:"2"}]){path}`, ""},
		{"path prefix outside", `task(filters:[{field:"notePath",op:contains,value:"Good"},{field:"rank",op:gt,value:"2"}]){path}`, ""},
		{"other type", `project(filters:[{field:"name",op:eq,value:"Alpha"}]){path}`, ""},
		{"sections of a note that kept its type", `step{title}`, ""},
		{"negated tag still selects it", `untagged{path}`, ""},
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

func TestMalformedSourceWarningLeavesPaginationCompleteAndReadsOnce(t *testing.T) {
	env := newConfiguredQueryTestEnv(t, malformedSchema, malformedNotes(), []string{"**/*.md", "model/*.yaml"})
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
