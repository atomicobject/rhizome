package search

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/search/knowledge"
)

type IntelModuleLookup interface {
	ModuleAnchorIDByPath(ctx context.Context, path string) (string, bool, error)
	ModuleAnchorIDsByPaths(ctx context.Context, paths []string) (map[string]string, error)
}

// CodeRollupper optionally replaces symbol-level code hits with a module-level hit when
// relevance is spread across multiple symbols within a file.
type CodeRollupper struct {
	Intel IntelModuleLookup
	Root  string

	SmallFileBytes int64
	SpreadRatio    float64
	SpreadCount    int
}

func (r *CodeRollupper) Rollup(ctx context.Context, spec QuerySpec, results []RankedResult) ([]RankedResult, error) {
	if len(spec.Filters.ExactSymbols) > 0 {
		return results, nil
	}

	byPath := make(map[string][]RankedResult)
	var passthrough []RankedResult

	for _, rr := range results {
		if rr.Type != "code" || strings.TrimSpace(rr.Path) == "" {
			passthrough = append(passthrough, rr)
			continue
		}
		byPath[rr.Path] = append(byPath[rr.Path], rr)
	}

	paths := make([]string, 0, len(byPath))
	for p := range byPath {
		paths = append(paths, p)
	}
	sort.Strings(paths)

	var moduleIDs map[string]string
	if r.Intel != nil {
		ids, err := r.Intel.ModuleAnchorIDsByPaths(ctx, paths)
		if err != nil {
			return nil, err
		}
		moduleIDs = ids
	}

	out := append([]RankedResult(nil), passthrough...)
	anchorIndex := make(map[string]int, len(out))
	for i, rr := range out {
		if id := rollupAnchorID(rr); id != "" {
			if prev, ok := anchorIndex[id]; !ok || rollupResultBetter(spec.Intent, rr, out[prev]) {
				anchorIndex[id] = i
			}
		}
	}
	emit := func(rr RankedResult) {
		if id := rollupAnchorID(rr); id != "" {
			if idx, ok := anchorIndex[id]; ok {
				if rollupResultBetter(spec.Intent, rr, out[idx]) {
					merged := rr
					merged.Candidate = mergeRollupCandidate(rr.Candidate, out[idx].Candidate)
					out[idx] = merged
				} else {
					out[idx].Candidate = mergeRollupCandidate(out[idx].Candidate, rr.Candidate)
				}
				return
			}
			anchorIndex[id] = len(out)
		}
		out = append(out, rr)
	}

	for _, p := range paths {
		group := byPath[p]
		sort.Slice(group, func(i, j int) bool {
			if group[i].FinalScore == group[j].FinalScore {
				return group[i].Handle.String() < group[j].Handle.String()
			}
			return group[i].FinalScore > group[j].FinalScore
		})

		top := group
		if len(top) > 5 {
			top = top[:5]
		}

		best := top[0].FinalScore
		sum3 := 0.0
		for i := 0; i < len(top) && i < 3; i++ {
			sum3 += top[i].FinalScore
		}

		spreadRatio := r.SpreadRatio
		if spreadRatio <= 0 {
			spreadRatio = 0.85
		}
		spreadCount := r.SpreadCount
		if spreadCount <= 0 {
			spreadCount = 3
		}

		spread := 0
		for _, t := range top {
			if t.FinalScore >= best*spreadRatio {
				spread++
			}
		}

		small := false
		smallFileBytes := r.SmallFileBytes
		if smallFileBytes <= 0 {
			smallFileBytes = 6000
		}
		if r.Root != "" && smallFileBytes > 0 {
			if fi, err := os.Stat(filepath.Join(r.Root, filepath.FromSlash(p))); err == nil {
				if fi.Size() <= smallFileBytes {
					small = true
				}
			}
		}

		// An exact symbol or definition hit is the answer; a small file must not
		// replace it with its module summary.
		if HasEvidence(top[0].Evidence, "symbol_exact", "symbol_match", "definition_anchor") {
			emit(top[0])
			continue
		}
		chooseModule := small || spread >= spreadCount || sum3 >= best*1.8
		if !chooseModule {
			emit(top[0])
			continue
		}

		moduleID := moduleIDs[p]
		if r.Intel != nil && moduleID == "" {
			id, ok, err := r.Intel.ModuleAnchorIDByPath(ctx, p)
			if err != nil {
				return nil, err
			}
			if ok {
				moduleID = id
			}
		}
		if moduleID == "" {
			emit(top[0])
			continue
		}

		synth := top[0]
		synth.Handle = knowledge.CodeChunkHandle(moduleID, "module", 0)
		synth.Owner = synth.Handle.Owner()
		synth.AnchorID = moduleID
		synth.Kind = "module"
		synth.Granularity = "module"
		synth.ChunkIndex = 0
		synth.Symbol = firstNonEmpty(top[0].Symbol, filepath.Base(p))
		synth.FQN = top[0].FQN

		for i := 1; i < len(top); i++ {
			synth.Candidate = MergeCandidate(synth.Candidate, top[i].Candidate)
		}
		// Keep top[0]'s own FQN/Title instead of letting MergeCandidate.FillFrom
		// borrow a secondary symbol's metadata onto an already-module top hit.
		synth.FQN = top[0].FQN
		synth.Title = top[0].Title
		synth.FinalScore = math.Max(best, sum3/2)

		// If the winning symbol hit is already present in passthrough at least
		// as strongly as the rolled-up module (for example from intel_lexical),
		// fold into that symbol instead of synthesizing a second module hit.
		if topID := rollupAnchorID(top[0]); topID != "" && topID != moduleID {
			if existingIdx, exists := anchorIndex[topID]; exists && !rollupResultBetter(spec.Intent, synth, out[existingIdx]) {
				emit(top[0])
				continue
			}
		}
		emit(synth)
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].FinalScore == out[j].FinalScore {
			return out[i].Handle.String() < out[j].Handle.String()
		}
		return out[i].FinalScore > out[j].FinalScore
	})
	if spec.Limits.Total > 0 && len(out) > spec.Limits.Total {
		out = out[:spec.Limits.Total]
	}
	return out, nil
}

func rollupAnchorID(rr RankedResult) string {
	if rr.NodeRef != nil && rr.NodeRef.Kind != "" && rr.NodeRef.Kind != "NOTE" {
		return ""
	}
	if id := strings.TrimSpace(rr.AnchorID); id != "" {
		return id
	}
	switch rr.Handle.Kind {
	case knowledge.KindAnchor, knowledge.KindCodeChunk:
		return strings.TrimSpace(rr.Handle.ID)
	}
	if rr.Owner.Kind == knowledge.KindAnchor {
		return strings.TrimSpace(rr.Owner.ID)
	}
	return ""
}

func rollupResultBetter(intent Intent, left, right RankedResult) bool {
	leftTier := rankingTier(intent, left.Evidence)
	rightTier := rankingTier(intent, right.Evidence)
	if leftTier != rightTier {
		return leftTier > rightTier
	}
	if left.FinalScore != right.FinalScore {
		return left.FinalScore > right.FinalScore
	}
	return rankedResultKey(left) < rankedResultKey(right)
}

func mergeRollupCandidate(primary, secondary Candidate) Candidate {
	merged := MergeCandidate(primary, secondary)
	if strings.EqualFold(strings.TrimSpace(primary.Kind), "module") && strings.EqualFold(strings.TrimSpace(secondary.Kind), "module") {
		if strings.TrimSpace(primary.FQN) == "" {
			merged.Symbol = primary.Symbol
			merged.Title = primary.Title
			merged.FQN = ""
		} else if strings.TrimSpace(secondary.FQN) == "" {
			merged.Symbol = secondary.Symbol
			merged.Title = secondary.Title
			merged.FQN = ""
		}
	}
	return merged
}
