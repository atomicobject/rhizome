package query

import (
	"context"
	"testing"

	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/stretchr/testify/require"
)

func TestBuildExecutableSchema_NoteSubInterfaceBuildsAndExecutesQueries(t *testing.T) {
	env := newCustomQueryTestEnv(t, `
interface Note { id: ID }
interface Tracked implements Note { id: ID status: String }
type Doc implements Tracked & Note @node(paths: ["docs/*.md"]) { id: ID status: String }
`, map[string]string{
		"docs/a.md": "---\nid: DOC-1\nstatus: open\n---\n# Alpha\n",
		"docs/b.md": "---\nid: DOC-2\nstatus: closed\n---\n# Beta\n",
	})

	trackedDef := env.execSchema.Schema.Types["Tracked"]
	require.NotNil(t, trackedDef)
	require.Contains(t, trackedDef.Interfaces, "Note")
	require.Contains(t, trackedDef.Interfaces, "Node")
	for field, wantType := range map[string]string{
		"nodeId":       "String!",
		"nodeKind":     "String!",
		"ref":          "NodeRef!",
		"path":         "String",
		"title":        "String!",
		"resolvedType": "String",
		"locator":      "NodeLocator!",
		"notePath":     "String!",
		"updatedAt":    "DateTime",
		"issueCount":   "Int!",
		"id":           "ID",
		"status":       "String",
	} {
		requireSchemaField(t, env.execSchema, "Tracked", field, wantType)
	}

	prepared, errs := Prepare(env.execSchema, `{
  tracked(filters: [{field: "status", value: "open"}]) {
    __typename
    id
    status
    nodeId
    nodeKind
    title
    path
    notePath
    resolvedType
    issueCount
    ref { kind notePath }
  }
  doc(path: "docs/b.md") { id status nodeId }
  node(ref: "docs/a.md") {
    ... on Tracked { id status nodeId }
    ... on Note { nodeId }
  }
  note(path: "docs/a.md") {
    ... on Tracked { id status }
  }
}`)
	require.Empty(t, errs)
	result := Execute(context.Background(), env.deps(nil), env.schema, prepared)
	require.Empty(t, result.Errors)

	require.Equal(t, []any{
		map[string]any{
			"__typename":   "Doc",
			"id":           "DOC-1",
			"status":       "open",
			"nodeId":       "note:docs/a.md",
			"nodeKind":     "NOTE",
			"title":        "Alpha",
			"path":         "docs/a.md",
			"notePath":     "docs/a.md",
			"resolvedType": "Doc",
			"issueCount":   0,
			"ref":          map[string]any{"kind": "NOTE", "notePath": "docs/a.md"},
		},
	}, result.Data["tracked"])
	require.Equal(t, []any{
		map[string]any{"id": "DOC-2", "status": "closed", "nodeId": "note:docs/b.md"},
	}, result.Data["doc"])
	require.Equal(t, map[string]any{
		"id":     "DOC-1",
		"status": "open",
		"nodeId": "note:docs/a.md",
	}, result.Data["node"])
	require.Equal(t, map[string]any{
		"id":     "DOC-1",
		"status": "open",
	}, result.Data["note"])
}

func TestBuildExecutableSchema_NoteSubInterfaceHierarchiesAndOverrides(t *testing.T) {
	cases := []struct {
		name string
		sdl  string
		want map[string]string
	}{
		{
			name: "transitive Note sub-interface",
			sdl: `
interface Note { id: ID }
interface Tracked implements Note { id: ID status: String }
interface UrgentTracked implements Tracked & Note { id: ID status: String priority: Int }
type Doc implements UrgentTracked & Tracked & Note @node(paths: ["docs/*.md"]) { id: ID status: String priority: Int }
`,
			want: map[string]string{
				"Tracked.nodeId":         "String!",
				"UrgentTracked.nodeId":   "String!",
				"UrgentTracked.notePath": "String!",
				"UrgentTracked.priority": "Int",
			},
		},
		{
			name: "Note authors runtime-overlapping fields",
			sdl: `
interface Note { id: ID title: String tags: [String!] content: String }
interface Tracked implements Note { id: ID title: String tags: [String!] content: String status: String }
type Doc implements Tracked & Note @node(paths: ["docs/*.md"]) { id: ID title: String tags: [String!] content: String status: String }
`,
			want: map[string]string{
				"Note.title":       "String!",
				"Tracked.title":    "String!",
				"Tracked.tags":     "[String!]",
				"Tracked.content":  "String",
				"Doc.tags":         "[String!]!",
				"Doc.content":      "String!",
				"Tracked.notePath": "String!",
			},
		},
		{
			name: "Note sub-interface also implements non-Note interface",
			sdl: `
interface Note { id: ID }
interface Base { status: String }
interface Tracked implements Note & Base { id: ID status: String }
type Doc implements Tracked & Note & Base @node(paths: ["docs/*.md"]) { id: ID status: String }
`,
			want: map[string]string{
				"Base.title":       "String!",
				"Base.notePath":    "String!",
				"Tracked.nodeId":   "String!",
				"Tracked.notePath": "String!",
			},
		},
		{
			name: "sub-interface authors updatedAt and notePath",
			sdl: `
interface Note { id: ID }
interface Tracked implements Note { id: ID updatedAt: Date notePath: String }
type Doc implements Tracked & Note @node(paths: ["docs/*.md"]) { id: ID updatedAt: Date notePath: String }
`,
			want: map[string]string{
				"Note.updatedAt":    "",
				"Note.notePath":     "",
				"Note.issueCount":   "Int!",
				"Tracked.updatedAt": "Date",
				"Tracked.notePath":  "String",
				"Tracked.nodeId":    "String!",
			},
		},
		{
			name: "unrelated note authors updatedAt while Tracked keeps it",
			sdl: `
interface Note { id: ID }
interface Tracked implements Note { id: ID status: String }
type Doc implements Tracked & Note @node(paths: ["docs/*.md"]) { id: ID status: String }
type Other @node(paths: ["other/*.md"]) { updatedAt: Date }
`,
			want: map[string]string{
				"Note.updatedAt":    "",
				"Tracked.updatedAt": "DateTime",
				"Doc.updatedAt":     "DateTime",
				"Other.updatedAt":   "Date",
			},
		},
		{
			name: "Note sub-interface with no concrete implementors",
			sdl: `
interface Note { id: ID }
interface Tracked implements Note { id: ID status: String }
type Doc @node(paths: ["docs/*.md"]) { status: String }
`,
			want: map[string]string{
				"Tracked.nodeId":     "String!",
				"Tracked.notePath":   "String!",
				"Tracked.updatedAt":  "DateTime",
				"Tracked.issueCount": "Int!",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeQueryTestConfig(t, root)
			writeQueryTestSchema(t, root, tc.sdl)
			schema, err := ontoschema.LoadSchema(root)
			require.NoError(t, err)
			execSchema, err := BuildExecutableSchema(schema)
			require.NoError(t, err)
			env := &queryTestEnv{execSchema: execSchema}
			for key, want := range tc.want {
				typeName, field, _ := cutDot(key)
				require.Equal(t, want, fieldTypeOn(t, env, typeName, field), key)
			}
		})
	}
}

func cutDot(key string) (string, string, bool) {
	for i := range len(key) {
		if key[i] == '.' {
			return key[:i], key[i+1:], true
		}
	}
	return key, "", false
}

func TestRecordNodeTitleMigrationsExecuteCleanly(t *testing.T) {
	const jobsYAML = "jobs:\n  - id: job-1\n    status: open\n    title: Deploy release\n  - id: job-2\n    status: done\n"

	t.Run("non-null authored title preserves authored values and reports missing required value", func(t *testing.T) {
		env := newConfiguredQueryTestEnv(t, `
interface Work { status: String }
type Job implements Work @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["jobs.yaml"], select: "jobs", key: {field: "id"}, title: ["id"], space: "jobs", logicalKind: "job") {
  id: String! @field(path: "id")
  status: String @field(path: "status")
  title: String! @field(path: "title")
}
`, map[string]string{"jobs.yaml": jobsYAML}, []string{"*.yaml"})

		requireSchemaField(t, env.execSchema, "Job", "title", "String!")
		requireSchemaField(t, env.execSchema, "Work", "title", "String!")

		// Indexed filter, residual filter (text + filter), and Work interface root all see authored title.
		prepared, errs := Prepare(env.execSchema, `{
  byTitle: job(filters: [{field: "title", value: "Deploy release"}]) { id status title }
  residual: job(text: "Deploy", filters: [{field: "title", value: "Deploy release"}]) { id status title }
  work(filters: [{field: "status", value: "open"}]) { status title }
}`)
		require.Empty(t, errs)
		result := Execute(context.Background(), env.deps(nil), env.schema, prepared)
		require.Empty(t, result.Errors)
		wantJob := []any{map[string]any{"id": "job-1", "status": "open", "title": "Deploy release"}}
		require.Equal(t, wantJob, result.Data["byTitle"])
		require.Equal(t, wantJob, result.Data["residual"])
		require.Equal(t, []any{map[string]any{"status": "open", "title": "Deploy release"}}, result.Data["work"])

		// Missing required title produces a field error instead of null or an invented value.
		prepared, errs = Prepare(env.execSchema, `{ job(filters: [{field: "id", value: "job-2"}]) { id title } }`)
		require.Empty(t, errs)
		result = Execute(context.Background(), env.deps(nil), env.schema, prepared)
		require.NotEmpty(t, result.Errors)
		require.Contains(t, result.Errors[0].Message, "required field Job.title is missing")
	})

	t.Run("source title fallback provides non-null Node.title without authored title field", func(t *testing.T) {
		env := newConfiguredQueryTestEnv(t, `
interface Work { status: String }
type Job implements Work @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["jobs.yaml"], select: "jobs", key: {field: "id"}, title: ["title", "id"], space: "jobs", logicalKind: "job") {
  id: String! @field(path: "id")
  status: String @field(path: "status")
}
`, map[string]string{"jobs.yaml": jobsYAML}, []string{"*.yaml"})

		prepared, errs := Prepare(env.execSchema, `{
  job(sort: [{field: "id", direction: asc}]) { id status title }
  work(sort: [{field: "status", direction: asc}]) { status title }
}`)
		require.Empty(t, errs)
		result := Execute(context.Background(), env.deps(nil), env.schema, prepared)
		require.Empty(t, result.Errors)
		require.Equal(t, []any{
			map[string]any{"id": "job-1", "status": "open", "title": "Deploy release"},
			map[string]any{"id": "job-2", "status": "done", "title": "job-2"},
		}, result.Data["job"])
		require.Equal(t, []any{
			map[string]any{"status": "done", "title": "job-2"},
			map[string]any{"status": "open", "title": "Deploy release"},
		}, result.Data["work"])
	})

	t.Run("renamed optional field keeps null while Node.title remains non-null", func(t *testing.T) {
		env := newConfiguredQueryTestEnv(t, `
interface Work { status: String }
type Job implements Work @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["jobs.yaml"], select: "jobs", key: {field: "id"}, title: ["id"], space: "jobs", logicalKind: "job") {
  id: String! @field(path: "id")
  status: String @field(path: "status")
  jobTitle: String @field(path: "title")
}
`, map[string]string{"jobs.yaml": jobsYAML}, []string{"*.yaml"})

		prepared, errs := Prepare(env.execSchema, `{ job(sort: [{field: "id", direction: asc}]) { id title jobTitle } }`)
		require.Empty(t, errs)
		result := Execute(context.Background(), env.deps(nil), env.schema, prepared)
		require.Empty(t, result.Errors)
		require.Equal(t, []any{
			map[string]any{"id": "job-1", "title": "job-1", "jobTitle": "Deploy release"},
			map[string]any{"id": "job-2", "title": "job-2", "jobTitle": nil},
		}, result.Data["job"])
	})

	t.Run("non-null authored title on RECORD satisfies nullable interface title and Node.title", func(t *testing.T) {
		env := newConfiguredQueryTestEnv(t, `
interface Work { status: String title: String }
type Job implements Work @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["jobs.yaml"], select: "jobs", key: {field: "id"}, title: ["id"], space: "jobs", logicalKind: "job") {
  id: String! @field(path: "id")
  status: String @field(path: "status")
  title: String! @field(path: "title")
}
`, map[string]string{"jobs.yaml": "jobs:\n  - id: job-1\n    status: open\n    title: Deploy release\n"}, []string{"*.yaml"})

		requireSchemaField(t, env.execSchema, "Work", "title", "String")
		requireSchemaField(t, env.execSchema, "Job", "title", "String!")
		prepared, errs := Prepare(env.execSchema, `{ work { status title } job { id title } }`)
		require.Empty(t, errs)
		result := Execute(context.Background(), env.deps(nil), env.schema, prepared)
		require.Empty(t, result.Errors)
		require.Equal(t, []any{map[string]any{"status": "open", "title": "Deploy release"}}, result.Data["work"])
		require.Equal(t, []any{map[string]any{"id": "job-1", "title": "Deploy release"}}, result.Data["job"])
	})

	t.Run("record with neighborhood field still loads, builds, and filters", func(t *testing.T) {
		env := newConfiguredQueryTestEnv(t, `
type Job @node(locator: EMBEDDED) @source(shape: RECORD, paths: ["jobs.yaml"], select: "jobs", key: {field: "id"}, title: ["id"], space: "jobs", logicalKind: "job") {
  id: String! @field(path: "id")
  neighborhood: String @field(path: "neighborhood")
  localGraph: String @field(path: "localGraph")
}
`, map[string]string{
			"jobs.yaml": "jobs:\n  - id: job-1\n    neighborhood: Eastown\n    localGraph: west\n  - id: job-2\n    neighborhood: Creston\n",
		}, []string{"*.yaml"})

		requireSchemaField(t, env.execSchema, "Job", "neighborhood", "NodeNeighborhood!")
		requireSchemaField(t, env.execSchema, "Job", "localGraph", "LocalGraph!")
		prepared, errs := Prepare(env.execSchema, `{ job(filters: [{field: "neighborhood", value: "Eastown"}]) { id title } }`)
		require.Empty(t, errs)
		result := Execute(context.Background(), env.deps(nil), env.schema, prepared)
		require.Empty(t, result.Errors)
		require.Equal(t, []any{map[string]any{"id": "job-1", "title": "job-1"}}, result.Data["job"])
	})
}
