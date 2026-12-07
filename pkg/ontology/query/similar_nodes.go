package query

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
)

// similarityGroup is one on-read centroid: the mean of its members' vectors,
// optionally blended with an anchor node's vector.
type similarityGroup struct {
	label        string
	members      []string
	anchor       string
	anchorWeight float64
}

// similarMatch is one scored seed-to-target (pair mode) or seed-to-group
// (group mode) row. margin is set in group mode when a seed has at least two
// scorable groups.
type similarMatch struct {
	seed, target, group string
	score               float64
	margin              *float64
}

type scoredIndex struct {
	score  float32
	target int32
}

// unitVector returns v scaled to length 1, or nil for an empty or zero vector.
func unitVector(v []float32) []float32 {
	var sum float64
	for _, x := range v {
		sum += float64(x) * float64(x)
	}
	if sum == 0 || math.IsNaN(sum) || math.IsInf(sum, 0) {
		return nil
	}
	inv := float32(1 / math.Sqrt(sum))
	out := make([]float32, len(v))
	for i, x := range v {
		out[i] = x * inv
	}
	return out
}

// dot assumes equal lengths, which the caller's single-dimensions rule holds.
func dot(a, b []float32) float32 {
	b = b[:len(a)]
	var s0, s1, s2, s3 float32
	i := 0
	for ; i+4 <= len(a); i += 4 {
		s0 += a[i] * b[i]
		s1 += a[i+1] * b[i+1]
		s2 += a[i+2] * b[i+2]
		s3 += a[i+3] * b[i+3]
	}
	for ; i < len(a); i++ {
		s0 += a[i] * b[i]
	}
	sum := s0 + s1 + s2 + s3
	return max(float32(-1), min(float32(1), sum))
}

// pairDotCount is the number of distinct unordered {seed, candidate} pairs,
// excluding self-pairs: pairs inside the overlap are evaluated once.
func pairDotCount(seeds, candidates []string) int {
	inSeeds := make(map[string]bool, len(seeds))
	for _, s := range seeds {
		inSeeds[s] = true
	}
	overlap := 0
	for _, c := range candidates {
		if inSeeds[c] {
			overlap++
		}
	}
	return len(seeds)*len(candidates) - overlap - overlap*(overlap-1)/2
}

// similarPairs scores every embedded seed against every embedded candidate
// (never itself) with exact cosine over unit vectors, keeps each seed's topK
// at or above minScore, then drops the reverse of any pair already kept, and
// orders by score descending, seed, then target. A pair inside the
// seed/candidate overlap is computed once and offered to both seeds. Seeds and
// candidates must be sorted and distinct.
func similarPairs(ctx context.Context, vecs map[string][]float32, seeds, candidates []string, topK int, minScore float64) ([]similarMatch, error) {
	// Seeds and targets index one sorted node list, so index order is ID order.
	nodes := distinctSorted(slices.Concat(seeds, candidates))
	pos := make(map[string]int32, len(nodes))
	for i, id := range nodes {
		pos[id] = int32(i)
	}
	seedPos := make(map[string]int, len(seeds))
	for i, s := range seeds {
		seedPos[s] = i
	}
	candVecs := make([][]float32, len(candidates))
	candNode := make([]int32, len(candidates))
	candSeed := make([]int, len(candidates))
	seedIsCand := make([]bool, len(seeds))
	for j, c := range candidates {
		candVecs[j], candNode[j], candSeed[j] = vecs[c], pos[c], -1
		if i, ok := seedPos[c]; ok {
			candSeed[j], seedIsCand[i] = i, true
		}
	}
	threshold := float32(minScore)
	// ponytail: per-seed lists hold every passing score before the topK cut,
	// bounded by twice the dot-product cap; switch to per-seed heaps if memory matters.
	lists := make([][]scoredIndex, len(seeds))
	for i, s := range seeds {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		sv, overlap := vecs[s], seedIsCand[i]
		for j, cv := range candVecs {
			other := candSeed[j]
			if other == i || (overlap && other >= 0 && other < i) {
				continue // self, or computed when the other seed ran
			}
			score := dot(sv, cv)
			if score < threshold {
				continue
			}
			lists[i] = append(lists[i], scoredIndex{score, candNode[j]})
			if overlap && other >= 0 {
				lists[other] = append(lists[other], scoredIndex{score, pos[s]})
			}
		}
	}
	type pairHit struct {
		score        float32
		seed, target int32
	}
	var hits []pairHit
	for i, list := range lists {
		slices.SortFunc(list, func(a, b scoredIndex) int {
			return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(a.target, b.target))
		})
		for _, hit := range list[:min(len(list), topK)] {
			hits = append(hits, pairHit{hit.score, pos[seeds[i]], hit.target})
		}
	}
	// Both directions of a pair share one score, so they sort adjacent here
	// and the lower seed comes first.
	slices.SortFunc(hits, func(a, b pairHit) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(min(a.seed, a.target), min(b.seed, b.target)), cmp.Compare(max(a.seed, a.target), max(b.seed, b.target)), cmp.Compare(a.seed, b.seed))
	})
	hits = slices.CompactFunc(hits, func(a, b pairHit) bool {
		return a.score == b.score && a.seed == b.target && a.target == b.seed
	})
	slices.SortFunc(hits, func(a, b pairHit) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(a.seed, b.seed), cmp.Compare(a.target, b.target))
	})
	out := make([]similarMatch, len(hits))
	for i, hit := range hits {
		out[i] = similarMatch{seed: nodes[hit.seed], target: nodes[hit.target], score: float64(hit.score)}
	}
	return out, nil
}

// groupCentroid returns a group's unit centroid, or nil when it has no
// embedded member and no usable anchor. The member centroid is the unit mean
// of embedded member vectors; an anchor with weight in (0, 1] blends in as
// norm(w*anchor + (1-w)*memberCentroid), or stands alone with no members.
func groupCentroid(vecs map[string][]float32, group similarityGroup, dims int) []float32 {
	mean := make([]float32, dims)
	embedded := 0
	for _, member := range group.members {
		v := vecs[member]
		if v == nil {
			continue
		}
		embedded++
		for i, x := range v {
			mean[i] += x
		}
	}
	var centroid []float32
	if embedded > 0 {
		centroid = unitVector(mean)
	}
	anchor := vecs[group.anchor]
	if anchor == nil || group.anchorWeight <= 0 {
		return centroid
	}
	if centroid == nil {
		return anchor
	}
	w := float32(group.anchorWeight)
	for i := range mean {
		mean[i] = w*anchor[i] + (1-w)*centroid[i]
	}
	return unitVector(mean)
}

// similarGroups scores every embedded seed against every scorable group
// centroid. Each seed keeps its topK groups at or above minScore, and every
// kept row carries the seed's margin: its best score minus its second best
// over all scorable groups, or nil with fewer than two.
func similarGroups(ctx context.Context, vecs map[string][]float32, seeds []string, groups []similarityGroup, dims, topK int, minScore float64) ([]similarMatch, error) {
	type centroid struct {
		label string
		vec   []float32
	}
	centroids := make([]centroid, 0, len(groups))
	for _, group := range groups {
		if vec := groupCentroid(vecs, group, dims); vec != nil {
			centroids = append(centroids, centroid{group.label, vec})
		}
	}
	var out []similarMatch
	scores := make([]scoredIndex, len(centroids))
	for _, s := range seeds {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		sv := vecs[s]
		for g, c := range centroids {
			scores[g] = scoredIndex{dot(sv, c.vec), int32(g)}
		}
		slices.SortFunc(scores, func(a, b scoredIndex) int {
			return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(centroids[a.target].label, centroids[b.target].label))
		})
		var margin *float64
		if len(scores) >= 2 {
			m := float64(scores[0].score) - float64(scores[1].score)
			margin = &m
		}
		for _, hit := range scores[:min(len(scores), topK)] {
			if float64(hit.score) < minScore {
				break
			}
			out = append(out, similarMatch{seed: s, group: centroids[hit.target].label, score: float64(hit.score), margin: margin})
		}
	}
	sortSimilarMatches(out)
	return out, nil
}

func sortSimilarMatches(matches []similarMatch) {
	slices.SortFunc(matches, func(a, b similarMatch) int {
		return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(a.seed, b.seed), cmp.Compare(a.target, b.target), cmp.Compare(a.group, b.group))
	})
}

// similarityGroups reads SimilarityGroupInput values and checks their bounds.
func similarityGroups(raw []any) ([]similarityGroup, error) {
	if len(raw) > similarNodesMaxGroups {
		return nil, fmt.Errorf("%d groups exceed the limit of %d; batch the groups", len(raw), similarNodesMaxGroups)
	}
	groups := make([]similarityGroup, 0, len(raw))
	labels := map[string]bool{}
	refs := 0
	for _, item := range raw {
		input, _ := item.(map[string]any)
		members, _ := input["memberNodeIds"].([]any)
		refs += len(members)
		group := similarityGroup{
			label:   stringValue(input["label"]),
			members: distinctSorted(stringListValue(input["memberNodeIds"])),
			anchor:  strings.TrimSpace(stringValue(input["anchorNodeId"])),
		}
		group.anchorWeight = floatValue(input["anchorWeight"], 0)
		if group.anchorWeight < 0 || group.anchorWeight > 1 {
			return nil, fmt.Errorf("group %q anchorWeight must be between 0 and 1", group.label)
		}
		if labels[group.label] {
			return nil, fmt.Errorf("group label %q repeats; labels must be unique", group.label)
		}
		labels[group.label] = true
		groups = append(groups, group)
	}
	if refs > similarNodesMaxMemberRefs {
		return nil, fmt.Errorf("%d group member references exceed the limit of %d; batch the groups", refs, similarNodesMaxMemberRefs)
	}
	return groups, nil
}

func floatValue(v any, fallback float64) float64 {
	switch current := v.(type) {
	case float64:
		return current
	case float32:
		return float64(current)
	case int64:
		return float64(current)
	case int32:
		return float64(current)
	case int:
		return float64(current)
	case json.Number:
		if parsed, err := current.Float64(); err == nil {
			return parsed
		}
		return fallback
	default:
		return fallback
	}
}

func distinctSorted(values []string) []string {
	out := slices.DeleteFunc(slices.Clone(values), func(v string) bool { return v == "" })
	slices.Sort(out)
	return slices.Compact(out)
}
