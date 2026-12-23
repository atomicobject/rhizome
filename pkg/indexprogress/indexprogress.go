// Package indexprogress holds the vault runtime's one live record of index
// work: which step is running, how far it is, and why the last run failed.
//
// A runtime owns one Tracker. Each indexing job calls Begin and carries the run
// in its context, so shared code reports to Enter and Count without knowing
// which job it serves. Everything is a no-op in a context without a run.
package indexprogress

import (
	"context"
	"errors"
	"math"
	"sync"
	"sync/atomic"
	"time"
)

// PublishInterval is how long a change waits before it is published. Later
// changes join it, so a tracker publishes at most four records a second.
const PublishInterval = 250 * time.Millisecond

// Step identifies one part of a run. Runs move through steps in registry order
// and may skip any of them.
type Step string

const (
	StepScan    Step = "scan"
	StepNotes   Step = "notes"
	StepRecords Step = "records"
	StepCode    Step = "code"
	StepSearch  Step = "search"
	StepFinish  Step = "finish"
)

// steps is the registry: what each step is called on screen, and the part of
// the whole run its bar covers, as a percentage where the step ends.
var steps = []struct {
	id    Step
	label string
	end   float64
}{
	{StepScan, "Looking for changes", 3},
	{StepNotes, "Reading notes", 20},
	{StepRecords, "Updating records", 70},
	{StepCode, "Reading code", 90},
	{StepSearch, "Preparing search", 97},
	{StepFinish, "Finishing up", 100},
}

func stepIndex(step Step) int {
	for i := range steps {
		if steps[i].id == step {
			return i
		}
	}
	return -1
}

// State says whether an index is running, and whether the last one failed.
type State string

const (
	StateIdle    State = "idle"
	StateRunning State = "running"
	StateFailed  State = "failed"
)

// Snapshot is the published record. Step, Label, StartedAt, and Percent are set
// only while running, Total once the step's size is known, and Error only after
// a failure, until the next run starts.
type Snapshot struct {
	// Revision grows with every change, including across a runtime restart, so
	// a reader can drop a record that arrives late.
	Revision int64  `json:"revision"`
	State    State  `json:"state"`
	Step     Step   `json:"step,omitempty"`
	Label    string `json:"label,omitempty"`
	Done     int64  `json:"done,omitempty"`
	Total    int64  `json:"total,omitempty"`
	// Percent is the progress of the whole run, which never decreases.
	Percent   float64    `json:"percent,omitempty"`
	StartedAt *time.Time `json:"startedAt,omitempty"`
	Error     string     `json:"error,omitempty"`
}

// Tracker owns the record.
type Tracker struct {
	publish func(Snapshot)

	mu       sync.Mutex
	revision int64
	run      *run
	failure  string
	// scheduled is set while a publication is waiting; it covers later changes.
	scheduled bool
	// published is the state readers last heard about.
	published State

	publishMu sync.Mutex
}

type run struct {
	tracker   *Tracker
	startedAt time.Time
	step      int
	percent   float64
	counts    []struct{ done, total int64 }
}

// NewTracker returns an idle tracker. publish receives coalesced records from
// its own goroutine, never from the code being tracked.
func NewTracker(publish func(Snapshot)) *Tracker {
	return &Tracker{publish: publish, revision: time.Now().UnixMicro(), published: StateIdle}
}

// Snapshot returns the current record.
func (t *Tracker) Snapshot() Snapshot {
	if t == nil {
		return Snapshot{State: StateIdle}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	snapshot := t.snapshotLocked()
	if snapshot.State == StateRunning {
		// This reader must hear when the run ends, even a short one.
		t.published = StateRunning
	}
	return snapshot
}

func (t *Tracker) snapshotLocked() Snapshot {
	snapshot := Snapshot{Revision: t.revision, State: StateIdle}
	switch {
	case t.run != nil:
		startedAt := t.run.startedAt
		count := t.run.counts[t.run.step]
		snapshot.State = StateRunning
		snapshot.Step = steps[t.run.step].id
		snapshot.Label = steps[t.run.step].label
		snapshot.Done, snapshot.Total = count.done, count.total
		snapshot.Percent = t.run.percent
		snapshot.StartedAt = &startedAt
	case t.failure != "":
		snapshot.State = StateFailed
		snapshot.Error = t.failure
	}
	return snapshot
}

type runKey struct{}

// Begin starts a run and returns the context that carries it and the function
// that ends it. Ending with an error records the failure; ending with nil, or
// after ctx was cancelled, clears the record.
func (t *Tracker) Begin(ctx context.Context) (context.Context, func(error)) {
	if t == nil {
		return ctx, func(error) {}
	}
	r := &run{tracker: t, startedAt: time.Now().UTC(), counts: make([]struct{ done, total int64 }, len(steps))}
	t.mu.Lock()
	t.run, t.failure = r, ""
	t.changedLocked()
	t.mu.Unlock()
	return context.WithValue(ctx, runKey{}, r), func(err error) {
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.run != r {
			return
		}
		t.run = nil
		if err != nil && ctx.Err() == nil && !errors.Is(err, context.Canceled) {
			t.failure = err.Error()
		}
		t.changedLocked()
	}
}

// changedLocked numbers a change and schedules its publication. The delay also
// means a run shorter than PublishInterval publishes nothing unless it fails.
func (t *Tracker) changedLocked() {
	t.revision++
	if t.scheduled || t.publish == nil {
		return
	}
	t.scheduled = true
	time.AfterFunc(PublishInterval, t.publishLatest)
}

func (t *Tracker) publishLatest() {
	t.publishMu.Lock()
	defer t.publishMu.Unlock()
	t.mu.Lock()
	t.scheduled = false
	snapshot := t.snapshotLocked()
	unchanged := snapshot.State == StateIdle && t.published == StateIdle
	t.published = snapshot.State
	t.mu.Unlock()
	if !unchanged {
		t.publish(snapshot)
	}
}

func runFrom(ctx context.Context) *run {
	r, _ := ctx.Value(runKey{}).(*run)
	return r
}

// Enter moves the run to step before its size is known. A run never returns to
// an earlier step.
func Enter(ctx context.Context, step Step) {
	r := runFrom(ctx)
	if r == nil {
		return
	}
	r.tracker.mu.Lock()
	defer r.tracker.mu.Unlock()
	r.enterLocked(stepIndex(step), 0)
}

func (r *run) enterLocked(step int, total int64) {
	if r.tracker.run != r || step < 0 {
		return
	}
	if step <= r.step && total == 0 {
		return
	}
	r.counts[step].total += total
	r.step = max(r.step, step)
	r.advancedLocked()
}

// advancedLocked recomputes the run's percentage from its step's count.
func (r *run) advancedLocked() {
	start, end := 0.0, steps[r.step].end
	if r.step > 0 {
		start = steps[r.step-1].end
	}
	percent := start
	if count := r.counts[r.step]; count.total > 0 {
		percent += (end - start) * float64(count.done) / float64(count.total)
	}
	// Work found later in a step grows its total; the bar waits instead of
	// moving back.
	r.percent = max(r.percent, math.Round(percent*10)/10)
	r.tracker.changedLocked()
}

// Tracked reports whether ctx carries a run, for callers whose count is not free.
func Tracked(ctx context.Context) bool { return runFrom(ctx) != nil }

// Counter counts items of one step. A nil Counter ignores every call.
type Counter struct {
	run    *run
	step   int
	total  int64
	stride int64
	done   atomic.Int64
	// reported is guarded by the tracker and only grows, so work repeated after
	// Restart never moves the record back.
	reported int64
}

// reportsPerCount bounds how often one Counter reaches the tracker.
const reportsPerCount = 500

// Count enters step with total more items to do. It returns nil when ctx
// carries no run or there is nothing to count.
func Count(ctx context.Context, step Step, total int) *Counter {
	r := runFrom(ctx)
	if r == nil || total <= 0 {
		return nil
	}
	c := &Counter{run: r, step: stepIndex(step), total: int64(total), stride: max(1, int64(total)/reportsPerCount)}
	r.tracker.mu.Lock()
	defer r.tracker.mu.Unlock()
	r.enterLocked(c.step, c.total)
	return c
}

// Add records n finished items. Most calls are one atomic add.
func (c *Counter) Add(n int) {
	if c == nil {
		return
	}
	done := c.done.Add(int64(n))
	if done < c.total && done/c.stride == (done-int64(n))/c.stride {
		return
	}
	c.report(done)
}

// Restart counts again from zero, for work a retried transaction repeats.
func (c *Counter) Restart() {
	if c != nil {
		c.done.Store(0)
	}
}

// Finish records every item as done, including any the work skipped.
func (c *Counter) Finish() {
	if c != nil {
		c.report(c.total)
	}
}

func (c *Counter) report(done int64) {
	t := c.run.tracker
	t.mu.Lock()
	defer t.mu.Unlock()
	advance := min(done, c.total) - c.reported
	if t.run != c.run || advance <= 0 {
		return
	}
	c.reported += advance
	c.run.counts[c.step].done += advance
	if c.step == c.run.step {
		c.run.advancedLocked()
	}
}

type counterKey struct{}

// WithCounter carries a counter to the functions that do the counted work.
func WithCounter(ctx context.Context, c *Counter) context.Context {
	if c == nil {
		return ctx
	}
	return context.WithValue(ctx, counterKey{}, c)
}

// CounterFrom returns the counter ctx carries, or nil. Read it once per batch
// of work, not once per item.
func CounterFrom(ctx context.Context) *Counter {
	c, _ := ctx.Value(counterKey{}).(*Counter)
	return c
}
