package publisher

import "context"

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
	lineCount, err := scanLines(ctx, raw, nil)
	if err != nil {
		return nil, err
	}
	return &similarityDoc{
		raw:       raw,
		lineCount: lineCount,
	}, nil
}

// Use identical line boundaries to estimate work and to index lines.
// Counting must not allocate a slice for every newline in a large note.
func scanLines(ctx context.Context, data []byte, emit func(int, int)) (int, error) {
	start, count, nextCheck := 0, 0, 0
	for i := 0; i < len(data); i++ {
		if i >= nextCheck {
			if err := ctx.Err(); err != nil {
				return 0, err
			}
			nextCheck = i + similarityCountCheckBytes
		}
		if data[i] == '\r' && i+1 < len(data) && data[i+1] == '\n' {
			i++
		}
		if data[i] != '\r' && data[i] != '\n' && i+1 != len(data) {
			continue
		}
		if emit != nil {
			emit(start, i+1)
		}
		start = i + 1
		count++
	}
	return count, ctx.Err()
}

func (d *similarityDoc) ensureLines(ctx context.Context, budget *similarityBudget) (bool, error) {
	if d.prepared {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		return !d.bounded, nil
	}
	if d.lineCount == 0 {
		d.prepared = true
		return true, nil
	}
	if d.lineCount > budget.maxDocLines {
		if err := ctx.Err(); err != nil {
			return false, err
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
	text := string(d.raw)
	lines := make([]string, 0, d.lineCount)
	_, err = scanLines(ctx, d.raw, func(start, end int) { lines = append(lines, text[start:end]) })
	if err != nil {
		return false, err
	}
	counts := make(map[string]int, min(len(lines), 1024))
	for i, line := range lines {
		if i&1023 == 0 {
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
		if err := ctx.Err(); err != nil {
			return false, err
		}
		return true, nil
	}
	if d.b2jBounded {
		if err := ctx.Err(); err != nil {
			return false, err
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
		if j&1023 == 0 {
			if err := ctx.Err(); err != nil {
				return false, err
			}
		}
		b2j[line] = append(b2j[line], j)
	}
	d.b2j = b2j
	return true, nil
}
