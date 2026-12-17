package mailbox

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/confidential"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

type ClientConfig struct {
	Mailbox         *Mailbox
	Signer          ed25519.PrivateKey
	GrantTTL        time.Duration
	ChunkSize       int
	Clock           func() time.Time
	Canaries        [][]byte
	AutoReset       bool
	AutoPublish     bool
	PrebootDuration time.Duration
}

type clientState uint8

const (
	clientNew clientState = iota
	clientOpening
	clientReady
	clientFailed
	clientClosed
)

// Client is the production v1 mailbox reader implementing hosted.Guest over
// any typed ObjectStore-backed Mailbox and dynamic hosted.Assignment callbacks.
type Client struct {
	mailbox         *Mailbox
	signer          ed25519.PrivateKey
	issuerHex       string
	grantTTL        time.Duration
	chunkSize       int
	clock           func() time.Time
	canaries        [][]byte
	autoReset       bool
	autoPublish     bool
	prebootDuration time.Duration

	mu       sync.Mutex
	state    clientState
	session  *Session
	seenKeys map[[32]byte]struct{}
}

func NewClient(cfg ClientConfig) (*Client, error) {
	if cfg.Mailbox == nil {
		return nil, fmt.Errorf("%w: mailbox is required", ErrInvalidInput)
	}
	issuerHex, err := IssuerPublicKeyHex(cfg.Signer)
	if err != nil {
		return nil, err
	}
	chunkSize := defaultInt(cfg.ChunkSize, DefaultChunkBytes)
	if chunkSize <= 0 || chunkSize > MaxChunkBytes {
		return nil, fmt.Errorf("%w: chunk size out of bounds", ErrInvalidInput)
	}
	grantTTL := defaultDuration(cfg.GrantTTL, confidential.DefaultGrantTTL)
	if grantTTL <= 0 || grantTTL > confidential.MaxGrantTTL {
		return nil, fmt.Errorf("%w: grant TTL out of bounds", ErrInvalidInput)
	}

	signerCopy := append(ed25519.PrivateKey(nil), cfg.Signer...)
	var canaries [][]byte
	for _, c := range cfg.Canaries {
		if len(c) > 0 {
			canaries = append(canaries, append([]byte(nil), c...))
		}
	}
	return &Client{
		mailbox:         cfg.Mailbox,
		signer:          signerCopy,
		issuerHex:       issuerHex,
		grantTTL:        grantTTL,
		chunkSize:       chunkSize,
		clock:           cfg.Clock,
		canaries:        canaries,
		autoReset:       cfg.AutoReset,
		autoPublish:     cfg.AutoPublish,
		prebootDuration: cfg.PrebootDuration,
		state:           clientNew,
		seenKeys:        make(map[[32]byte]struct{}),
	}, nil
}

func (c *Client) Mailbox() *Mailbox              { return c.mailbox }
func (c *Client) IssuerPublicKeyHex() string     { return c.issuerHex }
func (c *Client) MailboxMetrics() MailboxMetrics { return c.mailbox.Metrics() }

func (c *Client) Session() *Session {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.session
}

func (c *Client) Recipient() (fingerprint, challenge string) {
	c.mu.Lock()
	sess := c.session
	c.mu.Unlock()
	if sess != nil {
		fingerprint = sess.RecipientKeyHashHex()
	}
	return fingerprint, c.mailbox.Challenge()
}

func (c *Client) Alive() bool {
	c.mu.Lock()
	st, sess := c.state, c.session
	c.mu.Unlock()
	if st == clientClosed || st == clientFailed || c.mailbox.Broken() {
		return false
	}
	if st == clientReady {
		return sess != nil && sess.Ready()
	}
	return true
}

func (c *Client) Open(ctx context.Context, assign hosted.Assignment, check hosted.Authorize) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if check == nil || assign.Attest == nil || assign.Wrap == nil {
		return fmt.Errorf("%w: authorize, Attest, and Wrap callbacks are required", ErrInvalidInput)
	}
	if assign.Generation < 0 {
		return fmt.Errorf("%w: assignment generation must be non-negative", ErrInvalidInput)
	}
	vault := assign.Vault
	if vault == "" {
		vault = c.mailbox.Vault()
	}
	if vault != c.mailbox.Vault() {
		return fmt.Errorf("%w: assignment vault does not match mailbox vault", ErrInvalidInput)
	}
	if len(assign.Ciphertext) == 0 || len(assign.Ciphertext) > MaxCiphertextBytes {
		return fmt.Errorf("%w: assignment ciphertext size out of bounds", ErrInvalidInput)
	}

	c.mu.Lock()
	if c.state != clientNew {
		c.mu.Unlock()
		return fmt.Errorf("%w: client open may only be called once", ErrState)
	}
	c.state = clientOpening
	c.mu.Unlock()

	err := c.openOnce(ctx, assign, vault, check)

	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		if c.state == clientOpening {
			c.state = clientFailed
		}
		return err
	}
	if c.state == clientClosed {
		if c.session != nil {
			_ = c.session.Close()
		}
		return hosted.ErrDisconnected
	}
	c.state = clientReady
	return nil
}

func (c *Client) openOnce(ctx context.Context, assign hosted.Assignment, vault string, check hosted.Authorize) error {
	if err := check(ctx); err != nil {
		return err
	}
	if c.autoPublish {
		if _, err := c.mailbox.PublishChunks(ctx, assign.Ciphertext, c.chunkSize); err != nil {
			return err
		}
	}
	if c.autoReset {
		if _, err := c.mailbox.Reset(ctx); err != nil {
			return err
		}
	}

	sess, err := NewSession(SessionConfig{
		Vault:      vault,
		Revision:   assign.Revision,
		Run:        assign.Run,
		Lease:      assign.Lease,
		Generation: uint64(assign.Generation),
		SigningKey: c.signer,
		GrantTTL:   c.grantTTL,
		ChunkSize:  c.chunkSize,
		Clock:      c.clock,
	})
	if err != nil {
		return err
	}

	var (
		regMu        sync.Mutex
		verifiedDoc  []byte
		challenged   bool
		releasedKey  bool
		attestPassed bool
	)
	guardedAttest := func(ctx context.Context, nonce, document, publicKey []byte) error {
		if err := assign.Attest(ctx, nonce, document, publicKey); err != nil {
			return err
		}
		fp := sha256.Sum256(publicKey)
		regMu.Lock()
		defer regMu.Unlock()
		if _, seen := c.seenKeys[fp]; seen || attestPassed {
			return fmt.Errorf("%w: repeated recipient registration", ErrAuthentication)
		}
		c.seenKeys[fp] = struct{}{}
		verifiedDoc = append([]byte(nil), document...)
		attestPassed = true
		return nil
	}
	guardedWrap := func(ctx context.Context, document, challenge []byte) ([]byte, error) {
		regMu.Lock()
		validDoc := attestPassed && bytes.Equal(verifiedDoc, document)
		wantChallenge := !challenged
		alreadyReleased := releasedKey
		regMu.Unlock()
		if !validDoc {
			return nil, fmt.Errorf("%w: unregistered recipient document", ErrAuthentication)
		}
		if alreadyReleased || (challenge == nil) == wantChallenge {
			return nil, fmt.Errorf("%w: out-of-order key wrap", ErrAuthentication)
		}
		if err := check(ctx); err != nil {
			return nil, err
		}
		env, err := assign.Wrap(ctx, document, challenge)
		if err != nil {
			return nil, err
		}
		if err := check(ctx); err != nil {
			return nil, err
		}
		regMu.Lock()
		if challenge == nil {
			releasedKey = true
		} else {
			challenged = true
		}
		regMu.Unlock()
		return env, nil
	}

	before := c.mailbox.Metrics()
	if err := sess.Start(ctx, c.exchangeChecked, guardedAttest, guardedWrap, assign.Ciphertext, check); err != nil {
		_ = sess.Close()
		return err
	}
	regMu.Lock()
	complete := challenged && releasedKey
	regMu.Unlock()
	if !complete {
		_ = sess.Close()
		return fmt.Errorf("%w: incomplete bootstrap key release", ErrProtocol)
	}
	if err := c.verifyTransferDelta(before, c.mailbox.Metrics(), len(assign.Ciphertext)); err != nil {
		_ = sess.Close()
		return err
	}

	c.mu.Lock()
	c.session = sess
	c.mu.Unlock()
	return nil
}

func (c *Client) verifyTransferDelta(before, after MailboxMetrics, ciphertextLen int) error {
	wantChunks := (ciphertextLen + c.chunkSize - 1) / c.chunkSize
	if after.SubstitutedRefs-before.SubstitutedRefs != wantChunks ||
		after.SubstitutedBytes-before.SubstitutedBytes != int64(ciphertextLen) {
		return fmt.Errorf("%w: snapshot did not transfer via expected object references", ErrProtocol)
	}
	if after.RelayObjectBytes-before.RelayObjectBytes != int64(ciphertextLen) {
		return fmt.Errorf("%w: relay object byte count mismatch", ErrProtocol)
	}
	return nil
}

func (c *Client) Request(ctx context.Context, subject, operation, value string, check hosted.Authorize) (hosted.Reply, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if check == nil {
		return hosted.Reply{}, fmt.Errorf("%w: authorize callback is required", ErrInvalidInput)
	}

	c.mu.Lock()
	st, sess := c.state, c.session
	c.mu.Unlock()
	if st != clientReady || sess == nil || c.mailbox.Broken() {
		return hosted.Reply{}, fmt.Errorf("%w: client not ready", hosted.ErrDisconnected)
	}

	reply, err := sess.Request(ctx, c.exchangeChecked, subject, operation, value, check)
	if err != nil {
		if errors.Is(err, ErrStaleHandle) {
			return hosted.Reply{}, fmt.Errorf("%w: %w", hosted.ErrRemoved, err)
		}
		if c.mailbox.Broken() || errors.Is(err, ErrMailbox) {
			return hosted.Reply{}, fmt.Errorf("%w: %w", hosted.ErrDisconnected, err)
		}
		return hosted.Reply{}, err
	}
	return reply, nil
}

func (c *Client) Metrics() hosted.Metrics {
	c.mu.Lock()
	sess := c.session
	c.mu.Unlock()

	var openDur time.Duration
	var peakRSS int64
	if sess != nil {
		openDur = sess.OpenDuration()
		peakRSS = sess.PeakRSSKiB()
	}
	return hosted.Metrics{
		Preboot:     c.prebootDuration,
		Open:        openDur,
		PeakRSSKiB:  peakRSS,
		ObjectBytes: c.mailbox.Metrics().RelayObjectBytes,
	}
}

func (c *Client) Close() error {
	c.mu.Lock()
	c.state = clientClosed
	sess := c.session
	c.mu.Unlock()

	confidential.ZeroBytes(c.signer)
	if sess != nil {
		return sess.Close()
	}
	return nil
}

func (c *Client) exchangeChecked(ctx context.Context, req []byte) ([]byte, error) {
	if err := c.CheckCanaries(req); err != nil {
		return nil, err
	}
	resp, err := c.mailbox.Exchange(ctx, req)
	if err != nil {
		return nil, err
	}
	if err := c.CheckCanaries(resp); err != nil {
		return nil, err
	}
	return resp, nil
}

func (c *Client) CheckCanaries(frame []byte) error {
	for _, token := range c.canaries {
		if bytes.Contains(frame, token) {
			return fmt.Errorf("%w: plaintext canary detected in relay traffic", ErrProtocol)
		}
		encoded := make([]byte, base64.StdEncoding.EncodedLen(len(token)))
		base64.StdEncoding.Encode(encoded, token)
		if bytes.Contains(frame, encoded) {
			return fmt.Errorf("%w: base64 canary detected in relay traffic", ErrProtocol)
		}
	}
	return nil
}
