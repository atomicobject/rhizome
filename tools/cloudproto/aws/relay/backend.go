package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

type frameBackend interface {
	Exchange(ctx context.Context, writeReq func(io.Writer) error) ([]byte, error)
	Close() error
}

type childBackendConfig struct {
	guestBin     string
	vault        vaultID
	issuer       issuerHex
	tmpDir       string
	mmapCapBytes int64
}

type childBackend struct {
	mu       sync.Mutex
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	stdout   *bufio.Reader
	waitCh   chan error
	exitedCh chan struct{}
	closed   bool
}

func startChildBackend(cfg childBackendConfig) (*childBackend, error) {
	if cfg.guestBin == "" {
		return nil, errors.New("guest binary path is required")
	}
	if cfg.tmpDir == "" {
		return nil, errors.New("tmp directory path is required")
	}
	info, err := os.Stat(cfg.tmpDir)
	if err != nil || !info.IsDir() {
		return nil, errors.New("tmp directory does not exist")
	}
	if cfg.mmapCapBytes < 0 || cfg.mmapCapBytes > maxMmapCapBytes {
		return nil, errors.New("mmap cap out of bounds")
	}

	cmd := exec.Command(cfg.guestBin, "--vault", string(cfg.vault), "--issuer", string(cfg.issuer))
	cmd.Dir = cfg.tmpDir
	cmd.Env = []string{
		"TMPDIR=" + cfg.tmpDir,
		"SQLITE_TMPDIR=" + cfg.tmpDir,
		"RHIZOME_SQLITE_MMAP_SIZE=" + strconv.FormatInt(cfg.mmapCapBytes, 10),
	}
	cmd.Stderr = io.Discard

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, errors.New("create guest stdin pipe failed")
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, errors.New("create guest stdout pipe failed")
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdoutPipe.Close()
		return nil, errors.New("start guest process failed")
	}

	waitCh := make(chan error, 1)
	exitedCh := make(chan struct{})
	go func() {
		waitCh <- cmd.Wait()
		close(exitedCh)
	}()

	return &childBackend{
		cmd:      cmd,
		stdin:    stdin,
		stdout:   bufio.NewReaderSize(stdoutPipe, streamBufBytes),
		waitCh:   waitCh,
		exitedCh: exitedCh,
	}, nil
}

func (b *childBackend) Exited() <-chan struct{} {
	return b.exitedCh
}

func watchCancel(ctx context.Context, onCancel func()) func() {
	var active atomic.Bool
	active.Store(true)
	done := make(chan struct{})
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		select {
		case <-ctx.Done():
			if active.Swap(false) {
				onCancel()
			}
		case <-done:
		}
	}()
	return func() {
		active.Store(false)
		close(done)
		<-watchDone
	}
}

func (b *childBackend) Exchange(ctx context.Context, writeReq func(io.Writer) error) ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, errors.New("guest backend is closed")
	}

	stop := watchCancel(ctx, b.forceKill)
	defer stop()

	bw := bufio.NewWriterSize(b.stdin, streamBufBytes)
	if err := writeReq(bw); err != nil {
		b.closeLocked()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	if err := bw.Flush(); err != nil {
		b.closeLocked()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("flush request to guest failed")
	}

	line, err := readBoundedJSONLine(b.stdout, maxReplyFrameBytes)
	if err != nil {
		b.closeLocked()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	return line, nil
}

func (b *childBackend) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.closeLocked()
}

func (b *childBackend) forceKill() {
	if b.cmd != nil && b.cmd.Process != nil {
		_ = b.cmd.Process.Kill()
	}
}

func (b *childBackend) closeLocked() error {
	if b.closed {
		return nil
	}
	b.closed = true
	_ = b.stdin.Close()

	select {
	case <-b.waitCh:
		return nil
	case <-time.After(500 * time.Millisecond):
		b.forceKill()
		select {
		case <-b.waitCh:
		case <-time.After(2 * time.Second):
		}
		return nil
	}
}

type socketBackend struct {
	mu     sync.Mutex
	conn   net.Conn
	reader *bufio.Reader
	closed bool
}

func dialSocketBackend(ctx context.Context, path string) (*socketBackend, error) {
	if path == "" {
		return nil, errors.New("socket path is required")
	}

	conn, err := dialUnixRetry(ctx, path)
	if err != nil {
		return nil, err
	}
	return &socketBackend{
		conn:   conn,
		reader: bufio.NewReaderSize(conn, streamBufBytes),
	}, nil
}

func dialUnixRetry(ctx context.Context, path string) (net.Conn, error) {
	var dialer net.Dialer
	backoff := 20 * time.Millisecond
	for {
		conn, err := dialer.DialContext(ctx, "unix", path)
		if err == nil {
			return conn, nil
		}
		if ctx.Err() != nil {
			return nil, fmt.Errorf("connect unix socket failed: %w", ctx.Err())
		}
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, fmt.Errorf("connect unix socket failed: %w", ctx.Err())
		case <-timer.C:
		}
		if backoff < 250*time.Millisecond {
			backoff *= 2
			if backoff > 250*time.Millisecond {
				backoff = 250 * time.Millisecond
			}
		}
	}
}

func (s *socketBackend) Exchange(ctx context.Context, writeReq func(io.Writer) error) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errors.New("socket backend is closed")
	}

	if deadline, ok := ctx.Deadline(); ok {
		_ = s.conn.SetDeadline(deadline)
	} else {
		_ = s.conn.SetDeadline(time.Time{})
	}
	stop := watchCancel(ctx, func() { _ = s.conn.SetDeadline(time.Now()) })
	defer func() {
		stop()
		if !s.closed {
			_ = s.conn.SetDeadline(time.Time{})
		}
	}()

	bw := bufio.NewWriterSize(s.conn, streamBufBytes)
	if err := writeReq(bw); err != nil {
		_ = s.closeLocked()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	if err := bw.Flush(); err != nil {
		_ = s.closeLocked()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("flush request to socket failed")
	}

	line, err := readBoundedJSONLine(s.reader, maxReplyFrameBytes)
	if err != nil {
		_ = s.closeLocked()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	return line, nil
}

func (s *socketBackend) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closeLocked()
}

func (s *socketBackend) closeLocked() error {
	if s.closed {
		return nil
	}
	s.closed = true
	return s.conn.Close()
}

func readBoundedJSONLine(r *bufio.Reader, maxBytes int) ([]byte, error) {
	var buf bytes.Buffer
	for {
		chunk, err := r.ReadSlice('\n')
		if len(chunk) > 0 {
			if buf.Len()+len(chunk) > maxBytes+1 {
				return nil, errors.New("backend reply line exceeds size limit")
			}
			_, _ = buf.Write(chunk)
		}
		if err == nil {
			break
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			if buf.Len() > maxBytes {
				return nil, errors.New("backend reply line exceeds size limit")
			}
			continue
		}
		if errors.Is(err, io.EOF) {
			return nil, errors.New("backend closed before completing reply line")
		}
		return nil, errors.New("read backend reply line failed")
	}

	line := bytes.TrimRight(buf.Bytes(), "\r\n")
	return validateJSONObjectLine(line, maxBytes)
}
