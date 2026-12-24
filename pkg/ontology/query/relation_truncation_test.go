package query

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	codeanchorsqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/stretchr/testify/require"
)

func newReleaseShipmentTruncationEnv(t *testing.T) *queryTestEnv {
	t.Helper()
	const schema = `
interface Tracked {
  name: String
}

type Release @node(paths: ["releases/*.md"]) {
  name: String
  outgoing: [Shipment!] @link(includeBodyLinks: false, includeBacklinks: false)
  shipments: [Shipment!] @reverse(field: "release")
  mentionedNotes: [Mention!] @neighbors(direction: OUTBOUND, type: "Mention")
  mentionedTracked: [Tracked!] @neighbors(direction: OUTBOUND, type: "Tracked")
  manifest: ManifestSection @contains(level: H2, heading: "Manifest")
}

type ManifestSection implements Section @node(locator: EMBEDDED) {
  picks: [Shipment!] @link(includeBodyLinks: false, includeBacklinks: false)
  refs: [Shipment!] @neighbors(direction: OUTBOUND, scope: SUBTREE, type: "Shipment")
}

type Shipment implements Tracked @node(paths: ["shipments/*.md"]) {
  name: String
  release: Release @link(includeBodyLinks: false, includeBacklinks: false)
  items: [WorkItem!] @reverse(field: "shipment")
}

type Mention implements Tracked @node(paths: ["mentions/*.md"]) {
  name: String
}

type WorkItem @node(paths: ["items/*.md"]) {
  name: String
  shipment: Shipment @link(includeBodyLinks: false, includeBacklinks: false)
}

type NoteOther @node(paths: ["other/*.md"]) {
  name: String
}
`
	notes := map[string]string{
		"other/distractor.md": "---\ntype: NoteOther\nname: Distractor\n---\n# Distractor\n",
		"untyped.md":          "# Untyped note\n",
	}

	makeRelease := func(slug string, count int, extraBody string) {
		var outgoingLines, mentionLinks, manifestPicks, manifestRefs []string
		for i := range count {
			shipSlug := fmt.Sprintf("%s-s%d", slug, i)
			shipPath := fmt.Sprintf("shipments/%s.md", shipSlug)
			notes[shipPath] = fmt.Sprintf("---\ntype: Shipment\nname: %s\nrelease: \"[[releases/%s]]\"\n---\n# %s\n", shipSlug, slug, shipSlug)
			outgoingLines = append(outgoingLines, fmt.Sprintf("  - \"[[%s]]\"", shipPath))
			manifestPicks = append(manifestPicks, fmt.Sprintf("picks:: [[%s]]", shipPath))
			manifestRefs = append(manifestRefs, fmt.Sprintf("[[%s]]", shipPath))

			mentionSlug := fmt.Sprintf("%s-m%d", slug, i)
			mentionPath := fmt.Sprintf("mentions/%s.md", mentionSlug)
			notes[mentionPath] = fmt.Sprintf("---\ntype: Mention\nname: %s\n---\n# %s\n", mentionSlug, mentionSlug)
			mentionLinks = append(mentionLinks, fmt.Sprintf("[[%s]]", mentionPath))

			if slug == "six" && i < 2 {
				for j := range 2 {
					itemSlug := fmt.Sprintf("%s-i%d", shipSlug, j)
					notes[fmt.Sprintf("items/%s.md", itemSlug)] = fmt.Sprintf("---\ntype: WorkItem\nname: %s\nshipment: \"[[%s]]\"\n---\n# %s\n", itemSlug, shipPath, itemSlug)
				}
			}
		}
		notes[fmt.Sprintf("releases/%s.md", slug)] = fmt.Sprintf(
			"---\ntype: Release\nname: %s\noutgoing:\n%s\n---\n# %s\n\nMentions: %s %s\n\n## Manifest\n\n%s\npicks:: [[other/distractor.md]]\n\nRefs: %s [[other/distractor.md]] [[untyped.md]]\n",
			slug,
			strings.Join(outgoingLines, "\n"),
			slug,
			strings.Join(mentionLinks, " "),
			extraBody,
			strings.Join(manifestPicks, "\n"),
			strings.Join(manifestRefs, " "),
		)
	}

	makeRelease("six", 6, "")
	makeRelease("five", 5, "[[other/distractor.md]] [[untyped.md]]")
	return newCustomQueryTestEnv(t, schema, notes)
}

func TestTypedRelationListTruncationUnderCompleteRoots(t *testing.T) {
	env := newReleaseShipmentTruncationEnv(t)

	for _, tc := range []struct {
		name     string
		query    string
		rootKey  string
		want     []truncatedRead
		checkRow func(*testing.T, map[string]any)
	}{
		{
			name:    "six shipments clipped by link first 5 under complete root",
			query:   `{ release(path: "releases/six.md") { outgoing(first: 5) { path } } }`,
			rootKey: "release",
			want:    []truncatedRead{{Path: []string{"release", "outgoing"}, Returned: 5, Limit: 5}},
			checkRow: func(t *testing.T, data map[string]any) {
				row := data["release"].([]any)[0].(map[string]any)
				require.Len(t, row["outgoing"], 5)
			},
		},
		{
			name:    "five shipments exact limit link first 5 negative control",
			query:   `{ release(path: "releases/five.md") { outgoing(first: 5) { path } } }`,
			rootKey: "release",
			want:    nil,
			checkRow: func(t *testing.T, data map[string]any) {
				row := data["release"].([]any)[0].(map[string]any)
				require.Len(t, row["outgoing"], 5)
			},
		},
		{
			name:    "six shipments exact limit link first 6 negative control",
			query:   `{ release(path: "releases/six.md") { outgoing(first: 6) { path } } }`,
			rootKey: "release",
			want:    nil,
			checkRow: func(t *testing.T, data map[string]any) {
				row := data["release"].([]any)[0].(map[string]any)
				require.Len(t, row["outgoing"], 6)
			},
		},
		{
			name:    "six shipments uncapped link negative control",
			query:   `{ release(path: "releases/six.md") { outgoing { path } } }`,
			rootKey: "release",
			want:    nil,
			checkRow: func(t *testing.T, data map[string]any) {
				row := data["release"].([]any)[0].(map[string]any)
				require.Len(t, row["outgoing"], 6)
			},
		},
		{
			name:    "six shipments clipped by reverse first 5 under complete root",
			query:   `{ release(path: "releases/six.md") { shipments(first: 5) { path } } }`,
			rootKey: "release",
			want:    []truncatedRead{{Path: []string{"release", "shipments"}, Returned: 5, Limit: 5}},
			checkRow: func(t *testing.T, data map[string]any) {
				row := data["release"].([]any)[0].(map[string]any)
				require.Len(t, row["shipments"], 5)
			},
		},
		{
			name:    "five shipments exact limit reverse first 5 negative control",
			query:   `{ release(path: "releases/five.md") { shipments(first: 5) { path } } }`,
			rootKey: "release",
			want:    nil,
			checkRow: func(t *testing.T, data map[string]any) {
				row := data["release"].([]any)[0].(map[string]any)
				require.Len(t, row["shipments"], 5)
			},
		},
		{
			name:    "six mentions clipped by neighbors first 5 under complete root",
			query:   `{ release(path: "releases/six.md") { mentionedNotes(first: 5) { path } tracked: mentionedTracked(first: 5) { name } } }`,
			rootKey: "release",
			want: []truncatedRead{
				{Path: []string{"release", "mentionedNotes"}, Returned: 5, Limit: 5},
				{Path: []string{"release", "tracked"}, Returned: 5, Limit: 5},
			},
			checkRow: func(t *testing.T, data map[string]any) {
				row := data["release"].([]any)[0].(map[string]any)
				require.Len(t, row["mentionedNotes"], 5)
				require.Len(t, row["tracked"], 5)
			},
		},
		{
			name:    "five mentions exact limit neighbors first 5 ignores non-matching and untyped links",
			query:   `{ release(path: "releases/five.md") { mentionedNotes(first: 5) { path } tracked: mentionedTracked(first: 5) { name } } }`,
			rootKey: "release",
			want:    nil,
			checkRow: func(t *testing.T, data map[string]any) {
				row := data["release"].([]any)[0].(map[string]any)
				require.Len(t, row["mentionedNotes"], 5)
				require.Len(t, row["tracked"], 5)
			},
		},
		{
			name:    "multi-record complete root reports once when one record clips",
			query:   `{ rels: release(first: 10) { path out: outgoing(first: 5) { path } rev: shipments(first: 5) { path } } }`,
			rootKey: "rels",
			want: []truncatedRead{
				{Path: []string{"rels", "out"}, Returned: 5, Limit: 5},
				{Path: []string{"rels", "rev"}, Returned: 5, Limit: 5},
			},
			checkRow: func(t *testing.T, data map[string]any) {
				require.Len(t, data["rels"], 2)
			},
		},
		{
			name:    "aliases mixed capped exact and uncapped capped first",
			query:   `{ rel: release(path: "releases/six.md") { top5: outgoing(first: 5) { path } dup5: outgoing(first: 5) { path } exact6: outgoing(first: 6) { path } all: outgoing { path } revTop5: shipments(first: 5) { path } revExact6: shipments(first: 6) { path } revAll: shipments { path } } }`,
			rootKey: "rel",
			want: []truncatedRead{
				{Path: []string{"rel", "top5"}, Returned: 5, Limit: 5},
				{Path: []string{"rel", "dup5"}, Returned: 5, Limit: 5},
				{Path: []string{"rel", "revTop5"}, Returned: 5, Limit: 5},
			},
			checkRow: func(t *testing.T, data map[string]any) {
				row := data["rel"].([]any)[0].(map[string]any)
				require.Len(t, row["top5"], 5)
				require.Len(t, row["dup5"], 5)
				require.Len(t, row["exact6"], 6)
				require.Len(t, row["all"], 6)
				require.Len(t, row["revTop5"], 5)
				require.Len(t, row["revExact6"], 6)
				require.Len(t, row["revAll"], 6)
			},
		},
		{
			name:    "aliases mixed capped exact and uncapped uncapped first",
			query:   `{ rel: release(path: "releases/six.md") { all: outgoing { path } exact6: outgoing(first: 6) { path } top5: outgoing(first: 5) { path } revAll: shipments { path } revExact6: shipments(first: 6) { path } revTop5: shipments(first: 5) { path } } }`,
			rootKey: "rel",
			want: []truncatedRead{
				{Path: []string{"rel", "top5"}, Returned: 5, Limit: 5},
				{Path: []string{"rel", "revTop5"}, Returned: 5, Limit: 5},
			},
			checkRow: func(t *testing.T, data map[string]any) {
				row := data["rel"].([]any)[0].(map[string]any)
				require.Len(t, row["all"], 6)
				require.Len(t, row["exact6"], 6)
				require.Len(t, row["top5"], 5)
				require.Len(t, row["revAll"], 6)
				require.Len(t, row["revExact6"], 6)
				require.Len(t, row["revTop5"], 5)
			},
		},
		{
			name:  "single node root non-prefetched link reverse neighbors and exact control",
			query: `{ single: node(ref: "releases/six.md") { ... on Release { top5: outgoing(first: 5) { path } exact6: outgoing(first: 6) { path } rev5: shipments(first: 5) { path } rev6: shipments(first: 6) { path } nb5: mentionedNotes(first: 5) { path } nb6: mentionedNotes(first: 6) { path } } } }`,
			want: []truncatedRead{
				{Path: []string{"single", "top5"}, Returned: 5, Limit: 5},
				{Path: []string{"single", "rev5"}, Returned: 5, Limit: 5},
				{Path: []string{"single", "nb5"}, Returned: 5, Limit: 5},
			},
			checkRow: func(t *testing.T, data map[string]any) {
				row := data["single"].(map[string]any)
				require.Len(t, row["top5"], 5)
				require.Len(t, row["exact6"], 6)
				require.Len(t, row["rev5"], 5)
				require.Len(t, row["rev6"], 6)
				require.Len(t, row["nb5"], 5)
				require.Len(t, row["nb6"], 6)
			},
		},
		{
			name:  "single note root exact limit negative control",
			query: `{ single: note(path: "releases/five.md") { ... on Release { outgoing(first: 5) { path } shipments(first: 5) { path } mentionedNotes(first: 5) { path } } } }`,
			want:  nil,
			checkRow: func(t *testing.T, data map[string]any) {
				row := data["single"].(map[string]any)
				require.Len(t, row["outgoing"], 5)
				require.Len(t, row["shipments"], 5)
				require.Len(t, row["mentionedNotes"], 5)
			},
		},
		{
			name:    "nested multi-level typed relation clipping keeps parent before child",
			query:   `{ rel: release(path: "releases/six.md") { topShipments: shipments(first: 5) { topItems: items(first: 1) { path } } } }`,
			rootKey: "rel",
			want: []truncatedRead{
				{Path: []string{"rel", "topShipments"}, Returned: 5, Limit: 5},
				{Path: []string{"rel", "topShipments", "topItems"}, Returned: 1, Limit: 1},
			},
			checkRow: func(t *testing.T, data map[string]any) {
				row := data["rel"].([]any)[0].(map[string]any)
				ships := row["topShipments"].([]any)
				require.Len(t, ships, 5)
				require.Len(t, ships[0].(map[string]any)["topItems"], 1)
			},
		},
		{
			name:    "section link and subtree neighbor clipping with aliases",
			query:   `{ rel: release(path: "releases/six.md") { m: manifest { topPicks: picks(first: 5) { path } exactPicks: picks(first: 6) { path } allPicks: picks { path } topRefs: refs(first: 5) { path } exactRefs: refs(first: 6) { path } } } }`,
			rootKey: "rel",
			want: []truncatedRead{
				{Path: []string{"rel", "m", "topPicks"}, Returned: 5, Limit: 5},
				{Path: []string{"rel", "m", "topRefs"}, Returned: 5, Limit: 5},
			},
			checkRow: func(t *testing.T, data map[string]any) {
				m := data["rel"].([]any)[0].(map[string]any)["m"].(map[string]any)
				require.Len(t, m["topPicks"], 5)
				require.Len(t, m["exactPicks"], 6)
				require.Len(t, m["allPicks"], 6)
				require.Len(t, m["topRefs"], 5)
				require.Len(t, m["exactRefs"], 6)
			},
		},
		{
			name:    "section exact limit ignores trailing wrong-type link",
			query:   `{ rel: release(path: "releases/five.md") { m: manifest { picks(first: 5) { path } refs(first: 5) { path } } } }`,
			rootKey: "rel",
			want:    nil,
			checkRow: func(t *testing.T, data map[string]any) {
				m := data["rel"].([]any)[0].(map[string]any)["m"].(map[string]any)
				require.Len(t, m["picks"], 5)
				require.Len(t, m["refs"], 5)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prepared, errs := Prepare(env.execSchema, tc.query)
			require.Empty(t, errs)
			result := Execute(context.Background(), env.deps(nil), env.schema, prepared)
			require.Empty(t, result.Errors)
			if tc.checkRow != nil {
				tc.checkRow(t, result.Data)
			}
			if tc.rootKey != "" {
				typedRoots, ok := result.Extensions["typedRoots"].(map[string]typedRootCoverage)
				require.True(t, ok)
				require.Equal(t, "complete", typedRoots[tc.rootKey].Status)
			}
			if tc.want == nil {
				require.NotContains(t, result.Extensions, "truncated")
				return
			}
			require.Equal(t, tc.want, result.Extensions["truncated"])
		})
	}
}

func TestTypedRelationTruncationDeferredNodeRootsOrder(t *testing.T) {
	env := newReleaseShipmentTruncationEnv(t)

	query := `{
		r1: node(ref: "releases/six.md") {
			... on Release {
				outA: outgoing(first: 5) { path }
				nb: neighborhood(direction: OUTBOUND, relation: "outgoing", first: 2) { truncated edges { target { notePath } } }
			}
		}
		mid: release(path: "releases/six.md") {
			revMid: shipments(first: 4) { path }
		}
		r2: node(ref: "releases/five.md") {
			... on Release {
				exactOut: outgoing(first: 5) { path }
				exactRev: shipments(first: 5) { path }
			}
		}
		r3: node(ref: "releases/six.md") {
			... on Release {
				revB: shipments(first: 3) { path }
			}
		}
	}`
	prepared, errs := Prepare(env.execSchema, query)
	require.Empty(t, errs)

	want := []truncatedRead{
		{Path: []string{"r1", "outA"}, Returned: 5, Limit: 5},
		{Path: []string{"r1", "nb"}, Returned: 2, Limit: 2},
		{Path: []string{"mid", "revMid"}, Returned: 4, Limit: 4},
		{Path: []string{"r3", "revB"}, Returned: 3, Limit: 3},
	}

	var baseline string
	for i := range 6 {
		result := Execute(context.Background(), env.deps(nil), env.schema, prepared)
		require.Empty(t, result.Errors)
		require.Equal(t, want, result.Extensions["truncated"])
		encoded, err := json.Marshal(result)
		require.NoError(t, err)
		if i == 0 {
			baseline = string(encoded)
		} else {
			require.Equal(t, baseline, string(encoded))
		}
	}
}

func TestTypedRelationTruncationAddsNoExtraHydrationOrReads(t *testing.T) {
	env := newReleaseShipmentTruncationEnv(t)
	publishQueryValidationSnapshot(t, env.store, codeanchorsqlite.ValidationSnapshot{
		SelectedChecks: []string{"ontology"}, IssueCount: 1, AffectedNoteCount: 1,
		Checks:      []codeanchorsqlite.ValidationCheckSnapshot{{Check: "ontology", Outcome: codeanchorsqlite.ValidationCheckOutcomeCompleted, IssueCount: 1}},
		Diagnostics: []codeanchorsqlite.ValidationDiagnostic{{IssueKey: "r:1", Check: "ontology", Code: "x", PrimaryPath: "releases/six.md", AffectedNotePaths: []string{"releases/six.md"}}},
	})

	for _, tc := range []struct {
		name  string
		query string
		want  []truncatedRead
	}{
		{
			name:  "link first 5 resolves only five targets and reports truncation",
			query: `{ release(path: "releases/six.md") { outgoing(first: 5) { issueCount } } }`,
			want:  []truncatedRead{{Path: []string{"release", "outgoing"}, Returned: 5, Limit: 5}},
		},
		{
			name:  "reverse first 5 resolves only five targets and reports truncation",
			query: `{ release(path: "releases/six.md") { shipments(first: 5) { issueCount } } }`,
			want:  []truncatedRead{{Path: []string{"release", "shipments"}, Returned: 5, Limit: 5}},
		},
		{
			name:  "neighbors first 5 resolves only five targets and reports truncation",
			query: `{ release(path: "releases/six.md") { mentionedNotes(first: 5) { issueCount } } }`,
			want:  []truncatedRead{{Path: []string{"release", "mentionedNotes"}, Returned: 5, Limit: 5}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prepared, errs := Prepare(env.execSchema, tc.query)
			require.Empty(t, errs)
			deps := env.deps(nil)
			store := &scopeCountingStore{Store: env.store}
			deps.Store = store
			result := Execute(context.Background(), deps, env.schema, prepared)
			require.Empty(t, result.Errors)
			require.Equal(t, tc.want, result.Extensions["truncated"])
			require.Equal(t, 5, store.scopes, "only the five returned targets resolve")
			require.Zero(t, store.summaryCalls)
		})
	}
}
