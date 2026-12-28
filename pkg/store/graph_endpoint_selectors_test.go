package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	"github.com/stretchr/testify/require"
)

func TestGraphOntologyEndpointSelectors_DifferentialEdgeCases(t *testing.T) {
	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "graph-endpoint-selectors-edge-cases.db"))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	seedRows := []readmodel.NodeRow{
		// Path with literal '#' and nested embedded nodes.
		{
			NodeID:        "hash-sharp-note",
			NotePath:      "notes/c#.md",
			NodeRefJSON:   `{"notePath":"notes/c#.md","kind":"NOTE","typeName":"KnowledgeNote"}`,
			NodeKind:      "NOTE",
			TypeName:      "KnowledgeNote",
			SourceLocator: "notes/c#.md",
			UpdatedAt:     1,
		},
		{
			NodeID:                "hash-sharp-item",
			NotePath:              "notes/c#.md",
			NodeRefJSON:           `{"notePath":"notes/c#.md","fragment":"^item-1","nodeId":"notes/c#.md#^item-1","kind":"EMBEDDED","typeName":"ActionItem"}`,
			NodeKind:              "EMBEDDED",
			TypeName:              "ActionItem",
			ParentNodeID:          "hash-sharp-note",
			ParentTypeName:        "KnowledgeNote",
			Title:                 "Sharp item",
			SourceLocator:         "notes/c#.md#^item-1",
			Fragment:              "^item-1",
			BlockID:               "item-1",
			StructuralFingerprint: "fp-sharp-1",
			UpdatedAt:             1,
		},
		{
			NodeID:         "hash-sharp-sub",
			NotePath:       "notes/c#.md",
			NodeRefJSON:    `{"notePath":"notes/c#.md","fragment":"sub#part","nodeId":"other-ref-id","kind":"EMBEDDED","typeName":"Decision"}`,
			NodeKind:       "EMBEDDED",
			TypeName:       "Decision",
			ParentNodeID:   "hash-sharp-item",
			ParentTypeName: "ActionItem",
			Title:          "Sub part with hash",
			SourceLocator:  "notes/c#.md#sub#part",
			Fragment:       "sub#part",
			UpdatedAt:      1,
		},
		// Decoy: source_locator equals selector's NodeID, but node_ref_json has a different nodeId.
		{
			NodeID:        "hash-sharp-decoy",
			NotePath:      "notes/c#.md",
			NodeRefJSON:   `{"notePath":"notes/c#.md","fragment":"^decoy","nodeId":"unrelated-decoy-id","kind":"EMBEDDED","typeName":"ActionItem"}`,
			NodeKind:      "EMBEDDED",
			TypeName:      "ActionItem",
			SourceLocator: "notes/c#.md#^decoy",
			Fragment:      "^decoy",
			BlockID:       "decoy",
			UpdatedAt:     1,
		},
		// Path with SQL LIKE metacharacters '%' and '_', plus wildcard-trap siblings.
		{
			NodeID:        "hash-like-exact",
			NotePath:      "notes/100%_done.md",
			NodeRefJSON:   `{"notePath":"notes/100%_done.md","fragment":"^a_1","nodeId":"notes/100%_done.md#^a_1","kind":"EMBEDDED","typeName":"ActionItem"}`,
			NodeKind:      "EMBEDDED",
			TypeName:      "ActionItem",
			SourceLocator: "notes/100%_done.md#^a_1",
			Fragment:      "^a_1",
			BlockID:       "a_1",
			UpdatedAt:     1,
		},
		{
			NodeID:        "hash-like-trap-underscore",
			NotePath:      "notes/100%_done.md",
			NodeRefJSON:   `{"notePath":"notes/100%_done.md","fragment":"^aX1","nodeId":"notes/100%Xdone.md#^aX1","kind":"EMBEDDED","typeName":"ActionItem"}`,
			NodeKind:      "EMBEDDED",
			TypeName:      "ActionItem",
			SourceLocator: "notes/100%_done.md#^aX1",
			Fragment:      "^aX1",
			BlockID:       "aX1",
			UpdatedAt:     1,
		},
		{
			NodeID:        "hash-like-trap-percent",
			NotePath:      "notes/100%_done.md",
			NodeRefJSON:   `{"notePath":"notes/100%_done.md","fragment":"^a_other","nodeId":"notes/100foo_done.md#^a_1","kind":"EMBEDDED","typeName":"ActionItem"}`,
			NodeKind:      "EMBEDDED",
			TypeName:      "ActionItem",
			SourceLocator: "notes/100%_done.md#^a_other",
			Fragment:      "^a_other",
			BlockID:       "a_other",
			UpdatedAt:     1,
		},
		// JSON edge cases: escaped HTML chars, whitespace, corrupt JSON, non-string nodeId.
		{
			NodeID:        "hash-json-escaped",
			NotePath:      "notes/json.md",
			NodeRefJSON:   `{"notePath":"notes/json.md", "nodeId": "a\u0026b\u003cc"}`,
			NodeKind:      "EMBEDDED",
			TypeName:      "Decision",
			SourceLocator: "notes/json.md#esc",
			Fragment:      "esc",
			UpdatedAt:     1,
		},
		{
			NodeID:        "hash-json-nonstring",
			NotePath:      "notes/json.md",
			NodeRefJSON:   `{"notePath":"notes/json.md","nodeId":123}`,
			NodeKind:      "EMBEDDED",
			TypeName:      "Decision",
			SourceLocator: "notes/json.md#num",
			Fragment:      "num",
			UpdatedAt:     1,
		},
		{
			NodeID:        "hash-json-corrupt",
			NotePath:      "notes/json.md",
			NodeRefJSON:   `corrupt "nodeId":"broken"`,
			NodeKind:      "EMBEDDED",
			TypeName:      "Decision",
			SourceLocator: "notes/json.md#corrupt",
			Fragment:      "corrupt",
			UpdatedAt:     1,
		},
		// Mismatched path/ID cross-contamination fixtures.
		{
			NodeID:        "id-on-b",
			NotePath:      "notes/b.md",
			NodeRefJSON:   `{"notePath":"notes/b.md","nodeId":"notes/b.md#^id-on-b","kind":"EMBEDDED"}`,
			NodeKind:      "EMBEDDED",
			TypeName:      "ActionItem",
			SourceLocator: "notes/b.md#^id-on-b",
			Fragment:      "^id-on-b",
			BlockID:       "id-on-b",
			UpdatedAt:     1,
		},
		{
			NodeID:        "other-on-b",
			NotePath:      "notes/b.md",
			NodeRefJSON:   `{"notePath":"notes/b.md","nodeId":"other-on-b","kind":"EMBEDDED"}`,
			NodeKind:      "EMBEDDED",
			TypeName:      "ActionItem",
			SourceLocator: "notes/b.md#^other-on-b",
			Fragment:      "^other-on-b",
			BlockID:       "other-on-b",
			UpdatedAt:     1,
		},
		// Ambiguous selector on one note: 3 distinct rows matching "dup" via different columns.
		{
			NodeID:        "hash-ambig-1",
			NotePath:      "notes/ambig.md",
			NodeRefJSON:   `{"notePath":"notes/ambig.md","fragment":"^dup","nodeId":"other-1","kind":"EMBEDDED"}`,
			NodeKind:      "EMBEDDED",
			TypeName:      "ActionItem",
			SourceLocator: "notes/ambig.md#^dup",
			Fragment:      "^dup",
			BlockID:       "dup",
			UpdatedAt:     1,
		},
		{
			NodeID:        "dup",
			NotePath:      "notes/ambig.md",
			NodeRefJSON:   `{"notePath":"notes/ambig.md","nodeId":"other-2","kind":"EMBEDDED"}`,
			NodeKind:      "EMBEDDED",
			TypeName:      "ActionItem",
			SourceLocator: "notes/ambig.md#other-2",
			Fragment:      "other-2",
			UpdatedAt:     1,
		},
		{
			NodeID:        "hash-ambig-3-json-only",
			NotePath:      "notes/ambig.md",
			NodeRefJSON:   `{"notePath":"notes/ambig.md","nodeId":"dup","kind":"SECTION"}`,
			NodeKind:      "SECTION",
			TypeName:      "Section",
			SourceLocator: "notes/ambig.md#other-3",
			Fragment:      "other-3",
			UpdatedAt:     1,
		},
		// Nested YAML RECORD rows (keyed + positional child).
		{
			NodeID:                "hash-rec-parent",
			NotePath:              "model/items.yaml",
			NodeRefJSON:           `{"notePath":"model/items.yaml","fragment":"record:v1:parent","nodeId":"record-v1-parent","kind":"EMBEDDED","typeName":"Group"}`,
			NodeKind:              "EMBEDDED",
			TypeName:              "Group",
			Title:                 "Parent Group",
			SourceLocator:         "model/items.yaml#record:v1:parent",
			Fragment:              "record:v1:parent",
			StructuralFingerprint: "parent",
			RecordJSON:            `{"logicalKey":"parent"}`,
			UpdatedAt:             1,
		},
		{
			NodeID:                "hash-rec-child",
			NotePath:              "model/items.yaml",
			NodeRefJSON:           `{"notePath":"model/items.yaml","fragment":"record-pos:v1:abc:child1","nodeId":"record-pos-v1-child1","parentId":"record-v1-parent","kind":"EMBEDDED","typeName":"Item"}`,
			NodeKind:              "EMBEDDED",
			TypeName:              "Item",
			ParentNodeID:          "hash-rec-parent",
			ParentTypeName:        "Group",
			Title:                 "Nested Positional Child",
			SourceLocator:         "model/items.yaml#record-pos:v1:abc:child1",
			Fragment:              "record-pos:v1:abc:child1",
			StructuralFingerprint: "child-fp",
			RecordJSON:            `{"logicalKey":"1.1","positional":true}`,
			UpdatedAt:             1,
		},
	}

	paths := []string{"notes/c#.md", "notes/100%_done.md", "notes/json.md", "notes/b.md", "notes/ambig.md", "model/items.yaml"}
	require.NoError(t, store.ReplaceOntologyNodes(ctx, paths, seedRows))

	cases := []struct {
		name      string
		selectors []readmodel.GraphEndpointSelector
		limit     int
		wantIDs   []string
	}{
		{
			name:      "path with literal hash and full locator nodeId",
			selectors: []readmodel.GraphEndpointSelector{{Path: "notes/c#.md", NodeID: "notes/c#.md#^item-1"}},
			wantIDs:   []string{"hash-sharp-item"},
		},
		{
			name:      "path with literal hash and fragment containing hash",
			selectors: []readmodel.GraphEndpointSelector{{Path: "notes/c#.md", NodeID: "sub#part"}},
			wantIDs:   []string{"hash-sharp-sub"},
		},
		{
			name:      "decoy source_locator without matching node_ref_json nodeId does not false-match",
			selectors: []readmodel.GraphEndpointSelector{{Path: "notes/c#.md", NodeID: "notes/c#.md#^decoy"}},
			wantIDs:   nil,
		},
		{
			name:      "path with literal percent and underscore rejects SQL LIKE wildcard traps",
			selectors: []readmodel.GraphEndpointSelector{{Path: "notes/100%_done.md", NodeID: "notes/100%_done.md#^a_1"}},
			wantIDs:   []string{"hash-like-exact"},
		},
		{
			name:      "unscoped selector with LIKE metacharacters rejects wildcard traps",
			selectors: []readmodel.GraphEndpointSelector{{NodeID: "notes/100%_done.md#^a_1"}},
			wantIDs:   []string{"hash-like-exact"},
		},
		{
			name:      "JSON escaped nodeId and whitespace match while corrupt and non-string stay safe",
			selectors: []readmodel.GraphEndpointSelector{{Path: "notes/json.md", NodeID: "a&b<c"}, {Path: "notes/json.md", NodeID: "123"}, {Path: "notes/json.md", NodeID: "broken"}},
			wantIDs:   []string{"hash-json-escaped"},
		},
		{
			name: "mismatched path and nodeId never leak across paths in same batch",
			selectors: []readmodel.GraphEndpointSelector{
				{Path: "notes/a.md", NodeID: "id-on-b"},
				{Path: "notes/a.md", NodeID: "notes/b.md#^id-on-b"},
				{Path: "notes/b.md", NodeID: "other-on-b"},
			},
			wantIDs: []string{"other-on-b"},
		},
		{
			name: "duplicate and overlapping selectors deduplicate and preserve all ambiguous rows",
			selectors: []readmodel.GraphEndpointSelector{
				{Path: "notes/ambig.md", NodeID: "dup"},
				{Path: "notes/ambig.md", NodeID: "dup"},
				{Path: "notes/ambig.md", NodeID: "^dup"},
			},
			wantIDs: []string{"dup", "hash-ambig-1", "hash-ambig-3-json-only"},
		},
		{
			name:      "ambiguous selector respects order and limit",
			selectors: []readmodel.GraphEndpointSelector{{Path: "notes/ambig.md", NodeID: "dup"}},
			limit:     2,
			wantIDs:   []string{"dup", "hash-ambig-1"},
		},
		{
			name: "multiple simple selectors on same path promote map matcher cleanly",
			selectors: []readmodel.GraphEndpointSelector{
				{Path: "model/items.yaml", NodeID: "record-v1-parent"},
				{Path: "model/items.yaml", NodeID: "record-pos-v1-child1"},
				{Path: "model/items.yaml", NodeID: "missing-record"},
			},
			wantIDs: []string{"hash-rec-child", "hash-rec-parent"},
		},
		{
			name:      "kind and structural and fragment filters apply conjunctively",
			selectors: []readmodel.GraphEndpointSelector{{Path: "notes/c#.md", NodeID: "item-1", Kind: "EMBEDDED", Fragment: "#^item-1", Structural: "fp-sharp-1"}},
			wantIDs:   []string{"hash-sharp-item"},
		},
		{
			name:      "kind mismatch excludes row",
			selectors: []readmodel.GraphEndpointSelector{{Path: "notes/c#.md", NodeID: "item-1", Kind: "SECTION"}},
			wantIDs:   nil,
		},
		{
			name:      "path-only selector returns every row on path",
			selectors: []readmodel.GraphEndpointSelector{{Path: "notes/b.md"}},
			wantIDs:   []string{"id-on-b", "other-on-b"},
		},
		{
			name:      "lone hash fragment ignored and blank selector skipped",
			selectors: []readmodel.GraphEndpointSelector{{Fragment: "#"}, {Path: "  "}, {Path: "notes/b.md", Fragment: "#"}},
			wantIDs:   []string{"id-on-b", "other-on-b"},
		},
		{
			name:      "lone caret nodeId preserves empty block_id match semantics",
			selectors: []readmodel.GraphEndpointSelector{{Path: "notes/c#.md", NodeID: "^"}},
			wantIDs:   []string{"hash-sharp-sub", "hash-sharp-note"},
		},
		{
			name: "mixed scoped and unscoped selectors merge deduplicate sort and limit",
			selectors: []readmodel.GraphEndpointSelector{
				{Path: "notes/c#.md", NodeID: "notes/c#.md#^item-1"},
				{NodeID: "dup"},
				{SourceLocator: "notes/c#.md#^item-1"},
			},
			limit:   3,
			wantIDs: []string{"dup", "hash-ambig-1", "hash-ambig-3-json-only"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ontologyNodesByEndpointSelectorsQuery(ctx, store.db, tc.selectors, tc.limit)
			require.NoError(t, err)

			tx, err := store.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
			require.NoError(t, err)
			wantGeneral, err := ontologyNodesByEndpointSelectorsGeneralTx(ctx, tx, tc.selectors, tc.limit)
			_ = tx.Rollback()
			require.NoError(t, err)

			require.Equal(t, wantGeneral, got, "path-indexed lookup must match general SQL semantics identically")

			var gotIDs []string
			for _, row := range got {
				gotIDs = append(gotIDs, row.NodeID)
			}
			require.Equal(t, tc.wantIDs, gotIDs)
		})
	}

	// Verify nested RECORD metadata survives intact.
	nested, err := store.GraphOntologyNodes(ctx, readmodel.GraphNodeQuery{
		EndpointSelectors: []readmodel.GraphEndpointSelector{
			{Path: "model/items.yaml", NodeID: "record-pos-v1-child1"},
		},
	})
	require.NoError(t, err)
	require.Len(t, nested, 1)
	require.Equal(t, "hash-rec-parent", nested[0].ParentNodeID)
	require.Equal(t, "model/items.yaml#record-pos:v1:abc:child1", nested[0].SourceLocator)
}

func TestGraphOntologyEndpointSelectors_EdgesRejectLikeWildcardTraps(t *testing.T) {
	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "graph-endpoint-edges-like.db"))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	require.NoError(t, store.ReplaceOntologySnapshot(ctx, OntologySnapshot{
		Edges: []OntologyEdgeRow{
			{SrcPath: "notes/100%_done.md", SrcNodeID: "notes/100%_done.md#^a_1", RelationName: "assignee", DstPath: "people/alice.md", DstType: "Person", Structural: true},
			{SrcPath: "notes/100%_done.md", SrcNodeID: "notes/100foo_done.md#^a_1", RelationName: "assignee", DstPath: "people/bob.md", DstType: "Person", Structural: true},
		},
		SchemaState: OntologySchemaState{SchemaHash: "schema", NotesHash: "n1", LoadedAt: 1, Ready: true},
	}))
	require.NoError(t, store.ReplaceOntologyNodes(ctx, []string{"notes/100%_done.md"}, []readmodel.NodeRow{
		{
			NodeID:        "hash-exact",
			NotePath:      "notes/100%_done.md",
			NodeRefJSON:   `{"notePath":"notes/100%_done.md","fragment":"^a_1","nodeId":"notes/100%_done.md#^a_1","kind":"EMBEDDED"}`,
			NodeKind:      "EMBEDDED",
			TypeName:      "ActionItem",
			SourceLocator: "notes/100%_done.md#^a_1",
			Fragment:      "^a_1",
			BlockID:       "a_1",
			UpdatedAt:     1,
		},
		{
			NodeID:        "hash-trap",
			NotePath:      "notes/100%_done.md",
			NodeRefJSON:   `{"notePath":"notes/100%_done.md","fragment":"^a_other","nodeId":"notes/100foo_done.md#^a_1","kind":"EMBEDDED"}`,
			NodeKind:      "EMBEDDED",
			TypeName:      "ActionItem",
			SourceLocator: "notes/100%_done.md#^a_other",
			Fragment:      "^a_other",
			BlockID:       "a_other",
			UpdatedAt:     1,
		},
	}))

	edges, err := store.GraphOntologyEdges(ctx, readmodel.GraphEdgeQuery{
		EndpointSelectors: []readmodel.GraphEndpointSelector{
			{Path: "notes/100%_done.md", NodeID: "notes/100%_done.md#^a_1"},
		},
		IncludeAmbient: true,
	})
	require.NoError(t, err)
	require.Len(t, edges, 1)
	require.Equal(t, "people/alice.md", edges[0].DstPath)
}

func TestGraphOntologyEndpointSelectors_ChunkedPathsAndLargeSingleFileRecords(t *testing.T) {
	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "graph-endpoint-chunked.db"))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	// 1. 450 distinct paths (> graphEndpointSelectorChunkSize=400).
	const multiPathCount = 450
	notePaths := make([]string, 0, multiPathCount+1)
	rows := make([]readmodel.NodeRow, 0, multiPathCount+600)
	multiSelectors := make([]readmodel.GraphEndpointSelector, 0, multiPathCount)
	for i := 0; i < multiPathCount; i++ {
		p := fmt.Sprintf("notes/p-%04d.md", i)
		nid := fmt.Sprintf("%s#^act-%04d", p, i)
		refJSON, err := json.Marshal(map[string]any{"notePath": p, "fragment": fmt.Sprintf("^act-%04d", i), "nodeId": nid, "kind": "EMBEDDED"})
		require.NoError(t, err)
		notePaths = append(notePaths, p)
		rows = append(rows, readmodel.NodeRow{
			NodeID:        fmt.Sprintf("h-multi-%04d", i),
			NotePath:      p,
			NodeRefJSON:   string(refJSON),
			NodeKind:      "EMBEDDED",
			TypeName:      "ActionItem",
			SourceLocator: nid,
			Fragment:      fmt.Sprintf("^act-%04d", i),
			BlockID:       fmt.Sprintf("act-%04d", i),
			UpdatedAt:     1,
		})
		multiSelectors = append(multiSelectors, readmodel.GraphEndpointSelector{Path: p, NodeID: nid})
	}

	// 2. Single YAML file with 600 keyed RECORD nodes, querying 200 of them.
	const yamlPath = "model/large.yaml"
	notePaths = append(notePaths, yamlPath)
	yamlSelectors := make([]readmodel.GraphEndpointSelector, 0, 200)
	for i := 0; i < 600; i++ {
		raw := fmt.Sprintf("record-v1-item-%04d", i)
		frag := fmt.Sprintf("record:v1:item-%04d", i)
		refJSON, err := json.Marshal(map[string]any{"notePath": yamlPath, "fragment": frag, "nodeId": raw, "kind": "EMBEDDED"})
		require.NoError(t, err)
		rows = append(rows, readmodel.NodeRow{
			NodeID:        fmt.Sprintf("h-yaml-%04d", i),
			NotePath:      yamlPath,
			NodeRefJSON:   string(refJSON),
			NodeKind:      "EMBEDDED",
			TypeName:      "Item",
			SourceLocator: yamlPath + "#" + frag,
			Fragment:      frag,
			UpdatedAt:     1,
		})
		if i < 200 {
			yamlSelectors = append(yamlSelectors, readmodel.GraphEndpointSelector{Path: yamlPath, NodeID: raw})
		}
	}
	require.NoError(t, store.ReplaceOntologyNodes(ctx, notePaths, rows))

	gotMulti, err := ontologyNodesByEndpointSelectorsQuery(ctx, store.db, multiSelectors, 0)
	require.NoError(t, err)
	require.Len(t, gotMulti, multiPathCount)
	require.Equal(t, "notes/p-0000.md", gotMulti[0].NotePath)
	require.Equal(t, fmt.Sprintf("notes/p-%04d.md", multiPathCount-1), gotMulti[multiPathCount-1].NotePath)

	gotLimited, err := ontologyNodesByEndpointSelectorsQuery(ctx, store.db, multiSelectors, 10)
	require.NoError(t, err)
	require.Len(t, gotLimited, 10)
	require.Equal(t, gotMulti[:10], gotLimited)

	gotYAML, err := ontologyNodesByEndpointSelectorsQuery(ctx, store.db, yamlSelectors, 0)
	require.NoError(t, err)
	require.Len(t, gotYAML, 200)
	require.Equal(t, "h-yaml-0000", gotYAML[0].NodeID)
	require.Equal(t, "h-yaml-0199", gotYAML[199].NodeID)
}

func TestGraphOntologyEndpointSelectors_UsesIndexedPlan(t *testing.T) {
	ctx := context.Background()
	store, err := Open(currentSchemaTestDBPath(t, "graph-endpoint-plan.db"))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()

	const noteCount = 250
	notePaths := make([]string, 0, noteCount)
	rows := make([]readmodel.NodeRow, 0, noteCount*2)
	for i := 0; i < noteCount; i++ {
		p := fmt.Sprintf("notes/n-%04d.md", i)
		notePaths = append(notePaths, p)
		rows = append(rows,
			readmodel.NodeRow{
				NodeID:        fmt.Sprintf("note-%04d", i),
				NotePath:      p,
				NodeRefJSON:   fmt.Sprintf(`{"notePath":%q,"kind":"NOTE"}`, p),
				NodeKind:      "NOTE",
				TypeName:      "KnowledgeNote",
				SourceLocator: p,
				UpdatedAt:     1,
			},
			readmodel.NodeRow{
				NodeID:        fmt.Sprintf("emb-%04d", i),
				NotePath:      p,
				NodeRefJSON:   fmt.Sprintf(`{"notePath":%q,"fragment":"^a","nodeId":"%s#^a","kind":"EMBEDDED"}`, p, p),
				NodeKind:      "EMBEDDED",
				TypeName:      "ActionItem",
				SourceLocator: p + "#^a",
				Fragment:      "^a",
				BlockID:       "a",
				UpdatedAt:     1,
			},
		)
	}
	require.NoError(t, store.ReplaceOntologyNodes(ctx, notePaths, rows))

	batch := notePaths[:200]
	scanSQL, args := graphEndpointNodeScanSQL(batch)
	rowIDs := make([]int64, 200)
	for i := range rowIDs {
		rowIDs[i] = int64(i + 1)
	}
	loadSQL, idArgs := graphEndpointNodeLoadSQL(rowIDs)

	checkPlans := func(phase string) {
		scanPlan := explainQueryPlan(t, store, scanSQL, args)
		require.Contains(t, scanPlan, "SEARCH n USING INDEX", "%s: expected index seek on note_path:\n%s", phase, scanPlan)
		require.NotContains(t, scanPlan, "SCAN n", "%s: unexpected full table scan:\n%s", phase, scanPlan)
		require.NotContains(t, scanPlan, "MULTI-INDEX OR", "%s: unexpected MULTI-INDEX OR:\n%s", phase, scanPlan)
		require.NotContains(t, scanPlan, "AUTOMATIC", "%s: unexpected automatic index:\n%s", phase, scanPlan)

		loadPlan := explainQueryPlan(t, store, loadSQL, idArgs)
		require.Contains(t, loadPlan, "SEARCH n USING INTEGER PRIMARY KEY (rowid=?)", "%s: expected primary key lookup:\n%s", phase, loadPlan)
		require.NotContains(t, loadPlan, "SCAN n", "%s: unexpected table scan on rowid fetch:\n%s", phase, loadPlan)
		require.NotContains(t, loadPlan, "AUTOMATIC", "%s: unexpected automatic index on rowid fetch:\n%s", phase, loadPlan)
	}

	checkPlans("before ANALYZE")
	_, err = store.db.ExecContext(ctx, `ANALYZE`)
	require.NoError(t, err)
	checkPlans("after ANALYZE")
}
