package readerclient

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/containercleanup"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

const (
	defaultDockerAcceptTimeout = 15 * time.Second
	processReapTimeout         = 5 * time.Second
)

// StartDocker boots a local hardened Docker container running cloudguest --pooled
// bridged through the Go relay --pooled binary with local object-ref staging.
// The returned hosted.Guest is independent of ctx once StartDocker returns nil.
func StartDocker(ctx context.Context, artifactsDir, image string, signer ed25519.PrivateKey) (hosted.Guest, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if artifactsDir == "" || strings.ContainsRune(artifactsDir, '\x00') {
		return nil, fmt.Errorf("%w: artifactsDir is required", ErrInvalidInput)
	}
	if image == "" || strings.ContainsRune(image, '\x00') || strings.HasPrefix(image, "-") {
		return nil, fmt.Errorf("%w: invalid docker image", ErrInvalidInput)
	}
	if len(signer) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("%w: signer must be a 64-byte Ed25519 private key", ErrInvalidInput)
	}

	relayBin := filepath.Join(artifactsDir, "relay")
	fi, err := os.Stat(relayBin)
	if err != nil || !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: relay binary not found in artifactsDir", ErrInvalidInput)
	}

	started := time.Now()
	// Use /tmp so the Unix domain socket path stays within macOS's 104-byte sun_path limit.
	tempRoot, err := os.MkdirTemp("/tmp", "rzm-reader-*")
	if err != nil {
		return nil, fmt.Errorf("readerclient: create temp dir: %w", err)
	}
	cleanupOnErr := func(fns ...func()) {
		for i := len(fns) - 1; i >= 0; i-- {
			fns[i]()
		}
	}
	var cleanups []func()
	cleanups = append(cleanups, func() { _ = os.RemoveAll(tempRoot) })

	if err := os.Chmod(tempRoot, 0o700); err != nil {
		cleanupOnErr(cleanups...)
		return nil, fmt.Errorf("readerclient: chmod temp dir: %w", err)
	}
	objectsDir := filepath.Join(tempRoot, "objects")
	if err := os.Mkdir(objectsDir, 0o700); err != nil {
		cleanupOnErr(cleanups...)
		return nil, fmt.Errorf("readerclient: create objects dir: %w", err)
	}

	sockPath := filepath.Join(tempRoot, "guest.sock")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: sockPath, Net: "unix"})
	if err != nil {
		cleanupOnErr(cleanups...)
		return nil, fmt.Errorf("readerclient: listen unix socket: %w", err)
	}

	relayInR, relayInW, err := os.Pipe()
	if err != nil {
		_ = listener.Close()
		cleanupOnErr(cleanups...)
		return nil, fmt.Errorf("readerclient: create relay stdin pipe: %w", err)
	}
	relayOutR, relayOutW, err := os.Pipe()
	if err != nil {
		_ = relayInR.Close()
		_ = relayInW.Close()
		_ = listener.Close()
		cleanupOnErr(cleanups...)
		return nil, fmt.Errorf("readerclient: create relay stdout pipe: %w", err)
	}

	relayArgs, err := BuildRelayCommand(relayBin, RelayOptions{
		SocketPath: sockPath,
		ObjectsDir: objectsDir,
	})
	if err != nil {
		_ = relayInR.Close()
		_ = relayInW.Close()
		_ = relayOutR.Close()
		_ = relayOutW.Close()
		_ = listener.Close()
		cleanupOnErr(cleanups...)
		return nil, err
	}

	// Do not use CommandContext so long-lived processes outlive StartDocker's boot ctx.
	relayCmd := exec.Command(relayArgs[0], relayArgs[1:]...)
	relayCmd.Stdin = relayInR
	relayCmd.Stdout = relayOutW
	if err := relayCmd.Start(); err != nil {
		_ = relayInR.Close()
		_ = relayInW.Close()
		_ = relayOutR.Close()
		_ = relayOutW.Close()
		_ = listener.Close()
		cleanupOnErr(cleanups...)
		return nil, fmt.Errorf("readerclient: start relay: %w", err)
	}
	_ = relayInR.Close()
	_ = relayOutW.Close()

	relayDone := make(chan struct{})
	go func() {
		_ = relayCmd.Wait()
		close(relayDone)
	}()
	cleanups = append(cleanups, func() {
		_ = relayInW.Close()
		_ = relayOutR.Close()
		reapProcess(relayCmd, relayDone)
	})

	unixConn, err := acceptRelayConn(ctx, listener, relayDone)
	_ = listener.Close()
	if err != nil {
		cleanupOnErr(cleanups...)
		return nil, err
	}

	sockFile, err := unixConn.File()
	_ = unixConn.Close()
	if err != nil {
		cleanupOnErr(cleanups...)
		return nil, fmt.Errorf("readerclient: dup guest socket: %w", err)
	}

	var nameRand [12]byte
	if _, err := rand.Read(nameRand[:]); err != nil {
		_ = sockFile.Close()
		cleanupOnErr(cleanups...)
		return nil, fmt.Errorf("readerclient: generate container name: %w", err)
	}
	containerName := "rzm-local-reader-" + hex.EncodeToString(nameRand[:])
	issuerHex := issuerPublicKeyHex(signer)

	dockerArgs := []string{
		"run",
		"--name", containerName,
		"-i",
		"--pull=never",
		"--platform", "linux/arm64",
		"--read-only",
		"--network=none",
		"--cap-drop=ALL",
		"--log-driver=none",
		"--security-opt=no-new-privileges:true",
		"--pids-limit=96",
		"--memory=1g",
		"--memory-swap=1g",
		"--user=65532:65532",
		"--tmpfs", "/tmp:rw,noexec,nosuid,size=128m",
		"-e", "TMPDIR=/tmp",
		"-e", "GOMEMLIMIT=640MiB",
		image,
		"--pooled",
		"--issuer", issuerHex,
	}
	dockerCmd := exec.Command("docker", dockerArgs...)
	dockerCmd.Stdin = sockFile
	dockerCmd.Stdout = sockFile
	if err := dockerCmd.Start(); err != nil {
		_ = sockFile.Close()
		cleanupOnErr(cleanups...)
		return nil, fmt.Errorf("readerclient: start docker guest: %w", err)
	}
	_ = sockFile.Close()

	dockerDone := make(chan struct{})
	go func() {
		_ = dockerCmd.Wait()
		close(dockerDone)
	}()

	objWriter, err := NewObjectWriter(relayInW, objectsDir)
	if err != nil {
		_ = relayInW.Close()
		_ = relayOutR.Close()
		_ = removeContainer(containerName)
		reapProcess(dockerCmd, dockerDone)
		reapProcess(relayCmd, relayDone)
		_ = os.RemoveAll(tempRoot)
		return nil, err
	}
	stream := NewObjectStream(relayOutR, objWriter)

	var teardownOnce sync.Once
	var teardownErr error
	teardown := func() error {
		teardownOnce.Do(func() {
			var errs []error
			_ = stream.Close()
			reapProcess(relayCmd, relayDone)
			if !waitChan(dockerDone, processReapTimeout) {
				if err := removeContainer(containerName); err != nil {
					errs = append(errs, err)
				}
				reapProcess(dockerCmd, dockerDone)
			}
			if err := removeContainer(containerName); err != nil {
				errs = append(errs, err)
			}
			if err := os.RemoveAll(tempRoot); err != nil {
				errs = append(errs, fmt.Errorf("readerclient: remove temp dir: %w", err))
			}
			teardownErr = errors.Join(errs...)
		})
		return teardownErr
	}

	aliveProbe := func() bool {
		select {
		case <-relayDone:
			return false
		case <-dockerDone:
			return false
		default:
			return true
		}
	}

	client, err := newClient(ctx, stream, signer, clientOptions{
		prebootStart: started,
		aliveProbe:   aliveProbe,
		extraClose:   teardown,
	})
	if err != nil {
		_ = teardown()
		return nil, err
	}
	return client, nil
}

func acceptRelayConn(ctx context.Context, listener *net.UnixListener, relayDone <-chan struct{}) (*net.UnixConn, error) {
	deadline := time.Now().Add(defaultDockerAcceptTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = listener.SetDeadline(deadline)

	done := make(chan struct{})
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		select {
		case <-ctx.Done():
			_ = listener.SetDeadline(time.Now())
		case <-relayDone:
			_ = listener.SetDeadline(time.Now())
		case <-done:
		}
	}()

	conn, err := listener.AcceptUnix()
	close(done)
	<-watchDone
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		select {
		case <-relayDone:
			return nil, protocolErr("relay exited before connecting to guest socket")
		default:
		}
		return nil, fmt.Errorf("readerclient: accept relay socket: %w", err)
	}
	return conn, nil
}

func reapProcess(cmd *exec.Cmd, done <-chan struct{}) {
	if waitChan(done, processReapTimeout) {
		return
	}
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	<-done
}

func waitChan(ch <-chan struct{}, timeout time.Duration) bool {
	if timeout <= 0 {
		select {
		case <-ch:
			return true
		default:
			return false
		}
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-ch:
		return true
	case <-timer.C:
		return false
	}
}

func removeContainer(name string) error {
	var lastErr error
	for range 3 {
		err := containercleanup.Remove(name, "", nil)
		if err == nil {
			return nil
		}
		lastErr = err
		if !errors.Is(err, context.DeadlineExceeded) {
			return err
		}
	}
	return lastErr
}
