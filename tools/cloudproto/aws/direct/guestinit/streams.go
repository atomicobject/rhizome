package main

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"time"
)

// ServePooled accepts at most one framed connection on ln and fails closed on
// disconnect, framing violation, child exit, or any second connection attempt.
func (s *GuestSession) ServePooled(ctx context.Context, ln streamListener) error {
	if !s.pooled {
		return errors.New("ServePooled requires pooled guest session")
	}
	defer func() {
		_ = ln.Close()
		_ = s.Close()
	}()

	acceptDone := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = ln.Close()
		case <-s.done:
			_ = ln.Close()
		case <-acceptDone:
		}
	}()

	conn, err := ln.Accept()
	close(acceptDone)
	if err != nil {
		select {
		case <-s.done:
			return errors.New("cloudguest exited before data connection")
		default:
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	defer func() { _ = conn.Close() }()

	if !s.claimed.CompareAndSwap(false, true) {
		return ErrSecondConnection
	}

	sessCtx, cancelSess := context.WithCancelCause(ctx)
	defer cancelSess(nil)

	var ending atomic.Bool
	var closeConnOnce sync.Once
	closeConn := func() {
		closeConnOnce.Do(func() {
			_ = conn.Close()
		})
	}
	killChild := func() {
		s.stdinMu.Lock()
		_ = s.stdin.Close()
		s.stdinMu.Unlock()
		if s.cmd != nil && s.cmd.Process != nil {
			_ = s.cmd.Process.Kill()
		}
	}

	// Watch for any second connection attempt on the same listener and fail closed.
	secondDone := make(chan struct{})
	go func() {
		defer close(secondDone)
		conn2, acceptErr := ln.Accept()
		if acceptErr == nil {
			_ = conn2.Close()
			if !ending.Load() {
				cancelSess(ErrSecondConnection)
				_ = ln.Close()
				closeConn()
				killChild()
			}
		}
	}()

	stopWatch := make(chan struct{})
	defer close(stopWatch)
	go func() {
		select {
		case <-sessCtx.Done():
			closeConn()
			if cause := context.Cause(sessCtx); cause != nil {
				killChild()
			}
		case <-stopWatch:
		}
	}()

	inErrCh := make(chan error, 1)
	outErrCh := make(chan error, 1)

	go func() {
		s.stdinMu.Lock()
		copyErr := BoundedFrameCopy(s.stdin, conn, s.maxInFrameBytes)
		_ = s.stdin.Close()
		s.stdinMu.Unlock()
		if copyErr != nil {
			cancelSess(copyErr)
			closeConn()
			killChild()
		}
		inErrCh <- copyErr
	}()

	go func() {
		copyErr := BoundedFrameCopy(conn, s.pooledStdout, s.maxOutFrameBytes)
		if copyErr != nil {
			cancelSess(copyErr)
			killChild()
		}
		closeConn()
		outErrCh <- copyErr
	}()

	// Wait for either stdout pump to complete or inbound EOF followed by bounded drain.
	var (
		inErr  error
		outErr error
	)
	select {
	case outErr = <-outErrCh:
		ending.Store(true)
		closeConn()
		_ = ln.Close()
		inErr = <-inErrCh
	case inErr = <-inErrCh:
		if inErr != nil {
			ending.Store(true)
			closeConn()
			_ = ln.Close()
			killChild()
			outErr = <-outErrCh
		} else {
			drainTimer := time.NewTimer(5 * time.Second)
			select {
			case outErr = <-outErrCh:
				drainTimer.Stop()
			case <-drainTimer.C:
				closeConn()
				killChild()
				outErr = <-outErrCh
			}
			ending.Store(true)
			closeConn()
			_ = ln.Close()
		}
	}
	_ = s.Close()

	select {
	case <-secondDone:
	case <-time.After(100 * time.Millisecond):
	}

	if cause := context.Cause(sessCtx); cause != nil && !errors.Is(cause, context.Canceled) {
		return cause
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if inErr != nil {
		return inErr
	}
	if outErr != nil {
		return outErr
	}
	return nil
}

func (s *GuestSession) ServeStream(ctx context.Context, conn io.ReadWriteCloser) error {
	defer func() { _ = conn.Close() }()

	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	errCh := make(chan error, 2)

	go func() {
		s.stdinMu.Lock()
		err := BoundedLineCopy(s.stdin, conn, s.maxLineBytes)
		s.stdinMu.Unlock()
		cancel()
		errCh <- err
	}()

	go func() {
		for {
			select {
			case <-streamCtx.Done():
				errCh <- nil
				return
			case <-s.done:
				errCh <- io.EOF
				return
			case line, ok := <-s.outCh:
				if !ok {
					if ep := s.outErr.Load(); ep != nil {
						errCh <- *ep
						return
					}
					errCh <- io.EOF
					return
				}
				if _, err := conn.Write(line); err != nil {
					cancel()
					errCh <- err
					return
				}
			}
		}
	}()

	select {
	case <-streamCtx.Done():
		_ = conn.Close()
	case <-s.done:
		_ = conn.Close()
	}
	err1 := <-errCh
	err2 := <-errCh
	if err1 != nil && !errors.Is(err1, io.EOF) {
		return err1
	}
	if err2 != nil && !errors.Is(err2, io.EOF) {
		return err2
	}
	return nil
}
