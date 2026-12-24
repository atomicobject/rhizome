package query

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

type neighborhoodWorkSpyStore struct {
	Store
	mu                sync.Mutex
	neighborhoodCalls int
	noteMetaCalls     int
	notePropCalls     int
	assessmentCalls   int
	nodeByIDCalls     int
	typeByPathCalls   int
	groupNodesCalls   int
	groupValuesCalls  int
	groupDatesCalls   int
	metaPathsSeen     []string
}

func (s *neighborhoodWorkSpyStore) OntologyNeighborhood(ctx context.Context, q readmodel.NeighborhoodQuery) ([]semdb.OntologyEdgeRow, error) {
	s.mu.Lock()
	s.neighborhoodCalls++
	s.mu.Unlock()
	return s.Store.OntologyNeighborhood(ctx, q)
}

func (s *neighborhoodWorkSpyStore) CurrentNoteMetadataRowsByPaths(ctx context.Context, paths []string) (map[string]semdb.NoteMetadataRow, error) {
	s.mu.Lock()
	s.noteMetaCalls++
	s.metaPathsSeen = append(s.metaPathsSeen, paths...)
	s.mu.Unlock()
	return s.Store.CurrentNoteMetadataRowsByPaths(ctx, paths)
}

func (s *neighborhoodWorkSpyStore) CurrentNotePropertyValues(ctx context.Context, notePaths []string, onlyProperties []string, sourceFilter semdb.NotePropertySource) ([]semdb.NotePropertyValueRow, error) {
	s.mu.Lock()
	s.notePropCalls++
	s.mu.Unlock()
	return s.Store.CurrentNotePropertyValues(ctx, notePaths, onlyProperties, sourceFilter)
}

func (s *neighborhoodWorkSpyStore) OntologyAssessmentsByPaths(ctx context.Context, notePaths []string) (map[string]semdb.OntologyNoteAssessmentRow, error) {
	s.mu.Lock()
	s.assessmentCalls++
	s.mu.Unlock()
	return s.Store.OntologyAssessmentsByPaths(ctx, notePaths)
}

func (s *neighborhoodWorkSpyStore) OntologyNodesByIDs(ctx context.Context, nodeIDs []string) (map[string]readmodel.NodeRow, error) {
	s.mu.Lock()
	s.nodeByIDCalls++
	s.mu.Unlock()
	return s.Store.OntologyNodesByIDs(ctx, nodeIDs)
}

func (s *neighborhoodWorkSpyStore) OntologyTypesByPaths(ctx context.Context, paths []string) (map[string]semdb.OntologyNoteTypeRow, error) {
	s.mu.Lock()
	s.typeByPathCalls++
	s.mu.Unlock()
	return s.Store.OntologyTypesByPaths(ctx, paths)
}

func (s *neighborhoodWorkSpyStore) OntologyGroupNodes(ctx context.Context, plan readmodel.NodeQueryPlan) ([]semdb.OntologyGroupNode, []string, error) {
	s.mu.Lock()
	s.groupNodesCalls++
	s.mu.Unlock()
	return s.Store.OntologyGroupNodes(ctx, plan)
}

func (s *neighborhoodWorkSpyStore) OntologyGroupKeyValues(ctx context.Context, nodeIDs []string, key semdb.OntologyGroupKey) (map[string][]string, error) {
	s.mu.Lock()
	s.groupValuesCalls++
	s.mu.Unlock()
	return s.Store.OntologyGroupKeyValues(ctx, nodeIDs, key)
}

func (s *neighborhoodWorkSpyStore) OntologyGroupDateTimes(ctx context.Context, nodeIDs []string, field string) (map[string][]string, error) {
	s.mu.Lock()
	s.groupDatesCalls++
	s.mu.Unlock()
	return s.Store.OntologyGroupDateTimes(ctx, nodeIDs, field)
}

func newNeighborhoodGroupsTestEnv(t *testing.T) (*queryTestEnv, map[string]string) {
	t.Helper()
	sdl := `
type Rule @node(paths: ["rules/*.md"]) {
  ruleId: String @field(source: "id")
  titleText: String @field(source: "title_text")
}
type Claim @node(paths: ["claims/*.md"]) {
  claimId: String @field(source: "id")
  notes: [ClaimNote!] @contains(level: H2)
}
type ClaimNote implements Section @node(locator: EMBEDDED) {
  rule: Rule @link(includeBodyLinks: false, includeBacklinks: false)
}
type Feature @node(locator: EMBEDDED)
  @source(shape: RECORD, paths: ["features.yaml"], select: "features[]", key: {field: "id"}, title: ["name", "id"], space: "test", logicalKind: "feature") {
  id: ID @field(path: "id")
  name: String @field(path: "name")
  violates: [Rule!] @field(path: "violates") @references(to: ["Rule"], targetKey: ["$fileStem", "ruleId"], mode: STRICT, values: ELEMENTS, edge: {name: "violates", direction: OUTBOUND})
  supersedes: [Feature!] @field(path: "supersedes") @references(to: ["Feature"], mode: STRICT, values: ELEMENTS, edge: {name: "supersedes", direction: OUTBOUND})
  ambiguousRef: [Rule!] @field(path: "ambiguous_ref") @references(to: ["Rule"], targetKey: ["ruleId"], mode: STRICT, values: ELEMENTS, edge: {name: "ambiguous-rule", direction: OUTBOUND})
}
type Correction @node(locator: EMBEDDED)
  @source(shape: RECORD, paths: ["corrections.yaml"], select: "corrections[]", key: {field: "id"}, title: ["summary", "id"], space: "test", logicalKind: "correction") {
  id: ID @field(path: "id")
  summary: String @field(path: "summary")
  subjects: [Feature!] @field(path: "subjects") @references(to: ["Feature"], mode: STRICT, values: ELEMENTS, edge: {name: "subjects", direction: OUTBOUND})
}
type FeatureHost @node(paths: ["features.yaml"]) {
  kind: String @field(source: "kind")
}
type CorrectionHost @node(paths: ["corrections.yaml"]) {
  kind: String @field(source: "kind")
}
`
	files := map[string]string{
		"rules/r1.md":      "---\nid: R1\ntitle_text: Alert Finance\n---\n# R1\n",
		"rules/r2.md":      "---\nid: R2\ntitle_text: Audit Log\n---\n# R2\n",
		"rules/r3.md":      "---\nid: R3\ntitle_text: Separate Rule\n---\n# R3\n",
		"rules/dup-a.md":   "---\nid: DUP\ntitle_text: Dup A\n---\n# Dup A\n",
		"rules/dup-b.md":   "---\nid: DUP\ntitle_text: Dup B\n---\n# Dup B\n",
		"claims/c1.md":     "---\nid: C1\n---\n# Claim 1\n\n## Note\n\nrule:: [[nonexistent-rule]]\n",
		"claims/c2.md":     "---\nid: C2\n---\n# Claim 2\n",
		"notes/untyped.md": "# Untyped note\n",
		"features.yaml": `kind: features
features:
  - id: F06
    name: Route failed intake
    violates: [r1, r2]
    ambiguous_ref: [DUP]
  - id: F07
    name: Retry intake
    violates: [r3]
    supersedes: [F06]
  - id: F08
    name: Isolated feature
`,
		"corrections.yaml": `kind: corrections
corrections:
  - id: CORR-1
    summary: Alert arrived late
    subjects: [F06]
`,
	}
	env := newConfiguredQueryTestEnv(t, sdl, files, []string{"**/*.md", "*.yaml"})
	rows, err := env.store.OntologyNodesByType(context.Background(), "Feature")
	require.NoError(t, err)
	refs := make(map[string]string, len(rows)+2)
	for _, row := range rows {
		ref := nodeRefFromQueryCatalogRow(row)
		switch {
		case strings.Contains(row.Title, "Route failed intake") || strings.Contains(row.NodeID, "F06"):
			refs["F06"] = ref.NotePath + "#" + ref.Fragment
			refs["F06_nodeID"] = ref.NodeID
		case strings.Contains(row.Title, "Retry intake") || strings.Contains(row.NodeID, "F07"):
			refs["F07"] = ref.NotePath + "#" + ref.Fragment
			refs["F07_nodeID"] = ref.NodeID
		case strings.Contains(row.Title, "Isolated feature") || strings.Contains(row.NodeID, "F08"):
			refs["F08"] = ref.NotePath + "#" + ref.Fragment
			refs["F08_nodeID"] = ref.NodeID
		}
	}
	require.NotEmpty(t, refs["F06"])
	require.NotEmpty(t, refs["F07"])
	require.NotEmpty(t, refs["F08"])

	corrRows, err := env.store.OntologyNodesByType(context.Background(), "Correction")
	require.NoError(t, err)
	require.Len(t, corrRows, 1)
	corrRef := nodeRefFromQueryCatalogRow(corrRows[0])
	refs["CORR-1"] = corrRef.NotePath + "#" + corrRef.Fragment

	// Add explicit note-to-embedded inbound edges (typed Claims + untyped note)
	// so tests cover mixed note/embedded, typed/untyped, and structural/ambient edges.
	require.NoError(t, env.store.ReplaceOntologyEdgesForSources(context.Background(), []string{"claims/c1.md", "claims/c2.md", "notes/untyped.md"}, []semdb.OntologyEdgeRow{
		{
			SrcPath:      "claims/c1.md",
			RelationName: "about",
			DstPath:      "features.yaml",
			DstNodeID:    refs["F06_nodeID"],
			DstType:      "Feature",
			Provenance:   "field",
			Structural:   true,
			SchemaHash:   env.schema.Hash,
			UpdatedAt:    1,
		},
		{
			SrcPath:      "claims/c2.md",
			RelationName: "about",
			DstPath:      "features.yaml",
			DstNodeID:    refs["F06_nodeID"],
			DstType:      "Feature",
			Provenance:   "field",
			Structural:   true,
			SchemaHash:   env.schema.Hash,
			UpdatedAt:    1,
		},
		{
			SrcPath:      "notes/untyped.md",
			RelationName: "linked",
			DstPath:      "features.yaml",
			DstNodeID:    refs["F06_nodeID"],
			DstType:      "Feature",
			Provenance:   "body_link",
			Structural:   false,
			SchemaHash:   env.schema.Hash,
			UpdatedAt:    1,
		},
	}))
	return env, refs
}

func TestNeighborhoodGroupsSchemaAndIntrospection(t *testing.T) {
	env := newQueryTestEnv(t)

	groupsField := requireSchemaField(t, env.execSchema, "NodeNeighborhood", "groups", "[NodeNeighborhoodGroup!]!")
	require.NotEmpty(t, groupsField.Description)
	descLower := strings.ToLower(groupsField.Description)
	require.Contains(t, descLower, "returned")
	require.Contains(t, descLower, "truncated")
	require.Contains(t, descLower, "not global")

	requireSchemaField(t, env.execSchema, "NodeNeighborhoodGroup", "direction", "TraversalDirection!")
	requireSchemaField(t, env.execSchema, "NodeNeighborhoodGroup", "relation", "String")
	requireSchemaField(t, env.execSchema, "NodeNeighborhoodGroup", "targetType", "String")
	requireSchemaField(t, env.execSchema, "NodeNeighborhoodGroup", "count", "Int!")
	requireSchemaField(t, env.execSchema, "NodeNeighborhoodGroup", "sample", "NodeRef!")
	_, reserved := runtimeTypeNames()["NodeNeighborhoodGroup"]
	require.True(t, reserved)

	prepared, errs := Prepare(env.execSchema, `{
		nb: __type(name: "NodeNeighborhood") {
			fields { name description }
		}
		grp: __type(name: "NodeNeighborhoodGroup") {
			description
			fields { name description }
		}
	}`)
	require.Empty(t, errs)
	res := ExecutePrepared(context.Background(), env.deps(nil), env.schema, env.execSchema, prepared)
	require.Empty(t, res.Errors)

	nbFields := res.Data["nb"].(map[string]any)["fields"].([]any)
	var foundDesc string
	for _, raw := range nbFields {
		f := raw.(map[string]any)
		if f["name"] == "groups" {
			foundDesc, _ = f["description"].(string)
		}
	}
	require.Equal(t, groupsField.Description, foundDesc)
	require.NotEmpty(t, res.Data["grp"].(map[string]any)["description"])
}

func TestNeighborhoodGroupsDirectionsSameFileIdentityAndEmpty(t *testing.T) {
	env, refs := newNeighborhoodGroupsTestEnv(t)

	// 1. Direct query on F06: BOTH directions, structural + ambient, typed + untyped,
	//    exact embedded endpoint for co-located F07, and no fabricated edge for ambiguous_ref.
	prepared, errs := PrepareWithVariables(env.execSchema, `query($f06: String!, $f07: String!, $f08: String!) {
		f06: node(ref: $f06) {
			both: neighborhood(direction: BOTH, first: 20) {
				truncated
				edges { direction relation targetType target { ref kind typeName } }
				groups { direction relation targetType count sample { ref notePath fragment kind nodeId typeName } }
			}
			inOnly: neighborhood(direction: INBOUND, first: 20) {
				truncated
				groups { direction relation targetType count sample { ref kind typeName } }
			}
			outOnly: neighborhood(direction: OUTBOUND, first: 20) {
				truncated
				groups { direction relation targetType count sample { ref kind typeName } }
			}
		}
		f07: node(ref: $f07) {
			both: neighborhood(direction: BOTH, first: 20) {
				truncated
				groups { direction relation targetType count sample { ref kind typeName } }
			}
		}
		f08: node(ref: $f08) {
			both: neighborhood(direction: BOTH, first: 20) {
				truncated
				groups { direction relation targetType count sample { ref } }
			}
		}
	}`, map[string]any{
		"f06": refs["F06"],
		"f07": refs["F07"],
		"f08": refs["F08"],
	})
	require.Empty(t, errs)
	res := Execute(context.Background(), env.deps(nil), env.schema, prepared)
	require.Empty(t, res.Errors)

	type groupTuple struct {
		direction  string
		relation   any
		targetType any
		count      int
	}
	extractTuples := func(rawGroups []any) (map[groupTuple]map[string]any, int) {
		out := make(map[groupTuple]map[string]any, len(rawGroups))
		total := 0
		for _, item := range rawGroups {
			g := item.(map[string]any)
			c := g["count"].(int)
			total += c
			key := groupTuple{
				direction:  g["direction"].(string),
				relation:   g["relation"],
				targetType: g["targetType"],
				count:      c,
			}
			out[key] = g["sample"].(map[string]any)
		}
		return out, total
	}

	f06Both := res.Data["f06"].(map[string]any)["both"].(map[string]any)
	require.Equal(t, false, f06Both["truncated"])
	f06Edges := f06Both["edges"].([]any)
	f06Groups := f06Both["groups"].([]any)
	tuples, totalCount := extractTuples(f06Groups)
	require.Equal(t, len(f06Edges), totalCount, "group counts must sum to exact returned edge count")

	// Outbound structural edges: F06 violates 2 Rules (r1, r2). Ambiguous DUP produces 0 edges.
	violatesSample, ok := tuples[groupTuple{"OUTBOUND", "violates", "Rule", 2}]
	require.True(t, ok, "expected OUTBOUND violates -> Rule x2, got %#v", f06Groups)
	require.Equal(t, "NOTE", violatesSample["kind"])
	require.Equal(t, "Rule", violatesSample["typeName"])
	require.Contains(t, []any{"rules/r1.md", "rules/r2.md"}, violatesSample["ref"])
	for k := range tuples {
		require.NotEqual(t, "ambiguous-rule", k.relation, "ambiguous references must not fabricate edges")
	}

	// Inbound from typed Claims: targetType must be Claim (neighbor), not Feature (focus).
	claimSample, ok := tuples[groupTuple{"INBOUND", "about", "Claim", 2}]
	require.True(t, ok, "expected INBOUND about -> Claim x2, got %#v", f06Groups)
	require.Equal(t, "NOTE", claimSample["kind"])
	require.Equal(t, "Claim", claimSample["typeName"])
	require.Contains(t, []any{"claims/c1.md", "claims/c2.md"}, claimSample["ref"])

	// Inbound from Correction embedded record: exact embedded identity.
	corrSample, ok := tuples[groupTuple{"INBOUND", "subjects", "Correction", 1}]
	require.True(t, ok, "expected INBOUND subjects -> Correction x1, got %#v", f06Groups)
	require.Equal(t, refs["CORR-1"], corrSample["ref"])
	require.Equal(t, "EMBEDDED", corrSample["kind"])
	require.Equal(t, "Correction", corrSample["typeName"])

	// Inbound from co-located F07 in the same features.yaml file: exact F07 identity, never bare host file or F06.
	supersedesSample, ok := tuples[groupTuple{"INBOUND", "supersedes", "Feature", 1}]
	require.True(t, ok, "expected INBOUND supersedes -> Feature x1, got %#v", f06Groups)
	require.Equal(t, refs["F07"], supersedesSample["ref"])
	require.Equal(t, "EMBEDDED", supersedesSample["kind"])
	require.Equal(t, "features.yaml", supersedesSample["notePath"])
	require.Equal(t, refs["F07_nodeID"], supersedesSample["nodeId"])
	require.NotEqual(t, refs["F06"], supersedesSample["ref"])

	// Inbound ambient edge from untyped note: nil targetType with neighboring note ref.
	untypedSample, ok := tuples[groupTuple{"INBOUND", "linked", nil, 1}]
	require.True(t, ok, "expected INBOUND linked/nil for untyped ambient note, got %#v", f06Groups)
	require.Equal(t, "notes/untyped.md", untypedSample["ref"])
	require.Nil(t, untypedSample["typeName"])

	// Verify sample.ref for F07 resolves directly back to F07 (exact same-file record).
	followPrep, followErrs := PrepareWithVariables(env.execSchema, `query($ref: String!) { node(ref: $ref) { __typename title ref { ref } } }`, map[string]any{"ref": supersedesSample["ref"]})
	require.Empty(t, followErrs)
	followRes := Execute(context.Background(), env.deps(nil), env.schema, followPrep)
	require.Empty(t, followRes.Errors)
	require.Equal(t, "Retry intake", followRes.Data["node"].(map[string]any)["title"])
	require.Equal(t, refs["F07"], followRes.Data["node"].(map[string]any)["ref"].(map[string]any)["ref"])

	// Verify INBOUND-only and OUTBOUND-only directions contain strictly their own direction.
	inTuples, _ := extractTuples(res.Data["f06"].(map[string]any)["inOnly"].(map[string]any)["groups"].([]any))
	require.Len(t, inTuples, 4)
	for k := range inTuples {
		require.Equal(t, "INBOUND", k.direction)
	}
	outTuples, _ := extractTuples(res.Data["f06"].(map[string]any)["outOnly"].(map[string]any)["groups"].([]any))
	require.Len(t, outTuples, 1)
	for k := range outTuples {
		require.Equal(t, "OUTBOUND", k.direction)
	}

	// Verify co-located F07 sees ONLY its own edges (violates r3, supersedes F06) and zero bleed from F06.
	f07Tuples, f07Total := extractTuples(res.Data["f07"].(map[string]any)["both"].(map[string]any)["groups"].([]any))
	require.Equal(t, 2, f07Total)
	require.Equal(t, "rules/r3.md", f07Tuples[groupTuple{"OUTBOUND", "violates", "Rule", 1}]["ref"])
	require.Equal(t, refs["F06"], f07Tuples[groupTuple{"OUTBOUND", "supersedes", "Feature", 1}]["ref"])

	// Verify empty neighborhood returns [] and truncated: false.
	f08Both := res.Data["f08"].(map[string]any)["both"].(map[string]any)
	require.Equal(t, false, f08Both["truncated"])
	require.Equal(t, []any{}, f08Both["groups"])
}

func TestNeighborhoodGroupsTruncationWarningsAndAmbiguity(t *testing.T) {
	env, refs := newNeighborhoodGroupsTestEnv(t)

	// 1. Truncated neighborhood: counts cover ONLY returned edges (2), not global edges (7),
	//    and both neighborhood.truncated and extensions.truncated are preserved.
	truncPrep, errs := PrepareWithVariables(env.execSchema, `query($f06: String!) {
		f06: node(ref: $f06) {
			nb: neighborhood(direction: BOTH, first: 2) {
				truncated
				groups { direction relation targetType count sample { ref } }
			}
		}
	}`, map[string]any{"f06": refs["F06"]})
	require.Empty(t, errs)
	truncRes := Execute(context.Background(), env.deps(nil), env.schema, truncPrep)
	require.Empty(t, truncRes.Errors)

	nb := truncRes.Data["f06"].(map[string]any)["nb"].(map[string]any)
	require.Equal(t, true, nb["truncated"])
	sum := 0
	for _, raw := range nb["groups"].([]any) {
		sum += raw.(map[string]any)["count"].(int)
	}
	require.Equal(t, 2, sum, "groups.count must sum to returned page size (2), never global edge count")
	require.NotNil(t, truncRes.Extensions)
	require.Equal(t, []truncatedRead{{Path: []string{"f06", "nb"}, Returned: 2, Limit: 2}}, truncRes.Extensions["truncated"])

	// 2. Companion warnings preserved alongside neighborhood.groups (both direct and batched),
	//    and ambiguous node refs in nodes(refs:) report error without blocking healthy siblings.
	comboPrep, errs := PrepareWithVariables(env.execSchema, `query($f06: String!) {
		c1: node(ref: "claims/c1.md") {
			... on Claim { notes { rule { path } } }
			nb: neighborhood(direction: OUTBOUND, first: 10) {
				truncated
				groups { direction relation targetType count sample { ref kind typeName } }
			}
		}
		f06: node(ref: $f06) {
			nb: neighborhood(direction: BOTH, first: 2) {
				truncated
				groups { direction relation targetType count sample { ref } }
			}
		}
		batch: nodes(refs: ["DUP", $f06]) {
			items {
				requestedRef
				error { code message }
				node {
					neighborhood(direction: OUTBOUND, first: 10) {
						truncated
						groups { direction relation targetType count sample { ref } }
					}
				}
			}
		}
	}`, map[string]any{"f06": refs["F06"]})
	require.Empty(t, errs)
	comboRes := Execute(context.Background(), env.deps(nil), env.schema, comboPrep)
	require.Empty(t, comboRes.Errors)
	require.NotNil(t, comboRes.Extensions)
	warnings, _ := comboRes.Extensions["warnings"].([]Warning)
	require.NotEmpty(t, warnings)
	codes := make([]string, 0, len(warnings))
	for _, w := range warnings {
		codes = append(codes, w.Code)
	}
	require.Contains(t, codes, "link_target_missing")
	require.Equal(t, []truncatedRead{{Path: []string{"f06", "nb"}, Returned: 2, Limit: 2}}, comboRes.Extensions["truncated"])

	c1Groups := comboRes.Data["c1"].(map[string]any)["nb"].(map[string]any)["groups"].([]any)
	require.Len(t, c1Groups, 1)
	require.Equal(t, "OUTBOUND", c1Groups[0].(map[string]any)["direction"])
	require.Equal(t, "about", c1Groups[0].(map[string]any)["relation"])
	require.Equal(t, "Feature", c1Groups[0].(map[string]any)["targetType"])
	require.Equal(t, refs["F06"], c1Groups[0].(map[string]any)["sample"].(map[string]any)["ref"])

	items := comboRes.Data["batch"].(map[string]any)["items"].([]any)
	require.Len(t, items, 2)
	ambigItem := items[0].(map[string]any)
	require.Nil(t, ambigItem["node"])
	require.NotNil(t, ambigItem["error"])
	okItem := items[1].(map[string]any)
	require.Nil(t, okItem["error"])
	okGroups := okItem["node"].(map[string]any)["neighborhood"].(map[string]any)["groups"].([]any)
	require.Len(t, okGroups, 1)
	require.Equal(t, 2, okGroups[0].(map[string]any)["count"])
}

func TestNeighborhoodGroupsAliasesFragmentsOmissionAndBatchedParity(t *testing.T) {
	env, refs := newNeighborhoodGroupsTestEnv(t)

	// 1. Omission: selecting edges/truncated without groups must NOT emit a "groups" key.
	omitPrep, errs := PrepareWithVariables(env.execSchema, `query($f06: String!, $f07: String!) {
		a: node(ref: $f06) { neighborhood(direction: BOTH, first: 10) { truncated edges { relation } } }
		b: node(ref: $f07) { neighborhood(direction: BOTH, first: 10) { truncated edges { relation } } }
	}`, map[string]any{"f06": refs["F06"], "f07": refs["F07"]})
	require.Empty(t, errs)
	omitRes := Execute(context.Background(), env.deps(nil), env.schema, omitPrep)
	require.Empty(t, omitRes.Errors)
	for _, key := range []string{"a", "b"} {
		nb := omitRes.Data[key].(map[string]any)["neighborhood"].(map[string]any)
		_, hasGroups := nb["groups"]
		require.False(t, hasGroups, "groups must not be emitted when unselected")
	}
	omitJSON, err := json.Marshal(omitRes)
	require.NoError(t, err)
	require.NotContains(t, string(omitJSON), `"groups"`)

	// 2. Aliases, inline fragments, named fragments, __typename, and duplicate group aliases
	//    on BOTH direct (1 root) and deferred/batched (2+ aliased node(ref:) roots) paths.
	const frags = `
fragment NbParts on NodeNeighborhood {
	__typename
	isTruncated: truncated
	... on NodeNeighborhood {
		g1: groups {
			__typename
			dir: direction
			...GroupBody
		}
	}
}
fragment GroupBody on NodeNeighborhoodGroup {
	rel: relation
	tt: targetType
	n: count
	ex: sample {
		__typename
		id: ref
		... on NodeRef { k: kind t: typeName }
	}
}
`
	batchedQuery := frags + `query($f06: String!, $f07: String!, $f08: String!) {
		n0: node(ref: $f06) {
			nb: neighborhood(direction: BOTH, first: 20) {
				...NbParts
				g2: groups { direction count sample { ref } }
			}
		}
		n1: node(ref: $f07) {
			nb: neighborhood(direction: BOTH, first: 20) {
				...NbParts
				... on NodeNeighborhood { nodes { __typename title } }
			}
		}
		n2: node(ref: $f08) {
			nb: neighborhood(direction: BOTH, first: 20) {
				...NbParts
			}
		}
	}`
	batchedPrep, errs := PrepareWithVariables(env.execSchema, batchedQuery, map[string]any{
		"f06": refs["F06"],
		"f07": refs["F07"],
		"f08": refs["F08"],
	})
	require.Empty(t, errs)
	batchedRes := Execute(context.Background(), env.deps(nil), env.schema, batchedPrep)
	require.Empty(t, batchedRes.Errors)

	// Verify fragments + aliases + __typename resolved on n0, n1, n2.
	n0Nb := batchedRes.Data["n0"].(map[string]any)["nb"].(map[string]any)
	require.Equal(t, "NodeNeighborhood", n0Nb["__typename"])
	require.Equal(t, false, n0Nb["isTruncated"])
	g1 := n0Nb["g1"].([]any)
	g2 := n0Nb["g2"].([]any)
	require.Equal(t, len(g1), len(g2))
	require.NotEmpty(t, g1)
	firstGroup := g1[0].(map[string]any)
	require.Equal(t, "NodeNeighborhoodGroup", firstGroup["__typename"])
	sampleObj := firstGroup["ex"].(map[string]any)
	require.Equal(t, "NodeRef", sampleObj["__typename"])
	require.NotEmpty(t, sampleObj["id"])

	// Verify nodes inside an inline fragment on batched n1 still hydrated targets!
	n1Nodes := batchedRes.Data["n1"].(map[string]any)["nb"].(map[string]any)["nodes"].([]any)
	require.Len(t, n1Nodes, 2, "nodes inside inline fragment on batched path must hydrate targets")

	// Verify exact JSON parity between batched multi-root execution and direct single-root execution.
	singleRoots := []struct {
		key   string
		query string
		vars  map[string]any
	}{
		{"n0", frags + `query($f06: String!) { n0: node(ref: $f06) { nb: neighborhood(direction: BOTH, first: 20) { ...NbParts g2: groups { direction count sample { ref } } } } }`, map[string]any{"f06": refs["F06"]}},
		{"n1", frags + `query($f07: String!) { n1: node(ref: $f07) { nb: neighborhood(direction: BOTH, first: 20) { ...NbParts ... on NodeNeighborhood { nodes { __typename title } } } } }`, map[string]any{"f07": refs["F07"]}},
		{"n2", frags + `query($f08: String!) { n2: node(ref: $f08) { nb: neighborhood(direction: BOTH, first: 20) { ...NbParts } } }`, map[string]any{"f08": refs["F08"]}},
	}
	for _, tc := range singleRoots {
		singlePrep, singleErrs := PrepareWithVariables(env.execSchema, tc.query, tc.vars)
		require.Empty(t, singleErrs)
		singleRes := Execute(context.Background(), env.deps(nil), env.schema, singlePrep)
		require.Empty(t, singleRes.Errors)

		batchedBytes, err := json.Marshal(batchedRes.Data[tc.key])
		require.NoError(t, err)
		singleBytes, err := json.Marshal(singleRes.Data[tc.key])
		require.NoError(t, err)
		require.Equal(t, string(singleBytes), string(batchedBytes), "batched root %s must match direct root byte-for-byte", tc.key)
	}

	// Verify code node emptyNeighborhoodSelectionSet also supports groups + fragments + aliases.
	require.NoError(t, os.MkdirAll(filepath.Join(env.root, "src"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(env.root, "src", "app.go"), []byte("package src\n\nfunc Run() {}\n"), 0o644))
	codePrep, errs := Prepare(env.execSchema, frags+`{
		c: node(ref: "code:src/app.go") {
			nb: neighborhood { ...NbParts }
		}
	}`)
	require.Empty(t, errs)
	codeRes := Execute(context.Background(), env.deps(nil), env.schema, codePrep)
	require.Empty(t, codeRes.Errors)
	cNode, ok := codeRes.Data["c"].(map[string]any)
	require.True(t, ok, "code node must resolve")
	require.NotNil(t, cNode)
	cNb := cNode["nb"].(map[string]any)
	require.Equal(t, "NodeNeighborhood", cNb["__typename"])
	require.Equal(t, false, cNb["isTruncated"])
	require.Equal(t, []any{}, cNb["g1"])

	// 3. Batch error fallback: a source-specific neighborhood failure must not clear healthy sibling groups.
	errPrep, errs := PrepareWithVariables(env.execSchema, `query($f06: String!, $corr: String!) {
		healthy: node(ref: $f06) { nb: neighborhood(direction: OUTBOUND, first: 10) { truncated groups { direction relation targetType count sample { ref } } } }
		broken: node(ref: $corr) { nb: neighborhood(direction: OUTBOUND, first: 10) { truncated groups { direction relation targetType count sample { ref } } } }
	}`, map[string]any{"f06": refs["F06"], "corr": refs["CORR-1"]})
	require.Empty(t, errs)
	errSpy := &modelBatchSpyStore{
		Store:               env.store,
		neighborhoodErr:     errors.New("source neighborhood failure"),
		neighborhoodFailSrc: "corrections.yaml",
	}
	errDeps := env.deps(nil)
	errDeps.Store = errSpy
	errRes := Execute(context.Background(), errDeps, env.schema, errPrep)
	require.Len(t, errRes.Errors, 1)
	require.Contains(t, errRes.Errors[0].Message, "source neighborhood failure")
	healthyGroups := errRes.Data["healthy"].(map[string]any)["nb"].(map[string]any)["groups"].([]any)
	require.Len(t, healthyGroups, 1)
	require.Equal(t, 2, healthyGroups[0].(map[string]any)["count"])
	brokenGroups := errRes.Data["broken"].(map[string]any)["nb"].(map[string]any)["groups"].([]any)
	require.Equal(t, []any{}, brokenGroups)
}

func TestNeighborhoodGroupsWorkBoundsNoExtraQueriesOrHydration(t *testing.T) {
	// 1. Direct path work bounds on a note root and embedded root.
	env, refs := newNeighborhoodGroupsTestEnv(t)

	runDirect := func(q string, vars map[string]any) (Result, *neighborhoodWorkSpyStore, *modelBatchReader) {
		prep, errs := PrepareWithVariables(env.execSchema, q, vars)
		require.Empty(t, errs)
		spy := &neighborhoodWorkSpyStore{Store: env.store}
		reader := &modelBatchReader{Note: &obsidian.Note{}}
		deps := env.deps(nil)
		deps.Store = spy
		deps.NoteReader = reader
		res := Execute(context.Background(), deps, env.schema, prep)
		require.Empty(t, res.Errors)
		return res, spy, reader
	}

	// Ordinary query without neighborhood must do zero neighborhood or groupCounts work.
	_, ordSpy, _ := runDirect(`{ feature(filters: [{field: "id", op: eq, value: "F06"}]) { id name } }`, nil)
	require.Equal(t, 0, ordSpy.neighborhoodCalls, "ordinary query without neighborhood must not query OntologyNeighborhood")
	require.Equal(t, 0, ordSpy.groupNodesCalls, "ordinary query must not invoke groupCounts")

	// Direct embedded root with edges only vs groups only vs edges + groups:
	// identical single neighborhood query, zero target hydration, zero disk opens, zero groupCounts calls.
	_, edgesSpy, edgesReader := runDirect(`{
		feature(filters: [{field: "id", op: eq, value: "F06"}]) {
			id
			neighborhood(direction: BOTH, first: 20) {
				truncated
				edges { direction relation targetType target { ref } }
			}
		}
	}`, nil)
	_, groupsSpy, groupsReader := runDirect(`{
		feature(filters: [{field: "id", op: eq, value: "F06"}]) {
			id
			neighborhood(direction: BOTH, first: 20) {
				truncated
				groups { direction relation targetType count sample { ref } }
			}
		}
	}`, nil)
	_, bothSpy, bothReader := runDirect(`{
		feature(filters: [{field: "id", op: eq, value: "F06"}]) {
			id
			neighborhood(direction: BOTH, first: 20) {
				truncated
				edges { direction relation targetType target { ref } }
				groups { direction relation targetType count sample { ref } }
			}
		}
	}`, nil)

	for name, spy := range map[string]*neighborhoodWorkSpyStore{"edges": edgesSpy, "groups": groupsSpy, "both": bothSpy} {
		require.Equal(t, 1, spy.neighborhoodCalls, "%s must execute exactly 1 OntologyNeighborhood call", name)
		require.Equal(t, 0, spy.noteMetaCalls, "%s must not hydrate target note metadata when nodes is unselected", name)
		require.Equal(t, 0, spy.notePropCalls, "%s must not hydrate target note properties when nodes is unselected", name)
		require.Equal(t, 0, spy.groupNodesCalls, "%s must never invoke groupCounts", name)
		require.Equal(t, 0, spy.groupValuesCalls, "%s must never invoke groupCounts key values", name)
		require.Equal(t, 0, spy.groupDatesCalls, "%s must never invoke groupCounts dates", name)
	}
	require.Equal(t, edgesSpy.assessmentCalls, groupsSpy.assessmentCalls, "groups must not add assessment loads beyond edges")
	require.Equal(t, edgesSpy.assessmentCalls, bothSpy.assessmentCalls, "edges+groups must not add assessment loads beyond edges")
	require.Equal(t, edgesSpy.nodeByIDCalls, groupsSpy.nodeByIDCalls, "groups must not add catalog ID lookups beyond edges")
	require.Equal(t, edgesSpy.typeByPathCalls, groupsSpy.typeByPathCalls, "groups must not add type lookups beyond edges")
	require.Equal(t, edgesSpy.nodeByIDCalls, bothSpy.nodeByIDCalls, "edges+groups must reuse the same edge results with zero extra catalog lookups")
	require.Equal(t, edgesSpy.typeByPathCalls, bothSpy.typeByPathCalls, "edges+groups must reuse the same edge results with zero extra type lookups")
	require.Equal(t, int64(0), edgesReader.contents.Load())
	require.Equal(t, int64(0), groupsReader.contents.Load(), "groups must not open files from disk")
	require.Equal(t, int64(0), bothReader.contents.Load(), "edges+groups must not open files from disk")

	// Direct single note(ref:) root with neighborhood.groups must also skip target metadata hydration.
	_, noteGroupsSpy, noteGroupsReader := runDirect(`query($f06: String!) {
		node(ref: $f06) {
			neighborhood(direction: BOTH, first: 20) {
				truncated
				groups { direction relation targetType count sample { ref } }
			}
		}
	}`, map[string]any{"f06": refs["F06"]})
	require.Equal(t, 1, noteGroupsSpy.neighborhoodCalls)
	require.Equal(t, 0, noteGroupsSpy.noteMetaCalls, "single node(ref:) neighborhood.groups must not hydrate target note metadata")
	require.Equal(t, 0, noteGroupsSpy.groupNodesCalls)
	require.LessOrEqual(t, noteGroupsReader.contents.Load(), int64(1))

	// 2. Batched aliased node(ref:) roots across 16 embedded records in 2 YAML files:
	//    selecting groups across all 16 roots must batch into 1 SQL query with 0 target hydration and 0 groupCounts.
	modelEnv, modelRefs := newModelPageTestEnv(t)
	parts := make([]string, 0, len(modelRefs))
	for i, ref := range modelRefs {
		parts = append(parts, fmt.Sprintf(`n%d: node(ref: %q) { __typename title evidence: neighborhood(direction: OUTBOUND, first: 200) { truncated groups { direction relation targetType count sample { ref kind typeName } } } }`, i, ref))
	}
	batchedPrep, errs := Prepare(modelEnv.execSchema, "{ "+strings.Join(parts, "\n")+" }")
	require.Empty(t, errs)
	batchSpy := &neighborhoodWorkSpyStore{Store: modelEnv.store}
	batchReader := &modelBatchReader{Note: &obsidian.Note{}}
	batchDeps := modelEnv.deps(nil)
	batchDeps.Store = batchSpy
	batchDeps.NoteReader = batchReader

	batchRes := Execute(context.Background(), batchDeps, modelEnv.schema, batchedPrep)
	require.Empty(t, batchRes.Errors)
	require.Equal(t, 1, batchSpy.neighborhoodCalls, "16 aliased roots requesting neighborhood.groups must batch into 1 SQL query")
	require.Equal(t, 0, batchSpy.noteMetaCalls, "batched neighborhood.groups must not hydrate target note metadata")
	require.Equal(t, 0, batchSpy.notePropCalls, "batched neighborhood.groups must not hydrate target note properties")
	require.Equal(t, 0, batchSpy.assessmentCalls, "batched neighborhood.groups must not load assessments")
	require.Equal(t, 0, batchSpy.groupNodesCalls, "batched neighborhood.groups must not call groupCounts")
	require.Equal(t, int64(2), batchReader.contents.Load(), "16 aliased roots across 2 YAML files must open each YAML host once")

	for i := range modelRefs {
		ev := batchRes.Data[fmt.Sprintf("n%d", i)].(map[string]any)["evidence"].(map[string]any)
		require.Equal(t, false, ev["truncated"])
		groups := ev["groups"].([]any)
		require.Len(t, groups, 2, "each feature has evidenced-by -> Assertion x3 and depends-on -> AOKBModel_feature_model x1")
		require.Equal(t, "evidenced-by", groups[0].(map[string]any)["relation"])
		require.Equal(t, "Assertion", groups[0].(map[string]any)["targetType"])
		require.Equal(t, 3, groups[0].(map[string]any)["count"])
		require.Equal(t, "depends-on", groups[1].(map[string]any)["relation"])
		require.Equal(t, "AOKBModel_feature_model", groups[1].(map[string]any)["targetType"])
		require.Equal(t, 1, groups[1].(map[string]any)["count"])
	}
}
