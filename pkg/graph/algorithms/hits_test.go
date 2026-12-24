package algorithms

import (
	"fmt"
	"math"
	"math/big"
	"math/rand"
	"testing"

	"github.com/stretchr/testify/require"
)

var benchmarkHITSSink HITSResult

func buildReproHITSGraph() map[string]map[string]struct{} {
	const n = 5000
	names := make([]string, n)
	adj := make(map[string]map[string]struct{}, n)
	for i := 0; i < n; i++ {
		names[i] = fmt.Sprint(i)
		adj[names[i]] = make(map[string]struct{}, 3)
	}
	for i := 0; i < n; i++ {
		adj[names[i]][names[(i+1)%n]] = struct{}{}
		adj[names[i]][names[(i+7)%n]] = struct{}{}
	}
	adj[names[123]][names[125]] = struct{}{}
	return adj
}

// referenceHITSBigFloat implements Kleinberg's 30-iteration alternating
// authority-then-hub L2-normalized HITS algorithm in 256-bit floating point as
// an independent numerical reference.
func referenceHITSBigFloat(adj map[string]map[string]struct{}, iterations int) HITSResult {
	const prec = 256
	n := len(adj)
	if n == 0 {
		return HITSResult{
			Hubs:        map[string]float64{},
			Authorities: map[string]float64{},
		}
	}

	newBF := func(v float64) *big.Float {
		return new(big.Float).SetPrec(prec).SetFloat64(v)
	}

	nodes := make([]string, 0, n)
	for node := range adj {
		nodes = append(nodes, node)
	}

	hub := make(map[string]*big.Float, n)
	auth := make(map[string]*big.Float, n)
	for _, node := range nodes {
		hub[node] = newBF(1)
		auth[node] = newBF(1)
	}

	for iter := 0; iter < iterations; iter++ {
		newAuth := make(map[string]*big.Float, n)
		for _, node := range nodes {
			newAuth[node] = newBF(0)
		}
		for _, src := range nodes {
			for dst := range adj[src] {
				if cur, ok := newAuth[dst]; ok {
					cur.Add(cur, hub[src])
				}
			}
		}

		newHub := make(map[string]*big.Float, n)
		for _, src := range nodes {
			sum := newBF(0)
			for dst := range adj[src] {
				if a, ok := newAuth[dst]; ok {
					sum.Add(sum, a)
				}
			}
			newHub[src] = sum
		}

		authNormSq := newBF(0)
		hubNormSq := newBF(0)
		sq := new(big.Float).SetPrec(prec)
		for _, node := range nodes {
			sq.Mul(newAuth[node], newAuth[node])
			authNormSq.Add(authNormSq, sq)
			sq.Mul(newHub[node], newHub[node])
			hubNormSq.Add(hubNormSq, sq)
		}

		if authNormSq.Sign() > 0 {
			authNorm := new(big.Float).SetPrec(prec).Sqrt(authNormSq)
			for _, node := range nodes {
				newAuth[node].Quo(newAuth[node], authNorm)
			}
		}
		if hubNormSq.Sign() > 0 {
			hubNorm := new(big.Float).SetPrec(prec).Sqrt(hubNormSq)
			for _, node := range nodes {
				newHub[node].Quo(newHub[node], hubNorm)
			}
		}

		auth = newAuth
		hub = newHub
	}

	resHubs := make(map[string]float64, n)
	resAuth := make(map[string]float64, n)
	for _, node := range nodes {
		resHubs[node], _ = hub[node].Float64()
		resAuth[node], _ = auth[node].Float64()
	}
	return HITSResult{Hubs: resHubs, Authorities: resAuth}
}

func requireHITSBitEqual(t *testing.T, want, got HITSResult) {
	t.Helper()
	require.Len(t, got.Hubs, len(want.Hubs))
	require.Len(t, got.Authorities, len(want.Authorities))
	for node, wantHub := range want.Hubs {
		gotHub, ok := got.Hubs[node]
		require.True(t, ok, "missing hub key %q", node)
		require.Equalf(t, math.Float64bits(wantHub), math.Float64bits(gotHub),
			"hub score drifted for %q: want %.17g, got %.17g (diff %.3e)",
			node, wantHub, gotHub, math.Abs(wantHub-gotHub))
	}
	for node, wantAuth := range want.Authorities {
		gotAuth, ok := got.Authorities[node]
		require.True(t, ok, "missing authority key %q", node)
		require.Equalf(t, math.Float64bits(wantAuth), math.Float64bits(gotAuth),
			"authority score drifted for %q: want %.17g, got %.17g (diff %.3e)",
			node, wantAuth, gotAuth, math.Abs(wantAuth-gotAuth))
	}
}

func TestComputeHITS_CornerCases(t *testing.T) {
	t.Parallel()

	t.Run("nil and empty graphs", func(t *testing.T) {
		for _, adj := range []map[string]map[string]struct{}{nil, {}} {
			res := ComputeHITS(adj)
			require.NotNil(t, res.Hubs)
			require.NotNil(t, res.Authorities)
			require.Empty(t, res.Hubs)
			require.Empty(t, res.Authorities)
		}
	})

	t.Run("isolated nodes only", func(t *testing.T) {
		adj := map[string]map[string]struct{}{
			"a": nil,
			"b": {},
			"c": nil,
		}
		res := ComputeHITS(adj)
		require.Equal(t, map[string]float64{"a": 0, "b": 0, "c": 0}, res.Hubs)
		require.Equal(t, map[string]float64{"a": 0, "b": 0, "c": 0}, res.Authorities)
	})

	t.Run("single self loop", func(t *testing.T) {
		adj := map[string]map[string]struct{}{
			"self": {"self": {}},
		}
		res := ComputeHITS(adj)
		require.InDelta(t, 1.0, res.Hubs["self"], 1e-12)
		require.InDelta(t, 1.0, res.Authorities["self"], 1e-12)
	})

	t.Run("star hub to target-only sinks", func(t *testing.T) {
		adj := map[string]map[string]struct{}{
			"hub": {"a1": {}, "a2": {}, "a3": {}},
			"a1":  nil,
			"a2":  {},
			"a3":  nil,
		}
		res := ComputeHITS(adj)
		invSqrt3 := 1.0 / math.Sqrt(3)
		require.InDelta(t, 1.0, res.Hubs["hub"], 1e-12)
		require.Equal(t, 0.0, res.Authorities["hub"])
		for _, sink := range []string{"a1", "a2", "a3"} {
			require.Equal(t, 0.0, res.Hubs[sink])
			require.InDelta(t, invSqrt3, res.Authorities[sink], 1e-12)
		}
	})

	t.Run("reverse star hubs to single target-only sink", func(t *testing.T) {
		adj := map[string]map[string]struct{}{
			"h1":   {"auth": {}},
			"h2":   {"auth": {}},
			"h3":   {"auth": {}},
			"auth": {},
		}
		res := ComputeHITS(adj)
		invSqrt3 := 1.0 / math.Sqrt(3)
		require.Equal(t, 0.0, res.Hubs["auth"])
		require.InDelta(t, 1.0, res.Authorities["auth"], 1e-12)
		for _, h := range []string{"h1", "h2", "h3"} {
			require.InDelta(t, invSqrt3, res.Hubs[h], 1e-12)
			require.Equal(t, 0.0, res.Authorities[h])
		}
	})

	t.Run("dangling targets absent from adjacency keys", func(t *testing.T) {
		onlyDangling := map[string]map[string]struct{}{
			"a": {"ghost": {}},
		}
		res := ComputeHITS(onlyDangling)
		require.Equal(t, map[string]float64{"a": 0}, res.Hubs)
		require.Equal(t, map[string]float64{"a": 0}, res.Authorities)

		mixed := map[string]map[string]struct{}{
			"hub":  {"sink": {}, "ghost": {}},
			"sink": nil,
			"iso":  {},
		}
		res = ComputeHITS(mixed)
		require.Len(t, res.Hubs, 3)
		require.Len(t, res.Authorities, 3)
		require.NotContains(t, res.Hubs, "ghost")
		require.NotContains(t, res.Authorities, "ghost")
		require.InDelta(t, 1.0, res.Hubs["hub"], 1e-12)
		require.Equal(t, 0.0, res.Authorities["hub"])
		require.Equal(t, 0.0, res.Hubs["sink"])
		require.InDelta(t, 1.0, res.Authorities["sink"], 1e-12)
		require.Equal(t, 0.0, res.Hubs["iso"])
		require.Equal(t, 0.0, res.Authorities["iso"])
	})
}

func TestComputeHITS_MatchesIndependentReference(t *testing.T) {
	t.Parallel()

	rng := rand.New(rand.NewSource(42))
	const n = 200
	names := make([]string, n)
	adj := make(map[string]map[string]struct{}, n)
	for i := 0; i < n; i++ {
		names[i] = fmt.Sprintf("doc-%03d.md", i)
		adj[names[i]] = make(map[string]struct{})
	}
	// Mix hubs, target-only sinks, isolated nodes, cycles, self-loops, and a dangling target.
	for i := 0; i < n; i++ {
		if i%17 == 0 {
			continue // isolated or target-only
		}
		deg := 1 + rng.Intn(8)
		for e := 0; e < deg; e++ {
			dst := rng.Intn(n)
			if dst%19 == 0 {
				continue // keep some nodes isolated
			}
			adj[names[i]][names[dst]] = struct{}{}
		}
	}
	adj[names[1]]["absent-target.md"] = struct{}{}
	adj[names[2]][names[2]] = struct{}{}

	want := referenceHITSBigFloat(adj, 30)
	got := ComputeHITS(adj)

	require.Len(t, got.Hubs, len(want.Hubs))
	require.Len(t, got.Authorities, len(want.Authorities))

	var hubNormSq, authNormSq float64
	for _, name := range names {
		h := got.Hubs[name]
		a := got.Authorities[name]
		require.False(t, math.IsNaN(h) || math.IsInf(h, 0), "non-finite hub for %s", name)
		require.False(t, math.IsNaN(a) || math.IsInf(a, 0), "non-finite auth for %s", name)
		require.GreaterOrEqual(t, h, 0.0)
		require.GreaterOrEqual(t, a, 0.0)
		require.InDelta(t, want.Hubs[name], h, 1e-12, "hub mismatch for %s", name)
		require.InDelta(t, want.Authorities[name], a, 1e-12, "authority mismatch for %s", name)
		hubNormSq += h * h
		authNormSq += a * a
	}
	require.InDelta(t, 1.0, math.Sqrt(hubNormSq), 1e-12)
	require.InDelta(t, 1.0, math.Sqrt(authNormSq), 1e-12)
}

func TestComputeHITS_DeterministicRepeatAndPermutations(t *testing.T) {
	t.Parallel()

	t.Run("repeated calls on 5000-node repro graph are bit-for-bit identical", func(t *testing.T) {
		adj := buildReproHITSGraph()
		baseline := ComputeHITS(adj)
		for run := 1; run < 4; run++ {
			got := ComputeHITS(adj)
			requireHITSBitEqual(t, baseline, got)
		}
	})

	t.Run("map insertion order permutations are bit-for-bit identical", func(t *testing.T) {
		const n = 250
		type edge struct{ u, v int }
		rng := rand.New(rand.NewSource(99))
		names := make([]string, n)
		for i := 0; i < n; i++ {
			names[i] = fmt.Sprintf("n-%d", i)
		}
		var edges []edge
		for i := 0; i < n; i++ {
			if i%15 == 0 {
				continue
			}
			deg := 1 + rng.Intn(7)
			for e := 0; e < deg; e++ {
				edges = append(edges, edge{i, rng.Intn(n)})
			}
		}

		buildPermuted := func(seed int64) map[string]map[string]struct{} {
			r := rand.New(rand.NewSource(seed))
			nodePerm := r.Perm(n)
			edgePerm := r.Perm(len(edges))
			adj := make(map[string]map[string]struct{}, n)
			for _, idx := range nodePerm {
				adj[names[idx]] = make(map[string]struct{})
			}
			for _, eIdx := range edgePerm {
				e := edges[eIdx]
				adj[names[e.u]][names[e.v]] = struct{}{}
			}
			return adj
		}

		baseline := ComputeHITS(buildPermuted(1))
		for seed := int64(2); seed <= 6; seed++ {
			got := ComputeHITS(buildPermuted(seed))
			requireHITSBitEqual(t, baseline, got)
		}
	})

	t.Run("node relabeling permutation preserves scores within floating error", func(t *testing.T) {
		const n = 150
		rng := rand.New(rand.NewSource(77))
		origNames := make([]string, n)
		for i := 0; i < n; i++ {
			origNames[i] = fmt.Sprintf("orig-%03d", i)
		}
		perm := rng.Perm(n)
		relabel := make(map[string]string, n)
		for i := 0; i < n; i++ {
			relabel[origNames[i]] = fmt.Sprintf("perm-%03d", perm[i])
		}

		origAdj := make(map[string]map[string]struct{}, n)
		permAdj := make(map[string]map[string]struct{}, n)
		for _, name := range origNames {
			origAdj[name] = make(map[string]struct{})
			permAdj[relabel[name]] = make(map[string]struct{})
		}
		for i := 0; i < n; i++ {
			if i%13 == 0 {
				continue
			}
			deg := 1 + rng.Intn(6)
			for e := 0; e < deg; e++ {
				j := rng.Intn(n)
				origAdj[origNames[i]][origNames[j]] = struct{}{}
				permAdj[relabel[origNames[i]]][relabel[origNames[j]]] = struct{}{}
			}
		}

		origRes := ComputeHITS(origAdj)
		permRes1 := ComputeHITS(permAdj)
		permRes2 := ComputeHITS(permAdj)
		requireHITSBitEqual(t, permRes1, permRes2)

		for _, name := range origNames {
			mapped := relabel[name]
			require.InDelta(t, origRes.Hubs[name], permRes1.Hubs[mapped], 1e-12, "hub mismatch for %s -> %s", name, mapped)
			require.InDelta(t, origRes.Authorities[name], permRes1.Authorities[mapped], 1e-12, "authority mismatch for %s -> %s", name, mapped)
		}
	})
}

func TestComputeHITS_AllocationBound(t *testing.T) {
	adj := buildReproHITSGraph()
	allocs := testing.AllocsPerRun(3, func() {
		benchmarkHITSSink = ComputeHITS(adj)
	})
	// Dense CSR + reused score buffers should allocate O(1) structures rather than
	// O(iterations * nodes) per-iteration maps.
	require.Less(t, allocs, 200.0, "expected low constant allocation count for 5000-node graph, got %.0f", allocs)
}

func BenchmarkComputeHITS_5000Nodes(b *testing.B) {
	adj := buildReproHITSGraph()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		benchmarkHITSSink = ComputeHITS(adj)
	}
}
