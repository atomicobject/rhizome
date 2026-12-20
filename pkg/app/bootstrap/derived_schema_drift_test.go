package bootstrap

import (
	"errors"
	"fmt"
	"testing"
	"time"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/diagnostics"
	"github.com/atomicobject/rhizome/pkg/sqliteutil/migration"
	"github.com/stretchr/testify/require"
)

func TestDerivedSchedulerPausesSchemaDriftUntilRestart(t *testing.T) {
	t.Parallel()
	fixture, healthy, ticket := derivedPublicationFixture(t)
	w := fixture.watcher
	ctx := t.Context()
	recorder, err := diagnostics.Open(w.vaultPath, diagnostics.Options{})
	require.NoError(t, err)
	defer recorder.Close()
	w.runCtx = diagnostics.WithRecorder(ctx, recorder)
	drift := &migration.ErrSchemaDrift{Domain: migration.DomainIntel, Err: errors.New("PRIVATE_COLUMN")}
	w.lane = &interruptedDerivedLane{Lane: healthy, at: 2, err: fmt.Errorf("publish: %w", drift)}
	d := makeDerivedScheduler(w)
	parked := make(chan []codeanchor.DerivedKind, 1)
	d.retryDelayQuery = func(kinds []codeanchor.DerivedKind) (time.Duration, bool, error) {
		select {
		case parked <- kinds:
		case <-d.ctx.Done():
		}
		return 0, false, nil
	}
	d.start()
	func() {
		defer d.close()
		checkPaused := func() {
			t.Helper()
			select {
			case kinds := <-parked:
				require.NotContains(t, kinds, ticket.Kind)
			case <-time.After(3 * time.Second):
				t.Fatal("scheduler did not park")
			}
		}
		checkPaused()
		tickets, err := w.intelStore.MarkDerivedDirty(ctx, []codeanchor.DerivedScope{{Kind: codeanchor.DerivedGraph}})
		require.NoError(t, err)
		require.NoError(t, w.intelStore.ActivateDerivedWork(ctx, tickets))
		d.notify()
		checkPaused()
		pending, err := w.intelStore.PendingDerivedWork(ctx, time.Now().Add(time.Hour), 10)
		require.NoError(t, err)
		ticket.Ready = true
		require.Equal(t, []codeanchor.DerivedWork{ticket}, pending)
	}()
	require.NoError(t, recorder.Close())
	events, err := diagnostics.ReadEvents(w.vaultPath, diagnostics.Filter{Subsystem: "watcher"})
	require.NoError(t, err)
	var paused int
	for _, ev := range events.Events {
		if ev.Name == "derived.paused" {
			paused++
			require.Equal(t, "code", ev.Attributes["domain"])
			require.Equal(t, "schema_drift", ev.Attributes["reason_code"])
		}
	}
	require.Equal(t, 1, paused)
	reports, err := diagnostics.ReadReports(w.vaultPath, diagnostics.Filter{Kind: "derived-work"})
	require.NoError(t, err)
	var failures int
	for _, report := range reports.Reports {
		if report.Attributes["domain"] == "code" {
			failures++
			require.Equal(t, "schema_drift", report.ReasonCode)
			require.Equal(t, "schema_drift", report.Error)
		}
	}
	require.Equal(t, 1, failures)
	w.runCtx = ctx
	w.lane = healthy
	restarted := newDerivedScheduler(w)
	defer restarted.close()
	require.Eventually(t, func() bool {
		pending, err := w.intelStore.HasDerivedWork(ctx, ticket.Kind)
		return err == nil && !pending
	}, 3*time.Second, 10*time.Millisecond)
}
