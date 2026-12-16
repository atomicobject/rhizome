package decision

import (
	"context"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

type Client struct {
	launcher    helperLauncher
	hostWorkDir string

	slot      chan struct{}
	closed    chan struct{}
	closeDone chan struct{}
	closeOnce sync.Once
	closeErr  error

	procMu  sync.Mutex
	closing bool
	proc    *helperProcess

	restarts atomic.Int64
}

func Start(ctx context.Context, image string) (*Client, error) {
	if ctx == nil || !validImageRef(image) {
		return nil, ErrInvalidInput
	}
	return startWithLauncher(ctx, dockerLauncher{image: image})
}

func startWithLauncher(ctx context.Context, launcher helperLauncher) (*Client, error) {
	if ctx == nil {
		return nil, ErrInvalidInput
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	hostWorkDir, err := os.MkdirTemp("", "cloudproto-auth-wd-*")
	if err != nil {
		return nil, fmt.Errorf("create helper workdir: %w", err)
	}
	if err := os.Chmod(hostWorkDir, 0o700); err != nil {
		_ = os.RemoveAll(hostWorkDir)
		return nil, fmt.Errorf("chmod helper workdir: %w", err)
	}

	c := &Client{
		launcher:    launcher,
		hostWorkDir: hostWorkDir,
		slot:        make(chan struct{}, 1),
		closed:      make(chan struct{}),
		closeDone:   make(chan struct{}),
	}

	if _, err := c.launchAndVerify(ctx); err != nil {
		_ = os.RemoveAll(hostWorkDir)
		return nil, err
	}
	return c, nil
}

func (c *Client) Close() error {
	if c == nil {
		return nil
	}
	c.closeOnce.Do(func() {
		close(c.closed)

		c.procMu.Lock()
		c.closing = true
		proc := c.proc
		c.procMu.Unlock()
		if proc != nil {
			proc.terminate()
		}

		c.slot <- struct{}{}
		c.procMu.Lock()
		proc = c.proc
		c.proc = nil
		c.procMu.Unlock()
		if proc != nil {
			proc.reap()
		}
		if c.hostWorkDir != "" {
			c.closeErr = os.RemoveAll(c.hostWorkDir)
		}
		<-c.slot
		close(c.closeDone)
	})
	<-c.closeDone
	return c.closeErr
}

func (c *Client) Restarts() int64 {
	if c == nil {
		return 0
	}
	return c.restarts.Load()
}

func (c *Client) Health(ctx context.Context) error {
	if c == nil {
		return ErrClosed
	}
	if ctx == nil {
		return ErrInvalidInput
	}
	if _, err := c.acquireSlot(ctx); err != nil {
		return err
	}
	defer func() { <-c.slot }()

	proc := c.currentProc()
	if proc == nil {
		return ErrHelperExited
	}
	if err := c.probeHealth(ctx, proc); err != nil {
		c.discardAndReap(proc)
		return err
	}
	return nil
}

func (c *Client) Decide(ctx context.Context, subject, vault, operation string) (allowed bool, queue, roundTrip time.Duration, err error) {
	if c == nil {
		return false, 0, 0, ErrClosed
	}
	if ctx == nil || !validToken(subject) || !validToken(vault) || !validToken(operation) {
		return false, 0, 0, ErrInvalidInput
	}

	queue, err = c.acquireSlot(ctx)
	if err != nil {
		return false, queue, 0, err
	}
	defer func() { <-c.slot }()

	proc, err := c.ensureLiveHelper(ctx)
	if err != nil {
		return false, queue, 0, err
	}

	reqID, err := newRequestID()
	if err != nil {
		return false, queue, 0, err
	}
	req := wireRequest{
		Kind:      kindDecide,
		ID:        reqID,
		Subject:   subject,
		Vault:     vault,
		Operation: operation,
	}
	payload, err := encodeRequest(req)
	if err != nil {
		return false, queue, 0, err
	}

	rtStart := time.Now()
	line, err := c.exchangeLine(ctx, proc, payload)
	roundTrip = time.Since(rtStart)
	if err != nil {
		c.discardAndReap(proc)
		return false, queue, roundTrip, err
	}
	if proc.stdout.Buffered() > 0 {
		c.discardAndReap(proc)
		return false, queue, roundTrip, fmt.Errorf("%w: unsolicited trailing output", ErrProtocol)
	}

	allowed, err = decodeDecideResponse(line, req)
	if err != nil {
		c.discardAndReap(proc)
		return false, queue, roundTrip, err
	}
	return allowed, queue, roundTrip, nil
}

func (c *Client) acquireSlot(ctx context.Context) (time.Duration, error) {
	if c.isClosed() {
		return 0, ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	queueStart := time.Now()
	select {
	case <-c.closed:
		return time.Since(queueStart), ErrClosed
	case <-ctx.Done():
		return time.Since(queueStart), ctx.Err()
	case c.slot <- struct{}{}:
		queue := time.Since(queueStart)
		if c.isClosed() {
			<-c.slot
			return queue, ErrClosed
		}
		if err := ctx.Err(); err != nil {
			<-c.slot
			return queue, err
		}
		return queue, nil
	}
}

func (c *Client) ensureLiveHelper(ctx context.Context) (*helperProcess, error) {
	if proc := c.currentProc(); proc != nil {
		return proc, nil
	}

	c.restarts.Add(1)
	proc, err := c.launchAndVerify(ctx)
	if err != nil {
		return nil, err
	}
	return proc, nil
}

func (c *Client) launchAndVerify(ctx context.Context) (*helperProcess, error) {
	if c.isClosed() {
		return nil, ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	proc, err := c.launcher.launch(c.hostWorkDir)
	if err != nil {
		return nil, err
	}

	c.procMu.Lock()
	if c.closing {
		c.procMu.Unlock()
		proc.reap()
		return nil, ErrClosed
	}
	c.proc = proc
	c.procMu.Unlock()

	if err := c.probeHealth(ctx, proc); err != nil {
		c.discardAndReap(proc)
		if msg := proc.stderrSummary(); msg != "" && ctx.Err() == nil && !c.isClosed() {
			return nil, fmt.Errorf("%w: %s", err, msg)
		}
		return nil, err
	}
	return proc, nil
}

func (c *Client) probeHealth(ctx context.Context, proc *helperProcess) error {
	reqID, err := newRequestID()
	if err != nil {
		return err
	}
	payload, err := encodeRequest(wireRequest{
		Kind: kindHealth,
		ID:   reqID,
	})
	if err != nil {
		return err
	}

	line, err := c.exchangeLine(ctx, proc, payload)
	if err != nil {
		return err
	}
	if proc.stdout.Buffered() > 0 {
		return fmt.Errorf("%w: unsolicited trailing output on health check", ErrProtocol)
	}
	return decodeHealthResponse(line, reqID)
}

func (c *Client) exchangeLine(ctx context.Context, proc *helperProcess, payload []byte) ([]byte, error) {
	done := make(chan struct{})
	watcherDone := make(chan struct{})
	var canceled atomic.Bool
	var closedByClient atomic.Bool

	go func() {
		defer close(watcherDone)
		select {
		case <-done:
		case <-c.closed:
			closedByClient.Store(true)
			proc.terminate()
		case <-ctx.Done():
			canceled.Store(true)
			proc.terminate()
		}
	}()

	_, writeErr := proc.stdin.Write(payload)
	var line []byte
	var readErr error
	if writeErr == nil {
		line, readErr = readBoundedLine(proc.stdout)
	}

	close(done)
	<-watcherDone

	if closedByClient.Load() || c.isClosed() {
		return nil, ErrClosed
	}
	if canceled.Load() {
		return nil, ctx.Err()
	}
	if writeErr != nil {
		return nil, fmt.Errorf("%w: write request: %v", ErrHelperExited, writeErr)
	}
	if readErr != nil {
		return nil, readErr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return line, nil
}

func (c *Client) currentProc() *helperProcess {
	c.procMu.Lock()
	defer c.procMu.Unlock()
	return c.proc
}

func (c *Client) discardAndReap(proc *helperProcess) {
	c.procMu.Lock()
	if c.proc == proc {
		c.proc = nil
	}
	c.procMu.Unlock()
	if proc != nil {
		proc.reap()
	}
}

func (c *Client) isClosed() bool {
	select {
	case <-c.closed:
		return true
	default:
		return false
	}
}

func (c *Client) containerName() string {
	proc := c.currentProc()
	if proc == nil {
		return ""
	}
	return proc.containerName
}
