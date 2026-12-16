package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
)

var ErrLineTooLong = errors.New("line exceeds maximum bounded size")

type GuestConfig struct {
	Vault        string   `json:"vault"`
	IssuerHex    string   `json:"issuer_hex"`
	VsockPort    uint32   `json:"vsock_port"`
	HealthPort   uint32   `json:"health_port"`
	TmpfsMiB     int      `json:"tmpfs_mib"`
	MaxLineBytes int      `json:"max_line_bytes"`
	Modules      []string `json:"modules"`
}

func ParseConfig(raw []byte) (GuestConfig, error) {
	var cfg GuestConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return GuestConfig{}, fmt.Errorf("parse guest config: %w", err)
	}
	if cfg.Vault == "" || strings.ContainsAny(cfg.Vault, "/\x00 \t\r\n") {
		return GuestConfig{}, errors.New("guest config: invalid vault id")
	}
	if len(cfg.IssuerHex) < 2 || len(cfg.IssuerHex)%2 != 0 {
		return GuestConfig{}, errors.New("guest config: invalid issuer_hex length")
	}
	for i := 0; i < len(cfg.IssuerHex); i++ {
		c := cfg.IssuerHex[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return GuestConfig{}, errors.New("guest config: issuer_hex must be lowercase hex")
		}
	}
	if cfg.VsockPort == 0 || cfg.HealthPort == 0 || cfg.VsockPort == cfg.HealthPort {
		return GuestConfig{}, errors.New("guest config: invalid vsock or health port")
	}
	if cfg.TmpfsMiB <= 0 {
		return GuestConfig{}, errors.New("guest config: tmpfs_mib must be positive")
	}
	if cfg.MaxLineBytes <= 0 {
		return GuestConfig{}, errors.New("guest config: max_line_bytes must be positive")
	}
	return cfg, nil
}

func VerifyNoSwap(procSwaps []byte) error {
	lines := strings.Split(strings.TrimSpace(string(procSwaps)), "\n")
	if len(lines) <= 1 {
		return nil
	}
	for _, line := range lines[1:] {
		if strings.TrimSpace(line) != "" {
			return errors.New("swap device detected in /proc/swaps")
		}
	}
	return nil
}

func BoundedLineCopy(dst io.Writer, src io.Reader, maxLineBytes int) error {
	if maxLineBytes <= 0 {
		return errors.New("maxLineBytes must be positive")
	}
	buf := make([]byte, 64*1024)
	lineBytes := 0
	for {
		n, readErr := src.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			pos := 0
			for pos < len(chunk) {
				nl := bytes.IndexByte(chunk[pos:], '\n')
				if nl < 0 {
					rem := len(chunk) - pos
					if lineBytes+rem > maxLineBytes {
						return ErrLineTooLong
					}
					lineBytes += rem
					break
				}
				segmentLen := nl + 1
				if lineBytes+segmentLen > maxLineBytes {
					return ErrLineTooLong
				}
				lineBytes = 0
				pos += segmentLen
			}
			if _, writeErr := dst.Write(chunk); writeErr != nil {
				return writeErr
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return readErr
		}
	}
}

func readBoundedLine(r *bufio.Reader, maxLineBytes int) ([]byte, error) {
	var out []byte
	for {
		frag, err := r.ReadSlice('\n')
		if len(out)+len(frag) > maxLineBytes {
			return nil, ErrLineTooLong
		}
		out = append(out, frag...)
		if err == nil {
			return out, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		return nil, err
	}
}

type GuestSession struct {
	cmd          *exec.Cmd
	stdin        io.WriteCloser
	stdinMu      sync.Mutex
	outCh        chan []byte
	outErr       atomic.Pointer[error]
	alive        atomic.Bool
	done         chan struct{}
	maxLineBytes int
}

func StartGuestSession(binary string, cfg GuestConfig, extraEnv []string) (*GuestSession, error) {
	cmd := exec.Command(binary, "--vault", cfg.Vault, "--issuer", cfg.IssuerHex)
	env := []string{
		"PATH=/",
		"HOME=/tmp",
		"TMPDIR=/tmp",
		"SQLITE_TMPDIR=/tmp",
		"SSL_CERT_FILE=/etc/ssl/certs/ca-certificates.crt",
	}
	env = append(env, extraEnv...)
	cmd.Env = env
	cmd.Stderr = io.Discard

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("cloudguest stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("cloudguest stdout pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("start %s: %w", binary, err)
	}

	s := &GuestSession{
		cmd:          cmd,
		stdin:        stdin,
		outCh:        make(chan []byte, 32),
		done:         make(chan struct{}),
		maxLineBytes: cfg.MaxLineBytes,
	}
	s.alive.Store(true)

	go s.pumpStdout(stdout)
	go s.waitExit()
	return s, nil
}

func (s *GuestSession) pumpStdout(stdout io.Reader) {
	defer close(s.outCh)
	reader := bufio.NewReaderSize(stdout, 64*1024)
	for {
		line, err := readBoundedLine(reader, s.maxLineBytes)
		if err != nil {
			if !errors.Is(err, io.EOF) {
				errCopy := err
				s.outErr.Store(&errCopy)
			}
			return
		}
		s.outCh <- line
	}
}

func (s *GuestSession) waitExit() {
	_ = s.cmd.Wait()
	s.alive.Store(false)
	close(s.done)
}

func (s *GuestSession) Alive() bool {
	return s.alive.Load()
}

func (s *GuestSession) Done() <-chan struct{} {
	return s.done
}

func (s *GuestSession) PID() int {
	if s.cmd == nil || s.cmd.Process == nil {
		return 0
	}
	return s.cmd.Process.Pid
}

func (s *GuestSession) Close() error {
	s.stdinMu.Lock()
	_ = s.stdin.Close()
	s.stdinMu.Unlock()
	if s.cmd != nil && s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
	}
	<-s.done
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
