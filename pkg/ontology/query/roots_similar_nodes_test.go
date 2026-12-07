package query

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/stretchr/testify/require"
)

const similarNodesSchema = `
type Concept @node(paths: ["concepts/*.md"]) { label: String }

type Claim @node(paths: ["claims/*.md"]) {
  kind: String
  body: String
}
`

type similarEnv struct {
	env *queryTestEnv
	ids map[string]string // note stem -> native node ID
}

func newSimilarEnv(t *testing.T) *similarEnv {
	t.Helper()
	notes := map[string]string{
		"concepts/x.md": "---\ntype: Concept\nlabel: X\n---\n# X\n",
		"concepts/y.md": "---\ntype: Concept\nlabel: Y\n---\n# Y\n",
	}
	for stem, kind := range map[string]string{"a": "risk", "b": "risk", "c": "fact", "d": "fact", "e": "fact"} {
		notes["claims/"+stem+".md"] = fmt.Sprintf("---\ntype: Claim\nkind: %s\n---\n# %s\n", kind, strings.ToUpper(stem))
	}
	env := newConfiguredQueryTestEnv(t, similarNodesSchema, notes, []string{"**/*.md"})
	nodes, _, err := env.store.OntologyGroupNodes(context.Background(), readmodel.NodeQueryPlan{TypeNames: []string{"Claim", "Concept"}})
	require.NoError(t, err)
	ids := map[string]string{}
	for _, node := range nodes {
		stem := strings.TrimSuffix(node.NotePath[strings.LastIndex(node.NotePath, "/")+1:], ".md")
		ids[stem] = node.NodeID
	}
	require.Len(t, ids, 7)
	s := &similarEnv{env: env, ids: ids}
	// e stays unembedded; y uses another model only when a test seeds it.
	s.seed(t, "test", "m1", map[string][]float32{
		"a": {1, 0, 0, 0},
		"b": {0.8, 0.6, 0, 0},
		"c": {0, 1, 0, 0},
		"d": {-1, 0, 0, 0},
		"x": {0, 0, 1, 0},
	})
	return s
}

func (s *similarEnv) seed(t *testing.T, provider, model string, vectors map[string][]float32) {
	t.Helper()
	seedOntologyNodeVectors(t, s.env.store, provider, model, func(yield func(nodeID, notePath string, vec []float32)) {
		for stem, vec := range vectors {
			dir := "claims/"
			if stem == "x" || stem == "y" {
				dir = "concepts/"
			}
			yield(s.ids[stem], dir+stem+".md", vec)
		}
	})
}

// seedOntologyNodeVectors writes ordinal-0 node_body chunks, vectors, and
// embedding state, as the ontology embedding syncer does.
func seedOntologyNodeVectors(t testing.TB, store *semdb.Store, provider, model string, each func(func(nodeID, notePath string, vec []float32))) {
	t.Helper()
	ctx := context.Background()
	var owners []string
	var chunks []codeanchor.IntelChunk
	var states []codeanchor.IntelOntologyNodeEmbeddingState
	vectors := map[string]embeddings.Embedding{}
	each(func(nodeID, notePath string, vec []float32) {
		chunkID := codeanchor.IntelChunkID(nodeID, 0, embeddings.GranularityOntologyNodeBody)
		owners = append(owners, nodeID)
		chunks = append(chunks, codeanchor.IntelChunk{ChunkID: chunkID, OwnerID: nodeID, OwnerType: embeddings.OntologyNodeOwnerType, Granularity: embeddings.GranularityOntologyNodeBody, ContentHash: "h", UpdatedAt: 1})
		states = append(states, codeanchor.IntelOntologyNodeEmbeddingState{ChunkID: chunkID, NodeID: nodeID, NotePath: notePath, NodeKind: "note", ChunkGranularity: embeddings.GranularityOntologyNodeBody, Provider: provider, Model: model, UpdatedAt: 1})
		vectors[chunkID] = vec
	})
	require.NoError(t, store.ReplaceIntelChunks(ctx, owners, chunks))
	require.NoError(t, store.UpsertEmbeddings(ctx, vectors))
	require.NoError(t, store.UpsertOntologyNodeEmbeddingStates(ctx, states))
}

type similarRow struct {
	Seed, Target, Group string
	Score               float64
	Margin              *float64
}

type similarOut struct {
	Matches           []similarRow
	UnembeddedCount   int
	UnembeddedNodeIDs []string
	Truncated         bool
	Provider, Model   *string
	Dimensions        *int
	SeedCount         int
	CandidateCount    int
}

func (s *similarEnv) run(t *testing.T, args string) (similarOut, []Error) {
	t.Helper()
	return runSimilarNodes(t, s.env, s.env.deps(nil), args, s.stems())
}

func (s *similarEnv) stems() map[string]string {
	out := map[string]string{}
	for stem, id := range s.ids {
		out[id] = stem
		dir := "claims/"
		if stem == "x" || stem == "y" {
			dir = "concepts/"
		}
		out["note:"+dir+stem+".md"] = stem
	}
	return out
}

func runSimilarNodes(t *testing.T, env *queryTestEnv, deps Deps, args string, stems map[string]string) (similarOut, []Error) {
	t.Helper()
	query := `{ similarNodes(` + args + `) { matches { seedNodeId seedPath targetNodeId targetPath groupLabel score margin } unembeddedCount unembeddedNodeIds truncated provider model dimensions seedCount candidateCount } }`
	prepared, errs := Prepare(env.execSchema, query)
	if len(errs) > 0 {
		return similarOut{}, errs
	}
	result := Execute(context.Background(), deps, env.schema, prepared)
	if len(result.Errors) > 0 {
		return similarOut{}, result.Errors
	}
	var decoded struct {
		Data struct {
			SimilarNodes struct {
				Matches []struct {
					SeedNodeID, SeedPath     string
					TargetNodeID, TargetPath *string
					GroupLabel               *string
					Score                    float64
					Margin                   *float64
				}
				UnembeddedCount   int
				UnembeddedNodeIDs []string `json:"unembeddedNodeIds"`
				Truncated         bool
				Provider, Model   *string
				Dimensions        *int
				SeedCount         int
				CandidateCount    int
			}
		}
	}
	encoded, err := json.Marshal(result)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(encoded, &decoded))
	got := decoded.Data.SimilarNodes
	out := similarOut{UnembeddedCount: got.UnembeddedCount, Truncated: got.Truncated, Provider: got.Provider, Model: got.Model, Dimensions: got.Dimensions, SeedCount: got.SeedCount, CandidateCount: got.CandidateCount, Matches: []similarRow{}}
	for _, id := range got.UnembeddedNodeIDs {
		out.UnembeddedNodeIDs = append(out.UnembeddedNodeIDs, stems[id])
	}
	for _, m := range got.Matches {
		row := similarRow{Seed: stems[m.SeedNodeID], Score: math.Round(m.Score*1e4) / 1e4, Margin: m.Margin}
		require.True(t, strings.HasSuffix(m.SeedPath, "/"+row.Seed+".md"), m.SeedPath)
		if m.TargetNodeID != nil {
			row.Target = stems[*m.TargetNodeID]
			require.True(t, strings.HasSuffix(*m.TargetPath, "/"+row.Target+".md"), *m.TargetPath)
		}
		if m.GroupLabel != nil {
			row.Group = *m.GroupLabel
		}
		if row.Margin != nil {
			rounded := math.Round(*row.Margin*1e4) / 1e4
			row.Margin = &rounded
		}
		out.Matches = append(out.Matches, row)
	}
	return out, nil
}

func (s *similarEnv) idList(stems ...string) string {
	quoted := make([]string, len(stems))
	for i, stem := range stems {
		id := s.ids[stem]
		if id == "" {
			id = stem // an ID that is no node
		}
		quoted[i] = fmt.Sprintf("%q", id)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

func ptr[T any](v T) *T { return &v }

// byStems orders rows by score, then stems, since native node IDs order the
// engine's ties; undirected also writes each pair with its lower stem first.
func byStems(rows []similarRow, undirected bool) []similarRow {
	out := slices.Clone(rows)
	for i, row := range out {
		if undirected && row.Target < row.Seed {
			out[i].Seed, out[i].Target = row.Target, row.Seed
		}
	}
	slices.SortFunc(out, func(a, b similarRow) int {
		return cmp.Or(cmp.Compare(b.Score, a.Score), cmp.Compare(a.Seed, b.Seed), cmp.Compare(a.Target, b.Target))
	})
	return out
}

func TestSimilarPairsOrderAndDedup(t *testing.T) {
	vecs := map[string][]float32{
		"a": {1, 0, 0, 0},
		"b": unitVector([]float32{0.8, 0.6, 0, 0}),
		"c": {0, 1, 0, 0},
		"d": {-1, 0, 0, 0},
	}
	ids := []string{"a", "b", "c", "d"}
	round := func(rows []similarMatch) []similarMatch {
		for i := range rows {
			rows[i].score = math.Round(rows[i].score*1e4) / 1e4
		}
		return rows
	}
	got, err := similarPairs(context.Background(), vecs, ids, ids, 10, -1)
	require.NoError(t, err)
	require.Equal(t, []similarMatch{
		{seed: "a", target: "b", score: 0.8},
		{seed: "b", target: "c", score: 0.6},
		{seed: "a", target: "c", score: 0},
		{seed: "c", target: "d", score: 0},
		{seed: "b", target: "d", score: -0.8},
		{seed: "a", target: "d", score: -1},
	}, round(got))

	// Per-seed topK runs before undirected dedup: b's best is a, so c's best
	// (b) stays oriented c -> b, and d keeps its best even at a score of 0.
	got, err = similarPairs(context.Background(), vecs, ids, ids, 1, -1)
	require.NoError(t, err)
	require.Equal(t, []similarMatch{
		{seed: "a", target: "b", score: 0.8},
		{seed: "c", target: "b", score: 0.6},
		{seed: "d", target: "c", score: 0},
	}, round(got))

	// Seeds that are not candidates score one way only.
	got, err = similarPairs(context.Background(), vecs, []string{"a", "d"}, []string{"a", "b"}, 10, -0.9)
	require.NoError(t, err)
	require.Equal(t, []similarMatch{{seed: "a", target: "b", score: 0.8}, {seed: "d", target: "b", score: -0.8}}, round(got))
	require.Equal(t, 3, pairDotCount([]string{"a", "d"}, []string{"a", "b"}))
	require.Equal(t, 6, pairDotCount(ids, ids))
}

func TestSimilarNodesSelfPairsByType(t *testing.T) {
	s := newSimilarEnv(t)

	got, errs := s.run(t, `type: "Claim"`)
	require.Empty(t, errs)
	got.Matches = byStems(got.Matches, true)
	require.Equal(t, similarOut{
		Matches: []similarRow{
			{Seed: "a", Target: "b", Score: 0.8},
			{Seed: "b", Target: "c", Score: 0.6},
			{Seed: "a", Target: "c", Score: 0},
			{Seed: "c", Target: "d", Score: 0},
			{Seed: "b", Target: "d", Score: -0.8},
			{Seed: "a", Target: "d", Score: -1},
		},
		UnembeddedCount: 1, UnembeddedNodeIDs: []string{"e"},
		Provider: ptr("test"), Model: ptr("m1"), Dimensions: ptr(4),
		SeedCount: 5, CandidateCount: 5,
	}, got)

	got, errs = s.run(t, `type: "Claim", minScore: 0.5, first: 1`)
	require.Empty(t, errs)
	require.Equal(t, []similarRow{{Seed: "a", Target: "b", Score: 0.8}}, byStems(got.Matches, true))
	require.True(t, got.Truncated)
}

func TestSimilarNodesPairSelection(t *testing.T) {
	s := newSimilarEnv(t)

	// Explicit seeds against the type and filters selection, across types.
	got, errs := s.run(t, `seedNodeIds: `+s.idList("x", "c")+`, type: "Claim", filters: [{field: "kind", value: "risk"}]`)
	require.Empty(t, errs)
	require.Equal(t, []similarRow{
		{Seed: "c", Target: "b", Score: 0.6},
		{Seed: "c", Target: "a", Score: 0},
		{Seed: "x", Target: "a", Score: 0},
		{Seed: "x", Target: "b", Score: 0},
	}, byStems(got.Matches, false))
	require.Equal(t, 2, got.SeedCount)
	require.Equal(t, 2, got.CandidateCount)

	// Filter-selected seeds against explicit candidates; unknown IDs count as unembedded.
	got, errs = s.run(t, `type: "Claim", filters: [{field: "kind", value: "risk"}], candidateNodeIds: `+s.idList("c", "nope"))
	require.Empty(t, errs)
	require.Equal(t, []similarRow{{Seed: "b", Target: "c", Score: 0.6}, {Seed: "a", Target: "c", Score: 0}}, got.Matches)
	require.Equal(t, 1, got.UnembeddedCount)
	require.Equal(t, []string{""}, got.UnembeddedNodeIDs) // "nope" maps to no stem

	// Explicit seeds alone pair with each other.
	got, errs = s.run(t, `seedNodeIds: `+s.idList("a", "b", "e"))
	require.Empty(t, errs)
	require.Equal(t, []similarRow{{Seed: "a", Target: "b", Score: 0.8}}, byStems(got.Matches, true))
	require.Equal(t, []string{"e"}, got.UnembeddedNodeIDs)
}

func TestSimilarNodesGroupCentroids(t *testing.T) {
	s := newSimilarEnv(t)

	got, errs := s.run(t, `seedNodeIds: `+s.idList("a", "c")+`, topK: 1, groups: [
		{label: "ab", memberNodeIds: `+s.idList("a", "b")+`},
		{label: "x", memberNodeIds: [], anchorNodeId: "`+s.ids["x"]+`", anchorWeight: 1},
		{label: "empty", memberNodeIds: `+s.idList("e")+`}]`)
	require.Empty(t, errs)
	// ab's centroid is norm(1.8, 0.6): a scores 0.9487 against it, c 0.3162;
	// x scores 0 for both. empty has no embedded member, so it is not scorable.
	require.Equal(t, []similarRow{
		{Seed: "a", Group: "ab", Score: 0.9487, Margin: ptr(0.9487)},
		{Seed: "c", Group: "ab", Score: 0.3162, Margin: ptr(0.3162)},
	}, got.Matches)
	require.Equal(t, 3, got.CandidateCount)
	require.Equal(t, []string{"e"}, got.UnembeddedNodeIDs)

	// Type-selected seeds; one scorable group leaves margin null.
	got, errs = s.run(t, `type: "Claim", filters: [{field: "kind", value: "risk"}], groups: [{label: "c", memberNodeIds: `+s.idList("c")+`}]`)
	require.Empty(t, errs)
	require.Equal(t, []similarRow{{Seed: "b", Group: "c", Score: 0.6}, {Seed: "a", Group: "c", Score: 0}}, got.Matches)
}

func TestGroupCentroidBlendsAnchor(t *testing.T) {
	vecs := map[string][]float32{"m": unitVector([]float32{0, 1, 0}), "x": unitVector([]float32{0, 0, 1})}
	blend := groupCentroid(vecs, similarityGroup{members: []string{"m"}, anchor: "x", anchorWeight: 0.3}, 3)
	want := unitVector([]float32{0, 0.7, 0.3})
	for i := range want {
		require.InDelta(t, want[i], blend[i], 1e-6)
	}
	require.Equal(t, vecs["m"], groupCentroid(vecs, similarityGroup{members: []string{"m"}, anchor: "x"}, 3), "weight 0 ignores the anchor")
	require.Equal(t, vecs["x"], groupCentroid(vecs, similarityGroup{anchor: "x", anchorWeight: 0.3}, 3), "no members falls back to the anchor")
	require.Nil(t, groupCentroid(vecs, similarityGroup{members: []string{"gone"}}, 3))
}

func TestSimilarNodesErrors(t *testing.T) {
	s := newSimilarEnv(t)
	s.seed(t, "test", "m2", map[string][]float32{"y": {0, 0, 0, 1}})
	ids := func(offset, n int) string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprintf("n%d", offset+i)
		}
		return s.idList(out...)
	}
	groups := func(n, members int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, `{label: "g%d", memberNodeIds: %s},`, i, ids(0, members))
		}
		return "[" + b.String() + "]"
	}
	for name, tc := range map[string]struct{ args, want string }{
		"no type":         {`topK: 3`, "type is required"},
		"unknown type":    {`type: "Nope"`, `type "Nope" has no typed root`},
		"residual filter": {`type: "Claim", filters: [{field: "kind", op: contains, value: "ri"}]`, "cannot be evaluated from the index"},
		"both targets":    {`type: "Claim", candidateNodeIds: [], groups: []`, "not both"},
		"unused type":     {`type: "Claim", seedNodeIds: [], candidateNodeIds: []`, "select nothing"},
		"topK":            {`type: "Claim", topK: 5001`, "topK must be between 1 and 5000"},
		"minScore":        {`type: "Claim", minScore: -1.5`, "minScore must be between -1 and 1"},
		"first":           {`type: "Claim", first: 50001`, "first must be <= 50000"},
		"anchorWeight":    {`seedNodeIds: [], groups: [{label: "g", memberNodeIds: [], anchorWeight: 2}]`, "anchorWeight must be between 0 and 1"},
		"duplicate label": {`seedNodeIds: [], groups: [{label: "g", memberNodeIds: []}, {label: "g", memberNodeIds: []}]`, `label "g" repeats`},
		"mixed models":    {`seedNodeIds: ` + s.idList("a", "y"), "mix embedding models [test/m1/4 (1 nodes), test/m2/4 (1 nodes)]"},
		"seeds":           {`seedNodeIds: ` + ids(0, 2001) + `, groups: []`, "2001 seeds exceed the limit of 2000"},
		"nodes":           {`seedNodeIds: ` + ids(0, 1) + `, candidateNodeIds: ` + ids(0, 5001), "5001 distinct nodes exceed the limit of 5000"},
		"groups":          {`seedNodeIds: [], groups: ` + groups(501, 0), "501 groups exceed the limit of 500"},
		"member refs":     {`seedNodeIds: [], groups: ` + groups(5, 4001), "20005 group member references exceed the limit of 20000"},
		"dots":            {`seedNodeIds: ` + ids(0, 1500) + `, candidateNodeIds: ` + ids(1500, 1500), "2250000 dot products exceed the limit of 2000000"},
	} {
		t.Run(name, func(t *testing.T) {
			_, errs := s.run(t, tc.args)
			require.Len(t, errs, 1)
			require.Contains(t, errs[0].Message, tc.want)
		})
	}

	// 2,000 self-paired seeds are 1,999,000 dot products: inside the cap.
	_, errs := s.run(t, `seedNodeIds: `+ids(0, 2000))
	require.Empty(t, errs)

	prior := similarNodesMaxDots
	similarNodesMaxDots = 5
	t.Cleanup(func() { similarNodesMaxDots = prior })
	_, errs = s.run(t, `type: "Claim"`)
	require.Len(t, errs, 1)
	require.Contains(t, errs[0].Message, "10 dot products exceed the limit of 5")
}

type vectorlessStore struct{ Store }

func TestSimilarNodesReportsUnavailableVectors(t *testing.T) {
	s := newSimilarEnv(t)
	deps := s.env.deps(nil)
	deps.Store = vectorlessStore{deps.Store}
	_, errs := runSimilarNodes(t, s.env, deps, `type: "Claim"`, s.stems())
	require.Len(t, errs, 1)
	require.Contains(t, errs[0].Message, "SEMANTIC_UNAVAILABLE")
	require.Equal(t, "SEMANTIC_UNAVAILABLE", errs[0].Extensions["code"])
	require.Equal(t, []string{"similarNodes"}, errs[0].Path)
}

func TestSimilarNodesAcceptsGraphQLNoteNodeIDs(t *testing.T) {
	s := newSimilarEnv(t)
	runRaw := func(args string) (struct {
		Matches []struct {
			SeedNodeID   string  `json:"seedNodeId"`
			SeedPath     string  `json:"seedPath"`
			TargetNodeID *string `json:"targetNodeId"`
			GroupLabel   *string `json:"groupLabel"`
			Score        float64 `json:"score"`
		} `json:"matches"`
		UnembeddedCount   int      `json:"unembeddedCount"`
		UnembeddedNodeIDs []string `json:"unembeddedNodeIds"`
		SeedCount         int      `json:"seedCount"`
	}, []Error) {
		q := `{ similarNodes(` + args + `) { matches { seedNodeId seedPath targetNodeId groupLabel score } unembeddedCount unembeddedNodeIds seedCount } }`
		prepared, perrs := Prepare(s.env.execSchema, q)
		require.Empty(t, perrs)
		res := Execute(context.Background(), s.env.deps(nil), s.env.schema, prepared)
		var decoded struct {
			Data struct {
				SimilarNodes struct {
					Matches []struct {
						SeedNodeID   string  `json:"seedNodeId"`
						SeedPath     string  `json:"seedPath"`
						TargetNodeID *string `json:"targetNodeId"`
						GroupLabel   *string `json:"groupLabel"`
						Score        float64 `json:"score"`
					} `json:"matches"`
					UnembeddedCount   int      `json:"unembeddedCount"`
					UnembeddedNodeIDs []string `json:"unembeddedNodeIds"`
					SeedCount         int      `json:"seedCount"`
				} `json:"similarNodes"`
			} `json:"data"`
		}
		b, err := json.Marshal(res)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(b, &decoded))
		return decoded.Data.SimilarNodes, res.Errors
	}

	// Pair mode using GraphQL's "note:<path>" nodeIds (as returned by Claim.nodeId), including an unembedded note.
	out, errs := runRaw(`seedNodeIds: ["note:claims/a.md", "note:claims/b.md", "note:claims/e.md"], topK: 5, minScore: -1.0`)
	require.Empty(t, errs)
	require.Equal(t, 3, out.SeedCount)
	require.Equal(t, 1, out.UnembeddedCount)
	require.Equal(t, []string{"note:claims/e.md"}, out.UnembeddedNodeIDs)
	require.Len(t, out.Matches, 1)
	require.NotNil(t, out.Matches[0].TargetNodeID)
	require.ElementsMatch(t, []string{"note:claims/a.md", "note:claims/b.md"}, []string{out.Matches[0].SeedNodeID, *out.Matches[0].TargetNodeID})
	require.InDelta(t, 0.8, out.Matches[0].Score, 1e-6)

	// Group centroid mode using "note:<path>" for seeds, members, and cross-type Concept anchor.
	out, errs = runRaw(`seedNodeIds: ["note:claims/b.md"], groups: [{label: "g1", memberNodeIds: ["note:claims/a.md"], anchorNodeId: "note:concepts/x.md", anchorWeight: 0.3}], topK: 2`)
	require.Empty(t, errs)
	require.Equal(t, 0, out.UnembeddedCount)
	require.Len(t, out.Matches, 1)
	require.Equal(t, "note:claims/b.md", out.Matches[0].SeedNodeID)
	require.NotNil(t, out.Matches[0].GroupLabel)
	require.Equal(t, "g1", *out.Matches[0].GroupLabel)
	require.Greater(t, out.Matches[0].Score, 0.5)

	// S11: filter-selected batch returns the exact same canonical GraphQL note nodeId as explicit seedNodeIds.
	filteredOut, ferrs := runRaw(`type: "Claim", filters: [{field: "kind", op: eq, value: "risk"}], topK: 5, minScore: -1.0`)
	require.Empty(t, ferrs)
	require.Len(t, filteredOut.Matches, 1)
	require.Equal(t, "note:claims/a.md", filteredOut.Matches[0].SeedNodeID)
	require.NotNil(t, filteredOut.Matches[0].TargetNodeID)
	require.Equal(t, "note:claims/b.md", *filteredOut.Matches[0].TargetNodeID)
}

func TestSimilarNodesCoercesJSONNumberAnchorWeightAndClampsCosine(t *testing.T) {
	s := newSimilarEnv(t)
	// S2: CLI decodes GraphQL variables with json.Decoder.UseNumber(), leaving nested anchorWeight as json.Number.
	q := `query($seeds: [String!], $groups: [SimilarityGroupInput!]) { similarNodes(seedNodeIds: $seeds, groups: $groups, topK: 5, minScore: -1.0) { matches { seedNodeId groupLabel score } } }`
	varsJSON := `{"seeds":["note:claims/b.md"],"groups":[{"label":"blended","memberNodeIds":["note:claims/a.md"],"anchorNodeId":"note:concepts/x.md","anchorWeight":0.3},{"label":"anchor-only","memberNodeIds":[],"anchorNodeId":"note:concepts/x.md","anchorWeight":0.3}]}`
	dec := json.NewDecoder(strings.NewReader(varsJSON))
	dec.UseNumber()
	var vars map[string]any
	require.NoError(t, dec.Decode(&vars))

	prepared, perrs := PrepareWithVariables(s.env.execSchema, q, vars)
	require.Empty(t, perrs)
	res := Execute(context.Background(), s.env.deps(nil), s.env.schema, prepared)
	require.Empty(t, res.Errors)
	b, err := json.Marshal(res)
	require.NoError(t, err)
	var decoded struct {
		Data struct {
			SimilarNodes struct {
				Matches []struct {
					SeedNodeID string  `json:"seedNodeId"`
					GroupLabel string  `json:"groupLabel"`
					Score      float64 `json:"score"`
				} `json:"matches"`
			} `json:"similarNodes"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(b, &decoded))
	byGroup := map[string]float64{}
	for _, m := range decoded.Data.SimilarNodes.Matches {
		byGroup[m.GroupLabel] = m.Score
	}
	// anchorWeight=0.3 blends norm(0.3*(0,0,1,0) + 0.7*(1,0,0,0)); dot with b=(0.8,0.6,0,0) is 0.8*0.7/sqrt(0.49+0.09) ≈ 0.7353.
	// Without json.Number coercion, anchorWeight fell back to 0 so score was 0.8 and anchor-only was dropped.
	require.InDelta(t, 0.8*0.7/math.Sqrt(0.49+0.09), byGroup["blended"], 1e-4)
	require.Contains(t, byGroup, "anchor-only")
	require.InDelta(t, 0.0, byGroup["anchor-only"], 1e-6)

	// S13: antipodal float32 unit vectors like [1, 7] and [-1, -7] must clamp to -1 and stay included at minScore: -1.
	u := unitVector([]float32{1, 7})
	neg := unitVector([]float32{-1, -7})
	require.GreaterOrEqual(t, dot(u, neg), float32(-1))
	require.LessOrEqual(t, dot(u, u), float32(1))

	// Greptile P1: explicit seedNodeIds / groups also reject non-empty ReadOverlay staged edits.
	deps := s.env.deps(nil)
	deps.ReadOverlay = &ReadOverlay{
		SourceFormat:         "markdown",
		UpdatedContentByPath: map[string]string{"claims/a.md": "---\ntype: Claim\nkind: risk\n---\n# Edited\n"},
		Status:               "dirty",
	}
	overlayPrepared, operrs := Prepare(s.env.execSchema, `{ similarNodes(seedNodeIds: ["note:claims/a.md", "note:claims/b.md"], topK: 5) { matches { seedNodeId score } } }`)
	require.Empty(t, operrs)
	overlayRes := Execute(context.Background(), deps, s.env.schema, overlayPrepared)
	require.NotEmpty(t, overlayRes.Errors)
	require.Contains(t, overlayRes.Errors[0].Message, "staged edits")
}
