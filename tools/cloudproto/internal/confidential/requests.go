package confidential

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
	"time"
)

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
