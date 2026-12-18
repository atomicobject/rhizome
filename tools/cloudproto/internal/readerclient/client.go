package readerclient

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
)

const (
	dirC2GReq    byte = 0x01
	dirG2CReply  byte = 0x02
	dirC2GCancel byte = 0x03

	maxCancelledTracked       = 64
	maxValidSeq               = (uint64(1) << 62) - 1
	defaultCancelWriteTimeout = 500 * time.Millisecond
)

type guestState uint8

const (
	stateBooted guestState = iota
	stateStarting
	stateReady
	stateFailed
	stateClosed
)

type objectStager interface {
	Publish([]byte) (string, error)
	Stats() ObjectWriterStats
}

// AttestedIdentity carries the guest's verified per-lease signing keys and
// measured bundle digest presented during OpAssign.
type AttestedIdentity struct {
	ModelPublicKey ed25519.PublicKey
	E2EPublicKey   []byte
	BundleDigest   string
}

// RemoteAttestParams carries the guest's OpAssign attestation document and E2E
// identity commitment to the remote Key Issuer so the Issuer itself verifies
// Nitro attestation, the E2E commitment signature, and the attested VM keys
// before signing OpChallenge or OpOpen.
type RemoteAttestParams struct {
	SessionBinding     readerwire.SessionBinding
	Document           []byte
	PublicKey          []byte
	ModelPublicKey     ed25519.PublicKey
	E2EPublicKey       []byte
	BundleDigest       string
	E2EAttestSignature []byte
}

// TranscriptSigner signs pooled-guest handshake transcripts remotely on behalf
// of the Key Issuer so an untrusted Router never holds the Issuer private key.
type TranscriptSigner interface {
	SignAssign(ctx context.Context, params readerwire.AssignParamsV2) ([]byte, error)
	VerifyAndAttest(ctx context.Context, params RemoteAttestParams) error
	SignChallenge(ctx context.Context, params readerwire.ChallengeParamsV2) ([]byte, error)
	SignOpen(ctx context.Context, params readerwire.OpenParamsV2, identity AttestedIdentity) ([]byte, error)
}

type clientOptions struct {
	grantTTL           time.Duration
	cancelWriteTimeout time.Duration
	clock              func() time.Time
	maxConcurrent      int
	prebootStart       time.Time
	aliveProbe         func() bool
	extraClose         func() error
	remoteSigner       TranscriptSigner
}

type pendingRequest struct {
	seq       uint64
	operation string
	reqDigest [32]byte
	reqNonce  [16]byte
	done      chan struct{}
	reply     hosted.Reply
	err       error
}

type cancelledMeta struct {
	reqDigest [32]byte
	reqNonce  [16]byte
}

// Client implements hosted.Guest over a framed confidential v2 pooled-guest stream.
type Client struct {
	stream  io.ReadWriteCloser
	stager  objectStager
	clock   func() time.Time
	maxConc int
	slots   chan struct{}

	aliveProbe     func() bool
	extraClose     func() error
	extraCloseOnce sync.Once
	extraCloseErr  error

	fingerprintHex string
	fingerprint    [32]byte
	challengeHex   string
	challenge      [32]byte

	writeSem        chan struct{}
	closeStreamOnce sync.Once
	closeStreamErr  error

	mu                 sync.Mutex
	grantTTL           time.Duration
	cancelWriteTimeout time.Duration
	state              guestState
	closing            bool
	closedCh           chan struct{}
	closedChOnce       sync.Once
	fenceErr           error

	signer       []byte
	remoteSigner TranscriptSigner
	modelKey     ed25519.PublicKey
	e2ePubKey    []byte
	bundleDigest string
	binding      readerwire.SessionBinding
	keys         readerwire.PooledSessionKeys
	sessionNonce [32]byte

	seq                    uint64
	cancelSeq              uint64
	pending                map[uint64]*pendingRequest
	cancelled              map[uint64]cancelledMeta
	e2ePendingHandshakes   map[string]*pendingE2EHandshake
	e2eCancelledHandshakes map[string]struct{}
	e2ePendingRequests     map[e2eReqKey]*pendingE2ERequest
	e2eCancelled           map[e2eReqKey]struct{}

	readerDone chan struct{}
	metrics    hosted.Metrics
	lastQuery  time.Duration
}

var _ hosted.Guest = (*Client)(nil)

// New attaches to an already-booted pooled guest stream, validates its hello frame,
// and returns a hosted.Guest. Boot ctx cancellation stops taking effect once New returns.
func New(ctx context.Context, stream io.ReadWriteCloser, signer ed25519.PrivateKey) (hosted.Guest, error) {
	return newClient(ctx, stream, signer, clientOptions{})
}

// NewWithRemoteIssuer attaches to an already-booted pooled guest stream using a
// remote Key Issuer to sign handshake transcripts. Legacy non-E2E Request calls
// are disabled because no local Issuer private key is held.
func NewWithRemoteIssuer(ctx context.Context, stream io.ReadWriteCloser, issuer TranscriptSigner) (hosted.Guest, error) {
	if issuer == nil {
		return nil, fmt.Errorf("%w: remote transcript signer is required", ErrInvalidInput)
	}
	return newClient(ctx, stream, nil, clientOptions{remoteSigner: issuer})
}

func newClient(ctx context.Context, stream io.ReadWriteCloser, signer ed25519.PrivateKey, opts clientOptions) (*Client, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if stream == nil {
		return nil, fmt.Errorf("%w: stream is required", ErrInvalidInput)
	}
	if opts.remoteSigner == nil && len(signer) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("%w: signer must be a 64-byte Ed25519 private key", ErrInvalidInput)
	}
	if opts.remoteSigner != nil && len(signer) != 0 {
		return nil, fmt.Errorf("%w: cannot combine local signer with remote transcript signer", ErrInvalidInput)
	}
	grantTTL := opts.grantTTL
	if grantTTL == 0 {
		grantTTL = readerwire.DefaultGrantTTL
	}
	if grantTTL <= 0 || grantTTL > readerwire.MaxGrantTTL {
		return nil, fmt.Errorf("%w: grant TTL out of bounds", ErrInvalidInput)
	}
	cancelWriteTimeout := opts.cancelWriteTimeout
	if cancelWriteTimeout == 0 {
		cancelWriteTimeout = defaultCancelWriteTimeout
	}
	if cancelWriteTimeout < 0 {
		return nil, fmt.Errorf("%w: cancel write timeout must be non-negative", ErrInvalidInput)
	}
	clockFn := opts.clock
	if clockFn == nil {
		clockFn = time.Now
	}
	maxConc := opts.maxConcurrent
	if maxConc == 0 {
		maxConc = readerwire.MaxConcurrentRequests
	}
	if maxConc < 1 || maxConc > readerwire.MaxConcurrentRequests {
		return nil, fmt.Errorf("%w: max concurrent out of bounds", ErrInvalidInput)
	}
	started := opts.prebootStart
	if started.IsZero() {
		started = time.Now()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	var signerCopy []byte
	if len(signer) == ed25519.PrivateKeySize {
		signerCopy = make([]byte, ed25519.PrivateKeySize)
		copy(signerCopy, signer)
	}

	stager, _ := stream.(objectStager)
	c := &Client{
		stream:                 stream,
		stager:                 stager,
		grantTTL:               grantTTL,
		cancelWriteTimeout:     cancelWriteTimeout,
		clock:                  clockFn,
		maxConc:                maxConc,
		slots:                  make(chan struct{}, maxConc),
		writeSem:               make(chan struct{}, 1),
		aliveProbe:             opts.aliveProbe,
		extraClose:             opts.extraClose,
		state:                  stateBooted,
		closedCh:               make(chan struct{}),
		signer:                 signerCopy,
		remoteSigner:           opts.remoteSigner,
		pending:                make(map[uint64]*pendingRequest),
		cancelled:              make(map[uint64]cancelledMeta),
		e2ePendingHandshakes:   make(map[string]*pendingE2EHandshake),
		e2eCancelledHandshakes: make(map[string]struct{}),
		e2ePendingRequests:     make(map[e2eReqKey]*pendingE2ERequest),
		e2eCancelled:           make(map[e2eReqKey]struct{}),
	}

	stopWatch := watchContext(ctx, func() {
		_ = c.closeStream()
	})
	hello, err := readJSONObject(stream, MaxControlFrameBytes)
	cancelled := stopWatch()
	if cancelled {
		c.zeroSecretsLocked()
		_ = c.closeStream()
		return nil, ctx.Err()
	}
	if err != nil {
		c.zeroSecretsLocked()
		return nil, err
	}
	if err := checkOuterV2(hello, readerwire.OpHello); err != nil {
		c.zeroSecretsLocked()
		return nil, err
	}
	fpHex, fpBytes, err := hello.reqHex32("fingerprint")
	if err != nil {
		c.zeroSecretsLocked()
		return nil, err
	}
	chHex, chBytes, err := hello.reqHex32("challenge")
	if err != nil {
		c.zeroSecretsLocked()
		return nil, err
	}
	c.fingerprintHex = fpHex
	c.fingerprint = fpBytes
	c.challengeHex = chHex
	c.challenge = chBytes
	c.metrics.Preboot = time.Since(started)
	return c, nil
}

// watchContext invokes onCancel at most once if ctx finishes before the returned
// stop function runs. The returned stop function is idempotent and reports true
// if cancellation triggered before stop completed.
func watchContext(ctx context.Context, onCancel func()) func() bool {
	if ctx == nil || ctx.Done() == nil {
		return func() bool { return false }
	}
	var (
		stopOnce  sync.Once
		cancelled bool
	)
	done := make(chan struct{})
	stopAfter := context.AfterFunc(ctx, func() {
		defer close(done)
		onCancel()
	})
	return func() bool {
		stopOnce.Do(func() {
			if !stopAfter() {
				<-done
				cancelled = true
			}
		})
		return cancelled
	}
}

func (c *Client) Recipient() (fingerprint, challenge string) {
	return c.fingerprintHex, c.challengeHex
}

func (c *Client) Alive() bool {
	if c.aliveProbe != nil && !c.aliveProbe() {
		return false
	}
	c.mu.Lock()
	alive := c.state != stateFailed && c.state != stateClosed
	c.mu.Unlock()
	return alive
}

func (c *Client) Metrics() hosted.Metrics {
	c.mu.Lock()
	m := c.metrics
	c.mu.Unlock()
	return m
}

func (c *Client) Open(ctx context.Context, assign hosted.Assignment, check hosted.Authorize) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := validateAssignment(assign, check); err != nil {
		return err
	}

	c.mu.Lock()
	if c.state != stateBooted {
		st := c.state
		c.mu.Unlock()
		if st == stateFailed || st == stateClosed {
			return disconnectedErr(stateErr("pooled guest open may only be called once"))
		}
		return stateErr("pooled guest open may only be called once")
	}
	c.state = stateStarting
	c.mu.Unlock()

	stopWatch := watchContext(ctx, func() {
		c.fence(ctx.Err())
	})

	err := c.startHandshake(ctx, assign, check, stopWatch)
	if err != nil {
		c.fence(err)
		return err
	}
	return nil
}

func validateAssignment(assign hosted.Assignment, check hosted.Authorize) error {
	if readerwire.ValidateLabel(assign.Run) != nil ||
		readerwire.ValidateLabel(assign.Vault) != nil ||
		readerwire.ValidateLabel(assign.Revision) != nil ||
		readerwire.ValidateLabel(assign.Lease) != nil {
		return fmt.Errorf("%w: invalid assignment label", ErrInvalidInput)
	}
	if assign.Generation < 0 {
		return fmt.Errorf("%w: generation must be non-negative", ErrInvalidInput)
	}
	if len(assign.Ciphertext) == 0 || len(assign.Ciphertext) > MaxObjectBytes {
		return fmt.Errorf("%w: ciphertext size out of bounds", ErrInvalidInput)
	}
	if assign.Attest == nil || assign.Wrap == nil || check == nil {
		return fmt.Errorf("%w: attest, wrap, and authorize callbacks are required", ErrInvalidInput)
	}
	return nil
}
