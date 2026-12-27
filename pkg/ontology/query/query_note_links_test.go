package query

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/stretchr/testify/require"
)

func TestExecuteNoteLinksIncludeDeclaredTargets(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
type Person @node(paths: ["people/*.md"]) { name: String }
type Doc @node(paths: ["n/*.md"]) { owner: Person @link }
`, map[string]string{
		"people/ann.md": "---\nname: Ann\n---\n",
		"n/front.md":    "---\nowner: \"[[ann]]\"\n---\n",
		"n/body.md":     "See [[ann]].\n",
	})
	prepared, errs := Prepare(env.execSchema, `{
		doc(path: "n/front.md") {
			owner { path }
			linked(type: "Person") { path }
			connected(type: "Person") { path }
		}
		person(path: "people/ann.md") { backlinked(type: "Doc") { path } }
	}`)
	require.Empty(t, errs)
	result := Execute(context.Background(), env.deps(nil), env.schema, prepared)
	require.Empty(t, result.Errors)
	doc := result.Data["doc"].([]any)[0].(map[string]any)
	person := result.Data["person"].([]any)[0].(map[string]any)
	ann := map[string]any{"path": "people/ann.md"}
	require.Equal(t, ann, doc["owner"])
	require.ElementsMatch(t, []any{map[string]any{"path": "n/body.md"}, map[string]any{"path": "n/front.md"}}, person["backlinked"])
	require.Equal(t, []any{ann}, doc["linked"])
	require.Equal(t, []any{ann}, doc["connected"])
}

const noteLinksSchema = `
interface Named { name: String }
interface Unused { name: String }
type Person implements Named @node(paths: ["people/*.md"]) { name: String }
type Team implements Named @node(paths: ["teams/*.md"]) { name: String }
type Doc @node(paths: ["n/*.md"]) {
  owner: Person @link
  reviewers: [Person!] @link
  docs: [Doc!] @link
  mentioned: [Person!] @neighbors(direction: OUTBOUND, type: "Person")
  mentionedBy: [Doc!] @neighbors(direction: INBOUND, type: "Doc")
  task: Task @contains(level: H2, heading: "Task")
}
type Task implements Section @node(locator: EMBEDDED) { owner: Person @link }
`

var noteLinkVault = map[string]string{
	"people/ann.md":    "---\nname: Ann\n---\nWrote [[mutual]] and [[ann]].\n",
	"people/bob.md":    "---\nname: Bob\n---\n",
	"people/cy.md":     "---\nname: Cy\n---\n",
	"teams/core.md":    "---\nname: Core\n---\n",
	"loose.md":         "An untyped note about [[ann]] and [[wiki]].\n",
	"n/wiki.md":        "See [[ann]].\n",
	"n/markdown.md":    "See [Ann](../people/ann.md) and [Core](../teams/core.md).\n",
	"n/embed.md":       "![[ann]]\n",
	"n/untyped.md":     "See [[loose]].\n",
	"n/front.md":       "---\nowner: \"[[ann]]\"\n---\n",
	"n/plain.md":       "---\nowner: people/ann.md\n---\n",
	"n/fragment.md":    "---\nowner: \"[[ann#^intro]]\"\n---\n",
	"n/undeclared.md":  "---\nother: \"[[ann]]\"\n---\n",
	"n/list.md":        "---\nreviewers: [people/cy.md, \"[[bob]]\", people/ann.md]\n---\n",
	"n/inline.md":      "Status:: agreed with [[bob]]\n",
	"n/repeated.md":    "---\nowner: \"[[ann]]\"\nreviewers: [people/ann.md, \"[[bob]]\"]\n---\n[[ann]] [again](../people/ann.md) ![[ann]]\n",
	"n/mutual.md":      "---\nowner: people/ann.md\n---\n[[wiki]]\n",
	"n/self.md":        "---\ndocs: [\"[[self]]\"]\n---\nBack to [[self]].\n",
	"n/task.md":        "# Work\n\n## Task\n\nowner:: people/bob.md\n\nAsk [[cy]] first.\n",
	"n/wrong-type.md":  "---\nowner: \"[[core]]\"\n---\n",
	"n/invalid.md":     "---\nowner: teams/core.md\n---\n",
	"n/unresolved.md":  "---\nowner: people/gone.md\n---\n[[nowhere]]\n",
	"n/no-links-at.md": "Nothing here.\n",
}

var noteLinkPairs = map[string][]string{
	"people/ann.md":   {"n/mutual.md"},
	"loose.md":        {"n/wiki.md", "people/ann.md"},
	"n/wiki.md":       {"people/ann.md"},
	"n/markdown.md":   {"people/ann.md", "teams/core.md"},
	"n/embed.md":      {"people/ann.md"},
	"n/untyped.md":    {"loose.md"},
	"n/front.md":      {"people/ann.md"},
	"n/plain.md":      {"people/ann.md"},
	"n/fragment.md":   {"people/ann.md"},
	"n/undeclared.md": {"people/ann.md"},
	"n/list.md":       {"people/ann.md", "people/bob.md", "people/cy.md"},
	"n/inline.md":     {"people/bob.md"},
	"n/repeated.md":   {"people/ann.md", "people/bob.md"},
	"n/mutual.md":     {"n/wiki.md", "people/ann.md"},
	"n/task.md":       {"people/cy.md"},
	"n/wrong-type.md": {"teams/core.md"},
}

func wantNoteLinks(field, note string, prefixes []string, first int) []string {
	var out []string
	for source, targets := range noteLinkPairs {
		for _, target := range targets {
			if field != "backlinked" && source == note {
				out = append(out, target)
			}
			if field != "linked" && target == note {
				out = append(out, source)
			}
		}
	}
	out = slices.DeleteFunc(out, func(path string) bool {
		return len(prefixes) > 0 && !slices.ContainsFunc(prefixes, func(prefix string) bool { return strings.HasPrefix(path, prefix) })
	})
	slices.Sort(out)
	out = slices.Compact(out)
	return out[:min(first, len(out))]
}

func notePathsOf(t *testing.T, value any) []string {
	t.Helper()
	var out []string
	for _, item := range value.([]any) {
		out = append(out, item.(map[string]any)["path"].(string))
	}
	return out
}

func runNoteLinksQuery(t *testing.T, env *queryTestEnv, store Store, text string) Result {
	t.Helper()
	prepared, errs := Prepare(env.execSchema, text)
	require.Empty(t, errs)
	deps := env.deps(nil)
	if store != nil {
		deps.Store = store
	}
	result := Execute(t.Context(), deps, env.schema, prepared)
	require.Empty(t, result.Errors)
	return result
}

func TestNoteLinksReadOneSetOfPairsInEveryDirection(t *testing.T) {
	env := newCustomQueryTestEnv(t, noteLinksSchema, noteLinkVault)
	refs := make([]string, 0, len(noteLinkVault))
	for path := range noteLinkVault {
		refs = append(refs, fmt.Sprintf("%q", path))
	}
	slices.Sort(refs)
	filters := []struct {
		name, args string
		prefixes   []string
	}{
		{"all", "", nil},
		{"concrete", `type: "Person", `, []string{"people/"}},
		{"interface", `type: "Named", `, []string{"people/", "teams/"}},
		{"unimplemented", `type: "Unused", `, []string{"nothing/"}},
		{"docs", `type: "Doc", `, []string{"n/"}},
	}
	firsts := []int{1, 2, 3, 100}
	var selection strings.Builder
	for _, field := range []string{"linked", "backlinked", "connected"} {
		for _, filter := range filters {
			for _, first := range firsts {
				fmt.Fprintf(&selection, "%s_%s_%d: %s(%sfirst: %d) { path }\n", field, filter.name, first, field, filter.args, first)
			}
		}
	}
	check := func(t *testing.T, node map[string]any) {
		t.Helper()
		path := node["path"].(string)
		for _, field := range []string{"linked", "backlinked", "connected"} {
			for _, filter := range filters {
				for _, first := range firsts {
					key := fmt.Sprintf("%s_%s_%d", field, filter.name, first)
					want := wantNoteLinks(field, path, filter.prefixes, first)
					require.Equal(t, append([]string(nil), want...), notePathsOf(t, node[key]), "%s %s", path, key)
				}
			}
		}
	}
	batch := runNoteLinksQuery(t, env, nil, fmt.Sprintf(`{ nodes(refs: [%s], first: 100) { items { node { path ... on NoteNode { %s } } } } }`, strings.Join(refs, ", "), selection.String()))
	items := batch.Data["nodes"].(map[string]any)["items"].([]any)
	require.Len(t, items, len(noteLinkVault))
	for _, item := range items {
		check(t, item.(map[string]any)["node"].(map[string]any))
	}
	single := runNoteLinksQuery(t, env, nil, fmt.Sprintf(`{ note(path: "people/ann.md") { path %s } }`, selection.String()))
	check(t, single.Data["note"].(map[string]any))
}

func TestNoteLinksFollowEdits(t *testing.T) {
	env := newCustomQueryTestEnv(t, noteLinksSchema, map[string]string{
		"people/ann.md": "---\nname: Ann\n---\n",
		"n/a.md":        "---\nowner: people/ann.md\n---\n",
	})
	const text = `{ a: note(path: "n/a.md") { linked { path } } ann: note(path: "people/ann.md") { backlinked { path } connected { path } } }`
	read := func() [3][]string {
		data := runNoteLinksQuery(t, env, nil, text).Data
		a, ann := data["a"].(map[string]any), data["ann"].(map[string]any)
		return [3][]string{notePathsOf(t, a["linked"]), notePathsOf(t, ann["backlinked"]), notePathsOf(t, ann["connected"])}
	}
	require.Equal(t, [3][]string{{"people/ann.md"}, {"n/a.md"}, {"n/a.md"}}, read())
	writeQueryTestNote(t, env.root, "n/a.md", "---\nstatus: done\n---\n")
	env.reindex(t)
	require.Equal(t, [3][]string{}, read())
}

func TestNoteLinksLeaveNamedRelationsUnchanged(t *testing.T) {
	env := newCustomQueryTestEnv(t, noteLinksSchema, noteLinkVault)
	data := runNoteLinksQuery(t, env, nil, `{
		repeated: note(path: "n/repeated.md") { ... on Doc { owner { path } reviewers { path } mentioned { path } } }
		front: note(path: "n/front.md") { ... on Doc { mentioned { path } } }
		wiki: note(path: "n/wiki.md") { ... on Doc { mentioned { path } mentionedBy { path } } }
		task: note(path: "n/task.md") { ... on Doc { task { owner { path } } } }
	}`).Data
	repeated := data["repeated"].(map[string]any)
	require.Equal(t, "people/ann.md", repeated["owner"].(map[string]any)["path"])
	require.Equal(t, []string{"people/ann.md", "people/bob.md"}, notePathsOf(t, repeated["reviewers"]))
	require.Empty(t, repeated["mentioned"])
	require.Empty(t, data["front"].(map[string]any)["mentioned"])
	require.Equal(t, []string{"people/ann.md"}, notePathsOf(t, data["wiki"].(map[string]any)["mentioned"]))
	require.Equal(t, []string{"n/mutual.md"}, notePathsOf(t, data["wiki"].(map[string]any)["mentionedBy"]))
	require.Equal(t, "people/bob.md", data["task"].(map[string]any)["task"].(map[string]any)["owner"].(map[string]any)["path"])
}

type metadataSpyStore struct {
	*relationBatchSpyStore
	hydrated map[string]bool
}

func (s *metadataSpyStore) CurrentNoteMetadataRowsByPaths(ctx context.Context, paths []string) (map[string]semdb.NoteMetadataRow, error) {
	for _, path := range paths {
		s.hydrated[path] = true
	}
	return s.Store.CurrentNoteMetadataRowsByPaths(ctx, paths)
}

func TestNoteLinksBoundAndBatchLargeFanout(t *testing.T) {
	const docs = 60
	vault := map[string]string{
		"people/ann.md": "---\nname: Ann\n---\n",
		"people/bob.md": "---\nname: Bob\n---\n",
		"loose/a.md":    "[[ann]] [[bob]]\n",
		"loose/b.md":    "[[ann]] [[bob]]\n",
	}
	for i := range docs {
		vault[fmt.Sprintf("n/%03d.md", i)] = "---\nowner: \"[[ann]]\"\nreviewers: [people/ann.md, people/bob.md]\n---\n[[ann]] [Bob](../people/bob.md)\n"
	}
	env := newCustomQueryTestEnv(t, noteLinksSchema, vault)
	run := func(text string) (Result, *metadataSpyStore) {
		spy := &metadataSpyStore{relationBatchSpyStore: &relationBatchSpyStore{Store: env.store}, hydrated: map[string]bool{}}
		prepared, errs := Prepare(env.execSchema, text)
		require.Empty(t, errs)
		deps := env.deps(nil)
		deps.Store = spy
		deps.ExactNoteMetadataRows = nil
		result := Execute(t.Context(), deps, env.schema, prepared)
		require.Empty(t, result.Errors)
		return result, spy
	}

	t.Run("a hub reads one note past the page", func(t *testing.T) {
		result, spy := run(`{ person(path: "people/ann.md") { path backlinked(type: "Doc", first: 3) { path title } } }`)
		person := result.Data["person"].([]any)[0].(map[string]any)
		require.Equal(t, []string{"n/000.md", "n/001.md", "n/002.md"}, notePathsOf(t, person["backlinked"]))
		require.Equal(t, 1, spy.noteLinkCalls)
		require.Equal(t, 4, spy.noteLinkRows)
		require.Equal(t, map[string]bool{"people/ann.md": true, "n/000.md": true, "n/001.md": true, "n/002.md": true}, spy.hydrated)
		require.Equal(t, []truncatedRead{{Path: []string{"person", "backlinked"}, Returned: 3, Limit: 3}}, result.Extensions["truncated"])
	})
	t.Run("an exact page is complete", func(t *testing.T) {
		result, _ := run(`{ doc(path: "n/000.md") { linked(first: 2) { path } connected(type: "Named", first: 2) { path } } }`)
		doc := result.Data["doc"].([]any)[0].(map[string]any)
		require.Equal(t, []string{"people/ann.md", "people/bob.md"}, notePathsOf(t, doc["linked"]))
		require.Equal(t, []string{"people/ann.md", "people/bob.md"}, notePathsOf(t, doc["connected"]))
		require.NotContains(t, result.Extensions, "truncated")
	})
	t.Run("parents, aliases and nested lists share reads", func(t *testing.T) {
		result, spy := run(`{ person(first: 10) {
			path
			one: backlinked(type: "Doc", first: 2) { path linked(first: 5) { path } }
			two: backlinked(type: "Doc", first: 2) { title linked(first: 5) { title } }
		} }`)
		people := result.Data["person"].([]any)
		require.Len(t, people, 2)
		for _, person := range people {
			one := person.(map[string]any)["one"].([]any)
			require.Equal(t, []string{"n/000.md", "n/001.md"}, notePathsOf(t, one))
			require.Equal(t, []string{"people/ann.md", "people/bob.md"}, notePathsOf(t, one[1].(map[string]any)["linked"]))
			require.Len(t, person.(map[string]any)["two"].([]any)[0].(map[string]any)["linked"], 2)
		}
		require.Equal(t, 2, spy.noteLinkCalls, "one read per level")
		require.Equal(t, 2, spy.maxNoteLinkSources)
	})
	t.Run("untyped parents batch with typed ones", func(t *testing.T) {
		result, spy := run(`{ person(path: "people/ann.md") { backlinked(first: 100) { path linked { path } } } }`)
		parents := result.Data["person"].([]any)[0].(map[string]any)["backlinked"].([]any)
		require.Len(t, parents, docs+2)
		for _, parent := range parents {
			require.Equal(t, []string{"people/ann.md", "people/bob.md"}, notePathsOf(t, parent.(map[string]any)["linked"]))
		}
		require.Equal(t, 2, spy.noteLinkCalls)
		require.Equal(t, docs+2, spy.maxNoteLinkSources)
	})
}
