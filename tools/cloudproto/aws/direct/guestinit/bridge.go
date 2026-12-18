package main

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
)

const (
	DefaultPooledMaxInFrameBytes  = 128 * 1024 * 1024
	DefaultPooledMaxOutFrameBytes = 10 * 1024 * 1024
	pooledIssuerHexLen            = 64
	p256UncompressedHexLen        = 130
	frameCopyBufBytes             = 64 * 1024
)

var (
	ErrLineTooLong      = errors.New("line exceeds maximum bounded size")
	ErrFrameTooLong     = errors.New("frame exceeds maximum bounded size")
	ErrMalformedFrame   = errors.New("malformed length-prefixed frame")
	ErrSecondConnection = errors.New("pooled guest rejected second data connection")
)

type streamListener interface {
	Accept() (io.ReadWriteCloser, error)
	Close() error
}

type GuestConfig struct {
	Pooled                bool     `json:"pooled,omitempty"`
	Vault                 string   `json:"vault,omitempty"`
	IssuerHex             string   `json:"issuer_hex"`
	PolicySignerHex       string   `json:"policy_signer_hex,omitempty"`
	DeliveryGatePubKeyHex string   `json:"delivery_gate_pubkey_hex,omitempty"`
	BundleDigest          string   `json:"bundle_digest,omitempty"`
	VsockPort             uint32   `json:"vsock_port"`
	HealthPort            uint32   `json:"health_port"`
	TmpfsMiB              int      `json:"tmpfs_mib"`
	MaxLineBytes          int      `json:"max_line_bytes,omitempty"`
	MaxInFrameBytes       int      `json:"max_in_frame_bytes,omitempty"`
	MaxOutFrameBytes      int      `json:"max_out_frame_bytes,omitempty"`
	Modules               []string `json:"modules"`
}

func isValidBundleDigest(s string) bool {
	if len(s) == 0 || len(s) > 128 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == '-' || c == ':'
		if !ok {
			return false
		}
	}
	return true
}

func isLowerHexString(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func ParseConfig(raw []byte) (GuestConfig, error) {
	var cfg GuestConfig
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return GuestConfig{}, fmt.Errorf("parse guest config: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return GuestConfig{}, errors.New("parse guest config: trailing data")
	}

	if cfg.VsockPort == 0 || cfg.HealthPort == 0 || cfg.VsockPort == cfg.HealthPort {
		return GuestConfig{}, errors.New("guest config: invalid vsock or health port")
	}
	if cfg.TmpfsMiB <= 0 {
		return GuestConfig{}, errors.New("guest config: tmpfs_mib must be positive")
	}

	if cfg.Pooled {
		if cfg.Vault != "" {
			return GuestConfig{}, errors.New("guest config: pooled mode must not set vault")
		}
		if len(cfg.IssuerHex) != pooledIssuerHexLen || !isLowerHexString(cfg.IssuerHex) {
			return GuestConfig{}, errors.New("guest config: pooled issuer_hex must be 64 lowercase hex characters")
		}
		if cfg.MaxLineBytes != 0 {
			return GuestConfig{}, errors.New("guest config: pooled mode must not set max_line_bytes")
		}
		if cfg.MaxInFrameBytes == 0 {
			cfg.MaxInFrameBytes = DefaultPooledMaxInFrameBytes
		}
		if cfg.MaxOutFrameBytes == 0 {
			cfg.MaxOutFrameBytes = DefaultPooledMaxOutFrameBytes
		}
		if cfg.MaxInFrameBytes < 1 || cfg.MaxInFrameBytes > DefaultPooledMaxInFrameBytes {
			return GuestConfig{}, errors.New("guest config: max_in_frame_bytes out of bounds")
		}
		if cfg.MaxOutFrameBytes < 1 || cfg.MaxOutFrameBytes > DefaultPooledMaxOutFrameBytes {
			return GuestConfig{}, errors.New("guest config: max_out_frame_bytes out of bounds")
		}
		if cfg.PolicySignerHex != "" || cfg.DeliveryGatePubKeyHex != "" || cfg.BundleDigest != "" {
			if len(cfg.PolicySignerHex) != pooledIssuerHexLen || !isLowerHexString(cfg.PolicySignerHex) {
				return GuestConfig{}, errors.New("guest config: policy_signer_hex must be 64 lowercase hex characters")
			}
			if len(cfg.DeliveryGatePubKeyHex) != p256UncompressedHexLen || !strings.HasPrefix(cfg.DeliveryGatePubKeyHex, "04") || !isLowerHexString(cfg.DeliveryGatePubKeyHex) {
				return GuestConfig{}, errors.New("guest config: delivery_gate_pubkey_hex must be 130 lowercase hex characters starting with 04")
			}
			if !isValidBundleDigest(cfg.BundleDigest) {
				return GuestConfig{}, errors.New("guest config: invalid bundle_digest")
			}
		}
		return cfg, nil
	}

	if cfg.PolicySignerHex != "" || cfg.DeliveryGatePubKeyHex != "" || cfg.BundleDigest != "" {
		return GuestConfig{}, errors.New("guest config: e2e configuration requires pooled mode")
	}

	if cfg.Vault == "" || strings.ContainsAny(cfg.Vault, "/\x00 \t\r\n") {
		return GuestConfig{}, errors.New("guest config: invalid vault id")
	}
	if len(cfg.IssuerHex) < 2 || len(cfg.IssuerHex)%2 != 0 {
		return GuestConfig{}, errors.New("guest config: invalid issuer_hex length")
	}
	if !isLowerHexString(cfg.IssuerHex) {
		return GuestConfig{}, errors.New("guest config: issuer_hex must be lowercase hex")
	}
	if cfg.MaxLineBytes <= 0 {
		return GuestConfig{}, errors.New("guest config: max_line_bytes must be positive")
	}
	if cfg.MaxInFrameBytes != 0 || cfg.MaxOutFrameBytes != 0 {
		return GuestConfig{}, errors.New("guest config: frame limits require pooled mode")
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
	buf := make([]byte, frameCopyBufBytes)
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

func writeAllBytes(w io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := w.Write(data)
		if err != nil {
			return err
		}
		if n <= 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

// BoundedFrameCopy streams u32 big-endian length-prefixed frames from src to dst
// in O(64 KiB) memory, rejecting zero-length, oversized, or truncated frames.
func BoundedFrameCopy(dst io.Writer, src io.Reader, maxFrameBytes int) error {
	if maxFrameBytes <= 0 {
		return errors.New("maxFrameBytes must be positive")
	}
	br := bufio.NewReaderSize(src, frameCopyBufBytes)
	bw := bufio.NewWriterSize(dst, frameCopyBufBytes)
	buf := make([]byte, frameCopyBufBytes)
	var hdr [4]byte

	for {
		n, err := io.ReadFull(br, hdr[:])
		if err != nil {
			if errors.Is(err, io.EOF) && n == 0 {
				return nil
			}
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return ErrMalformedFrame
			}
			return err
		}
		length := binary.BigEndian.Uint32(hdr[:])
		if length == 0 {
			return ErrMalformedFrame
		}
		if uint64(length) > uint64(maxFrameBytes) {
			return ErrFrameTooLong
		}
		if err := writeAllBytes(bw, hdr[:]); err != nil {
			return err
		}
		remaining := uint64(length)
		for remaining > 0 {
			chunkLen := uint64(len(buf))
			if remaining < chunkLen {
				chunkLen = remaining
			}
			rn, rerr := br.Read(buf[:chunkLen])
			if rn > 0 {
				if werr := writeAllBytes(bw, buf[:rn]); werr != nil {
					return werr
				}
				remaining -= uint64(rn)
			}
			if rerr != nil {
				if errors.Is(rerr, io.EOF) && remaining == 0 {
					break
				}
				if errors.Is(rerr, io.EOF) {
					return ErrMalformedFrame
				}
				return rerr
			}
		}
		if err := bw.Flush(); err != nil {
			return err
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
	cmd              *exec.Cmd
	stdin            io.WriteCloser
	stdinMu          sync.Mutex
	pooled           bool
	pooledStdout     io.ReadCloser
	outCh            chan []byte
	outErr           atomic.Pointer[error]
	alive            atomic.Bool
	claimed          atomic.Bool
	done             chan struct{}
	maxLineBytes     int
	maxInFrameBytes  int
	maxOutFrameBytes int
}

func StartGuestSession(binary string, cfg GuestConfig, extraEnv []string) (*GuestSession, error) {
	var args []string
	if cfg.Pooled {
		args = []string{"--pooled", "--issuer", cfg.IssuerHex}
		if cfg.PolicySignerHex != "" {
			args = append(args,
				"--policy-signer", cfg.PolicySignerHex,
				"--delivery-gate-pubkey", cfg.DeliveryGatePubKeyHex,
				"--bundle-digest", cfg.BundleDigest,
			)
		}
	} else {
		args = []string{"--vault", cfg.Vault, "--issuer", cfg.IssuerHex}
	}
	cmd := exec.Command(binary, args...)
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

	maxIn := cfg.MaxInFrameBytes
	if maxIn <= 0 {
		maxIn = DefaultPooledMaxInFrameBytes
	}
	maxOut := cfg.MaxOutFrameBytes
	if maxOut <= 0 {
		maxOut = DefaultPooledMaxOutFrameBytes
	}

	s := &GuestSession{
		cmd:              cmd,
		stdin:            stdin,
		pooled:           cfg.Pooled,
		done:             make(chan struct{}),
		maxLineBytes:     cfg.MaxLineBytes,
		maxInFrameBytes:  maxIn,
		maxOutFrameBytes: maxOut,
	}
	s.alive.Store(true)

	if cfg.Pooled {
		s.pooledStdout = stdout
	} else {
		s.outCh = make(chan []byte, 32)
		go s.pumpStdout(stdout)
	}
	go s.waitExit()
	return s, nil
}

func (s *GuestSession) pumpStdout(stdout io.Reader) {
	defer close(s.outCh)
	reader := bufio.NewReaderSize(stdout, frameCopyBufBytes)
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

func (s *GuestSession) Claimed() bool {
	return s.claimed.Load()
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
