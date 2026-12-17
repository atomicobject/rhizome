package mailbox

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/confidential"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func (s *Session) startLocked(
	ctx context.Context,
	exchange ExchangeFunc,
	attest AttestFunc,
	wrap WrapFunc,
	ciphertext []byte,
	authorize hosted.Authorize,
) error {
	if err := authorize(ctx); err != nil {
		return err
	}

	var attestNonce [32]byte
	if _, err := rand.Read(attestNonce[:]); err != nil {
		return fmt.Errorf("mailbox: generate attest nonce: %w", err)
	}
	attestResp, err := exchangeJSON(ctx, exchange, confidential.OpAttest, attestReq{
		V:     ProtocolVersion,
		Op:    confidential.OpAttest,
		Nonce: base64.StdEncoding.EncodeToString(attestNonce[:]),
	})
	if err != nil {
		return err
	}
	document, err := decodeStrictB64Field(attestResp, "document", confidential.MaxDocumentBytes)
	if err != nil {
		return err
	}
	publicKey, err := decodeStrictB64Field(attestResp, "public_key", confidential.MaxPublicKeyBytes)
	if err != nil {
		return err
	}
	if err := confidential.ValidateRSAPublicKeySPKI(publicKey); err != nil {
		return fmt.Errorf("%w: recipient public key invalid", ErrAuthentication)
	}
	recipientHash := sha256.Sum256(publicKey)

	if err := attest(ctx, attestNonce[:], document, publicKey); err != nil {
		return err
	}
	if err := authorize(ctx); err != nil {
		return err
	}

	var sessionSecret [32]byte
	if _, err := rand.Read(sessionSecret[:]); err != nil {
		return fmt.Errorf("mailbox: generate session secret: %w", err)
	}
	defer confidential.ZeroBytes(sessionSecret[:])

	challengeEnv, err := wrap(ctx, document, sessionSecret[:])
	if err != nil {
		return err
	}
	if len(challengeEnv) == 0 || len(challengeEnv) > confidential.MaxEnvelopeBytes {
		return fmt.Errorf("%w: wrap(document, challenge) returned invalid envelope", ErrProtocol)
	}
	if err := authorize(ctx); err != nil {
		return err
	}

	challengeEnvHash := sha256.Sum256(challengeEnv)
	challengeTranscript := confidential.ChallengeTranscript(confidential.ChallengeParams{
		SessionBinding:        s.binding,
		RecipientKeyHash:      recipientHash,
		ChallengeEnvelopeHash: challengeEnvHash,
		AttestNonce:           attestNonce,
	})
	challengeTransHash := sha256.Sum256(challengeTranscript)
	challengeSig := ed25519.Sign(s.signingKey, challengeTranscript)

	keys, err := confidential.DeriveSessionKeys(sessionSecret, challengeTransHash)
	if err != nil {
		return fmt.Errorf("%w: derive session keys failed", ErrProtocol)
	}
	var committed bool
	defer func() {
		if !committed {
			keys.Zero()
		}
	}()

	challengeResp, err := exchangeJSON(ctx, exchange, confidential.OpChallenge, challengeReq{
		V:          ProtocolVersion,
		Op:         confidential.OpChallenge,
		Run:        s.binding.Run,
		Vault:      s.binding.Vault,
		Revision:   s.binding.Revision,
		Lease:      s.binding.Lease,
		Generation: s.binding.Generation,
		SessionID:  s.binding.SessionID,
		Envelope:   base64.StdEncoding.EncodeToString(challengeEnv),
		Signature:  base64.StdEncoding.EncodeToString(challengeSig),
	})
	if err != nil {
		return err
	}
	gotProof, err := decodeExactB64Field(challengeResp, "proof", 32)
	if err != nil {
		return err
	}
	guestChallengeSlice, err := decodeExactB64Field(challengeResp, "guest_challenge", 32)
	if err != nil {
		return err
	}
	var guestChallenge [32]byte
	copy(guestChallenge[:], guestChallengeSlice)
	wantProof := confidential.ComputeProof(keys.ProofKey, challengeTransHash, guestChallenge)
	if subtle.ConstantTimeCompare(gotProof, wantProof[:]) != 1 {
		return fmt.Errorf("%w: guest failed challenge proof of possession", ErrAuthentication)
	}
	if err := authorize(ctx); err != nil {
		return err
	}

	vaultEnv, err := wrap(ctx, document, nil)
	if err != nil {
		return err
	}
	defer confidential.ZeroBytes(vaultEnv)
	if len(vaultEnv) == 0 || len(vaultEnv) > confidential.MaxEnvelopeBytes {
		return fmt.Errorf("%w: wrap(document, nil) returned invalid envelope", ErrProtocol)
	}
	if err := authorize(ctx); err != nil {
		return err
	}

	vaultEnvHash := sha256.Sum256(vaultEnv)
	ctHash := sha256.Sum256(ciphertext)
	ctLen := uint64(len(ciphertext))
	openTranscript := confidential.OpenTranscript(confidential.OpenParams{
		SessionBinding:        s.binding,
		RecipientKeyHash:      recipientHash,
		ChallengeEnvelopeHash: challengeEnvHash,
		VaultKeyEnvelopeHash:  vaultEnvHash,
		CiphertextHash:        ctHash,
		CiphertextLen:         ctLen,
		GuestChallenge:        guestChallenge,
	})
	openSig := ed25519.Sign(s.signingKey, openTranscript)

	chunks := SnapshotChunks(ciphertext, s.chunkSize)
	resp, err := exchangeJSON(ctx, exchange, confidential.OpOpen, openReq{
		V:                ProtocolVersion,
		Op:               confidential.OpOpen,
		Lease:            s.binding.Lease,
		SessionID:        s.binding.SessionID,
		Envelope:         base64.StdEncoding.EncodeToString(vaultEnv),
		CiphertextLen:    ctLen,
		CiphertextSHA256: hex.EncodeToString(ctHash[:]),
		Chunk:            base64.StdEncoding.EncodeToString(chunks[0]),
		Signature:        base64.StdEncoding.EncodeToString(openSig),
	})
	if err != nil {
		return err
	}

	offset := uint64(len(chunks[0]))
	for _, chunk := range chunks[1:] {
		doneVal, hasDone := decodeFieldBool(resp, "done")
		if !hasDone || doneVal {
			return fmt.Errorf("%w: guest reported premature open completion", ErrStaleReply)
		}
		received, ok := decodeFieldExactUint64(resp, "received")
		if !ok || received != offset {
			return fmt.Errorf("%w: guest reported mismatched chunk offset", ErrStaleReply)
		}
		resp, err = exchangeJSON(ctx, exchange, confidential.OpOpenChunk, openChunkReq{
			V:         ProtocolVersion,
			Op:        confidential.OpOpenChunk,
			Lease:     s.binding.Lease,
			SessionID: s.binding.SessionID,
			Offset:    offset,
			Chunk:     base64.StdEncoding.EncodeToString(chunk),
		})
		if err != nil {
			return err
		}
		offset += uint64(len(chunk))
	}

	doneVal, hasDone := decodeFieldBool(resp, "done")
	if !hasDone || !doneVal {
		return fmt.Errorf("%w: guest did not finalize open after full ciphertext", ErrStaleReply)
	}
	ackNonceSlice, err := decodeExactB64Field(resp, "nonce", 12)
	if err != nil {
		return err
	}
	ackCT, err := decodeStrictB64Field(resp, "ciphertext", 64<<10)
	if err != nil {
		return err
	}
	var ackNonce [12]byte
	copy(ackNonce[:], ackNonceSlice)
	ackPlain, err := confidential.OpenAESGCM(keys.G2CKey, ackNonce, ackCT, confidential.OpenAckAAD(s.binding, ctHash))
	if err != nil {
		return fmt.Errorf("%w: open acknowledgment failed authentication", ErrStaleReply)
	}
	defer confidential.ZeroBytes(ackPlain)

	ackFields, err := decodeJSONObjectMap(ackPlain)
	if err != nil {
		return err
	}
	nextChalSlice, err := decodeExactB64Field(ackFields, "next_challenge", 32)
	if err != nil {
		return err
	}
	rss, hasRSS, err := decodeOptionalPositiveInt64(ackFields, "peak_rss_kib")
	if err != nil {
		return err
	}
	openMS, hasOpenMS, err := decodeOptionalNonNegFloat64(ackFields, "open_ms")
	if err != nil {
		return err
	}

	if err := authorize(ctx); err != nil {
		return err
	}

	if hasRSS {
		s.peakRSSKiB = rss
	}
	if hasOpenMS {
		s.openMS = openMS
		s.hasOpenMS = true
	}
	confidential.ZeroBytes(keys.ProofKey[:])
	s.recipientKeyHash = recipientHash
	s.hasRecipientHash = true
	s.keys = keys
	copy(s.guestChallenge[:], nextChalSlice)
	s.hasChallenge = true
	committed = true
	return nil
}
