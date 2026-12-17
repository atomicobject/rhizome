package confidential

import (
	"context"
	"crypto/ed25519"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
)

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
