package store

import (
	"context"
	"fmt"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
)

func TestOntologyNodesByTypePlan_SortSelectedTypes(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "sort.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	model := readmodel.NodeReadModel{}
	fixtures := []struct {
		id, typ, status string
		start           int64
		ranks           []int64
		null            bool
	}{
		{"a", "Wanted", "active", 10, []int64{2, 9}, false},
		{"b", "AlsoWanted", "active", 20, []int64{1, 5}, false},
		{"c", "Wanted", "active", 30, nil, false},
		{"d", "AlsoWanted", "active", 40, nil, true},
		{"e", "Wanted", "inactive", 50, []int64{2, 7}, false},
		{"f", "Other", "active", 60, []int64{-100, 100}, false},
	}
	model.NotePaths = []string{"shared.md"}
	for _, f := range fixtures {
		model.Nodes = append(model.Nodes, readmodel.NodeRow{NodeID: f.id, NotePath: "shared.md", NodeRefJSON: fmt.Sprintf(`{"NodeID":%q}`, f.id), NodeKind: "EMBEDDED", TypeName: f.typ, StartByte: f.start, EndByte: f.start + 5, Fragment: f.id, SourceLocator: "shared.md#^" + f.id, UpdatedAt: 1})
		model.FieldValues = append(model.FieldValues, readmodel.FieldValueRow{NodeID: f.id, NotePath: "shared.md", TypeName: f.typ, FieldName: "status", ValueKind: "string", ValueText: f.status, ValueNorm: f.status, UpdatedAt: 1})
		for i, rank := range f.ranks {
			rank := rank
			model.FieldValues = append(model.FieldValues, readmodel.FieldValueRow{NodeID: f.id, NotePath: "shared.md", TypeName: f.typ, FieldName: "rank", ValueKind: "int", ListOrdinal: i, ValueInt: &rank, UpdatedAt: 1})
		}
		if f.null {
			model.FieldValues = append(model.FieldValues, readmodel.FieldValueRow{NodeID: f.id, NotePath: "shared.md", TypeName: f.typ, FieldName: "rank", ValueKind: "int", UpdatedAt: 1})
		}
	}
	// Sorting historically aggregates every row for the field, regardless of its
	// denormalized type/kind. Candidate ownership comes from ontology_nodes.
	for i := range model.FieldValues {
		if model.FieldValues[i].NodeID == "a" && model.FieldValues[i].FieldName == "rank" {
			model.FieldValues[i].TypeName = "Legacy"
			model.FieldValues[i].ValueKind = "string"
		}
	}
	require.NoError(t, store.ReplaceOntologyNodeReadModel(ctx, model))
	cases := []struct {
		name                    string
		desc, nullsLast, active bool
		offset, limit           int
		want                    []string
	}{
		{"ascending minimum", false, true, false, 0, 10, []string{"b", "a", "e", "c", "d"}},
		{"descending maximum", true, true, false, 0, 10, []string{"a", "e", "b", "c", "d"}},
		{"ascending default null placement", false, false, false, 0, 10, []string{"c", "d", "b", "a", "e"}},
		{"descending default null placement", true, false, false, 0, 10, []string{"a", "e", "b", "c", "d"}},
		{"filtered offset", false, true, true, 1, 2, []string{"a", "c"}},
		{"descending offset", true, true, true, 1, 2, []string{"b", "c"}},
		{"negative offset", false, true, true, -1, 2, []string{"b", "a"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			plan := readmodel.NodeQueryPlan{TypeNames: []string{" Wanted ", "AlsoWanted", "Wanted", ""}, Sort: []readmodel.FieldSort{{FieldName: "rank", ValueKind: "int", Desc: tc.desc, NullsLast: tc.nullsLast}}, Limit: tc.limit, Offset: tc.offset}
			if tc.active {
				plan.Predicates = []readmodel.FieldPredicate{{FieldName: "status", Op: readmodel.FieldOpEq, Values: []readmodel.FieldValueRow{{ValueNorm: "active"}}}}
			}
			nodes, err := store.OntologyNodesByTypePlan(ctx, plan)
			require.NoError(t, err)
			ids := make([]string, len(nodes))
			for i, node := range nodes {
				ids[i] = node.NodeID
				require.Equal(t, "EMBEDDED", node.NodeKind)
				require.Equal(t, "shared.md#^"+node.NodeID, node.SourceLocator)
				require.Equal(t, fmt.Sprintf(`{"NodeID":%q}`, node.NodeID), node.NodeRefJSON)
			}
			require.Equal(t, tc.want, ids)
		})
	}
	nodes, err := store.OntologyNodesByTypePlan(ctx, readmodel.NodeQueryPlan{
		TypeNames: []string{"Wanted", "AlsoWanted"},
		Sort: []readmodel.FieldSort{
			{FieldName: "rank", ValueKind: "int", NullsLast: true},
			{FieldName: "status", ValueKind: "string", Desc: true},
		}, Limit: 10,
	})
	require.NoError(t, err)
	var ids []string
	for _, node := range nodes {
		ids = append(ids, node.NodeID)
	}
	require.Equal(t, []string{"b", "e", "a", "c", "d"}, ids)

}

func TestOntologyNodesByTypePlan_SortUsesSelectedNodeIndex(t *testing.T) {
	t.Parallel()

	store, err := Open(currentSchemaTestDBPath(t, "plan.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	for _, types := range [][]string{{"Wanted"}, {"Wanted", "AlsoWanted"}} {
		query, args, err := ontologyNodesByTypePlanSQL(readmodel.NodeQueryPlan{TypeNames: types, Sort: []readmodel.FieldSort{{FieldName: "rank", ValueKind: "int", NullsLast: true}}, Limit: 5})
		require.NoError(t, err)
		rows, err := store.db.QueryContext(context.Background(), "EXPLAIN QUERY PLAN "+query, args...)
		require.NoError(t, err)
		var details []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			require.NoError(t, rows.Scan(&id, &parent, &unused, &detail))
			details = append(details, detail)
		}
		require.NoError(t, rows.Err())
		require.NoError(t, rows.Close())
		plan := strings.Join(details, "\n")
		t.Log(plan)
		require.Contains(t, plan, "SEARCH ontology_nodes USING INDEX idx_ontology_nodes_type")
		require.Contains(t, plan, "SEARCH ontology_node_field_values USING INDEX idx_ontology_node_field_values_node (node_id=? AND field_name=?)")
		require.NotContains(t, plan, "SCAN ontology_node_field_values")
	}
}

// The updatedAt builtin orders by the note's indexed modification time before
// LIMIT, so a capped read returns the newest records; notes without a time
// come last in either direction.
func TestOntologyNodesByTypePlan_SortByUpdatedAtBeforeLimit(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "updated.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })
	model := readmodel.NodeReadModel{}
	mtimes := map[string]int64{"a.md": 300, "b.md": 100, "c.md": 0, "d.md": 500, "e.md": 400}
	for path := range mtimes {
		model.NotePaths = append(model.NotePaths, path)
		model.Nodes = append(model.Nodes, readmodel.NodeRow{NodeID: path, NotePath: path, NodeRefJSON: fmt.Sprintf(`{"NotePath":%q}`, path), NodeKind: "NOTE", TypeName: "Area", SourceLocator: path, UpdatedAt: 1})
	}
	require.NoError(t, store.ReplaceOntologyNodeReadModel(ctx, model))
	for path, mtime := range mtimes {
		if path == "c.md" {
			continue // never indexed: no metadata row
		}
		_, err := store.db.ExecContext(ctx, `INSERT INTO notes(path, mtime, indexed_at) VALUES (?, ?, 1)`, path, mtime)
		require.NoError(t, err)
	}
	read := func(desc bool, limit int) []string {
		nodes, err := store.OntologyNodesByTypePlan(ctx, readmodel.NodeQueryPlan{
			TypeNames: []string{"Area"},
			Sort:      []readmodel.FieldSort{{FieldName: "updatedAt", ValueKind: "builtin", Desc: desc}},
			Limit:     limit,
		})
		require.NoError(t, err)
		var paths []string
		for _, node := range nodes {
			paths = append(paths, node.NotePath)
		}
		return paths
	}
	require.Equal(t, []string{"d.md", "e.md"}, read(true, 2))
	require.Equal(t, []string{"d.md", "e.md", "a.md", "b.md", "c.md"}, read(true, 10))
	require.Equal(t, []string{"b.md", "a.md", "e.md", "d.md", "c.md"}, read(false, 10))
}

func TestOntologyNodesByTypePlan_SelectiveSortDrivesFromMatchingIDs(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "selective-sort.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })

	model := readmodel.NodeReadModel{}
	for i := 0; i < 40; i++ {
		typ := "EffortNote"
		folder := "efforts"
		if i%4 == 0 {
			typ = "EffortWorkspace"
			folder = "workspaces"
		}
		path := fmt.Sprintf("%s/effort-%03d.md", folder, i)
		id := fmt.Sprintf("effort-%03d", i)
		status := "complete"
		if i >= 35 {
			if i%2 == 0 {
				status = "active"
			} else {
				status = "planned"
			}
		}
		model.NotePaths = append(model.NotePaths, path)
		model.Nodes = append(model.Nodes, readmodel.NodeRow{
			NodeID: id, NotePath: path, NodeRefJSON: fmt.Sprintf(`{"notePath":%q}`, path),
			NodeKind: "NOTE", TypeName: typ, SourceLocator: path, UpdatedAt: 1,
		})
		model.FieldValues = append(model.FieldValues, readmodel.FieldValueRow{
			NodeID: id, NotePath: path, TypeName: typ, FieldName: "status",
			ValueKind: "string", ValueText: status, ValueNorm: status, UpdatedAt: 1,
		})
		// Leave effort-036 without createdAt to exercise NULLS LAST; give
		// effort-038 two values (multivalue MIN/MAX) and tie effort-035 & 037.
		if i == 36 {
			continue
		}
		dt := fmt.Sprintf("2026-01-%02dT00:00:00Z", 1+(i%20))
		if i == 35 || i == 37 {
			dt = "2026-01-02T00:00:00Z"
		}
		if i == 38 {
			early, late := "2026-01-01T00:00:00Z", "2026-01-19T00:00:00Z"
			model.FieldValues = append(model.FieldValues,
				readmodel.FieldValueRow{NodeID: id, NotePath: path, TypeName: typ, FieldName: "createdat", ValueKind: "datetime", ValueText: late, ValueNorm: late, ValueDateTime: &late, ListOrdinal: 0, UpdatedAt: 1},
				readmodel.FieldValueRow{NodeID: id, NotePath: path, TypeName: typ, FieldName: "createdat", ValueKind: "datetime", ValueText: early, ValueNorm: early, ValueDateTime: &early, ListOrdinal: 1, UpdatedAt: 1},
			)
			continue
		}
		model.FieldValues = append(model.FieldValues, readmodel.FieldValueRow{
			NodeID: id, NotePath: path, TypeName: typ, FieldName: "createdat",
			ValueKind: "datetime", ValueText: dt, ValueNorm: dt, ValueDateTime: &dt, UpdatedAt: 1,
		})
	}
	require.NoError(t, store.ReplaceOntologyNodeReadModel(ctx, model))

	plan := readmodel.NodeQueryPlan{
		TypeNames: []string{"EffortNote", "EffortWorkspace"},
		Predicates: []readmodel.FieldPredicate{{
			FieldName: "status",
			Op:        readmodel.FieldOpIn,
			Values:    []readmodel.FieldValueRow{{ValueNorm: "planned"}, {ValueNorm: "active"}},
		}},
		Sort:  []readmodel.FieldSort{{FieldName: "createdAt", ValueKind: "datetime", NullsLast: true}},
		Limit: 10,
	}

	query, args, err := ontologyNodesByTypePlanSQL(plan)
	require.NoError(t, err)
	explain := explainQueryPlan(t, store, query, args)
	t.Log(explain)
	require.Contains(t, explain, "idx_ontology_node_field_values_norm")
	require.Contains(t, explain, "SEARCH ontology_nodes USING INDEX sqlite_autoindex_ontology_nodes_1 (node_id=?)")
	require.Contains(t, explain, "SEARCH ontology_node_field_values USING INDEX idx_ontology_node_field_values_node (node_id=? AND field_name=?)")
	require.NotContains(t, explain, "MATERIALIZE sort_f0")

	rows, err := store.OntologyNodesByTypePlan(ctx, plan)
	require.NoError(t, err)
	// effort-038 (min 01-01), tie effort-035 & effort-037 (01-02, path order),
	// effort-039 (01-20), effort-036 (null last).
	require.Equal(t, []string{"effort-038", "effort-035", "effort-037", "effort-039", "effort-036"}, nodeIDs(rows))

	// Descending uses MAX for multivalue effort-038 (01-19) and keeps null last.
	plan.Sort[0].Desc = true
	rowsDesc, err := store.OntologyNodesByTypePlan(ctx, plan)
	require.NoError(t, err)
	require.Equal(t, []string{"effort-039", "effort-038", "effort-035", "effort-037", "effort-036"}, nodeIDs(rowsDesc))
}

func TestOntologyNodesByTypePlan_MultiPredicateAndExactPathDriving(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "multi-pred.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })

	model := readmodel.NodeReadModel{}
	for i := 0; i < 6; i++ {
		path := fmt.Sprintf("notes/n-%02d.md", i)
		id := fmt.Sprintf("n-%02d", i)
		rank := int64(6 - i)
		model.NotePaths = append(model.NotePaths, path)
		model.Nodes = append(model.Nodes, readmodel.NodeRow{
			NodeID: id, NotePath: path, NodeRefJSON: fmt.Sprintf(`{"notePath":%q}`, path),
			NodeKind: "NOTE", TypeName: "Task", SourceLocator: path, UpdatedAt: 1,
		})
		// Multivalue tags on n-02 to verify INTERSECT deduplicates.
		if i == 2 {
			model.FieldValues = append(model.FieldValues,
				readmodel.FieldValueRow{NodeID: id, NotePath: path, TypeName: "Task", FieldName: "tag", ValueKind: "string", ValueText: "ops", ValueNorm: "ops", ListOrdinal: 0, UpdatedAt: 1},
				readmodel.FieldValueRow{NodeID: id, NotePath: path, TypeName: "Task", FieldName: "tag", ValueKind: "string", ValueText: "sec", ValueNorm: "sec", ListOrdinal: 1, UpdatedAt: 1},
			)
		} else if i%2 == 0 {
			model.FieldValues = append(model.FieldValues, readmodel.FieldValueRow{
				NodeID: id, NotePath: path, TypeName: "Task", FieldName: "tag", ValueKind: "string", ValueText: "ops", ValueNorm: "ops", UpdatedAt: 1,
			})
		}
		model.FieldValues = append(model.FieldValues, readmodel.FieldValueRow{
			NodeID: id, NotePath: path, TypeName: "Task", FieldName: "rank", ValueKind: "int", ValueInt: &rank, UpdatedAt: 1,
		})
		if i != 4 {
			model.FieldValues = append(model.FieldValues, readmodel.FieldValueRow{
				NodeID: id, NotePath: path, TypeName: "Task", FieldName: "owner", ValueKind: "string", ValueText: "alice", ValueNorm: "alice", UpdatedAt: 1,
			})
		}
	}
	require.NoError(t, store.ReplaceOntologyNodeReadModel(ctx, model))

	// Multiple non-exists predicates + trailing exists predicate.
	minRank := int64(2)
	plan := readmodel.NodeQueryPlan{
		TypeNames: []string{"Task"},
		Predicates: []readmodel.FieldPredicate{
			{FieldName: "tag", Op: readmodel.FieldOpIn, Values: []readmodel.FieldValueRow{{ValueNorm: "ops"}, {ValueNorm: "sec"}}},
			{FieldName: "rank", Op: readmodel.FieldOpGTE, Values: []readmodel.FieldValueRow{{ValueInt: &minRank}}},
			{FieldName: "owner", Op: readmodel.FieldOpExists},
		},
		Sort:  []readmodel.FieldSort{{FieldName: "rank", ValueKind: "int", NullsLast: true}},
		Limit: 10,
	}
	rows, err := store.OntologyNodesByTypePlan(ctx, plan)
	require.NoError(t, err)
	// n-00 (rank 6, ops, owner), n-02 (rank 4, ops+sec, owner); n-04 lacks owner.
	require.Equal(t, []string{"n-02", "n-00"}, nodeIDs(rows))

	// Exact notePath predicate drives from idx_ontology_nodes_note_path.
	exactPlan := readmodel.NodeQueryPlan{
		TypeNames: []string{"Task"},
		Predicates: []readmodel.FieldPredicate{
			{FieldName: "notePath", Op: readmodel.FieldOpEq, Values: []readmodel.FieldValueRow{{ValueNorm: "notes/n-02.md"}}},
			{FieldName: "owner", Op: readmodel.FieldOpEq, Values: []readmodel.FieldValueRow{{ValueNorm: "alice"}}},
		},
		Sort:  []readmodel.FieldSort{{FieldName: "rank", ValueKind: "int", NullsLast: true}},
		Limit: 10,
	}
	query, args, err := ontologyNodesByTypePlanSQL(exactPlan)
	require.NoError(t, err)
	explain := explainQueryPlan(t, store, query, args)
	require.Contains(t, explain, "idx_ontology_nodes_note_path")
	exactRows, err := store.OntologyNodesByTypePlan(ctx, exactPlan)
	require.NoError(t, err)
	require.Equal(t, []string{"n-02"}, nodeIDs(exactRows))
}

func TestOntologyNodesByTypePlanCandidates_NarrowingAndCapSemantics(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "candidates.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })

	openBool := false
	closedBool := true
	items := []struct {
		id, path, frag, due string
		open                bool
		multiTags           []string
	}{
		{"a", "archive/01.md", "record:v1:aaa", "2026-01-01", true, []string{"t1", "t2", "t3"}},
		{"b", "Current/Focus/02.md", "record:v1:bbb", "2026-01-02", true, []string{"t1", "t2"}},
		{"c", "archive/100%_done/03.md", "record:v1:ccc", "2026-01-03", true, []string{"t1"}},
		{"d", "archive/1000Xdone/04.md", "record:v1:ddd", "2026-01-04", true, []string{"t1"}},
		{"e", "docs/Ärger/05.md", "record:v1:eee", "2026-01-05", true, []string{"t1"}},
		{"f", "docs/\u212Aey/06.md", "record:v1:fff", "2026-01-06", true, []string{"t1"}},
		{"g", "Current/Focus/07.md", "record:v1:ggg", "2026-01-07", true, []string{"t1"}},
		{"h", "Current/Focus/08.md", "record:v1:hhh", "2026-01-01", false, []string{"t1"}},
	}
	model := readmodel.NodeReadModel{}
	for i, it := range items {
		done := closedBool
		if it.open {
			done = openBool
		}
		due := it.due
		model.NotePaths = append(model.NotePaths, it.path)
		model.Nodes = append(model.Nodes, readmodel.NodeRow{
			NodeID: it.id, NotePath: it.path, NodeRefJSON: fmt.Sprintf(`{"notePath":%q,"fragment":%q}`, it.path, it.frag),
			NodeKind: "EMBEDDED", TypeName: "Item", Fragment: it.frag, StartByte: int64(i * 10), EndByte: int64(i*10 + 5), UpdatedAt: 1,
		})
		model.FieldValues = append(model.FieldValues,
			readmodel.FieldValueRow{NodeID: it.id, NotePath: it.path, TypeName: "Item", FieldName: "done", ValueKind: "bool", ValueBool: &done, UpdatedAt: 1},
			readmodel.FieldValueRow{NodeID: it.id, NotePath: it.path, TypeName: "Item", FieldName: "due", ValueKind: "date", ValueText: due, ValueNorm: due, ValueDate: &due, UpdatedAt: 1},
		)
		for ord, tag := range it.multiTags {
			model.FieldValues = append(model.FieldValues, readmodel.FieldValueRow{
				NodeID: it.id, NotePath: it.path, TypeName: "Item", FieldName: "tag",
				ValueKind: "string", ValueText: tag, ValueNorm: tag, ListOrdinal: ord, UpdatedAt: 1,
			})
		}
	}
	require.NoError(t, store.ReplaceOntologyNodeReadModel(ctx, model))

	t.Run("unsaturated notePath contains admits non-ASCII and treats percent underscore literally", func(t *testing.T) {
		plan := readmodel.NodeQueryPlan{
			TypeNames:  []string{"Item"},
			Predicates: []readmodel.FieldPredicate{{FieldName: "done", Op: readmodel.FieldOpEq, Values: []readmodel.FieldValueRow{{ValueBool: &openBool}}}},
			Sort:       []readmodel.FieldSort{{FieldName: "due", ValueKind: "date", NullsLast: true}},
			Limit:      20,
		}
		res, err := store.OntologyNodesByTypePlanCandidates(ctx, plan, readmodel.NodeCandidateNarrowing{
			NotePathContains: []string{"focus/"},
		})
		require.NoError(t, err)
		require.False(t, res.Saturated)
		// ASCII matches b & g; non-ASCII e (Ärger) & f (Key) are admitted conservatively.
		require.Equal(t, []string{"b", "e", "f", "g"}, nodeIDs(res.Rows))

		// Wildcard characters % and _ must match literally (c matches, d does not).
		wildRes, err := store.OntologyNodesByTypePlanCandidates(ctx, plan, readmodel.NodeCandidateNarrowing{
			NotePathContains: []string{"100%_done/"},
		})
		require.NoError(t, err)
		require.False(t, wildRes.Saturated)
		require.Equal(t, []string{"c", "e", "f"}, nodeIDs(wildRes.Rows))
	})

	t.Run("saturated window preserves exact top-Limit boundary and Saturated flag", func(t *testing.T) {
		// 7 open items ordered by due: a(01), b(02), c(03), d(04), e(05), f(06), g(07).
		// With Limit=5, window is {a, b, c, d, e}; g (at rank 7) MUST NOT appear!
		plan := readmodel.NodeQueryPlan{
			TypeNames:  []string{"Item"},
			Predicates: []readmodel.FieldPredicate{{FieldName: "done", Op: readmodel.FieldOpEq, Values: []readmodel.FieldValueRow{{ValueBool: &openBool}}}},
			Sort:       []readmodel.FieldSort{{FieldName: "due", ValueKind: "date", NullsLast: true}},
			Limit:      5,
		}
		res, err := store.OntologyNodesByTypePlanCandidates(ctx, plan, readmodel.NodeCandidateNarrowing{
			NotePathContains: []string{"focus/"},
		})
		require.NoError(t, err)
		require.True(t, res.Saturated)
		// Only b (ASCII match) and e (non-ASCII conservative admit) fall inside top-5.
		require.Equal(t, []string{"b", "e"}, nodeIDs(res.Rows))

		// Fragment narrowing on saturated base plan (no predicates, default path order):
		// Path order of all 8 rows: Current/Focus/02(b), Current/Focus/07(g), Current/Focus/08(h), archive/01(a), archive/100%_done/03(c), archive/1000Xdone/04(d), docs/Ärger/05(e), docs/Key/06(f).
		fragPlan := readmodel.NodeQueryPlan{TypeNames: []string{"Item"}, Limit: 4}
		inWindow, err := store.OntologyNodesByTypePlanCandidates(ctx, fragPlan, readmodel.NodeCandidateNarrowing{
			Fragments: []string{"record:v1:aaa"},
		})
		require.NoError(t, err)
		require.True(t, inWindow.Saturated)
		require.Equal(t, []string{"a"}, nodeIDs(inWindow.Rows))

		beyondWindow, err := store.OntologyNodesByTypePlanCandidates(ctx, fragPlan, readmodel.NodeCandidateNarrowing{
			Fragments: []string{"record:v1:ccc"},
		})
		require.NoError(t, err)
		require.True(t, beyondWindow.Saturated)
		require.Empty(t, beyondWindow.Rows)
	})

	t.Run("multivalue field rows above Limit do not falsely report Saturated", func(t *testing.T) {
		// tag IN (t1, t2, t3) matches 3 rows on 'a' + 2 rows on 'b' + 1 on c..h = 11 index rows,
		// while distinct matching nodes for tag IN (t2, t3) is only 2 nodes (a, b) with 3 index rows!
		// With Limit=3: index rows == 3 (upper bound triggers), distinct nodes == 2 < 3 -> Saturated MUST be false.
		plan := readmodel.NodeQueryPlan{
			TypeNames: []string{"Item"},
			Predicates: []readmodel.FieldPredicate{{
				FieldName: "tag",
				Op:        readmodel.FieldOpIn,
				Values:    []readmodel.FieldValueRow{{ValueNorm: "t2"}, {ValueNorm: "t3"}},
			}},
			Limit: 3,
		}
		res, err := store.OntologyNodesByTypePlanCandidates(ctx, plan, readmodel.NodeCandidateNarrowing{
			NotePathContains: []string{"focus/"},
		})
		require.NoError(t, err)
		require.False(t, res.Saturated)
		require.Equal(t, []string{"b"}, nodeIDs(res.Rows))
	})

	t.Run("offset preserves base window semantics and invalid limit errors", func(t *testing.T) {
		plan := readmodel.NodeQueryPlan{
			TypeNames:  []string{"Item"},
			Predicates: []readmodel.FieldPredicate{{FieldName: "done", Op: readmodel.FieldOpEq, Values: []readmodel.FieldValueRow{{ValueBool: &openBool}}}},
			Sort:       []readmodel.FieldSort{{FieldName: "due", ValueKind: "date", NullsLast: true}},
			Limit:      4,
			Offset:     2, // base window is c(03), d(04), e(05), f(06); b(02) skipped, g(07) excluded
		}
		res, err := store.OntologyNodesByTypePlanCandidates(ctx, plan, readmodel.NodeCandidateNarrowing{
			NotePathContains: []string{"focus/"},
		})
		require.NoError(t, err)
		require.True(t, res.Saturated)
		require.Equal(t, []string{"e", "f"}, nodeIDs(res.Rows))

		_, err = store.OntologyNodesByTypePlanCandidates(ctx, readmodel.NodeQueryPlan{TypeNames: []string{"Item"}, Limit: 0}, readmodel.NodeCandidateNarrowing{Fragments: []string{"record:v1:aaa"}})
		require.Error(t, err)
	})
}

func TestOntologyNodesByTypePlan_SortStringPresenceAndContainers(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "sort-presence.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, store.Close()) })

	model := readmodel.NodeReadModel{NotePaths: []string{"data/services.yaml"}}
	nodes := []struct {
		id    string
		start int64
		rows  []readmodel.FieldValueRow
	}{
		{"pay", 10, []readmodel.FieldValueRow{{ValueKind: "string", ValueText: "Pay", ValueNorm: "pay", SourcePresence: "value", SourceValueKind: "string"}}},
		{"emoji", 20, []readmodel.FieldValueRow{{ValueKind: "string", ValueText: "🎉 done", ValueNorm: "🎉 done", SourcePresence: "value", SourceValueKind: "string"}}},
		{"empty", 30, []readmodel.FieldValueRow{{ValueKind: "string", ValueText: "", ValueNorm: "", SourcePresence: "value", SourceValueKind: "string"}}},
		{"yaml_null", 40, []readmodel.FieldValueRow{{ValueKind: "null", ValueText: "", ValueNorm: "", SourcePresence: "null", SourceValueKind: "null"}}},
		{"object", 50, []readmodel.FieldValueRow{{ValueKind: "object", ValueText: "", ValueNorm: "", SourcePresence: "value", SourceValueKind: "object"}}},
		{"empty_array", 60, []readmodel.FieldValueRow{{ValueKind: "array", ValueText: "", ValueNorm: "", SourcePresence: "value", SourceValueKind: "array"}}},
		{"md_presence_only", 70, []readmodel.FieldValueRow{{ValueKind: "string", ValueText: "", ValueNorm: "", SourcePresence: "", SourceValueKind: ""}}},
		{"missing", 80, nil},
	}
	for _, n := range nodes {
		model.Nodes = append(model.Nodes, readmodel.NodeRow{
			NodeID: n.id, NotePath: "data/services.yaml", NodeRefJSON: fmt.Sprintf(`{"NodeID":%q}`, n.id),
			NodeKind: "EMBEDDED", TypeName: "Service", StartByte: n.start, EndByte: n.start + 5,
			Fragment: n.id, SourceLocator: "data/services.yaml#" + n.id, UpdatedAt: 1,
		})
		for i, row := range n.rows {
			row.NodeID = n.id
			row.NotePath = "data/services.yaml"
			row.TypeName = "Service"
			row.FieldName = "name"
			row.ListOrdinal = i
			row.UpdatedAt = 1
			model.FieldValues = append(model.FieldValues, row)
		}
	}
	require.NoError(t, store.ReplaceOntologyNodeReadModel(ctx, model))

	for _, tc := range []struct {
		name            string
		desc, nullsLast bool
		want            []string
	}{
		{"asc nulls last", false, true, []string{"empty", "pay", "emoji", "yaml_null", "object", "empty_array", "md_presence_only", "missing"}},
		{"desc nulls last", true, true, []string{"emoji", "pay", "empty", "yaml_null", "object", "empty_array", "md_presence_only", "missing"}},
		{"asc nulls first", false, false, []string{"yaml_null", "object", "empty_array", "md_presence_only", "missing", "empty", "pay", "emoji"}},
		{"desc default", true, false, []string{"emoji", "pay", "empty", "yaml_null", "object", "empty_array", "md_presence_only", "missing"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := store.OntologyNodesByTypePlan(ctx, readmodel.NodeQueryPlan{
				TypeNames: []string{"Service"},
				Sort:      []readmodel.FieldSort{{FieldName: "name", ValueKind: "string", Desc: tc.desc, NullsLast: tc.nullsLast}},
				Limit:     20,
			})
			require.NoError(t, err)
			require.Equal(t, tc.want, nodeIDs(got))
		})
	}

	// Verify string sort keeps the node_id/field_name index seek with no table scan.
	query, args, err := ontologyNodesByTypePlanSQL(readmodel.NodeQueryPlan{
		TypeNames: []string{"Service"},
		Sort:      []readmodel.FieldSort{{FieldName: "name", ValueKind: "string", NullsLast: true}},
		Limit:     10,
	})
	require.NoError(t, err)
	rows, err := store.db.QueryContext(ctx, "EXPLAIN QUERY PLAN "+query, args...)
	require.NoError(t, err)
	var details []string
	for rows.Next() {
		var id, parent, unused int
		var detail string
		require.NoError(t, rows.Scan(&id, &parent, &unused, &detail))
		details = append(details, detail)
	}
	require.NoError(t, rows.Err())
	require.NoError(t, rows.Close())
	plan := strings.Join(details, "\n")
	require.Contains(t, plan, "SEARCH ontology_node_field_values USING INDEX idx_ontology_node_field_values_node (node_id=? AND field_name=?)")
	require.NotContains(t, plan, "SCAN ontology_node_field_values")
}

func nodeIDs(rows []readmodel.NodeRow) []string {
	out := make([]string, len(rows))
	for i, row := range rows {
		out[i] = row.NodeID
	}
	return out
}
