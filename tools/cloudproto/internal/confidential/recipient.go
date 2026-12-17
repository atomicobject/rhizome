package confidential

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"sync"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
)

const maxRecipientLineBytes = 256 << 10

var (
	ErrRecipientClosed   = errors.New("confidential: recipient helper closed")
	ErrRecipientProtocol = errors.New("confidential: recipient helper protocol error")
)

type Recipient interface {
	Attest(ctx context.Context, nonce [32]byte) (document []byte, publicKey []byte, err error)
	Unwrap(ctx context.Context, envelope []byte) ([32]byte, error)
	Close() error
}

type PooledRecipient interface {
	Recipient
	Prepare(ctx context.Context) (publicKey []byte, err error)
	Bind(ctx context.Context, run, vault string) error
}

type recipientPrepareRequest struct {
	Op string `json:"op"`
}

type recipientPrepareResponse struct {
	OK        bool   `json:"ok"`
	PublicKey string `json:"public_key,omitempty"`
	Error     string `json:"error,omitempty"`
}

type recipientBindRequest struct {
	Op    string `json:"op"`
	Run   string `json:"run"`
	Vault string `json:"vault"`
}

type recipientBindResponse struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

type recipientAttestRequest struct {
	Nonce string `json:"nonce"`
}

type recipientAttestResponse struct {
	Document  string `json:"document"`
	PublicKey string `json:"public_key"`
	Error     string `json:"error,omitempty"`
}

type recipientUnwrapRequest struct {
	Envelope string `json:"envelope"`
}

type recipientUnwrapResponse struct {
	Secret string `json:"secret"`
	Error  string `json:"error,omitempty"`
}

type ProcessRecipient struct {
	mu     sync.Mutex
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *bufio.Reader
	waitCh chan error
	closed bool
}

func StartProcessRecipient(binaryPath string) (*ProcessRecipient, error) {
	return startProcessRecipient(binaryPath)
}

func StartPooledProcessRecipient(binaryPath string) (*ProcessRecipient, error) {
	return startProcessRecipient(binaryPath, "--pooled")
}

func startProcessRecipient(binaryPath string, args ...string) (*ProcessRecipient, error) {
	if binaryPath == "" || !filepath.IsAbs(binaryPath) {
		return nil, fmt.Errorf("%w: recipient path must be absolute", readerwire.ErrInvalidInput)
	}
	cmd := exec.Command(binaryPath, args...)
	cmd.Env = []string{}
	cmd.Stderr = io.Discard

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("confidential: recipient stdin pipe: %w", err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("confidential: recipient stdout pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdoutPipe.Close()
		return nil, fmt.Errorf("confidential: start recipient helper: %w", err)
	}

	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
	}()

	return &ProcessRecipient{
		cmd:    cmd,
		stdin:  stdin,
		stdout: bufio.NewReaderSize(stdoutPipe, 64<<10),
		waitCh: waitCh,
	}, nil
}

func (r *ProcessRecipient) Prepare(ctx context.Context) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, ErrRecipientClosed
	}

	payload, err := json.Marshal(recipientPrepareRequest{Op: "prepare"})
	if err != nil {
		return nil, err
	}

	line, err := r.roundTripLocked(ctx, payload)
	if err != nil {
		return nil, err
	}

	var resp recipientPrepareResponse
	if err := decodeStrictJSON(line, &resp); err != nil {
		r.terminateLocked()
		return nil, ErrRecipientProtocol
	}
	if resp.Error != "" || !resp.OK {
		r.terminateLocked()
		return nil, ErrRecipientProtocol
	}

	pubKey, err := readerwire.DecodeBase64Strict(resp.PublicKey, readerwire.MaxPublicKeyBytes)
	if err != nil {
		r.terminateLocked()
		return nil, ErrRecipientProtocol
	}
	if err := readerwire.ValidateRSAPublicKeySPKI(pubKey); err != nil {
		r.terminateLocked()
		return nil, ErrRecipientProtocol
	}
	return pubKey, nil
}

func (r *ProcessRecipient) Bind(ctx context.Context, run, vault string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := readerwire.ValidateLabel(run); err != nil {
		return err
	}
	if err := readerwire.ValidateLabel(vault); err != nil {
		return err
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return ErrRecipientClosed
	}

	payload, err := json.Marshal(recipientBindRequest{
		Op:    "bind",
		Run:   run,
		Vault: vault,
	})
	if err != nil {
		return err
	}

	line, err := r.roundTripLocked(ctx, payload)
	if err != nil {
		return err
	}

	var resp recipientBindResponse
	if err := decodeStrictJSON(line, &resp); err != nil {
		r.terminateLocked()
		return ErrRecipientProtocol
	}
	if resp.Error != "" || !resp.OK {
		r.terminateLocked()
		return ErrRecipientProtocol
	}
	return nil
}

func (r *ProcessRecipient) Attest(ctx context.Context, nonce [32]byte) ([]byte, []byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, nil, ErrRecipientClosed
	}

	payload, err := json.Marshal(recipientAttestRequest{
		Nonce: base64.StdEncoding.EncodeToString(nonce[:]),
	})
	if err != nil {
		return nil, nil, err
	}

	line, err := r.roundTripLocked(ctx, payload)
	if err != nil {
		return nil, nil, err
	}

	var resp recipientAttestResponse
	if err := decodeStrictJSON(line, &resp); err != nil {
		r.terminateLocked()
		return nil, nil, ErrRecipientProtocol
	}
	if resp.Error != "" {
		return nil, nil, ErrRecipientProtocol
	}

	doc, err := readerwire.DecodeBase64Strict(resp.Document, readerwire.MaxDocumentBytes)
	if err != nil {
		r.terminateLocked()
		return nil, nil, ErrRecipientProtocol
	}
	pubKey, err := readerwire.DecodeBase64Strict(resp.PublicKey, readerwire.MaxPublicKeyBytes)
	if err != nil {
		r.terminateLocked()
		return nil, nil, ErrRecipientProtocol
	}
	if err := readerwire.ValidateRSAPublicKeySPKI(pubKey); err != nil {
		r.terminateLocked()
		return nil, nil, ErrRecipientProtocol
	}
	return doc, pubKey, nil
}

func (r *ProcessRecipient) Unwrap(ctx context.Context, envelope []byte) ([32]byte, error) {
	var zero [32]byte
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return zero, err
	}
	if len(envelope) == 0 || len(envelope) > readerwire.MaxEnvelopeBytes {
		return zero, readerwire.ErrInvalidInput
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return zero, ErrRecipientClosed
	}

	payload, err := json.Marshal(recipientUnwrapRequest{
		Envelope: base64.StdEncoding.EncodeToString(envelope),
	})
	if err != nil {
		return zero, err
	}

	line, err := r.roundTripLocked(ctx, payload)
	if err != nil {
		return zero, err
	}
	defer readerwire.ZeroBytes(line)

	var resp recipientUnwrapResponse
	if err := decodeStrictJSON(line, &resp); err != nil {
		r.terminateLocked()
		return zero, ErrRecipientProtocol
	}
	if resp.Error != "" {
		return zero, ErrRecipientProtocol
	}

	secretRaw, err := readerwire.DecodeBase64Exact(resp.Secret, 32)
	if err != nil {
		r.terminateLocked()
		return zero, ErrRecipientProtocol
	}
	var secret [32]byte
	copy(secret[:], secretRaw)
	readerwire.ZeroBytes(secretRaw)
	return secret, nil
}

func (r *ProcessRecipient) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil
	}
	r.closed = true
	if r.stdin != nil {
		_ = r.stdin.Close()
	}
	if r.cmd != nil && r.cmd.Process != nil {
		_ = r.cmd.Process.Kill()
	}
	if r.waitCh != nil {
		<-r.waitCh
		r.waitCh = nil
	}
	return nil
}

func (r *ProcessRecipient) terminateLocked() {
	if r.closed {
		return
	}
	r.closed = true
	if r.stdin != nil {
		_ = r.stdin.Close()
	}
	if r.cmd != nil && r.cmd.Process != nil {
		_ = r.cmd.Process.Kill()
	}
	if r.waitCh != nil {
		<-r.waitCh
		r.waitCh = nil
	}
}

func (r *ProcessRecipient) roundTripLocked(ctx context.Context, payload []byte) ([]byte, error) {
	frame := append(payload, '\n')
	if len(frame) > maxRecipientLineBytes {
		return nil, readerwire.ErrMessageTooLong
	}

	type readResult struct {
		line []byte
		eof  bool
		err  error
	}
	done := make(chan readResult, 1)

	proc := r.cmd.Process
	stopCancel := context.AfterFunc(ctx, func() {
		if proc != nil {
			_ = proc.Kill()
		}
	})
	defer stopCancel()

	if err := writeAll(r.stdin, frame); err != nil {
		r.terminateLocked()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrRecipientProtocol
	}

	go func() {
		line, eof, err := readBoundedLine(r.stdout, maxRecipientLineBytes)
		done <- readResult{line: line, eof: eof, err: err}
	}()

	res := <-done
	if ctx.Err() != nil {
		r.terminateLocked()
		return nil, ctx.Err()
	}
	if res.err != nil || res.eof {
		r.terminateLocked()
		return nil, ErrRecipientProtocol
	}
	return res.line, nil
}
