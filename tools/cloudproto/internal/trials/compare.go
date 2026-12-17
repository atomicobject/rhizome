package trials

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"slices"
	"strconv"
	"time"
)

func DefaultCompareConfig(artifacts string, baseline, candidate Factory) CompareConfig {
	return CompareConfig{
		Artifacts:    artifacts,
		Baseline:     baseline,
		Candidate:    candidate,
		Runs:         DefaultRuns,
		Count:        DefaultCount,
		Warmup:       DefaultWarmup,
		Sizes:        slices.Clone(DefaultSizes),
		Clients:      slices.Clone(DefaultClients),
		Timeout:      DefaultTimeout,
		TrialTimeout: DefaultTrialTimeout,
		Progress:     os.Stderr,
	}
}

// Compare runs the matched alternating baseline-vs-candidate benchmark across
// 16-note and 4000-note synthetic fixtures and writes JSON evidence to output.
func Compare(ctx context.Context, artifacts string, baseline, candidate Factory, output io.Writer) error {
	cfg := DefaultCompareConfig(artifacts, baseline, candidate)
	report, err := CompareWithConfig(ctx, cfg)
	if err != nil && !errors.Is(err, ErrCompareFailed) {
		return err
	}
	if output != nil {
		enc := json.NewEncoder(output)
		enc.SetEscapeHTML(false)
		if encErr := enc.Encode(report); encErr != nil {
			return fmt.Errorf("encode comparison evidence: %w", encErr)
		}
	}
	return err
}

// CompareWithConfig runs the alternating reader comparison with explicit
// settings and returns the structured evidence report alongside any failure.
func CompareWithConfig(ctx context.Context, cfg CompareConfig) (CompareReport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := validateCompareConfig(cfg); err != nil {
		return CompareReport{}, err
	}

	printer := newProgressPrinter(cfg.Progress)
	overallStart := time.Now()
	overallDeadline := overallStart.Add(cfg.Timeout)
	if dl, ok := ctx.Deadline(); ok && dl.Before(overallDeadline) {
		overallDeadline = dl
	}

	builder := cfg.FixtureBuilder
	if builder == nil {
		builder = BuildFixture
	}

	fixtures := make(map[int]Fixture, len(cfg.Sizes))
	plans := make(map[int]WorkloadPlan, len(cfg.Sizes))
	fixturesReport := make(map[string]FixtureInfo, len(cfg.Sizes))

	timedOut := false
	totalFailures := 0

	for _, size := range cfg.Sizes {
		remaining := time.Until(overallDeadline)
		if remaining <= 0 || ctx.Err() != nil {
			timedOut = true
			totalFailures++
			break
		}
		buildTimeout := min(cfg.TrialTimeout, remaining)
		printer.emit(fmt.Sprintf("building synthetic fixture notes=%d", size))
		buildCtx, buildCancel := context.WithTimeout(ctx, buildTimeout)
		fix, err := builder(buildCtx, cfg.Artifacts, size)
		buildCancel()
		if err != nil {
			return CompareReport{}, fmt.Errorf("build fixture notes=%d: %w", size, err)
		}
		plan, err := BuildWorkloadPlan(fix.Probes, cfg.Count, cfg.Warmup)
		if err != nil {
			return CompareReport{}, fmt.Errorf("build workload plan notes=%d: %w", size, err)
		}
		fixtures[size] = fix
		plans[size] = plan
		sum := sha256.Sum256(fix.Ciphertext)
		fixturesReport[strconv.Itoa(size)] = FixtureInfo{
			Notes:            fix.NoteCount,
			Vault:            fix.Vault,
			Revision:         fix.Revision,
			CiphertextBytes:  len(fix.Ciphertext),
			CiphertextSHA256: hex.EncodeToString(sum[:]),
			BuildMS:          fix.BuildMS,
			SampleNoteCount:  len(plan.SampleIndices),
			BroadTerms:       slices.Clone(plan.BroadTerms),
		}
		printer.emit(fmt.Sprintf("built fixture notes=%d ciphertext_bytes=%d build_ms=%.3f", size, len(fix.Ciphertext), fix.BuildMS))
	}

	armFactories := map[string]Factory{
		"baseline":  cfg.Baseline,
		"candidate": cfg.Candidate,
	}
	resultsReport := make(map[string]SizeResult, len(cfg.Sizes))

	for _, size := range cfg.Sizes {
		fix, ok := fixtures[size]
		if !ok {
			continue
		}
		plan := plans[size]
		armTrials := map[string][]TrialRecord{
			"baseline":  make([]TrialRecord, 0, cfg.Runs),
			"candidate": make([]TrialRecord, 0, cfg.Runs),
		}
		armRaw := map[string]map[int]*warmLatencyBuckets{
			"baseline":  newClientLatencyBuckets(cfg.Clients),
			"candidate": newClientLatencyBuckets(cfg.Clients),
		}
		schedule := make([][]string, 0, cfg.Runs)

		for runIdx := range cfg.Runs {
			order := []string{"baseline", "candidate"}
			if runIdx%2 == 1 {
				order = []string{"candidate", "baseline"}
			}
			schedule = append(schedule, order)
			for orderIdx, armName := range order {
				if !time.Now().Before(overallDeadline) || ctx.Err() != nil {
					timedOut = true
					skipped := skippedTrialRecord(runIdx, orderIdx, armName, fix)
					armTrials[armName] = append(armTrials[armName], skipped)
					totalFailures++
					continue
				}
				record, rawLatencies, trialTimedOut := runTrial(
					ctx,
					trialParams{
						arm:             armName,
						factory:         armFactories[armName],
						fixture:         fix,
						plan:            plan,
						runIndex:        runIdx,
						orderIndex:      orderIdx,
						clients:         cfg.Clients,
						trialTimeout:    cfg.TrialTimeout,
						overallDeadline: overallDeadline,
						progress:        printer,
					},
				)
				armTrials[armName] = append(armTrials[armName], record)
				totalFailures += record.Failures
				if trialTimedOut {
					timedOut = true
				}
				if record.OK {
					for c, bucket := range rawLatencies {
						armRaw[armName][c].merge(bucket)
					}
				}
			}
		}

		baseSummary := summarizeArm(armTrials["baseline"], armRaw["baseline"], cfg.Clients, cfg.Warmup, cfg.Count)
		candSummary := summarizeArm(armTrials["candidate"], armRaw["candidate"], cfg.Clients, cfg.Warmup, cfg.Count)
		resultsReport[strconv.Itoa(size)] = SizeResult{
			Notes:    size,
			Schedule: schedule,
			Arms: map[string]ArmReport{
				"baseline":  {Summary: baseSummary, Runs: armTrials["baseline"]},
				"candidate": {Summary: candSummary, Runs: armTrials["candidate"]},
			},
			Comparison: buildComparison(baseSummary, candSummary, cfg.Clients),
		}
	}

	allSizesDone := len(resultsReport) == len(cfg.Sizes)
	allRunsOK := allSizesDone
	if allRunsOK {
		for _, size := range cfg.Sizes {
			sr := resultsReport[strconv.Itoa(size)]
			if sr.Arms["baseline"].Summary.RunsSucceeded != cfg.Runs ||
				sr.Arms["candidate"].Summary.RunsSucceeded != cfg.Runs {
				allRunsOK = false
				break
			}
		}
	}
	overallOK := totalFailures == 0 && !timedOut && allRunsOK
	elapsed := elapsedMS(overallStart, time.Now())
	printer.emit(fmt.Sprintf("finished ok=%t failures=%d timed_out=%t elapsed_ms=%.3f", overallOK, totalFailures, timedOut, elapsed))

	report := CompareReport{
		SchemaVersion: SchemaVersion,
		Spec:          SpecID,
		OK:            overallOK,
		Failures:      totalFailures,
		TimedOut:      timedOut,
		ElapsedMS:     elapsed,
		Environment: EnvironmentInfo{
			Mode:                "local_docker_loopback",
			HardwareAttestation: false,
			Authorization:       "mock",
			Data:                "synthetic",
			Platform:            runtime.GOOS,
			Machine:             runtime.GOARCH,
			GoVersion:           runtime.Version(),
			Image:               cfg.Image,
			Limitations: []string{
				"Local Docker + loopback transport only; does not measure AWS network, S3, KMS, or Firecracker latency.",
				"Uses synthetic test recipient without Nitro hardware PCR enforcement.",
				"Uses mock authorization callbacks without Cognito, Verified Permissions, or GitHub API checks.",
			},
		},
		Config: ConfigInfo{
			Runs:          cfg.Runs,
			Count:         cfg.Count,
			Warmup:        cfg.Warmup,
			Sizes:         slices.Clone(cfg.Sizes),
			Clients:       slices.Clone(cfg.Clients),
			TimeoutS:      cfg.Timeout.Seconds(),
			TrialTimeoutS: cfg.TrialTimeout.Seconds(),
		},
		Fixtures: fixturesReport,
		Results:  resultsReport,
	}

	if !report.OK {
		if report.TimedOut {
			return report, fmt.Errorf("%w: %w (failures=%d)", ErrCompareFailed, ErrDeadlineExceeded, report.Failures)
		}
		return report, fmt.Errorf("%w (failures=%d)", ErrCompareFailed, report.Failures)
	}
	return report, nil
}
