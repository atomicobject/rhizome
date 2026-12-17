package decision

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/containercleanup"
)

const (
	containerUser    = "65532:65532"
	containerWorkDir = "/empty"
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

	termOnce sync.Once
	reapOnce sync.Once
	reapErr  error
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
	}, nil
}

func (p *helperProcess) terminate() {
	p.termOnce.Do(func() {
		if p.cmd != nil && p.cmd.Process != nil {
			_ = p.cmd.Process.Kill()
		}
	})
}

func (p *helperProcess) reap() error {
	p.reapOnce.Do(func() {
		p.terminate()
		if p.stdin != nil {
			_ = p.stdin.Close()
		}
		if p.cmd != nil {
			_ = p.cmd.Wait()
		}
		if p.containerName != "" {
			p.reapErr = containercleanup.Remove(p.containerName, p.hostWorkDir, allowlistedDockerEnv(os.Environ()))
		}
	})
	return p.reapErr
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
