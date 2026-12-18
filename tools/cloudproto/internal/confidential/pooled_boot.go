package confidential

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
)

func (g *PooledGuest) bootAndSendHello(ctx context.Context, writer *pooledFrameWriter) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.state != pooledStateInit || g.recipient == nil {
		return readerwire.ErrInvalidInput
	}

	pubKey, err := g.recipient.Prepare(ctx)
	if err != nil {
		return fmt.Errorf("confidential: recipient prepare failed: %w", err)
	}
	if err := readerwire.ValidateRSAPublicKeySPKI(pubKey); err != nil {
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
		Version:     readerwire.PooledProtocolVersion,
		Op:          readerwire.OpHello,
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
		return nil, readerwire.CodeInvalidRequest, readerwire.ErrMalformedFrame
	}
	if readerwire.ValidateLabel(req.Run) != nil ||
		readerwire.ValidateLabel(req.Vault) != nil ||
		readerwire.ValidateLabel(req.Revision) != nil ||
		readerwire.ValidateLabel(req.Lease) != nil ||
		readerwire.ValidateLabel(req.SessionID) != nil {
		return nil, readerwire.CodeInvalidRequest, readerwire.ErrInvalidInput
	}
	reqFP, err := readerwire.DecodeHex32(req.Fingerprint)
	if err != nil {
		return nil, readerwire.CodeInvalidRequest, readerwire.ErrInvalidInput
	}
	reqChallenge, err := readerwire.DecodeHex32(req.Challenge)
	if err != nil {
		return nil, readerwire.CodeInvalidRequest, readerwire.ErrInvalidInput
	}
	issuerNonceSlice, err := readerwire.DecodeBase64Exact(req.AttestNonce, 32)
	if err != nil {
		return nil, readerwire.CodeInvalidRequest, readerwire.ErrInvalidInput
	}
	var issuerNonce [32]byte
	copy(issuerNonce[:], issuerNonceSlice)

	sigBytes, err := readerwire.DecodeBase64Exact(req.Signature, ed25519.SignatureSize)
	if err != nil {
		return nil, readerwire.CodeInvalidRequest, readerwire.ErrInvalidInput
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.state != pooledStateWaitingAssign || g.recipient == nil {
		return nil, readerwire.CodeInvalidState, readerwire.ErrAuthFailed
	}
	if subtle.ConstantTimeCompare(reqFP[:], g.recipientKeyHash[:]) != 1 ||
		subtle.ConstantTimeCompare(reqChallenge[:], g.assignmentChallenge[:]) != 1 {
		return nil, readerwire.CodeUnauthorized, readerwire.ErrAuthFailed
	}

	binding := readerwire.SessionBinding{
		Run:        req.Run,
		Vault:      req.Vault,
		Revision:   req.Revision,
		Lease:      req.Lease,
		Generation: req.Generation,
		SessionID:  req.SessionID,
	}
	transcript := readerwire.AssignTranscriptV2(readerwire.AssignParamsV2{
		SessionBinding:      binding,
		RecipientKeyHash:    g.recipientKeyHash,
		AssignmentChallenge: g.assignmentChallenge,
		AttestNonce:         issuerNonce,
	})
	if !ed25519.Verify(g.issuer, transcript, sigBytes) {
		return nil, readerwire.CodeUnauthorized, readerwire.ErrAuthFailed
	}

	if err := g.recipient.Bind(ctx, req.Run, req.Vault); err != nil {
		return nil, readerwire.CodeRecipientError, err
	}
	modelKey, signer, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, readerwire.CodeInternal, err
	}
	e2eSigner, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, readerwire.CodeInternal, err
	}
	e2ePubRaw, err := readerwire.MarshalP256PublicKeyRaw(&e2eSigner.PublicKey)
	if err != nil {
		return nil, readerwire.CodeInternal, err
	}
	g.modelSigner = signer
	g.e2eSigner = e2eSigner
	g.e2ePubRaw = e2ePubRaw
	attestNonce := readerwire.ModelAttestNonceV2(transcript, modelKey)
	e2eCommit := readerwire.E2EAttestCommitment(transcript, e2ePubRaw, g.bundleDigest)
	e2eAttestSig := ed25519.Sign(signer, e2eCommit[:])
	doc, pubKey, err := g.recipient.Attest(ctx, attestNonce)
	if err != nil {
		return nil, readerwire.CodeRecipientError, err
	}
	if len(doc) == 0 || len(doc) > readerwire.MaxDocumentBytes || readerwire.ValidateRSAPublicKeySPKI(pubKey) != nil {
		return nil, readerwire.CodeRecipientError, ErrRecipientProtocol
	}
	pubHash := sha256.Sum256(pubKey)
	if subtle.ConstantTimeCompare(pubHash[:], g.recipientKeyHash[:]) != 1 {
		return nil, readerwire.CodeRecipientError, ErrRecipientProtocol
	}

	g.binding = binding
	g.attestNonce = attestNonce
	g.state = pooledStateAttested

	resp, err := json.Marshal(pooledAssignResponse{
		Version:            readerwire.PooledProtocolVersion,
		Op:                 readerwire.OpAssign,
		OK:                 true,
		Document:           base64.StdEncoding.EncodeToString(doc),
		PublicKey:          base64.StdEncoding.EncodeToString(pubKey),
		ModelPublicKey:     base64.StdEncoding.EncodeToString(modelKey),
		E2EPublicKey:       base64.StdEncoding.EncodeToString(e2ePubRaw),
		BundleDigest:       g.bundleDigest,
		E2EAttestSignature: base64.StdEncoding.EncodeToString(e2eAttestSig),
	})
	if err != nil {
		return nil, readerwire.CodeInternal, err
	}
	return resp, "", nil
}

func (g *PooledGuest) handleChallenge(ctx context.Context, raw []byte) ([]byte, string, error) {
	var req pooledChallengeRequest
	if err := decodeStrictJSON(raw, &req); err != nil {
		return nil, readerwire.CodeInvalidRequest, readerwire.ErrMalformedFrame
	}
	envBytes, err := readerwire.DecodeBase64Strict(req.Envelope, readerwire.MaxEnvelopeBytes)
	if err != nil {
		return nil, readerwire.CodeInvalidRequest, readerwire.ErrInvalidInput
	}
	sigBytes, err := readerwire.DecodeBase64Exact(req.Signature, ed25519.SignatureSize)
	if err != nil {
		return nil, readerwire.CodeInvalidRequest, readerwire.ErrInvalidInput
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.state != pooledStateAttested || g.recipient == nil {
		return nil, readerwire.CodeInvalidState, readerwire.ErrAuthFailed
	}
	if req.Lease != g.binding.Lease || req.SessionID != g.binding.SessionID {
		return nil, readerwire.CodeUnauthorized, readerwire.ErrAuthFailed
	}

	envHash := sha256.Sum256(envBytes)
	transcript := readerwire.ChallengeTranscriptV2(readerwire.ChallengeParamsV2{
		SessionBinding:        g.binding,
		RecipientKeyHash:      g.recipientKeyHash,
		AssignmentChallenge:   g.assignmentChallenge,
		AttestNonce:           g.attestNonce,
		ChallengeEnvelopeHash: envHash,
	})
	if !ed25519.Verify(g.issuer, transcript, sigBytes) {
		return nil, readerwire.CodeUnauthorized, readerwire.ErrAuthFailed
	}

	secret, err := g.recipient.Unwrap(ctx, envBytes)
	if err != nil {
		return nil, readerwire.CodeRecipientError, err
	}
	defer readerwire.ZeroBytes(secret[:])

	transHash := sha256.Sum256(transcript)
	keys, err := readerwire.DerivePooledSessionKeys(secret, transHash)
	if err != nil {
		return nil, readerwire.CodeInternal, err
	}

	var handshakeNonce [32]byte
	if _, err := rand.Read(handshakeNonce[:]); err != nil {
		keys.Zero()
		return nil, readerwire.CodeInternal, err
	}
	proof := readerwire.ComputeProofV2(keys.ProofKey, transHash, handshakeNonce)

	g.challengeEnvHash = envHash
	g.keys = keys
	g.handshakeNonce = handshakeNonce
	g.state = pooledStateChallenged

	resp, err := json.Marshal(pooledChallengeResponse{
		Version:        readerwire.PooledProtocolVersion,
		Op:             readerwire.OpChallenge,
		OK:             true,
		Proof:          base64.StdEncoding.EncodeToString(proof[:]),
		GuestChallenge: base64.StdEncoding.EncodeToString(handshakeNonce[:]),
	})
	if err != nil {
		return nil, readerwire.CodeInternal, err
	}
	return resp, "", nil
}

func (g *PooledGuest) handleOpen(ctx context.Context, raw []byte, bodyReader io.Reader) ([]byte, string, error) {
	var req pooledOpenRequest
	if err := decodeStrictJSON(raw, &req); err != nil {
		return nil, readerwire.CodeInvalidRequest, readerwire.ErrMalformedFrame
	}
	if req.CiphertextLen == 0 || req.CiphertextLen > snapshot.MaxCiphertextBytes {
		return nil, readerwire.CodeOversized, readerwire.ErrMessageTooLong
	}
	envBytes, err := readerwire.DecodeBase64Strict(req.Envelope, readerwire.MaxEnvelopeBytes)
	if err != nil {
		return nil, readerwire.CodeInvalidRequest, readerwire.ErrInvalidInput
	}
	defer readerwire.ZeroBytes(envBytes)

	sigBytes, err := readerwire.DecodeBase64Exact(req.Signature, ed25519.SignatureSize)
	if err != nil {
		return nil, readerwire.CodeInvalidRequest, readerwire.ErrInvalidInput
	}
	ctHash, err := readerwire.DecodeHex32(req.CiphertextSHA256)
	if err != nil {
		return nil, readerwire.CodeInvalidRequest, readerwire.ErrInvalidInput
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.state != pooledStateChallenged || g.recipient == nil {
		return nil, readerwire.CodeInvalidState, readerwire.ErrAuthFailed
	}
	if req.Lease != g.binding.Lease || req.SessionID != g.binding.SessionID {
		return nil, readerwire.CodeUnauthorized, readerwire.ErrAuthFailed
	}

	vaultEnvHash := sha256.Sum256(envBytes)
	transcript := readerwire.OpenTranscriptV2(readerwire.OpenParamsV2{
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
		return nil, readerwire.CodeUnauthorized, readerwire.ErrAuthFailed
	}

	if err := g.verifyScratch(g.tmpDir); err != nil {
		return nil, readerwire.CodeScratchError, err
	}

	bodyLen, eof, err := readFrameLength(bodyReader)
	if err != nil || eof {
		return nil, "", readerwire.ErrMalformedFrame
	}
	if uint64(bodyLen) != req.CiphertextLen {
		return nil, readerwire.CodeInvalidRequest, readerwire.ErrMalformedFrame
	}
	ciphertext := make([]byte, bodyLen)
	if _, err := io.ReadFull(bodyReader, ciphertext); err != nil {
		return nil, "", readerwire.ErrMalformedFrame
	}

	gotHash := sha256.Sum256(ciphertext)
	if subtle.ConstantTimeCompare(gotHash[:], ctHash[:]) != 1 {
		return nil, readerwire.CodeSnapshotError, readerwire.ErrAuthFailed
	}

	rawKey, err := g.recipient.Unwrap(ctx, envBytes)
	if err != nil {
		return nil, readerwire.CodeRecipientError, err
	}
	defer readerwire.ZeroBytes(rawKey[:])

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
		return nil, readerwire.CodeSnapshotError, err
	}

	var sessionNonce [32]byte
	if _, err := rand.Read(sessionNonce[:]); err != nil {
		_ = reader.Close()
		return nil, readerwire.CodeInternal, err
	}
	ackPlain, err := json.Marshal(pooledOpenAckPlaintext{
		SessionNonce: base64.StdEncoding.EncodeToString(sessionNonce[:]),
		OpenMS:       openMS,
		PeakRSSKiB:   peakRSSKiB(),
	})
	if err != nil {
		_ = reader.Close()
		return nil, readerwire.CodeInternal, err
	}
	defer readerwire.ZeroBytes(ackPlain)

	ackNonce := readerwire.DeriveDirectionalNonceV2(g.keys.G2CIV, dirG2CReply, 0)
	ackAAD := readerwire.OpenAckAADV2(g.binding, ctHash, g.handshakeNonce)
	sealed, err := readerwire.SealAESGCM(g.keys.G2CKey, ackNonce, ackPlain, ackAAD)
	if err != nil {
		_ = reader.Close()
		return nil, readerwire.CodeInternal, err
	}

	g.reader = reader
	g.sessionNonce = sessionNonce
	g.replay = replayWindow{}
	g.lastCancelSeq = 0
	g.state = pooledStateReady

	resp, err := json.Marshal(pooledOpenResponse{
		Version:    readerwire.PooledProtocolVersion,
		Op:         readerwire.OpOpen,
		OK:         true,
		Done:       true,
		Ciphertext: base64.StdEncoding.EncodeToString(sealed),
	})
	if err != nil {
		_ = reader.Close()
		g.reader = nil
		return nil, readerwire.CodeInternal, err
	}
	return resp, "", nil
}
