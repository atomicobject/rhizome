package mailbox

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultTimeout             = 60 * time.Second
	DefaultBindTimeout         = 120 * time.Second
	DefaultPollInterval        = 25 * time.Millisecond
	DefaultMaxPollInterval     = 250 * time.Millisecond
	DefaultMaxRequests         = 20000
	DefaultMaxPollsPerExchange = 1000
	DefaultMinRefBytes         = 1

	BaselinePollInitial            = 10 * time.Millisecond
	BaselinePollMax                = 25 * time.Millisecond
	BaselineMailboxPollInterval    = 10 * time.Millisecond
	BaselineMailboxMaxPollInterval = 50 * time.Millisecond
)

type mailboxState uint8

const (
	mailboxUnbound mailboxState = iota
	mailboxReset
	mailboxBound
	mailboxBroken
)

type MailboxConfig struct {
	Store               ObjectStore
	Bucket              string
	Vault               string
	Timeout             time.Duration
	BindTimeout         time.Duration
	PollInterval        time.Duration
	MaxPollInterval     time.Duration
	MaxRequests         int
	MaxPollsPerExchange int
	MaxMailBytes        int
	MaxObjectBytes      int64
	MinRefBytes         int64
	Clock               func() time.Time
	Sleep               func(context.Context, time.Duration) error
}

type Mailbox struct {
	store               ObjectStore
	bucket              string
	vault               string
	timeout             time.Duration
	bindTimeout         time.Duration
	pollInterval        time.Duration
	maxPollInterval     time.Duration
	maxRequests         int
	maxPollsPerExchange int
	maxMailBytes        int
	maxObjectBytes      int64
	minRefBytes         int64
	clock               func() time.Time
	sleep               func(context.Context, time.Duration) error

	mu         sync.Mutex
	state      mailboxState
	challenge  string
	relayNonce string
	seq        uint64

	publishMu        sync.Mutex
	published        map[string]PublishedObject
	publishedByB64   map[string]PublishedObject
	publishedB64Lens map[int]struct{}

	statsMu      sync.Mutex
	requestCount int
	metrics      MailboxMetrics
	lastMetrics  *ExchangeMetrics
}

func NewMailbox(cfg MailboxConfig) (*Mailbox, error) {
	if cfg.Store == nil {
		return nil, fmt.Errorf("%w: object store is required", ErrMailboxValidation)
	}
	if err := ValidateBucket(cfg.Bucket); err != nil {
		return nil, err
	}
	if err := ValidateVault(cfg.Vault); err != nil {
		return nil, err
	}

	timeout := defaultDuration(cfg.Timeout, DefaultTimeout)
	bindTimeout := defaultDuration(cfg.BindTimeout, DefaultBindTimeout)
	if timeout < 0 || bindTimeout < 0 {
		return nil, fmt.Errorf("%w: timeouts must be positive", ErrMailboxValidation)
	}
	pollInterval := defaultDuration(cfg.PollInterval, DefaultPollInterval)
	maxPollInterval := defaultDuration(cfg.MaxPollInterval, DefaultMaxPollInterval)
	if pollInterval < 0 || maxPollInterval < 0 || pollInterval > maxPollInterval {
		return nil, fmt.Errorf("%w: poll intervals must be positive with PollInterval <= MaxPollInterval", ErrMailboxValidation)
	}

	maxRequests := defaultInt(cfg.MaxRequests, DefaultMaxRequests)
	maxPolls := defaultInt(cfg.MaxPollsPerExchange, DefaultMaxPollsPerExchange)
	if maxRequests < 0 || maxPolls < 0 {
		return nil, fmt.Errorf("%w: request and poll limits must be positive", ErrMailboxValidation)
	}

	maxMailBytes := defaultInt(cfg.MaxMailBytes, MaxMailBytes)
	if maxMailBytes <= MaxBootBytes || maxMailBytes > MaxMailBytes {
		return nil, fmt.Errorf("%w: MaxMailBytes out of bounds", ErrMailboxValidation)
	}
	maxObjectBytes := defaultInt64(cfg.MaxObjectBytes, MaxObjectBytes)
	if maxObjectBytes < 0 || maxObjectBytes > MaxObjectBytes {
		return nil, fmt.Errorf("%w: MaxObjectBytes out of bounds", ErrMailboxValidation)
	}
	minRefBytes := defaultInt64(cfg.MinRefBytes, DefaultMinRefBytes)
	if minRefBytes < 1 || minRefBytes > maxObjectBytes {
		return nil, fmt.Errorf("%w: MinRefBytes out of bounds", ErrMailboxValidation)
	}

	clockFn := cfg.Clock
	if clockFn == nil {
		clockFn = time.Now
	}
	sleepFn := cfg.Sleep
	if sleepFn == nil {
		sleepFn = sleepWithContext
	}

	return &Mailbox{
		store:               cfg.Store,
		bucket:              cfg.Bucket,
		vault:               cfg.Vault,
		timeout:             timeout,
		bindTimeout:         bindTimeout,
		pollInterval:        pollInterval,
		maxPollInterval:     maxPollInterval,
		maxRequests:         maxRequests,
		maxPollsPerExchange: maxPolls,
		maxMailBytes:        maxMailBytes,
		maxObjectBytes:      maxObjectBytes,
		minRefBytes:         minRefBytes,
		clock:               clockFn,
		sleep:               sleepFn,
		state:               mailboxUnbound,
		published:           make(map[string]PublishedObject),
		publishedByB64:      make(map[string]PublishedObject),
		publishedB64Lens:    make(map[int]struct{}),
	}, nil
}

func (m *Mailbox) Bucket() string { return m.bucket }
func (m *Mailbox) Vault() string  { return m.vault }

func (m *Mailbox) Challenge() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.challenge
}

func (m *Mailbox) RelayNonce() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.relayNonce
}

func (m *Mailbox) Broken() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state == mailboxBroken
}

func (m *Mailbox) Metrics() MailboxMetrics {
	m.statsMu.Lock()
	defer m.statsMu.Unlock()
	return m.metrics
}

func (m *Mailbox) LastExchangeMetrics() (ExchangeMetrics, bool) {
	m.statsMu.Lock()
	defer m.statsMu.Unlock()
	if m.lastMetrics == nil {
		return ExchangeMetrics{}, false
	}
	cp := *m.lastMetrics
	if cp.Relay != nil {
		rcp := *cp.Relay
		cp.Relay = &rcp
	}
	return cp, true
}

func (m *Mailbox) Reset(ctx context.Context) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.resetLocked(ctx)
}

func (m *Mailbox) resetLocked(ctx context.Context) (string, error) {
	challenge, err := randomHex(32)
	if err != nil {
		return "", fmt.Errorf("%w: generate challenge failed", ErrMailboxTransport)
	}
	payload, err := marshalCompactJSON(bootDocument{
		V:         ProtocolVersion,
		Vault:     m.vault,
		Challenge: challenge,
	})
	if err != nil {
		return "", fmt.Errorf("%w: encode boot document failed", ErrMailboxValidation)
	}
	key := "mail/" + m.vault + "/in/boot"

	t0 := m.clock()
	if err := m.putObject(ctx, key, payload, "application/json"); err != nil {
		return "", err
	}
	elapsedMS := durationMS(m.clock().Sub(t0))

	m.challenge = challenge
	m.relayNonce = ""
	m.seq = 0
	m.state = mailboxReset

	m.statsMu.Lock()
	m.metrics.Resets++
	m.metrics.BootPutMS += elapsedMS
	m.statsMu.Unlock()
	return challenge, nil
}

func (m *Mailbox) ExchangeMap(ctx context.Context, frame map[string]any) (map[string]any, error) {
	if frame == nil {
		return nil, fmt.Errorf("%w: frame must be a JSON object", ErrMailboxValidation)
	}
	raw, err := marshalCompactJSON(frame)
	if err != nil {
		return nil, fmt.Errorf("%w: frame is not strict JSON-serializable", ErrMailboxValidation)
	}
	replyRaw, err := m.Exchange(ctx, raw)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	dec := json.NewDecoder(bytes.NewReader(replyRaw))
	dec.UseNumber()
	if err := dec.Decode(&out); err != nil {
		return nil, fmt.Errorf("%w: decode reply map failed", ErrMailboxProtocol)
	}
	return out, nil
}

func (m *Mailbox) Exchange(ctx context.Context, frame []byte) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.state == mailboxBroken {
		return nil, ErrMailboxState
	}

	publishedCopy, lensCopy := m.snapshotPublished()
	subFrame, refs, err := substituteFrameSnapshots(frame, publishedCopy, lensCopy, m.minRefBytes)
	if err != nil {
		return nil, err
	}
	probePayload, err := marshalCompactJSON(inboundEnvelope{
		V:          ProtocolVersion,
		Vault:      m.vault,
		Challenge:  strings.Repeat("0", 64),
		RelayNonce: strings.Repeat("0", 64),
		Seq:        m.seq + 1,
		Frame:      json.RawMessage(subFrame),
		Refs:       refs,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: frame is not strict JSON-serializable", ErrMailboxValidation)
	}
	if len(probePayload) > m.maxMailBytes {
		return nil, fmt.Errorf("%w: serialized mailbox frame exceeds MaxMailBytes", ErrMailboxValidation)
	}

	totalStart := m.clock()
	if m.state == mailboxUnbound {
		if _, err := m.resetLocked(ctx); err != nil {
			return nil, err
		}
	}

	var bindMS float64
	var bindPolls int
	if m.state == mailboxReset {
		bindStart := m.clock()
		relayNonce, polls, err := m.awaitHelloLocked(ctx, m.challenge)
		if err != nil {
			m.state = mailboxBroken
			return nil, err
		}
		m.relayNonce = relayNonce
		m.state = mailboxBound
		bindPolls = polls
		bindMS = durationMS(m.clock().Sub(bindStart))
	}

	nextSeq := m.seq + 1
	inPayload, err := marshalCompactJSON(inboundEnvelope{
		V:          ProtocolVersion,
		Vault:      m.vault,
		Challenge:  m.challenge,
		RelayNonce: m.relayNonce,
		Seq:        nextSeq,
		Frame:      json.RawMessage(subFrame),
		Refs:       refs,
	})
	if err != nil || len(inPayload) > m.maxMailBytes {
		return nil, fmt.Errorf("%w: serialized mailbox frame exceeds MaxMailBytes", ErrMailboxValidation)
	}

	seqStr := strconv.FormatUint(nextSeq, 10)
	inKey := "mail/" + m.vault + "/in/" + m.challenge + "/" + m.relayNonce + "/" + seqStr
	outKey := "mail/" + m.vault + "/out/" + m.challenge + "/" + m.relayNonce + "/" + seqStr

	inStart := m.clock()
	if err := m.putObject(ctx, inKey, inPayload, "application/json"); err != nil {
		m.state = mailboxBroken
		return nil, err
	}
	inPutMS := durationMS(m.clock().Sub(inStart))
	m.seq = nextSeq

	outStart := m.clock()
	outBytes, outPolls, err := m.pollObject(ctx, outKey, m.maxMailBytes, m.timeout, "reply")
	if err != nil {
		m.state = mailboxBroken
		return nil, err
	}
	replyFrame, relayMetrics, err := parseOutboundEnvelope(
		outBytes, m.vault, m.challenge, m.relayNonce, nextSeq, m.maxMailBytes,
	)
	if err != nil {
		m.state = mailboxBroken
		return nil, err
	}
	outPollMS := durationMS(m.clock().Sub(outStart))
	totalMS := durationMS(m.clock().Sub(totalStart))

	var subBytes int64
	for _, ref := range refs {
		subBytes += ref.Size
	}
	m.recordExchangeMetrics(ExchangeMetrics{
		Seq:              nextSeq,
		BindMS:           bindMS,
		BindPolls:        bindPolls,
		InPutMS:          inPutMS,
		InBytes:          len(inPayload),
		OutPollMS:        outPollMS,
		OutPolls:         outPolls,
		OutBytes:         len(outBytes),
		TotalMS:          totalMS,
		SubstitutedRefs:  len(refs),
		SubstitutedBytes: subBytes,
		Relay:            relayMetrics,
	})
	return replyFrame, nil
}
