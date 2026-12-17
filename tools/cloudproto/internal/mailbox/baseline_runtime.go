package mailbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/containercleanup"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func (b *Baseline) openRuntime(
	ctx context.Context,
	assign hosted.Assignment,
	vaultKey [32]byte,
	ct []byte,
	check hosted.Authorize,
) error {
	if err := check(ctx); err != nil {
		return err
	}

	openStart := time.Now()
	resetStart := time.Now()
	if _, err := b.box.Reset(ctx); err != nil {
		return err
	}
	bootResetDur := time.Since(resetStart)

	spawnStart := time.Now()
	if err := b.startGuestAndRelay(); err != nil {
		return err
	}
	guestSpawnDur := time.Since(spawnStart)

	watchCtx, cancelWatch := b.watchProcesses(ctx)
	defer cancelWatch()

	client, err := NewClient(ClientConfig{
		Mailbox:         b.box,
		Signer:          b.signer,
		PrebootDuration: b.prebootDur,
	})
	if err != nil {
		return err
	}

	assign.Ciphertext = ct
	assign.Attest = VerifyTestAttest(make(map[[32]byte]struct{}))
	assign.Wrap = WrapTestOAEP(vaultKey)
	if err := client.Open(watchCtx, assign, check); err != nil {
		_ = client.Close()
		return err
	}
	if len(b.mockS3.ForbiddenOps()) != 0 {
		_ = client.Close()
		return fmt.Errorf("%w: forbidden S3 operations detected during baseline open", ErrProtocol)
	}

	fp, _ := client.Recipient()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state == baselineClosed {
		_ = client.Close()
		return hosted.ErrDisconnected
	}
	b.client = client
	b.recipientFP = fp
	b.bootResetDur = bootResetDur
	b.guestSpawnDur = guestSpawnDur
	b.wallOpenDur = time.Since(openStart)
	b.ciphertext = nil
	b.state = baselineReady
	return nil
}

func (b *Baseline) startGuestAndRelay() error {
	b.mu.Lock()
	closed := b.state == baselineClosed
	b.mu.Unlock()
	if closed {
		return hosted.ErrDisconnected
	}

	suffix, err := randomHex(6)
	if err != nil {
		return err
	}
	containerName := "rzm-cmp-" + suffix

	stdinR, stdinW, err := os.Pipe()
	if err != nil {
		return fmt.Errorf("mailbox: create guest stdin pipe: %w", err)
	}
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		_ = stdinR.Close()
		_ = stdinW.Close()
		return fmt.Errorf("mailbox: create guest stdout pipe: %w", err)
	}

	guestStderr := newCappedStderr(maxStderrCapture)
	guestCmd := exec.Command("docker",
		"run", "--rm", "-i", "--pull=never", "--platform", "linux/arm64",
		"--name", containerName,
		"--read-only", "--network=none", "--cap-drop=ALL", "--log-driver=none",
		"--security-opt=no-new-privileges:true", "--pids-limit=96",
		"--user=65532:65532", "--memory=1g", "--memory-swap=1g",
		"-e", "GOMEMLIMIT=640MiB",
		"--tmpfs", "/tmp:rw,noexec,nosuid,size=128m", "-e", "TMPDIR=/tmp",
		b.image, "--vault", b.vault, "--issuer", b.issuerHex,
	)
	guestCmd.Stdin = stdinR
	guestCmd.Stdout = stdoutW
	guestCmd.Stderr = guestStderr

	if err := guestCmd.Start(); err != nil {
		_ = stdinR.Close()
		_ = stdinW.Close()
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		return fmt.Errorf("mailbox: start docker guest: %w", err)
	}
	// Close child-owned pipe ends immediately so guest exit produces clean EOF without racing Wait.
	_ = stdinR.Close()
	_ = stdoutW.Close()

	guestDone := make(chan struct{})
	go func() {
		err := guestCmd.Wait()
		b.mu.Lock()
		b.guestErr = err
		b.mu.Unlock()
		close(guestDone)
	}()

	bridgeDone := make(chan struct{})
	b.mu.Lock()
	b.containerName = containerName
	b.guestCmd = guestCmd
	b.guestStdin = stdinW
	b.guestDone = guestDone
	b.guestStderr = guestStderr
	b.bridgeDone = bridgeDone
	b.mu.Unlock()

	go func() {
		defer close(bridgeDone)
		defer func() { _ = stdoutR.Close() }()
		bridgeUnixToGuest(
			b.listener, stdinW, stdoutR,
			func(conn net.Conn) bool {
				b.mu.Lock()
				defer b.mu.Unlock()
				if b.state == baselineClosed || b.state == baselineFailed {
					return false
				}
				b.bridgeConn = conn
				return true
			},
			func(conn net.Conn) {
				b.mu.Lock()
				if b.bridgeConn == conn {
					b.bridgeConn = nil
				}
				b.mu.Unlock()
			},
		)
	}()

	b.mu.Lock()
	closed = b.state == baselineClosed
	b.mu.Unlock()
	if closed {
		return hosted.ErrDisconnected
	}

	relayStderr := newCappedStderr(maxStderrCapture)
	relayCmd := exec.Command(b.relayPath,
		"--vault", b.vault,
		"--issuer", b.issuerHex,
		"--bucket", MockBucket,
		"--region", MockRegion,
		"--s3-endpoint", b.mockS3.EndpointURL(),
		"--socket", b.sockPath,
		"--poll-initial", BaselinePollInitial.String(),
		"--poll-max", BaselinePollMax.String(),
		"--bind-timeout", "60s",
		"--idle-timeout", "1800s",
		"--exchange-timeout", "60s",
		"--max-lifetime", "1800s",
		"--max-requests", "200000",
		"--max-frames", "50000",
		"--socket-dial-timeout", "30s",
	)
	relayCmd.Env = []string{
		"AWS_ACCESS_KEY_ID=" + RelayAccessKey,
		"AWS_SECRET_ACCESS_KEY=" + RelaySecretKey,
		"AWS_EC2_METADATA_DISABLED=true",
	}
	relayCmd.Stdout = io.Discard
	relayCmd.Stderr = relayStderr
	if err := relayCmd.Start(); err != nil {
		return fmt.Errorf("mailbox: start host relay: %w", err)
	}

	relayDone := make(chan struct{})
	go func() {
		err := relayCmd.Wait()
		b.mu.Lock()
		b.relayErr = err
		b.mu.Unlock()
		close(relayDone)
	}()

	b.mu.Lock()
	b.relayCmd = relayCmd
	b.relayDone = relayDone
	b.relayStderr = relayStderr
	b.mu.Unlock()
	return nil
}

func (b *Baseline) stopRuntime() error {
	b.mu.Lock()
	client := b.client
	b.client = nil
	relayCmd := b.relayCmd
	relayDone := b.relayDone
	b.relayCmd = nil
	guestCmd := b.guestCmd
	guestStdin := b.guestStdin
	guestDone := b.guestDone
	containerName := b.containerName
	b.guestCmd = nil
	b.guestStdin = nil
	b.containerName = ""
	conn := b.bridgeConn
	b.bridgeConn = nil
	bridgeDone := b.bridgeDone
	b.bridgeDone = nil
	b.mu.Unlock()

	var errs []error
	if client != nil {
		_ = client.Close()
	}
	if relayCmd != nil && relayCmd.Process != nil && channelOpen(relayDone) {
		_ = relayCmd.Process.Signal(syscall.SIGTERM)
		if !waitClosed(relayDone, 5*time.Second) {
			_ = relayCmd.Process.Kill()
			_ = waitClosed(relayDone, 5*time.Second)
		}
	}
	if conn != nil {
		_ = conn.Close()
	}
	if b.listener != nil {
		_ = b.listener.Close()
	}
	if guestStdin != nil {
		_ = guestStdin.Close()
	}
	if guestDone != nil {
		if !waitClosed(guestDone, 10*time.Second) {
			if containerName != "" {
				if err := containercleanup.Remove(containerName, "", nil); err != nil {
					errs = append(errs, err)
				}
			}
			if guestCmd != nil && guestCmd.Process != nil && channelOpen(guestDone) {
				_ = guestCmd.Process.Kill()
				_ = waitClosed(guestDone, 5*time.Second)
			}
		} else if containerName != "" {
			if err := containercleanup.Remove(containerName, "", nil); err != nil {
				errs = append(errs, err)
			}
		}
	}
	if bridgeDone != nil {
		_ = waitClosed(bridgeDone, 5*time.Second)
	}
	return errors.Join(errs...)
}

func (b *Baseline) watchProcesses(ctx context.Context) (context.Context, context.CancelFunc) {
	b.mu.Lock()
	guestDone := b.guestDone
	relayDone := b.relayDone
	b.mu.Unlock()

	watchCtx, cancel := context.WithCancelCause(ctx)
	stop := make(chan struct{})
	go func() {
		select {
		case <-stop:
		case <-ctx.Done():
		case <-relayDone:
			cancel(fmt.Errorf("%w: V1 relay exited unexpectedly", hosted.ErrDisconnected))
		case <-guestDone:
			cancel(fmt.Errorf("%w: V1 Docker guest exited unexpectedly", hosted.ErrDisconnected))
		}
	}()
	return watchCtx, func() {
		close(stop)
		cancel(nil)
	}
}

func channelOpen(ch <-chan struct{}) bool {
	if ch == nil {
		return false
	}
	select {
	case <-ch:
		return false
	default:
		return true
	}
}

func waitClosed(ch <-chan struct{}, d time.Duration) bool {
	if ch == nil {
		return true
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ch:
		return true
	case <-timer.C:
		return false
	}
}
