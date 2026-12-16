package confidential

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
	"io"
	"sync"
	"time"
)

type guestState uint8

const (
	stateInit guestState = iota
	stateAttested
	stateChallenged
	stateLoading
	stateReady
	stateClosed
)

type GuestConfig struct {
	Vault         string
	Issuer        ed25519.PublicKey
	Recipient     Recipient
	TmpDir        string
	VerifyScratch func(string) error
	Now           func() time.Time
	MaxChunkBytes int
}

type Guest struct {
	mu            sync.Mutex
	state         guestState
	vault         string
	issuer        ed25519.PublicKey
	recipient     Recipient
	tmpDir        string
	verifyScratch func(string) error
	now           func() time.Time
	maxChunkBytes int

	attestNonce         [32]byte
	recipientKeyHash    [32]byte
	recipientKeyHashHex string
	binding             SessionBinding
	challengeEnvHash    [32]byte
	challengeTransHash  [32]byte
	keys                SessionKeys
	activeChallenge     [32]byte
	lastSeq             uint64
	lastCtrlSeq         uint64
	vaultKeyEnvelope    []byte
	expectedCiphertext  [32]byte
	expectedCipherLen   uint64
	pendingCiphertext   []byte
	reader              *snapshot.Reader
}

func NewGuest(cfg GuestConfig) (*Guest, error) {
	if err := ValidateLabel(cfg.Vault); err != nil {
		return nil, fmt.Errorf("%w: vault", err)
	}
	if len(cfg.Issuer) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%w: issuer public key length", ErrInvalidInput)
	}
	if cfg.Recipient == nil {
		return nil, fmt.Errorf("%w: recipient required", ErrInvalidInput)
	}
	verifyScratch := cfg.VerifyScratch
	if verifyScratch == nil {
		verifyScratch = VerifyScratch
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	maxChunk := cfg.MaxChunkBytes
	if maxChunk <= 0 {
		maxChunk = DefaultChunkBytes
	}
	if maxChunk > MaxChunkBytes {
		return nil, fmt.Errorf("%w: chunk size exceeds maximum", ErrInvalidInput)
	}

	issuerCopy := make(ed25519.PublicKey, ed25519.PublicKeySize)
	copy(issuerCopy, cfg.Issuer)

	return &Guest{
		state:         stateInit,
		vault:         cfg.Vault,
		issuer:        issuerCopy,
		recipient:     cfg.Recipient,
		tmpDir:        cfg.TmpDir,
		verifyScratch: verifyScratch,
		now:           nowFn,
		maxChunkBytes: maxChunk,
	}, nil
}

func (g *Guest) Close() error {
	g.mu.Lock()
	reader := g.reader
	recipient := g.recipient
	g.state = stateClosed
	g.reader = nil
	g.recipient = nil
	g.keys.Zero()
	ZeroBytes(g.activeChallenge[:])
	ZeroBytes(g.attestNonce[:])
	ZeroBytes(g.vaultKeyEnvelope)
	g.vaultKeyEnvelope = nil
	g.pendingCiphertext = nil
	g.mu.Unlock()

	var readerErr, recipientErr error
	if reader != nil {
		readerErr = reader.Close()
	}
	if recipient != nil {
		recipientErr = recipient.Close()
	}
	return errors.Join(readerErr, recipientErr)
}

func (g *Guest) ServeStdio(ctx context.Context, in io.Reader, out io.Writer) error {
	if ctx == nil {
		ctx = context.Background()
	}
	defer func() { _ = g.Close() }()

	reader := bufio.NewReaderSize(in, 64<<10)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		line, eof, err := readBoundedLine(reader, MaxLineBytes)
		if err != nil {
			return err
		}
		if eof {
			return nil
		}

		resp, err := g.HandleLine(ctx, line)
		if err != nil {
			return err
		}
		resp = append(resp, '\n')
		if len(resp) > MaxLineBytes {
			return ErrMessageTooLong
		}
		if err := writeAll(out, resp); err != nil {
			return err
		}
	}
}

func (g *Guest) HandleLine(ctx context.Context, raw []byte) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, ErrMalformedFrame
	}
	var env wireEnvelope
	if err := json.Unmarshal(trimmed, &env); err != nil {
		return nil, ErrMalformedFrame
	}
	if env.Version != ProtocolVersion {
		return marshalError(env.Op, CodeInvalidRequest)
	}

	switch env.Op {
	case OpAttest:
		return g.handleAttest(ctx, raw)
	case OpChallenge:
		return g.handleChallenge(ctx, raw)
	case OpOpen:
		return g.handleOpen(ctx, raw)
	case OpOpenChunk:
		return g.handleOpenChunk(ctx, raw)
	case OpNonce:
		return g.handleNonce(raw)
	case OpRequest:
		return g.handleRequest(ctx, raw)
	default:
		return marshalError(env.Op, CodeInvalidRequest)
	}
}

func (g *Guest) handleAttest(ctx context.Context, raw []byte) ([]byte, error) {
	var req attestRequest
	if err := decodeStrictJSON(raw, &req); err != nil {
		return marshalError(OpAttest, CodeInvalidRequest)
	}
	nonceSlice, err := DecodeBase64Exact(req.Nonce, 32)
	if err != nil {
		return marshalError(OpAttest, CodeInvalidRequest)
	}
	var nonce [32]byte
	copy(nonce[:], nonceSlice)

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.state != stateInit || g.recipient == nil {
		return marshalError(OpAttest, CodeInvalidState)
	}

	doc, pubKey, err := g.recipient.Attest(ctx, nonce)
	if err != nil {
		g.failClosedLocked()
		return marshalError(OpAttest, CodeRecipientError)
	}
	if len(doc) == 0 || len(doc) > MaxDocumentBytes || ValidateRSAPublicKeySPKI(pubKey) != nil {
		g.failClosedLocked()
		return marshalError(OpAttest, CodeRecipientError)
	}

	g.attestNonce = nonce
	g.recipientKeyHash = sha256.Sum256(pubKey)
	g.recipientKeyHashHex = hex.EncodeToString(g.recipientKeyHash[:])
	g.state = stateAttested

	return json.Marshal(attestResponse{
		Version:   ProtocolVersion,
		Op:        OpAttest,
		OK:        true,
		Document:  base64.StdEncoding.EncodeToString(doc),
		PublicKey: base64.StdEncoding.EncodeToString(pubKey),
	})
}

func (g *Guest) handleChallenge(ctx context.Context, raw []byte) ([]byte, error) {
	var req challengeRequest
	if err := decodeStrictJSON(raw, &req); err != nil {
		return marshalError(OpChallenge, CodeInvalidRequest)
	}
	if ValidateLabel(req.Run) != nil ||
		ValidateLabel(req.Vault) != nil ||
		ValidateLabel(req.Revision) != nil ||
		ValidateLabel(req.Lease) != nil ||
		ValidateLabel(req.SessionID) != nil {
		return marshalError(OpChallenge, CodeInvalidRequest)
	}
	envBytes, err := DecodeBase64Strict(req.Envelope, MaxEnvelopeBytes)
	if err != nil {
		return marshalError(OpChallenge, CodeInvalidRequest)
	}
	sigBytes, err := DecodeBase64Exact(req.Signature, ed25519.SignatureSize)
	if err != nil {
		return marshalError(OpChallenge, CodeInvalidRequest)
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.state != stateAttested || g.recipient == nil {
		return marshalError(OpChallenge, CodeInvalidState)
	}
	if req.Vault != g.vault {
		return marshalError(OpChallenge, CodeUnauthorized)
	}

	binding := SessionBinding{
		Run:        req.Run,
		Vault:      g.vault,
		Revision:   req.Revision,
		Lease:      req.Lease,
		Generation: req.Generation,
		SessionID:  req.SessionID,
	}
	envHash := sha256.Sum256(envBytes)
	transcript := ChallengeTranscript(ChallengeParams{
		SessionBinding:        binding,
		RecipientKeyHash:      g.recipientKeyHash,
		ChallengeEnvelopeHash: envHash,
		AttestNonce:           g.attestNonce,
	})
	if !ed25519.Verify(g.issuer, transcript, sigBytes) {
		return marshalError(OpChallenge, CodeUnauthorized)
	}

	secret, err := g.recipient.Unwrap(ctx, envBytes)
	if err != nil {
		return marshalError(OpChallenge, CodeRecipientError)
	}
	defer ZeroBytes(secret[:])

	transHash := sha256.Sum256(transcript)
	keys, err := DeriveSessionKeys(secret, transHash)
	if err != nil {
		return marshalError(OpChallenge, CodeInternal)
	}

	var guestChallenge [32]byte
	if _, err := rand.Read(guestChallenge[:]); err != nil {
		keys.Zero()
		return marshalError(OpChallenge, CodeInternal)
	}
	proof := ComputeProof(keys.ProofKey, transHash, guestChallenge)

	g.binding = binding
	g.challengeEnvHash = envHash
	g.challengeTransHash = transHash
	g.keys = keys
	g.activeChallenge = guestChallenge
	g.lastSeq = 0
	g.lastCtrlSeq = 0
	g.state = stateChallenged

	return json.Marshal(challengeResponse{
		Version:        ProtocolVersion,
		Op:             OpChallenge,
		OK:             true,
		Proof:          base64.StdEncoding.EncodeToString(proof[:]),
		GuestChallenge: base64.StdEncoding.EncodeToString(guestChallenge[:]),
	})
}
