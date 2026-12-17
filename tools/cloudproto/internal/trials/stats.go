package trials

import (
	"fmt"
	"math"
	"reflect"
	"sort"
	"time"
)

const (
	maxJSONDepth  = 8
	maxStrLen     = 1024
	maxKeyLen     = 128
	maxSliceItems = 256
)

type LatencySummary struct {
	N       int       `json:"n"`
	MinMS   *float64  `json:"min_ms"`
	P50MS   *float64  `json:"p50_ms"`
	P95MS   *float64  `json:"p95_ms"`
	MaxMS   *float64  `json:"max_ms"`
	RangeMS []float64 `json:"range_ms"`
}

type NumberSummary struct {
	N     int       `json:"n"`
	Min   *float64  `json:"min"`
	P50   *float64  `json:"p50"`
	P95   *float64  `json:"p95"`
	Max   *float64  `json:"max"`
	Range []float64 `json:"range"`
}

type BoolSummary struct {
	N     int `json:"n"`
	True  int `json:"true"`
	False int `json:"false"`
}

type RatioBlock struct {
	BaselineMS  *float64 `json:"baseline_ms"`
	CandidateMS *float64 `json:"candidate_ms"`
	DeltaMS     *float64 `json:"delta_ms"`
	Speedup     *float64 `json:"speedup"`
}

func floatPtr(v float64) *float64 {
	return &v
}

func round3(v float64) float64 {
	r := math.Round(v*1000.0) / 1000.0
	if r == 0 {
		return 0
	}
	return r
}

func round6(v float64) float64 {
	r := math.Round(v*1_000_000.0) / 1_000_000.0
	if r == 0 {
		return 0
	}
	return r
}

func durationMS(d time.Duration) float64 {
	if d < 0 {
		d = 0
	}
	return round3(float64(d.Nanoseconds()) / 1_000_000.0)
}

func elapsedMS(start, end time.Time) float64 {
	return durationMS(end.Sub(start))
}

func percentileSorted(sorted []float64, pct float64) float64 {
	idx := int(math.Ceil(float64(len(sorted))*pct)) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func medianSorted(sorted []float64) float64 {
	n := len(sorted)
	if n%2 == 1 {
		return sorted[n/2]
	}
	return (sorted[n/2-1] + sorted[n/2]) / 2.0
}

func finiteSorted(values []float64) []float64 {
	out := make([]float64, 0, len(values))
	for _, v := range values {
		if !math.IsNaN(v) && !math.IsInf(v, 0) {
			out = append(out, v)
		}
	}
	sort.Float64s(out)
	return out
}

func summarizeLatency(values []float64) LatencySummary {
	sorted := finiteSorted(values)
	if len(sorted) == 0 {
		return LatencySummary{}
	}
	lo := round3(sorted[0])
	hi := round3(sorted[len(sorted)-1])
	p50 := round3(medianSorted(sorted))
	p95 := round3(percentileSorted(sorted, 0.95))
	return LatencySummary{
		N:       len(sorted),
		MinMS:   floatPtr(lo),
		P50MS:   floatPtr(p50),
		P95MS:   floatPtr(p95),
		MaxMS:   floatPtr(hi),
		RangeMS: []float64{lo, hi},
	}
}

func summarizeNumbers(values []float64) NumberSummary {
	sorted := finiteSorted(values)
	if len(sorted) == 0 {
		return NumberSummary{}
	}
	lo := round3(sorted[0])
	hi := round3(sorted[len(sorted)-1])
	p50 := round3(medianSorted(sorted))
	p95 := round3(percentileSorted(sorted, 0.95))
	return NumberSummary{
		N:     len(sorted),
		Min:   floatPtr(lo),
		P50:   floatPtr(p50),
		P95:   floatPtr(p95),
		Max:   floatPtr(hi),
		Range: []float64{lo, hi},
	}
}

func ratioBlock(base, cand *float64) RatioBlock {
	if base == nil || cand == nil {
		return RatioBlock{BaselineMS: base, CandidateMS: cand}
	}
	b, c := *base, *cand
	delta := round3(c - b)
	var speedup *float64
	if c > 0 {
		speedup = floatPtr(round3(b / c))
	}
	return RatioBlock{
		BaselineMS:  floatPtr(b),
		CandidateMS: floatPtr(c),
		DeltaMS:     floatPtr(delta),
		Speedup:     speedup,
	}
}

func sanitizeMetricValue(value any, fix *Fixture, depth int) any {
	if depth >= maxJSONDepth {
		return "<depth-limit>"
	}
	if value == nil {
		return nil
	}
	switch v := value.(type) {
	case bool:
		return v
	case int:
		return int64(v)
	case int8:
		return int64(v)
	case int16:
		return int64(v)
	case int32:
		return int64(v)
	case int64:
		return v
	case uint:
		return float64(v)
	case uint8:
		return int64(v)
	case uint16:
		return int64(v)
	case uint32:
		return int64(v)
	case uint64:
		return float64(v)
	case float32:
		f := float64(v)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil
		}
		return round6(f)
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil
		}
		return round6(v)
	case string:
		redacted := redactString(v, fix)
		if len(redacted) > maxStrLen {
			return truncateUTF8(redacted, maxStrLen) + "..."
		}
		return redacted
	case []byte:
		return fmt.Sprintf("<bytes:%d>", len(v))
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, item := range v {
			k = truncateUTF8(k, maxKeyLen)
			out[k] = sanitizeMetricValue(item, fix, depth+1)
		}
		return out
	case []any:
		limit := min(len(v), maxSliceItems)
		out := make([]any, limit)
		for i := range limit {
			out[i] = sanitizeMetricValue(v[i], fix, depth+1)
		}
		return out
	default:
		rv := reflect.ValueOf(value)
		if rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array {
			if rv.Type().Elem().Kind() == reflect.Uint8 {
				return fmt.Sprintf("<bytes:%d>", rv.Len())
			}
			limit := min(rv.Len(), maxSliceItems)
			out := make([]any, limit)
			for i := range limit {
				out[i] = sanitizeMetricValue(rv.Index(i).Interface(), fix, depth+1)
			}
			return out
		}
		return fmt.Sprintf("%T", value)
	}
}

func flattenMetrics(src map[string]any, prefix string, dst map[string]any) {
	for k, v := range src {
		full := k
		if prefix != "" {
			full = prefix + "." + k
		}
		if nested, ok := v.(map[string]any); ok {
			flattenMetrics(nested, full, dst)
		} else {
			dst[full] = v
		}
	}
}

func asFiniteFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return 0, false
		}
		return n, true
	default:
		return 0, false
	}
}

func aggregateStageMetrics(snapshots []map[string]any) map[string]any {
	numeric := make(map[string][]float64)
	booleans := make(map[string][]bool)
	for _, snap := range snapshots {
		flat := make(map[string]any, len(snap))
		flattenMetrics(snap, "", flat)
		for k, v := range flat {
			if b, ok := v.(bool); ok {
				booleans[k] = append(booleans[k], b)
				continue
			}
			if f, ok := asFiniteFloat(v); ok {
				numeric[k] = append(numeric[k], f)
			}
		}
	}
	out := make(map[string]any, len(numeric)+len(booleans))
	for k, vals := range numeric {
		out[k] = summarizeNumbers(vals)
	}
	for k, vals := range booleans {
		trueCount := 0
		for _, b := range vals {
			if b {
				trueCount++
			}
		}
		out[k] = BoolSummary{
			N:     len(vals),
			True:  trueCount,
			False: len(vals) - trueCount,
		}
	}
	return out
}
