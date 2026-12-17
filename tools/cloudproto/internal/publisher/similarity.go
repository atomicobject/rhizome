package publisher

import "bytes"

func splitLinesKeepEnds(data []byte) []string {
	if len(data) == 0 {
		return nil
	}
	var lines []string
	start := 0
	for i := 0; i < len(data); i++ {
		if data[i] == '\r' {
			if i+1 < len(data) && data[i+1] == '\n' {
				i++
			}
			lines = append(lines, string(data[start:i+1]))
			start = i + 1
		} else if data[i] == '\n' {
			lines = append(lines, string(data[start:i+1]))
			start = i + 1
		}
	}
	if start < len(data) {
		lines = append(lines, string(data[start:]))
	}
	return lines
}

// textSimilarity computes Ratcliff/Obershelp line similarity without autojunk heuristics.
func textSimilarity(a, b []byte) float64 {
	if len(a) == 0 && len(b) == 0 {
		return 1.0
	}
	if len(a) == 0 || len(b) == 0 {
		return 0.0
	}
	if bytes.Equal(a, b) {
		return 1.0
	}

	linesA := splitLinesKeepEnds(a)
	linesB := splitLinesKeepEnds(b)
	total := len(linesA) + len(linesB)
	if total == 0 {
		return 1.0
	}

	bCounts := make(map[string]int, len(linesB))
	for _, line := range linesB {
		bCounts[line]++
	}
	avail := make(map[string]int, len(bCounts))
	quickMatches := 0
	for _, line := range linesA {
		n, seen := avail[line]
		if !seen {
			n = bCounts[line]
		}
		if n > 0 {
			quickMatches++
			avail[line] = n - 1
		}
	}
	quickRatio := 2.0 * float64(quickMatches) / float64(total)
	if quickRatio < similarityAmbiguousFloor {
		return quickRatio
	}

	b2j := make(map[string][]int, len(linesB))
	for j, line := range linesB {
		b2j[line] = append(b2j[line], j)
	}

	type span struct{ alo, ahi, blo, bhi int }
	queue := []span{{0, len(linesA), 0, len(linesB)}}
	matched := 0

	for len(queue) > 0 {
		cur := queue[len(queue)-1]
		queue = queue[:len(queue)-1]

		bestI, bestJ, bestSize := cur.alo, cur.blo, 0
		j2len := make(map[int]int)
		for i := cur.alo; i < cur.ahi; i++ {
			newJ2len := make(map[int]int)
			for _, j := range b2j[linesA[i]] {
				if j < cur.blo {
					continue
				}
				if j >= cur.bhi {
					break
				}
				k := j2len[j-1] + 1
				newJ2len[j] = k
				if k > bestSize {
					bestI = i - k + 1
					bestJ = j - k + 1
					bestSize = k
				}
			}
			j2len = newJ2len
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

	return 2.0 * float64(matched) / float64(total)
}
