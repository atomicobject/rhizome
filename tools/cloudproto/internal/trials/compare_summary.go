package trials

import (
	"fmt"
	"strconv"
)

func validateCompareConfig(cfg CompareConfig) error {
	if cfg.Baseline == nil {
		return fmt.Errorf("%w: baseline factory is required", ErrInvalidInput)
	}
	if cfg.Candidate == nil {
		return fmt.Errorf("%w: candidate factory is required", ErrInvalidInput)
	}
	if cfg.Runs < 1 {
		return fmt.Errorf("%w: runs must be >= 1", ErrInvalidInput)
	}
	if cfg.Count < 1 {
		return fmt.Errorf("%w: count must be >= 1", ErrInvalidInput)
	}
	if cfg.Warmup < 0 {
		return fmt.Errorf("%w: warmup must be >= 0", ErrInvalidInput)
	}
	if cfg.Timeout <= 0 {
		return fmt.Errorf("%w: timeout must be positive", ErrInvalidInput)
	}
	if cfg.TrialTimeout <= 0 {
		return fmt.Errorf("%w: trial timeout must be positive", ErrInvalidInput)
	}
	if err := validateDistinctPositive("sizes", cfg.Sizes); err != nil {
		return err
	}
	if err := validateDistinctPositive("clients", cfg.Clients); err != nil {
		return err
	}
	if cfg.FixtureBuilder == nil {
		if err := ValidateArtifacts(cfg.Artifacts); err != nil {
			return err
		}
	}
	return nil
}

func validateDistinctPositive(name string, vals []int) error {
	if len(vals) == 0 {
		return fmt.Errorf("%w: %s must be non-empty", ErrInvalidInput, name)
	}
	seen := make(map[int]struct{}, len(vals))
	for _, v := range vals {
		if v < 1 {
			return fmt.Errorf("%w: %s values must be >= 1", ErrInvalidInput, name)
		}
		if _, dup := seen[v]; dup {
			return fmt.Errorf("%w: %s must contain distinct values", ErrInvalidInput, name)
		}
		seen[v] = struct{}{}
	}
	return nil
}

func skippedTrialRecord(runIdx, orderIdx int, arm string, fix Fixture) TrialRecord {
	firstIdx := 0
	if len(fix.Probes) > 0 {
		firstIdx = runIdx % len(fix.Probes)
	}
	return TrialRecord{
		Run:             runIdx,
		OrderIndex:      orderIdx,
		Arm:             arm,
		Notes:           fix.NoteCount,
		OK:              false,
		Failures:        1,
		TimedOut:        true,
		Errors:          []ErrorRecord{safeErrorRecord("schedule", deadlineErr("overall benchmark"), &fix)},
		FirstProbeIndex: firstIdx,
		BroadHitCounts:  map[string]int{},
		OpenMetrics:     map[string]any{},
		Warm:            map[string]WarmSeriesRecord{},
		FinalMetrics:    map[string]any{},
	}
}

func summarizeArm(
	records []TrialRecord,
	rawByClient map[int]*warmLatencyBuckets,
	clients []int,
	warmup, count int,
) ArmSummary {
	var okRecords []TrialRecord
	var claimVals, searchVals, readVals, pairVals, rssVals []float64
	var openSnaps, finalSnaps []map[string]any
	totalFailures := 0

	for _, rec := range records {
		totalFailures += rec.Failures
		if !rec.OK {
			continue
		}
		okRecords = append(okRecords, rec)
		if rec.Cold.ClaimMS != nil {
			claimVals = append(claimVals, *rec.Cold.ClaimMS)
		}
		if rec.Cold.FirstSearchMS != nil {
			searchVals = append(searchVals, *rec.Cold.FirstSearchMS)
		}
		if rec.Cold.FirstReadMS != nil {
			readVals = append(readVals, *rec.Cold.FirstReadMS)
		}
		if rec.Cold.FirstVerifiedPairMS != nil {
			pairVals = append(pairVals, *rec.Cold.FirstVerifiedPairMS)
		}
		if rec.PeakRSSKiB > 0 {
			rssVals = append(rssVals, float64(rec.PeakRSSKiB))
		}
		if len(rec.OpenMetrics) > 0 {
			openSnaps = append(openSnaps, rec.OpenMetrics)
		}
		if len(rec.FinalMetrics) > 0 {
			finalSnaps = append(finalSnaps, rec.FinalMetrics)
		}
	}

	warmSummary := make(map[string]WarmSummary, len(clients))
	for _, c := range clients {
		cKey := strconv.Itoa(c)
		succeededTotal := 0
		failuresTotal := 0
		authTotal := 0
		for _, rec := range records {
			if s, ok := rec.Warm[cKey]; ok {
				succeededTotal += s.Succeeded
				failuresTotal += s.Failures + s.WarmupFailures
				authTotal += s.AuthCalls
			}
		}
		bucket := rawByClient[c]
		if bucket == nil {
			bucket = &warmLatencyBuckets{}
		}
		warmSummary[cKey] = WarmSummary{
			Clients:               c,
			WarmupDiscardedPerRun: warmup,
			ExpectedTotal:         len(records) * count,
			SucceededTotal:        succeededTotal,
			FailuresTotal:         failuresTotal,
			AuthCallsTotal:        authTotal,
			All:                   summarizeLatency(bucket.all),
			Admission:             summarizeLatency(bucket.admission),
			Search:                summarizeLatency(bucket.search),
			UniqueSearch:          summarizeLatency(bucket.uniqueSearch),
			BroadSearch:           summarizeLatency(bucket.broadSearch),
			Read:                  summarizeLatency(bucket.read),
			BatchElapsedMS:        summarizeLatency(bucket.batchElapsed),
		}
	}

	return ArmSummary{
		RunsAttempted: len(records),
		RunsSucceeded: len(okRecords),
		RunsFailed:    len(records) - len(okRecords),
		TotalFailures: totalFailures,
		Cold: ColdSummary{
			ClaimMS:             summarizeLatency(claimVals),
			FirstSearchMS:       summarizeLatency(searchVals),
			FirstReadMS:         summarizeLatency(readVals),
			FirstVerifiedPairMS: summarizeLatency(pairVals),
		},
		PeakRSSAtOpenKiB: summarizeNumbers(rssVals),
		Warm:             warmSummary,
		StageMetrics: StageMetricsSummary{
			Open:  aggregateStageMetrics(openSnaps),
			Final: aggregateStageMetrics(finalSnaps),
		},
	}
}

func buildComparison(base, cand ArmSummary, clients []int) SizeComparison {
	warm := make(map[string]WarmComparison, len(clients))
	for _, c := range clients {
		k := strconv.Itoa(c)
		warm[k] = WarmComparison{
			AllP50:          ratioBlock(base.Warm[k].All.P50MS, cand.Warm[k].All.P50MS),
			AllP95:          ratioBlock(base.Warm[k].All.P95MS, cand.Warm[k].All.P95MS),
			BatchElapsedP50: ratioBlock(base.Warm[k].BatchElapsedMS.P50MS, cand.Warm[k].BatchElapsedMS.P50MS),
		}
	}
	return SizeComparison{
		ClaimP50:             ratioBlock(base.Cold.ClaimMS.P50MS, cand.Cold.ClaimMS.P50MS),
		FirstVerifiedPairP50: ratioBlock(base.Cold.FirstVerifiedPairMS.P50MS, cand.Cold.FirstVerifiedPairMS.P50MS),
		Warm:                 warm,
	}
}
