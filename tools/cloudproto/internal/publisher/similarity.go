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
	if ctx == nil {
		return nil
	}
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
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return false, err
			}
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
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return false, err
			}
		}
		return false, nil
	}
	p.pairRemaining -= steps
	p.parent.totalRemaining -= steps
	return true, nil
}

type similarityDoc struct {
	raw        []byte
	lineCount  int
	lines      []string
	counts     map[string]int
	b2j        map[string][]int
	prepared   bool
	bounded    bool
	b2jBounded bool
}

func newSimilarityDoc(ctx context.Context, raw []byte) (*similarityDoc, error) {
	lineCount, err := countLinesKeepEnds(ctx, raw)
	if err != nil {
		return nil, err
	}
	return &similarityDoc{
		raw:       raw,
		lineCount: lineCount,
	}, nil
}

func countLinesKeepEnds(ctx context.Context, data []byte) (int, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
	}
	if len(data) == 0 {
		return 0, nil
	}
	lines := 0
	start := 0
	nextCheck := similarityCountCheckBytes
	for i := 0; i < len(data); i++ {
		if i >= nextCheck {
			if ctx != nil {
				if err := ctx.Err(); err != nil {
					return 0, err
				}
			}
			nextCheck = i + similarityCountCheckBytes
		}
		if data[i] == '\r' {
			if i+1 < len(data) && data[i+1] == '\n' {
				i++
			}
			lines++
			start = i + 1
		} else if data[i] == '\n' {
			lines++
			start = i + 1
		}
	}
	if start < len(data) {
		lines++
	}
	return lines, nil
}

func splitLinesKeepEnds(ctx context.Context, data []byte, expectedLines int) ([]string, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	if len(data) == 0 {
		return nil, nil
	}
	text := string(data)
	lines := make([]string, 0, expectedLines)
	start := 0
	nextCheck := similarityCountCheckBytes
	for i := 0; i < len(text); i++ {
		if i >= nextCheck {
			if ctx != nil {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
			}
			nextCheck = i + similarityCountCheckBytes
		}
		if text[i] == '\r' {
			if i+1 < len(text) && text[i+1] == '\n' {
				i++
			}
			lines = append(lines, text[start:i+1])
			start = i + 1
		} else if text[i] == '\n' {
			lines = append(lines, text[start:i+1])
			start = i + 1
		}
	}
	if start < len(text) {
		lines = append(lines, text[start:])
	}
	return lines, nil
}

func (d *similarityDoc) ensureLines(ctx context.Context, budget *similarityBudget) (bool, error) {
	if d.prepared {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return false, err
			}
		}
		return !d.bounded, nil
	}
	if d.lineCount == 0 {
		d.prepared = true
		return true, nil
	}
	if d.lineCount > budget.maxDocLines {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return false, err
			}
		}
		d.prepared = true
		d.bounded = true
		return false, nil
	}
	ok, err := budget.consumeTotal(ctx, d.lineCount)
	if err != nil {
		return false, err
	}
	if !ok {
		d.prepared = true
		d.bounded = true
		return false, nil
	}
	lines, err := splitLinesKeepEnds(ctx, d.raw, d.lineCount)
	if err != nil {
		return false, err
	}
	counts := make(map[string]int, min(len(lines), 1024))
	for i, line := range lines {
		if i&1023 == 0 && ctx != nil {
			if err := ctx.Err(); err != nil {
				return false, err
			}
		}
		counts[line]++
	}
	d.lines = lines
	d.counts = counts
	d.prepared = true
	return true, nil
}

func (d *similarityDoc) ensureB2J(ctx context.Context, budget *similarityBudget) (bool, error) {
	if d.b2j != nil {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return false, err
			}
		}
		return true, nil
	}
	if d.b2jBounded {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return false, err
			}
		}
		return false, nil
	}
	ok, err := budget.consumeTotal(ctx, len(d.lines))
	if err != nil {
		return false, err
	}
	if !ok {
		d.b2jBounded = true
		return false, nil
	}
	b2j := make(map[string][]int, len(d.counts))
	for j, line := range d.lines {
		if j&1023 == 0 && ctx != nil {
			if err := ctx.Err(); err != nil {
				return false, err
			}
		}
		b2j[line] = append(b2j[line], j)
	}
	d.b2j = b2j
	return true, nil
}

// textSimilarity computes Ratcliff/Obershelp line similarity without autojunk heuristics,
// bounded deterministically by budget and cancellable via ctx.
func textSimilarity(ctx context.Context, a, b []byte, budget *similarityBudget) (similarityResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return similarityResult{}, err
	}
	if budget == nil {
		budget = newSimilarityBudget()
	}
	if len(a) == 0 && len(b) == 0 {
		return similarityResult{score: 1.0, upperBound: 1.0}, nil
	}
	if len(a) == 0 || len(b) == 0 {
		return similarityResult{score: 0.0, upperBound: 0.0}, nil
	}
	if bytes.Equal(a, b) {
		return similarityResult{score: 1.0, upperBound: 1.0}, nil
	}
	docA, err := newSimilarityDoc(ctx, a)
	if err != nil {
		return similarityResult{}, err
	}
	docB, err := newSimilarityDoc(ctx, b)
	if err != nil {
		return similarityResult{}, err
	}
	return compareSimilarityDocs(ctx, docA, docB, budget)
}

func compareSimilarityDocs(
	ctx context.Context,
	a, b *similarityDoc,
	budget *similarityBudget,
) (similarityResult, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return similarityResult{}, err
		}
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
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return similarityResult{}, err
			}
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
			if ctx != nil {
				if err := ctx.Err(); err != nil {
					return similarityResult{}, err
				}
			}
			return similarityResult{upperBound: quickRatio, bounded: true}, nil
		}
		availAfterB2J = min(pair.pairRemaining, budget.totalRemaining-len(b.lines))
	}
	if minFirstPassWork > int64(availAfterB2J) {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return similarityResult{}, err
			}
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
				if ctx != nil {
					if err := ctx.Err(); err != nil {
						return similarityResult{}, err
					}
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
