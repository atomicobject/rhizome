package confidential

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
	"time"
)

func (g *Guest) handleOpen(ctx context.Context, raw []byte) ([]byte, error) {
	var req openRequest
	if err := decodeStrictJSON(raw, &req); err != nil {
		return marshalError(readerwire.OpOpen, readerwire.CodeInvalidRequest)
	}
	if req.CiphertextLen == 0 || req.CiphertextLen > snapshot.MaxCiphertextBytes {
		return marshalError(readerwire.OpOpen, readerwire.CodeOversized)
	}
	envBytes, err := readerwire.DecodeBase64Strict(req.Envelope, readerwire.MaxEnvelopeBytes)
	if err != nil {
		return marshalError(readerwire.OpOpen, readerwire.CodeInvalidRequest)
	}
	sigBytes, err := readerwire.DecodeBase64Exact(req.Signature, ed25519.SignatureSize)
	if err != nil {
		return marshalError(readerwire.OpOpen, readerwire.CodeInvalidRequest)
	}
	ctHash, err := readerwire.DecodeHex32(req.CiphertextSHA256)
	if err != nil {
		return marshalError(readerwire.OpOpen, readerwire.CodeInvalidRequest)
	}
	chunk, err := readerwire.DecodeBase64Strict(req.Chunk, g.maxChunkBytes)
	if err != nil {
		return marshalError(readerwire.OpOpen, readerwire.CodeInvalidRequest)
	}
	if uint64(len(chunk)) > req.CiphertextLen {
		return marshalError(readerwire.OpOpen, readerwire.CodeInvalidRequest)
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.state != stateChallenged || g.recipient == nil {
		return marshalError(readerwire.OpOpen, readerwire.CodeInvalidState)
	}
	if req.Lease != g.binding.Lease || req.SessionID != g.binding.SessionID {
		return marshalError(readerwire.OpOpen, readerwire.CodeUnauthorized)
	}

	vaultEnvHash := sha256.Sum256(envBytes)
	transcript := readerwire.OpenTranscript(readerwire.OpenParams{
		SessionBinding:        g.binding,
		RecipientKeyHash:      g.recipientKeyHash,
		ChallengeEnvelopeHash: g.challengeEnvHash,
		VaultKeyEnvelopeHash:  vaultEnvHash,
		CiphertextHash:        ctHash,
		CiphertextLen:         req.CiphertextLen,
		GuestChallenge:        g.activeChallenge,
	})
	if !ed25519.Verify(g.issuer, transcript, sigBytes) {
		return marshalError(readerwire.OpOpen, readerwire.CodeUnauthorized)
	}

	if err := g.verifyScratch(g.tmpDir); err != nil {
		return marshalError(readerwire.OpOpen, readerwire.CodeScratchError)
	}

	if uint64(len(chunk)) == req.CiphertextLen {
		return g.finalizeOpenLocked(ctx, readerwire.OpOpen, envBytes, ctHash, chunk)
	}

	buf := make([]byte, 0, req.CiphertextLen)
	buf = append(buf, chunk...)
	g.vaultKeyEnvelope = envBytes
	g.expectedCiphertext = ctHash
	g.expectedCipherLen = req.CiphertextLen
	g.pendingCiphertext = buf
	g.state = stateLoading

	return json.Marshal(openResponse{
		Version:  readerwire.ProtocolVersion,
		Op:       readerwire.OpOpen,
		OK:       true,
		Done:     false,
		Received: uint64(len(buf)),
	})
}

func (g *Guest) handleOpenChunk(ctx context.Context, raw []byte) ([]byte, error) {
	var req openChunkRequest
	if err := decodeStrictJSON(raw, &req); err != nil {
		return marshalError(readerwire.OpOpenChunk, readerwire.CodeInvalidRequest)
	}
	chunk, err := readerwire.DecodeBase64Strict(req.Chunk, g.maxChunkBytes)
	if err != nil {
		return marshalError(readerwire.OpOpenChunk, readerwire.CodeInvalidRequest)
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	if g.state != stateLoading || g.recipient == nil {
		return marshalError(readerwire.OpOpenChunk, readerwire.CodeInvalidState)
	}
	if req.Lease != g.binding.Lease || req.SessionID != g.binding.SessionID {
		return marshalError(readerwire.OpOpenChunk, readerwire.CodeUnauthorized)
	}
	if req.Offset != uint64(len(g.pendingCiphertext)) {
		return marshalError(readerwire.OpOpenChunk, readerwire.CodeInvalidRequest)
	}
	if req.Offset+uint64(len(chunk)) > g.expectedCipherLen {
		return marshalError(readerwire.OpOpenChunk, readerwire.CodeOversized)
	}

	g.pendingCiphertext = append(g.pendingCiphertext, chunk...)
	if uint64(len(g.pendingCiphertext)) < g.expectedCipherLen {
		return json.Marshal(openResponse{
			Version:  readerwire.ProtocolVersion,
			Op:       readerwire.OpOpenChunk,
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
	return g.finalizeOpenLocked(ctx, readerwire.OpOpenChunk, envBytes, ctHash, ctBytes)
}

func (g *Guest) finalizeOpenLocked(ctx context.Context, op string, vaultKeyEnvelope []byte, expectedHash [32]byte, ciphertext []byte) ([]byte, error) {
	defer readerwire.ZeroBytes(vaultKeyEnvelope)

	gotHash := sha256.Sum256(ciphertext)
	if subtle.ConstantTimeCompare(gotHash[:], expectedHash[:]) != 1 {
		g.failClosedLocked()
		return marshalError(op, readerwire.CodeSnapshotError)
	}

	rawKey, err := g.recipient.Unwrap(ctx, vaultKeyEnvelope)
	if err != nil {
		g.failClosedLocked()
		return marshalError(op, readerwire.CodeRecipientError)
	}
	defer readerwire.ZeroBytes(rawKey[:])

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
		return marshalError(op, readerwire.CodeSnapshotError)
	}

	var nextChallenge [32]byte
	if _, err := rand.Read(nextChallenge[:]); err != nil {
		_ = reader.Close()
		g.failClosedLocked()
		return marshalError(op, readerwire.CodeInternal)
	}
	ackPlain, err := json.Marshal(openAckPlaintext{
		NextChallenge: base64.StdEncoding.EncodeToString(nextChallenge[:]),
		OpenMS:        openMS,
		PeakRSSKiB:    peakRSSKiB(),
	})
	if err != nil {
		_ = reader.Close()
		g.failClosedLocked()
		return marshalError(op, readerwire.CodeInternal)
	}

	var aeadNonce [12]byte
	if _, err := rand.Read(aeadNonce[:]); err != nil {
		_ = reader.Close()
		g.failClosedLocked()
		return marshalError(op, readerwire.CodeInternal)
	}
	aad := readerwire.OpenAckAAD(g.binding, expectedHash)
	sealed, err := readerwire.SealAESGCM(g.keys.G2CKey, aeadNonce, ackPlain, aad)
	if err != nil {
		_ = reader.Close()
		g.failClosedLocked()
		return marshalError(op, readerwire.CodeInternal)
	}

	g.reader = reader
	g.activeChallenge = nextChallenge
	g.state = stateReady

	return json.Marshal(openResponse{
		Version:    readerwire.ProtocolVersion,
		Op:         op,
		OK:         true,
		Done:       true,
		Nonce:      base64.StdEncoding.EncodeToString(aeadNonce[:]),
		Ciphertext: base64.StdEncoding.EncodeToString(sealed),
	})
}
