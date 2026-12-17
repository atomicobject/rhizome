package hostagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

func RecvLineBounded(r io.Reader, maxBytes int) ([]byte, error) {
	if maxBytes <= 0 {
		return nil, errors.New("maxBytes must be positive")
	}
	buf := make([]byte, 0, min(maxBytes, 256))
	var b [1]byte
	for len(buf) < maxBytes {
		n, err := r.Read(b[:])
		if n > 0 {
			buf = append(buf, b[0])
			if b[0] == '\n' {
				return buf, nil
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, err
		}
	}
	if len(buf) > 0 && buf[len(buf)-1] == '\n' {
		return buf, nil
	}
	return nil, errors.New("vsock handshake line incomplete or exceeded bound")
}

func DialFirecrackerVsock(ctx context.Context, udsPath string, port int, timeout time.Duration) (net.Conn, error) {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(dialCtx, "unix", udsPath)
	if err != nil {
		return nil, err
	}
	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		_ = conn.Close()
		return nil, err
	}
	req := fmt.Sprintf("CONNECT %d\n", port)
	if _, err := io.WriteString(conn, req); err != nil {
		_ = conn.Close()
		return nil, err
	}
	reply, err := RecvLineBounded(conn, 128)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if !bytes.HasPrefix(reply, []byte("OK ")) {
		_ = conn.Close()
		return nil, fmt.Errorf("Firecracker vsock CONNECT %d rejected: %q", port, reply)
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func ProbeGuestHealth(ctx context.Context, udsPath string, port int, timeout time.Duration) (*GuestHealth, error) {
	if port == 0 {
		port = VsockHealthPort
	}
	if timeout <= 0 {
		timeout = 2 * time.Second
	}
	conn, err := DialFirecrackerVsock(ctx, udsPath, port, timeout)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()
	if err := conn.SetReadDeadline(time.Now().Add(timeout)); err != nil {
		return nil, err
	}
	raw, err := RecvLineBounded(conn, 4096)
	if err != nil {
		return nil, err
	}
	var doc GuestHealth
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	return &doc, nil
}

func closeWrite(c net.Conn) {
	if cw, ok := c.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
		return
	}
	_ = c.Close()
}

func pumpBoundedLines(src, dst net.Conn, maxLineBytes int, onViolation func()) {
	buf := make([]byte, 64*1024)
	lineBytes := 0
	for {
		n, err := src.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			pos := 0
			for pos < len(chunk) {
				nl := bytes.IndexByte(chunk[pos:], '\n')
				if nl < 0 {
					lineBytes += len(chunk) - pos
					if lineBytes > maxLineBytes {
						onViolation()
						return
					}
					break
				}
				seg := nl + 1
				if lineBytes+seg > maxLineBytes {
					onViolation()
					return
				}
				lineBytes = 0
				pos += seg
			}
			if _, wErr := dst.Write(chunk); wErr != nil {
				break
			}
		}
		if err != nil {
			break
		}
	}
	closeWrite(dst)
}

// VsockUnixBridge accepts raw UNIX stream connections from /relay and splices them into Firecracker vsock.
type VsockUnixBridge struct {
	VsockUDS       string
	VsockPort      int
	ListenSock     string
	MaxLineBytes   int
	ConnectTimeout time.Duration

	mu       sync.Mutex
	listener net.Listener
	closed   bool
	wg       sync.WaitGroup
}

func NewVsockUnixBridge(vsockUDS string, vsockPort int, listenSock string, maxLineBytes int, connectTimeout time.Duration) *VsockUnixBridge {
	if vsockPort == 0 {
		vsockPort = VsockDataPort
	}
	if maxLineBytes <= 0 {
		maxLineBytes = DefaultMaxLineBytes
	}
	if connectTimeout <= 0 {
		connectTimeout = 5 * time.Second
	}
	return &VsockUnixBridge{
		VsockUDS:       vsockUDS,
		VsockPort:      vsockPort,
		ListenSock:     listenSock,
		MaxLineBytes:   maxLineBytes,
		ConnectTimeout: connectTimeout,
	}
}

func (b *VsockUnixBridge) Bind() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.listener != nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(b.ListenSock), 0o755); err != nil {
		return err
	}
	_ = os.Remove(b.ListenSock)
	ln, err := net.Listen("unix", b.ListenSock)
	if err != nil {
		return err
	}
	if err := os.Chmod(b.ListenSock, 0o600); err != nil {
		_ = ln.Close()
		_ = os.Remove(b.ListenSock)
		return err
	}
	b.listener = ln
	b.closed = false
	return nil
}

func (b *VsockUnixBridge) handleClient(ctx context.Context, client net.Conn) {
	defer b.wg.Done()
	defer func() { _ = client.Close() }()

	vsock, err := DialFirecrackerVsock(ctx, b.VsockUDS, b.VsockPort, b.ConnectTimeout)
	if err != nil {
		return
	}
	defer func() { _ = vsock.Close() }()

	var abortOnce sync.Once
	abortBoth := func() {
		abortOnce.Do(func() {
			_ = client.Close()
			_ = vsock.Close()
		})
	}

	var pairWG sync.WaitGroup
	pairWG.Add(2)
	go func() {
		defer pairWG.Done()
		pumpBoundedLines(client, vsock, b.MaxLineBytes, abortBoth)
	}()
	go func() {
		defer pairWG.Done()
		pumpBoundedLines(vsock, client, b.MaxLineBytes, abortBoth)
	}()
	pairWG.Wait()
}

func (b *VsockUnixBridge) Serve(ctx context.Context) error {
	if err := b.Bind(); err != nil {
		return err
	}
	b.mu.Lock()
	ln := b.listener
	b.mu.Unlock()

	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = b.Close()
		case <-done:
		}
	}()
	defer close(done)

	for {
		conn, err := ln.Accept()
		if err != nil {
			b.mu.Lock()
			closed := b.closed
			b.mu.Unlock()
			if closed || errors.Is(err, net.ErrClosed) || ctx.Err() != nil {
				b.wg.Wait()
				return nil
			}
			b.wg.Wait()
			return err
		}
		b.wg.Add(1)
		go b.handleClient(ctx, conn)
	}
}

func (b *VsockUnixBridge) Close() error {
	b.mu.Lock()
	b.closed = true
	ln := b.listener
	b.listener = nil
	b.mu.Unlock()

	var err error
	if ln != nil {
		err = ln.Close()
	}
	_ = os.Remove(b.ListenSock)
	return err
}
