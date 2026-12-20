package trials_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/testcli"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/trials"
)

var (
	compareArtifactsOnce sync.Once
	compareArtifactsDir  string
	compareArtifactsErr  error
)

func TestMain(m *testing.M) {
	code := m.Run()
	if compareArtifactsDir != "" {
		_ = os.RemoveAll(compareArtifactsDir)
	}
	os.Exit(code)
}

func resolveCompareArtifacts(t *testing.T) string {
	t.Helper()
	compareArtifactsOnce.Do(func() {
		repoRoot, err := testcli.FindRepoRoot()
		if err != nil {
			compareArtifactsErr = fmt.Errorf("locate repo root: %w", err)
			return
		}
		dir, err := os.MkdirTemp("", "trials-compare-artifacts-*")
		if err != nil {
			compareArtifactsErr = fmt.Errorf("mkdtemp artifacts: %w", err)
			return
		}

		var (
			wg      sync.WaitGroup
			errMu   sync.Mutex
			firstEr error
		)
		setErr := func(e error) {
			if e == nil {
				return
			}
			errMu.Lock()
			if firstEr == nil {
				firstEr = e
			}
			errMu.Unlock()
		}

		buildBin := func(outName, pkg string) {
			defer wg.Done()
			cmd := exec.Command("go", "build", "-mod=vendor", "-tags", "fts5", "-ldflags=-w", "-o", filepath.Join(dir, outName), pkg)
			cmd.Dir = repoRoot
			if out, err := cmd.CombinedOutput(); err != nil {
				setErr(fmt.Errorf("build %s failed: %w\n%s", outName, err, string(out)))
			}
		}

		wg.Add(1)
		go buildBin("cloudpublish", "./tools/cloudproto/cmd/cloudpublish")

		preBuilt := strings.TrimSpace(os.Getenv(testcli.EnvVar))
		if preBuilt == "" {
			preBuilt = strings.TrimSpace(os.Getenv(testcli.FallbackEnvVar))
		}
		if preBuilt != "" {
			abs, err := filepath.Abs(preBuilt)
			if err != nil {
				setErr(fmt.Errorf("resolve prebuilt rzm-cli %q: %w", preBuilt, err))
			} else if info, err := os.Stat(abs); err != nil || info.IsDir() {
				setErr(fmt.Errorf("prebuilt rzm-cli %q is not a regular file", abs))
			} else if err := os.Symlink(abs, filepath.Join(dir, "rzm-cli")); err != nil {
				setErr(fmt.Errorf("symlink prebuilt rzm-cli: %w", err))
			}
		} else {
			wg.Add(1)
			go buildBin("rzm-cli", ".")
		}

		wg.Wait()
		if firstEr != nil {
			_ = os.RemoveAll(dir)
			compareArtifactsErr = firstEr
			return
		}
		compareArtifactsDir = dir
	})
	if compareArtifactsErr != nil {
		t.Fatal(compareArtifactsErr)
	}
	return compareArtifactsDir
}

func makeFakeFixture(noteCount int) trials.Fixture {
	vault := fmt.Sprintf("fake-%d-a1b2c3d4", noteCount)
	revision := fmt.Sprintf("r1-%08x", noteCount)
	key := sha256.Sum256([]byte("key:" + vault + ":" + revision))
	probes := make([]trials.Probe, noteCount)
	for i := range noteCount {
		sum := sha256.Sum256([]byte(fmt.Sprintf("%s:%s:%d", vault, revision, i)))
		token := "rzms" + hex.EncodeToString(sum[:10]) + "9"
		body := fmt.Sprintf(
			"# Synthetic Note %05d\n\nSentinel %s identifies note %d in vault %s revision %s for topic architecture and indexing.\n%s\n",
			i, token, i, vault, revision, strings.Repeat("extra ", (i%4)+1),
		)
		probes[i] = trials.Probe{Query: token, Body: []byte(body)}
	}
	vSum := sha256.Sum256([]byte(vault))
	ciphertext := append([]byte("RCSP\x01"), bytes.Repeat(vSum[:], 16)...)
	indices := make([]int, noteCount)
	for i := range indices {
		indices[i] = i
	}
	matches := map[string][]int{}
	for _, term := range trials.BroadTerms {
		matches[term] = indices
	}
	return trials.Fixture{
		BroadMatches: matches,
		Vault:        vault,
		Revision:     revision,
		NoteCount:    noteCount,
		Key:          key,
		Ciphertext:   ciphertext,
		Probes:       probes,
		BuildMS:      1.25,
	}
}

type fakeGuestOpts struct {
	notes               [][]byte
	readyVMHit          bool
	claimDelay          time.Duration
	requestDelay        time.Duration
	skipOpenAuth        bool
	skipRequestAuth     bool
	corruptFirstRead    bool
	corruptReadOnCall   int
	corruptSearchOnCall int
	searchResultLimit   int
	aliasBroadHandles   bool
	failOpen            bool
	failClose           bool
	refetchWarmObject   bool
	extraMetrics        map[string]any
	onAssignment        func(hosted.Assignment)
	traceOut            *[]string
	traceMu             *sync.Mutex
	concurrencyMax      *int
	concurrencyMu       *sync.Mutex
	closedCounter       *int
}

type fakeGuest struct {
	opts           fakeGuestOpts
	mu             sync.Mutex
	opened         bool
	closed         bool
	salt           string
	handleToBody   map[string][]byte
	orderedHandles []struct {
		handle string
		body   []byte
	}
	searchCalls int
	readCalls   int
	inFlight    int
	objectBytes int64
}

func newFakeGuest(opts fakeGuestOpts) *fakeGuest {
	return &fakeGuest{
		opts:         opts,
		salt:         fmt.Sprintf("%08x", time.Now().UnixNano()&0xffffffff),
		handleToBody: make(map[string][]byte, len(opts.notes)),
	}
}

func (g *fakeGuest) Recipient() (string, string) { return "fp-fake", "chal-fake" }

func (g *fakeGuest) Alive() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return !g.closed
}

func (g *fakeGuest) Open(ctx context.Context, a hosted.Assignment, check hosted.Authorize) error {
	if g.opts.onAssignment != nil {
		g.opts.onAssignment(a)
	}
	if g.opts.failOpen {
		return errors.New("injected claim failure")
	}
	if !g.opts.skipOpenAuth && check != nil {
		if err := check(ctx); err != nil {
			return err
		}
	}
	if g.opts.claimDelay > 0 {
		timer := time.NewTimer(g.opts.claimDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.orderedHandles = g.orderedHandles[:0]
	for i, body := range g.opts.notes {
		h := fmt.Sprintf("n_%s_%05d", g.salt, i)
		g.handleToBody[h] = body
		g.orderedHandles = append(g.orderedHandles, struct {
			handle string
			body   []byte
		}{handle: h, body: body})
	}
	g.objectBytes = int64(len(a.Ciphertext))
	g.opened = true
	return nil
}

func (g *fakeGuest) Request(ctx context.Context, subject, operation, value string, check hosted.Authorize) (hosted.Reply, error) {
	g.mu.Lock()
	opened := g.opened
	g.mu.Unlock()
	if !opened {
		return hosted.Reply{}, errors.New("reader not claimed")
	}
	if !g.opts.skipRequestAuth && check != nil {
		if err := check(ctx); err != nil {
			return hosted.Reply{}, err
		}
	}

	g.mu.Lock()
	g.inFlight++
	cur := g.inFlight
	g.mu.Unlock()
	if g.opts.concurrencyMax != nil {
		g.opts.concurrencyMu.Lock()
		if cur > *g.opts.concurrencyMax {
			*g.opts.concurrencyMax = cur
		}
		g.opts.concurrencyMu.Unlock()
	}
	defer func() {
		g.mu.Lock()
		g.inFlight--
		g.mu.Unlock()
	}()

	if g.opts.requestDelay > 0 {
		timer := time.NewTimer(g.opts.requestDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return hosted.Reply{}, ctx.Err()
		case <-timer.C:
		}
	}

	switch operation {
	case "search":
		g.mu.Lock()
		g.searchCalls++
		callNum := g.searchCalls
		ordered := g.orderedHandles
		g.mu.Unlock()
		if g.opts.traceOut != nil {
			g.opts.traceMu.Lock()
			*g.opts.traceOut = append(*g.opts.traceOut, subject+"|search|"+value)
			g.opts.traceMu.Unlock()
		}
		if g.opts.corruptSearchOnCall > 0 && callNum == g.opts.corruptSearchOnCall {
			return hosted.Reply{Handles: []string{"n_wrong_handle"}}, nil
		}
		needle := bytes.ToLower([]byte(value))
		limit := 25
		if g.opts.searchResultLimit > 0 {
			limit = g.opts.searchResultLimit
		}
		var hits []string
		for _, item := range ordered {
			if bytes.Contains(bytes.ToLower(item.body), needle) {
				hits = append(hits, item.handle)
				if len(hits) == limit {
					break
				}
			}
		}
		if g.opts.aliasBroadHandles && len(hits) >= 2 {
			aliased := make([]string, len(hits))
			g.mu.Lock()
			firstBody := g.handleToBody[hits[0]]
			for i := range aliased {
				h := fmt.Sprintf("alias_%s_%05d", g.salt, i)
				g.handleToBody[h] = firstBody
				aliased[i] = h
			}
			g.mu.Unlock()
			hits = aliased
		}
		if !g.opts.skipRequestAuth && check != nil {
			if err := check(ctx); err != nil {
				return hosted.Reply{}, err
			}
		}
		return hosted.Reply{Handles: hits}, nil

	case "read":
		g.mu.Lock()
		g.readCalls++
		readNum := g.readCalls
		body, ok := g.handleToBody[value]
		if g.opts.refetchWarmObject && readNum > 2 {
			g.objectBytes += 1024
		}
		g.mu.Unlock()
		if g.opts.traceOut != nil {
			g.opts.traceMu.Lock()
			*g.opts.traceOut = append(*g.opts.traceOut, subject+"|read|handle")
			g.opts.traceMu.Unlock()
		}
		if !ok {
			return hosted.Reply{}, trials.ErrStaleHandle
		}
		if !g.opts.skipRequestAuth && check != nil {
			if err := check(ctx); err != nil {
				return hosted.Reply{}, err
			}
		}
		if g.opts.corruptFirstRead && readNum == 1 {
			return hosted.Reply{Body: []byte("corrupted note bytes")}, nil
		}
		if g.opts.corruptReadOnCall > 0 && readNum == g.opts.corruptReadOnCall {
			return hosted.Reply{Body: []byte("corrupted warm note bytes")}, nil
		}
		return hosted.Reply{Body: bytes.Clone(body)}, nil
	default:
		return hosted.Reply{}, fmt.Errorf("unsupported operation: %s", operation)
	}
}

func (g *fakeGuest) Metrics() hosted.Metrics {
	g.mu.Lock()
	defer g.mu.Unlock()
	openDur := 12 * time.Millisecond
	if g.opts.readyVMHit {
		openDur = 1500 * time.Microsecond
	}
	return hosted.Metrics{
		Preboot:     5 * time.Millisecond,
		Open:        openDur,
		PeakRSSKiB:  16384,
		ObjectBytes: g.objectBytes,
	}
}

func (g *fakeGuest) ExtraMetrics() map[string]any {
	g.mu.Lock()
	defer g.mu.Unlock()
	assignMS := 5.2
	if g.opts.readyVMHit {
		assignMS = 0.4
	}
	out := map[string]any{
		"ready_vm_hit":  g.opts.readyVMHit,
		"stages":        map[string]any{"assign_ms": assignMS},
		"request_count": g.searchCalls + g.readCalls,
	}
	for k, v := range g.opts.extraMetrics {
		out[k] = v
	}
	return out
}

func (g *fakeGuest) Close() error {
	g.mu.Lock()
	if g.closed {
		g.mu.Unlock()
		return nil
	}
	g.closed = true
	g.mu.Unlock()
	if g.opts.closedCounter != nil {
		*g.opts.closedCounter++
	}
	if g.opts.failClose {
		return errors.New("cleanup boom")
	}
	return nil
}

func probeBodies(probes []trials.Probe) [][]byte {
	out := make([][]byte, len(probes))
	for i, p := range probes {
		out[i] = p.Body
	}
	return out
}

func TestCompareAlternatingMatchedWorkloadWarmupConcurrencyAndStats(t *testing.T) {
	t.Parallel()
	var fixturesBuilt []int
	fixturesByVault := map[string]trials.Fixture{}
	builder := func(_ context.Context, _ string, noteCount int) (trials.Fixture, error) {
		fixturesBuilt = append(fixturesBuilt, noteCount)
		fix := makeFakeFixture(noteCount)
		fixturesByVault[fix.Vault] = fix
		return fix, nil
	}

	type callKey struct{ vault, arm string }
	var callOrder []callKey
	entered := map[string]int{"baseline": 0, "candidate": 0}
	closed := map[string]int{"baseline": 0, "candidate": 0}
	traces := map[string][][]string{"baseline": nil, "candidate": nil}
	type factoryArg struct {
		vault, rev string
		key        [32]byte
		ct         []byte
	}
	receivedArgs := map[string][]factoryArg{"baseline": nil, "candidate": nil}
	var assignments []hosted.Assignment
	var candConcMax int
	var concMu sync.Mutex

	makeFactory := func(arm string, claimDelay time.Duration, readyHit bool) trials.Factory {
		return func(_ context.Context, vault, revision string, key [32]byte, ciphertext []byte) (hosted.Guest, error) {
			fix := fixturesByVault[vault]
			receivedArgs[arm] = append(receivedArgs[arm], factoryArg{vault, revision, key, bytes.Clone(ciphertext)})
			callOrder = append(callOrder, callKey{vault, arm})
			entered[arm]++
			var trace []string
			var traceMu sync.Mutex
			traces[arm] = append(traces[arm], nil)
			slot := len(traces[arm]) - 1
			var reqDelay time.Duration
			var cMax *int
			if arm == "candidate" {
				reqDelay = 2 * time.Millisecond
				cMax = &candConcMax
			}
			closedCount := 0
			g := newFakeGuest(fakeGuestOpts{
				notes:          probeBodies(fix.Probes),
				readyVMHit:     readyHit,
				claimDelay:     claimDelay,
				requestDelay:   reqDelay,
				traceOut:       &trace,
				traceMu:        &traceMu,
				concurrencyMax: cMax,
				concurrencyMu:  &concMu,
				closedCounter:  &closedCount,
				onAssignment: func(a hosted.Assignment) {
					assignments = append(assignments, a)
				},
			})
			return &traceCommitGuest{
				fakeGuest: g,
				onClose: func() {
					closed[arm] += closedCount
					traces[arm][slot] = trace
				},
			}, nil
		}
	}

	var progressBuf bytes.Buffer
	cfg := trials.DefaultCompareConfig(
		"/unused",
		makeFactory("baseline", 3*time.Millisecond, false),
		makeFactory("candidate", time.Millisecond, true),
	)
	cfg.Runs = 5
	cfg.Count = 12
	cfg.Sizes = []int{16, 24}
	cfg.Clients = []int{1, 4}
	cfg.Warmup = 4
	cfg.Progress = &progressBuf
	cfg.FixtureBuilder = builder

	report, err := trials.CompareWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatalf("CompareWithConfig failed: %v", err)
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("marshal report: %v", err)
	}

	if !report.OK || report.Failures != 0 || report.TimedOut {
		t.Fatalf("unexpected report status: ok=%t failures=%d timedOut=%t", report.OK, report.Failures, report.TimedOut)
	}
	if !slices.Equal(fixturesBuilt, []int{16, 24}) {
		t.Fatalf("fixtures built = %v, want [16 24]", fixturesBuilt)
	}
	for _, arm := range []string{"baseline", "candidate"} {
		if entered[arm] != 10 || closed[arm] != 10 {
			t.Fatalf("arm %s lifecycle counts = entered %d closed %d, want 10/10", arm, entered[arm], closed[arm])
		}
	}
	if len(receivedArgs["baseline"]) != len(receivedArgs["candidate"]) {
		t.Fatalf("factory arg count mismatch")
	}
	for i := range receivedArgs["baseline"] {
		b, c := receivedArgs["baseline"][i], receivedArgs["candidate"][i]
		if b.vault != c.vault || b.rev != c.rev || b.key != c.key || !bytes.Equal(b.ct, c.ct) {
			t.Fatalf("run %d arms received different fixtures", i)
		}
	}
	for _, a := range assignments {
		if !strings.HasPrefix(a.Run, "rzm-") || a.Vault == "" || a.Revision == "" || len(a.Lease) != 32 || a.Generation != 1 || len(a.Ciphertext) == 0 {
			t.Fatalf("unexpected assignment: %+v", a)
		}
	}

	wantSchedule := [][]string{
		{"baseline", "candidate"},
		{"candidate", "baseline"},
		{"baseline", "candidate"},
		{"candidate", "baseline"},
		{"baseline", "candidate"},
	}
	for _, sizeKey := range []string{"16", "24"} {
		sr := report.Results[sizeKey]
		if len(sr.Schedule) != len(wantSchedule) {
			t.Fatalf("schedule len = %d", len(sr.Schedule))
		}
		for i := range wantSchedule {
			if !slices.Equal(sr.Schedule[i], wantSchedule[i]) {
				t.Fatalf("size %s run %d schedule = %v, want %v", sizeKey, i, sr.Schedule[i], wantSchedule[i])
			}
		}
		vault := report.Fixtures[sizeKey].Vault
		var observed []string
		for _, ck := range callOrder {
			if ck.vault == vault {
				observed = append(observed, ck.arm)
			}
		}
		var flatWant []string
		for _, pair := range wantSchedule {
			flatWant = append(flatWant, pair...)
		}
		if !slices.Equal(observed, flatWant) {
			t.Fatalf("size %s observed order = %v, want %v", sizeKey, observed, flatWant)
		}

		for _, tc := range []struct {
			arm      string
			readyHit bool
		}{{"baseline", false}, {"candidate", true}} {
			sum := sr.Arms[tc.arm].Summary
			if sum.RunsAttempted != 5 || sum.RunsSucceeded != 5 || sum.RunsFailed != 0 || sum.TotalFailures != 0 {
				t.Fatalf("unexpected arm summary counts: %+v", sum)
			}
			if sum.Cold.FirstVerifiedPairMS.N != 5 || sum.Cold.FirstVerifiedPairMS.P50MS == nil || sum.Cold.FirstVerifiedPairMS.P95MS == nil || len(sum.Cold.FirstVerifiedPairMS.RangeMS) != 2 {
				t.Fatalf("incomplete cold summary: %+v", sum.Cold.FirstVerifiedPairMS)
			}
			if sum.PeakRSSAtOpenKiB.N != 5 || sum.PeakRSSAtOpenKiB.P50 == nil || *sum.PeakRSSAtOpenKiB.P50 != 16384 {
				t.Fatalf("unexpected peak RSS summary: %+v", sum.PeakRSSAtOpenKiB)
			}
			for _, cKey := range []string{"1", "4"} {
				w := sum.Warm[cKey]
				if w.WarmupDiscardedPerRun != 4 || w.ExpectedTotal != 60 || w.SucceededTotal != 60 || w.FailuresTotal != 0 {
					t.Fatalf("unexpected warm totals for c=%s: %+v", cKey, w)
				}
				if w.All.N != 60 || w.Admission.N != 60 || *w.Admission.MinMS < 0 || *w.Admission.P95MS > *w.All.P95MS {
					t.Fatalf("unexpected admission/all stats for c=%s: adm=%+v all=%+v", cKey, w.Admission, w.All)
				}
				if w.Search.N != 30 || w.UniqueSearch.N != 15 || w.BroadSearch.N != 15 || w.Read.N != 30 || w.AuthCallsTotal != 120 || w.BatchElapsedMS.N != 5 {
					t.Fatalf("unexpected operation breakdown for c=%s: %+v", cKey, w)
				}
			}
			readyRaw, ok := sum.StageMetrics.Open["ready_vm_hit"].(trials.BoolSummary)
			if !ok {
				t.Fatalf("ready_vm_hit not summarized as BoolSummary: %T", sum.StageMetrics.Open["ready_vm_hit"])
			}
			wantTrue := 0
			wantFalse := 5
			if tc.readyHit {
				wantTrue, wantFalse = 5, 0
			}
			if readyRaw.N != 5 || readyRaw.True != wantTrue || readyRaw.False != wantFalse {
				t.Fatalf("ready_vm_hit = %+v, want true=%d false=%d", readyRaw, wantTrue, wantFalse)
			}
			assignSummary, ok := sum.StageMetrics.Open["stages.assign_ms"].(trials.NumberSummary)
			if !ok || assignSummary.N != 5 || assignSummary.P50 == nil || assignSummary.P95 == nil || len(assignSummary.Range) != 2 {
				t.Fatalf("stages.assign_ms = %+v", sum.StageMetrics.Open["stages.assign_ms"])
			}
		}
	}

	for i := range 10 {
		bTrace := slices.Clone(traces["baseline"][i])
		cTrace := slices.Clone(traces["candidate"][i])
		sort.Strings(bTrace)
		sort.Strings(cTrace)
		if !slices.Equal(bTrace, cTrace) {
			t.Fatalf("run %d workload trace mismatch between baseline and candidate", i)
		}
	}
	if candConcMax <= 1 {
		t.Fatalf("expected concurrent c=4 inflight > 1, got %d", candConcMax)
	}

	progressText := progressBuf.String()
	if !strings.Contains(progressText, "[compare_readers]") {
		t.Fatalf("expected progress prefix in %q", progressText)
	}
	for _, fix := range fixturesByVault {
		keyHex := hex.EncodeToString(fix.Key[:])
		for _, forbidden := range []string{keyHex, fix.Probes[0].Query, "Synthetic Note 00000"} {
			if bytes.Contains(encoded, []byte(forbidden)) || strings.Contains(progressText, forbidden) {
				t.Fatalf("sensitive string %q leaked to output", forbidden)
			}
		}
	}
}

type traceCommitGuest struct {
	*fakeGuest
	onClose func()
}

func (g *traceCommitGuest) Close() error {
	err := g.fakeGuest.Close()
	if g.onClose != nil {
		g.onClose()
	}
	return err
}

func TestCompareVerificationMissingAuthAndLifecycleFailures(t *testing.T) {
	t.Parallel()
	fix := makeFakeFixture(16)
	builder := func(_ context.Context, _ string, _ int) (trials.Fixture, error) { return fix, nil }
	goodBaseline := func(_ context.Context, _, _ string, _ [32]byte, _ []byte) (hosted.Guest, error) {
		return newFakeGuest(fakeGuestOpts{notes: probeBodies(fix.Probes)}), nil
	}

	scenarios := []struct {
		name          string
		expectedStage string
		expectCleanup bool
		factory       func(closed *int) trials.Factory
	}{
		{
			name:          "corrupt_first_read",
			expectedStage: "first_read",
			expectCleanup: true,
			factory: func(closed *int) trials.Factory {
				return func(_ context.Context, _, _ string, _ [32]byte, _ []byte) (hosted.Guest, error) {
					return newFakeGuest(fakeGuestOpts{notes: probeBodies(fix.Probes), corruptFirstRead: true, closedCounter: closed}), nil
				}
			},
		},
		{
			name:          "skip_open_authorize",
			expectedStage: "claim",
			expectCleanup: true,
			factory: func(closed *int) trials.Factory {
				return func(_ context.Context, _, _ string, _ [32]byte, _ []byte) (hosted.Guest, error) {
					return newFakeGuest(fakeGuestOpts{notes: probeBodies(fix.Probes), skipOpenAuth: true, closedCounter: closed}), nil
				}
			},
		},
		{
			name:          "skip_request_authorize",
			expectedStage: "first_search",
			expectCleanup: true,
			factory: func(closed *int) trials.Factory {
				return func(_ context.Context, _, _ string, _ [32]byte, _ []byte) (hosted.Guest, error) {
					return newFakeGuest(fakeGuestOpts{notes: probeBodies(fix.Probes), skipRequestAuth: true, closedCounter: closed}), nil
				}
			},
		},
		{
			name:          "corrupt_warm_search",
			expectedStage: "warm_c1",
			expectCleanup: true,
			factory: func(closed *int) trials.Factory {
				return func(_ context.Context, _, _ string, _ [32]byte, _ []byte) (hosted.Guest, error) {
					return newFakeGuest(fakeGuestOpts{notes: probeBodies(fix.Probes), corruptSearchOnCall: 18, closedCounter: closed}), nil
				}
			},
		},
		{
			name:          "corrupt_warm_read",
			expectedStage: "warm_c1",
			expectCleanup: true,
			factory: func(closed *int) trials.Factory {
				return func(_ context.Context, _, _ string, _ [32]byte, _ []byte) (hosted.Guest, error) {
					return newFakeGuest(fakeGuestOpts{notes: probeBodies(fix.Probes), corruptReadOnCall: 18, closedCounter: closed}), nil
				}
			},
		},
		{
			name:          "claim_error",
			expectedStage: "claim",
			expectCleanup: true,
			factory: func(closed *int) trials.Factory {
				return func(_ context.Context, _, _ string, _ [32]byte, _ []byte) (hosted.Guest, error) {
					return newFakeGuest(fakeGuestOpts{notes: probeBodies(fix.Probes), failOpen: true, closedCounter: closed}), nil
				}
			},
		},
		{
			name:          "prepare_error",
			expectedStage: "prepare",
			expectCleanup: false,
			factory: func(_ *int) trials.Factory {
				return func(_ context.Context, _, _ string, _ [32]byte, _ []byte) (hosted.Guest, error) {
					return nil, errors.New("prepare boom")
				}
			},
		},
		{
			name:          "cleanup_error",
			expectedStage: "cleanup",
			expectCleanup: true,
			factory: func(closed *int) trials.Factory {
				return func(_ context.Context, _, _ string, _ [32]byte, _ []byte) (hosted.Guest, error) {
					return newFakeGuest(fakeGuestOpts{notes: probeBodies(fix.Probes), failClose: true, closedCounter: closed}), nil
				}
			},
		},
		{
			name:          "warm_object_refetch",
			expectedStage: "final_metrics",
			expectCleanup: true,
			factory: func(closed *int) trials.Factory {
				return func(_ context.Context, _, _ string, _ [32]byte, _ []byte) (hosted.Guest, error) {
					return newFakeGuest(fakeGuestOpts{notes: probeBodies(fix.Probes), refetchWarmObject: true, closedCounter: closed}), nil
				}
			},
		},
		{
			name:          "consistently_incomplete_broad_search",
			expectedStage: "setup_broad",
			expectCleanup: true,
			factory: func(closed *int) trials.Factory {
				return func(_ context.Context, _, _ string, _ [32]byte, _ []byte) (hosted.Guest, error) {
					return newFakeGuest(fakeGuestOpts{
						notes:             probeBodies(fix.Probes),
						searchResultLimit: 2,
						closedCounter:     closed,
					}), nil
				}
			},
		},
		{
			name:          "aliased_broad_search_handles",
			expectedStage: "setup_broad",
			expectCleanup: true,
			factory: func(closed *int) trials.Factory {
				return func(_ context.Context, _, _ string, _ [32]byte, _ []byte) (hosted.Guest, error) {
					return newFakeGuest(fakeGuestOpts{
						notes:             probeBodies(fix.Probes),
						aliasBroadHandles: true,
						closedCounter:     closed,
					}), nil
				}
			},
		},
		{
			name:          "forbidden_s3_ops",
			expectedStage: "final_metrics",
			expectCleanup: true,
			factory: func(closed *int) trials.Factory {
				return func(_ context.Context, _, _ string, _ [32]byte, _ []byte) (hosted.Guest, error) {
					return newFakeGuest(fakeGuestOpts{
						notes:         probeBodies(fix.Probes),
						extraMetrics:  map[string]any{"forbidden_s3_ops": 1},
						closedCounter: closed,
					}), nil
				}
			},
		},
	}

	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			closedCount := 0
			cfg := trials.DefaultCompareConfig("/unused", goodBaseline, sc.factory(&closedCount))
			cfg.Runs = 1
			cfg.Count = 4
			cfg.Sizes = []int{16}
			cfg.Clients = []int{1}
			cfg.Warmup = 2
			cfg.Progress = &bytes.Buffer{}
			cfg.FixtureBuilder = builder

			report, err := trials.CompareWithConfig(t.Context(), cfg)
			if !errors.Is(err, trials.ErrCompareFailed) {
				t.Fatalf("expected ErrCompareFailed, got %v", err)
			}
			if _, jErr := json.Marshal(report); jErr != nil {
				t.Fatalf("report must stay JSON serializable: %v", jErr)
			}
			if report.OK || report.Failures < 1 {
				t.Fatalf("expected failed report, got ok=%t failures=%d", report.OK, report.Failures)
			}
			candArm := report.Results["16"].Arms["candidate"]
			if candArm.Summary.RunsSucceeded != 0 || candArm.Summary.RunsFailed != 1 || candArm.Runs[0].OK {
				t.Fatalf("candidate arm should fail: %+v", candArm.Summary)
			}
			if candArm.Summary.Warm["1"].All.N != 0 {
				t.Fatalf("failed trial polluted warm summary: %+v", candArm.Summary.Warm["1"])
			}
			foundStage := false
			for _, rec := range candArm.Runs[0].Errors {
				if rec.Stage == sc.expectedStage {
					foundStage = true
					break
				}
			}
			if !foundStage {
				t.Fatalf("expected stage %q in errors %+v", sc.expectedStage, candArm.Runs[0].Errors)
			}
			if report.Results["16"].Arms["baseline"].Summary.RunsSucceeded != 1 {
				t.Fatalf("baseline arm should still succeed")
			}
			wantClosed := 0
			if sc.expectCleanup {
				wantClosed = 1
			}
			if closedCount != wantClosed {
				t.Fatalf("cleanup close count = %d, want %d", closedCount, wantClosed)
			}
		})
	}
}

func TestCompareRuntimeBoundStopsCleanlyAndRunsCleanup(t *testing.T) {
	t.Parallel()
	fix := makeFakeFixture(16)
	closedCount := 0
	var mu sync.Mutex
	slowFactory := func(_ context.Context, _, _ string, _ [32]byte, _ []byte) (hosted.Guest, error) {
		c := 0
		g := newFakeGuest(fakeGuestOpts{
			notes:         probeBodies(fix.Probes),
			claimDelay:    40 * time.Millisecond,
			requestDelay:  40 * time.Millisecond,
			closedCounter: &c,
		})
		return &traceCommitGuest{
			fakeGuest: g,
			onClose: func() {
				mu.Lock()
				closedCount += c
				mu.Unlock()
			},
		}, nil
	}

	cfg := trials.DefaultCompareConfig("/unused", slowFactory, slowFactory)
	cfg.Runs = 3
	cfg.Count = 20
	cfg.Sizes = []int{16}
	cfg.Clients = []int{1, 4}
	cfg.Warmup = 2
	cfg.Timeout = 180 * time.Millisecond
	cfg.TrialTimeout = 120 * time.Millisecond
	cfg.Progress = &bytes.Buffer{}
	cfg.FixtureBuilder = func(_ context.Context, _ string, _ int) (trials.Fixture, error) { return fix, nil }

	report, err := trials.CompareWithConfig(t.Context(), cfg)
	if !errors.Is(err, trials.ErrCompareFailed) || !errors.Is(err, trials.ErrDeadlineExceeded) {
		t.Fatalf("expected compare deadline failure, got %v", err)
	}
	if _, jErr := json.Marshal(report); jErr != nil {
		t.Fatalf("marshal failed: %v", jErr)
	}
	if report.OK || !report.TimedOut || report.Failures < 1 {
		t.Fatalf("expected timed out failure, got ok=%t timedOut=%t failures=%d", report.OK, report.TimedOut, report.Failures)
	}
	mu.Lock()
	gotClosed := closedCount
	mu.Unlock()
	if gotClosed < 1 {
		t.Fatalf("expected cleanup Close to run at least once, got %d", gotClosed)
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }

func TestCompareBrokenProgressAndNonJSONMetricsHandledSafely(t *testing.T) {
	t.Parallel()
	fix := makeFakeFixture(16)
	type opaqueObj struct{ secret string }
	goodFactory := func(_ context.Context, _, _ string, _ [32]byte, _ []byte) (hosted.Guest, error) {
		return newFakeGuest(fakeGuestOpts{notes: probeBodies(fix.Probes)}), nil
	}
	weirdFactory := func(_ context.Context, _, _ string, _ [32]byte, _ []byte) (hosted.Guest, error) {
		return newFakeGuest(fakeGuestOpts{
			notes: probeBodies(fix.Probes),
			extraMetrics: map[string]any{
				"bad_nan":      math.NaN(),
				"bad_inf":      math.Inf(1),
				"secret_bytes": []byte("RAW_SECRET_PAYLOAD_DO_NOT_EMIT"),
				"custom_obj":   opaqueObj{secret: "HIDDEN"},
				"valid_ms":     2.5,
			},
		}), nil
	}

	cfg := trials.DefaultCompareConfig("/unused", goodFactory, weirdFactory)
	cfg.Runs = 1
	cfg.Count = 4
	cfg.Sizes = []int{16}
	cfg.Clients = []int{1}
	cfg.Warmup = 1
	cfg.Progress = brokenWriter{}
	cfg.FixtureBuilder = func(_ context.Context, _ string, _ int) (trials.Fixture, error) { return fix, nil }

	report, err := trials.CompareWithConfig(t.Context(), cfg)
	if err != nil || !report.OK {
		t.Fatalf("expected clean ok report despite broken progress and exotic metrics: err=%v ok=%t", err, report.OK)
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	if bytes.Contains(encoded, []byte("RAW_SECRET_PAYLOAD_DO_NOT_EMIT")) || bytes.Contains(encoded, []byte("HIDDEN")) {
		t.Fatalf("secret payload leaked into JSON")
	}
	openM := report.Results["16"].Arms["candidate"].Runs[0].OpenMetrics
	if openM["bad_nan"] != nil || openM["bad_inf"] != nil {
		t.Fatalf("expected NaN/Inf sanitized to nil, got %v / %v", openM["bad_nan"], openM["bad_inf"])
	}
	if openM["secret_bytes"] != "<bytes:30>" {
		t.Fatalf("expected secret_bytes placeholder, got %v", openM["secret_bytes"])
	}
	if openM["valid_ms"] != 2.5 {
		t.Fatalf("expected valid_ms=2.5, got %v", openM["valid_ms"])
	}
}

func TestCompareInputAndArtifactValidation(t *testing.T) {
	t.Parallel()
	noop := func(_ context.Context, _, _ string, _ [32]byte, _ []byte) (hosted.Guest, error) { return nil, nil }
	dir := t.TempDir()

	if err := trials.Compare(t.Context(), dir, nil, noop, &bytes.Buffer{}); !errors.Is(err, trials.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for nil baseline, got %v", err)
	}
	if err := trials.Compare(t.Context(), dir, noop, nil, &bytes.Buffer{}); !errors.Is(err, trials.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for nil candidate, got %v", err)
	}
	if err := trials.Compare(t.Context(), dir, noop, noop, &bytes.Buffer{}); !errors.Is(err, trials.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for missing artifacts, got %v", err)
	}

	for _, name := range []string{"rzm-cli", "cloudpublish"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nexit 0\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := trials.ValidateArtifacts(dir); !errors.Is(err, trials.ErrInvalidInput) {
		t.Fatalf("expected non-executable artifact rejection, got %v", err)
	}
	for _, name := range []string{"rzm-cli", "cloudpublish"} {
		if err := os.Chmod(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := trials.ValidateArtifacts(dir); runtime.GOOS != "windows" && err != nil {
		t.Fatalf("expected valid artifacts, got %v", err)
	}

	cfg := trials.DefaultCompareConfig(dir, noop, noop)
	cfg.Runs = 0
	if _, err := trials.CompareWithConfig(t.Context(), cfg); !errors.Is(err, trials.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for runs=0, got %v", err)
	}
	cfg = trials.DefaultCompareConfig(dir, noop, noop)
	cfg.Count = 0
	if _, err := trials.CompareWithConfig(t.Context(), cfg); !errors.Is(err, trials.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for count=0, got %v", err)
	}
	cfg = trials.DefaultCompareConfig(dir, noop, noop)
	cfg.Sizes = []int{16, 16}
	if _, err := trials.CompareWithConfig(t.Context(), cfg); !errors.Is(err, trials.ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for duplicate sizes, got %v", err)
	}
}

type realSnapshotGuest struct {
	key         [32]byte
	preboot     time.Duration
	openDur     time.Duration
	objectBytes int64
	reader      *snapshot.Reader
}

func (g *realSnapshotGuest) Recipient() (string, string) { return "fp-snap", "chal-snap" }
func (g *realSnapshotGuest) Alive() bool                 { return g.reader != nil }

func (g *realSnapshotGuest) Open(ctx context.Context, a hosted.Assignment, check hosted.Authorize) error {
	if err := check(ctx); err != nil {
		return err
	}
	start := time.Now()
	r, _, err := snapshot.Open(ctx, a.Vault, a.Revision, snapshot.Key(g.key), a.Ciphertext)
	if err != nil {
		return err
	}
	g.openDur = time.Since(start)
	g.objectBytes = int64(len(a.Ciphertext))
	g.reader = r
	return check(ctx)
}

func (g *realSnapshotGuest) Request(ctx context.Context, _, operation, value string, check hosted.Authorize) (hosted.Reply, error) {
	if err := check(ctx); err != nil {
		return hosted.Reply{}, err
	}
	switch operation {
	case "search":
		hits, err := g.reader.Search(ctx, value)
		if err != nil {
			return hosted.Reply{}, err
		}
		if err := check(ctx); err != nil {
			return hosted.Reply{}, err
		}
		return hosted.Reply{Handles: hits}, nil
	case "read":
		body, err := g.reader.Note(value)
		if err != nil {
			return hosted.Reply{}, err
		}
		if err := check(ctx); err != nil {
			return hosted.Reply{}, err
		}
		return hosted.Reply{Body: body}, nil
	default:
		return hosted.Reply{}, fmt.Errorf("unsupported op %q", operation)
	}
}

func (g *realSnapshotGuest) Metrics() hosted.Metrics {
	return hosted.Metrics{
		Preboot:     g.preboot,
		Open:        g.openDur,
		PeakRSSKiB:  24576,
		ObjectBytes: g.objectBytes,
	}
}

func (g *realSnapshotGuest) Close() error {
	if g.reader == nil {
		return nil
	}
	r := g.reader
	g.reader = nil
	return r.Close()
}

func TestCompareRealCloudpublishEndToEnd(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("local Unix filesystem and process fixture")
	}
	if testing.Short() {
		t.Skip("skipping real rzm-cli + cloudpublish build in short mode")
	}
	artifacts := resolveCompareArtifacts(t)

	makeSnapFactory := func(preboot time.Duration) trials.Factory {
		return func(_ context.Context, _, _ string, key [32]byte, _ []byte) (hosted.Guest, error) {
			return &realSnapshotGuest{key: key, preboot: preboot}, nil
		}
	}

	var out bytes.Buffer
	if err := trials.Compare(
		t.Context(),
		artifacts,
		makeSnapFactory(0),
		makeSnapFactory(10*time.Millisecond),
		&out,
	); err != nil {
		t.Fatalf("trials.Compare failed: %v\noutput: %s", err, out.String())
	}

	var decoded trials.CompareReport
	if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
		t.Fatalf("decode JSON evidence: %v", err)
	}
	if !decoded.OK || decoded.Failures != 0 || decoded.TimedOut {
		t.Fatalf("unexpected Compare result: ok=%t failures=%d timedOut=%t", decoded.OK, decoded.Failures, decoded.TimedOut)
	}
	for _, sizeKey := range []string{"16", "4000"} {
		sr, ok := decoded.Results[sizeKey]
		if !ok {
			t.Fatalf("missing result for size %s", sizeKey)
		}
		if len(sr.Schedule) != 5 {
			t.Fatalf("size %s schedule len = %d, want 5", sizeKey, len(sr.Schedule))
		}
		for _, arm := range []string{"baseline", "candidate"} {
			sum := sr.Arms[arm].Summary
			if sum.RunsSucceeded != 5 || sum.TotalFailures != 0 {
				t.Fatalf("size %s arm %s failed: %+v", sizeKey, arm, sum)
			}
			if sum.Warm["1"].SucceededTotal != 500 || sum.Warm["4"].SucceededTotal != 500 {
				t.Fatalf("size %s arm %s warm counts: c1=%d c4=%d", sizeKey, arm, sum.Warm["1"].SucceededTotal, sum.Warm["4"].SucceededTotal)
			}
			if sum.PeakRSSAtOpenKiB.N != 5 || *sum.PeakRSSAtOpenKiB.P50 != 24576 {
				t.Fatalf("size %s arm %s peak RSS: %+v", sizeKey, arm, sum.PeakRSSAtOpenKiB)
			}
			wantBroad := 16
			if sizeKey == "4000" {
				wantBroad = 25
			}
			for _, run := range sr.Arms[arm].Runs {
				if len(run.BroadHitCounts) != len(trials.BroadTerms) {
					t.Fatalf("size %s arm %s run %d broad hit counts = %v", sizeKey, arm, run.Run, run.BroadHitCounts)
				}
				for _, term := range trials.BroadTerms {
					if run.BroadHitCounts[term] != wantBroad {
						t.Fatalf("size %s arm %s run %d term %q hits = %d, want %d", sizeKey, arm, run.Run, term, run.BroadHitCounts[term], wantBroad)
					}
				}
			}
		}
	}
	if strings.Contains(out.String(), "Synthetic Note 00000") {
		t.Fatalf("note plaintext leaked into Compare JSON output")
	}

	corruptCandidate := func(_ context.Context, _, _ string, key [32]byte, _ []byte) (hosted.Guest, error) {
		return &corruptReadGuest{realSnapshotGuest: &realSnapshotGuest{key: key}}, nil
	}
	var failOut bytes.Buffer
	failCtx, failCancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer failCancel()
	err := trials.Compare(failCtx, artifacts, makeSnapFactory(0), corruptCandidate, &failOut)
	if !errors.Is(err, trials.ErrCompareFailed) {
		t.Fatalf("expected ErrCompareFailed for corrupt candidate, got %v", err)
	}
	var failReport trials.CompareReport
	if jErr := json.Unmarshal(failOut.Bytes(), &failReport); jErr != nil {
		t.Fatalf("Compare must still write JSON evidence on verification failure: %v", jErr)
	}
	if failReport.OK || failReport.Failures < 1 {
		t.Fatalf("expected failed evidence report, got ok=%t failures=%d", failReport.OK, failReport.Failures)
	}
}

type corruptReadGuest struct {
	*realSnapshotGuest
}

func (g *corruptReadGuest) Request(ctx context.Context, subj, op, value string, check hosted.Authorize) (hosted.Reply, error) {
	reply, err := g.realSnapshotGuest.Request(ctx, subj, op, value, check)
	if err != nil {
		return reply, err
	}
	if op == "read" {
		reply.Body = []byte("tampered body")
	}
	return reply, nil
}

func TestCompareBroadSearchExpectedCountsAndIncompleteRegression(t *testing.T) {
	t.Parallel()
	t.Run("capped_fixture_rejects_under_and_over_limit", func(t *testing.T) {
		fix := makeFakeFixture(40)
		builder := func(_ context.Context, _ string, _ int) (trials.Fixture, error) { return fix, nil }
		makeFactory := func(limit int) trials.Factory {
			return func(_ context.Context, _, _ string, _ [32]byte, _ []byte) (hosted.Guest, error) {
				return newFakeGuest(fakeGuestOpts{
					notes:             probeBodies(fix.Probes),
					searchResultLimit: limit,
				}), nil
			}
		}

		for _, tc := range []struct {
			name   string
			limit  int
			wantOK bool
		}{
			{name: "exact_cap_25", limit: 25, wantOK: true},
			{name: "consistently_incomplete_24", limit: 24, wantOK: false},
			{name: "exceeds_cap_26", limit: 26, wantOK: false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				cfg := trials.DefaultCompareConfig("/unused", makeFactory(25), makeFactory(tc.limit))
				cfg.Runs = 1
				cfg.Count = 4
				cfg.Sizes = []int{40}
				cfg.Clients = []int{1}
				cfg.Warmup = 1
				cfg.Progress = &bytes.Buffer{}
				cfg.FixtureBuilder = builder

				report, err := trials.CompareWithConfig(t.Context(), cfg)
				if tc.wantOK {
					if err != nil || !report.OK {
						t.Fatalf("expected ok, got err=%v ok=%t", err, report.OK)
					}
					for _, term := range trials.BroadTerms {
						if got := report.Results["40"].Arms["candidate"].Runs[0].BroadHitCounts[term]; got != 25 {
							t.Fatalf("term %q broad hits = %d, want 25", term, got)
						}
					}
					return
				}
				if !errors.Is(err, trials.ErrCompareFailed) || report.OK {
					t.Fatalf("expected ErrCompareFailed, got err=%v ok=%t", err, report.OK)
				}
				cand := report.Results["40"].Arms["candidate"].Runs[0]
				if len(cand.Errors) == 0 || cand.Errors[0].Stage != "setup_broad" || cand.Errors[0].Type != "VerificationError" {
					t.Fatalf("expected setup_broad VerificationError, got %+v", cand.Errors)
				}
			})
		}
	})

	t.Run("partial_fixture_uses_lexical_token_semantics", func(t *testing.T) {
		vault := "partial-12-a1b2c3d4"
		rev := "r1-0000000c"
		key := sha256.Sum256([]byte("key:" + vault + ":" + rev))
		probes := make([]trials.Probe, 12)
		for i := range 12 {
			sum := sha256.Sum256([]byte(fmt.Sprintf("%s:%s:%d", vault, rev, i)))
			token := "rzms" + hex.EncodeToString(sum[:10]) + "9"
			var extra string
			switch {
			case i < 5:
				extra = "discusses topic alpha"
			case i < 8:
				extra = "discusses subtopic beta"
			default:
				extra = "discusses gamma"
			}
			body := fmt.Sprintf("Sentinel %s item %d %s.\n", token, i, extra)
			probes[i] = trials.Probe{Query: token, Body: []byte(body)}
		}
		fix := trials.Fixture{
			BroadMatches: porterMatches(t, probes),
			Vault:        vault,
			Revision:     rev,
			NoteCount:    12,
			Key:          key,
			Ciphertext:   []byte("RCSP\x01partial"),
			Probes:       probes,
			BuildMS:      1.0,
		}
		builder := func(_ context.Context, _ string, _ int) (trials.Fixture, error) { return fix, nil }

		lexicalFactory := func(maxHits int) trials.Factory {
			return func(_ context.Context, _, _ string, _ [32]byte, _ []byte) (hosted.Guest, error) {
				return &lexicalSearchGuest{
					fakeGuest: newFakeGuest(fakeGuestOpts{notes: probeBodies(fix.Probes)}),
					maxHits:   maxHits,
				}, nil
			}
		}

		cfg := trials.DefaultCompareConfig("/unused", lexicalFactory(25), lexicalFactory(25))
		cfg.Runs = 1
		cfg.Count = 4
		cfg.Sizes = []int{12}
		cfg.Clients = []int{1}
		cfg.Warmup = 1
		cfg.Progress = &bytes.Buffer{}
		cfg.FixtureBuilder = builder

		report, err := trials.CompareWithConfig(t.Context(), cfg)
		if err != nil || !report.OK {
			t.Fatalf("expected partial lexical fixture to pass, got err=%v report=%+v", err, report)
		}
		if !slices.Equal(report.Fixtures["12"].BroadTerms, []string{"topic"}) {
			t.Fatalf("broad terms = %v, want [topic]", report.Fixtures["12"].BroadTerms)
		}
		if got := report.Results["12"].Arms["candidate"].Runs[0].BroadHitCounts["topic"]; got != 5 {
			t.Fatalf("topic hits = %d, want 5", got)
		}

		// Candidate consistently returning 4 of 5 matching notes must fail setup_broad.
		cfg.Candidate = lexicalFactory(4)
		report, err = trials.CompareWithConfig(t.Context(), cfg)
		if !errors.Is(err, trials.ErrCompareFailed) || report.OK {
			t.Fatalf("expected incomplete partial broad search to fail, got err=%v ok=%t", err, report.OK)
		}
		cand := report.Results["12"].Arms["candidate"].Runs[0]
		if len(cand.Errors) == 0 || cand.Errors[0].Stage != "setup_broad" || cand.Errors[0].Type != "VerificationError" {
			t.Fatalf("expected setup_broad VerificationError, got %+v", cand.Errors)
		}
	})
}

type lexicalSearchGuest struct {
	*fakeGuest
	maxHits int
}

func (g *lexicalSearchGuest) Request(ctx context.Context, subject, operation, value string, check hosted.Authorize) (hosted.Reply, error) {
	if operation != "search" {
		return g.fakeGuest.Request(ctx, subject, operation, value, check)
	}
	if check != nil {
		if err := check(ctx); err != nil {
			return hosted.Reply{}, err
		}
	}
	g.mu.Lock()
	ordered := g.orderedHandles
	g.mu.Unlock()
	needle := strings.ToLower(value)
	var hits []string
	for _, item := range ordered {
		for _, word := range strings.FieldsFunc(strings.ToLower(string(item.body)), func(r rune) bool {
			return !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'))
		}) {
			if word == needle {
				hits = append(hits, item.handle)
				break
			}
		}
		if len(hits) == g.maxHits {
			break
		}
	}
	if check != nil {
		if err := check(ctx); err != nil {
			return hosted.Reply{}, err
		}
	}
	return hosted.Reply{Handles: hits}, nil
}

// Custom fixtures use the same SQLite tokenizer as intel_fts. Keep the
// SQLite driver out of the standalone measurement process.
func porterMatches(t *testing.T, probes []trials.Probe) map[string][]int {
	t.Helper()
	db, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("CREATE VIRTUAL TABLE notes USING fts5(body,tokenize='porter')"); err != nil {
		t.Fatal(err)
	}
	for i, p := range probes {
		if _, err = db.Exec("INSERT INTO notes(rowid,body) VALUES(?,?)", i+1, string(p.Body)); err != nil {
			t.Fatal(err)
		}
	}
	out := map[string][]int{}
	for _, term := range trials.BroadTerms {
		rows, err := db.Query("SELECT rowid FROM notes WHERE notes MATCH ?", term)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var row int
			if err = rows.Scan(&row); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			out[term] = append(out[term], row-1)
		}
		if err = rows.Err(); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func TestBroadComparisonAcceptsPorterStems(t *testing.T) {
	t.Parallel()
	fix := makeFakeFixture(3)
	for i, word := range []string{"note", "note", "notes"} {
		fix.Probes[i].Body = []byte(fix.Probes[i].Query + " " + word)
	}
	fix.BroadMatches = porterMatches(t, fix.Probes)
	factory := func(context.Context, string, string, [32]byte, []byte) (hosted.Guest, error) {
		return newFakeGuest(fakeGuestOpts{notes: probeBodies(fix.Probes)}), nil
	}
	cfg := trials.DefaultCompareConfig("/unused", factory, factory)
	cfg.Runs, cfg.Count, cfg.Warmup = 1, 4, 1
	cfg.Clients, cfg.Sizes = []int{1}, []int{3}
	cfg.Progress = &bytes.Buffer{}
	cfg.FixtureBuilder = func(context.Context, string, int) (trials.Fixture, error) { return fix, nil }
	report, err := trials.CompareWithConfig(t.Context(), cfg)
	if err != nil || !report.OK {
		t.Fatalf("correct stemmed results failed: %v", err)
	}
	if n := report.Results["3"].Arms["candidate"].Runs[0].BroadHitCounts["note"]; n != 3 {
		t.Fatalf("got %d want 3", n)
	}
}
