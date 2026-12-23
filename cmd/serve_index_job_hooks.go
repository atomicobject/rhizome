package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"

	"github.com/atomicobject/rhizome/pkg/app/bootstrap"
	"github.com/atomicobject/rhizome/pkg/app/bootstrap/lane"
	initactions "github.com/atomicobject/rhizome/pkg/app/cli/init"
	appserve "github.com/atomicobject/rhizome/pkg/app/cli/serve"
	"github.com/atomicobject/rhizome/pkg/app/indexing"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/sqliteutil"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
)

// registerIndexJobHooks wires explicit index jobs onto the runtime's indexing
// lane (SPEC-0104 US2). The job runs the same unified core as `rzm index`,
// streams its progress and log lines to subscribers, and finishes with the
// timing summary in the terminal event.
func (commandOptions *vaultCommandOptions) registerIndexJobHooks(hooks *appserve.ControlHooks, rt *bootstrap.LiveRuntime) {
	hooks.SubmitIndex = func(ctx context.Context) (lane.Handle, bool, error) {
		indexLane := rt.Lane()
		if indexLane == nil {
			return nil, false, lane.ErrClosed
		}
		return indexLane.Submit(ctx, lane.Request{
			Kind:     lane.KindExplicitIndex,
			Coalesce: true,
			Run: func(jobCtx context.Context, lease *indexlock.Lease, progress lane.Reporter) error {
				return commandOptions.runExplicitIndexJob(jobCtx, lease, progress, rt)
			},
			Summary: indexJobSummary,
		})
	}
	hooks.LookupIndex = func(id string) (lane.Handle, bool) {
		indexLane := rt.Lane()
		if indexLane == nil {
			return nil, false
		}
		return indexLane.Lookup(id)
	}
}

func (commandOptions *vaultCommandOptions) runExplicitIndexJob(ctx context.Context, lease *indexlock.Lease, progress lane.Reporter, rt *bootstrap.LiveRuntime) (err error) {
	ctx, endProgress := rt.IndexProgress().Begin(ctx)
	defer func() { endProgress(err) }()
	collector := indexingperf.FromContext(ctx)
	if collector == nil {
		collector = indexingperf.New()
		ctx = indexingperf.WithCollector(ctx, collector)
	}

	// A restart-only edit stays pending; the index keeps the applied selection.
	if err := rt.ApplyPendingSelection(ctx); err != nil && !errors.Is(err, bootstrap.ErrRestartRequired) {
		return err
	}
	snapshot := rt.Snapshot()
	return indexing.RunUnifiedCore(ctx, lease, indexing.UnifiedOptions{
		SkillOverlays:         initactions.ValidateBundledSkillOverlays,
		VaultPath:             rt.VaultPath,
		VaultDef:              snapshot.VaultDefinition,
		Config:                snapshot.Configuration,
		NoteMetadata:          rt.NoteMetadataIndexer(),
		ProgressBar:           &laneProgressBar{progress: progress},
		Verbose:               commandOptions.debug,
		TxLockMode:            sqliteutil.TxLockImmediate,
		SkipConfigPersistence: true,
	})
}

func indexJobSummary(ctx context.Context) json.RawMessage {
	collector := indexingperf.FromContext(ctx)
	summary := strings.TrimSpace(collector.RenderSummary())
	encoded, err := json.Marshal(summary)
	if err != nil {
		return nil
	}
	return encoded
}

// laneProgressBar adapts the indexing progress bar to lane events: status lines
// become log lines, and the pipeline's segment label (or, failing that, the
// last status line) labels the progress segment the delegating CLI renders.
type laneProgressBar struct {
	progress lane.Reporter

	mu          sync.Mutex
	label       string
	lastDone    int64
	lastTotal   int64
	hasProgress bool
}

func (b *laneProgressBar) Println(line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	b.mu.Lock()
	b.label = line
	b.mu.Unlock()
	b.progress.Log(line)
}

// SetLabel receives the pipeline's segment label (the unified progress wrapper
// type-asserts for it), so the delegating CLI renders the same segment names
// as an in-process run instead of a generic "Indexing".
func (b *laneProgressBar) SetLabel(label string) {
	label = strings.TrimSpace(label)
	if label == "" {
		return
	}
	b.mu.Lock()
	changed := label != b.label
	b.label = label
	shouldEmit := changed && (b.hasProgress || b.lastTotal > 0)
	done, total := b.lastDone, b.lastTotal
	b.mu.Unlock()
	if shouldEmit {
		b.progress.Segment(label, done, total)
	}
}

func (b *laneProgressBar) Update(done, total int) {
	b.mu.Lock()
	label := b.label
	b.lastDone = int64(done)
	b.lastTotal = int64(total)
	b.hasProgress = true
	b.mu.Unlock()
	b.progress.Segment(label, int64(done), int64(total))
}

// SetLabelAndUpdate atomically updates both stage label and counters in one
// lane progress emission so stage transitions never flash a stale percentage.
func (b *laneProgressBar) SetLabelAndUpdate(label string, done, total int) {
	label = strings.TrimSpace(label)
	b.mu.Lock()
	if label != "" {
		b.label = label
	} else {
		label = b.label
	}
	b.lastDone = int64(done)
	b.lastTotal = int64(total)
	b.hasProgress = true
	b.mu.Unlock()
	b.progress.Segment(label, int64(done), int64(total))
}
