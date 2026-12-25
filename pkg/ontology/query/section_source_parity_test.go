package query

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const sectionSourceParitySchema = `
enum StoryStatus { ready draft }

type Decision @node(paths: ["decisions/*.md"]) {
  summary: String!
}

type AcceptanceCriterion implements Section @node(locator: EMBEDDED) {
  id: ID! @field @identifier(preferred: true, derivedSuffix: "AC")
  summary: String @field
}

type AcceptanceCriteriaSection implements Section {
  owner: String @field
  criteria: [AcceptanceCriterion!] @contains(level: H5)
}

type UserStory implements Section @node(locator: EMBEDDED) {
  id: ID! @field @identifier(preferred: true, derivedSuffix: "US")
  summary: String! @field
  status: StoryStatus! @field
  dueDate: Date @field
  points: Int @field
  labels: [String!] @field
  note: String @field
  decision: Decision @link
  acceptanceCriteria: AcceptanceCriteriaSection @contains(level: H4, heading: "Acceptance Criteria")
}

type UserStoriesSection implements Section {
  stories: [UserStory!] @contains(level: H3)
}

type Spec @node(paths: ["specs/*.md"]) {
  id: String! @field(source: "id") @identifier(preferred: true, prefix: "SPEC")
  userStories: UserStoriesSection @contains(level: H2, heading: "User Stories")
}
`

// A section selection reads the index until it asks for source text or a
// locator, then reads the note. Both reads must return the same values.
func TestExecute_SectionFieldsMatchWithAndWithoutSourceText(t *testing.T) {
	env := newCustomQueryTestEnv(t, sectionSourceParitySchema, map[string]string{
		"decisions/choice.md": "---\ntype: Decision\nsummary: Choice\n---\n",
		"specs/spec.md": `---
type: Spec
id: SPEC-0001
---

# Spec

## User Stories

### First story

- summary:: Derives its id.
- status:: ready
- due-date:: 2026-12-25
- points:: 3
- labels:: one
- labels:: two
- note::
- decision:: [[choice]]

#### Acceptance Criteria

- owner:: Someone

##### First check

- summary:: Derives through its parent.

##### Second check

- id:: ^SPEC-0001-US1-AC1

### Authored story ^story-block

- id:: ^SPEC-0001-US1
- summary:: Holds the first number.
- status:: draft

### Repeated title

- summary:: One.
- status:: ready

### Repeated title

- summary:: Two.
- status:: ready
`,
	})

	const builtins = `__typename id nodeId nodeKind notePath path title resolvedType
      ref { notePath fragment nodeId kind typeName structural }`
	query := func(extra string) string {
		return `{ spec(path: "specs/spec.md") { userStories { stories {
      ` + builtins + `
      issueCount updatedAt summary status dueDate points labels note decision { path summary }
      acceptanceCriteria { ` + builtins + ` owner criteria { ` + builtins + ` issueCount updatedAt summary ` + extra + ` } ` + extra + ` }
      ` + extra + `
    } } } }`
	}
	read := func(extra string) []any {
		prepared, errs := Prepare(env.execSchema, query(extra))
		require.Empty(t, errs)
		result := Execute(t.Context(), env.deps(nil), env.schema, prepared)
		require.Empty(t, result.Errors)
		return result.Data["spec"].([]any)[0].(map[string]any)["userStories"].(map[string]any)["stories"].([]any)
	}

	indexed := read("")
	ids := make([]any, 0, len(indexed))
	for _, story := range indexed {
		ids = append(ids, story.(map[string]any)["id"])
	}
	require.Equal(t, []any{"SPEC-0001-US2", "SPEC-0001-US1", "SPEC-0001-US3", "SPEC-0001-US4"}, ids)

	for _, extra := range []string{"content", "locator { status }", "level"} {
		t.Run(extra, func(t *testing.T) {
			name, _, _ := strings.Cut(extra, " ")
			withSource := read(extra)
			dropField(withSource, name)
			require.Equal(t, indexed, withSource)
		})
	}
}

func dropField(value any, name string) {
	switch value := value.(type) {
	case []any:
		for _, item := range value {
			dropField(item, name)
		}
	case map[string]any:
		delete(value, name)
		for _, item := range value {
			dropField(item, name)
		}
	}
}
