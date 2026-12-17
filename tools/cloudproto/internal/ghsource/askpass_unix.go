//go:build unix

package ghsource

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type askPassServer struct {
	tmpDir             string
	reqPath            string
	resPath            string
	scriptPath         string
	expectedHostMarker string
	maxReads           int
	token              []byte
	stopped            atomic.Bool
	done               chan struct{}
	closeOnce          sync.Once
}

func startAskPass(token, expectedHostMarker string, maxReads int) (*askPassServer, error) {
	tmpDir, err := os.MkdirTemp("", "rzm-gh-")
	if err != nil {
		return nil, fmt.Errorf("%w: create askpass temp dir: %v", ErrUnavailable, err)
	}
	cleanup := func() { _ = os.RemoveAll(tmpDir) }

	if hasControlChars(tmpDir) {
		cleanup()
		return nil, fmt.Errorf("%w: askpass temp dir contains control characters", ErrUnavailable)
	}
	if err := os.Chmod(tmpDir, 0o700); err != nil {
		cleanup()
		return nil, fmt.Errorf("%w: chmod askpass temp dir: %v", ErrUnavailable, err)
	}

	reqPath := filepath.Join(tmpDir, "req")
	resPath := filepath.Join(tmpDir, "res")
	if err := makePrivateFIFO(reqPath); err != nil {
		cleanup()
		return nil, fmt.Errorf("%w: create askpass req fifo: %v", ErrUnavailable, err)
	}
	if err := makePrivateFIFO(resPath); err != nil {
		cleanup()
		return nil, fmt.Errorf("%w: create askpass res fifo: %v", ErrUnavailable, err)
	}

	// Keep the helper script free of credentials; it relays the prompt over a
	// private 0600 FIFO and streams the token directly via cat without shell vars.
	scriptPath := filepath.Join(tmpDir, "askpass.sh")
	scriptBody := fmt.Sprintf("#!/bin/sh\nprintf '%%s\\n' \"${1-}\" > %s || exit 1\nexec cat %s\n",
		shellSingleQuote(reqPath),
		shellSingleQuote(resPath),
	)
	fd, err := os.OpenFile(scriptPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o700)
	if err != nil {
		cleanup()
		return nil, fmt.Errorf("%w: create askpass script: %v", ErrUnavailable, err)
	}
	if _, err := fd.WriteString(scriptBody); err != nil {
		_ = fd.Close()
		cleanup()
		return nil, fmt.Errorf("%w: write askpass script: %v", ErrUnavailable, err)
	}
	if err := fd.Close(); err != nil {
		cleanup()
		return nil, fmt.Errorf("%w: close askpass script: %v", ErrUnavailable, err)
	}

	tokBuf := make([]byte, len(token)+1)
	copy(tokBuf, token)
	tokBuf[len(token)] = '\n'

	s := &askPassServer{
		tmpDir:             tmpDir,
		reqPath:            reqPath,
		resPath:            resPath,
		scriptPath:         scriptPath,
		expectedHostMarker: expectedHostMarker,
		maxReads:           maxReads,
		token:              tokBuf,
		done:               make(chan struct{}),
	}
	go s.serve()
	return s, nil
}

func (s *askPassServer) ScriptPath() string { return s.scriptPath }

func (s *askPassServer) serve() {
	defer close(s.done)
	reads := 0
	for !s.stopped.Load() {
		reqFD, err := openFIFOBlocking(s.reqPath, syscall.O_RDONLY|syscall.O_CLOEXEC, &s.stopped)
		if err != nil {
			return
		}
		if s.stopped.Load() {
			_ = syscall.Close(reqFD)
			return
		}
		prompt := readPromptFromFD(reqFD)
		if s.stopped.Load() {
			return
		}

		allowed := reads < s.maxReads && promptAllowed(prompt, s.expectedHostMarker)
		if allowed {
			reads++
		}

		resFD, err := openFIFOBlocking(s.resPath, syscall.O_WRONLY|syscall.O_CLOEXEC, &s.stopped)
		if err != nil {
			return
		}
		if s.stopped.Load() {
			_ = syscall.Close(resFD)
			return
		}
		if allowed {
			writeResponseToFD(resFD, s.token)
		} else {
			_ = syscall.Close(resFD)
		}
	}
}

func (s *askPassServer) Close() {
	s.closeOnce.Do(func() {
		s.stopped.Store(true)
		ticker := time.NewTicker(2 * time.Millisecond)
		defer ticker.Stop()
		deadline := time.NewTimer(2 * time.Second)
		defer deadline.Stop()
	waitLoop:
		for {
			pokeFIFO(s.reqPath, syscall.O_WRONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC)
			pokeFIFO(s.resPath, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC)
			select {
			case <-s.done:
				break waitLoop
			case <-deadline.C:
				break waitLoop
			case <-ticker.C:
			}
		}
		clear(s.token)
		_ = os.RemoveAll(s.tmpDir)
	})
}

func makePrivateFIFO(path string) error {
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

func openFIFOBlocking(path string, flags int, stopped *atomic.Bool) (int, error) {
	for {
		if stopped.Load() {
			return -1, errors.New("stopped")
		}
		fd, err := syscall.Open(path, flags, 0)
		if err == nil {
			return fd, nil
		}
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		return -1, err
	}
}

func readPromptFromFD(fd int) string {
	_ = syscall.SetNonblock(fd, true)
	f := os.NewFile(uintptr(fd), "askpass-req")
	defer f.Close()
	_ = f.SetReadDeadline(time.Now().Add(2 * time.Second))
	raw, _ := io.ReadAll(io.LimitReader(f, 512))
	return strings.TrimSuffix(string(raw), "\n")
}

func writeResponseToFD(fd int, data []byte) {
	_ = syscall.SetNonblock(fd, true)
	f := os.NewFile(uintptr(fd), "askpass-res")
	defer f.Close()
	_ = f.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_, _ = f.Write(data)
}

func pokeFIFO(path string, flags int) {
	fd, err := syscall.Open(path, flags, 0)
	if err == nil {
		_ = syscall.Close(fd)
	}
}

func promptAllowed(prompt, expectedHostMarker string) bool {
	prefix := "Password for '" + expectedHostMarker
	if !strings.HasPrefix(prompt, prefix) {
		return false
	}
	rest := prompt[len(prefix):]
	if strings.HasPrefix(rest, "'") {
		return true
	}
	if strings.HasPrefix(rest, "/") {
		end := strings.IndexByte(rest, '\'')
		return end > 0 && !strings.ContainsRune(rest[:end], '@')
	}
	return false
}

func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func ensurePrivateDir(path string) error {
	return os.Chmod(path, 0o700)
}

func gitSSHFalseCommand() string {
	return "/usr/bin/false"
}
