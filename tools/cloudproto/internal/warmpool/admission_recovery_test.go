package warmpool

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func TestZeroTimeoutCannotWaitForFixedInventory(t *testing.T) {
	provider := &fixedTestProvider{hosts: []HostInfo{{HostID: "primary", State: "ready"}}}
	cfg := DefaultConfig()
	cfg.Provider, cfg.FixedHosts, cfg.Background = provider, true, false
	cfg.Boot = newGuestTracker(false).Boot
	pool, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := pool.Maintain(t.Context()); err != nil || pool.Stats().ReadySpares == 0 {
		t.Fatal("expected a warm spare", err)
	}
	before := provider.listCalls
	_, err = pool.AcquireWithOptions(t.Context(), "no-wait", AcquireOptions{Timeout: durPtr(0)})
	if !errors.Is(err, context.DeadlineExceeded) || provider.listCalls != before {
		t.Fatal("zero-timeout admission must not start inventory or use an unchecked spare", err)
	}
}

func TestColdBootUsesPoolDeadline(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Background = false
	cfg.TargetSpares = 0
	cfg.AcquireTimeout = 25 * time.Millisecond
	cfg.Boot = func(ctx context.Context, _ string, _ int) (hosted.Guest, error) {
		if _, ok := ctx.Deadline(); !ok {
			t.Fatal("unbounded cold boot")
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	p, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if _, err := p.Acquire(context.Background(), "cold", false); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestOlderSaveCannotUndoLaunchOrConfirmation(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Boot = newGuestTracker(false).Boot
	cfg.StatePath = filepath.Join(t.TempDir(), "tokens")
	p, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	p.mu.Lock()
	p.launchSeq = 1
	p.launches["first"] = LaunchTokenRecord{ClientToken: "first", Status: LaunchDispatched}
	first := p.snapshotLaunchesLocked()
	const key = "second"
	p.launchSeq++
	p.launches[key] = LaunchTokenRecord{ClientToken: key, Status: LaunchDispatched}
	second := p.snapshotLaunchesLocked()
	rec := p.launches[key]
	rec.HostID, rec.Status = "survivor", LaunchConfirmed
	p.launches[key] = rec
	third := p.snapshotLaunchesLocked()
	p.mu.Unlock()
	if second.seq != third.seq {
		t.Fatal("expected two launches and one confirmation")
	}
	for _, snap := range []launchSnapshot{third, first, second} {
		if err := p.store.save(snap); err != nil {
			t.Fatal(err)
		}
		seq, rows, err := NewLaunchTokenStore(cfg.StatePath).Load()
		if err != nil || seq != third.seq || len(rows) != 2 || rows[key].Status != LaunchConfirmed {
			t.Fatalf("lost durable recovery record: %d %v %v", seq, rows, err)
		}
	}
}
