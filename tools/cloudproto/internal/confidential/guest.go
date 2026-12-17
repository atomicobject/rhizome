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
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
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
	binding             readerwire.SessionBinding
	challengeEnvHash    [32]byte
	challengeTransHash  [32]byte
	keys                readerwire.SessionKeys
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
	if err := readerwire.ValidateLabel(cfg.Vault); err != nil {
		return nil, fmt.Errorf("%w: vault", err)
	}
	if len(cfg.Issuer) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%w: issuer public key length", readerwire.ErrInvalidInput)
	}
	if cfg.Recipient == nil {
		return nil, fmt.Errorf("%w: recipient required", readerwire.ErrInvalidInput)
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
		maxChunk = readerwire.DefaultChunkBytes
	}
	if maxChunk > readerwire.MaxChunkBytes {
		return nil, fmt.Errorf("%w: chunk size exceeds maximum", readerwire.ErrInvalidInput)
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
	readerwire.ZeroBytes(g.activeChallenge[:])
	readerwire.ZeroBytes(g.attestNonce[:])
	readerwire.ZeroBytes(g.vaultKeyEnvelope)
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
		line, eof, err := readBoundedLine(reader, readerwire.MaxLineBytes)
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
		if len(resp) > readerwire.MaxLineBytes {
			return readerwire.ErrMessageTooLong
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
		return nil, readerwire.ErrMalformedFrame
	}
	var env wireEnvelope
	if err := json.Unmarshal(trimmed, &env); err != nil {
		return nil, readerwire.ErrMalformedFrame
	}
	if env.Version != readerwire.ProtocolVersion {
		return marshalError(env.Op, readerwire.CodeInvalidRequest)
	}

	switch env.Op {
	case readerwire.OpAttest:
		return g.handleAttest(ctx, raw)
	case readerwire.OpChallenge:
		return g.handleChallenge(ctx, raw)
	case readerwire.OpOpen:
		return g.handleOpen(ctx, raw)
	case readerwire.OpOpenChunk:
		return g.handleOpenChunk(ctx, raw)
	case readerwire.OpNonce:
		return g.handleNonce(raw)
	case readerwire.OpRequest:
		return g.handleRequest(ctx, raw)
	default:
		return marshalError(env.Op, readerwire.CodeInvalidRequest)
	}
}

func (g *Guest) handleAttest(ctx context.Context, raw []byte) ([]byte, error) {
	var req attestRequest
	if err := decodeStrictJSON(raw, &req); err != nil {
		return marshalError(readerwire.OpAttest, readerwire.CodeInvalidRequest)
	}
	nonceSlice, err := readerwire.DecodeBase64Exact(req.Nonce, 32)
	if err != nil {
		return marshalError(readerwire.OpAttest, readerwire.CodeInvalidRequest)
	}
	var nonce [32]byte
	copy(nonce[:], nonceSlice)

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.state != stateInit || g.recipient == nil {
		return marshalError(readerwire.OpAttest, readerwire.CodeInvalidState)
	}

	doc, pubKey, err := g.recipient.Attest(ctx, nonce)
	if err != nil {
		g.failClosedLocked()
		return marshalError(readerwire.OpAttest, readerwire.CodeRecipientError)
	}
	if len(doc) == 0 || len(doc) > readerwire.MaxDocumentBytes || readerwire.ValidateRSAPublicKeySPKI(pubKey) != nil {
		g.failClosedLocked()
		return marshalError(readerwire.OpAttest, readerwire.CodeRecipientError)
	}

	g.attestNonce = nonce
	g.recipientKeyHash = sha256.Sum256(pubKey)
	g.recipientKeyHashHex = hex.EncodeToString(g.recipientKeyHash[:])
	g.state = stateAttested

	return json.Marshal(attestResponse{
		Version:   readerwire.ProtocolVersion,
		Op:        readerwire.OpAttest,
		OK:        true,
		Document:  base64.StdEncoding.EncodeToString(doc),
		PublicKey: base64.StdEncoding.EncodeToString(pubKey),
	})
}

func (g *Guest) handleChallenge(ctx context.Context, raw []byte) ([]byte, error) {
	var req challengeRequest
	if err := decodeStrictJSON(raw, &req); err != nil {
		return marshalError(readerwire.OpChallenge, readerwire.CodeInvalidRequest)
	}
	if readerwire.ValidateLabel(req.Run) != nil ||
		readerwire.ValidateLabel(req.Vault) != nil ||
		readerwire.ValidateLabel(req.Revision) != nil ||
		readerwire.ValidateLabel(req.Lease) != nil ||
		readerwire.ValidateLabel(req.SessionID) != nil {
		return marshalError(readerwire.OpChallenge, readerwire.CodeInvalidRequest)
	}
	envBytes, err := readerwire.DecodeBase64Strict(req.Envelope, readerwire.MaxEnvelopeBytes)
	if err != nil {
		return marshalError(readerwire.OpChallenge, readerwire.CodeInvalidRequest)
	}
	sigBytes, err := readerwire.DecodeBase64Exact(req.Signature, ed25519.SignatureSize)
	if err != nil {
		return marshalError(readerwire.OpChallenge, readerwire.CodeInvalidRequest)
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.state != stateAttested || g.recipient == nil {
		return marshalError(readerwire.OpChallenge, readerwire.CodeInvalidState)
	}
	if req.Vault != g.vault {
		return marshalError(readerwire.OpChallenge, readerwire.CodeUnauthorized)
	}

	binding := readerwire.SessionBinding{
		Run:        req.Run,
		Vault:      g.vault,
		Revision:   req.Revision,
		Lease:      req.Lease,
		Generation: req.Generation,
		SessionID:  req.SessionID,
	}
	envHash := sha256.Sum256(envBytes)
	transcript := readerwire.ChallengeTranscript(readerwire.ChallengeParams{
		SessionBinding:        binding,
		RecipientKeyHash:      g.recipientKeyHash,
		ChallengeEnvelopeHash: envHash,
		AttestNonce:           g.attestNonce,
	})
	if !ed25519.Verify(g.issuer, transcript, sigBytes) {
		return marshalError(readerwire.OpChallenge, readerwire.CodeUnauthorized)
	}

	secret, err := g.recipient.Unwrap(ctx, envBytes)
	if err != nil {
		return marshalError(readerwire.OpChallenge, readerwire.CodeRecipientError)
	}
	defer readerwire.ZeroBytes(secret[:])

	transHash := sha256.Sum256(transcript)
	keys, err := readerwire.DeriveSessionKeys(secret, transHash)
	if err != nil {
		return marshalError(readerwire.OpChallenge, readerwire.CodeInternal)
	}

	var guestChallenge [32]byte
	if _, err := rand.Read(guestChallenge[:]); err != nil {
		keys.Zero()
		return marshalError(readerwire.OpChallenge, readerwire.CodeInternal)
	}
	proof := readerwire.ComputeProof(keys.ProofKey, transHash, guestChallenge)

	g.binding = binding
	g.challengeEnvHash = envHash
	g.challengeTransHash = transHash
	g.keys = keys
	g.activeChallenge = guestChallenge
	g.lastSeq = 0
	g.lastCtrlSeq = 0
	g.state = stateChallenged

	return json.Marshal(challengeResponse{
		Version:        readerwire.ProtocolVersion,
		Op:             readerwire.OpChallenge,
		OK:             true,
		Proof:          base64.StdEncoding.EncodeToString(proof[:]),
		GuestChallenge: base64.StdEncoding.EncodeToString(guestChallenge[:]),
	})
}
