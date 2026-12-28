package confidential

import (
	"context"
	"crypto/ed25519"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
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
		_ = sendFatalError(writer, readerwire.OpRequest, 0, readerwire.CodeInvalidRequest)
		return readerwire.ErrMalformedFrame
	}
	ct, err := readerwire.DecodeBase64Strict(req.Ciphertext, 64<<10)
	if err != nil {
		_ = sendFatalError(writer, readerwire.OpRequest, req.Seq, readerwire.CodeInvalidRequest)
		return readerwire.ErrInvalidInput
	}

	g.mu.Lock()
	if g.state != pooledStateReady || g.reader == nil {
		g.mu.Unlock()
		_ = sendFatalError(writer, readerwire.OpRequest, req.Seq, readerwire.CodeInvalidState)
		return readerwire.ErrAuthFailed
	}
	if req.Lease != g.binding.Lease || req.SessionID != g.binding.SessionID {
		g.mu.Unlock()
		_ = sendFatalError(writer, readerwire.OpRequest, req.Seq, readerwire.CodeUnauthorized)
		return readerwire.ErrAuthFailed
	}
	if !g.replay.canAccept(req.Seq) {
		g.mu.Unlock()
		_ = sendFatalError(writer, readerwire.OpRequest, req.Seq, readerwire.CodeReplay)
		return readerwire.ErrAuthFailed
	}

	reqNonceAEAD := readerwire.DeriveDirectionalNonceV2(g.keys.C2GIV, dirC2GReq, req.Seq)
	reqAAD := readerwire.RequestAADV2(g.binding, req.Seq)
	plain, err := readerwire.OpenAESGCM(g.keys.C2GKey, reqNonceAEAD, ct, reqAAD)
	if err != nil {
		g.mu.Unlock()
		_ = sendFatalError(writer, readerwire.OpRequest, req.Seq, readerwire.CodeUnauthorized)
		return readerwire.ErrAuthFailed
	}
	defer readerwire.ZeroBytes(plain)

	var inner pooledInnerRequestPlaintext
	if err := decodeStrictJSON(plain, &inner); err != nil {
		g.mu.Unlock()
		_ = sendFatalError(writer, readerwire.OpRequest, req.Seq, readerwire.CodeInvalidRequest)
		return readerwire.ErrMalformedFrame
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
		_ = sendFatalError(writer, readerwire.OpRequest, req.Seq, readerwire.CodeUnauthorized)
		return readerwire.ErrAuthFailed
	}
	var modelDigest [32]byte
	if grant.Operation == readerwire.ActionModelTurn {
		modelDigest, err = readerwire.DecodeHex32(inner.Value)
	} else {
		err = readerwire.ValidateOperationValue(grant.Operation, inner.Value)
	}
	if readerwire.ValidateToken(grant.Subject) != nil || err != nil {
		g.mu.Unlock()
		_ = sendFatalError(writer, readerwire.OpRequest, req.Seq, readerwire.CodeInvalidRequest)
		return readerwire.ErrInvalidInput
	}

	grantDigest, err := readerwire.DecodeHex32(grant.RequestDigest)
	if err != nil {
		g.mu.Unlock()
		_ = sendFatalError(writer, readerwire.OpRequest, req.Seq, readerwire.CodeInvalidRequest)
		return readerwire.ErrInvalidInput
	}
	wantDigest := readerwire.RequestDigestV2(grant.Operation, inner.Value)
	if subtle.ConstantTimeCompare(grantDigest[:], wantDigest[:]) != 1 {
		g.mu.Unlock()
		_ = sendFatalError(writer, readerwire.OpRequest, req.Seq, readerwire.CodeUnauthorized)
		return readerwire.ErrAuthFailed
	}

	grantSessionNonceSlice, err := readerwire.DecodeBase64Exact(grant.SessionNonce, 32)
	if err != nil {
		g.mu.Unlock()
		_ = sendFatalError(writer, readerwire.OpRequest, req.Seq, readerwire.CodeInvalidRequest)
		return readerwire.ErrInvalidInput
	}
	var grantSessionNonce [32]byte
	copy(grantSessionNonce[:], grantSessionNonceSlice)
	if subtle.ConstantTimeCompare(grantSessionNonce[:], g.sessionNonce[:]) != 1 {
		g.mu.Unlock()
		_ = sendFatalError(writer, readerwire.OpRequest, req.Seq, readerwire.CodeReplay)
		return readerwire.ErrAuthFailed
	}

	reqNonceSlice, err := readerwire.DecodeBase64Exact(grant.RequestNonce, 16)
	if err != nil {
		g.mu.Unlock()
		_ = sendFatalError(writer, readerwire.OpRequest, req.Seq, readerwire.CodeInvalidRequest)
		return readerwire.ErrInvalidInput
	}
	var reqNonce [16]byte
	copy(reqNonce[:], reqNonceSlice)

	sigBytes, err := readerwire.DecodeBase64Exact(grant.Signature, ed25519.SignatureSize)
	if err != nil {
		g.mu.Unlock()
		_ = sendFatalError(writer, readerwire.OpRequest, req.Seq, readerwire.CodeUnauthorized)
		return readerwire.ErrAuthFailed
	}

	if grant.IssuedAtMS <= 0 || grant.ExpiresAtMS <= grant.IssuedAtMS ||
		grant.ExpiresAtMS-grant.IssuedAtMS > readerwire.MaxGrantTTL.Milliseconds() {
		g.mu.Unlock()
		_ = sendFatalError(writer, readerwire.OpRequest, req.Seq, readerwire.CodeUnauthorized)
		return readerwire.ErrAuthFailed
	}

	grantTranscript := readerwire.GrantTranscriptV2(readerwire.GrantParamsV2{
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
		_ = sendFatalError(writer, readerwire.OpRequest, req.Seq, readerwire.CodeUnauthorized)
		return readerwire.ErrAuthFailed
	}
	// When a separate PolicySigner is configured for browser-to-VM E2E mode,
	// refuse issuer-signed plaintext vault reads/searches while still permitting
	// attested ActionModelTurn digest signing (which exposes no vault content).
	if len(g.policySigner) > 0 && grant.Operation != readerwire.ActionModelTurn {
		g.mu.Unlock()
		_ = sendFatalError(writer, readerwire.OpRequest, req.Seq, readerwire.CodeUnauthorized)
		return readerwire.ErrAuthFailed
	}

	if !g.replay.mark(grant.Seq) {
		g.mu.Unlock()
		_ = sendFatalError(writer, readerwire.OpRequest, req.Seq, readerwire.CodeReplay)
		return readerwire.ErrAuthFailed
	}

	nowMS := g.now().UnixMilli()
	binding := g.binding
	g2cKey := g.keys.G2CKey
	g2cIV := g.keys.G2CIV
	reader := g.reader
	onBeforeExec := g.onBeforeExec
	g.mu.Unlock()

	if nowMS > grant.ExpiresAtMS {
		defer readerwire.ZeroBytes(g2cKey[:])
		defer readerwire.ZeroBytes(g2cIV[:])
		return writeEncryptedReply(writer, binding, g2cKey, g2cIV, grant.Seq, wantDigest, reqNonce, pooledInnerErrorReply{
			OK:   false,
			Code: readerwire.CodeGrantExpired,
		})
	}

	select {
	case sem <- struct{}{}:
	default:
		defer readerwire.ZeroBytes(g2cKey[:])
		defer readerwire.ZeroBytes(g2cIV[:])
		return writeEncryptedReply(writer, binding, g2cKey, g2cIV, grant.Seq, wantDigest, reqNonce, pooledInnerErrorReply{
			OK:   false,
			Code: readerwire.CodeBusy,
		})
	}

	remaining := time.Duration(grant.ExpiresAtMS-nowMS) * time.Millisecond
	if remaining > readerwire.MaxGrantTTL {
		remaining = readerwire.MaxGrantTTL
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
		defer readerwire.ZeroBytes(g2cKey[:])
		defer readerwire.ZeroBytes(g2cIV[:])

		if onBeforeExec != nil {
			onBeforeExec(reqCtx, seq, op, val)
		}

		var replyPayload any
		start := time.Now()
		if op == readerwire.ActionModelTurn && reqCtx.Err() == nil {
			g.mu.Lock()
			if g.state != pooledStateReady || reqCtx.Err() != nil || g.now().UnixMilli() >= grant.ExpiresAtMS {
				replyPayload = contextErrorReply(flight, time.Since(start))
			} else {
				signature := ed25519.Sign(g.modelSigner, readerwire.ModelTurnTranscript(modelDigest))
				replyPayload = pooledInnerModelReply{
					OK:        true,
					Revision:  binding.Revision,
					Signature: base64.StdEncoding.EncodeToString(signature),
				}
			}
			g.mu.Unlock()
		} else {
			var sendReply bool
			if replyPayload, sendReply = executeRequest(sessionCtx, reqCtx, flight, reader, binding.Revision, op, val, start); !sendReply {
				return
			}
		}

		if err := writeEncryptedReply(writer, binding, g2cKey, g2cIV, seq, wantDigest, reqNonce, replyPayload); err != nil {
			sessionCancel()
		}
	}()

	return nil
}

func executeRequest(
	sessionCtx, reqCtx context.Context,
	flight *inFlightRequest,
	reader *snapshot.Reader,
	revision, op, val string,
	start time.Time,
) (payload any, sendReply bool) {
	if reqCtx.Err() != nil {
		if sessionCtx.Err() != nil {
			return nil, false
		}
		return contextErrorReply(flight, time.Since(start)), true
	}
	switch op {
	case readerwire.ActionSearch:
		ids, err := reader.Search(reqCtx, val)
		readerElapsed := time.Since(start)
		queryMS := float64(readerElapsed.Microseconds()) / 1000.0
		if err != nil {
			if sessionCtx.Err() != nil {
				return nil, false
			}
			if reqCtx.Err() != nil {
				if flight == nil {
					return contextErrorReply(nil, readerElapsed), true
				}
				return contextErrorReply(flight, time.Since(start)), true
			}
			code := readerwire.CodeSnapshotError
			if errors.Is(err, snapshot.ErrInvalidQuery) {
				code = readerwire.CodeInvalidQuery
			}
			return pooledInnerErrorReply{OK: false, Code: code, QueryMS: queryMS}, true
		}
		if ids == nil {
			ids = []string{}
		}
		return pooledInnerSearchReply{OK: true, Revision: revision, IDs: ids, QueryMS: queryMS}, true
	case readerwire.ActionRead, readerwire.ActionBrowse:
		var body []byte
		var err error
		if op == readerwire.ActionBrowse {
			offset, _ := strconv.Atoi(val)
			var page readerwire.BrowsePage
			page, err = reader.Browse(reqCtx, offset)
			if err == nil {
				body, err = json.Marshal(page)
			}
		} else {
			body, err = reader.Note(val)
		}
		queryMS := float64(time.Since(start).Microseconds()) / 1000.0
		if err != nil {
			code := readerwire.CodeSnapshotError
			if errors.Is(err, snapshot.ErrNoteNotFound) {
				code = readerwire.CodeStaleHandle
			}
			return pooledInnerErrorReply{OK: false, Code: code, QueryMS: queryMS}, true
		}
		return pooledInnerReadReply{
			OK:       true,
			Revision: revision,
			Body:     base64.StdEncoding.EncodeToString(body),
			QueryMS:  queryMS,
		}, true
	default:
		return pooledInnerErrorReply{OK: false, Code: readerwire.CodeInvalidRequest}, true
	}
}

func (g *PooledGuest) handleCancel(raw []byte, writer *pooledFrameWriter) error {
	var req pooledCancelRequest
	if err := decodeStrictJSON(raw, &req); err != nil {
		_ = sendFatalError(writer, readerwire.OpCancel, 0, readerwire.CodeInvalidRequest)
		return readerwire.ErrMalformedFrame
	}
	ct, err := readerwire.DecodeBase64Strict(req.Ciphertext, 4096)
	if err != nil {
		_ = sendFatalError(writer, readerwire.OpCancel, 0, readerwire.CodeInvalidRequest)
		return readerwire.ErrInvalidInput
	}

	g.mu.Lock()
	if g.state != pooledStateReady {
		g.mu.Unlock()
		_ = sendFatalError(writer, readerwire.OpCancel, 0, readerwire.CodeInvalidState)
		return readerwire.ErrAuthFailed
	}
	if req.Lease != g.binding.Lease || req.SessionID != g.binding.SessionID {
		g.mu.Unlock()
		_ = sendFatalError(writer, readerwire.OpCancel, 0, readerwire.CodeUnauthorized)
		return readerwire.ErrAuthFailed
	}
	if req.CancelSeq == 0 || req.CancelSeq > maxValidSeq || req.CancelSeq <= g.lastCancelSeq {
		g.mu.Unlock()
		_ = sendFatalError(writer, readerwire.OpCancel, 0, readerwire.CodeReplay)
		return readerwire.ErrAuthFailed
	}

	cancelNonce := readerwire.DeriveDirectionalNonceV2(g.keys.C2GIV, dirC2GCancel, req.CancelSeq)
	cancelAAD := readerwire.CancelAADV2(g.binding, req.CancelSeq)
	plain, err := readerwire.OpenAESGCM(g.keys.C2GKey, cancelNonce, ct, cancelAAD)
	if err != nil {
		g.mu.Unlock()
		_ = sendFatalError(writer, readerwire.OpCancel, 0, readerwire.CodeUnauthorized)
		return readerwire.ErrAuthFailed
	}
	defer readerwire.ZeroBytes(plain)

	var inner pooledCancelPlaintext
	if err := decodeStrictJSON(plain, &inner); err != nil || inner.TargetSeq == 0 || inner.TargetSeq > maxValidSeq {
		g.mu.Unlock()
		_ = sendFatalError(writer, readerwire.OpCancel, 0, readerwire.CodeInvalidRequest)
		return readerwire.ErrMalformedFrame
	}
	g.lastCancelSeq = req.CancelSeq
	g.mu.Unlock()

	g.cancelInFlight(inner.TargetSeq)
	return nil
}

func contextErrorReply(flight *inFlightRequest, elapsed time.Duration) pooledInnerErrorReply {
	code := readerwire.CodeGrantExpired
	if flight != nil && flight.cancelledByClient.Load() {
		code = readerwire.CodeCancelled
	}
	return pooledInnerErrorReply{
		OK:      false,
		Code:    code,
		QueryMS: float64(elapsed.Microseconds()) / 1000.0,
	}
}

func writeEncryptedReply(
	writer *pooledFrameWriter,
	binding readerwire.SessionBinding,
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
	defer readerwire.ZeroBytes(replyPlain)

	respNonce := readerwire.DeriveDirectionalNonceV2(g2cIV, dirG2CReply, seq)
	respAAD := readerwire.ResponseAADV2(binding, seq, reqDigest, reqNonce)
	sealed, err := readerwire.SealAESGCM(g2cKey, respNonce, replyPlain, respAAD)
	if err != nil {
		return err
	}

	frame, err := json.Marshal(pooledEncryptedResponse{
		Version:    readerwire.PooledProtocolVersion,
		Op:         readerwire.OpRequest,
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
		Version: readerwire.PooledProtocolVersion,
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
