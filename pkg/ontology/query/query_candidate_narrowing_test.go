package query

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/stretchr/testify/require"
)

// unnarrowedQueryStore implements Store without candidateNarrowingStore so
// parity tests can compare narrowed execution byte-for-byte against the
// unnarrowed baseline path on the exact same SQLite store.
type unnarrowedQueryStore struct {
	Store
}

// countingCandidateStore wraps *semdb.Store and records candidate narrowing
// calls and hydrated field-row counts so tests assert work rather than timing.
type countingCandidateStore struct {
	*semdb.Store
	planCalls      int
	candidateCalls int
	rootRows       int
	fieldCalls     int
	hydratedNodes  int
	hydratedFields int
}

func (s *countingCandidateStore) OntologyNodesByTypePlan(ctx context.Context, plan readmodel.NodeQueryPlan) ([]readmodel.NodeRow, error) {
	s.planCalls++
	rows, err := s.Store.OntologyNodesByTypePlan(ctx, plan)
	s.rootRows += len(rows)
	return rows, err
}

func (s *countingCandidateStore) OntologyNodesByTypePlanCandidates(ctx context.Context, plan readmodel.NodeQueryPlan, narrow readmodel.NodeCandidateNarrowing) (readmodel.NodeCandidateResult, error) {
	s.candidateCalls++
	res, err := s.Store.OntologyNodesByTypePlanCandidates(ctx, plan, narrow)
	s.rootRows += len(res.Rows)
	return res, err
}

func (s *countingCandidateStore) OntologyNodeFieldValuesByNodeIDs(ctx context.Context, ids, fields []string) ([]readmodel.FieldValueRow, error) {
	s.fieldCalls++
	s.hydratedNodes += len(ids)
	rows, err := s.Store.OntologyNodeFieldValuesByNodeIDs(ctx, ids, fields)
	s.hydratedFields += len(rows)
	return rows, err
}

func executeJSONWithStore(t *testing.T, env *queryTestEnv, store Store, overlay *ReadOverlay, queryText string, vars map[string]any) ([]byte, Result) {
	t.Helper()
	deps := env.deps(nil)
	deps.Store = store
	deps.ReadOverlay = overlay
	prepared, errs := PrepareWithVariables(env.execSchema, queryText, vars)
	require.Empty(t, errs)
	res := ExecutePrepared(context.Background(), deps, env.schema, env.execSchema, prepared)
	data, err := json.Marshal(res)
	require.NoError(t, err)
	return data, res
}

func TestExecute_KeyedRecordRefNarrowingReducesHydrationAndPreservesParity(t *testing.T) {
	schema := `
type Host @node(default: true) { status: String }

interface ModelNode {
  id: ID @field(path: "id")
  name: String @field(path: "name")
}

type ModelEntity implements ModelNode
  @node(locator: EMBEDDED)
  @source(shape: RECORD, paths: ["model/*.yaml", "docs/**/*.yaml"], select: "rows", key: { field: "id" }, title: ["name"], space: "bench", logicalKind: "row") {
  id: ID @field(path: "id")
  name: String @field(path: "name")
  owner: String @field(path: "owner")
  stage: String @field(path: "stage")
}

type PositionalItem
  @node(locator: EMBEDDED)
  @source(shape: RECORD, paths: ["pos/*.yaml"], select: "items", key: null, title: ["label"], space: "bench", logicalKind: "pos") {
  label: String @field(path: "label")
}
`
	notes := map[string]string{
		"pos/list.yaml":      "items:\n  - label: First\n  - label: Second\n",
		"docs/Café/c#1.yaml": "rows:\n  - id: unicode-1\n    name: Café Hash\n    owner: Team U\n    stage: active\n",
	}
	for h := 0; h < 6; h++ {
		var b strings.Builder
		b.WriteString("rows:\n")
		for j := 0; j < 10; j++ {
			id := h*10 + j
			fmt.Fprintf(&b, "  - id: ent-%04d\n    name: Entity %04d\n    owner: Team %d\n    stage: review\n", id, id, id%4)
		}
		notes[fmt.Sprintf("model/domain-%02d.yaml", h)] = b.String()
	}

	env := newConfiguredQueryTestEnv(t, schema, notes, []string{"model/*.yaml", "docs/**/*.yaml", "pos/*.yaml"})
	rows, err := env.store.OntologyNodesByTypePlan(context.Background(), readmodel.NodeQueryPlan{TypeNames: []string{"ModelEntity"}, Limit: 200})
	require.NoError(t, err)
	require.Len(t, rows, 61)

	var targetRow, unicodeRow readmodel.NodeRow
	for _, r := range rows {
		if r.Title == "Entity 0042" {
			targetRow = r
		}
		if r.Title == "Café Hash" {
			unicodeRow = r
		}
	}
	targetRef := nodeRefFromQueryCatalogRow(targetRow).String()
	unicodeRef := nodeRefFromQueryCatalogRow(unicodeRow).String()
	require.Contains(t, targetRef, "#record:v1:")
	require.Contains(t, unicodeRef, "docs/Café/c#1.yaml#record:v1:")

	q := `query One($ref: String!) {
  r: modelEntity(first: 1, filters: [{ field: "ref", op: eq, value: $ref }]) {
    ref { notePath fragment typeName }
    title
    name
    owner
    stage
  }
}`
	for _, tc := range []struct {
		name           string
		ref            string
		wantCount      int
		wantNarrowed   bool
		maxHydratedCnt int
	}{
		{"exact match", targetRef, 1, true, 1},
		{"uppercase", strings.ToUpper(targetRef), 1, true, 1},
		{"padded whitespace", "  " + targetRef + "  ", 1, true, 1},
		{"unicode path with hash", "docs/café/c#1.yaml#" + strings.ToUpper(unicodeRow.Fragment), 1, true, 1},
		{"wrong host same fragment", "model/wrong.yaml#" + targetRow.Fragment, 0, true, 1},
		{"missing canonical fragment", "model/domain-00.yaml#record:v1:missing", 0, true, 0},
		{"non-fragment string falls back safely", "no-match", 0, false, 61},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vars := map[string]any{"ref": tc.ref}
			baselineBytes, baselineRes := executeJSONWithStore(t, env, unnarrowedQueryStore{env.store}, nil, q, vars)
			require.Empty(t, baselineRes.Errors)

			counter := &countingCandidateStore{Store: env.store}
			gotBytes, gotRes := executeJSONWithStore(t, env, counter, nil, q, vars)
			require.Empty(t, gotRes.Errors)
			require.JSONEq(t, string(baselineBytes), string(gotBytes))
			require.Len(t, gotRes.Data["r"].([]any), tc.wantCount)
			if tc.wantNarrowed {
				require.Equal(t, 1, counter.candidateCalls)
				require.LessOrEqual(t, counter.hydratedNodes, tc.maxHydratedCnt)
			} else {
				require.Equal(t, 0, counter.candidateCalls)
			}
		})
	}

	t.Run("keyed record interface narrows ref eq", func(t *testing.T) {
		ifaceQ := `query One($ref: String!) {
  r: modelNode(first: 1, filters: [{ field: "ref", op: eq, value: $ref }]) {
    ... on ModelEntity { title name }
  }
}`
		vars := map[string]any{"ref": targetRef}
		baselineBytes, _ := executeJSONWithStore(t, env, unnarrowedQueryStore{env.store}, nil, ifaceQ, vars)
		counter := &countingCandidateStore{Store: env.store}
		gotBytes, gotRes := executeJSONWithStore(t, env, counter, nil, ifaceQ, vars)
		require.Empty(t, gotRes.Errors)
		require.JSONEq(t, string(baselineBytes), string(gotBytes))
		require.Equal(t, 1, counter.candidateCalls)
		require.Equal(t, 1, counter.hydratedNodes)
	})

	t.Run("positional record stays on unnarrowed path", func(t *testing.T) {
		posRows, err := env.store.OntologyNodesByTypePlan(context.Background(), readmodel.NodeQueryPlan{TypeNames: []string{"PositionalItem"}, Limit: 10})
		require.NoError(t, err)
		require.Len(t, posRows, 2)
		posRef := nodeRefFromQueryCatalogRow(posRows[1]).String()
		posQ := `query Pos($ref: String!) {
  p: positionalItem(first: 1, filters: [{ field: "ref", op: eq, value: $ref }]) {
    title
    label
  }
}`
		vars := map[string]any{"ref": posRef}
		baselineBytes, _ := executeJSONWithStore(t, env, unnarrowedQueryStore{env.store}, nil, posQ, vars)
		counter := &countingCandidateStore{Store: env.store}
		gotBytes, gotRes := executeJSONWithStore(t, env, counter, nil, posQ, vars)
		require.Empty(t, gotRes.Errors)
		require.JSONEq(t, string(baselineBytes), string(gotBytes))
		require.Equal(t, 0, counter.candidateCalls)
		require.Len(t, gotRes.Data["p"].([]any), 1)
	})

	t.Run("overlay path bypasses candidate narrowing and preserves parity", func(t *testing.T) {
		overlay := &ReadOverlay{
			SourceFormat: "markdown",
			UpdatedContentByPath: map[string]string{
				"notes/staged.md": "---\nstatus: active\n---\n# Staged\n",
			},
			Status: "dirty",
		}
		baselineBytes, baselineRes := executeJSONWithStore(t, env, unnarrowedQueryStore{env.store}, overlay, q, map[string]any{"ref": targetRef})
		require.Empty(t, baselineRes.Errors)
		counter := &countingCandidateStore{Store: env.store}
		gotBytes, gotRes := executeJSONWithStore(t, env, counter, overlay, q, map[string]any{"ref": targetRef})
		require.Empty(t, gotRes.Errors)
		require.JSONEq(t, string(baselineBytes), string(gotBytes))
		require.Equal(t, 0, counter.candidateCalls)
		require.Len(t, gotRes.Data["r"].([]any), 1)
	})

	t.Run("groupCounts still rejects residual ref eq and queryPlan reports residual", func(t *testing.T) {
		gcQ := `query GC($ref: String!) {
  groupCounts(type: "ModelEntity", by: [{ field: "stage" }], filters: [{ field: "ref", op: eq, value: $ref }]) {
    total
  }
}`
		_, gcRes := executeJSONWithStore(t, env, env.store, nil, gcQ, map[string]any{"ref": targetRef})
		require.NotEmpty(t, gcRes.Errors)
		require.Contains(t, gcRes.Errors[0].Message, "cannot be evaluated from the index")

		planQ := `query Plan($ref: String!) {
  ontology {
    queryPlan(type: "ModelEntity", filters: [{ field: "ref", op: eq, value: $ref }]) {
      execution
      residualFilters
    }
  }
}`
		_, planRes := executeJSONWithStore(t, env, env.store, nil, planQ, map[string]any{"ref": targetRef})
		require.Empty(t, planRes.Errors)
		qp := planRes.Data["ontology"].(map[string]any)["queryPlan"].(map[string]any)
		require.Equal(t, "indexed_with_residual", qp["execution"])
		require.Equal(t, []any{"ref eq"}, qp["residualFilters"])
	})
}

func TestExecute_KeyedRecordRefCapPreservesUnknownCandidateBound(t *testing.T) {
	schema := `
type Host @node(default: true) { status: String }
type ModelEntity
  @node(locator: EMBEDDED)
  @source(shape: RECORD, paths: ["model/*.yaml"], select: "rows", key: { field: "id" }, title: ["name"], space: "bench", logicalKind: "row") {
  id: ID @field(path: "id")
  name: String @field(path: "name")
  stage: String @field(path: "stage")
}
`
	env := newConfiguredQueryTestEnv(t, schema, map[string]string{
		"model/seed.yaml": "rows:\n  - id: seed\n    name: Seed\n    stage: active\n",
	}, []string{"model/*.yaml"})

	// Populate cap+1 catalog rows directly in SQLite against a lowered
	// publicRootFirstMax so the exact boundary runs in milliseconds.
	lowerPublicRootFirstMax(t, 10)
	total := publicRootFirstMax + 1
	model := readmodel.NodeReadModel{FullReplace: true}
	var row4999Ref, row5001Ref string
	for i := 0; i < total; i++ {
		notePath := fmt.Sprintf("model/domain-%04d.yaml", i)
		frag := fmt.Sprintf("record:v1:%064x", i+1)
		nodeID := fmt.Sprintf("record-v1-%064x", i+1)
		refJSON := fmt.Sprintf(`{"notePath":%q,"fragment":%q,"nodeId":%q,"typeName":"ModelEntity","kind":"EMBEDDED"}`, notePath, frag, nodeID)
		model.NotePaths = append(model.NotePaths, notePath)
		model.Nodes = append(model.Nodes, readmodel.NodeRow{
			NodeID: nodeID, NotePath: notePath, NodeRefJSON: refJSON, NodeKind: "EMBEDDED",
			TypeName: "ModelEntity", Title: fmt.Sprintf("Entity %05d", i), Fragment: frag,
			SourceLocator: notePath + "#" + frag, UpdatedAt: 1,
		})
		model.FieldValues = append(model.FieldValues,
			readmodel.FieldValueRow{NodeID: nodeID, NotePath: notePath, TypeName: "ModelEntity", FieldName: "id", ValueKind: "string", ValueText: fmt.Sprintf("ent-%05d", i), ValueNorm: fmt.Sprintf("ent-%05d", i), UpdatedAt: 1},
			readmodel.FieldValueRow{NodeID: nodeID, NotePath: notePath, TypeName: "ModelEntity", FieldName: "name", ValueKind: "string", ValueText: fmt.Sprintf("Entity %05d", i), ValueNorm: fmt.Sprintf("entity %05d", i), UpdatedAt: 1},
			readmodel.FieldValueRow{NodeID: nodeID, NotePath: notePath, TypeName: "ModelEntity", FieldName: "stage", ValueKind: "string", ValueText: "active", ValueNorm: "active", UpdatedAt: 1},
		)
		if i == publicRootFirstMax-2 {
			row4999Ref = notePath + "#" + frag
		}
		if i == total-1 {
			row5001Ref = notePath + "#" + frag
		}
	}
	require.NoError(t, env.store.ReplaceOntologyNodeReadModel(context.Background(), model))

	q := `query One($ref: String!) {
  r: modelEntity(first: 1, filters: [{ field: "ref", op: eq, value: $ref }]) {
    ref { notePath fragment }
    title
    stage
  }
}`
	for _, tc := range []struct {
		name      string
		ref       string
		wantCount int
		wantHydr  int
	}{
		{"within cap", row4999Ref, 1, 1},
		{"row past cap excluded", row5001Ref, 0, 0},
		{"missing fragment at cap", "model/domain-0000.yaml#record:v1:missing", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vars := map[string]any{"ref": tc.ref}
			baselineBytes, _ := executeJSONWithStore(t, env, unnarrowedQueryStore{env.store}, nil, q, vars)
			counter := &countingCandidateStore{Store: env.store}
			gotBytes, gotRes := executeJSONWithStore(t, env, counter, nil, q, vars)
			require.Empty(t, gotRes.Errors)
			require.JSONEq(t, string(baselineBytes), string(gotBytes))
			require.Len(t, gotRes.Data["r"].([]any), tc.wantCount)
			cov := gotRes.Extensions["typedRoots"].(map[string]typedRootCoverage)["r"]
			require.Equal(t, "unknown_candidate_bound", cov.Status)
			require.Nil(t, cov.HasMore)
			require.Nil(t, cov.NextOffset)
			require.Equal(t, 1, counter.candidateCalls)
			require.Equal(t, tc.wantHydr, counter.hydratedNodes)
		})
	}
}

func TestExecute_NotePathContainsNarrowingEmbeddedNotesUnicodeAndCap(t *testing.T) {
	schema := `
type Person @node(paths: ["people/*.md"]) {
  displayName: String! @field(source: "name")
}

type ActionItem implements Section
  @node(locator: EMBEDDED)
  @source(shape: CHECKBOX_ITEM, marker: "#action-item", paths: ["**/*.md"]) {
  done: Boolean! @field(sourceKind: CHECKBOX)
  assignee: Person @link
  due: Date @field
}

type SpecNote @node(paths: ["specs/**/*.md", "archive/**/*.md", "docs/**/*.md"]) {
  status: String!
  createdAt: DateTime! @field(source: "created-at")
}
`
	notes := map[string]string{
		"people/alice.md": "---\ntype: Person\nname: Alice\n---\n# Alice\n",
		"Current/Focus/tasks.md": `# Focus
- [ ] First focus task #action-item ^f1
  due:: 2026-11-10
  assignee:: [[people/alice]]
- [x] Closed focus task #action-item ^f2
  due:: 2026-11-01
  assignee:: [[people/alice]]
- [ ] Second focus task #action-item ^f3
  due:: 2026-11-05
  assignee:: [[people/alice]]
`,
		"docs/Ärger/tasks.md": `# Unicode
- [ ] Umlaut task #action-item ^u1
  due:: 2026-11-08
  assignee:: [[people/alice]]
`,
		"docs/\u212Aey/tasks.md": `# Kelvin
- [ ] Kelvin task #action-item ^k1
  due:: 2026-11-07
  assignee:: [[people/alice]]
`,
		"docs/100%_done/tasks.md": `# Literal
- [ ] Literal percent task #action-item ^p1
  due:: 2026-11-06
  assignee:: [[people/alice]]
`,
		"docs/1000Xdone/tasks.md": `# NonMatch
- [ ] Wildcard trap task #action-item ^p2
  due:: 2026-11-04
  assignee:: [[people/alice]]
`,
		"specs/Focus/spec-a.md": "---\ntype: SpecNote\nstatus: active\ncreated-at: \"2026-01-02T00:00:00Z\"\n---\n# Spec A\n",
		"archive/old/spec-b.md": "---\ntype: SpecNote\nstatus: active\ncreated-at: \"2026-01-01T00:00:00Z\"\n---\n# Spec B\n",
		"docs/Ärger/spec-u.md":  "---\ntype: SpecNote\nstatus: active\ncreated-at: \"2026-01-03T00:00:00Z\"\n---\n# Spec U\n",
	}
	for i := 0; i < 20; i++ {
		notes[fmt.Sprintf("archive/batch-%02d/tasks.md", i)] = fmt.Sprintf(
			"# Archive %d\n- [ ] Archive open %d #action-item ^a%d\n  due:: 2026-11-%02d\n  assignee:: [[people/alice]]\n",
			i, i, i, 11+(i%15),
		)
	}

	env := newConfiguredQueryTestEnv(t, schema, notes, []string{"**/*.md"})

	actionQ := `query OpenInFolder($folder: String!, $offset: Int = 0) {
  actionItem(
    filters: [
      { field: "done", op: eq, value: "false" }
      { field: "notePath", op: contains, value: $folder }
    ]
    sort: [{ field: "due", direction: asc }, { field: "notePath", direction: asc }]
    first: 100
    offset: $offset
  ) {
    title
    done
    due
    notePath
    assignee { displayName }
  }
}`
	for _, tc := range []struct {
		name           string
		folder         string
		offset         int
		wantTitles     []string
		maxHydratedCnt int
	}{
		{"mixed-case ascii folder", "focus/", 0, []string{"Second focus task", "First focus task"}, 4}, // 2 focus + 2 conservative non-ASCII
		{"with offset", "Focus/", 1, []string{"First focus task"}, 4},
		{"unicode umlaut case folding", "ärger/", 0, []string{"Umlaut task"}, 2},
		{"unicode kelvin sign matched by ascii key", "key/", 0, []string{"Kelvin task"}, 2},
		{"literal percent and underscore", "100%_done/", 0, []string{"Literal percent task"}, 3},
		{"missing folder", "missing/", 0, []string{}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vars := map[string]any{"folder": tc.folder, "offset": tc.offset}
			baselineBytes, baselineRes := executeJSONWithStore(t, env, unnarrowedQueryStore{env.store}, nil, actionQ, vars)
			require.Empty(t, baselineRes.Errors)

			counter := &countingCandidateStore{Store: env.store}
			gotBytes, gotRes := executeJSONWithStore(t, env, counter, nil, actionQ, vars)
			require.Empty(t, gotRes.Errors)
			require.JSONEq(t, string(baselineBytes), string(gotBytes))
			require.Equal(t, 1, counter.candidateCalls)
			require.LessOrEqual(t, counter.hydratedNodes, tc.maxHydratedCnt)
			rows := gotRes.Data["actionItem"].([]any)
			gotTitles := make([]string, len(rows))
			for i, item := range rows {
				gotTitles[i] = item.(map[string]any)["title"].(string)
			}
			require.Equal(t, tc.wantTitles, gotTitles)
		})
	}

	t.Run("note root notePath contains narrows candidates and preserves parity", func(t *testing.T) {
		noteQ := `query Specs($folder: String!) {
  specNote(
    filters: [
      { field: "status", op: eq, value: "active" }
      { field: "path", op: contains, value: $folder }
    ]
    sort: [{ field: "createdAt", direction: asc }]
  ) {
    status
    ... on NoteNode { path }
  }
}`
		for _, folder := range []string{"focus/", "ärger/"} {
			vars := map[string]any{"folder": folder}
			baselineBytes, _ := executeJSONWithStore(t, env, unnarrowedQueryStore{env.store}, nil, noteQ, vars)
			counter := &countingCandidateStore{Store: env.store}
			gotBytes, gotRes := executeJSONWithStore(t, env, counter, nil, noteQ, vars)
			require.Empty(t, gotRes.Errors)
			require.JSONEq(t, string(baselineBytes), string(gotBytes))
			require.Equal(t, 1, counter.candidateCalls)
			require.LessOrEqual(t, counter.rootRows, 2)
		}
	})

	t.Run("overlay path sees staged checkbox edits", func(t *testing.T) {
		overlay := &ReadOverlay{
			SourceFormat: "markdown",
			UpdatedContentByPath: map[string]string{
				"Current/Focus/tasks.md": "# Focus\n- [ ] Newly reopened #action-item ^f2\n  due:: 2026-11-01\n  assignee:: [[people/alice]]\n",
			},
		}
		_, gotRes := executeJSONWithStore(t, env, env.store, overlay, actionQ, map[string]any{"folder": "focus/", "offset": 0})
		require.Empty(t, gotRes.Errors)
		rows := gotRes.Data["actionItem"].([]any)
		require.Len(t, rows, 1)
		require.Equal(t, "Newly reopened", rows[0].(map[string]any)["title"])
	})

	t.Run("groupCounts rejects residual notePath contains", func(t *testing.T) {
		gcQ := `{ groupCounts(type: "ActionItem", by: [{ field: "done" }], filters: [{ field: "notePath", op: contains, value: "focus/" }]) { total } }`
		_, res := executeJSONWithStore(t, env, env.store, nil, gcQ, nil)
		require.NotEmpty(t, res.Errors)
		require.Contains(t, res.Errors[0].Message, "cannot be evaluated from the index")
	})

	t.Run("open item cap preserves unknown_candidate_bound and excludes the row past it", func(t *testing.T) {
		lowerPublicRootFirstMax(t, 10)
		capEnv := newConfiguredQueryTestEnv(t, schema, map[string]string{
			"people/alice.md": "---\ntype: Person\nname: Alice\n---\n# Alice\n",
		}, []string{"**/*.md"})
		openVal := false
		model := readmodel.NodeReadModel{FullReplace: true}
		// Build cap+1 open ActionItems sorted by due date:
		// item 3 (in Focus, early due) is inside the top-cap window;
		// the last item (in Focus, latest due) is rank cap+1 and MUST stay excluded.
		totalOpen := publicRootFirstMax + 1
		for i := 0; i < totalOpen; i++ {
			notePath := fmt.Sprintf("archive/batch-%04d.md", i)
			if i == 3 || i == totalOpen-1 {
				notePath = fmt.Sprintf("Current/Focus/batch-%04d.md", i)
			}
			nodeID := fmt.Sprintf("ai-%05d", i)
			frag := fmt.Sprintf("^ai-%05d", i)
			due := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, i).Format("2006-01-02")
			refJSON := fmt.Sprintf(`{"notePath":%q,"fragment":%q,"nodeId":%q,"typeName":"ActionItem","kind":"EMBEDDED"}`, notePath, frag, nodeID)
			model.NotePaths = append(model.NotePaths, notePath)
			model.Nodes = append(model.Nodes, readmodel.NodeRow{
				NodeID: nodeID, NotePath: notePath, NodeRefJSON: refJSON, NodeKind: "EMBEDDED",
				TypeName: "ActionItem", Title: fmt.Sprintf("Item %05d", i), Fragment: frag, BlockID: fmt.Sprintf("ai-%05d", i), UpdatedAt: 1,
			})
			model.FieldValues = append(model.FieldValues,
				readmodel.FieldValueRow{NodeID: nodeID, NotePath: notePath, TypeName: "ActionItem", FieldName: "done", ValueKind: "bool", ValueBool: &openVal, UpdatedAt: 1},
				readmodel.FieldValueRow{NodeID: nodeID, NotePath: notePath, TypeName: "ActionItem", FieldName: "due", ValueKind: "date", ValueText: due, ValueNorm: due, ValueDate: &due, UpdatedAt: 1},
			)
		}
		require.NoError(t, capEnv.store.ReplaceOntologyNodeReadModel(context.Background(), model))

		capQ := `query CapFolder($folder: String!) {
  actionItem(
    filters: [
      { field: "done", op: eq, value: "false" }
      { field: "notePath", op: contains, value: $folder }
    ]
    sort: [{ field: "due", direction: asc }, { field: "notePath", direction: asc }]
    first: 5
  ) {
    title
    due
    notePath
  }
}`
		vars := map[string]any{"folder": "focus/"}
		baselineBytes, _ := executeJSONWithStore(t, capEnv, unnarrowedQueryStore{capEnv.store}, nil, capQ, vars)
		counter := &countingCandidateStore{Store: capEnv.store}
		gotBytes, gotRes := executeJSONWithStore(t, capEnv, counter, nil, capQ, vars)
		require.Empty(t, gotRes.Errors)
		require.JSONEq(t, string(baselineBytes), string(gotBytes))
		rows := gotRes.Data["actionItem"].([]any)
		require.Len(t, rows, 1)
		require.Equal(t, "Item 00003", rows[0].(map[string]any)["title"])
		cov := gotRes.Extensions["typedRoots"].(map[string]typedRootCoverage)["actionItem"]
		require.Equal(t, "unknown_candidate_bound", cov.Status)
		require.Nil(t, cov.HasMore)
		require.Nil(t, cov.NextOffset)
		require.Equal(t, 1, counter.candidateCalls)
		require.Equal(t, 1, counter.hydratedNodes)
	})
}

func TestExecute_OpenEffortsSelectiveInterfaceSortParity(t *testing.T) {
	columns := `{
  id: String! @field(source: "id")
  name: String!
  status: EffortStatus!
  createdAt: DateTime @field(source: "created-at")
}`
	schema := `enum EffortStatus { planned active complete }
interface Effort ` + columns + `
type EffortNote implements Effort @node(paths: ["efforts/*.md"]) ` + columns + `
type EffortWorkspace implements Effort @node(paths: ["workspaces/*.md"]) ` + columns

	notes := map[string]string{}
	for i := 0; i < 60; i++ {
		folder, typ := "efforts", "EffortNote"
		if i%4 == 0 {
			folder, typ = "workspaces", "EffortWorkspace"
		}
		status := "complete"
		if i >= 55 {
			status = []string{"active", "planned"}[i%2]
		}
		created := fmt.Sprintf("created-at: \"%s\"\n", time.Date(2026, 1, 1, 0, (60-i)/2, 0, 0, time.UTC).Format(time.RFC3339))
		if i == 56 {
			created = "" // missing createdAt must sort NULLS LAST
		}
		notes[fmt.Sprintf("%s/effort-%03d.md", folder, i)] = fmt.Sprintf(
			"---\ntype: %s\nid: EFF-%03d\nname: Effort %03d\nstatus: %s\n%s---\n# Effort %d\n",
			typ, i, i, status, created, i,
		)
	}
	env := newConfiguredQueryTestEnv(t, schema, notes, []string{"**/*.md"})

	q := `query OpenEfforts($offset: Int = 0) {
  effort(
    filters: [{ field: "status", op: in, values: ["planned", "active"] }]
    sort: [{ field: "createdAt", direction: asc }]
    first: 3
    offset: $offset
  ) {
    id
    status
    createdAt
    ... on NoteNode { path }
  }
}`
	_, page0 := executeJSONWithStore(t, env, env.store, nil, q, map[string]any{"offset": 0})
	require.Empty(t, page0.Errors)
	rows0 := page0.Data["effort"].([]any)
	require.Len(t, rows0, 3)
	cov0 := page0.Extensions["typedRoots"].(map[string]typedRootCoverage)["effort"]
	require.Equal(t, "capped", cov0.Status)
	require.NotNil(t, cov0.NextOffset)
	require.Equal(t, 3, *cov0.NextOffset)

	_, page1 := executeJSONWithStore(t, env, env.store, nil, q, map[string]any{"offset": 3})
	require.Empty(t, page1.Errors)
	rows1 := page1.Data["effort"].([]any)
	require.Len(t, rows1, 2)
	// EFF-056 (missing createdAt) must appear last.
	require.Equal(t, "EFF-056", rows1[1].(map[string]any)["id"])
	require.Nil(t, rows1[1].(map[string]any)["createdAt"])
	cov1 := page1.Extensions["typedRoots"].(map[string]typedRootCoverage)["effort"]
	require.Equal(t, "complete", cov1.Status)

	// Edit overlay promoting a completed effort to active must appear in sorted order.
	overlay := &ReadOverlay{
		SourceFormat: "markdown",
		UpdatedContentByPath: map[string]string{
			"efforts/effort-001.md": "---\ntype: EffortNote\nid: EFF-001\nname: Effort 001\nstatus: active\ncreated-at: \"2025-12-31T00:00:00Z\"\n---\n# Effort 1\n",
		},
		Status: "dirty",
	}
	_, overlayPage := executeJSONWithStore(t, env, env.store, overlay, q, map[string]any{"offset": 0})
	require.Empty(t, overlayPage.Errors)
	overlayRows := overlayPage.Data["effort"].([]any)
	require.Len(t, overlayRows, 3)
	require.Equal(t, "EFF-001", overlayRows[0].(map[string]any)["id"])
}
