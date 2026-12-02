//go:build windows

package hook

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"
)

func TestCancellationKillsTheWindowsHookTreeWithoutTaskkill(t *testing.T) {
	for _, delegated := range []bool{false, true} {
		name := "handler"
		if delegated {
			name = "delegated dispatcher and handler"
		}
		t.Run(name, func(t *testing.T) {
			root := repo(t)
			t.Setenv("PATH", root)
			_, err := exec.LookPath("taskkill")
			require.ErrorIs(t, err, exec.ErrNotFound)
			marker := filepath.Join(root, "descendant.pid")
			t.Setenv("HOOK_TEST_DELEGATE_PID", marker)

			ctx, cancel := context.WithCancel(context.Background())
			finished := make(chan struct{})
			t.Cleanup(func() {
				cancel()
				select {
				case <-finished:
				case <-time.After(2 * time.Second):
					t.Error("hook did not return during test cleanup")
				}
			})
			opts := Options{
				Harness: HarnessClaude, Point: PostToolUse, Cwd: root,
				Stdin: strings.NewReader(readPayload(root)), Stdout: io.Discard,
				Deadline: 15 * time.Second,
				Handlers: func(string) ([]Handler, error) {
					handler := helperHandler("slow", "sleep", marker)
					handler.Timeout = 15 * time.Second
					return []Handler{handler}, nil
				},
			}
			go func() {
				defer close(finished)
				if delegated {
					Delegate(ctx, os.Args[0], nil, opts)
				} else {
					Run(ctx, opts)
				}
			}()

			handler := fixtureProcess(t, marker+".parent")
			child := fixtureProcess(t, marker)

			cancel()
			select {
			case <-finished:
			case <-time.After(2 * time.Second):
				t.Fatal("hook did not return after cancellation")
			}
			for _, process := range []windows.Handle{child, handler} {
				status, err := windows.WaitForSingleObject(process, 2000)
				require.NoError(t, err)
				require.Equal(t, uint32(windows.WAIT_OBJECT_0), status, "a descendant survived hook cancellation")
			}
		})
	}
}

func fixtureProcess(t *testing.T, marker string) windows.Handle {
	t.Helper()
	var process windows.Handle
	require.Eventually(t, func() bool {
		data, err := os.ReadFile(marker)
		if err != nil {
			return false
		}
		pid, err := strconv.ParseUint(string(data), 10, 32)
		if err != nil {
			return false
		}
		process, err = windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(pid))
		return err == nil
	}, 5*time.Second, 10*time.Millisecond, "fixture process for %s did not start", marker)
	t.Cleanup(func() {
		defer windows.CloseHandle(process)
		if status, _ := windows.WaitForSingleObject(process, 0); status == uint32(windows.WAIT_TIMEOUT) {
			_ = windows.TerminateProcess(process, 1)
			_, _ = windows.WaitForSingleObject(process, 2000)
		}
	})
	return process
}
