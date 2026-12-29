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

	var (
		upFrames   atomic.Uint64
		downFrames atomic.Uint64
		objCount   atomic.Uint64
		downClean  atomic.Bool
		upErrCh    = make(chan error, 1)
		downErrCh  = make(chan error, 1)
	)

	runPump := func(result chan<- error, pump func() error) {
		err := pump()
		if err != nil {
			cancelRun(err)
		}
		result <- err
	}

	// Upstream (stdin) -> Guest pump.
	go runPump(upErrCh, func() error {
		inReader := bufio.NewReaderSize(stdin, streamBufBytes)
		guestWriter := bufio.NewWriterSize(conn, streamBufBytes)
		buf := make([]byte, streamBufBytes)

		for {
			hdr, err := readFrameHeader(inReader)
			if err != nil {
				if errors.Is(err, errCleanEOF) {
					closeWriteConn(conn)
					return nil
				}
				if downClean.Load() || runCtx.Err() != nil {
					return nil
				}
				return err
			}

			nFrames := upFrames.Add(1)
			if nFrames > cfg.maxFrames {
				return errors.New("upstream frame limit exceeded")
			}
			touch()

			if hdr == objectRefHeader {
				if store == nil {
					return errors.New("object reference received without configured object store")
				}
				size, digest, err := readObjectRefBody(inReader)
				if err != nil {
					return err
				}
				objStream, err := store.Open(runCtx, digest, size)
				if err != nil {
					return err
				}
				streamErr := streamVerifiedRawFrame(guestWriter, objStream.body, digest, size, buf, touch)
				_ = objStream.body.Close()
				if streamErr != nil {
					return streamErr
				}
				if err := guestWriter.Flush(); err != nil {
					if downClean.Load() || runCtx.Err() != nil {
						return nil
					}
					return errors.New("flush resolved object frame to guest failed")
				}
				objCount.Add(1)
				continue
			}

			if hdr == 0 || hdr > maxPooledSnapshotBytes {
				return errors.New("upstream frame length out of bounds")
			}

			if err := streamBoundedFrame(guestWriter, inReader, hdr, buf, touch); err != nil {
				if downClean.Load() || runCtx.Err() != nil {
					return nil
				}
				return err
			}
			if err := guestWriter.Flush(); err != nil {
				if downClean.Load() || runCtx.Err() != nil {
					return nil
				}
				return errors.New("flush upstream frame to guest failed")
			}
		}
	})

	// Guest -> Upstream (stdout) pump.
	go runPump(downErrCh, func() error {
		guestReader := bufio.NewReaderSize(conn, streamBufBytes)
		outWriter := bufio.NewWriterSize(stdout, streamBufBytes)
		buf := make([]byte, streamBufBytes)

		for {
			hdr, err := readFrameHeader(guestReader)
			if err != nil {
				if errors.Is(err, errCleanEOF) {
					downClean.Store(true)
					cancelRun(nil)
					return nil
				}
				if runCtx.Err() != nil {
					return nil
				}
				return fmt.Errorf("guest stream read failed: %w", err)
			}

			nFrames := downFrames.Add(1)
			if nFrames > cfg.maxFrames {
				return errors.New("guest frame limit exceeded")
			}
			if hdr == 0 || hdr > maxPooledControlBytes {
				return errors.New("guest frame length out of bounds")
			}
			touch()

			if err := streamBoundedFrame(outWriter, guestReader, hdr, buf, touch); err != nil {
				return err
			}
			if err := outWriter.Flush(); err != nil {
				return errors.New("flush guest frame to stdout failed")
			}
		}
	})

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
