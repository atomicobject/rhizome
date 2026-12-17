package publisher

import (
	"bytes"
	"context"
	"sort"
)

const (
	// Deterministic work bounds for Ratcliff/Obershelp line similarity across
	// a single assignStableIDs pass. Bounding both aggregate and per-pair work
	// prevents quadratic stalls on large repetitive notes while allowing exact
	// comparisons on ordinary edited renames.
	similarityMaxTotalWork     = 2_000_000
	similarityMaxPairWork      = 500_000
	similarityMaxDocLines      = 250_000
	similarityCancelCheckSteps = 1024
	similarityCountCheckBytes  = 64 << 10
)

type similarityResult struct {
	score      float64
	upperBound float64
	bounded    bool
}

type similarityBudget struct {
	totalRemaining int
	maxPairWork    int
	maxDocLines    int
	stepsSinceCtx  int
}

func newSimilarityBudget() *similarityBudget {
	return &similarityBudget{
		totalRemaining: similarityMaxTotalWork,
		maxPairWork:    similarityMaxPairWork,
		maxDocLines:    similarityMaxDocLines,
	}
}

func (b *similarityBudget) checkCancel(ctx context.Context, steps int) error {
	b.stepsSinceCtx += steps
	if b.stepsSinceCtx >= similarityCancelCheckSteps {
		b.stepsSinceCtx = 0
		return ctx.Err()
	}
	return nil
}

func (b *similarityBudget) consumeTotal(ctx context.Context, steps int) (bool, error) {
	if err := b.checkCancel(ctx, steps); err != nil {
		return false, err
	}
	if steps > b.totalRemaining {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		return false, nil
	}
	b.totalRemaining -= steps
	return true, nil
}

type similarityPairBudget struct {
	parent        *similarityBudget
	pairRemaining int
}

func (b *similarityBudget) newPair() similarityPairBudget {
	return similarityPairBudget{
		parent:        b,
		pairRemaining: b.maxPairWork,
	}
}

func (p *similarityPairBudget) remaining() int {
	return min(p.pairRemaining, p.parent.totalRemaining)
}

func (p *similarityPairBudget) consume(ctx context.Context, steps int) (bool, error) {
	if err := p.parent.checkCancel(ctx, steps); err != nil {
		return false, err
	}
	if steps > p.pairRemaining || steps > p.parent.totalRemaining {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		return false, nil
	}
	p.pairRemaining -= steps
	p.parent.totalRemaining -= steps
	return true, nil
}

// Compare lines with a bounded Ratcliff/Obershelp search. Upper bounds
// preserve ambiguity when the work budget rules out an exact score.
func compareSimilarityDocs(
	ctx context.Context,
	a, b *similarityDoc,
	budget *similarityBudget,
) (similarityResult, error) {
	if err := ctx.Err(); err != nil {
		return similarityResult{}, err
	}
	if budget == nil {
		budget = newSimilarityBudget()
	}
	if len(a.raw) == 0 && len(b.raw) == 0 {
		return similarityResult{score: 1.0, upperBound: 1.0}, nil
	}
	if len(a.raw) == 0 || len(b.raw) == 0 {
		return similarityResult{score: 0.0, upperBound: 0.0}, nil
	}
	if bytes.Equal(a.raw, b.raw) {
		return similarityResult{score: 1.0, upperBound: 1.0}, nil
	}

	total := a.lineCount + b.lineCount
	if total == 0 {
		return similarityResult{score: 1.0, upperBound: 1.0}, nil
	}

	lenUpper := 2.0 * float64(min(a.lineCount, b.lineCount)) / float64(total)
	if lenUpper < similarityAmbiguousFloor {
		return similarityResult{score: lenUpper, upperBound: lenUpper}, nil
	}

	okA, err := a.ensureLines(ctx, budget)
	if err != nil {
		return similarityResult{}, err
	}
	if !okA {
		return similarityResult{upperBound: lenUpper, bounded: true}, nil
	}
	okB, err := b.ensureLines(ctx, budget)
	if err != nil {
		return similarityResult{}, err
	}
	if !okB {
		return similarityResult{upperBound: lenUpper, bounded: true}, nil
	}

	pair := budget.newPair()
	small, large := a.counts, b.counts
	if len(small) > len(large) {
		small, large = large, small
	}
	if len(small) > pair.remaining() {
		if err := ctx.Err(); err != nil {
			return similarityResult{}, err
		}
		return similarityResult{upperBound: lenUpper, bounded: true}, nil
	}

	quickMatches := 0
	var firstPassWork int64
	pairCap := int64(pair.remaining())
	for line, ca := range small {
		ok, err := pair.consume(ctx, 1)
		if err != nil {
			return similarityResult{}, err
		}
		if !ok {
			return similarityResult{upperBound: lenUpper, bounded: true}, nil
		}
		if cb := large[line]; cb > 0 {
			quickMatches += min(ca, cb)
			if firstPassWork <= pairCap {
				firstPassWork += int64(ca) * int64(cb)
			}
		}
	}
	quickRatio := 2.0 * float64(quickMatches) / float64(total)
	if quickRatio < similarityAmbiguousFloor {
		return similarityResult{score: quickRatio, upperBound: quickRatio}, nil
	}

	minFirstPassWork := max(firstPassWork, int64(len(a.lines)))
	availAfterB2J := pair.remaining()
	if b.b2j == nil {
		if b.b2jBounded || len(b.lines) > budget.totalRemaining {
			if err := ctx.Err(); err != nil {
				return similarityResult{}, err
			}
			return similarityResult{upperBound: quickRatio, bounded: true}, nil
		}
		availAfterB2J = min(pair.pairRemaining, budget.totalRemaining-len(b.lines))
	}
	if minFirstPassWork > int64(availAfterB2J) {
		if err := ctx.Err(); err != nil {
			return similarityResult{}, err
		}
		return similarityResult{upperBound: quickRatio, bounded: true}, nil
	}

	okB2J, err := b.ensureB2J(ctx, budget)
	if err != nil {
		return similarityResult{}, err
	}
	if !okB2J {
		return similarityResult{upperBound: quickRatio, bounded: true}, nil
	}

	type span struct{ alo, ahi, blo, bhi int }
	queue := []span{{0, len(a.lines), 0, len(b.lines)}}
	matched := 0
	j2len := make(map[int]int)
	newJ2len := make(map[int]int)

	for len(queue) > 0 {
		cur := queue[len(queue)-1]
		queue = queue[:len(queue)-1]

		bestI, bestJ, bestSize := cur.alo, cur.blo, 0
		clear(j2len)
		for i := cur.alo; i < cur.ahi; i++ {
			positions := b.b2j[a.lines[i]]
			if len(positions) == 0 {
				ok, err := pair.consume(ctx, 1)
				if err != nil {
					return similarityResult{}, err
				}
				if !ok {
					return similarityResult{upperBound: quickRatio, bounded: true}, nil
				}
				clear(j2len)
				continue
			}
			startIdx := sort.SearchInts(positions, cur.blo)
			if startIdx >= len(positions) || positions[startIdx] >= cur.bhi {
				ok, err := pair.consume(ctx, 1)
				if err != nil {
					return similarityResult{}, err
				}
				if !ok {
					return similarityResult{upperBound: quickRatio, bounded: true}, nil
				}
				clear(j2len)
				continue
			}
			endIdx := startIdx + sort.SearchInts(positions[startIdx:], cur.bhi)
			spanMatches := endIdx - startIdx
			if spanMatches > pair.remaining() {
				if err := ctx.Err(); err != nil {
					return similarityResult{}, err
				}
				return similarityResult{upperBound: quickRatio, bounded: true}, nil
			}
			clear(newJ2len)
			for idx := startIdx; idx < endIdx; idx++ {
				ok, err := pair.consume(ctx, 1)
				if err != nil {
					return similarityResult{}, err
				}
				if !ok {
					return similarityResult{upperBound: quickRatio, bounded: true}, nil
				}
				j := positions[idx]
				k := j2len[j-1] + 1
				newJ2len[j] = k
				if k > bestSize {
					bestI = i - k + 1
					bestJ = j - k + 1
					bestSize = k
				}
			}
			j2len, newJ2len = newJ2len, j2len
		}
		if bestSize == 0 {
			continue
		}
		matched += bestSize
		if cur.alo < bestI && cur.blo < bestJ {
			queue = append(queue, span{cur.alo, bestI, cur.blo, bestJ})
		}
		if bestI+bestSize < cur.ahi && bestJ+bestSize < cur.bhi {
			queue = append(queue, span{bestI + bestSize, cur.ahi, bestJ + bestSize, cur.bhi})
		}
	}

	score := 2.0 * float64(matched) / float64(total)
	return similarityResult{score: score, upperBound: score}, nil
}
