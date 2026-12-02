//go:build windows

package hook

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func runProcessTree(ctx context.Context, cmd *exec.Cmd) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return fmt.Errorf("create hook job: %w", err)
	}
	defer windows.CloseHandle(job)

	// The command must join the job before it can create any children.
	var attrs syscall.SysProcAttr
	if cmd.SysProcAttr != nil {
		attrs = *cmd.SysProcAttr
	}
	attrs.CreationFlags |= windows.CREATE_SUSPENDED
	cmd.SysProcAttr = &attrs

	setupDone := make(chan struct{})
	var setupErr error
	cmd.Cancel = func() error {
		// exec can call Cancel as soon as Start succeeds, even before it returns.
		<-setupDone
		if setupErr != nil {
			return os.ErrProcessDone
		}
		return windows.TerminateJobObject(job, 1)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	setupErr = startHookInJob(ctx, cmd.Process, job)
	if setupErr != nil {
		_ = cmd.Process.Kill()
	}
	close(setupDone)
	waitErr := cmd.Wait()
	if setupErr != nil {
		return setupErr
	}
	return waitErr
}

func startHookInJob(ctx context.Context, process *os.Process, job windows.Handle) error {
	var assignErr error
	if err := process.WithHandle(func(handle uintptr) {
		assignErr = windows.AssignProcessToJobObject(job, windows.Handle(handle))
	}); err != nil {
		return fmt.Errorf("get hook process handle: %w", err)
	}
	if assignErr != nil {
		return fmt.Errorf("assign hook to job: %w", assignErr)
	}
	if err := resumeHookThread(ctx, uint32(process.Pid)); err != nil {
		return fmt.Errorf("resume hook process: %w", err)
	}
	return nil
}

func resumeHookThread(ctx context.Context, pid uint32) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// Go closes the primary thread handle during Start. The suspended process
	// has only its initial thread, which we can recover from a thread snapshot.
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(snapshot)
	entry := windows.ThreadEntry32{Size: uint32(unsafe.Sizeof(windows.ThreadEntry32{}))}
	var threadID uint32
	for err = windows.Thread32First(snapshot, &entry); err == nil; err = windows.Thread32Next(snapshot, &entry) {
		if entry.OwnerProcessID == pid {
			if threadID != 0 {
				return errors.New("suspended hook has multiple threads")
			}
			threadID = entry.ThreadID
		}
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return err
	}
	if threadID == 0 {
		return errors.New("suspended hook has no initial thread")
	}
	thread, err := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, threadID)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(thread)
	if err := ctx.Err(); err != nil {
		return err
	}
	_, err = windows.ResumeThread(thread)
	return err
}
