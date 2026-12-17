package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

type closeWriter interface {
	CloseWrite() error
}

func closeWriteConn(conn net.Conn) {
	if cw, ok := conn.(closeWriter); ok {
		_ = cw.CloseWrite()
	}
}

func runPooledRelay(
	ctx context.Context,
	cfg pooledRelayConfig,
	stdin io.Reader,
	stdout io.Writer,
	conn net.Conn,
	store pooledObjectStore,
) error {
	cfg = cfg.withDefaults()

	lifeCtx, cancelLife := context.WithTimeout(ctx, cfg.maxLifetime)
	defer cancelLife()
	runCtx, cancelRun := context.WithCancelCause(lifeCtx)
	defer cancelRun(nil)

	var lastActivity atomic.Int64
	lastActivity.Store(time.Now().UnixNano())
	touch := func() {
		lastActivity.Store(time.Now().UnixNano())
	}

	var closeConnOnce sync.Once
	closeConn := func() {
		closeConnOnce.Do(func() {
			_ = conn.Close()
		})
	}
	defer closeConn()

	watchStop := make(chan struct{})
	defer close(watchStop)

	// Close guest socket immediately on cancellation or timeout.
	go func() {
		select {
		case <-runCtx.Done():
			closeConn()
		case <-watchStop:
		}
	}()

	// Idle watchdog across both directions without busy polling.
	if cfg.idleTimeout > 0 {
		go func() {
			for {
				last := time.Unix(0, lastActivity.Load())
				wait := cfg.idleTimeout - time.Since(last)
				if wait <= 0 {
					cancelRun(errIdleExpired)
					return
				}
				timer := time.NewTimer(wait)
				select {
				case <-runCtx.Done():
					timer.Stop()
					return
				case <-watchStop:
					timer.Stop()
					return
				case <-timer.C:
				}
			}
		}()
	}

	var (
		upFrames   atomic.Uint64
		downFrames atomic.Uint64
		objCount   atomic.Uint64
		downClean  atomic.Bool
		upErrCh    = make(chan error, 1)
		downErrCh  = make(chan error, 1)
	)

	// Upstream (stdin) -> Guest pump.
	go func() {
		inReader := bufio.NewReaderSize(stdin, streamBufBytes)
		guestWriter := bufio.NewWriterSize(conn, streamBufBytes)
		buf := make([]byte, streamBufBytes)

		for {
			hdr, err := readFrameHeader(inReader)
			if err != nil {
				if errors.Is(err, errCleanEOF) {
					closeWriteConn(conn)
					upErrCh <- nil
					return
				}
				if downClean.Load() || runCtx.Err() != nil {
					upErrCh <- nil
					return
				}
				cancelRun(err)
				upErrCh <- err
				return
			}

			nFrames := upFrames.Add(1)
			if nFrames > cfg.maxFrames {
				err := errors.New("upstream frame limit exceeded")
				cancelRun(err)
				upErrCh <- err
				return
			}
			touch()

			if hdr == objectRefHeader {
				if store == nil {
					err := errors.New("object reference received without configured object store")
					cancelRun(err)
					upErrCh <- err
					return
				}
				size, digest, err := readObjectRefBody(inReader)
				if err != nil {
					cancelRun(err)
					upErrCh <- err
					return
				}
				if size > cfg.maxInFrameBytes {
					err := errors.New("object reference size exceeds configured frame limit")
					cancelRun(err)
					upErrCh <- err
					return
				}
				objStream, err := store.Open(runCtx, digest, size)
				if err != nil {
					cancelRun(err)
					upErrCh <- err
					return
				}
				streamErr := streamVerifiedRawFrame(guestWriter, objStream.body, digest, size, buf, touch)
				_ = objStream.body.Close()
				if streamErr != nil {
					cancelRun(streamErr)
					upErrCh <- streamErr
					return
				}
				if err := guestWriter.Flush(); err != nil {
					if downClean.Load() || runCtx.Err() != nil {
						upErrCh <- nil
						return
					}
					err = errors.New("flush resolved object frame to guest failed")
					cancelRun(err)
					upErrCh <- err
					return
				}
				objCount.Add(1)
				continue
			}

			if hdr == 0 || hdr > cfg.maxInFrameBytes {
				err := errors.New("upstream frame length out of bounds")
				cancelRun(err)
				upErrCh <- err
				return
			}

			if err := streamBoundedFrame(guestWriter, inReader, hdr, buf, touch); err != nil {
				if downClean.Load() || runCtx.Err() != nil {
					upErrCh <- nil
					return
				}
				cancelRun(err)
				upErrCh <- err
				return
			}
			if err := guestWriter.Flush(); err != nil {
				if downClean.Load() || runCtx.Err() != nil {
					upErrCh <- nil
					return
				}
				err = errors.New("flush upstream frame to guest failed")
				cancelRun(err)
				upErrCh <- err
				return
			}
		}
	}()

	// Guest -> Upstream (stdout) pump.
	go func() {
		guestReader := bufio.NewReaderSize(conn, streamBufBytes)
		outWriter := bufio.NewWriterSize(stdout, streamBufBytes)
		buf := make([]byte, streamBufBytes)

		for {
			hdr, err := readFrameHeader(guestReader)
			if err != nil {
				if errors.Is(err, errCleanEOF) {
					downClean.Store(true)
					cancelRun(nil)
					downErrCh <- nil
					return
				}
				if runCtx.Err() != nil {
					downErrCh <- nil
					return
				}
				err = fmt.Errorf("guest stream read failed: %w", err)
				cancelRun(err)
				downErrCh <- err
				return
			}

			nFrames := downFrames.Add(1)
			if nFrames > cfg.maxFrames {
				err := errors.New("guest frame limit exceeded")
				cancelRun(err)
				downErrCh <- err
				return
			}
			if hdr == 0 || hdr > cfg.maxOutFrameBytes {
				err := errors.New("guest frame length out of bounds")
				cancelRun(err)
				downErrCh <- err
				return
			}
			touch()

			if err := streamBoundedFrame(outWriter, guestReader, hdr, buf, touch); err != nil {
				cancelRun(err)
				downErrCh <- err
				return
			}
			if err := outWriter.Flush(); err != nil {
				err = errors.New("flush guest frame to stdout failed")
				cancelRun(err)
				downErrCh <- err
				return
			}
		}
	}()

	// Guest stream exit terminates the pooled session (no reconnect).
	downErr := <-downErrCh
	closeConn()

	var upErr error
	select {
	case upErr = <-upErrCh:
	default:
	}

	if ctx.Err() != nil {
		cfg.logf("stopped mode=pooled reason=canceled up=%d down=%d objects=%d", upFrames.Load(), downFrames.Load(), objCount.Load())
		return nil
	}
	if cause := context.Cause(runCtx); cause != nil && !errors.Is(cause, context.Canceled) {
		cfg.logf("stopped mode=pooled reason=error up=%d down=%d objects=%d", upFrames.Load(), downFrames.Load(), objCount.Load())
		return cause
	}
	if downErr != nil {
		return downErr
	}
	if upErr != nil {
		return upErr
	}
	cfg.logf("stopped mode=pooled reason=eof up=%d down=%d objects=%d", upFrames.Load(), downFrames.Load(), objCount.Load())
	return nil
}
