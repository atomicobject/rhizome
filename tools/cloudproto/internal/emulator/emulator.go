package emulator

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

const MaxCiphertextBytes = 128 << 20

var (
	ErrNotFound = errors.New("emulator: object not found")
	ErrClosed   = errors.New("emulator: closed")
)

type Emulator struct {
	container  *containerHandle
	helperPath string
	initCfg    helperInitConfig

	inflight chan struct{}
	closedCh chan struct{}

	helperMu sync.Mutex
	closed   bool
	helper   *helperSession

	closeOnce sync.Once
	closeErr  error

	puts atomic.Int64
	gets atomic.Int64
}

type startOptions struct {
	pickPort         func() (uint16, error)
	maxPortAttempts  int
	readinessTimeout time.Duration
}

func Start(ctx context.Context, helperPath string) (*Emulator, error) {
	return startWithOptions(ctx, helperPath, startOptions{})
}

func startWithOptions(ctx context.Context, helperPath string, opts startOptions) (*Emulator, error) {
	if ctx == nil {
		return nil, errors.New("emulator: context must not be nil")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validateHelperPath(helperPath); err != nil {
		return nil, err
	}

	spec, err := hostArchSpec()
	if err != nil {
		return nil, err
	}
	imageTag, err := ensureImage(ctx, spec)
	if err != nil {
		return nil, err
	}

	pickPort := opts.pickPort
	if pickPort == nil {
		pickPort = pickLoopbackPort
	}
	maxAttempts := opts.maxPortAttempts
	if maxAttempts <= 0 {
		maxAttempts = defaultMaxPortAttempts
	}
	readinessLimit := opts.readinessTimeout
	if readinessLimit <= 0 {
		readinessLimit = defaultReadinessLimit
	}

	var handle *containerHandle
	var artifacts emulatorArtifacts
	var lastErr error

	for attempt := 0; attempt < maxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		port, err := pickPort()
		if err != nil {
			return nil, err
		}
		handle, artifacts, err = launchContainerAttempt(ctx, imageTag, port, readinessLimit)
		if err == nil {
			break
		}
		var conflict *portConflictError
		if errors.As(err, &conflict) {
			lastErr = err
			continue
		}
		return nil, err
	}
	if handle == nil {
		return nil, fmt.Errorf("emulator: failed to bind loopback port after %d attempts: %w", maxAttempts, lastErr)
	}

	bucketSuffix, err := randomHex(8)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("emulator: generate bucket name: %w", err), handle.stop())
	}

	initCfg := helperInitConfig{
		endpoint:        artifacts.endpoint,
		region:          emulatorRegion,
		bucket:          "rhizome-proto-" + bucketSuffix,
		accessKeyID:     artifacts.accessKeyID,
		secretAccessKey: artifacts.secretAccessKey,
		caPEM:           artifacts.caPEM,
	}

	sess, err := startHelperSession(ctx, helperPath, initCfg, true)
	if err != nil {
		initCfg.clearSecrets()
		return nil, errors.Join(err, handle.stop())
	}

	return &Emulator{
		container:  handle,
		helperPath: helperPath,
		initCfg:    initCfg,
		inflight:   make(chan struct{}, 1),
		closedCh:   make(chan struct{}),
		helper:     sess,
	}, nil
}

func validateHelperPath(helperPath string) error {
	if helperPath == "" {
		return errors.New("emulator: helper path must not be empty")
	}
	info, err := os.Stat(helperPath)
	if err != nil {
		return fmt.Errorf("emulator: stat helper binary: %w", err)
	}
	if info.IsDir() || !info.Mode().IsRegular() {
		return errors.New("emulator: helper path must be a regular executable file")
	}
	if info.Mode().Perm()&0o111 == 0 {
		return errors.New("emulator: helper binary is not executable")
	}
	return nil
}

func (e *Emulator) Put(ctx context.Context, key string, ciphertext []byte) error {
	if ctx == nil {
		return errors.New("emulator: context must not be nil")
	}
	if err := validateObjectKey(key); err != nil {
		return err
	}
	if err := validateCiphertext(ciphertext); err != nil {
		return err
	}
	_, err := e.doOp(ctx, requestMeta{Op: "put", Key: key}, ciphertext)
	return err
}

func (e *Emulator) Get(ctx context.Context, key string) ([]byte, error) {
	if ctx == nil {
		return nil, errors.New("emulator: context must not be nil")
	}
	if err := validateObjectKey(key); err != nil {
		return nil, err
	}
	return e.doOp(ctx, requestMeta{Op: "get", Key: key}, nil)
}

func (e *Emulator) Counts() (puts, gets int64) {
	return e.puts.Load(), e.gets.Load()
}

func (e *Emulator) Close() error {
	e.closeOnce.Do(func() {
		e.helperMu.Lock()
		e.closed = true
		close(e.closedCh)
		h := e.helper
		e.helper = nil
		e.helperMu.Unlock()

		var errs []error
		idle := false
		select {
		case e.inflight <- struct{}{}:
			idle = true
		default:
		}

		if h != nil {
			var err error
			if idle {
				err = h.close()
			} else {
				err = h.abort()
			}
			if err != nil {
				errs = append(errs, err)
			}
		}

		if idle {
			<-e.inflight
		} else {
			// Wait for any in-flight Put or Get to release the slot after abort unblocks its pipe I/O.
			e.inflight <- struct{}{}
			<-e.inflight
		}

		e.helperMu.Lock()
		leftover := e.helper
		e.helper = nil
		e.helperMu.Unlock()
		if leftover != nil {
			if err := leftover.abort(); err != nil {
				errs = append(errs, err)
			}
		}

		e.initCfg.clearSecrets()
		if e.container != nil {
			if err := e.container.stop(); err != nil {
				errs = append(errs, err)
			}
		}
		e.closeErr = errors.Join(errs...)
	})
	return e.closeErr
}

func (e *Emulator) doOp(ctx context.Context, meta requestMeta, payload []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	select {
	case <-e.closedCh:
		return nil, ErrClosed
	default:
	}

	select {
	case e.inflight <- struct{}{}:
		defer func() { <-e.inflight }()
	case <-e.closedCh:
		return nil, ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	opCtx, cancel := e.bindCloseContext(ctx)
	defer cancel()

	sess, err := e.ensureHelper(opCtx)
	if err != nil {
		return nil, err
	}

	resp, respPayload, err := sess.call(opCtx, meta, payload)
	if err != nil {
		e.discardHelper(sess)
		if e.isClosed() {
			return nil, ErrClosed
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}

	e.puts.Add(resp.ReqPuts)
	e.gets.Add(resp.ReqGets)

	if !resp.OK {
		return nil, mapHelperError(resp, e.initCfg.accessKeyID, e.initCfg.secretAccessKey)
	}
	return respPayload, nil
}

func (e *Emulator) bindCloseContext(parent context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(parent)
	go func() {
		select {
		case <-e.closedCh:
			cancel()
		case <-ctx.Done():
		}
	}()
	return ctx, cancel
}

func (e *Emulator) isClosed() bool {
	select {
	case <-e.closedCh:
		return true
	default:
		return false
	}
}

func (e *Emulator) ensureHelper(ctx context.Context) (*helperSession, error) {
	e.helperMu.Lock()
	if e.closed {
		e.helperMu.Unlock()
		return nil, ErrClosed
	}
	if e.helper != nil {
		h := e.helper
		e.helperMu.Unlock()
		return h, nil
	}
	cfg := e.initCfg
	e.helperMu.Unlock()

	h, err := startHelperSession(ctx, e.helperPath, cfg, false)
	if err != nil {
		if e.isClosed() {
			return nil, ErrClosed
		}
		return nil, err
	}

	e.helperMu.Lock()
	if e.closed {
		e.helperMu.Unlock()
		_ = h.abort()
		return nil, ErrClosed
	}
	e.helper = h
	e.helperMu.Unlock()
	return h, nil
}

func (e *Emulator) discardHelper(sess *helperSession) {
	e.helperMu.Lock()
	if e.helper == sess {
		e.helper = nil
	}
	e.helperMu.Unlock()
	_ = sess.abort()
}

func mapHelperError(resp responseMeta, secrets ...string) error {
	msg := scrubSecrets(resp.Error, secrets...)
	switch resp.Code {
	case "not_found":
		return fmt.Errorf("%w: %s", ErrNotFound, msg)
	default:
		return fmt.Errorf("emulator: %s: %s", resp.Code, msg)
	}
}
