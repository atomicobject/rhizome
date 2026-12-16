package decision

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const (
	containerUser       = "65532:65532"
	containerWorkDir    = "/empty"
	stderrLimitBytes    = 4096
	containerReapWindow = 10 * time.Second
)

var allowedHostEnvKeys = map[string]struct{}{
	"PATH":              {},
	"HOME":              {},
	"DOCKER_HOST":       {},
	"DOCKER_CONTEXT":    {},
	"DOCKER_CONFIG":     {},
	"DOCKER_TLS_VERIFY": {},
	"DOCKER_CERT_PATH":  {},
}

type helperLauncher interface {
	launch(hostWorkDir string) (*helperProcess, error)
}

type dockerLauncher struct {
	image string
}

type helperProcess struct {
	containerName string
	hostWorkDir   string
	cmd           *exec.Cmd
	stdin         io.WriteCloser
	stdout        *bufio.Reader
	stderr        *limitedBuffer

	termOnce sync.Once
	reapOnce sync.Once
}

func (l dockerLauncher) launch(hostWorkDir string) (*helperProcess, error) {
	containerName, err := newContainerName()
	if err != nil {
		return nil, err
	}
	return startCommandProcess("docker", dockerRunArgs(containerName, l.image), hostWorkDir, containerName, allowlistedDockerEnv(os.Environ()))
}

func dockerRunArgs(containerName, image string) []string {
	return []string{
		"run",
		"--interactive",
		"--rm",
		"--pull=never",
		"--name", containerName,
		"--network=none",
		"--read-only",
		"--user", containerUser,
		"--workdir", containerWorkDir,
		"--cap-drop=ALL",
		"--security-opt=no-new-privileges:true",
		"--pids-limit=64",
		"--memory=64m",
		"--memory-swap=64m",
		"--ipc=none",
		"--log-driver=none",
		image,
	}
}

func startCommandProcess(name string, args []string, hostWorkDir, containerName string, env []string) (*helperProcess, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = hostWorkDir
	cmd.Env = env
	cmd.ExtraFiles = nil

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, fmt.Errorf("open helper stdin: %w", err)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("open helper stdout: %w", err)
	}
	stderr := &limitedBuffer{limit: stderrLimitBytes}
	cmd.Stderr = stderr

	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return nil, fmt.Errorf("start helper: %w", err)
	}

	return &helperProcess{
		containerName: containerName,
		hostWorkDir:   hostWorkDir,
		cmd:           cmd,
		stdin:         stdin,
		stdout:        bufio.NewReaderSize(stdoutPipe, maxMessageBytes),
		stderr:        stderr,
	}, nil
}

func (p *helperProcess) terminate() {
	p.termOnce.Do(func() {
		if p.cmd != nil && p.cmd.Process != nil {
			_ = p.cmd.Process.Kill()
		}
	})
}

func (p *helperProcess) reap() {
	p.reapOnce.Do(func() {
		p.terminate()
		if p.stdin != nil {
			_ = p.stdin.Close()
		}
		if p.cmd != nil {
			_ = p.cmd.Wait()
		}
		if p.containerName != "" {
			forceRemoveContainer(p.containerName, p.hostWorkDir)
		}
	})
}

func (p *helperProcess) stderrSummary() string {
	if p.stderr == nil {
		return ""
	}
	return strings.TrimSpace(p.stderr.String())
}

func forceRemoveContainer(containerName, hostWorkDir string) {
	ctx, cancel := context.WithTimeout(context.Background(), containerReapWindow)
	defer cancel()

	env := allowlistedDockerEnv(os.Environ())
	for {
		cmd := exec.CommandContext(ctx, "docker", "rm", "-f", containerName)
		cmd.Dir = hostWorkDir
		cmd.Env = env
		cmd.ExtraFiles = nil
		out, err := cmd.CombinedOutput()
		if err == nil {
			return
		}
		// Docker's --rm auto-removal can return 409 "already in progress" before removal finishes; wait until gone.
		if !strings.Contains(strings.ToLower(string(out)), "already in progress") || ctx.Err() != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func newContainerName() (string, error) {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", fmt.Errorf("generate container name: %w", err)
	}
	return "rzm-cloudproto-auth-" + hex.EncodeToString(buf[:]), nil
}

func allowlistedDockerEnv(environ []string) []string {
	filtered := make([]string, 0, len(allowedHostEnvKeys))
	for _, entry := range environ {
		key, val, ok := strings.Cut(entry, "=")
		if !ok || val == "" {
			continue
		}
		if _, allowed := allowedHostEnvKeys[key]; allowed {
			filtered = append(filtered, key+"="+val)
		}
	}
	return filtered
}

type limitedBuffer struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	remaining := b.limit - b.buf.Len()
	if remaining > 0 {
		if len(p) <= remaining {
			b.buf.Write(p)
		} else {
			b.buf.Write(p[:remaining])
		}
	}
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
