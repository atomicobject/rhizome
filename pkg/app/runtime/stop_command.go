// Runtime shutdown is shared by `rzm stop` and the desktop app.
package runtime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"time"

	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/atomicobject/rhizome/pkg/vault/indexlock"
)

// exitPollInterval is how often `rzm stop` re-checks that a runtime's PID is
// gone. Stopping is interactive, so it is deliberately fast.
const exitPollInterval = 100 * time.Millisecond

// StopOptions configures `rzm stop`.
type StopOptions struct {
	// VaultPath is the vault whose runtime to stop; ignored when All is set.
	VaultPath string
	// All stops every runtime in the global instance registry.
	All bool
	// Grace bounds how long a headless runtime may ignore graceful shutdown
	// before it is terminated. Zero uses StopGrace.
	Grace time.Duration
	Out   io.Writer
}

// Process operations are indirected so tests can drive a runtime that ignores
// shutdown without spawning one. Production uses the shared platform-aware
// liveness check and the headless-only terminator from pkg/app/runtime.
var (
	processIsAlive     = indexlock.PIDExists
	processTerminateFn = TerminateHeadless
)

// ErrStopIncomplete reports that at least one runtime did not stop. An attached
// runtime that ignores shutdown is reported rather than killed: a human owns
// that terminal and gets to decide (SPEC-0104 US5).
var ErrStopIncomplete = errors.New("one or more runtimes did not stop")

// Stop shuts down the vault's runtime, or every registered runtime with --all.
func Stop(ctx context.Context, opts StopOptions) error {
	out := opts.Out
	if out == nil {
		out = io.Discard
	}
	grace := opts.Grace
	if grace <= 0 {
		grace = StopGrace
	}

	listCtx, cancelList := context.WithTimeout(ctx, grace)
	defer cancelList()
	targets, discoveryErr := stopTargets(listCtx, opts)
	if discoveryErr != nil && len(targets) == 0 {
		return discoveryErr
	}
	if len(targets) == 0 {
		fmt.Fprintln(out, "no running Rhizome runtime found")
		return nil
	}

	failed := discoveryErr != nil
	if discoveryErr != nil {
		fmt.Fprintf(out, "runtime discovery incomplete: %v\n", discoveryErr)
	}
	for _, vaultPath := range targets {
		if err := stopOne(ctx, vaultPath, grace, out); err != nil {
			fmt.Fprintf(out, "%s: %v\n", vaultPath, err)
			failed = true
		}
	}
	if failed {
		return ErrStopIncomplete
	}
	return nil
}

// StopVault stops one vault's runtime as `rzm stop` does and returns why it
// did not stop. Zero grace uses StopGrace.
func StopVault(ctx context.Context, vaultPath string, grace time.Duration) error {
	if grace <= 0 {
		grace = StopGrace
	}
	return stopOne(ctx, vaultPath, grace, io.Discard)
}

// StopVaultHeadless stops a headless runtime and reports whether it stopped
// one. An empty runID matches any headless run. An unpublished lock owner gets
// a short window to publish or exit before we report an incomplete stop.
func StopVaultHeadless(ctx context.Context, vaultPath, runID string, grace time.Duration) (bool, error) {
	if grace <= 0 {
		grace = StopGrace
	}
	var publicationDeadline time.Time
	for {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		client, health, err := LiveManifest(ctx, vaultPath)
		switch {
		case err == nil:
			if health.Mode != ModeHeadless || client.Manifest.Mode != ModeHeadless ||
				(runID != "" && (health.RunID != runID || client.Manifest.RunID != runID)) {
				return false, nil
			}
		case errors.Is(err, ErrRuntimeUnresponsive):
			client, err = unresponsiveHeadlessClient(vaultPath, runID, err)
			if err != nil || client == nil {
				return false, err
			}
		case errors.Is(err, ErrNoRuntime):
			pid, live := LockOwner(vaultPath)
			if !live {
				return false, nil
			}
			if manifest, readErr := ReadManifest(vaultPath); readErr == nil &&
				manifest.PID == pid && sameVault(manifest.VaultPath, vaultPath) &&
				skipHeadlessStop(manifest, runID) {
				return false, nil
			}
			if publicationDeadline.IsZero() {
				publicationDeadline = time.Now().Add(min(grace, time.Second))
			}
			remaining := time.Until(publicationDeadline)
			if remaining <= 0 {
				return false, fmt.Errorf("runtime pid %d still holds the vault without a responding runtime manifest", pid)
			}
			if !sleepStop(ctx, min(exitPollInterval, remaining)) {
				return false, ctx.Err()
			}
			continue
		default:
			return false, err
		}
		err = stopLiveRuntime(ctx, vaultPath, client, grace, io.Discard)
		return err == nil, err
	}
}

func skipHeadlessStop(manifest InstanceManifest, runID string) bool {
	return manifest.Mode == ModeAttached ||
		(runID != "" && manifest.RunID != "" && manifest.RunID != runID)
}

// Without a health answer, require the manifest to name the live lock owner
// before using its control token. The control request stays on that listener.
func unresponsiveHeadlessClient(vaultPath, runID string, probeErr error) (*Client, error) {
	manifest, err := ReadManifest(vaultPath)
	if err != nil {
		return nil, fmt.Errorf("%w: read runtime manifest: %w", probeErr, err)
	}
	if skipHeadlessStop(manifest, runID) {
		return nil, nil
	}
	if manifest.Mode != ModeHeadless {
		return nil, fmt.Errorf("%w: runtime mode %q cannot be stopped by a headless-only request", probeErr, manifest.Mode)
	}
	pid, live := LockOwner(vaultPath)
	if !live || pid != manifest.PID || !sameVault(manifest.VaultPath, vaultPath) {
		return nil, fmt.Errorf("%w: headless manifest does not identify the live vault lock owner", probeErr)
	}
	origin, err := url.Parse(manifest.HTTPURL)
	if err != nil || origin.Scheme != "http" || !net.ParseIP(origin.Hostname()).IsLoopback() {
		return nil, fmt.Errorf("%w: headless manifest has an invalid loopback address", probeErr)
	}
	return &Client{Manifest: manifest, HTTP: probeHTTPClient}, nil
}

func stopTargets(ctx context.Context, opts StopOptions) ([]string, error) {
	if !opts.All {
		if opts.VaultPath == "" {
			return nil, errors.New("stop requires a vault")
		}
		return []string{opts.VaultPath}, nil
	}
	registry, err := NewRegistry(vaultconfig.FromContext(ctx))
	if err != nil {
		return nil, err
	}
	instances, err := registry.List()
	if err != nil {
		return nil, err
	}
	intents, discoveryErr := registry.ListIntents(ctx)
	paths := make([]string, 0, len(instances)+len(intents))
	seen := make(map[string]bool)
	for _, instance := range instances {
		key := InstanceID(instance.VaultPath)
		if !seen[key] {
			paths = append(paths, instance.VaultPath)
			seen[key] = true
		}
	}
	for _, intent := range intents {
		key := InstanceID(intent.VaultPath)
		if !seen[key] {
			paths = append(paths, intent.VaultPath)
			seen[key] = true
		}
	}
	return paths, discoveryErr
}

func stopOne(ctx context.Context, vaultPath string, grace time.Duration, out io.Writer) error {
	deadline := time.Now().Add(grace)
	gateCtx, cancelGate := context.WithDeadline(ctx, deadline)
	defer cancelGate()
	registry, err := NewRegistry(vaultconfig.FromContext(ctx))
	if err != nil {
		return err
	}
	var client *Client
	var targetToken string
	var targetPID int
	var unresponsive *InstanceManifest
	stoppedStartup := func() error {
		if targetPID > 0 && !waitForExit(gateCtx, targetPID, time.Until(deadline), nil) {
			if err := gateCtx.Err(); err != nil {
				return err
			}
			return fmt.Errorf("runtime pid %d did not exit within %s", targetPID, grace)
		}
		fmt.Fprintf(out, "stopped %s startup\n", vaultPath)
		return nil
	}
	for {
		intent, pending, err := registry.StartIntentFor(gateCtx, vaultPath)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
				if unresponsive != nil && indexlock.PIDExists(unresponsive.PID) {
					return terminateUnresponsive(ctx, vaultPath, *unresponsive, grace, out)
				}
				if pid, live := LockOwner(vaultPath); live {
					return fmt.Errorf("runtime pid %d still holds the vault without a responding runtime manifest after %s", pid, grace)
				}
				return fmt.Errorf("runtime startup has not acknowledged stop within %s", grace)
			}
			return fmt.Errorf("read runtime startup: %w", err)
		}
		if pending && targetToken == "" {
			targetToken, targetPID = intent.Token, intent.OwnerPID
			cancelledIntent, cancelled, cancelErr := registry.CancelIntent(gateCtx, vaultPath, targetToken)
			if cancelErr != nil {
				return fmt.Errorf("cancel runtime startup: %w", cancelErr)
			}
			if cancelled {
				intent = cancelledIntent
			} else {
				if owner, live := LockOwner(vaultPath); !live || owner != targetPID {
					return stoppedStartup()
				}
			}
		}
		if pending && intent.Token == targetToken && intent.OwnerPID > 0 {
			targetPID = intent.OwnerPID
		}
		if pending && targetToken != "" && intent.Token != targetToken {
			// A fresh start owns a new token. This invocation stopped the
			// original owner and must not cancel its successor.
			return stoppedStartup()
		}
		client, _, err = LiveManifest(ctx, vaultPath)
		if err == nil && client != nil {
			if targetToken != "" && client.Manifest.RunID != targetToken {
				return stoppedStartup()
			}
			break
		}
		if errors.Is(err, ErrRuntimeUnresponsive) {
			// Publication precedes Serve by a small window, and a slow owner
			// may be draining. Give cancellation its full grace before escalation.
			if manifest, readErr := ReadManifest(vaultPath); readErr == nil {
				if targetToken != "" && manifest.RunID != targetToken {
					return stoppedStartup()
				}
				unresponsive = &manifest
			}
		} else {
			unresponsive = nil
		}
		// Startup owns runtime.lock before it can publish a manifest. Shutdown
		// removes the manifest before releasing that lock. Neither window is
		// evidence that the runtime has stopped.
		pid, live := LockOwner(vaultPath)
		spawnBusy := liveSpawnLease(vaultPath)
		if pending && intent.Cancelled && !live && !spawnBusy && (intent.OwnerPID == 0 || !indexlock.PIDExists(intent.OwnerPID)) {
			_ = registry.ClearIntent(ctx, vaultPath, intent.Token)
			return stoppedStartup()
		}
		if !live && !pending && !spawnBusy {
			if targetToken != "" {
				return stoppedStartup()
			}
			fmt.Fprintf(out, "%s: no running runtime\n", vaultPath)
			return nil
		}
		if time.Now().After(deadline) {
			if unresponsive != nil && indexlock.PIDExists(unresponsive.PID) {
				return terminateUnresponsive(ctx, vaultPath, *unresponsive, grace, out)
			}
			if live {
				return fmt.Errorf("runtime pid %d still holds the vault without a responding runtime manifest after %s", pid, grace)
			}
			return fmt.Errorf("runtime startup has not acknowledged stop within %s", grace)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(exitPollInterval):
		}
	}
	return stopLiveRuntime(ctx, vaultPath, client, grace, out)
}

func stopLiveRuntime(ctx context.Context, vaultPath string, client *Client, grace time.Duration, out io.Writer) error {
	manifest := client.Manifest
	fmt.Fprintf(out, "stopping %s (pid %d, %s)\n", vaultPath, manifest.PID, manifest.Mode)

	// RequestShutdown waits for the listener to go away. The process is the
	// ground truth: a PID that exited within the grace period was graceful even
	// if its listener lingered, and one that is still alive gets the
	// mode-dependent policy below.
	// A runtime releases runtime.lock as the last step of a graceful exit, so a
	// lock that named this PID and no longer does is as good as the PID being
	// gone. The PID alone is not enough: an exited runtime whose parent has not
	// reaped it yet (a supervisor, an IDE task runner) still exists.
	lockNamesRuntime := func() bool {
		owner, _ := LockOwner(vaultPath)
		return owner == manifest.PID
	}
	var released func() bool
	if lockNamesRuntime() {
		released = func() bool { return !lockNamesRuntime() }
	}
	if err := RequestShutdown(ctx, client, grace); err != nil && ctx.Err() == nil {
		fmt.Fprintf(out, "%s: graceful shutdown pending: %v\n", vaultPath, err)
	}
	if waitForExit(ctx, manifest.PID, grace, released) {
		fmt.Fprintf(out, "stopped %s (pid %d)\n", vaultPath, manifest.PID)
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return terminateUnresponsive(ctx, vaultPath, manifest, grace, out)
}

func liveSpawnLease(vaultPath string) bool {
	path := SpawnLockPath(vaultPath)
	data, ok := indexlock.ReadLockData(path)
	if ok {
		return data.PID > 0 && indexlock.PIDExists(data.PID)
	}
	_, err := os.Stat(path)
	return err == nil
}

// terminateUnresponsive applies the mode-dependent policy for a runtime that
// outlived its grace period.
func terminateUnresponsive(ctx context.Context, vaultPath string, manifest InstanceManifest, grace time.Duration, out io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if manifest.Mode != ModeHeadless {
		return fmt.Errorf("attached runtime (pid %d) did not stop within %s; stop it in its own terminal", manifest.PID, grace)
	}
	fmt.Fprintf(out, "terminating headless runtime (pid %d) after %s\n", manifest.PID, grace)
	if err := processTerminateFn(vaultPath, manifest); err != nil {
		return fmt.Errorf("terminate pid %d: %w", manifest.PID, err)
	}
	if !waitForExit(ctx, manifest.PID, grace, nil) {
		if err := ctx.Err(); err != nil {
			return err
		}
		return fmt.Errorf("pid %d is still running after termination", manifest.PID)
	}
	fmt.Fprintf(out, "terminated pid %d\n", manifest.PID)
	return nil
}

// waitForExit reports whether pid disappeared, or released reported true,
// within the deadline. released may be nil.
func waitForExit(ctx context.Context, pid int, within time.Duration, released func() bool) bool {
	deadline := time.Now().Add(within)
	for {
		if ctx.Err() != nil {
			return false
		}
		if !processIsAlive(pid) || (released != nil && released()) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		if !sleepStop(ctx, exitPollInterval) {
			return false
		}
	}
}

func sleepStop(ctx context.Context, interval time.Duration) bool {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
