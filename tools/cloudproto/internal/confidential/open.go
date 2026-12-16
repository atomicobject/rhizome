package confidential

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
	"time"
)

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
		PeakRSSKiB:    peakRSSKiB(),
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
