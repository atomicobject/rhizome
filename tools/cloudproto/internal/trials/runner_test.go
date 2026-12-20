package trials_test

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/trials"
)

type recordedEvent struct {
	name   string
	fields map[string]any
}

type runnerHarness struct {
	data    map[string][]trials.Probe
	mu      sync.Mutex
	active  map[string]struct{}
	minimum int
	wrong   bool
	backend *stubBackend
	events  []recordedEvent
	fleet   *trials.Fleet
	runner  *trials.Runner
}

func newRunnerHarness(t *testing.T, hostCount func(context.Context) (int, error), sleepFn func(context.Context, time.Duration) error) *runnerHarness {
	t.Helper()
	h := &runnerHarness{
		data:   make(map[string][]trials.Probe, 2),
		active: make(map[string]struct{}),
	}
	for _, v := range []string{"a", "b"} {
		list := make([]trials.Probe, 16)
		for i := range 16 {
			list[i] = trials.Probe{
				Query: strconv.Itoa(i),
				Body:  []byte(fmt.Sprintf("%s %d synthetic revision topic note", v, i)),
			}
		}
		h.data[v] = list
	}
	h.backend = &stubBackend{
		startFn: func(_ context.Context, v string) (string, error) {
			h.mu.Lock()
			h.active[v] = struct{}{}
			h.mu.Unlock()
			return v, nil
		},
		stopFn: func(_ context.Context, handle string) error {
			h.mu.Lock()
			delete(h.active, handle)
			h.mu.Unlock()
			return nil
		},
		loseFn: func(_ context.Context, handle string) error {
			h.mu.Lock()
			delete(h.active, handle)
			h.mu.Unlock()
			return nil
		},
		hostsFn: func(_ context.Context) ([]string, error) {
			h.mu.Lock()
			n := max(h.minimum, len(h.active))
			h.mu.Unlock()
			out := make([]string, n)
			for i := range n {
				out[i] = fmt.Sprintf("host-%d", i)
			}
			return out, nil
		},
		floorFn: func(_ context.Context, count int) ([]string, error) {
			h.mu.Lock()
			h.minimum = count
			h.mu.Unlock()
			return nil, nil
		},
		healthyFn: func(_ context.Context, handle string) (bool, error) {
			h.mu.Lock()
			_, ok := h.active[handle]
			h.mu.Unlock()
			return ok, nil
		},
	}
	auth := &stubAuthorizer{
		authFn: func(_ context.Context, user, vault, _ string) error {
			if vault == "b" && user == "u2" {
				return hosted.ErrDenied
			}
			return nil
		},
	}
	connect := func(_ context.Context, vault string, gen int64, _ hosted.Authorize) (trials.FleetReader, error) {
		return &stubFleetReader{
			reqFn: func(ctx context.Context, _, op, value string, check hosted.Authorize) (hosted.Reply, error) {
				if err := check(ctx); err != nil {
					return hosted.Reply{}, err
				}
				if op == "search" {
					if _, err := strconv.Atoi(value); err == nil {
						return hosted.Reply{Handles: []string{fmt.Sprintf("%d-%s", gen, value)}}, nil
					}
					return hosted.Reply{Handles: []string{"0", "1"}}, nil
				}
				h.mu.Lock()
				wrong := h.wrong
				h.mu.Unlock()
				if wrong {
					return hosted.Reply{Body: []byte("wrong")}, nil
				}
				parts := strings.Split(value, "-")
				idx, err := strconv.Atoi(parts[len(parts)-1])
				if err != nil {
					return hosted.Reply{}, err
				}
				return hosted.Reply{Body: h.data[vault][idx].Body}, nil
			},
		}, nil
	}
	fleet, err := trials.NewFleet(trials.FleetConfig{
		Backend:  h.backend,
		Identity: auth,
		Vaults:   []string{"a", "b"},
		Connect:  connect,
	})
	if err != nil {
		t.Fatal(err)
	}
	h.fleet = fleet
	runner, err := trials.NewRunner(trials.RunnerConfig{
		Fleet:      fleet,
		Probes:     h.data,
		VaultOrder: []string{"a", "b"},
		Emit: func(name string, fields map[string]any) {
			h.mu.Lock()
			h.events = append(h.events, recordedEvent{name: name, fields: fields})
			h.mu.Unlock()
		},
		HostCount: hostCount,
		Sleep:     sleepFn,
	})
	if err != nil {
		t.Fatal(err)
	}
	h.runner = runner
	return h
}

func TestRunnerStatesAndCorrectness(t *testing.T) {
	t.Parallel()
	h := newRunnerHarness(t, nil, nil)
	if err := h.runner.Isolation(t.Context()); err != nil {
		t.Fatalf("Isolation: %v", err)
	}
	if err := h.runner.Scaling(t.Context(), true); err != nil {
		t.Fatalf("Scaling(direct): %v", err)
	}
	if err := h.runner.Cold(t.Context(), "a", 0, 3); err != nil {
		t.Fatalf("Cold(0): %v", err)
	}
	if err := h.runner.Cold(t.Context(), "a", 1, 3); err != nil {
		t.Fatalf("Cold(1): %v", err)
	}
	if err := h.runner.Warm(t.Context(), "a", 4, 12); err != nil {
		t.Fatalf("Warm: %v", err)
	}

	coldCount, warmCount := 0, 0
	hasRecovery, hasRevocation := false, false
	for _, ev := range h.events {
		switch ev.name {
		case "cold":
			coldCount++
		case "warm":
			warmCount++
		case "recovery":
			hasRecovery = true
			if ev.fields["loss"] != "host" {
				t.Fatalf("expected direct host loss, got %v", ev.fields["loss"])
			}
		case "driver_revocation":
			hasRevocation = true
		}
	}
	if coldCount != 6 || warmCount != 2 || !hasRecovery || !hasRevocation {
		t.Fatalf("unexpected event counts: cold=%d warm=%d recovery=%t revocation=%t", coldCount, warmCount, hasRecovery, hasRevocation)
	}
	if len(h.backend.loseCalls) != 1 {
		t.Fatalf("direct scaling should call Lose once, got %v", h.backend.loseCalls)
	}
}

func TestRunnerManagedTaskLossRestartsReaderAfterScaleIn(t *testing.T) {
	t.Parallel()
	h := newRunnerHarness(t, nil, nil)
	if err := h.runner.Scaling(t.Context(), false); err != nil {
		t.Fatalf("Scaling(managed): %v", err)
	}
	if len(h.backend.loseCalls) != 0 {
		t.Fatalf("managed task loss must not call Lose, got %v", h.backend.loseCalls)
	}
	recIdx := -1
	for i, ev := range h.events {
		if ev.name == "recovery" {
			recIdx = i
			break
		}
	}
	if recIdx <= 0 {
		t.Fatalf("missing recovery event in %+v", h.events)
	}
	if h.events[recIdx-1].fields["hosts"] != 1 {
		t.Fatalf("expected scale-in to 1 host before recovery, got %+v", h.events[recIdx-1])
	}
	if h.events[recIdx].fields["loss"] != "task" {
		t.Fatalf("expected task loss kind, got %v", h.events[recIdx].fields["loss"])
	}
	if ms, ok := h.events[recIdx].fields["recovery_ms"].(float64); !ok || ms < 0 {
		t.Fatalf("expected non-negative recovery_ms, got %v", h.events[recIdx].fields["recovery_ms"])
	}
}

func TestRunnerWrongAnswerInvalidatesRun(t *testing.T) {
	t.Parallel()
	h := newRunnerHarness(t, nil, nil)
	h.wrong = true
	err := h.runner.Cold(t.Context(), "a", 0, 3)
	if !errors.Is(err, trials.ErrVerification) || !strings.Contains(err.Error(), "wrong note") {
		t.Fatalf("expected wrong note verification error, got %v", err)
	}
	for _, ev := range h.events {
		if ev.name == "cold" {
			t.Fatalf("cold event must not be emitted on wrong answer")
		}
	}
}

func TestRunnerMustObserveReadyReservationAndPhysicalZero(t *testing.T) {
	t.Parallel()
	hostsSeq := [][]string{{"host"}, {"host"}, {}, {}}
	healthySeq := []bool{false, true}
	physicalSeq := []int{1, 1, 1, 0}
	hostIdx, healthIdx, physIdx, sleeps := 0, 0, 0, 0

	h := newRunnerHarness(
		t,
		func(_ context.Context) (int, error) {
			v := physicalSeq[physIdx]
			physIdx++
			return v, nil
		},
		func(_ context.Context, _ time.Duration) error {
			sleeps++
			return nil
		},
	)
	reservations := []string{"reserved"}
	h.backend.floorFn = func(_ context.Context, _ int) ([]string, error) { return reservations, nil }
	h.backend.hostsFn = func(_ context.Context) ([]string, error) {
		v := hostsSeq[hostIdx]
		hostIdx++
		return v, nil
	}
	h.backend.healthyFn = func(_ context.Context, _ string) (bool, error) {
		v := healthySeq[healthIdx]
		healthIdx++
		return v, nil
	}

	if err := h.runner.SetFloor(t.Context(), 1); err != nil {
		t.Fatalf("SetFloor(1): %v", err)
	}
	reservations = nil
	if err := h.runner.SetFloor(t.Context(), 0); err != nil {
		t.Fatalf("SetFloor(0): %v", err)
	}
	if sleeps != 2 {
		t.Fatalf("expected 2 poll sleeps waiting for reservation health and physical zero, got %d", sleeps)
	}
}
