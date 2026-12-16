package confidential

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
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

func (g *Guest) handleOpen(ctx context.Context, raw []byte) ([]byte, error) {
	var req openRequest
	if err := decodeStrictJSON(raw, &req); err != nil {
		return marshalError(OpOpen, CodeInvalidRequest)
	}
	if req.CiphertextLen == 0 || req.CiphertextLen > snapshot.MaxCiphertextBytes {
		return marshalError(OpOpen, CodeOversized)
	}
	envBytes, err := DecodeBase64Strict(req.Envelope, MaxEnvelopeBytes)
	if err != nil {
		return marshalError(OpOpen, CodeInvalidRequest)
	}
	sigBytes, err := DecodeBase64Exact(req.Signature, ed25519.SignatureSize)
	if err != nil {
		return marshalError(OpOpen, CodeInvalidRequest)
	}
	ctHash, err := DecodeHex32(req.CiphertextSHA256)
	if err != nil {
		return marshalError(OpOpen, CodeInvalidRequest)
	}
	chunk, err := DecodeBase64Strict(req.Chunk, g.maxChunkBytes)
	if err != nil {
		return marshalError(OpOpen, CodeInvalidRequest)
	}
	if uint64(len(chunk)) > req.CiphertextLen {
		return marshalError(OpOpen, CodeInvalidRequest)
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.state != stateChallenged || g.recipient == nil {
		return marshalError(OpOpen, CodeInvalidState)
	}
	if req.Lease != g.binding.Lease || req.SessionID != g.binding.SessionID {
		return marshalError(OpOpen, CodeUnauthorized)
	}

	vaultEnvHash := sha256.Sum256(envBytes)
	transcript := OpenTranscript(OpenParams{
		SessionBinding:        g.binding,
		RecipientKeyHash:      g.recipientKeyHash,
		ChallengeEnvelopeHash: g.challengeEnvHash,
		VaultKeyEnvelopeHash:  vaultEnvHash,
		CiphertextHash:        ctHash,
		CiphertextLen:         req.CiphertextLen,
		GuestChallenge:        g.activeChallenge,
	})
	if !ed25519.Verify(g.issuer, transcript, sigBytes) {
		return marshalError(OpOpen, CodeUnauthorized)
	}

	if err := g.verifyScratch(g.tmpDir); err != nil {
		return marshalError(OpOpen, CodeScratchError)
	}

	if uint64(len(chunk)) == req.CiphertextLen {
		return g.finalizeOpenLocked(ctx, OpOpen, envBytes, ctHash, chunk)
	}

	buf := make([]byte, 0, req.CiphertextLen)
	buf = append(buf, chunk...)
	g.vaultKeyEnvelope = envBytes
	g.expectedCiphertext = ctHash
	g.expectedCipherLen = req.CiphertextLen
	g.pendingCiphertext = buf
	g.state = stateLoading

	return json.Marshal(openResponse{
		Version:  ProtocolVersion,
		Op:       OpOpen,
		OK:       true,
		Done:     false,
		Received: uint64(len(buf)),
	})
}

func (g *Guest) handleOpenChunk(ctx context.Context, raw []byte) ([]byte, error) {
	var req openChunkRequest
	if err := decodeStrictJSON(raw, &req); err != nil {
		return marshalError(OpOpenChunk, CodeInvalidRequest)
	}
	chunk, err := DecodeBase64Strict(req.Chunk, g.maxChunkBytes)
	if err != nil {
		return marshalError(OpOpenChunk, CodeInvalidRequest)
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.state != stateLoading || g.recipient == nil {
		return marshalError(OpOpenChunk, CodeInvalidState)
	}
	if req.Lease != g.binding.Lease || req.SessionID != g.binding.SessionID {
		return marshalError(OpOpenChunk, CodeUnauthorized)
	}
	if req.Offset != uint64(len(g.pendingCiphertext)) {
		return marshalError(OpOpenChunk, CodeInvalidRequest)
	}
	if req.Offset+uint64(len(chunk)) > g.expectedCipherLen {
		return marshalError(OpOpenChunk, CodeOversized)
	}

	g.pendingCiphertext = append(g.pendingCiphertext, chunk...)
	if uint64(len(g.pendingCiphertext)) < g.expectedCipherLen {
		return json.Marshal(openResponse{
			Version:  ProtocolVersion,
			Op:       OpOpenChunk,
			OK:       true,
			Done:     false,
			Received: uint64(len(g.pendingCiphertext)),
		})
	}

	envBytes := g.vaultKeyEnvelope
	ctHash := g.expectedCiphertext
	ctBytes := g.pendingCiphertext
	g.vaultKeyEnvelope = nil
	g.pendingCiphertext = nil
	return g.finalizeOpenLocked(ctx, OpOpenChunk, envBytes, ctHash, ctBytes)
}

func (g *Guest) finalizeOpenLocked(ctx context.Context, op string, vaultKeyEnvelope []byte, expectedHash [32]byte, ciphertext []byte) ([]byte, error) {
	defer ZeroBytes(vaultKeyEnvelope)

	gotHash := sha256.Sum256(ciphertext)
	if subtle.ConstantTimeCompare(gotHash[:], expectedHash[:]) != 1 {
		g.failClosedLocked()
		return marshalError(op, CodeSnapshotError)
	}

	rawKey, err := g.recipient.Unwrap(ctx, vaultKeyEnvelope)
	if err != nil {
		g.failClosedLocked()
		return marshalError(op, CodeRecipientError)
	}
	defer ZeroBytes(rawKey[:])

	// Close the recipient helper once both CMS envelopes are unwrapped so the
	// ephemeral RSA private key does not remain resident during warm reads.
	recipient := g.recipient
	g.recipient = nil
	_ = recipient.Close()

	start := time.Now()
	reader, _, err := snapshot.Open(ctx, g.binding.Vault, g.binding.Revision, snapshot.Key(rawKey), ciphertext)
	openMS := float64(time.Since(start).Microseconds()) / 1000.0
	if err != nil {
		g.failClosedLocked()
		return marshalError(op, CodeSnapshotError)
	}

	var nextChallenge [32]byte
	if _, err := rand.Read(nextChallenge[:]); err != nil {
		_ = reader.Close()
		g.failClosedLocked()
		return marshalError(op, CodeInternal)
	}
	ackPlain, err := json.Marshal(openAckPlaintext{
		NextChallenge: base64.StdEncoding.EncodeToString(nextChallenge[:]),
		OpenMS:        openMS,
	})
	if err != nil {
		_ = reader.Close()
		g.failClosedLocked()
		return marshalError(op, CodeInternal)
	}

	var aeadNonce [12]byte
	if _, err := rand.Read(aeadNonce[:]); err != nil {
		_ = reader.Close()
		g.failClosedLocked()
		return marshalError(op, CodeInternal)
	}
	aad := OpenAckAAD(g.binding, expectedHash)
	sealed, err := SealAESGCM(g.keys.G2CKey, aeadNonce, ackPlain, aad)
	if err != nil {
		_ = reader.Close()
		g.failClosedLocked()
		return marshalError(op, CodeInternal)
	}

	g.reader = reader
	g.activeChallenge = nextChallenge
	g.state = stateReady

	return json.Marshal(openResponse{
		Version:    ProtocolVersion,
		Op:         op,
		OK:         true,
		Done:       true,
		Nonce:      base64.StdEncoding.EncodeToString(aeadNonce[:]),
		Ciphertext: base64.StdEncoding.EncodeToString(sealed),
	})
}

func (g *Guest) handleNonce(raw []byte) ([]byte, error) {
	var req nonceRequest
	if err := decodeStrictJSON(raw, &req); err != nil {
		return marshalError(OpNonce, CodeInvalidRequest)
	}
	aeadNonceSlice, err := DecodeBase64Exact(req.Nonce, 12)
	if err != nil {
		return marshalError(OpNonce, CodeInvalidRequest)
	}
	ct, err := DecodeBase64Strict(req.Ciphertext, 4096)
	if err != nil {
		return marshalError(OpNonce, CodeInvalidRequest)
	}
	var aeadNonce [12]byte
	copy(aeadNonce[:], aeadNonceSlice)

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.state != stateReady {
		return marshalError(OpNonce, CodeInvalidState)
	}
	if req.Lease != g.binding.Lease || req.SessionID != g.binding.SessionID {
		return marshalError(OpNonce, CodeUnauthorized)
	}
	if req.CtrlSeq == 0 || req.CtrlSeq <= g.lastCtrlSeq {
		return marshalError(OpNonce, CodeReplay)
	}

	aad := NonceReqAAD(g.binding, req.CtrlSeq)
	plain, err := OpenAESGCM(g.keys.C2GKey, aeadNonce, ct, aad)
	if err != nil {
		return marshalError(OpNonce, CodeUnauthorized)
	}
	var inner nonceReqPlaintext
	if err := decodeStrictJSON(plain, &inner); err != nil {
		return marshalError(OpNonce, CodeInvalidRequest)
	}
	clientNonceSlice, err := DecodeBase64Exact(inner.ClientNonce, 16)
	if err != nil {
		return marshalError(OpNonce, CodeInvalidRequest)
	}
	var clientNonce [16]byte
	copy(clientNonce[:], clientNonceSlice)

	var nextChallenge [32]byte
	if _, err := rand.Read(nextChallenge[:]); err != nil {
		return marshalError(OpNonce, CodeInternal)
	}
	respPlain, err := json.Marshal(nonceRespPlaintext{
		NextChallenge: base64.StdEncoding.EncodeToString(nextChallenge[:]),
	})
	if err != nil {
		return marshalError(OpNonce, CodeInternal)
	}

	var respNonce [12]byte
	if _, err := rand.Read(respNonce[:]); err != nil {
		return marshalError(OpNonce, CodeInternal)
	}
	respAAD := NonceRespAAD(g.binding, req.CtrlSeq, clientNonce)
	sealed, err := SealAESGCM(g.keys.G2CKey, respNonce, respPlain, respAAD)
	if err != nil {
		return marshalError(OpNonce, CodeInternal)
	}

	g.lastCtrlSeq = req.CtrlSeq
	g.activeChallenge = nextChallenge

	return json.Marshal(nonceResponse{
		Version:    ProtocolVersion,
		Op:         OpNonce,
		OK:         true,
		Lease:      g.binding.Lease,
		SessionID:  g.binding.SessionID,
		CtrlSeq:    req.CtrlSeq,
		Nonce:      base64.StdEncoding.EncodeToString(respNonce[:]),
		Ciphertext: base64.StdEncoding.EncodeToString(sealed),
	})
}

func (g *Guest) handleRequest(ctx context.Context, raw []byte) ([]byte, error) {
	var req encryptedRequest
	if err := decodeStrictJSON(raw, &req); err != nil {
		return marshalError(OpRequest, CodeInvalidRequest)
	}
	aeadNonceSlice, err := DecodeBase64Exact(req.Nonce, 12)
	if err != nil {
		return marshalError(OpRequest, CodeInvalidRequest)
	}
	ct, err := DecodeBase64Strict(req.Ciphertext, 64<<10)
	if err != nil {
		return marshalError(OpRequest, CodeInvalidRequest)
	}
	var aeadNonce [12]byte
	copy(aeadNonce[:], aeadNonceSlice)

	g.mu.Lock()
	if g.state != stateReady || g.reader == nil {
		g.mu.Unlock()
		return marshalError(OpRequest, CodeInvalidState)
	}
	if req.Lease != g.binding.Lease || req.SessionID != g.binding.SessionID {
		g.mu.Unlock()
		return marshalError(OpRequest, CodeUnauthorized)
	}
	if req.Seq == 0 || req.Seq <= g.lastSeq {
		g.mu.Unlock()
		return marshalError(OpRequest, CodeReplay)
	}

	reqAAD := RequestAAD(g.binding, req.Seq)
	plain, err := OpenAESGCM(g.keys.C2GKey, aeadNonce, ct, reqAAD)
	if err != nil {
		g.mu.Unlock()
		return marshalError(OpRequest, CodeUnauthorized)
	}
	defer ZeroBytes(plain)

	var inner innerRequestPlaintext
	if err := decodeStrictJSON(plain, &inner); err != nil {
		g.mu.Unlock()
		return marshalError(OpRequest, CodeInvalidRequest)
	}
	grant := inner.Grant
	if grant.Run != g.binding.Run ||
		grant.Vault != g.binding.Vault ||
		grant.Revision != g.binding.Revision ||
		grant.Lease != g.binding.Lease ||
		grant.Generation != g.binding.Generation ||
		grant.SessionID != g.binding.SessionID ||
		grant.RecipientKeyHash != g.recipientKeyHashHex ||
		grant.Seq != req.Seq {
		g.mu.Unlock()
		return marshalError(OpRequest, CodeUnauthorized)
	}
	if ValidateToken(grant.Subject) != nil || ValidateOperationValue(grant.Operation, inner.Value) != nil {
		g.mu.Unlock()
		return marshalError(OpRequest, CodeInvalidRequest)
	}

	grantDigest, err := DecodeHex32(grant.RequestDigest)
	if err != nil {
		g.mu.Unlock()
		return marshalError(OpRequest, CodeInvalidRequest)
	}
	wantDigest := RequestDigest(grant.Operation, inner.Value)
	if subtle.ConstantTimeCompare(grantDigest[:], wantDigest[:]) != 1 {
		g.mu.Unlock()
		return marshalError(OpRequest, CodeUnauthorized)
	}

	grantChallengeSlice, err := DecodeBase64Exact(grant.GuestChallenge, 32)
	if err != nil {
		g.mu.Unlock()
		return marshalError(OpRequest, CodeInvalidRequest)
	}
	var grantChallenge [32]byte
	copy(grantChallenge[:], grantChallengeSlice)
	if subtle.ConstantTimeCompare(grantChallenge[:], g.activeChallenge[:]) != 1 {
		g.mu.Unlock()
		return marshalError(OpRequest, CodeReplay)
	}

	reqNonceSlice, err := DecodeBase64Exact(grant.RequestNonce, 16)
	if err != nil {
		g.mu.Unlock()
		return marshalError(OpRequest, CodeInvalidRequest)
	}
	var reqNonce [16]byte
	copy(reqNonce[:], reqNonceSlice)

	sigBytes, err := DecodeBase64Exact(grant.Signature, ed25519.SignatureSize)
	if err != nil {
		g.mu.Unlock()
		return marshalError(OpRequest, CodeUnauthorized)
	}

	if grant.IssuedAtMS <= 0 || grant.ExpiresAtMS <= grant.IssuedAtMS ||
		grant.ExpiresAtMS-grant.IssuedAtMS > MaxGrantTTL.Milliseconds() {
		g.mu.Unlock()
		return marshalError(OpRequest, CodeUnauthorized)
	}

	grantTranscript := GrantTranscript(GrantParams{
		SessionBinding:   g.binding,
		RecipientKeyHash: g.recipientKeyHash,
		Subject:          grant.Subject,
		Operation:        grant.Operation,
		Seq:              grant.Seq,
		RequestDigest:    wantDigest,
		GuestChallenge:   grantChallenge,
		RequestNonce:     reqNonce,
		IssuedAtMS:       grant.IssuedAtMS,
		ExpiresAtMS:      grant.ExpiresAtMS,
	})
	if !ed25519.Verify(g.issuer, grantTranscript, sigBytes) {
		g.mu.Unlock()
		return marshalError(OpRequest, CodeUnauthorized)
	}

	if g.now().UnixMilli() > grant.ExpiresAtMS {
		g.mu.Unlock()
		return marshalError(OpRequest, CodeGrantExpired)
	}

	var nextChallenge [32]byte
	if _, err := rand.Read(nextChallenge[:]); err != nil {
		g.mu.Unlock()
		return marshalError(OpRequest, CodeInternal)
	}

	g.lastSeq = grant.Seq
	g.activeChallenge = nextChallenge
	binding := g.binding
	g2cKey := g.keys.G2CKey
	reader := g.reader
	g.mu.Unlock()
	defer ZeroBytes(g2cKey[:])

	nextChallengeB64 := base64.StdEncoding.EncodeToString(nextChallenge[:])
	var replyPayload any
	start := time.Now()
	switch grant.Operation {
	case ActionSearch:
		ids, err := reader.Search(ctx, inner.Value)
		queryMS := float64(time.Since(start).Microseconds()) / 1000.0
		if err != nil {
			code := CodeSnapshotError
			if errors.Is(err, snapshot.ErrInvalidQuery) {
				code = CodeInvalidQuery
			}
			replyPayload = innerErrorReply{
				OK:            false,
				Code:          code,
				NextChallenge: nextChallengeB64,
				QueryMS:       queryMS,
			}
		} else {
			if ids == nil {
				ids = []string{}
			}
			replyPayload = innerSearchReply{
				OK:            true,
				Revision:      binding.Revision,
				IDs:           ids,
				NextChallenge: nextChallengeB64,
				QueryMS:       queryMS,
			}
		}
	case ActionRead:
		body, err := reader.Note(inner.Value)
		queryMS := float64(time.Since(start).Microseconds()) / 1000.0
		if err != nil {
			code := CodeSnapshotError
			if errors.Is(err, snapshot.ErrNoteNotFound) {
				code = CodeStaleHandle
			}
			replyPayload = innerErrorReply{
				OK:            false,
				Code:          code,
				NextChallenge: nextChallengeB64,
				QueryMS:       queryMS,
			}
		} else {
			replyPayload = innerReadReply{
				OK:            true,
				Revision:      binding.Revision,
				Body:          base64.StdEncoding.EncodeToString(body),
				NextChallenge: nextChallengeB64,
				QueryMS:       queryMS,
			}
		}
	default:
		replyPayload = innerErrorReply{
			OK:            false,
			Code:          CodeInvalidRequest,
			NextChallenge: nextChallengeB64,
		}
	}

	replyPlain, err := json.Marshal(replyPayload)
	if err != nil {
		return marshalError(OpRequest, CodeInternal)
	}
	defer ZeroBytes(replyPlain)

	var respNonce [12]byte
	if _, err := rand.Read(respNonce[:]); err != nil {
		return marshalError(OpRequest, CodeInternal)
	}
	respAAD := ResponseAAD(binding, grant.Seq, wantDigest, reqNonce)
	sealed, err := SealAESGCM(g2cKey, respNonce, replyPlain, respAAD)
	if err != nil {
		return marshalError(OpRequest, CodeInternal)
	}

	return json.Marshal(encryptedResponse{
		Version:    ProtocolVersion,
		Op:         OpRequest,
		OK:         true,
		Lease:      binding.Lease,
		SessionID:  binding.SessionID,
		Seq:        grant.Seq,
		Nonce:      base64.StdEncoding.EncodeToString(respNonce[:]),
		Ciphertext: base64.StdEncoding.EncodeToString(sealed),
	})
}

func (g *Guest) failClosedLocked() {
	g.state = stateClosed
	if g.reader != nil {
		_ = g.reader.Close()
		g.reader = nil
	}
	if g.recipient != nil {
		_ = g.recipient.Close()
		g.recipient = nil
	}
	g.keys.Zero()
	ZeroBytes(g.activeChallenge[:])
	ZeroBytes(g.attestNonce[:])
	ZeroBytes(g.vaultKeyEnvelope)
	g.vaultKeyEnvelope = nil
	g.pendingCiphertext = nil
}

func marshalError(op, code string) ([]byte, error) {
	return json.Marshal(errorResponse{
		Version: ProtocolVersion,
		Op:      op,
		OK:      false,
		Code:    code,
	})
}
