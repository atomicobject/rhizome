package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

func dialPooledGuest(ctx context.Context, socketPath string, vsockPort uint32) (net.Conn, error) {
	if socketPath == "" || strings.ContainsRune(socketPath, '\x00') {
		return nil, errors.New("socket path is required")
	}

	var dialer net.Dialer
	backoff := 20 * time.Millisecond
	var conn net.Conn
	for {
		c, err := dialer.DialContext(ctx, "unix", socketPath)
		if err == nil {
			conn = c
			break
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

	if vsockPort == 0 {
		return conn, nil
	}

	if err := performFirecrackerConnect(ctx, conn, vsockPort); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func performFirecrackerConnect(ctx context.Context, conn net.Conn, port uint32) error {
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	defer func() { _ = conn.SetDeadline(time.Time{}) }()

	var active atomic.Bool
	active.Store(true)
	done := make(chan struct{})
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		select {
		case <-ctx.Done():
			if active.Swap(false) {
				_ = conn.SetDeadline(time.Now())
			}
		case <-done:
		}
	}()
	defer func() {
		active.Store(false)
		close(done)
		<-watchDone
	}()

	cmd := fmt.Sprintf("CONNECT %d\n", port)
	if err := writeAll(conn, []byte(cmd)); err != nil {
		return errors.New("firecracker vsock CONNECT write failed")
	}

	// Read byte-by-byte so we never over-read past '\n' into guest frames.
	var line [maxVsockHandshakeBytes]byte
	var one [1]byte
	n := 0
	for n < len(line) {
		readN, err := conn.Read(one[:])
		if readN == 1 {
			line[n] = one[0]
			n++
			if one[0] == '\n' {
				break
			}
		}
		if err != nil {
			return errors.New("firecracker vsock CONNECT response incomplete")
		}
	}
	if n == 0 || line[n-1] != '\n' {
		return errors.New("firecracker vsock CONNECT response exceeded bound")
	}

	reply := string(line[:n-1])
	if !strings.HasPrefix(reply, "OK ") {
		return errors.New("firecracker vsock CONNECT rejected")
	}
	hostPortStr := strings.TrimPrefix(reply, "OK ")
	if len(hostPortStr) == 0 || len(hostPortStr) > 10 {
		return errors.New("firecracker vsock CONNECT malformed OK reply")
	}
	if _, err := strconv.ParseUint(hostPortStr, 10, 32); err != nil {
		return errors.New("firecracker vsock CONNECT malformed OK port")
	}
	return nil
}

func writeAll(w io.Writer, data []byte) error {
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

func readFrameHeader(r io.Reader) (uint32, error) {
	var hdr [4]byte
	n, err := io.ReadFull(r, hdr[:])
	if err != nil {
		if errors.Is(err, io.EOF) && n == 0 {
			return 0, errCleanEOF
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return 0, errors.New("truncated frame header")
		}
		return 0, err
	}
	return binary.BigEndian.Uint32(hdr[:]), nil
}

func readObjectRefBody(r io.Reader) (uint32, [32]byte, error) {
	var body [objectRefBodyBytes]byte
	if _, err := io.ReadFull(r, body[:]); err != nil {
		return 0, [32]byte{}, errors.New("truncated object reference payload")
	}
	if [4]byte(body[0:4]) != objectRefMagic {
		return 0, [32]byte{}, errors.New("invalid object reference magic or version")
	}
	size := binary.BigEndian.Uint32(body[4:8])
	if size == 0 || size > maxPooledSnapshotBytes {
		return 0, [32]byte{}, errors.New("object reference size out of bounds")
	}
	var digest [32]byte
	copy(digest[:], body[8:40])
	return size, digest, nil
}

// streamVerifiedRawFrame transmits [u32-BE expectedSize][raw object bytes] to w
// using O(len(buf)) memory while holding back the final byte until exact byte
// count and SHA-256 digest match. On any mismatch or stream error, the final
// byte is never sent so the guest cannot observe a complete corrupted frame.
func streamVerifiedRawFrame(
	w io.Writer,
	src io.Reader,
	expectedDigest [32]byte,
	expectedSize uint32,
	buf []byte,
	touch func(),
) error {
	if expectedSize == 0 || expectedSize > maxPooledSnapshotBytes {
		return errors.New("referenced object size out of bounds")
	}
	if len(buf) == 0 {
		buf = make([]byte, streamBufBytes)
	}

	hasher := sha256.New()
	limited := io.LimitReader(src, int64(expectedSize)+1)

	var (
		total         int64
		heldByte      byte
		hasHeld       bool
		headerWritten bool
		hdr           [4]byte
	)
	binary.BigEndian.PutUint32(hdr[:], expectedSize)

	for {
		n, readErr := limited.Read(buf)
		if n > 0 {
			if touch != nil {
				touch()
			}
			nextTotal := total + int64(n)
			if nextTotal > int64(expectedSize) {
				return errors.New("referenced object exceeds declared size")
			}
			chunk := buf[:n]
			_, _ = hasher.Write(chunk)

			var toWrite []byte
			if nextTotal == int64(expectedSize) {
				toWrite = chunk[:n-1]
				heldByte = chunk[n-1]
				hasHeld = true
			} else {
				toWrite = chunk
			}

			if len(toWrite) > 0 {
				if !headerWritten {
					if err := writeAll(w, hdr[:]); err != nil {
						return errors.New("write frame header to guest failed")
					}
					headerWritten = true
				}
				if err := writeAll(w, toWrite); err != nil {
					return errors.New("write object bytes to guest failed")
				}
			}
			total = nextTotal
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return errors.New("read referenced object stream failed")
		}
	}

	if total != int64(expectedSize) || !hasHeld {
		return errors.New("referenced object shorter than declared size")
	}
	actualDigest := hasher.Sum(nil)
	if subtle.ConstantTimeCompare(actualDigest, expectedDigest[:]) != 1 {
		return errors.New("referenced object sha256 mismatch")
	}

	if !headerWritten {
		if err := writeAll(w, hdr[:]); err != nil {
			return errors.New("write frame header to guest failed")
		}
	}
	if err := writeAll(w, []byte{heldByte}); err != nil {
		return errors.New("write final verified object byte to guest failed")
	}
	return nil
}

func streamBoundedFrame(
	dst io.Writer,
	src io.Reader,
	length uint32,
	buf []byte,
	touch func(),
) error {
	var hdr [4]byte
	binary.BigEndian.PutUint32(hdr[:], length)
	if err := writeAll(dst, hdr[:]); err != nil {
		return err
	}
	remaining := int64(length)
	for remaining > 0 {
		chunkSize := int64(len(buf))
		if remaining < chunkSize {
			chunkSize = remaining
		}
		n, err := src.Read(buf[:chunkSize])
		if n > 0 {
			if touch != nil {
				touch()
			}
			if werr := writeAll(dst, buf[:n]); werr != nil {
				return werr
			}
			remaining -= int64(n)
		}
		if err != nil {
			if errors.Is(err, io.EOF) && remaining == 0 {
				return nil
			}
			if errors.Is(err, io.EOF) {
				return errors.New("truncated frame payload")
			}
			return err
		}
	}
	return nil
}
