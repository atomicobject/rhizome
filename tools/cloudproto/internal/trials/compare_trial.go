package trials

import (
	"bytes"
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

type trialParams struct {
	arm             string
	factory         Factory
	fixture         Fixture
	plan            WorkloadPlan
	runIndex        int
	orderIndex      int
	clients         []int
	trialTimeout    time.Duration
	overallDeadline time.Time
	progress        *progressPrinter
}

func collectGuestMetrics(guest hosted.Guest, fix *Fixture, claimAuthCalls int, openObjBytes *int64) (hosted.Metrics, map[string]any) {
	m := guest.Metrics()
	out := map[string]any{
		"preboot_ms":                  durationMS(m.Preboot),
		"guest_open_ms":               durationMS(m.Open),
		"reader_peak_rss_at_open_kib": m.PeakRSSKiB,
		"object_bytes":                m.ObjectBytes,
	}
	if claimAuthCalls >= 0 {
		out["claim_auth_calls"] = int64(claimAuthCalls)
	}
	if openObjBytes != nil {
		out["warm_object_bytes"] = m.ObjectBytes - *openObjBytes
	}
	if mp, ok := guest.(MetricsProvider); ok {
		if raw := mp.ExtraMetrics(); raw != nil {
			if sanitized, ok := sanitizeMetricValue(raw, fix, 0).(map[string]any); ok {
				for k, v := range sanitized {
					out[k] = v
				}
			}
		}
	}
	return m, out
}

func metricNonZero(v any) bool {
	if v == nil {
		return false
	}
	if b, ok := v.(bool); ok {
		return b
	}
	if f, ok := asFiniteFloat(v); ok {
		return f != 0
	}
	return false
}

func extractPeakRSSKiB(m hosted.Metrics, snap map[string]any) int64 {
	if m.PeakRSSKiB > 0 {
		return m.PeakRSSKiB
	}
	if f, ok := asFiniteFloat(snap["reader_peak_rss_at_open_kib"]); ok && f > 0 {
		return int64(f)
	}
	return 0
}

func runTrial(ctx context.Context, p trialParams) (TrialRecord, map[int]*warmLatencyBuckets, bool) {
	trialDeadline := time.Now().Add(p.trialTimeout)
	if p.overallDeadline.Before(trialDeadline) {
		trialDeadline = p.overallDeadline
	}
	trialCtx, trialCancel := context.WithDeadline(ctx, trialDeadline)
	defer trialCancel()

	firstProbeIdx := p.runIndex % len(p.fixture.Probes)
	firstProbe := p.fixture.Probes[firstProbeIdx]

	rec := TrialRecord{
		Run:             p.runIndex,
		OrderIndex:      p.orderIndex,
		Arm:             p.arm,
		Notes:           p.fixture.NoteCount,
		FirstProbeIndex: firstProbeIdx,
		BroadHitCounts:  map[string]int{},
		OpenMetrics:     map[string]any{},
		Warm:            map[string]WarmSeriesRecord{},
		FinalMetrics:    map[string]any{},
	}
	rawLatencies := make(map[int]*warmLatencyBuckets, len(p.clients))

	recordFailure := func(stage string, err error) {
		rec.Failures++
		if isDeadline(err) {
			rec.TimedOut = true
		}
		if len(rec.Errors) < maxRecordedErrors {
			rec.Errors = append(rec.Errors, safeErrorRecord(stage, err, &p.fixture))
		}
	}

	p.progress.emit(fmt.Sprintf("notes=%d run=%d order=%d arm=%s starting", p.fixture.NoteCount, p.runIndex+1, p.orderIndex+1, p.arm))

	execute := func() {
		stage := "prepare"
		if err := checkDeadline(trialCtx, trialDeadline, "trial"); err != nil {
			recordFailure(stage, err)
			return
		}
		guest, err := p.factory(trialCtx, p.fixture.Vault, p.fixture.Revision, p.fixture.Key, p.fixture.Ciphertext)
		if err != nil {
			recordFailure(stage, err)
			return
		}
		if guest == nil {
			recordFailure(stage, fmt.Errorf("%w: factory returned nil guest", ErrVerification))
			return
		}
		defer func() {
			if closeErr := guest.Close(); closeErr != nil {
				recordFailure("cleanup", closeErr)
			}
		}()

		stage = "claim"
		if err := checkDeadline(trialCtx, trialDeadline, stage); err != nil {
			recordFailure(stage, err)
			return
		}
		runSuffix, err := randomHex(6)
		if err != nil {
			recordFailure(stage, err)
			return
		}
		leaseID, err := randomHex(16)
		if err != nil {
			recordFailure(stage, err)
			return
		}
		var claimAuthCalls atomic.Int64
		var openAuthErrMu sync.Mutex
		var openAuthErr error
		openAuth := func(authCtx context.Context) error {
			claimAuthCalls.Add(1)
			if err := checkDeadline(authCtx, trialDeadline, "claim"); err != nil {
				openAuthErrMu.Lock()
				if openAuthErr == nil {
					openAuthErr = err
				}
				openAuthErrMu.Unlock()
				return err
			}
			return nil
		}

		t0 := time.Now()
		err = guest.Open(trialCtx, hosted.Assignment{
			Run:        "rzm-" + runSuffix,
			Vault:      p.fixture.Vault,
			Revision:   p.fixture.Revision,
			Lease:      leaseID,
			Generation: 1,
			Ciphertext: p.fixture.Ciphertext,
		}, openAuth)
		tClaim := time.Now()
		if err != nil {
			if isDeadline(err) || trialCtx.Err() != nil {
				recordFailure(stage, deadlineErr(stage))
			} else {
				recordFailure(stage, err)
			}
			return
		}
		openAuthErrMu.Lock()
		capturedOpenAuthErr := openAuthErr
		openAuthErrMu.Unlock()
		if capturedOpenAuthErr != nil {
			recordFailure(stage, capturedOpenAuthErr)
			return
		}
		if claimAuthCalls.Load() < 1 {
			recordFailure(stage, fmt.Errorf("%w: open authorization callback was not invoked", ErrVerification))
			return
		}

		stage = "first_search"
		searchReply, _, searchAuth, _, err := checkedRequest(trialCtx, guest, "u1", "search", firstProbe.Query, trialDeadline, stage)
		tSearch := time.Now()
		if err != nil {
			recordFailure(stage, err)
			return
		}
		if len(searchReply.Handles) != 1 || searchReply.Handles[0] == "" {
			recordFailure(stage, fmt.Errorf("%w: first search did not return a single note handle", ErrVerification))
			return
		}

		stage = "first_read"
		readReply, _, readAuth, _, err := checkedRequest(trialCtx, guest, "u1", "read", searchReply.Handles[0], trialDeadline, stage)
		tRead := time.Now()
		if err != nil {
			recordFailure(stage, err)
			return
		}
		if !bytes.Equal(readReply.Body, firstProbe.Body) {
			recordFailure(stage, fmt.Errorf("%w: first read body mismatch", ErrVerification))
			return
		}

		rec.Cold = ColdRecord{
			ClaimMS:             floatPtr(elapsedMS(t0, tClaim)),
			FirstSearchMS:       floatPtr(elapsedMS(tClaim, tSearch)),
			FirstReadMS:         floatPtr(elapsedMS(tSearch, tRead)),
			FirstVerifiedPairMS: floatPtr(elapsedMS(t0, tRead)),
			AuthCalls:           searchAuth + readAuth,
		}

		openM, openSnap := collectGuestMetrics(guest, &p.fixture, int(claimAuthCalls.Load()), nil)
		rec.OpenMetrics = openSnap
		rec.PeakRSSKiB = extractPeakRSSKiB(openM, openSnap)

		handleByIndex, expectedBroad, errStage, err := setupTrialOracle(
			trialCtx, guest, p.fixture, p.plan, firstProbeIdx, searchReply.Handles[0], trialDeadline, rec.BroadHitCounts,
		)
		if err != nil {
			recordFailure(errStage, err)
			return
		}

		for _, c := range p.clients {
			warmupStage := fmt.Sprintf("warmup_c%d", c)
			if err := checkDeadline(trialCtx, trialDeadline, warmupStage); err != nil {
				recordFailure(warmupStage, err)
				return
			}
			warmupRes := executeWarmBatch(
				trialCtx, guest, p.plan.WarmupItems, c, p.fixture, handleByIndex, expectedBroad, trialDeadline, warmupStage,
			)
			if warmupRes.timedOut {
				rec.TimedOut = true
			}
			if warmupRes.failures > 0 {
				rec.Failures += warmupRes.failures
				for _, e := range warmupRes.errors {
					if len(rec.Errors) < maxRecordedErrors {
						rec.Errors = append(rec.Errors, e)
					}
				}
			}

			warmStage := fmt.Sprintf("warm_c%d", c)
			if err := checkDeadline(trialCtx, trialDeadline, warmStage); err != nil {
				recordFailure(warmStage, err)
				return
			}
			measuredRes := executeWarmBatch(
				trialCtx, guest, p.plan.MeasuredItems, c, p.fixture, handleByIndex, expectedBroad, trialDeadline, warmStage,
			)
			if measuredRes.timedOut {
				rec.TimedOut = true
			}
			if measuredRes.failures > 0 {
				rec.Failures += measuredRes.failures
				for _, e := range measuredRes.errors {
					if len(rec.Errors) < maxRecordedErrors {
						rec.Errors = append(rec.Errors, e)
					}
				}
			}

			seriesOK := warmupRes.failures == 0 && measuredRes.failures == 0 && !warmupRes.timedOut && !measuredRes.timedOut
			rec.Warm[strconv.Itoa(c)] = WarmSeriesRecord{
				Clients:         c,
				OK:              seriesOK,
				WarmupDiscarded: len(p.plan.WarmupItems),
				WarmupFailures:  warmupRes.failures,
				Expected:        measuredRes.expected,
				Succeeded:       measuredRes.succeeded,
				Failures:        measuredRes.failures,
				AuthCalls:       measuredRes.authCalls,
				ElapsedMS:       measuredRes.elapsedMS,
				All:             summarizeLatency(measuredRes.buckets.all),
				Admission:       summarizeLatency(measuredRes.buckets.admission),
				Search:          summarizeLatency(measuredRes.buckets.search),
				UniqueSearch:    summarizeLatency(measuredRes.buckets.uniqueSearch),
				BroadSearch:     summarizeLatency(measuredRes.buckets.broadSearch),
				Read:            summarizeLatency(measuredRes.buckets.read),
			}
			b := measuredRes.buckets
			if seriesOK {
				b.batchElapsed = []float64{measuredRes.elapsedMS}
			}
			rawLatencies[c] = &b
		}

		stage = "final_metrics"
		finalM, finalSnap := collectGuestMetrics(guest, &p.fixture, -1, &openM.ObjectBytes)
		rec.FinalMetrics = finalSnap
		if metricNonZero(finalSnap["forbidden_s3_ops"]) {
			recordFailure(stage, fmt.Errorf("%w: mock S3 observed forbidden operations", ErrVerification))
			return
		}
		if finalM.ObjectBytes > openM.ObjectBytes {
			recordFailure(stage, fmt.Errorf("%w: reader refetched snapshot object during warm reads", ErrVerification))
			return
		}
		if p.arm == "baseline" && metricNonZero(finalSnap["warm_relay_object_bytes"]) {
			recordFailure(stage, fmt.Errorf("%w: baseline refetched snapshot object during warm reads", ErrVerification))
			return
		}
	}

	execute()

	allSeriesOK := len(rec.Warm) == len(p.clients)
	if allSeriesOK {
		for _, c := range p.clients {
			if !rec.Warm[strconv.Itoa(c)].OK {
				allSeriesOK = false
				break
			}
		}
	}
	rec.OK = rec.Failures == 0 && !rec.TimedOut && rec.Cold.FirstVerifiedPairMS != nil && allSeriesOK

	emitTrialSummary(p, rec)
	return rec, rawLatencies, rec.TimedOut
}

func emitTrialSummary(p trialParams, rec TrialRecord) {
	if rec.OK {
		c1 := formatOptionalMS(rec.Warm["1"].All.P50MS)
		c4 := formatOptionalMS(rec.Warm["4"].All.P50MS)
		p.progress.emit(fmt.Sprintf(
			"notes=%d run=%d arm=%s ok first_pair_ms=%.3f c1_p50_ms=%s c4_p50_ms=%s",
			p.fixture.NoteCount, p.runIndex+1, p.arm, *rec.Cold.FirstVerifiedPairMS, c1, c4,
		))
		return
	}
	types := make([]string, 0, min(3, len(rec.Errors)))
	for i := 0; i < len(rec.Errors) && i < 3; i++ {
		types = append(types, rec.Errors[i].Type)
	}
	errSummary := strings.Join(types, ",")
	if errSummary == "" {
		errSummary = "unknown"
	}
	p.progress.emit(fmt.Sprintf(
		"notes=%d run=%d arm=%s FAILED failures=%d timed_out=%t errors=%s",
		p.fixture.NoteCount, p.runIndex+1, p.arm, rec.Failures, rec.TimedOut, errSummary,
	))
}

func formatOptionalMS(v *float64) string {
	if v == nil {
		return "none"
	}
	return strconv.FormatFloat(*v, 'f', 3, 64)
}
