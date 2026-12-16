package emulator

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
)

//go:embed docker/Dockerfile
var embeddedDockerfile []byte

const (
	emulatorVersion = "1.0.1289-1"
	emulatorRegion  = "us-east-1"
)

type archSpec struct {
	goArch         string
	dockerPlatform string
	rpmArch        string
	rpmSHA256      string
}

var supportedArchSpecs = map[string]archSpec{
	"arm64": {
		goArch:         "arm64",
		dockerPlatform: "linux/arm64",
		rpmArch:        "aarch64",
		rpmSHA256:      "64c86536218b544bde87b43067d8071de82a3593d1c91b8c3bb475dae5f95052",
	},
	"amd64": {
		goArch:         "amd64",
		dockerPlatform: "linux/amd64",
		rpmArch:        "x86_64",
		rpmSHA256:      "6ccd4dc3cd312607caa897bd9640079ceb10875f3bacada39587b0a541dabb3f",
	},
}

var imageBuildMu sync.Mutex

func hostArchSpec() (archSpec, error) {
	spec, ok := supportedArchSpecs[runtime.GOARCH]
	if !ok {
		return archSpec{}, fmt.Errorf("emulator: unsupported host architecture %q", runtime.GOARCH)
	}
	return spec, nil
}

func dockerImageTag(spec archSpec) string {
	sum := sha256.Sum256(embeddedDockerfile)
	return fmt.Sprintf("rhizome-cloudproto-aws-emulator:%s-%s-%s", emulatorVersion, spec.goArch, hex.EncodeToString(sum[:6]))
}

func dockerCLIEnv() []string {
	allow := []string{
		"PATH",
		"HOME",
		"USER",
		"TMPDIR",
		"DOCKER_HOST",
		"DOCKER_CONTEXT",
		"DOCKER_CONFIG",
		"DOCKER_BUILDKIT",
		"XDG_RUNTIME_DIR",
		"COLIMA_HOME",
	}
	env := make([]string, 0, len(allow))
	for _, key := range allow {
		if val, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+val)
		}
	}
	return env
}

func ensureImage(ctx context.Context, spec archSpec) (string, error) {
	tag := dockerImageTag(spec)

	imageBuildMu.Lock()
	defer imageBuildMu.Unlock()

	inspectCmd := exec.CommandContext(ctx, "docker", "image", "inspect", tag)
	inspectCmd.Env = dockerCLIEnv()
	if err := inspectCmd.Run(); err == nil {
		return tag, nil
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}

	buildDir, err := os.MkdirTemp("", "rhizome-aws-emulator-build-*")
	if err != nil {
		return "", fmt.Errorf("emulator: create docker build context: %w", err)
	}
	defer os.RemoveAll(buildDir)

	if err := os.WriteFile(filepath.Join(buildDir, "Dockerfile"), embeddedDockerfile, 0o600); err != nil {
		return "", fmt.Errorf("emulator: write Dockerfile: %w", err)
	}

	buildCmd := exec.CommandContext(
		ctx,
		"docker", "build",
		"--platform", spec.dockerPlatform,
		"--build-arg", "RPM_ARCH="+spec.rpmArch,
		"-t", tag,
		buildDir,
	)
	buildCmd.Env = dockerCLIEnv()
	out, err := buildCmd.CombinedOutput()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("emulator: docker build failed: %w: %s", err, truncateTail(string(out), 2048))
	}
	return tag, nil
}

func pickLoopbackPort() (uint16, error) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("emulator: allocate loopback port: %w", err)
	}
	defer ln.Close()
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok || addr.Port < 1024 || addr.Port > 65535 {
		return 0, errors.New("emulator: allocated port outside unprivileged TCP range")
	}
	return uint16(addr.Port), nil
}

func randomHex(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
