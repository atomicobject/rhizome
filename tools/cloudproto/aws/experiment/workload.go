package experiment

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/aws/attestation"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/identity"
	"github.com/atomicobject/rhizome/tools/cloudproto/aws/managed"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/trials"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatchlogs"
)

type workload struct {
	cfg                            aws.Config
	options                        Options
	run, principal, bucket, awsDir string
	network                        map[string]string
	budget                         *Budget
	emit                           trials.EventFunc
	reservation                    func(string) ([]byte, error)
}

func (w workload) exercise(ctx context.Context) (err error) {
	temp, err := os.MkdirTemp("", "rzm-ecr-")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(temp)) }()
	b, err := newBackend(w.cfg, w.options, w.run, w.bucket, w.network, temp)
	if err != nil {
		return err
	}
	role, err := attestation.CreateIssuerRole(ctx, cloudformation.NewFromConfig(w.cfg), w.run, w.principal, nil)
	if err != nil {
		return err
	}
	id, err := identity.New(w.cfg, w.run, w.options.Account, w.bucket, w.awsDir)
	if err != nil {
		return err
	}
	pub, signer, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	fixtures := make([]trials.Fixture, 0, len(trials.ScaleOutFixtureCounts))
	var names []string
	probes := make(map[string][]trials.Probe)
	for _, count := range trials.ScaleOutFixtureCounts {
		build, cancel := context.WithTimeout(ctx, 3*time.Minute)
		f, e := trials.BuildFixture(build, w.options.Artifacts, count)
		cancel()
		if e != nil {
			return e
		}
		fixtures = append(fixtures, f)
		names = append(names, f.Vault)
		probes[f.Vault] = f.Probes
	}
	connections := make(map[string]*target)
	var fleet *trials.Fleet
	var stop func() error
	defer func() {
		w.budget.beginCleanup()
		clean, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Minute)
		defer cancel()
		if stop != nil {
			err = errors.Join(err, stop())
		}
		for i, v := range names {
			if fleet != nil {
				err = errors.Join(err, fleet.Drain(clean, v))
			}
			if t := connections[v]; t != nil {
				err = errors.Join(err, t.release())
				report, e := t.key.Close(clean)
				err = errors.Join(err, e)
				w.emit("key_cleanup", map[string]any{"status": report.Status, "scheduled_deletion": report.DeletionDate})
			}
			clear(fixtures[i].Key[:])
		}
		err = errors.Join(err, b.Close(clean), id.Close(clean))
	}()
	if err = id.Create(ctx, names); err != nil {
		return err
	}
	if err = id.Probes(ctx); err != nil {
		return err
	}
	if err = b.Create(ctx); err != nil {
		return err
	}
	registry := attestation.NewRecipientRegistry()
	fleet, err = trials.NewFleet(trials.FleetConfig{
		Backend: b, Identity: authorizer{id}, Vaults: names, Timeout: 10 * time.Minute, Emit: w.emit,
		BeforeStart: func(ctx context.Context, v string) error {
			if err := w.budget.StartReader(ctx); err != nil {
				return err
			}
			return connections[v].reset(ctx)
		},
		Connect: func(ctx context.Context, v string, generation int64, check hosted.Authorize) (trials.FleetReader, error) {
			return connections[v].connect(ctx, w.run, signer, generation, registry, check, w.emit)
		},
	})
	if err != nil {
		return err
	}
	stop = fleet.Maintain(ctx, trials.DefaultMaintainInterval)
	runner, err := trials.NewRunner(trials.RunnerConfig{Fleet: fleet, Probes: probes, VaultOrder: names, Emit: w.emit,
		Check:     func() error { return w.budget.limits.Check(trials.BudgetCheck{}) },
		HostCount: func(ctx context.Context) (int, error) { return PhysicalHosts(ctx, w.cfg, w.network["HostSubnet"]) }})
	if err != nil {
		return err
	}
	if m, ok := b.platform.(*managed.Managed); ok {
		_, err = m.RehearseRetirement(ctx, managed.RetirementRehearsalConfig{FunctionName: w.run + "-expiry-cleanup", ReservationEvent: w.reservation, WaitForHosts: func(ctx context.Context, n int) error {
			if e := runner.WaitHosts(ctx, n); e != nil {
				return e
			}
			if n == 1 {
				tasks := m.ReservationTasks()
				if len(tasks) != 1 {
					return ErrSafety
				}
				ready, e := m.Healthy(ctx, tasks[0])
				if e != nil || !ready {
					return errors.Join(e, ErrSafety)
				}
			}
			return nil
		}})
	} else if err = runner.SetFloor(ctx, 1); err == nil {
		err = runner.SetFloor(ctx, 0)
	}
	if err != nil {
		return err
	}
	clients, err := attestation.NewAWSClients(w.cfg, nil)
	if err != nil {
		return err
	}
	for _, f := range fixtures {
		began := time.Now()
		measurements, e := b.Prepare(ctx, f.Vault, hex.EncodeToString(pub))
		if e != nil {
			return e
		}
		w.emit("prepared", map[string]any{"runtime": w.options.Runtime, "prepare_ms": float64(time.Since(began).Microseconds()) / 1000})
		k, e := attestation.NewVaultKey(attestation.VaultKeyConfig{Clients: clients, Run: w.run, Vault: f.Vault, Revision: f.Revision, Measurements: measurements, RoleARN: role})
		if e != nil {
			return e
		}
		channel, e := newTarget(ctx, w.cfg, w.bucket, w.options.Account, f, k)
		if e != nil {
			return e
		}
		connections[f.Vault] = channel
		if _, e = k.Create(ctx, f.Key[:]); e != nil {
			return e
		}
	}
	if err = w.measure(ctx, runner, fleet, names, connections); err != nil {
		return err
	}
	scanned, err := trials.CheckLogs(ctx, logs{cloudwatchlogs.NewFromConfig(w.cfg)}, w.run, fixtures)
	if err == nil {
		w.emit("log_scan", map[string]any{"events": scanned})
	}
	return err
}

func (w workload) measure(ctx context.Context, r *trials.Runner, f *trials.Fleet, names []string, targets map[string]*target) error {
	a, b := names[0], names[1]
	if _, err := r.Pair(ctx, b, 0, "u3"); err != nil {
		return err
	}
	if _, err := r.Pair(ctx, a, 0, "u1"); err != nil {
		return err
	}
	probes, err := targets[a].key.ProbeNegativeAccess(ctx, attestation.ProbeOptions{ValidDocument: targets[a].document(), WrongMeasurementDocument: targets[b].document()})
	if err != nil {
		return err
	}
	w.emit("kms_denials", map[string]any{"checked": len(probes)})
	for _, v := range []string{b, a} {
		if err = f.Drain(ctx, v); err != nil {
			return err
		}
	}
	if err = r.Isolation(ctx); err != nil {
		return err
	}
	if err = r.Scaling(ctx, w.options.Runtime == "direct"); err != nil {
		return err
	}
	for i, v := range names[:2] {
		for floor := i; floor <= 1; floor++ {
			if err = r.Cold(ctx, v, floor, trials.DefaultColdRepeats); err != nil {
				return err
			}
		}
		if _, err = r.Pair(ctx, v, 0, "u1"); err != nil {
			return err
		}
		for _, n := range []int{1, 4} {
			before := targets[v].metrics()
			if err = r.Warm(ctx, v, n, trials.DefaultWarmSamples); err != nil {
				return err
			}
			delta, e := trials.CheckTransferDelta(before, targets[v].metrics(), 0)
			if e != nil {
				return e
			}
			w.emit("warm_transport", map[string]any{"clients": n, "notes": trials.ScaleOutFixtureCounts[i], "transfer": delta})
		}
		if err = f.Drain(ctx, v); err != nil {
			return err
		}
	}
	return r.SetFloor(ctx, 0)
}
