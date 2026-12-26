//go:build !windows

package tasks

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCheckTimeoutKillsTheWholeTree(t *testing.T) {
	t.Parallel()
	shellAvailable(t)
	deadline := time.Now().Add(30 * time.Second)
	ready, report, err := os.Pipe()
	require.NoError(t, err)
	defer ready.Close()
	require.NoError(t, ready.SetReadDeadline(deadline))

	// Keep the outer shell waiting while its child reports its own PID.
	// EOF releases the child even if the runner only kills the parent.
	input, release, err := os.Pipe()
	require.NoError(t, err)
	defer input.Close()
	cmd := exec.Command("sh", "-c", `sh -c 'echo $$ >&2; read -r line'; :`)
	cmd.Stdin = input
	ctx := &checkDeadlineContext{Context: context.Background(), waiting: make(chan struct{}), expired: make(chan struct{})}
	expire := sync.OnceFunc(func() { close(ctx.expired) })
	done := make(chan struct{})
	var runErr error
	go func() {
		_, runErr = runBounded(ctx, cmd, report)
		report.Close()
		close(done)
	}()
	defer func() {
		expire()
		release.Close()
		select {
		case <-done:
		case <-time.After(time.Until(deadline)):
			t.Error("check runner did not stop during cleanup")
		}
	}()

	var pid int
	_, err = fmt.Fscanln(ready, &pid)
	require.NoError(t, err)
	require.Positive(t, pid)
	require.NoError(t, syscall.Kill(pid, 0))
	expire()
	select {
	case <-done:
		require.ErrorIs(t, runErr, context.DeadlineExceeded)
	case <-time.After(time.Until(deadline)):
		t.Fatal("check did not finish promptly after its deadline")
	}
	require.NotNil(t, cmd.ProcessState, "check must finish before the runner returns")
	require.NotEqual(t, cmd.ProcessState.Pid(), pid)
	require.Eventually(t, func() bool {
		return syscall.Kill(pid, 0) == syscall.ESRCH
	}, 5*time.Second, time.Millisecond, "grandchild %d survived the timeout", pid)
}

// A check that leaves a descendant in another process group holding its
// output pipes must not keep the run lock after its timeout.
func TestCheckTimeoutWithAnEscapedDescendantReleasesTheLock(t *testing.T) {
	t.Parallel()
	shellAvailable(t)
	dir := newRepo(t, map[string]string{"escape.yml": "name: Escape\nevery: 1d\ntimeout: 1s\ncheck:\n  command: [sh, -c, 'set -m; sleep 300 & sleep 300']\nprompt: x\n"})
	svc := newService(t, dir, &fakeAgent{}, "auto")
	// Keep first-time checkout creation outside the shell's one-second budget.
	_, err := svc.prepareCheckout(t.Context(), run(t, dir, "rev-parse", "HEAD"))
	require.NoError(t, err)
	start := time.Now()
	s, err := svc.RunDue(context.Background())
	if err != nil || len(s.Outcomes) != 1 || s.Outcomes[0].Outcome != OutcomeFailed {
		t.Fatalf("expected a failed check, got %+v %v", s, err)
	}
	require.Contains(t, s.Outcomes[0].Reason, "check stopped: "+context.DeadlineExceeded.Error())
	require.GreaterOrEqual(t, time.Since(start), time.Second, "check failed before its configured timeout: %+v", s)
	if elapsed := time.Since(start); elapsed > 15*time.Second {
		t.Fatalf("the pass took %s; the escaped descendant held it", elapsed)
	}
	if again, err := svc.RunDue(context.Background()); err != nil || again.Skipped != "" {
		t.Fatalf("the run lock should be free again: %+v %v", again, err)
	}
}

// Drive deadline expiry after readiness; the configured elapsed timeout is
// covered by TestCheckTimeoutWithAnEscapedDescendantReleasesTheLock.
type checkDeadlineContext struct {
	context.Context
	waiting chan struct{}
	expired chan struct{}
	once    sync.Once
}

func (c *checkDeadlineContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.waiting) })
	return c.expired
}

func (c *checkDeadlineContext) Err() error {
	select {
	case <-c.expired:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

func TestCheckTimeoutKillsALateOwnSessionChild(t *testing.T) {
	t.Parallel()
	python, err := exec.LookPath("python3")
	require.NoError(t, err)
	pidFile := filepath.Join(t.TempDir(), "pid")
	input, trigger, err := os.Pipe()
	require.NoError(t, err)
	defer input.Close()
	defer trigger.Close()
	cmd := exec.Command(python, "-c", `import subprocess, sys
sys.stdin.readline()
p = subprocess.Popen(["sleep", "300"], start_new_session=True)
with open(sys.argv[1], "w") as f:
    f.write(str(p.pid))
p.wait()
`, pidFile)
	cmd.Stdin = input
	ctx := &checkDeadlineContext{Context: context.Background(), waiting: make(chan struct{}), expired: make(chan struct{})}
	expire := sync.OnceFunc(func() { close(ctx.expired) })
	done := make(chan struct{})
	var runErr error
	go func() {
		_, runErr = runBounded(ctx, cmd, io.Discard)
		close(done)
	}()
	t.Cleanup(func() { expire(); <-done })
	// Run observes cancellation only after its initial process-tree snapshot.
	select {
	case <-ctx.waiting:
	case <-done:
		t.Fatalf("check exited before waiting for its deadline: %v", runErr)
	}
	_, err = trigger.Write([]byte("\n"))
	require.NoError(t, err)
	var pid int
	require.Eventually(t, func() bool {
		data, err := os.ReadFile(pidFile)
		if err != nil {
			return false
		}
		pid, err = strconv.Atoi(string(data))
		return err == nil && pid > 0
	}, 5*time.Second, time.Millisecond, "fixture did not publish its own-session child")
	require.NoError(t, syscall.Kill(pid, 0), "child must exist before the deadline")
	expire()
	<-done
	require.ErrorIs(t, runErr, context.DeadlineExceeded)
	deadline := time.Now().Add(3 * time.Second)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			_ = syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("own-session child %d survived the check timeout", pid)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
