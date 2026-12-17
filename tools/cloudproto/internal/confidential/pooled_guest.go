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
	"sync/atomic"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
)

type pooledGuestState uint8

const (
	pooledStateInit pooledGuestState = iota
	pooledStateWaitingAssign
	pooledStateAttested
	pooledStateChallenged
	pooledStateReady
	pooledStateClosed
)

type PooledGuestConfig struct {
	Issuer        ed25519.PublicKey
	Recipient     PooledRecipient
	TmpDir        string
	VerifyScratch func(string) error
	Now           func() time.Time
	MaxConcurrent int
	// OnBeforeExec is an optional test hook invoked inside a request worker
	// immediately before executing a search or read. Leave nil in production.
	OnBeforeExec func(ctx context.Context, seq uint64, operation, value string)
}

type inFlightRequest struct {
	cancel            context.CancelFunc
	cancelledByClient atomic.Bool
}

type pooledFrameWriter struct {
	mu     sync.Mutex
	out    io.Writer
	closed bool
}

func (w *pooledFrameWriter) writeFrame(payload []byte) error {
	if len(payload) == 0 || len(payload) > MaxV2ReplyFrameBytes {
		return ErrMessageTooLong
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return io.ErrClosedPipe
	}
	if err := writeFramed(w.out, payload); err != nil {
		w.closed = true
		return err
	}
	return nil
}

func (w *pooledFrameWriter) writeFinalAndClose(payload []byte) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil
	}
	w.closed = true
	if len(payload) == 0 || len(payload) > MaxV2ReplyFrameBytes {
		return ErrMessageTooLong
	}
	return writeFramed(w.out, payload)
}

func (w *pooledFrameWriter) close() {
	w.mu.Lock()
	w.closed = true
	w.mu.Unlock()
}

type PooledGuest struct {
	mu            sync.Mutex
	served        atomic.Bool
	state         pooledGuestState
	issuer        ed25519.PublicKey
	recipient     PooledRecipient
	tmpDir        string
	verifyScratch func(string) error
	now           func() time.Time
	maxConcurrent int
	onBeforeExec  func(ctx context.Context, seq uint64, operation, value string)

	recipientKeyHash    [32]byte
	recipientKeyHashHex string
	assignmentChallenge [32]byte
	attestNonce         [32]byte
	binding             SessionBinding
	challengeEnvHash    [32]byte
	keys                PooledSessionKeys
	handshakeNonce      [32]byte
	sessionNonce        [32]byte
	replay              replayWindow
	lastCancelSeq       uint64
	reader              *snapshot.Reader

	cancelMu sync.Mutex
	cancels  map[uint64]*inFlightRequest
}

func NewPooledGuest(cfg PooledGuestConfig) (*PooledGuest, error) {
	if len(cfg.Issuer) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("%w: issuer public key length", ErrInvalidInput)
	}
	if cfg.Recipient == nil {
		return nil, fmt.Errorf("%w: pooled recipient required", ErrInvalidInput)
	}
	verifyScratch := cfg.VerifyScratch
	if verifyScratch == nil {
		verifyScratch = VerifyScratch
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	maxConc := cfg.MaxConcurrent
	if maxConc == 0 {
		maxConc = MaxConcurrentRequests
	}
	if maxConc < 1 || maxConc > MaxConcurrentRequests {
		return nil, fmt.Errorf("%w: max concurrent out of range", ErrInvalidInput)
	}

	issuerCopy := make(ed25519.PublicKey, ed25519.PublicKeySize)
	copy(issuerCopy, cfg.Issuer)

	return &PooledGuest{
		state:         pooledStateInit,
		issuer:        issuerCopy,
		recipient:     cfg.Recipient,
		tmpDir:        cfg.TmpDir,
		verifyScratch: verifyScratch,
		now:           nowFn,
		maxConcurrent: maxConc,
		onBeforeExec:  cfg.OnBeforeExec,
		cancels:       make(map[uint64]*inFlightRequest),
	}, nil
}

func (g *PooledGuest) Close() error {
	g.cancelAllInFlight()

	g.mu.Lock()
	reader := g.reader
	recipient := g.recipient
	g.state = pooledStateClosed
	g.reader = nil
	g.recipient = nil
	g.keys.Zero()
	ZeroBytes(g.assignmentChallenge[:])
	ZeroBytes(g.attestNonce[:])
	ZeroBytes(g.handshakeNonce[:])
	ZeroBytes(g.sessionNonce[:])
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

func (g *PooledGuest) registerCancel(seq uint64, entry *inFlightRequest) {
	g.cancelMu.Lock()
	g.cancels[seq] = entry
	g.cancelMu.Unlock()
}

func (g *PooledGuest) unregisterCancel(seq uint64) {
	g.cancelMu.Lock()
	delete(g.cancels, seq)
	g.cancelMu.Unlock()
}

func (g *PooledGuest) cancelInFlight(seq uint64) {
	g.cancelMu.Lock()
	entry := g.cancels[seq]
	g.cancelMu.Unlock()
	if entry != nil {
		entry.cancelledByClient.Store(true)
		entry.cancel()
	}
}

func (g *PooledGuest) cancelAllInFlight() {
	g.cancelMu.Lock()
	entries := make([]*inFlightRequest, 0, len(g.cancels))
	for _, entry := range g.cancels {
		entries = append(entries, entry)
	}
	clear(g.cancels)
	g.cancelMu.Unlock()
	for _, entry := range entries {
		entry.cancel()
	}
}

func (g *PooledGuest) ServeStdio(ctx context.Context, in io.Reader, out io.Writer) error {
	if !g.served.CompareAndSwap(false, true) {
		return fmt.Errorf("%w: pooled guest may only serve one lifetime", ErrInvalidInput)
	}
	if ctx == nil {
		ctx = context.Background()
	}
	sessionCtx, sessionCancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() {
		sessionCancel()
		g.cancelAllInFlight()
		wg.Wait()
		_ = g.Close()
	}()

	writer := &pooledFrameWriter{out: out}
	if err := g.bootAndSendHello(sessionCtx, writer); err != nil {
		writer.close()
		return err
	}

	reader := bufio.NewReaderSize(in, 64<<10)
	sem := make(chan struct{}, g.maxConcurrent)

	for {
		if err := sessionCtx.Err(); err != nil {
			writer.close()
			return err
		}
		frame, eof, err := readBoundedFrame(reader, MaxV2RequestFrameBytes)
		if err != nil {
			writer.close()
			return err
		}
		if eof {
			return nil
		}

		trimmed := bytes.TrimSpace(frame)
		if len(trimmed) == 0 || trimmed[0] != '{' {
			writer.close()
			return ErrMalformedFrame
		}
		var env wireEnvelope
		if err := json.Unmarshal(trimmed, &env); err != nil {
			writer.close()
			return ErrMalformedFrame
		}
		if env.Version != PooledProtocolVersion {
			_ = sendFatalError(writer, env.Op, 0, CodeInvalidRequest)
			return fmt.Errorf("%w: unexpected protocol version %d", ErrMalformedFrame, env.Version)
		}

		g.mu.Lock()
		state := g.state
		g.mu.Unlock()

		switch state {
		case pooledStateWaitingAssign:
			if env.Op != OpAssign {
				_ = sendFatalError(writer, env.Op, 0, CodeInvalidState)
				return fmt.Errorf("%w: expected assign, got %q", ErrAuthFailed, env.Op)
			}
			resp, code, err := g.handleAssign(sessionCtx, frame)
			if err != nil {
				_ = sendFatalError(writer, OpAssign, 0, code)
				return err
			}
			if err := writer.writeFrame(resp); err != nil {
				return err
			}

		case pooledStateAttested:
			if env.Op != OpChallenge {
				_ = sendFatalError(writer, env.Op, 0, CodeInvalidState)
				return fmt.Errorf("%w: expected challenge, got %q", ErrAuthFailed, env.Op)
			}
			resp, code, err := g.handleChallenge(sessionCtx, frame)
			if err != nil {
				_ = sendFatalError(writer, OpChallenge, 0, code)
				return err
			}
			if err := writer.writeFrame(resp); err != nil {
				return err
			}

		case pooledStateChallenged:
			if env.Op != OpOpen {
				_ = sendFatalError(writer, env.Op, 0, CodeInvalidState)
				return fmt.Errorf("%w: expected open, got %q", ErrAuthFailed, env.Op)
			}
			resp, code, err := g.handleOpen(sessionCtx, frame, reader)
			if err != nil {
				if code != "" {
					_ = sendFatalError(writer, OpOpen, 0, code)
				} else {
					writer.close()
				}
				return err
			}
			if err := writer.writeFrame(resp); err != nil {
				return err
			}

		case pooledStateReady:
			switch env.Op {
			case OpRequest:
				if err := g.handleRequest(sessionCtx, sessionCancel, frame, writer, sem, &wg); err != nil {
					return err
				}
			case OpCancel:
				if err := g.handleCancel(frame, writer); err != nil {
					return err
				}
			default:
				code := CodeInvalidState
				if env.Op != OpAssign && env.Op != OpChallenge && env.Op != OpOpen && env.Op != OpHello {
					code = CodeInvalidRequest
				}
				_ = sendFatalError(writer, env.Op, 0, code)
				return fmt.Errorf("%w: unexpected op %q in ready state", ErrAuthFailed, env.Op)
			}

		default:
			_ = sendFatalError(writer, env.Op, 0, CodeInvalidState)
			return ErrAuthFailed
		}
	}
}

func (g *PooledGuest) bootAndSendHello(ctx context.Context, writer *pooledFrameWriter) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.state != pooledStateInit || g.recipient == nil {
		return ErrInvalidInput
	}

	pubKey, err := g.recipient.Prepare(ctx)
	if err != nil {
		return fmt.Errorf("confidential: recipient prepare failed: %w", err)
	}
	if err := ValidateRSAPublicKeySPKI(pubKey); err != nil {
		return fmt.Errorf("confidential: recipient prepared invalid public key: %w", err)
	}

	var challenge [32]byte
	if _, err := rand.Read(challenge[:]); err != nil {
		return fmt.Errorf("confidential: generate assignment challenge: %w", err)
	}

	g.recipientKeyHash = sha256.Sum256(pubKey)
	g.recipientKeyHashHex = hex.EncodeToString(g.recipientKeyHash[:])
	g.assignmentChallenge = challenge
	g.state = pooledStateWaitingAssign

	helloBytes, err := json.Marshal(pooledHelloMessage{
		Version:     PooledProtocolVersion,
		Op:          OpHello,
		OK:          true,
		Fingerprint: g.recipientKeyHashHex,
		Challenge:   hex.EncodeToString(challenge[:]),
	})
	if err != nil {
		return err
	}
	return writer.writeFrame(helloBytes)
}

func (g *PooledGuest) handleAssign(ctx context.Context, raw []byte) ([]byte, string, error) {
	var req pooledAssignRequest
	if err := decodeStrictJSON(raw, &req); err != nil {
		return nil, CodeInvalidRequest, ErrMalformedFrame
	}
	if ValidateLabel(req.Run) != nil ||
		ValidateLabel(req.Vault) != nil ||
		ValidateLabel(req.Revision) != nil ||
		ValidateLabel(req.Lease) != nil ||
		ValidateLabel(req.SessionID) != nil {
		return nil, CodeInvalidRequest, ErrInvalidInput
	}
	reqFP, err := DecodeHex32(req.Fingerprint)
	if err != nil {
		return nil, CodeInvalidRequest, ErrInvalidInput
	}
	reqChallenge, err := DecodeHex32(req.Challenge)
	if err != nil {
		return nil, CodeInvalidRequest, ErrInvalidInput
	}
	attestNonceSlice, err := DecodeBase64Exact(req.AttestNonce, 32)
	if err != nil {
		return nil, CodeInvalidRequest, ErrInvalidInput
	}
	var attestNonce [32]byte
	copy(attestNonce[:], attestNonceSlice)

	sigBytes, err := DecodeBase64Exact(req.Signature, ed25519.SignatureSize)
	if err != nil {
		return nil, CodeInvalidRequest, ErrInvalidInput
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.state != pooledStateWaitingAssign || g.recipient == nil {
		return nil, CodeInvalidState, ErrAuthFailed
	}
	if subtle.ConstantTimeCompare(reqFP[:], g.recipientKeyHash[:]) != 1 ||
		subtle.ConstantTimeCompare(reqChallenge[:], g.assignmentChallenge[:]) != 1 {
		return nil, CodeUnauthorized, ErrAuthFailed
	}

	binding := SessionBinding{
		Run:        req.Run,
		Vault:      req.Vault,
		Revision:   req.Revision,
		Lease:      req.Lease,
		Generation: req.Generation,
		SessionID:  req.SessionID,
	}
	transcript := AssignTranscriptV2(AssignParamsV2{
		SessionBinding:      binding,
		RecipientKeyHash:    g.recipientKeyHash,
		AssignmentChallenge: g.assignmentChallenge,
		AttestNonce:         attestNonce,
	})
	if !ed25519.Verify(g.issuer, transcript, sigBytes) {
		return nil, CodeUnauthorized, ErrAuthFailed
	}

	if err := g.recipient.Bind(ctx, req.Run, req.Vault); err != nil {
		return nil, CodeRecipientError, err
	}
	doc, pubKey, err := g.recipient.Attest(ctx, attestNonce)
	if err != nil {
		return nil, CodeRecipientError, err
	}
	if len(doc) == 0 || len(doc) > MaxDocumentBytes || ValidateRSAPublicKeySPKI(pubKey) != nil {
		return nil, CodeRecipientError, ErrRecipientProtocol
	}
	pubHash := sha256.Sum256(pubKey)
	if subtle.ConstantTimeCompare(pubHash[:], g.recipientKeyHash[:]) != 1 {
		return nil, CodeRecipientError, ErrRecipientProtocol
	}

	g.binding = binding
	g.attestNonce = attestNonce
	g.state = pooledStateAttested

	resp, err := json.Marshal(pooledAssignResponse{
		Version:   PooledProtocolVersion,
		Op:        OpAssign,
		OK:        true,
		Document:  base64.StdEncoding.EncodeToString(doc),
		PublicKey: base64.StdEncoding.EncodeToString(pubKey),
	})
	if err != nil {
		return nil, CodeInternal, err
	}
	return resp, "", nil
}

func (g *PooledGuest) handleChallenge(ctx context.Context, raw []byte) ([]byte, string, error) {
	var req pooledChallengeRequest
	if err := decodeStrictJSON(raw, &req); err != nil {
		return nil, CodeInvalidRequest, ErrMalformedFrame
	}
	envBytes, err := DecodeBase64Strict(req.Envelope, MaxEnvelopeBytes)
	if err != nil {
		return nil, CodeInvalidRequest, ErrInvalidInput
	}
	sigBytes, err := DecodeBase64Exact(req.Signature, ed25519.SignatureSize)
	if err != nil {
		return nil, CodeInvalidRequest, ErrInvalidInput
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.state != pooledStateAttested || g.recipient == nil {
		return nil, CodeInvalidState, ErrAuthFailed
	}
	if req.Lease != g.binding.Lease || req.SessionID != g.binding.SessionID {
		return nil, CodeUnauthorized, ErrAuthFailed
	}

	envHash := sha256.Sum256(envBytes)
	transcript := ChallengeTranscriptV2(ChallengeParamsV2{
		SessionBinding:        g.binding,
		RecipientKeyHash:      g.recipientKeyHash,
		AssignmentChallenge:   g.assignmentChallenge,
		AttestNonce:           g.attestNonce,
		ChallengeEnvelopeHash: envHash,
	})
	if !ed25519.Verify(g.issuer, transcript, sigBytes) {
		return nil, CodeUnauthorized, ErrAuthFailed
	}

	secret, err := g.recipient.Unwrap(ctx, envBytes)
	if err != nil {
		return nil, CodeRecipientError, err
	}
	defer ZeroBytes(secret[:])

	transHash := sha256.Sum256(transcript)
	keys, err := DerivePooledSessionKeys(secret, transHash)
	if err != nil {
		return nil, CodeInternal, err
	}

	var handshakeNonce [32]byte
	if _, err := rand.Read(handshakeNonce[:]); err != nil {
		keys.Zero()
		return nil, CodeInternal, err
	}
	proof := ComputeProofV2(keys.ProofKey, transHash, handshakeNonce)

	g.challengeEnvHash = envHash
	g.keys = keys
	g.handshakeNonce = handshakeNonce
	g.state = pooledStateChallenged

	resp, err := json.Marshal(pooledChallengeResponse{
		Version:        PooledProtocolVersion,
		Op:             OpChallenge,
		OK:             true,
		Proof:          base64.StdEncoding.EncodeToString(proof[:]),
		GuestChallenge: base64.StdEncoding.EncodeToString(handshakeNonce[:]),
	})
	if err != nil {
		return nil, CodeInternal, err
	}
	return resp, "", nil
}

func (g *PooledGuest) handleOpen(ctx context.Context, raw []byte, bodyReader io.Reader) ([]byte, string, error) {
	var req pooledOpenRequest
	if err := decodeStrictJSON(raw, &req); err != nil {
		return nil, CodeInvalidRequest, ErrMalformedFrame
	}
	if req.CiphertextLen == 0 || req.CiphertextLen > snapshot.MaxCiphertextBytes {
		return nil, CodeOversized, ErrMessageTooLong
	}
	envBytes, err := DecodeBase64Strict(req.Envelope, MaxEnvelopeBytes)
	if err != nil {
		return nil, CodeInvalidRequest, ErrInvalidInput
	}
	defer ZeroBytes(envBytes)

	sigBytes, err := DecodeBase64Exact(req.Signature, ed25519.SignatureSize)
	if err != nil {
		return nil, CodeInvalidRequest, ErrInvalidInput
	}
	ctHash, err := DecodeHex32(req.CiphertextSHA256)
	if err != nil {
		return nil, CodeInvalidRequest, ErrInvalidInput
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.state != pooledStateChallenged || g.recipient == nil {
		return nil, CodeInvalidState, ErrAuthFailed
	}
	if req.Lease != g.binding.Lease || req.SessionID != g.binding.SessionID {
		return nil, CodeUnauthorized, ErrAuthFailed
	}

	vaultEnvHash := sha256.Sum256(envBytes)
	transcript := OpenTranscriptV2(OpenParamsV2{
		SessionBinding:        g.binding,
		RecipientKeyHash:      g.recipientKeyHash,
		AssignmentChallenge:   g.assignmentChallenge,
		ChallengeEnvelopeHash: g.challengeEnvHash,
		VaultKeyEnvelopeHash:  vaultEnvHash,
		CiphertextHash:        ctHash,
		CiphertextLen:         req.CiphertextLen,
		HandshakeNonce:        g.handshakeNonce,
	})
	if !ed25519.Verify(g.issuer, transcript, sigBytes) {
		return nil, CodeUnauthorized, ErrAuthFailed
	}

	if err := g.verifyScratch(g.tmpDir); err != nil {
		return nil, CodeScratchError, err
	}

	bodyLen, eof, err := readFrameLength(bodyReader)
	if err != nil || eof {
		return nil, "", ErrMalformedFrame
	}
	if uint64(bodyLen) != req.CiphertextLen {
		return nil, CodeInvalidRequest, ErrMalformedFrame
	}
	ciphertext := make([]byte, bodyLen)
	if _, err := io.ReadFull(bodyReader, ciphertext); err != nil {
		return nil, "", ErrMalformedFrame
	}

	gotHash := sha256.Sum256(ciphertext)
	if subtle.ConstantTimeCompare(gotHash[:], ctHash[:]) != 1 {
		return nil, CodeSnapshotError, ErrAuthFailed
	}

	rawKey, err := g.recipient.Unwrap(ctx, envBytes)
	if err != nil {
		return nil, CodeRecipientError, err
	}
	defer ZeroBytes(rawKey[:])

	// Close the recipient helper once both envelopes are unwrapped so the
	// ephemeral RSA private key does not remain resident during warm reads.
	recipient := g.recipient
	g.recipient = nil
	_ = recipient.Close()

	start := time.Now()
	reader, _, err := snapshot.Open(ctx, g.binding.Vault, g.binding.Revision, snapshot.Key(rawKey), ciphertext)
	openMS := float64(time.Since(start).Microseconds()) / 1000.0
	ciphertext = nil
	if err != nil {
		return nil, CodeSnapshotError, err
	}

	var sessionNonce [32]byte
	if _, err := rand.Read(sessionNonce[:]); err != nil {
		_ = reader.Close()
		return nil, CodeInternal, err
	}
	ackPlain, err := json.Marshal(pooledOpenAckPlaintext{
		SessionNonce: base64.StdEncoding.EncodeToString(sessionNonce[:]),
		OpenMS:       openMS,
		PeakRSSKiB:   peakRSSKiB(),
	})
	if err != nil {
		_ = reader.Close()
		return nil, CodeInternal, err
	}
	defer ZeroBytes(ackPlain)

	ackNonce := DeriveDirectionalNonceV2(g.keys.G2CIV, dirG2CReply, 0)
	ackAAD := OpenAckAADV2(g.binding, ctHash, g.handshakeNonce)
	sealed, err := SealAESGCM(g.keys.G2CKey, ackNonce, ackPlain, ackAAD)
	if err != nil {
		_ = reader.Close()
		return nil, CodeInternal, err
	}

	g.reader = reader
	g.sessionNonce = sessionNonce
	g.replay = replayWindow{}
	g.lastCancelSeq = 0
	g.state = pooledStateReady

	resp, err := json.Marshal(pooledOpenResponse{
		Version:    PooledProtocolVersion,
		Op:         OpOpen,
		OK:         true,
		Done:       true,
		Ciphertext: base64.StdEncoding.EncodeToString(sealed),
	})
	if err != nil {
		_ = reader.Close()
		g.reader = nil
		return nil, CodeInternal, err
	}
	return resp, "", nil
}

func (g *PooledGuest) handleRequest(
	sessionCtx context.Context,
	sessionCancel context.CancelFunc,
	raw []byte,
	writer *pooledFrameWriter,
	sem chan struct{},
	wg *sync.WaitGroup,
) error {
	var req pooledEncryptedRequest
	if err := decodeStrictJSON(raw, &req); err != nil {
		_ = sendFatalError(writer, OpRequest, 0, CodeInvalidRequest)
		return ErrMalformedFrame
	}
	ct, err := DecodeBase64Strict(req.Ciphertext, 64<<10)
	if err != nil {
		_ = sendFatalError(writer, OpRequest, req.Seq, CodeInvalidRequest)
		return ErrInvalidInput
	}

	g.mu.Lock()
	if g.state != pooledStateReady || g.reader == nil {
		g.mu.Unlock()
		_ = sendFatalError(writer, OpRequest, req.Seq, CodeInvalidState)
		return ErrAuthFailed
	}
	if req.Lease != g.binding.Lease || req.SessionID != g.binding.SessionID {
		g.mu.Unlock()
		_ = sendFatalError(writer, OpRequest, req.Seq, CodeUnauthorized)
		return ErrAuthFailed
	}
	if !g.replay.canAccept(req.Seq) {
		g.mu.Unlock()
		_ = sendFatalError(writer, OpRequest, req.Seq, CodeReplay)
		return ErrAuthFailed
	}

	reqNonceAEAD := DeriveDirectionalNonceV2(g.keys.C2GIV, dirC2GReq, req.Seq)
	reqAAD := RequestAADV2(g.binding, req.Seq)
	plain, err := OpenAESGCM(g.keys.C2GKey, reqNonceAEAD, ct, reqAAD)
	if err != nil {
		g.mu.Unlock()
		_ = sendFatalError(writer, OpRequest, req.Seq, CodeUnauthorized)
		return ErrAuthFailed
	}
	defer ZeroBytes(plain)

	var inner pooledInnerRequestPlaintext
	if err := decodeStrictJSON(plain, &inner); err != nil {
		g.mu.Unlock()
		_ = sendFatalError(writer, OpRequest, req.Seq, CodeInvalidRequest)
		return ErrMalformedFrame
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
		_ = sendFatalError(writer, OpRequest, req.Seq, CodeUnauthorized)
		return ErrAuthFailed
	}
	if ValidateToken(grant.Subject) != nil || ValidateOperationValue(grant.Operation, inner.Value) != nil {
		g.mu.Unlock()
		_ = sendFatalError(writer, OpRequest, req.Seq, CodeInvalidRequest)
		return ErrInvalidInput
	}

	grantDigest, err := DecodeHex32(grant.RequestDigest)
	if err != nil {
		g.mu.Unlock()
		_ = sendFatalError(writer, OpRequest, req.Seq, CodeInvalidRequest)
		return ErrInvalidInput
	}
	wantDigest := RequestDigestV2(grant.Operation, inner.Value)
	if subtle.ConstantTimeCompare(grantDigest[:], wantDigest[:]) != 1 {
		g.mu.Unlock()
		_ = sendFatalError(writer, OpRequest, req.Seq, CodeUnauthorized)
		return ErrAuthFailed
	}

	grantSessionNonceSlice, err := DecodeBase64Exact(grant.SessionNonce, 32)
	if err != nil {
		g.mu.Unlock()
		_ = sendFatalError(writer, OpRequest, req.Seq, CodeInvalidRequest)
		return ErrInvalidInput
	}
	var grantSessionNonce [32]byte
	copy(grantSessionNonce[:], grantSessionNonceSlice)
	if subtle.ConstantTimeCompare(grantSessionNonce[:], g.sessionNonce[:]) != 1 {
		g.mu.Unlock()
		_ = sendFatalError(writer, OpRequest, req.Seq, CodeReplay)
		return ErrAuthFailed
	}

	reqNonceSlice, err := DecodeBase64Exact(grant.RequestNonce, 16)
	if err != nil {
		g.mu.Unlock()
		_ = sendFatalError(writer, OpRequest, req.Seq, CodeInvalidRequest)
		return ErrInvalidInput
	}
	var reqNonce [16]byte
	copy(reqNonce[:], reqNonceSlice)

	sigBytes, err := DecodeBase64Exact(grant.Signature, ed25519.SignatureSize)
	if err != nil {
		g.mu.Unlock()
		_ = sendFatalError(writer, OpRequest, req.Seq, CodeUnauthorized)
		return ErrAuthFailed
	}

	if grant.IssuedAtMS <= 0 || grant.ExpiresAtMS <= grant.IssuedAtMS ||
		grant.ExpiresAtMS-grant.IssuedAtMS > MaxGrantTTL.Milliseconds() {
		g.mu.Unlock()
		_ = sendFatalError(writer, OpRequest, req.Seq, CodeUnauthorized)
		return ErrAuthFailed
	}

	grantTranscript := GrantTranscriptV2(GrantParamsV2{
		SessionBinding:   g.binding,
		RecipientKeyHash: g.recipientKeyHash,
		Subject:          grant.Subject,
		Operation:        grant.Operation,
		Seq:              grant.Seq,
		RequestDigest:    wantDigest,
		SessionNonce:     grantSessionNonce,
		RequestNonce:     reqNonce,
		IssuedAtMS:       grant.IssuedAtMS,
		ExpiresAtMS:      grant.ExpiresAtMS,
	})
	if !ed25519.Verify(g.issuer, grantTranscript, sigBytes) {
		g.mu.Unlock()
		_ = sendFatalError(writer, OpRequest, req.Seq, CodeUnauthorized)
		return ErrAuthFailed
	}

	if !g.replay.mark(grant.Seq) {
		g.mu.Unlock()
		_ = sendFatalError(writer, OpRequest, req.Seq, CodeReplay)
		return ErrAuthFailed
	}

	nowMS := g.now().UnixMilli()
	binding := g.binding
	g2cKey := g.keys.G2CKey
	g2cIV := g.keys.G2CIV
	reader := g.reader
	onBeforeExec := g.onBeforeExec
	g.mu.Unlock()

	if nowMS > grant.ExpiresAtMS {
		defer ZeroBytes(g2cKey[:])
		defer ZeroBytes(g2cIV[:])
		return writeEncryptedReply(writer, binding, g2cKey, g2cIV, grant.Seq, wantDigest, reqNonce, pooledInnerErrorReply{
			OK:   false,
			Code: CodeGrantExpired,
		})
	}

	select {
	case sem <- struct{}{}:
	default:
		defer ZeroBytes(g2cKey[:])
		defer ZeroBytes(g2cIV[:])
		return writeEncryptedReply(writer, binding, g2cKey, g2cIV, grant.Seq, wantDigest, reqNonce, pooledInnerErrorReply{
			OK:   false,
			Code: CodeBusy,
		})
	}

	remaining := time.Duration(grant.ExpiresAtMS-nowMS) * time.Millisecond
	if remaining > MaxGrantTTL {
		remaining = MaxGrantTTL
	}
	reqCtx, reqCancel := context.WithTimeout(sessionCtx, remaining)
	flight := &inFlightRequest{cancel: reqCancel}
	g.registerCancel(grant.Seq, flight)

	op := grant.Operation
	val := inner.Value
	seq := grant.Seq

	wg.Add(1)
	go func() {
		defer wg.Done()
		defer func() { <-sem }()
		defer g.unregisterCancel(seq)
		defer reqCancel()
		defer ZeroBytes(g2cKey[:])
		defer ZeroBytes(g2cIV[:])

		if onBeforeExec != nil {
			onBeforeExec(reqCtx, seq, op, val)
		}

		var replyPayload any
		start := time.Now()
		if err := reqCtx.Err(); err != nil {
			if sessionCtx.Err() != nil {
				return
			}
			replyPayload = contextErrorReply(flight, time.Since(start))
		} else {
			switch op {
			case ActionSearch:
				ids, err := reader.Search(reqCtx, val)
				queryMS := float64(time.Since(start).Microseconds()) / 1000.0
				if err != nil {
					if sessionCtx.Err() != nil {
						return
					}
					if reqCtx.Err() != nil {
						replyPayload = contextErrorReply(flight, time.Since(start))
					} else {
						code := CodeSnapshotError
						if errors.Is(err, snapshot.ErrInvalidQuery) {
							code = CodeInvalidQuery
						}
						replyPayload = pooledInnerErrorReply{
							OK:      false,
							Code:    code,
							QueryMS: queryMS,
						}
					}
				} else {
					if ids == nil {
						ids = []string{}
					}
					replyPayload = pooledInnerSearchReply{
						OK:       true,
						Revision: binding.Revision,
						IDs:      ids,
						QueryMS:  queryMS,
					}
				}
			case ActionRead:
				body, err := reader.Note(val)
				queryMS := float64(time.Since(start).Microseconds()) / 1000.0
				if err != nil {
					code := CodeSnapshotError
					if errors.Is(err, snapshot.ErrNoteNotFound) {
						code = CodeStaleHandle
					}
					replyPayload = pooledInnerErrorReply{
						OK:      false,
						Code:    code,
						QueryMS: queryMS,
					}
				} else {
					replyPayload = pooledInnerReadReply{
						OK:       true,
						Revision: binding.Revision,
						Body:     base64.StdEncoding.EncodeToString(body),
						QueryMS:  queryMS,
					}
				}
			default:
				replyPayload = pooledInnerErrorReply{
					OK:   false,
					Code: CodeInvalidRequest,
				}
			}
		}

		if err := writeEncryptedReply(writer, binding, g2cKey, g2cIV, seq, wantDigest, reqNonce, replyPayload); err != nil {
			sessionCancel()
		}
	}()

	return nil
}

func (g *PooledGuest) handleCancel(raw []byte, writer *pooledFrameWriter) error {
	var req pooledCancelRequest
	if err := decodeStrictJSON(raw, &req); err != nil {
		_ = sendFatalError(writer, OpCancel, 0, CodeInvalidRequest)
		return ErrMalformedFrame
	}
	ct, err := DecodeBase64Strict(req.Ciphertext, 4096)
	if err != nil {
		_ = sendFatalError(writer, OpCancel, 0, CodeInvalidRequest)
		return ErrInvalidInput
	}

	g.mu.Lock()
	if g.state != pooledStateReady {
		g.mu.Unlock()
		_ = sendFatalError(writer, OpCancel, 0, CodeInvalidState)
		return ErrAuthFailed
	}
	if req.Lease != g.binding.Lease || req.SessionID != g.binding.SessionID {
		g.mu.Unlock()
		_ = sendFatalError(writer, OpCancel, 0, CodeUnauthorized)
		return ErrAuthFailed
	}
	if req.CancelSeq == 0 || req.CancelSeq > maxValidSeq || req.CancelSeq <= g.lastCancelSeq {
		g.mu.Unlock()
		_ = sendFatalError(writer, OpCancel, 0, CodeReplay)
		return ErrAuthFailed
	}

	cancelNonce := DeriveDirectionalNonceV2(g.keys.C2GIV, dirC2GCancel, req.CancelSeq)
	cancelAAD := CancelAADV2(g.binding, req.CancelSeq)
	plain, err := OpenAESGCM(g.keys.C2GKey, cancelNonce, ct, cancelAAD)
	if err != nil {
		g.mu.Unlock()
		_ = sendFatalError(writer, OpCancel, 0, CodeUnauthorized)
		return ErrAuthFailed
	}
	defer ZeroBytes(plain)

	var inner pooledCancelPlaintext
	if err := decodeStrictJSON(plain, &inner); err != nil || inner.TargetSeq == 0 || inner.TargetSeq > maxValidSeq {
		g.mu.Unlock()
		_ = sendFatalError(writer, OpCancel, 0, CodeInvalidRequest)
		return ErrMalformedFrame
	}
	g.lastCancelSeq = req.CancelSeq
	g.mu.Unlock()

	g.cancelInFlight(inner.TargetSeq)
	return nil
}

func contextErrorReply(flight *inFlightRequest, elapsed time.Duration) pooledInnerErrorReply {
	code := CodeGrantExpired
	if flight.cancelledByClient.Load() {
		code = CodeCancelled
	}
	return pooledInnerErrorReply{
		OK:      false,
		Code:    code,
		QueryMS: float64(elapsed.Microseconds()) / 1000.0,
	}
}

func writeEncryptedReply(
	writer *pooledFrameWriter,
	binding SessionBinding,
	g2cKey [32]byte,
	g2cIV [12]byte,
	seq uint64,
	reqDigest [32]byte,
	reqNonce [16]byte,
	payload any,
) error {
	replyPlain, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	defer ZeroBytes(replyPlain)

	respNonce := DeriveDirectionalNonceV2(g2cIV, dirG2CReply, seq)
	respAAD := ResponseAADV2(binding, seq, reqDigest, reqNonce)
	sealed, err := SealAESGCM(g2cKey, respNonce, replyPlain, respAAD)
	if err != nil {
		return err
	}

	frame, err := json.Marshal(pooledEncryptedResponse{
		Version:    PooledProtocolVersion,
		Op:         OpRequest,
		OK:         true,
		Lease:      binding.Lease,
		SessionID:  binding.SessionID,
		Seq:        seq,
		Ciphertext: base64.StdEncoding.EncodeToString(sealed),
	})
	if err != nil {
		return err
	}
	return writer.writeFrame(frame)
}

func sendFatalError(writer *pooledFrameWriter, op string, seq uint64, code string) error {
	frame, err := json.Marshal(pooledErrorResponse{
		Version: PooledProtocolVersion,
		Op:      op,
		OK:      false,
		Seq:     seq,
		Code:    code,
	})
	if err != nil {
		writer.close()
		return err
	}
	return writer.writeFinalAndClose(frame)
}
