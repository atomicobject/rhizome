package confidential

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
)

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
