package confidential

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
)

type pooledGuestState uint8

const (
	pooledStateInit pooledGuestState = iota
	pooledStateWaitingAssign
	pooledStateAttested
	pooledStateChallenged
	pooledStateReady
	pooledStateClosed
)

type PooledGuestConfig struct {
	Issuer        ed25519.PublicKey
	Recipient     PooledRecipient
	TmpDir        string
	VerifyScratch func(string) error
	Now           func() time.Time
	MaxConcurrent int
	// OnBeforeExec is an optional test hook invoked inside a request worker
	// immediately before executing a search or read. Leave nil in production.
	OnBeforeExec func(ctx context.Context, seq uint64, operation, value string)
}

type inFlightRequest struct {
	cancel            context.CancelFunc
	cancelledByClient atomic.Bool
}

type pooledFrameWriter struct {
	mu     sync.Mutex
	out    io.Writer
	closed bool
}

func (w *pooledFrameWriter) writeFrame(payload []byte) error {
	if len(payload) == 0 || len(payload) > MaxV2ReplyFrameBytes {
		return ErrMessageTooLong
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return io.ErrClosedPipe
	}
	if err := writeFramed(w.out, payload); err != nil {
		w.closed = true
		return err
	}
	return nil
}

func (w *pooledFrameWriter) writeFinalAndClose(payload []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil
	}
	w.closed = true
	if len(payload) == 0 || len(payload) > MaxV2ReplyFrameBytes {
		return ErrMessageTooLong
	}
	return writeFramed(w.out, payload)
}

func (w *pooledFrameWriter) close() {
	w.mu.Lock()
	w.closed = true
	w.mu.Unlock()
}

type PooledGuest struct {
	mu            sync.Mutex
	served        atomic.Bool
	state         pooledGuestState
	issuer        ed25519.PublicKey
	recipient     PooledRecipient
	tmpDir        string
	verifyScratch func(string) error
	now           func() time.Time
	maxConcurrent int
	onBeforeExec  func(ctx context.Context, seq uint64, operation, value string)

	recipientKeyHash    [32]byte
	recipientKeyHashHex string
	assignmentChallenge [32]byte
	attestNonce         [32]byte
	binding             SessionBinding
	challengeEnvHash    [32]byte
	keys                PooledSessionKeys
	handshakeNonce      [32]byte
	sessionNonce        [32]byte
	replay              replayWindow
	lastCancelSeq       uint64
	reader              *snapshot.Reader

	cancelMu sync.Mutex
	cancels  map[uint64]*inFlightRequest
}

func NewPooledGuest(cfg PooledGuestConfig) (*PooledGuest, error) {
	if len(cfg.Issuer) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%w: issuer public key length", ErrInvalidInput)
	}
	if cfg.Recipient == nil {
		return nil, fmt.Errorf("%w: pooled recipient required", ErrInvalidInput)
	}
	verifyScratch := cfg.VerifyScratch
	if verifyScratch == nil {
		verifyScratch = VerifyScratch
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	maxConc := cfg.MaxConcurrent
	if maxConc == 0 {
		maxConc = MaxConcurrentRequests
	}
	if maxConc < 1 || maxConc > MaxConcurrentRequests {
		return nil, fmt.Errorf("%w: max concurrent out of range", ErrInvalidInput)
	}

	issuerCopy := make(ed25519.PublicKey, ed25519.PublicKeySize)
	copy(issuerCopy, cfg.Issuer)

	return &PooledGuest{
		state:         pooledStateInit,
		issuer:        issuerCopy,
		recipient:     cfg.Recipient,
		tmpDir:        cfg.TmpDir,
		verifyScratch: verifyScratch,
		now:           nowFn,
		maxConcurrent: maxConc,
		onBeforeExec:  cfg.OnBeforeExec,
		cancels:       make(map[uint64]*inFlightRequest),
	}, nil
}

func (g *PooledGuest) Close() error {
	g.cancelAllInFlight()

	g.mu.Lock()
	reader := g.reader
	recipient := g.recipient
	g.state = pooledStateClosed
	g.reader = nil
	g.recipient = nil
	g.keys.Zero()
	ZeroBytes(g.assignmentChallenge[:])
	ZeroBytes(g.attestNonce[:])
	ZeroBytes(g.handshakeNonce[:])
	ZeroBytes(g.sessionNonce[:])
	g.mu.Unlock()

	var readerErr, recipientErr error
	if reader != nil {
		readerErr = reader.Close()
	}
	if recipient != nil {
		recipientErr = recipient.Close()
	}
	return errors.Join(readerErr, recipientErr)
}

func (g *PooledGuest) registerCancel(seq uint64, entry *inFlightRequest) {
	g.cancelMu.Lock()
	g.cancels[seq] = entry
	g.cancelMu.Unlock()
}

func (g *PooledGuest) unregisterCancel(seq uint64) {
	g.cancelMu.Lock()
	delete(g.cancels, seq)
	g.cancelMu.Unlock()
}

func (g *PooledGuest) cancelInFlight(seq uint64) {
	g.cancelMu.Lock()
	entry := g.cancels[seq]
	g.cancelMu.Unlock()
	if entry != nil {
		entry.cancelledByClient.Store(true)
		entry.cancel()
	}
}

func (g *PooledGuest) cancelAllInFlight() {
	g.cancelMu.Lock()
	entries := make([]*inFlightRequest, 0, len(g.cancels))
	for _, entry := range g.cancels {
		entries = append(entries, entry)
	}
	clear(g.cancels)
	g.cancelMu.Unlock()
	for _, entry := range entries {
		entry.cancel()
	}
}

func (g *PooledGuest) ServeStdio(ctx context.Context, in io.Reader, out io.Writer) error {
	if !g.served.CompareAndSwap(false, true) {
		return fmt.Errorf("%w: pooled guest may only serve one lifetime", ErrInvalidInput)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	sessionCtx, sessionCancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() {
		sessionCancel()
		g.cancelAllInFlight()
		wg.Wait()
		_ = g.Close()
	}()

	writer := &pooledFrameWriter{out: out}
	if err := g.bootAndSendHello(sessionCtx, writer); err != nil {
		writer.close()
		return err
	}

	reader := bufio.NewReaderSize(in, 64<<10)
	sem := make(chan struct{}, g.maxConcurrent)

	for {
		if err := sessionCtx.Err(); err != nil {
			writer.close()
			return err
		}
		frame, eof, err := readBoundedFrame(reader, MaxV2RequestFrameBytes)
		if err != nil {
			writer.close()
			return err
		}
		if eof {
			return nil
		}

		trimmed := bytes.TrimSpace(frame)
		if len(trimmed) == 0 || trimmed[0] != '{' {
			writer.close()
			return ErrMalformedFrame
		}
		var env wireEnvelope
		if err := json.Unmarshal(trimmed, &env); err != nil {
			writer.close()
			return ErrMalformedFrame
		}
		if env.Version != PooledProtocolVersion {
			_ = sendFatalError(writer, env.Op, 0, CodeInvalidRequest)
			return fmt.Errorf("%w: unexpected protocol version %d", ErrMalformedFrame, env.Version)
		}

		g.mu.Lock()
		state := g.state
		g.mu.Unlock()

		switch state {
		case pooledStateWaitingAssign:
			if env.Op != OpAssign {
				_ = sendFatalError(writer, env.Op, 0, CodeInvalidState)
				return fmt.Errorf("%w: expected assign, got %q", ErrAuthFailed, env.Op)
			}
			resp, code, err := g.handleAssign(sessionCtx, frame)
			if err != nil {
				_ = sendFatalError(writer, OpAssign, 0, code)
				return err
			}
			if err := writer.writeFrame(resp); err != nil {
				return err
			}

		case pooledStateAttested:
			if env.Op != OpChallenge {
				_ = sendFatalError(writer, env.Op, 0, CodeInvalidState)
				return fmt.Errorf("%w: expected challenge, got %q", ErrAuthFailed, env.Op)
			}
			resp, code, err := g.handleChallenge(sessionCtx, frame)
			if err != nil {
				_ = sendFatalError(writer, OpChallenge, 0, code)
				return err
			}
			if err := writer.writeFrame(resp); err != nil {
				return err
			}

		case pooledStateChallenged:
			if env.Op != OpOpen {
				_ = sendFatalError(writer, env.Op, 0, CodeInvalidState)
				return fmt.Errorf("%w: expected open, got %q", ErrAuthFailed, env.Op)
			}
			resp, code, err := g.handleOpen(sessionCtx, frame, reader)
			if err != nil {
				if code != "" {
					_ = sendFatalError(writer, OpOpen, 0, code)
				} else {
					writer.close()
				}
				return err
			}
			if err := writer.writeFrame(resp); err != nil {
				return err
			}

		case pooledStateReady:
			switch env.Op {
			case OpRequest:
				if err := g.handleRequest(sessionCtx, sessionCancel, frame, writer, sem, &wg); err != nil {
					return err
				}
			case OpCancel:
				if err := g.handleCancel(frame, writer); err != nil {
					return err
				}
			default:
				code := CodeInvalidState
				if env.Op != OpAssign && env.Op != OpChallenge && env.Op != OpOpen && env.Op != OpHello {
					code = CodeInvalidRequest
				}
				_ = sendFatalError(writer, env.Op, 0, code)
				return fmt.Errorf("%w: unexpected op %q in ready state", ErrAuthFailed, env.Op)
			}

		default:
			_ = sendFatalError(writer, env.Op, 0, CodeInvalidState)
			return ErrAuthFailed
		}
	}
}
