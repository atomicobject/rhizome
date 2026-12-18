package confidential

import (
	"context"
	"crypto/ecdh"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/snapshot"
)

func (g *PooledGuest) handleE2ERequest(
	sessionCtx context.Context,
	sessionCancel context.CancelFunc,
	raw []byte,
	writer *pooledFrameWriter,
	sem chan struct{},
	wg *sync.WaitGroup,
) error {
	var req pooledE2ERequest
	if err := decodeStrictJSON(raw, &req); err != nil {
		_ = sendFatalError(writer, readerwire.OpE2ERequest, 0, readerwire.CodeInvalidRequest)
		return readerwire.ErrMalformedFrame
	}

	g.mu.Lock()
	if g.state != pooledStateReady || g.reader == nil {
		g.mu.Unlock()
		_ = sendFatalError(writer, readerwire.OpE2ERequest, req.Seq, readerwire.CodeInvalidState)
		return readerwire.ErrAuthFailed
	}
	if req.Lease != g.binding.Lease || req.SessionID != g.binding.SessionID {
		g.mu.Unlock()
		_ = sendFatalError(writer, readerwire.OpE2ERequest, req.Seq, readerwire.CodeUnauthorized)
		return readerwire.ErrAuthFailed
	}
	binding := g.binding
	if len(g.policySigner) == 0 {
		g.mu.Unlock()
		return writeE2ERequestError(writer, binding, req.E2ESessionID, req.Seq, readerwire.CodeUnauthorized)
	}
	bundleDigest := g.bundleDigest

	if readerwire.ValidateToken(req.E2ESessionID) != nil || req.Seq == 0 || req.Seq > maxValidSeq {
		g.mu.Unlock()
		return writeE2ERequestError(writer, binding, req.E2ESessionID, req.Seq, readerwire.CodeInvalidRequest)
	}
	ct, err := readerwire.DecodeBase64Strict(req.Ciphertext, 64<<10)
	if err != nil {
		g.mu.Unlock()
		return writeE2ERequestError(writer, binding, req.E2ESessionID, req.Seq, readerwire.CodeInvalidRequest)
	}

	sess := g.e2eSessions[req.E2ESessionID]
	if sess == nil {
		g.mu.Unlock()
		return writeE2ERequestError(writer, binding, req.E2ESessionID, req.Seq, readerwire.CodeUnauthorized)
	}
	if !sess.replay.canAccept(req.Seq) {
		g.mu.Unlock()
		return writeE2ERequestError(writer, binding, req.E2ESessionID, req.Seq, readerwire.CodeReplay)
	}

	reqNonce := readerwire.DeriveE2ENonce(sess.keys.B2GIV, readerwire.DirE2EB2G, req.Seq)
	reqAAD := readerwire.E2ERequestAAD(
		binding.Vault,
		binding.Revision,
		binding.Lease,
		binding.Generation,
		req.E2ESessionID,
		bundleDigest,
		req.Seq,
	)
	plain, err := readerwire.OpenAESGCM(sess.keys.B2GKey, reqNonce, ct, reqAAD)
	if err != nil {
		g.mu.Unlock()
		return writeE2ERequestError(writer, binding, req.E2ESessionID, req.Seq, readerwire.CodeUnauthorized)
	}
	defer readerwire.ZeroBytes(plain)

	var inner pooledE2EInnerRequest
	if err := decodeStrictJSON(plain, &inner); err != nil {
		g.mu.Unlock()
		return writeE2ERequestError(writer, binding, req.E2ESessionID, req.Seq, readerwire.CodeInvalidRequest)
	}

	permitParams, err := readerwire.VerifyE2EPermit(g.policySigner, inner.Permit)
	if err != nil {
		g.mu.Unlock()
		code := readerwire.CodeUnauthorized
		if errors.Is(err, readerwire.ErrInvalidInput) {
			code = readerwire.CodeInvalidRequest
		}
		return writeE2ERequestError(writer, binding, req.E2ESessionID, req.Seq, code)
	}
	if permitParams.Vault != binding.Vault ||
		permitParams.Revision != binding.Revision ||
		permitParams.Lease != binding.Lease ||
		permitParams.Generation != binding.Generation ||
		permitParams.E2ESessionID != req.E2ESessionID ||
		permitParams.Seq != req.Seq {
		g.mu.Unlock()
		return writeE2ERequestError(writer, binding, req.E2ESessionID, req.Seq, readerwire.CodeUnauthorized)
	}
	if err := readerwire.ValidateOperationValue(permitParams.Operation, inner.Value); err != nil {
		g.mu.Unlock()
		return writeE2ERequestError(writer, binding, req.E2ESessionID, req.Seq, readerwire.CodeInvalidRequest)
	}
	wantDigest := readerwire.E2ERequestDigest(permitParams.Operation, inner.Value, permitParams.RequestNonce)
	if subtle.ConstantTimeCompare(permitParams.RequestDigest[:], wantDigest[:]) != 1 {
		g.mu.Unlock()
		return writeE2ERequestError(writer, binding, req.E2ESessionID, req.Seq, readerwire.CodeUnauthorized)
	}
	if inner.SealResponse && g.deliveryGatePubKey == nil {
		g.mu.Unlock()
		return writeE2ERequestError(writer, binding, req.E2ESessionID, req.Seq, readerwire.CodeUnauthorized)
	}
	if !inner.SealResponse && g.deliveryGatePubKey != nil {
		g.mu.Unlock()
		return writeE2ERequestError(writer, binding, req.E2ESessionID, req.Seq, readerwire.CodeUnauthorized)
	}
	if !sess.replay.mark(req.Seq) {
		g.mu.Unlock()
		return writeE2ERequestError(writer, binding, req.E2ESessionID, req.Seq, readerwire.CodeReplay)
	}

	nowMS := g.now().UnixMilli()
	g2bKey := sess.keys.G2BKey
	g2bIV := sess.keys.G2BIV
	deliveryGatePub := g.deliveryGatePubKey
	reader := g.reader
	onBeforeExec := g.onBeforeExec
	g.mu.Unlock()

	if nowMS > permitParams.ExpiresAtMS {
		defer readerwire.ZeroBytes(g2bKey[:])
		defer readerwire.ZeroBytes(g2bIV[:])
		return writeEncryptedE2EReply(
			writer, binding, bundleDigest, req.E2ESessionID, g2bKey, g2bIV,
			deliveryGatePub, req.Seq, wantDigest, permitParams.RequestNonce, inner.SealResponse,
			pooledInnerErrorReply{OK: false, Code: readerwire.CodeGrantExpired},
		)
	}

	select {
	case sem <- struct{}{}:
	default:
		defer readerwire.ZeroBytes(g2bKey[:])
		defer readerwire.ZeroBytes(g2bIV[:])
		return writeEncryptedE2EReply(
			writer, binding, bundleDigest, req.E2ESessionID, g2bKey, g2bIV,
			deliveryGatePub, req.Seq, wantDigest, permitParams.RequestNonce, inner.SealResponse,
			pooledInnerErrorReply{OK: false, Code: readerwire.CodeBusy},
		)
	}

	remaining := time.Duration(permitParams.ExpiresAtMS-nowMS) * time.Millisecond
	if remaining > readerwire.MaxGrantTTL {
		remaining = readerwire.MaxGrantTTL
	}
	reqCtx, reqCancel := context.WithTimeout(sessionCtx, remaining)

	op := permitParams.Operation
	val := inner.Value
	seq := req.Seq
	e2eSessID := req.E2ESessionID
	reqNoncePermit := permitParams.RequestNonce
	sealResp := inner.SealResponse

	wg.Add(1)
	go func() {
		defer wg.Done()
		defer func() { <-sem }()
		defer reqCancel()
		defer readerwire.ZeroBytes(g2bKey[:])
		defer readerwire.ZeroBytes(g2bIV[:])

		if onBeforeExec != nil {
			onBeforeExec(reqCtx, seq, op, val)
		}

		var replyPayload any
		start := time.Now()
		if err := reqCtx.Err(); err != nil {
			if sessionCtx.Err() != nil {
				return
			}
			replyPayload = pooledInnerErrorReply{
				OK:      false,
				Code:    readerwire.CodeGrantExpired,
				QueryMS: float64(time.Since(start).Microseconds()) / 1000.0,
			}
		} else {
			switch op {
			case readerwire.ActionSearch:
				ids, err := reader.Search(reqCtx, val)
				queryMS := float64(time.Since(start).Microseconds()) / 1000.0
				if err != nil {
					if sessionCtx.Err() != nil {
						return
					}
					if reqCtx.Err() != nil {
						replyPayload = pooledInnerErrorReply{
							OK:      false,
							Code:    readerwire.CodeGrantExpired,
							QueryMS: queryMS,
						}
					} else {
						code := readerwire.CodeSnapshotError
						if errors.Is(err, snapshot.ErrInvalidQuery) {
							code = readerwire.CodeInvalidQuery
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
					Code: readerwire.CodeInvalidRequest,
				}
			}
		}

		if err := writeEncryptedE2EReply(
			writer, binding, bundleDigest, e2eSessID, g2bKey, g2bIV,
			deliveryGatePub, seq, wantDigest, reqNoncePermit, sealResp, replyPayload,
		); err != nil {
			sessionCancel()
		}
	}()

	return nil
}

func writeEncryptedE2EReply(
	writer *pooledFrameWriter,
	binding readerwire.SessionBinding,
	bundleDigest string,
	e2eSessionID string,
	g2bKey [32]byte,
	g2bIV [12]byte,
	deliveryGatePub *ecdh.PublicKey,
	seq uint64,
	reqDigest [32]byte,
	reqNonce [readerwire.E2ERequestNonceSize]byte,
	sealResponse bool,
	payload any,
) error {
	replyPlain, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	defer readerwire.ZeroBytes(replyPlain)

	respAAD := readerwire.E2EResponseAAD(
		binding.Vault,
		binding.Revision,
		binding.Lease,
		binding.Generation,
		e2eSessionID,
		bundleDigest,
		seq,
		reqDigest,
		reqNonce,
	)

	var (
		sealed     []byte
		wrappedKey []byte
	)
	if sealResponse || deliveryGatePub != nil {
		if deliveryGatePub == nil {
			return fmt.Errorf("%w: delivery gate public key required for sealed response", readerwire.ErrAuthFailed)
		}
		keyAAD := readerwire.E2EResponseKeyAAD(
			binding.Vault,
			binding.Revision,
			binding.Lease,
			binding.Generation,
			e2eSessionID,
			bundleDigest,
			seq,
			reqDigest,
			reqNonce,
		)
		var browserWrappedKey []byte
		sealed, browserWrappedKey, err = readerwire.SealE2EResponseWithWrappedKey(g2bKey, g2bIV, seq, respAAD, keyAAD, replyPlain)
		if err != nil {
			return err
		}
		defer readerwire.ZeroBytes(browserWrappedKey)
		wrappedKey, err = readerwire.SealForDeliveryGate(deliveryGatePub, keyAAD, browserWrappedKey)
	} else {
		sealed, err = readerwire.SealE2EResponse(g2bKey, g2bIV, seq, respAAD, replyPlain)
	}
	if err != nil {
		return err
	}

	resp := pooledE2EResponse{
		Version:      readerwire.PooledProtocolVersion,
		Op:           readerwire.OpE2ERequest,
		OK:           true,
		Lease:        binding.Lease,
		SessionID:    binding.SessionID,
		E2ESessionID: e2eSessionID,
		Seq:          seq,
		Ciphertext:   base64.StdEncoding.EncodeToString(sealed),
	}
	if len(wrappedKey) > 0 {
		resp.WrappedKey = base64.StdEncoding.EncodeToString(wrappedKey)
	}
	frame, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	return writer.writeFrame(frame)
}

func writeE2ERequestError(writer *pooledFrameWriter, binding readerwire.SessionBinding, e2eSessionID string, seq uint64, code string) error {
	frame, err := json.Marshal(pooledE2EResponse{
		Version:      readerwire.PooledProtocolVersion,
		Op:           readerwire.OpE2ERequest,
		OK:           false,
		Lease:        binding.Lease,
		SessionID:    binding.SessionID,
		E2ESessionID: e2eSessionID,
		Seq:          seq,
		Code:         code,
	})
	if err != nil {
		return err
	}
	return writer.writeFrame(frame)
}
