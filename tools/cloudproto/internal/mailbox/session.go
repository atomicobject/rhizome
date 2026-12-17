package mailbox

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/confidential"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

type ExchangeFunc func(ctx context.Context, request []byte) ([]byte, error)
type AttestFunc func(ctx context.Context, nonce, document, publicKey []byte) error
type WrapFunc func(ctx context.Context, document, challenge []byte) ([]byte, error)

type sessionState uint8

const (
	sessionNew sessionState = iota
	sessionStarting
	sessionReady
	sessionFailed
	sessionClosed
)

type SessionConfig struct {
	Vault      string
	Revision   string
	Run        string
	Lease      string
	Generation uint64
	SigningKey ed25519.PrivateKey
	GrantTTL   time.Duration
	ChunkSize  int
	Clock      func() time.Time
}

type Session struct {
	binding    confidential.SessionBinding
	signingKey ed25519.PrivateKey
	issuerHex  string
	grantTTL   time.Duration
	chunkSize  int
	clock      func() time.Time

	mu               sync.Mutex
	state            sessionState
	recipientKeyHash [32]byte
	hasRecipientHash bool
	keys             confidential.SessionKeys
	guestChallenge   [32]byte
	hasChallenge     bool
	seq              uint64
	ctrlSeq          uint64
	peakRSSKiB       int64
	openMS           float64
	hasOpenMS        bool
	lastQueryMS      float64
}

func NewSession(cfg SessionConfig) (*Session, error) {
	if err := confidential.ValidateLabel(cfg.Vault); err != nil {
		return nil, fmt.Errorf("%w: invalid vault", ErrInvalidInput)
	}
	if err := confidential.ValidateLabel(cfg.Revision); err != nil {
		return nil, fmt.Errorf("%w: invalid revision", ErrInvalidInput)
	}
	if err := confidential.ValidateLabel(cfg.Run); err != nil {
		return nil, fmt.Errorf("%w: invalid run", ErrInvalidInput)
	}
	issuerHex, err := IssuerPublicKeyHex(cfg.SigningKey)
	if err != nil {
		return nil, err
	}

	lease := cfg.Lease
	if lease == "" {
		lease, err = randomHex(16)
		if err != nil {
			return nil, fmt.Errorf("mailbox: generate lease: %w", err)
		}
	} else if err := confidential.ValidateLabel(lease); err != nil {
		return nil, fmt.Errorf("%w: invalid lease", ErrInvalidInput)
	}
	sessionID, err := randomHex(32)
	if err != nil {
		return nil, fmt.Errorf("mailbox: generate session id: %w", err)
	}

	grantTTL := defaultDuration(cfg.GrantTTL, confidential.DefaultGrantTTL)
	if grantTTL <= 0 || grantTTL > confidential.MaxGrantTTL {
		return nil, fmt.Errorf("%w: grant TTL out of bounds", ErrInvalidInput)
	}
	chunkSize := defaultInt(cfg.ChunkSize, DefaultChunkBytes)
	if chunkSize <= 0 || chunkSize > MaxChunkBytes {
		return nil, fmt.Errorf("%w: chunk size out of bounds", ErrInvalidInput)
	}

	clockFn := cfg.Clock
	if clockFn == nil {
		clockFn = time.Now
	}

	keyCopy := make(ed25519.PrivateKey, len(cfg.SigningKey))
	copy(keyCopy, cfg.SigningKey)

	return &Session{
		binding: confidential.SessionBinding{
			Run:        cfg.Run,
			Vault:      cfg.Vault,
			Revision:   cfg.Revision,
			Lease:      lease,
			Generation: cfg.Generation,
			SessionID:  sessionID,
		},
		signingKey: keyCopy,
		issuerHex:  issuerHex,
		grantTTL:   grantTTL,
		chunkSize:  chunkSize,
		clock:      clockFn,
		state:      sessionNew,
	}, nil
}

func (s *Session) Vault() string              { return s.binding.Vault }
func (s *Session) Revision() string           { return s.binding.Revision }
func (s *Session) Run() string                { return s.binding.Run }
func (s *Session) Generation() uint64         { return s.binding.Generation }
func (s *Session) Lease() string              { return s.binding.Lease }
func (s *Session) SessionID() string          { return s.binding.SessionID }
func (s *Session) IssuerPublicKeyHex() string { return s.issuerHex }

func (s *Session) RecipientKeyHashHex() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.hasRecipientHash {
		return ""
	}
	return hex.EncodeToString(s.recipientKeyHash[:])
}

func (s *Session) Sequence() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seq
}

func (s *Session) Ready() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state == sessionReady
}

func (s *Session) PeakRSSKiB() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.peakRSSKiB
}

func (s *Session) OpenDuration() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.hasOpenMS {
		return 0
	}
	return msToDuration(s.openMS)
}

func (s *Session) LastQueryDuration() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return msToDuration(s.lastQueryMS)
}

func (s *Session) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state = sessionClosed
	s.keys.Zero()
	confidential.ZeroBytes(s.guestChallenge[:])
	s.hasChallenge = false
	confidential.ZeroBytes(s.signingKey)
	return nil
}

func (s *Session) Start(
	ctx context.Context,
	exchange ExchangeFunc,
	attest AttestFunc,
	wrap WrapFunc,
	ciphertext []byte,
	authorize hosted.Authorize,
) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if exchange == nil || attest == nil || wrap == nil || authorize == nil {
		return fmt.Errorf("%w: exchange, attest, wrap, and authorize are required", ErrInvalidInput)
	}
	if len(ciphertext) == 0 || len(ciphertext) > MaxCiphertextBytes {
		return fmt.Errorf("%w: ciphertext size out of bounds", ErrInvalidInput)
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state != sessionNew {
		return fmt.Errorf("%w: session start may only be called once", ErrState)
	}
	s.state = sessionStarting
	if err := s.startLocked(ctx, exchange, attest, wrap, ciphertext, authorize); err != nil {
		s.state = sessionFailed
		s.keys.Zero()
		confidential.ZeroBytes(s.guestChallenge[:])
		s.hasChallenge = false
		return err
	}
	s.state = sessionReady
	return nil
}

func exchangeJSON(ctx context.Context, exchange ExchangeFunc, expectedOp string, req any) (map[string]json.RawMessage, error) {
	reqBytes, err := marshalCompactJSON(req)
	if err != nil {
		return nil, fmt.Errorf("%w: encode request failed", ErrProtocol)
	}
	respBytes, err := exchange(ctx, reqBytes)
	if err != nil {
		return nil, err
	}
	return parseOuterResponse(respBytes, expectedOp)
}

func msToDuration(ms float64) time.Duration {
	if math.IsNaN(ms) || math.IsInf(ms, 0) || ms <= 0 {
		return 0
	}
	return time.Duration(math.Round(ms * float64(time.Millisecond)))
}
