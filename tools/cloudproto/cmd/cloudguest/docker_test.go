//go:build cloudproto_docker

package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
)

func TestRealStaticARM64GuestOfflineInDocker(t *testing.T) {
	if _, err := exec.LookPath("docker"); err != nil {
		t.Fatal("docker unavailable")
	}
	if err := exec.Command("docker", "info").Run(); err != nil {
		t.Fatal("docker daemon unavailable")
	}

	repoRoot, err := findRepoRoot()
	if err != nil {
		t.Fatalf("find repo root: %v", err)
	}
	cli := resolveTestCLI(t)
	keyA1, ctA1, err := snapshot.Build(context.Background(), cli, "alpha", "r1", 8)
	if err != nil {
		t.Fatalf("snapshot.Build: %v", err)
	}

	buildOut := t.TempDir()
	guestBin := filepath.Join(buildOut, "cloudguest")
	recBin := filepath.Join(buildOut, "testrecipient")

	buildScript := filepath.Join(repoRoot, "tools/cloudproto/cmd/cloudguest/build.sh")
	buildCmd := exec.Command(buildScript, "--test-recipient", recBin, guestBin)
	buildCmd.Dir = repoRoot
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("build.sh failed: %v\n%s", err, out)
	}

	imageTag := fmt.Sprintf("rhizome-cloudproto-guest-offline-test:%d", time.Now().UnixNano())
	dockerCtx := t.TempDir()
	copyFile(t, guestBin, filepath.Join(dockerCtx, "cloudguest"), 0o555)
	copyFile(t, recBin, filepath.Join(dockerCtx, "recipient"), 0o555)
	dockerfile := "FROM scratch\n" +
		"COPY --chmod=0555 cloudguest /cloudguest\n" +
		"COPY --chmod=0555 recipient /recipient\n" +
		"USER 65532:65532\n" +
		"ENTRYPOINT [\"/cloudguest\"]\n"
	if err := os.WriteFile(filepath.Join(dockerCtx, "Dockerfile"), []byte(dockerfile), 0o600); err != nil {
		t.Fatalf("write test Dockerfile: %v", err)
	}
	imgCmd := exec.Command("docker", "build", "--platform", "linux/arm64", "-q", "-t", imageTag, dockerCtx)
	if out, err := imgCmd.CombinedOutput(); err != nil {
		t.Fatalf("docker build test image: %v\n%s", err, out)
	}
	t.Cleanup(func() {
		_ = exec.Command("docker", "image", "rm", "-f", imageTag).Run()
	})

	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	issuerHex := hex.EncodeToString(pub)

	noTmpfs := exec.Command("docker", "run", "--rm", "--platform", "linux/arm64",
		"--network=none", "--memory=512m", "--memory-swap=512m",
		"-e", "TMPDIR=/",
		imageTag, "--vault", "alpha", "--issuer", issuerHex,
	)
	if out, err := noTmpfs.CombinedOutput(); err == nil {
		t.Fatalf("expected non-tmpfs guest to fail closed, output=%s", out)
	}

	swapProbe, swapProbeErr := exec.Command("docker", "run", "--rm", "--platform", "linux/arm64",
		"debian:trixie-slim", "sh", "-c", "wc -l < /proc/swaps",
	).Output()
	if swapProbeErr == nil && strings.TrimSpace(string(swapProbe)) != "1" {
		unboundedSwap := exec.Command("docker", "run", "--rm", "--platform", "linux/arm64",
			"--read-only", "--network=none",
			"--tmpfs", "/tmp:rw,noexec,nosuid,size=128m", "-e", "TMPDIR=/tmp",
			imageTag, "--vault", "alpha", "--issuer", issuerHex,
		)
		if out, err := unboundedSwap.CombinedOutput(); err == nil {
			t.Fatalf("expected unrestricted-swap guest to fail closed, output=%s", out)
		}
	}

	badArg := exec.Command("docker", "run", "--rm", "--platform", "linux/arm64",
		"--read-only", "--network=none", "--memory=512m", "--memory-swap=512m",
		"--tmpfs", "/tmp:rw,noexec,nosuid,size=128m", "-e", "TMPDIR=/tmp",
		imageTag, "--vault", "alpha", "--issuer", issuerHex, "--debug",
	)
	badStdout, err := badArg.Output()
	if err == nil || len(badStdout) != 0 {
		t.Fatalf("expected unknown flag failure with empty stdout, err=%v stdout=%q", err, badStdout)
	}

	runCmd := exec.Command("docker", "run", "--rm", "-i", "--platform", "linux/arm64",
		"--read-only", "--network=none", "--memory=512m", "--memory-swap=512m",
		"--tmpfs", "/tmp:rw,noexec,nosuid,size=128m", "-e", "TMPDIR=/tmp",
		imageTag, "--vault", "alpha", "--issuer", issuerHex,
	)
	stdinPipe, err := runCmd.StdinPipe()
	if err != nil {
		t.Fatalf("stdin pipe: %v", err)
	}
	stdoutPipe, err := runCmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	var stderrBuf bytes.Buffer
	runCmd.Stderr = &stderrBuf

	if err := runCmd.Start(); err != nil {
		t.Fatalf("start docker guest: %v", err)
	}
	exercisePipeGuest(t, stdinPipe, stdoutPipe, priv, "alpha", "r1", keyA1, ctA1)
	_ = stdinPipe.Close()
	if err := runCmd.Wait(); err != nil {
		t.Fatalf("docker guest exited with error: %v (stderr=%q)", err, stderrBuf.String())
	}
	if stderrBuf.Len() != 0 {
		t.Fatalf("expected clean empty stderr from healthy guest, got %q", stderrBuf.String())
	}
}

func copyFile(t *testing.T, src, dst string, mode os.FileMode) {
	t.Helper()
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatalf("read %s: %v", src, err)
	}
	if err := os.WriteFile(dst, data, mode); err != nil {
		t.Fatalf("write %s: %v", dst, err)
	}
}
