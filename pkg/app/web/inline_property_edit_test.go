package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

const (
	inlinePropertyNote   = "docs/product/login.md"
	inlinePropertyHead   = "---\nid: SPEC-0001\n---\n\n# Login\n\n## User Stories\n\n"
	inlinePropertySchema = `

type ProductSpec @node(paths: ["docs/product/*.md"]) {
  id: String! @field @identifier(preferred: true, prefix: "SPEC")
  userStories: UserStoriesSection @contains(level: H2, heading: "User Stories")
  todos: [Todo!] @contains(shape: CHECKBOX_ITEM, marker: "#todo")
}

type UserStoriesSection implements Section {
  stories: [UserStory!] @contains(level: H3)
}

type UserStory implements Section @node(locator: EMBEDDED) {
  id: ID! @field @identifier(preferred: true, derivedSuffix: "US", populate: ON_LINK)
  status: String @field
  owner: String @field
  acceptance: AcceptanceSection @contains(level: H4, heading: "Acceptance Criteria")
}

type AcceptanceSection implements Section {
  status: String @field
}

type Todo implements Section @node(locator: EMBEDDED) {
  title: String!
  priority: String @field
  owner: String @field
}
`
)

// Each case saves one edit the way a page does, then reads the note back and queries it.
func TestPublicEditsKeepInlinePropertiesWithTheirOwner(t *testing.T) {
	const (
		ref      = inlinePropertyNote + "#^SPEC-0001-US1"
		task     = inlinePropertyNote + "#^t1"
		criteria = "#### Acceptance Criteria\n\n- One\n- Two\n"
		story    = `userStory(first: 1) { ref { fragment } status owner acceptance { status } }`
		todo     = `todo(first: 1) { title priority owner }`
	)
	set := func(path, field, value string) OntologyEditOp {
		return OntologyEditOp{Kind: "setField", Path: path, Field: field, Value: value}
	}
	unset := func(path, field string) OntologyEditOp {
		return OntologyEditOp{Kind: "setField", Path: path, Field: field, FieldValue: &OntologyEditFieldValue{Kind: "unset"}}
	}
	storyRow := func(status, owner string) string {
		return `{"ref":{"fragment":"^SPEC-0001-US1"},"status":` + status + `,"owner":` + owner + `,"acceptance":{"status":null}}`
	}
	for _, tc := range []struct {
		name, before, after string
		op                  OntologyEditOp
		then                []OntologyEditOp
		query, row          string
		status              int // defaults to 200
	}{
		{
			name:   "a new property joins the properties above the first subsection",
			before: "### US1 - Sign in\n\nid:: ^SPEC-0001-US1\n\n" + criteria,
			op:     set(ref, "status", "ready"),
			after:  "### US1 - Sign in\n\nid:: ^SPEC-0001-US1\nstatus:: ready\n\n" + criteria,
			query:  story, row: storyRow(`"ready"`, "null"),
		},
		{
			name:   "a new property follows prose above the first subsection",
			before: "### US1 - Sign in\n\nid:: ^SPEC-0001-US1\n\nAs a user.\n\n" + criteria + "\n### US2 - Sign out\n",
			op:     set(ref, "status", "ready"),
			after:  "### US1 - Sign in\n\nid:: ^SPEC-0001-US1\n\nAs a user.\n\nstatus:: ready\n\n" + criteria + "\n### US2 - Sign out\n",
			query:  story, row: storyRow(`"ready"`, "null"),
		},
		{
			name:   "Windows line endings",
			before: strings.ReplaceAll("### US1 - Sign in\n\nid:: ^SPEC-0001-US1\n\n"+criteria, "\n", "\r\n"),
			op:     set(ref, "status", "ready"),
			after:  strings.ReplaceAll("### US1 - Sign in\n\nid:: ^SPEC-0001-US1\nstatus:: ready\n\n"+criteria, "\n", "\r\n"),
			query:  story, row: storyRow(`"ready"`, "null"),
		},
		{
			name:   "a longer block ID in a subsection is not the section's own",
			before: "### US1 - Sign in\n\nAs a user.\n\n^SPEC-0001-US1\n\n" + criteria + "\n^SPEC-0001-US1-AC\n",
			op:     set(ref, "status", "ready"),
			after:  "### US1 - Sign in\n\nAs a user.\nstatus:: ready\n\n^SPEC-0001-US1\n\n" + criteria + "\n^SPEC-0001-US1-AC\n",
			query:  story, row: storyRow(`"ready"`, "null"),
		},
		{
			name:   "a new block ID names the section, not its subsection",
			before: "### US1 - Sign in\n\nAs a user.\n\n" + criteria,
			op:     OntologyEditOp{Kind: "ensureBlockID", Path: inlinePropertyNote + "#US1 - Sign in", BlockID: "SPEC-0001-US1"},
			after:  "### US1 - Sign in\n\nAs a user.\n\nid:: ^SPEC-0001-US1\n\n" + criteria,
			query:  story, row: storyRow("null", "null"),
		},
		{
			name:   "bracketed fields on a section line",
			before: "### US1 - Sign in\n\nid:: ^SPEC-0001-US1\n(status:: draft) [owner:: Al]\n\n" + criteria,
			op:     set(ref, "status", "ready"),
			after:  "### US1 - Sign in\n\nid:: ^SPEC-0001-US1\n(status:: ready) [owner:: Al]\n\n" + criteria,
			query:  story, row: storyRow(`"ready"`, `"Al"`),
		},
		{
			name:   "clear a bracketed field alone on its line",
			before: "### US1 - Sign in\n\nid:: ^SPEC-0001-US1\n(status:: draft)\n\n" + criteria,
			op:     unset(ref, "status"),
			after:  "### US1 - Sign in\n\nid:: ^SPEC-0001-US1\n\n" + criteria,
			query:  story, row: storyRow("null", "null"),
		},
		{
			name:   "round brackets",
			before: "- [ ] A #todo (priority:: low) ^t1\n",
			op:     set(task, "priority", "high"),
			after:  "- [ ] A #todo (priority:: high) ^t1\n",
			query:  todo, row: `{"title":"A","priority":"high","owner":null}`,
		},
		{
			name:   "square brackets",
			before: "- [ ] A #todo [priority:: low] ^t1\n",
			op:     set(task, "priority", "high"),
			after:  "- [ ] A #todo [priority:: high] ^t1\n",
			query:  todo, row: `{"title":"A","priority":"high","owner":null}`,
		},
		{
			name:   "first of two bracketed fields",
			before: "- [ ] A #todo (priority:: low) [owner:: Al] ^t1\n",
			op:     set(task, "priority", "high"),
			after:  "- [ ] A #todo (priority:: high) [owner:: Al] ^t1\n",
			query:  todo, row: `{"title":"A","priority":"high","owner":"Al"}`,
		},
		{
			name:   "last of two fields in one pair of brackets",
			before: "- [ ] A #todo (priority:: low owner:: Al) (see [x]) ^t1\n",
			op:     set(task, "owner", "Bo"),
			after:  "- [ ] A #todo (priority:: low owner:: Bo) (see [x]) ^t1\n",
			query:  todo, row: `{"title":"A","priority":"low","owner":"Bo"}`,
		},
		{
			name:   "values that contain brackets",
			before: "- [ ] A #todo (priority:: low (ish)) and [[X]] ^t1\n",
			op:     set(task, "priority", "high (for [now])"),
			after:  "- [ ] A #todo (priority:: high (for [now])) and [[X]] ^t1\n",
			query:  todo, row: `{"title":"A","priority":"high (for [now])","owner":null}`,
		},
		{
			name:   "a value that would close the field early is refused",
			before: "- [ ] A #todo (priority:: low) [owner:: Al] ^t1\n",
			op:     set(task, "priority", "a) b"),
			status: http.StatusBadRequest,
			after:  "- [ ] A #todo (priority:: low) [owner:: Al] ^t1\n",
			query:  todo, row: `{"title":"A","priority":"low","owner":"Al"}`,
		},
		{
			name:   "the same value is saved in a field without brackets",
			before: "- [ ] A #todo ^t1\n  priority:: low\n",
			op:     set(task, "priority", "a) b"),
			after:  "- [ ] A #todo ^t1\n  priority:: a) b\n",
			query:  todo, row: `{"title":"A","priority":"a) b","owner":null}`,
		},
		{
			name:   "clear one of two bracketed fields",
			before: "- [ ] A #todo (priority:: low) [owner:: Al] ^t1\n",
			op:     unset(task, "priority"),
			after:  "- [ ] A #todo  [owner:: Al] ^t1\n",
			query:  todo, row: `{"title":"A","priority":null,"owner":"Al"}`,
		},
		{
			name:   "rename an item whose title comes before a bracketed field",
			before: "- [ ] A (priority:: low) #todo ^t1\n",
			op:     set(task, "title", "B"),
			after:  "- [ ] B (priority:: low) #todo ^t1\n",
			query:  todo, row: `{"title":"B","priority":"low","owner":null}`,
		},
		{
			name:   "rename an item before two fields in one pair of brackets",
			before: "- [ ] A (priority:: low owner:: Al) #todo ^t1\n",
			op:     set(task, "title", "B"),
			after:  "- [ ] B (priority:: low owner:: Al) #todo ^t1\n",
			query:  todo, row: `{"title":"B","priority":"low","owner":"Al"}`,
		},
		{
			name:   "rename an item before a field that follows words in brackets",
			before: "- [ ] A (see priority:: low) #todo ^t1\n",
			op:     set(task, "title", "B"),
			after:  "- [ ] B (see priority:: low) #todo ^t1\n",
			query:  todo, row: `{"title":"B","priority":"low","owner":null}`,
		},
		{
			name:   "clear the first of two fields in one pair of brackets",
			before: "- [ ] A #todo (priority:: low owner:: Al) ^t1\n",
			op:     unset(task, "priority"),
			after:  "- [ ] A #todo ( owner:: Al) ^t1\n",
			query:  todo, row: `{"title":"A","priority":null,"owner":"Al"}`,
		},
		{
			name:   "a bullet's value is the rest of its line",
			before: "### US1 - Sign in\n\nid:: ^SPEC-0001-US1\n- status:: draft (see `owner:: Al` here)\n\n" + criteria,
			op:     set(ref, "status", "ready (owner:: Bo)"),
			after:  "### US1 - Sign in\n\nid:: ^SPEC-0001-US1\n- status:: ready (owner:: Bo)\n\n" + criteria,
			query:  story, row: storyRow(`"ready (owner:: Bo)"`, "null"),
		},
		{
			name:   "a bracketed value that is only a tag",
			before: "### US1 - Sign in\n\nid:: ^SPEC-0001-US1\n[status:: draft]\n\n" + criteria,
			op:     set(ref, "status", "#yes"),
			after:  "### US1 - Sign in\n\nid:: ^SPEC-0001-US1\n[status:: #yes]\n\n" + criteria,
			query:  story, row: storyRow(`"#yes"`, "null"),
		},
		{
			name:   "name an item that opens with two fields in one pair of brackets",
			before: "- [ ] (priority:: low owner:: Al) #todo ^t1\n",
			op:     set(task, "title", "B"),
			after:  "- [ ] B (priority:: low owner:: Al) #todo ^t1\n",
			query:  todo, row: `{"title":"B","priority":"low","owner":"Al"}`,
		},
		{
			name:   "name an item and set the last field in its brackets in one save",
			before: "- [ ] ( priority:: low owner:: Al) #todo ^t1\n",
			op:     set(task, "title", "B"),
			then:   []OntologyEditOp{set(task, "owner", "Bo")},
			after:  "- [ ] B ( priority:: low owner:: Bo) #todo ^t1\n",
			query:  todo, row: `{"title":"B","priority":"low","owner":"Bo"}`,
		},
		{
			name:   "two values whose brackets would pair across fields are refused",
			before: "- [ ] A #todo ^t1\n  priority:: low owner:: Al\n",
			op:     set(task, "priority", "high ("),
			then:   []OntologyEditOp{set(task, "owner", "Bo) tail")},
			status: http.StatusBadRequest,
			after:  "- [ ] A #todo ^t1\n  priority:: low owner:: Al\n",
			query:  todo, row: `{"title":"A","priority":"low","owner":"Al"}`,
		},
		{
			name:   "a title that would change a field beside it is refused",
			before: "- [ ] A #todo priority:: low) ^t1\n",
			op:     set(task, "title", "B ("),
			status: http.StatusBadRequest,
			after:  "- [ ] A #todo priority:: low) ^t1\n",
			query:  todo, row: `{"title":"A","priority":"low)","owner":null}`,
		},
		{
			name:   "a title that a field would cut short is refused",
			before: "- [ ] A #todo [priority:: low] owner:: Al) ^t1\n",
			op:     set(task, "title", "B ("),
			status: http.StatusBadRequest,
			after:  "- [ ] A #todo [priority:: low] owner:: Al) ^t1\n",
			query:  todo, row: `{"title":"A","priority":"low","owner":"Al)"}`,
		},
		{
			name:   "a title with an unpaired bracket that changes nothing is saved",
			before: "- [ ] A #todo (priority:: low) ^t1\n",
			op:     set(task, "title", "B :("),
			after:  "- [ ] B :( #todo (priority:: low) ^t1\n",
			query:  todo, row: `{"title":"B :(","priority":"low","owner":null}`,
		},
		{
			name:   "set a field and name its item in one save",
			before: "- [ ] (priority:: low) #todo ^t1\n",
			op:     set(task, "priority", "high"),
			then:   []OntologyEditOp{set(task, "title", "B")},
			after:  "- [ ] B (priority:: high) #todo ^t1\n",
			query:  todo, row: `{"title":"B","priority":"high","owner":null}`,
		},
		{
			name:   "a bracketed value keeps a trailing tag",
			before: "### US1 - Sign in\n\nid:: ^SPEC-0001-US1\n[status:: draft]\n\n" + criteria,
			op:     set(ref, "status", "ready #yes"),
			after:  "### US1 - Sign in\n\nid:: ^SPEC-0001-US1\n[status:: ready #yes]\n\n" + criteria,
			query:  story, row: storyRow(`"ready #yes"`, "null"),
		},
		{
			name:   "a block ID in a code block is not the section's own",
			before: "### US1 - Sign in\n\nAs a user.\n\n^SPEC-0001-US1\n\n```\n^SPEC-0001-US1\n```\n\n" + criteria,
			op:     set(ref, "status", "ready"),
			after:  "### US1 - Sign in\n\nAs a user.\nstatus:: ready\n\n^SPEC-0001-US1\n\n```\n^SPEC-0001-US1\n```\n\n" + criteria,
			query:  story, row: storyRow(`"ready"`, "null"),
		},
		{
			name:   "a face in one field does not reach the next",
			before: "- [ ] A #todo [priority:: low] [owner:: Al :) Jones] ^t1\n",
			op:     set(task, "priority", "high :("),
			after:  "- [ ] A #todo [priority:: high :(] [owner:: Al :) Jones] ^t1\n",
			query:  todo, row: `{"title":"A","priority":"high :(","owner":"Al :) Jones"}`,
		},
		{
			name:   "a value that would change the next field is refused",
			before: "- [ ] A #todo (priority:: low) [owner:: Al] ^t1\n",
			op:     set(task, "priority", "high owner:: Bo) tail"),
			status: http.StatusBadRequest,
			after:  "- [ ] A #todo (priority:: low) [owner:: Al] ^t1\n",
			query:  todo, row: `{"title":"A","priority":"low","owner":"Al"}`,
		},
		{
			name:   "a line break in a bracketed value is refused",
			before: "- [ ] A #todo (priority:: low) ^t1\n",
			op:     set(task, "priority", "high\n) tail"),
			status: http.StatusBadRequest,
			after:  "- [ ] A #todo (priority:: low) ^t1\n",
			query:  todo, row: `{"title":"A","priority":"low","owner":null}`,
		},
		{
			name:   "brackets in inline code are text",
			before: "- [ ] A #todo (priority:: low `)` now) ^t1\n",
			op:     set(task, "priority", "press `(`"),
			after:  "- [ ] A #todo (priority:: press `(`) ^t1\n",
			query:  todo, row: "{\"title\":\"A\",\"priority\":\"press `(`\",\"owner\":null}",
		},
		{
			name:   "a link label keeps its brackets",
			before: "- [ ] A #todo (priority:: [Close ) here](x)) ^t1\n",
			op:     set(task, "priority", "[Open ( here](y)"),
			after:  "- [ ] A #todo (priority:: [Open ( here](y)) ^t1\n",
			query:  todo, row: `{"title":"A","priority":"[Open ( here](y)","owner":null}`,
		},
		{
			name:   "no line break is added inside the last line of a note",
			before: "- [ ] A #todo ^t1\n(priority:: low) [owner:: Al]",
			op:     set(task, "priority", "high"),
			after:  "- [ ] A #todo ^t1\n(priority:: high) [owner:: Al]",
			query:  todo, row: `{"title":"A","priority":"high","owner":"Al"}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fixture := prepareOntologyFixtureVault(t)
			schemaPath := filepath.Join(fixture.root, ".rhizome", "ontology", "schema.graphql")
			schema, err := os.ReadFile(schemaPath)
			require.NoError(t, err)
			require.NoError(t, os.WriteFile(schemaPath, append(schema, inlinePropertySchema...), 0o644))
			notePath := filepath.Join(fixture.root, inlinePropertyNote)
			require.NoError(t, os.MkdirAll(filepath.Dir(notePath), 0o755))
			require.NoError(t, os.WriteFile(notePath, []byte(inlinePropertyHead+tc.before), 0o644))
			_, err = ontologytest.Publish(context.Background(), testkit.NoteMetadataIndexer(t), fixture.vaultDef, &obsidian.Note{}, fixture.intelStore)
			require.NoError(t, err)
			server := httptest.NewServer(newFixtureServer(t, fixture, nil).Handler())
			defer server.Close()

			edit := map[string]any{"ops": append([]OntologyEditOp{tc.op}, tc.then...)}
			if tc.status == 0 {
				var saved OntologyEditSessionResponse
				postJSON(t, server.URL+"/api/v1/edits", edit, &saved)
				require.Equal(t, ontology.CommitOutcomeCommitted, saved.Outcome)
			} else {
				var refused map[string]any
				postJSONWithStatus(t, server.URL+"/api/v1/edits", edit, tc.status, &refused)
				require.Contains(t, refused["error"], "bracket")
			}
			note, err := os.ReadFile(notePath)
			require.NoError(t, err)
			require.Equal(t, inlinePropertyHead+tc.after, string(note))

			var result struct {
				Data map[string][]json.RawMessage `json:"data"`
			}
			postJSON(t, server.URL+"/api/v1/graphql", map[string]any{"query": "{ rows: " + tc.query + " }"}, &result)
			require.Len(t, result.Data["rows"], 1)
			require.JSONEq(t, tc.row, string(result.Data["rows"][0]))
		})
	}
}
