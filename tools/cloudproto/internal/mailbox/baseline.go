package mailbox

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
)

type baselineState uint8

const (
	baselinePrestaged baselineState = iota
	baselineOpening
	baselineReady
	baselineFailed
	baselineClosed
)

type BaselineMetrics struct {
	Preboot          time.Duration
	BootReset        time.Duration
	GuestSpawn       time.Duration
	WallOpen         time.Duration
	GuestOpen        time.Duration
	PeakRSSKiB       int64
	ObjectBytes      int64
	ForbiddenS3Ops   int
	GuestStderrBytes int
	RelayStderrBytes int
	Mailbox          MailboxMetrics
}

// Baseline runs the legacy v1 Docker cloudguest behind the host Go relay and
// loopback StrictMockS3 while satisfying hosted.Guest.
type Baseline struct {
	relayPath     string
	image         string
	vault         string
	revision      string
	ciphertextSHA [32]byte
	ciphertextLen int
	signer        ed25519.PrivateKey
	issuerHex     string
	mockS3        *StrictMockS3
	store         *LoopbackStore
	box           *Mailbox
	sockDir       string
	sockPath      string
	listener      net.Listener
	prebootDur    time.Duration

	mu            sync.Mutex
	state         baselineState
	key           [32]byte
	ciphertext    []byte
	client        *Client
	containerName string
	guestCmd      *exec.Cmd
	guestStdin    io.WriteCloser
	guestDone     chan struct{}
	guestErr      error
	relayCmd      *exec.Cmd
	relayDone     chan struct{}
	relayErr      error
	bridgeConn    net.Conn
	bridgeDone    chan struct{}
	guestStderr   *cappedStderr
	relayStderr   *cappedStderr
	bootResetDur  time.Duration
	guestSpawnDur time.Duration
	wallOpenDur   time.Duration
	recipientFP   string
	closeOnce     sync.Once
	closeErr      error
}

func NewBaseline(
	ctx context.Context,
	artifactsDir, image, vault, revision string,
	key [32]byte,
	ciphertext []byte,
) (hosted.Guest, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	relayPath, err := validateBaselineArtifacts(artifactsDir)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(image) == "" || strings.HasPrefix(image, "-") || strings.ContainsAny(image, " \t\r\n\x00") {
		return nil, fmt.Errorf("%w: image must be a valid Docker image reference", ErrInvalidInput)
	}
	if err := ValidateVault(vault); err != nil {
		return nil, err
	}
	if err := readerwire.ValidateLabel(revision); err != nil {
		return nil, fmt.Errorf("%w: invalid revision", ErrInvalidInput)
	}
	if len(ciphertext) == 0 || len(ciphertext) > MaxCiphertextBytes {
		return nil, fmt.Errorf("%w: ciphertext size out of bounds", ErrInvalidInput)
	}

	prepStart := time.Now()
	mockS3, err := NewStrictMockS3(MockBucket, vault)
	if err != nil {
		return nil, err
	}
	store, err := NewLoopbackStore(mockS3.EndpointURL(), DriverAccessKey, 60*time.Second)
	if err != nil {
		_ = mockS3.Close()
		return nil, err
	}
	box, err := NewMailbox(MailboxConfig{
		Store:               store,
		Bucket:              MockBucket,
		Vault:               vault,
		Timeout:             60 * time.Second,
		BindTimeout:         60 * time.Second,
		PollInterval:        BaselineMailboxPollInterval,
		MaxPollInterval:     BaselineMailboxMaxPollInterval,
		MaxRequests:         200000,
		MaxPollsPerExchange: 2500,
	})
	if err != nil {
		store.Close()
		_ = mockS3.Close()
		return nil, err
	}
	if _, err := box.PublishChunks(ctx, ciphertext, DefaultChunkBytes); err != nil {
		store.Close()
		_ = mockS3.Close()
		return nil, err
	}

	_, signer, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		store.Close()
		_ = mockS3.Close()
		return nil, fmt.Errorf("mailbox: generate baseline signer: %w", err)
	}
	issuerHex, err := IssuerPublicKeyHex(signer)
	if err != nil {
		store.Close()
		_ = mockS3.Close()
		return nil, err
	}

	// Place Unix socket under /tmp so macOS sockaddr_un path limits never trip.
	sockDir, err := os.MkdirTemp("/tmp", "rzm-cmp-")
	if err != nil {
		store.Close()
		_ = mockS3.Close()
		return nil, fmt.Errorf("mailbox: create baseline socket dir: %w", err)
	}
	if err := os.Chmod(sockDir, 0o700); err != nil {
		_ = os.RemoveAll(sockDir)
		store.Close()
		_ = mockS3.Close()
		return nil, err
	}
	sockPath := filepath.Join(sockDir, "reader.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		_ = os.RemoveAll(sockDir)
		store.Close()
		_ = mockS3.Close()
		return nil, fmt.Errorf("mailbox: listen baseline unix socket: %w", err)
	}

	return &Baseline{
		relayPath:     relayPath,
		image:         image,
		vault:         vault,
		revision:      revision,
		ciphertextSHA: sha256.Sum256(ciphertext),
		ciphertextLen: len(ciphertext),
		signer:        signer,
		issuerHex:     issuerHex,
		mockS3:        mockS3,
		store:         store,
		box:           box,
		sockDir:       sockDir,
		sockPath:      sockPath,
		listener:      ln,
		prebootDur:    time.Since(prepStart),
		state:         baselinePrestaged,
		key:           key,
		ciphertext:    append([]byte(nil), ciphertext...),
	}, nil
}

func (b *Baseline) Recipient() (fingerprint, challenge string) {
	b.mu.Lock()
	fp := b.recipientFP
	b.mu.Unlock()
	return fp, b.box.Challenge()
}

func (b *Baseline) Alive() bool {
	b.mu.Lock()
	st := b.state
	client := b.client
	guestDone := b.guestDone
	relayDone := b.relayDone
	b.mu.Unlock()

	switch st {
	case baselinePrestaged:
		return true
	case baselineReady:
		return client != nil && client.Alive() && channelOpen(guestDone) && channelOpen(relayDone)
	case baselineOpening:
		return (guestDone == nil || channelOpen(guestDone)) && (relayDone == nil || channelOpen(relayDone))
	default:
		return false
	}
}

func (b *Baseline) Open(ctx context.Context, assign hosted.Assignment, check hosted.Authorize) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if check == nil {
		return fmt.Errorf("%w: authorize callback is required", ErrInvalidInput)
	}
	resolved, err := b.resolveAssignment(assign)
	if err != nil {
		return err
	}

	b.mu.Lock()
	if b.state != baselinePrestaged {
		b.mu.Unlock()
		return fmt.Errorf("%w: baseline open may only be called once", ErrState)
	}
	b.state = baselineOpening
	ct := b.ciphertext
	vaultKey := b.key
	b.mu.Unlock()

	err = b.openRuntime(ctx, resolved, vaultKey, ct, check)
	if err != nil {
		b.mu.Lock()
		if b.state == baselineOpening {
			b.state = baselineFailed
		}
		b.ciphertext = nil
		b.mu.Unlock()
		_ = b.stopRuntime()
		return err
	}
	return nil
}

func (b *Baseline) Request(ctx context.Context, subject, operation, value string, check hosted.Authorize) (hosted.Reply, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if check == nil {
		return hosted.Reply{}, fmt.Errorf("%w: authorize callback is required", ErrInvalidInput)
	}

	b.mu.Lock()
	st := b.state
	client := b.client
	guestDone := b.guestDone
	relayDone := b.relayDone
	b.mu.Unlock()

	if st != baselineReady || client == nil || !channelOpen(guestDone) || !channelOpen(relayDone) {
		return hosted.Reply{}, fmt.Errorf("%w: baseline reader is not ready", hosted.ErrDisconnected)
	}

	watchCtx, cancelWatch := b.watchProcesses(ctx)
	defer cancelWatch()

	reply, err := client.Request(watchCtx, subject, operation, value, check)
	if err != nil {
		if (!channelOpen(guestDone) || !channelOpen(relayDone)) && !errors.Is(err, hosted.ErrDisconnected) {
			return hosted.Reply{}, fmt.Errorf("%w: %w", hosted.ErrDisconnected, err)
		}
		return hosted.Reply{}, err
	}
	return reply, nil
}

func (b *Baseline) Metrics() hosted.Metrics {
	b.mu.Lock()
	client := b.client
	b.mu.Unlock()
	if client != nil {
		return client.Metrics()
	}
	return hosted.Metrics{
		Preboot:     b.prebootDur,
		ObjectBytes: b.box.Metrics().RelayObjectBytes,
	}
}

func (b *Baseline) BaselineMetrics() BaselineMetrics {
	b.mu.Lock()
	client := b.client
	bootReset := b.bootResetDur
	guestSpawn := b.guestSpawnDur
	wallOpen := b.wallOpenDur
	guestErr := b.guestStderr
	relayErr := b.relayStderr
	b.mu.Unlock()

	hm := b.Metrics()
	mbMetrics := b.box.Metrics()
	if client != nil {
		mbMetrics = client.MailboxMetrics()
	}
	return BaselineMetrics{
		Preboot:          b.prebootDur,
		BootReset:        bootReset,
		GuestSpawn:       guestSpawn,
		WallOpen:         wallOpen,
		GuestOpen:        hm.Open,
		PeakRSSKiB:       hm.PeakRSSKiB,
		ObjectBytes:      hm.ObjectBytes,
		ForbiddenS3Ops:   len(b.mockS3.ForbiddenOps()),
		GuestStderrBytes: guestErr.TotalBytes(),
		RelayStderrBytes: relayErr.TotalBytes(),
		Mailbox:          mbMetrics,
	}
}

func (b *Baseline) Close() error {
	b.closeOnce.Do(func() {
		b.mu.Lock()
		b.state = baselineClosed
		readerwire.ZeroBytes(b.key[:])
		readerwire.ZeroBytes(b.signer)
		b.ciphertext = nil
		b.mu.Unlock()

		var errs []error
		if err := b.stopRuntime(); err != nil {
			errs = append(errs, err)
		}
		if b.listener != nil {
			_ = b.listener.Close()
		}
		b.store.Close()
		if err := b.mockS3.Close(); err != nil {
			errs = append(errs, err)
		}
		if b.sockDir != "" {
			if err := os.RemoveAll(b.sockDir); err != nil {
				errs = append(errs, err)
			}
		}
		b.closeErr = errors.Join(errs...)
	})
	return b.closeErr
}

func (b *Baseline) ExtraMetrics() map[string]any {
	m := b.BaselineMetrics()
	return map[string]any{
		"ready_vm_hit": false, "forbidden_s3_ops": m.ForbiddenS3Ops,
		"guest_spawn_ms":        float64(m.GuestSpawn.Microseconds()) / 1000,
		"relay_object_fetch_ms": m.Mailbox.RelayObjectFetchMS,
		"s3_gets":               m.Mailbox.S3Gets, "s3_puts": m.Mailbox.S3Puts,
		"relay_stderr_bytes": m.RelayStderrBytes, "guest_stderr_bytes": m.GuestStderrBytes,
	}
}
