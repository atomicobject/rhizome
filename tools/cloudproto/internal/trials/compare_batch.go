package trials

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

type warmLatencyBuckets struct {
	all          []float64
	admission    []float64
	search       []float64
	uniqueSearch []float64
	broadSearch  []float64
	read         []float64
	batchElapsed []float64
}

func (b *warmLatencyBuckets) clone() warmLatencyBuckets {
	return warmLatencyBuckets{
		all:          slices.Clone(b.all),
		admission:    slices.Clone(b.admission),
		search:       slices.Clone(b.search),
		uniqueSearch: slices.Clone(b.uniqueSearch),
		broadSearch:  slices.Clone(b.broadSearch),
		read:         slices.Clone(b.read),
		batchElapsed: slices.Clone(b.batchElapsed),
	}
}

func (b *warmLatencyBuckets) merge(other *warmLatencyBuckets) {
	if other == nil {
		return
	}
	b.all = append(b.all, other.all...)
	b.admission = append(b.admission, other.admission...)
	b.search = append(b.search, other.search...)
	b.uniqueSearch = append(b.uniqueSearch, other.uniqueSearch...)
	b.broadSearch = append(b.broadSearch, other.broadSearch...)
	b.read = append(b.read, other.read...)
	b.batchElapsed = append(b.batchElapsed, other.batchElapsed...)
}

func newClientLatencyBuckets(clients []int) map[int]*warmLatencyBuckets {
	m := make(map[int]*warmLatencyBuckets, len(clients))
	for _, c := range clients {
		m[c] = &warmLatencyBuckets{}
	}
	return m
}

func checkDeadline(ctx context.Context, deadline time.Time, label string) error {
	if !time.Now().Before(deadline) {
		return deadlineErr(label)
	}
	if ctx != nil && ctx.Err() != nil {
		return deadlineErr(label)
	}
	return nil
}

func checkedRequest(
	ctx context.Context,
	guest hosted.Guest,
	subject, operation, value string,
	deadline time.Time,
	label string,
) (hosted.Reply, float64, int, float64, error) {
	if err := checkDeadline(ctx, deadline, label); err != nil {
		return hosted.Reply{}, 0, 0, 0, err
	}
	var authCalls atomic.Int64
	var admissionNanos atomic.Int64
	var authErrMu sync.Mutex
	var firstAuthErr error

	start := time.Now()
	auth := func(authCtx context.Context) error {
		// Both protocols call authorize after acquiring their transport slot.
		if authCalls.Add(1) == 1 {
			admissionNanos.Store(time.Since(start).Nanoseconds())
		}
		if err := checkDeadline(authCtx, deadline, label); err != nil {
			authErrMu.Lock()
			if firstAuthErr == nil {
				firstAuthErr = err
			}
			authErrMu.Unlock()
			return err
		}
		return nil
	}

	reply, err := guest.Request(ctx, subject, operation, value, auth)
	elapsed := elapsedMS(start, time.Now())

	authErrMu.Lock()
	capturedAuthErr := firstAuthErr
	authErrMu.Unlock()

	if err != nil {
		if isDeadline(err) || (capturedAuthErr != nil && isDeadline(capturedAuthErr)) || ctx.Err() != nil {
			return hosted.Reply{}, elapsed, int(authCalls.Load()), 0, deadlineErr(label)
		}
		return hosted.Reply{}, elapsed, int(authCalls.Load()), 0, err
	}
	if capturedAuthErr != nil {
		return hosted.Reply{}, elapsed, int(authCalls.Load()), 0, capturedAuthErr
	}
	calls := int(authCalls.Load())
	if calls < 1 {
		return hosted.Reply{}, elapsed, 0, 0, fmt.Errorf("%w: authorization callback was not invoked", ErrVerification)
	}
	admission := durationMS(time.Duration(admissionNanos.Load()))
	return reply, elapsed, calls, admission, nil
}

type warmBatchResult struct {
	expected  int
	succeeded int
	failures  int
	authCalls int
	elapsedMS float64
	buckets   warmLatencyBuckets
	errors    []ErrorRecord
	timedOut  bool
}

func executeWarmBatch(
	ctx context.Context,
	guest hosted.Guest,
	items []WorkloadItem,
	clients int,
	fix Fixture,
	handleByIndex map[int]string,
	expectedBroad map[string][]string,
	deadline time.Time,
	label string,
) warmBatchResult {
	expected := len(items)
	if expected == 0 {
		return warmBatchResult{}
	}

	var mu sync.Mutex
	var res warmBatchResult
	res.expected = expected
	errorCount := 0
	var abort atomic.Bool

	batchCtx, batchCancel := context.WithDeadline(ctx, deadline)
	defer batchCancel()

	runOne := func(item WorkloadItem) {
		if abort.Load() {
			return
		}
		var reply hosted.Reply
		var ms, admission float64
		var calls int
		var err error

		switch item.Kind {
		case KindUniqueSearch:
			query := fix.Probes[item.NoteIndex].Query
			want := handleByIndex[item.NoteIndex]
			reply, ms, calls, admission, err = checkedRequest(batchCtx, guest, item.Subject, "search", query, deadline, label)
			if err == nil && (len(reply.Handles) != 1 || reply.Handles[0] != want) {
				err = fmt.Errorf("%w: unique search result mismatch", ErrVerification)
			}
		case KindBroadSearch:
			want := expectedBroad[item.Term]
			reply, ms, calls, admission, err = checkedRequest(batchCtx, guest, item.Subject, "search", item.Term, deadline, label)
			if err == nil && !slices.Equal(reply.Handles, want) {
				err = fmt.Errorf("%w: broad search result mismatch", ErrVerification)
			}
		default:
			handle := handleByIndex[item.NoteIndex]
			wantBody := fix.Probes[item.NoteIndex].Body
			reply, ms, calls, admission, err = checkedRequest(batchCtx, guest, item.Subject, "read", handle, deadline, label)
			if err == nil && !bytes.Equal(reply.Body, wantBody) {
				err = fmt.Errorf("%w: note read body mismatch", ErrVerification)
			}
		}

		if err != nil {
			mu.Lock()
			errorCount++
			if isDeadline(err) {
				res.timedOut = true
				abort.Store(true)
				batchCancel()
			}
			if len(res.errors) < maxRecordedErrors {
				res.errors = append(res.errors, safeErrorRecord(label, err, &fix))
			}
			if errorCount >= maxSeriesErrors {
				abort.Store(true)
			}
			mu.Unlock()
			return
		}

		mu.Lock()
		res.succeeded++
		res.authCalls += calls
		res.buckets.all = append(res.buckets.all, ms)
		res.buckets.admission = append(res.buckets.admission, admission)
		if item.Operation == "search" {
			res.buckets.search = append(res.buckets.search, ms)
			if item.Kind == KindUniqueSearch {
				res.buckets.uniqueSearch = append(res.buckets.uniqueSearch, ms)
			} else {
				res.buckets.broadSearch = append(res.buckets.broadSearch, ms)
			}
		} else {
			res.buckets.read = append(res.buckets.read, ms)
		}
		mu.Unlock()
	}

	batchStart := time.Now()
	if clients == 1 {
		for _, item := range items {
			if abort.Load() {
				break
			}
			runOne(item)
		}
	} else {
		runConcurrentBatch(batchCtx, batchCancel, clients, expected, deadline, label, fix, items, &abort, &mu, &res, runOne)
	}

	elapsed := elapsedMS(batchStart, time.Now())
	mu.Lock()
	snapshot := warmBatchResult{
		expected:  res.expected,
		succeeded: res.succeeded,
		failures:  max(errorCount, expected-res.succeeded),
		authCalls: res.authCalls,
		elapsedMS: elapsed,
		buckets:   res.buckets.clone(),
		errors:    slices.Clone(res.errors),
		timedOut:  res.timedOut,
	}
	mu.Unlock()
	return snapshot
}

func runConcurrentBatch(
	batchCtx context.Context,
	batchCancel context.CancelFunc,
	clients, expected int,
	deadline time.Time,
	label string,
	fix Fixture,
	items []WorkloadItem,
	abort *atomic.Bool,
	mu *sync.Mutex,
	res *warmBatchResult,
	runOne func(WorkloadItem),
) {
	workerCount := min(clients, expected)
	var arrived atomic.Int32
	startCh := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(workerCount)

	for wid := range workerCount {
		go func(id int) {
			defer wg.Done()
			if err := checkDeadline(batchCtx, deadline, label); err != nil {
				mu.Lock()
				res.timedOut = true
				if len(res.errors) < maxRecordedErrors {
					res.errors = append(res.errors, safeErrorRecord(label, err, &fix))
				}
				mu.Unlock()
				abort.Store(true)
				batchCancel()
				return
			}
			if int(arrived.Add(1)) == workerCount {
				close(startCh)
			}
			select {
			case <-startCh:
			case <-batchCtx.Done():
				mu.Lock()
				res.timedOut = true
				if len(res.errors) < maxRecordedErrors {
					res.errors = append(res.errors, safeErrorRecord(label, deadlineErr(label), &fix))
				}
				mu.Unlock()
				abort.Store(true)
				return
			}
			for idx := id; idx < expected; idx += workerCount {
				if abort.Load() {
					break
				}
				runOne(items[idx])
			}
		}(wid)
	}

	doneCh := make(chan struct{})
	go func() {
		wg.Wait()
		close(doneCh)
	}()

	select {
	case <-doneCh:
	case <-batchCtx.Done():
		abort.Store(true)
		mu.Lock()
		res.timedOut = true
		if len(res.errors) < maxRecordedErrors {
			res.errors = append(res.errors, safeErrorRecord(label, deadlineErr(label), &fix))
		}
		mu.Unlock()
		grace := time.NewTimer(250 * time.Millisecond)
		select {
		case <-doneCh:
		case <-grace.C:
		}
		grace.Stop()
	}
}
