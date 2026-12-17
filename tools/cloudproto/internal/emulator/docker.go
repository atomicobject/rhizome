package emulator

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/containercleanup"
)

const (
	emulatorIdleTimeoutSec = 1800
	defaultReadinessLimit  = 30 * time.Second
	defaultMaxPortAttempts = 5
)

type containerHandle struct {
	name     string
	port     uint16
	runDir   string
	cmd      *exec.Cmd
	logs     *cappedBuffer
	doneCh   chan struct{}
	exitErr  error
	stopOnce sync.Once
	stopErr  error
}

type emulatorArtifacts struct {
	endpoint        string
	caPEM           []byte
	accessKeyID     string
	secretAccessKey string
}

type portConflictError struct {
	port uint16
	tail string
}

func (e *portConflictError) Error() string {
	return fmt.Sprintf("emulator: loopback port %d conflict: %s", e.port, e.tail)
}

func launchContainerAttempt(ctx context.Context, imageTag string, port uint16, readinessLimit time.Duration) (*containerHandle, emulatorArtifacts, error) {
	runDir, err := os.MkdirTemp("", "rhizome-aws-emulator-run-*")
	if err != nil {
		return nil, emulatorArtifacts{}, fmt.Errorf("emulator: create run dir: %w", err)
	}
	if err := os.Chmod(runDir, 0o700); err != nil {
		_ = os.RemoveAll(runDir)
		return nil, emulatorArtifacts{}, fmt.Errorf("emulator: secure run dir: %w", err)
	}
	if resolved, err := filepath.EvalSymlinks(runDir); err == nil {
		runDir = resolved
	}

	suffix, err := randomHex(8)
	if err != nil {
		_ = os.RemoveAll(runDir)
		return nil, emulatorArtifacts{}, fmt.Errorf("emulator: generate container suffix: %w", err)
	}
	containerName := "rhizome-cloudproto-emu-" + suffix

	portStr := strconv.Itoa(int(port))
	args := []string{
		"run",
		"--rm",
		"--name", containerName,
		"--label", "rhizome.cloudproto.emulator=true",
		"--memory=2g",
		"--memory-swap=2g",
		"--cap-drop=ALL",
		"--security-opt=no-new-privileges:true",
		"-p", fmt.Sprintf("127.0.0.1:%d:%d", port, port),
		"-v", fmt.Sprintf("%s:/home/emulator/.aws/emulator", runDir),
		"-e", "EMULATOR_TELEMETRY=off",
	}
	if runtime.GOOS == "linux" {
		args = append(args, "--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()))
	}
	args = append(
		args,
		imageTag,
		"-p", portStr,
		"--auth", "on",
		"--telemetry", "off",
		"--idle-timeout", strconv.Itoa(emulatorIdleTimeoutSec),
	)

	// Do not bind docker run to Start's ctx so the container outlives startup timeout cancellation.
	cmd := exec.Command("docker", args...)
	cmd.Env = dockerCLIEnv()
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		_ = os.RemoveAll(runDir)
		return nil, emulatorArtifacts{}, fmt.Errorf("emulator: attach docker stdout: %w", err)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		_ = os.RemoveAll(runDir)
		return nil, emulatorArtifacts{}, fmt.Errorf("emulator: attach docker stderr: %w", err)
	}

	if err := cmd.Start(); err != nil {
		_ = os.RemoveAll(runDir)
		return nil, emulatorArtifacts{}, fmt.Errorf("emulator: start docker container: %w", err)
	}

	logs := newCappedBuffer(32 << 10)
	startupCh := make(chan startupInfo, 1)
	doneCh := make(chan struct{})

	handle := &containerHandle{
		name:   containerName,
		port:   port,
		runDir: runDir,
		cmd:    cmd,
		logs:   logs,
		doneCh: doneCh,
	}

	var pipeWG sync.WaitGroup
	pipeWG.Add(2)
	go func() {
		defer pipeWG.Done()
		scanner := bufio.NewScanner(stdoutPipe)
		scanner.Buffer(make([]byte, 0, 16<<10), 256<<10)
		for scanner.Scan() {
			line := scanner.Bytes()
			_, _ = logs.Write(line)
			_, _ = logs.Write([]byte{'\n'})
			if info, ok := parseStartupLine(line); ok {
				select {
				case startupCh <- info:
				default:
				}
			}
		}
	}()
	go func() {
		defer pipeWG.Done()
		_, _ = io.Copy(logs, stderrPipe)
	}()
	go func() {
		pipeWG.Wait()
		handle.exitErr = cmd.Wait()
		close(doneCh)
	}()

	artifacts, err := waitForEmulatorReady(ctx, handle, startupCh, readinessLimit)
	if err != nil {
		if cleanupErr := handle.stop(); cleanupErr != nil {
			return nil, emulatorArtifacts{}, cleanupErr
		}
		return nil, emulatorArtifacts{}, err
	}
	return handle, artifacts, nil
}

func waitForEmulatorReady(ctx context.Context, handle *containerHandle, startupCh <-chan startupInfo, readinessLimit time.Duration) (emulatorArtifacts, error) {
	if readinessLimit <= 0 {
		readinessLimit = defaultReadinessLimit
	}
	readyCtx, cancel := context.WithTimeout(ctx, readinessLimit)
	defer cancel()

	portDir := filepath.Join(handle.runDir, strconv.Itoa(int(handle.port)))
	caPath := filepath.Join(portDir, "ca.pem")
	credPath := filepath.Join(portDir, "emulator_credentials")
	endpoint := fmt.Sprintf("https://127.0.0.1:%d", handle.port)

	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-readyCtx.Done():
			if ctx.Err() != nil {
				return emulatorArtifacts{}, ctx.Err()
			}
			return emulatorArtifacts{}, fmt.Errorf("emulator: timed out waiting for readiness on 127.0.0.1:%d: %s", handle.port, truncateTail(handle.logs.String(), 1024))

		case <-handle.doneCh:
			out := handle.logs.String()
			if isPortConflictOutput(out) {
				return emulatorArtifacts{}, &portConflictError{port: handle.port, tail: truncateTail(out, 512)}
			}
			return emulatorArtifacts{}, fmt.Errorf("emulator: container exited before ready (%v): %s", handle.exitErr, truncateTail(out, 1024))

		case <-startupCh:
		case <-ticker.C:
		}

		caPEM, err := os.ReadFile(caPath)
		if err != nil || len(caPEM) == 0 {
			continue
		}
		credBytes, err := os.ReadFile(credPath)
		if err != nil || len(credBytes) == 0 {
			continue
		}
		accessKeyID, secretAccessKey, err := parseCredentialsINI(credBytes)
		if err != nil {
			continue
		}
		if err := probeHealth(readyCtx, handle.port, caPEM); err != nil {
			continue
		}
		return emulatorArtifacts{
			endpoint:        endpoint,
			caPEM:           caPEM,
			accessKeyID:     accessKeyID,
			secretAccessKey: secretAccessKey,
		}, nil
	}
}

func probeHealth(ctx context.Context, port uint16, caPEM []byte) error {
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return errors.New("invalid emulator CA certificate")
	}
	hostPort := fmt.Sprintf("127.0.0.1:%d", port)
	dialer := &net.Dialer{Timeout: 2 * time.Second}
	tr := &http.Transport{
		Proxy: nil,
		DialContext: func(dctx context.Context, network, addr string) (net.Conn, error) {
			if (network != "tcp" && network != "tcp4") || addr != hostPort {
				return nil, errors.New("health probe dial blocked outside loopback")
			}
			return dialer.DialContext(dctx, "tcp4", hostPort)
		},
		TLSClientConfig: &tls.Config{
			RootCAs:    pool,
			MinVersion: tls.VersionTLS12,
		},
	}
	defer tr.CloseIdleConnections()

	client := &http.Client{
		Transport: tr,
		Timeout:   2 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("health probe redirects disabled")
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://"+hostPort+"/__admin/health", nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 64))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK || strings.TrimSpace(string(body)) != "ok" {
		return fmt.Errorf("unexpected health status %d", resp.StatusCode)
	}
	return nil
}

func (c *containerHandle) stop() error {
	c.stopOnce.Do(func() {
		var errs []error

		alreadyExited := false
		select {
		case <-c.doneCh:
			alreadyExited = true
		default:
		}

		if !alreadyExited {
			stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			stopCmd := exec.CommandContext(stopCtx, "docker", "stop", "-t", "5", c.name)
			stopCmd.Env = dockerCLIEnv()
			_ = stopCmd.Run()
			cancel()

			deadline := time.Now().Add(5 * time.Second)
			for !waitDoneWithTimeout(c.doneCh, 200*time.Millisecond) && time.Now().Before(deadline) {
				_ = containercleanup.Remove(c.name, "", dockerCLIEnv())
			}

			if !waitDoneWithTimeout(c.doneCh, 0) {
				if c.cmd.Process != nil {
					_ = c.cmd.Process.Kill()
				}
				if !waitDoneWithTimeout(c.doneCh, 2*time.Second) {
					errs = append(errs, errors.New("emulator: timed out waiting for docker run exit"))
				}
			}
		}

		if err := containercleanup.Remove(c.name, "", dockerCLIEnv()); err != nil {
			errs = append(errs, err)
		}

		if err := os.RemoveAll(c.runDir); err != nil {
			errs = append(errs, fmt.Errorf("emulator: remove run dir: %w", err))
		}
		c.stopErr = errors.Join(errs...)
	})
	return c.stopErr
}

func waitDoneWithTimeout(doneCh <-chan struct{}, d time.Duration) bool {
	if d <= 0 {
		select {
		case <-doneCh:
			return true
		default:
			return false
		}
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-doneCh:
		return true
	case <-timer.C:
		return false
	}
}

type cappedBuffer struct {
	mu  sync.Mutex
	max int
	buf bytes.Buffer
}

func newCappedBuffer(max int) *cappedBuffer {
	return &cappedBuffer{max: max}
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(p) >= b.max {
		b.buf.Reset()
		b.buf.Write(p[len(p)-b.max:])
		return len(p), nil
	}
	if b.buf.Len()+len(p) > b.max {
		overflow := b.buf.Len() + len(p) - b.max
		b.buf.Next(overflow)
	}
	b.buf.Write(p)
	return len(p), nil
}

func (b *cappedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func truncateTail(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[len(s)-max:]
}
