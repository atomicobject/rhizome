package readerclient

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/confidential"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func (c *Client) Request(ctx context.Context, subject, operation, value string, check hosted.Authorize) (hosted.Reply, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if check == nil {
		return hosted.Reply{}, fmt.Errorf("%w: authorize callback is required", ErrInvalidInput)
	}
	if confidential.ValidateToken(subject) != nil {
		return hosted.Reply{}, fmt.Errorf("%w: invalid subject", ErrInvalidInput)
	}
	if confidential.ValidateOperationValue(operation, value) != nil {
		return hosted.Reply{}, fmt.Errorf("%w: invalid operation or value", ErrInvalidInput)
	}
	if err := ctx.Err(); err != nil {
		return hosted.Reply{}, mapContextErr(err, "request cancelled before dispatch")
	}

	c.mu.Lock()
	if c.state != stateReady {
		err := c.notReadyErrLocked("pooled guest session is not ready")
		c.mu.Unlock()
		return hosted.Reply{}, err
	}
	grantTTL := c.grantTTL
	c.mu.Unlock()

	reqCtx, reqCancel := context.WithTimeout(ctx, grantTTL)
	defer reqCancel()

	slotAcquired := false
	defer func() {
		if slotAcquired {
			<-c.slots
		}
	}()

	select {
	case <-c.closedCh:
		return hosted.Reply{}, disconnectedErr(stateErr("pooled guest session is not ready"))
	default:
	}
	select {
	case c.slots <- struct{}{}:
		slotAcquired = true
	case <-c.closedCh:
		return hosted.Reply{}, disconnectedErr(stateErr("pooled guest session is not ready"))
	case <-reqCtx.Done():
		return hosted.Reply{}, mapContextErr(reqCtx.Err(), "request deadline exceeded while queued")
	}

	if err := check(reqCtx); err != nil {
		return hosted.Reply{}, err
	}

	var (
		seq          uint64
		reqNonce     [16]byte
		reqDigest    = confidential.RequestDigestV2(operation, value)
		binding      confidential.SessionBinding
		c2gKey       [32]byte
		c2gIV        [12]byte
		sessionNonce [32]byte
		localSigner  [ed25519.PrivateKeySize]byte
		issuedAtMS   int64
		expiresAtMS  int64
		pending      *pendingRequest
	)
	defer confidential.ZeroBytes(c2gKey[:])
	defer confidential.ZeroBytes(c2gIV[:])
	defer confidential.ZeroBytes(sessionNonce[:])
	defer confidential.ZeroBytes(localSigner[:])

	if _, err := rand.Read(reqNonce[:]); err != nil {
		return hosted.Reply{}, fmt.Errorf("%w: generate request nonce: %v", ErrProtocol, err)
	}

	c.mu.Lock()
	if c.state != stateReady {
		err := c.notReadyErrLocked("pooled guest session is not ready")
		c.mu.Unlock()
		return hosted.Reply{}, err
	}
	if err := reqCtx.Err(); err != nil {
		c.mu.Unlock()
		return hosted.Reply{}, mapContextErr(err, "request expired during authorization")
	}
	nowMS := c.clock().UnixMilli()
	effectiveTTL := grantTTL
	if dl, ok := reqCtx.Deadline(); ok {
		if rem := time.Until(dl); rem < effectiveTTL {
			effectiveTTL = rem
		}
	}
	ttlMS := effectiveTTL.Milliseconds()
	if ttlMS == 0 && effectiveTTL > 0 {
		ttlMS = 1
	}
	if nowMS <= 0 || ttlMS <= 0 || ttlMS > confidential.MaxGrantTTL.Milliseconds() {
		c.mu.Unlock()
		return hosted.Reply{}, mapContextErr(context.DeadlineExceeded, "invalid grant deadline window")
	}
	issuedAtMS = nowMS
	expiresAtMS = nowMS + ttlMS

	if c.seq >= maxValidSeq {
		c.mu.Unlock()
		return hosted.Reply{}, stateErr("sequence space exhausted")
	}
	c.seq++
	seq = c.seq
	binding = c.binding
	c2gKey = c.keys.C2GKey
	c2gIV = c.keys.C2GIV
	sessionNonce = c.sessionNonce
	copy(localSigner[:], c.signer)

	pending = &pendingRequest{
		seq:       seq,
		operation: operation,
		reqDigest: reqDigest,
		reqNonce:  reqNonce,
		done:      make(chan struct{}),
	}
	c.pending[seq] = pending
	c.mu.Unlock()

	grantTranscript := confidential.GrantTranscriptV2(confidential.GrantParamsV2{
		SessionBinding:   binding,
		RecipientKeyHash: c.fingerprint,
		Subject:          subject,
		Operation:        operation,
		Seq:              seq,
		RequestDigest:    reqDigest,
		SessionNonce:     sessionNonce,
		RequestNonce:     reqNonce,
		IssuedAtMS:       issuedAtMS,
		ExpiresAtMS:      expiresAtMS,
	})
	grantSig := ed25519.Sign(ed25519.PrivateKey(localSigner[:]), grantTranscript)

	innerReq := map[string]any{
		"grant": map[string]any{
			"run":                binding.Run,
			"vault":              binding.Vault,
			"revision":           binding.Revision,
			"lease":              binding.Lease,
			"generation":         binding.Generation,
			"session_id":         binding.SessionID,
			"recipient_key_hash": c.fingerprintHex,
			"subject":            subject,
			"operation":          operation,
			"seq":                seq,
			"request_digest":     hex.EncodeToString(reqDigest[:]),
			"session_nonce":      base64.StdEncoding.EncodeToString(sessionNonce[:]),
			"request_nonce":      base64.StdEncoding.EncodeToString(reqNonce[:]),
			"issued_at_ms":       issuedAtMS,
			"expires_at_ms":      expiresAtMS,
			"signature":          base64.StdEncoding.EncodeToString(grantSig),
		},
		"value": value,
	}
	innerBytes, err := marshalCompactJSON(innerReq)
	if err != nil {
		c.removePending(seq)
		return hosted.Reply{}, fmt.Errorf("%w: marshal request: %v", ErrProtocol, err)
	}
	defer confidential.ZeroBytes(innerBytes)

	aeadNonce := confidential.DeriveDirectionalNonceV2(c2gIV, dirC2GReq, seq)
	reqAAD := confidential.RequestAADV2(binding, seq)
	sealed, err := confidential.SealAESGCM(c2gKey, aeadNonce, innerBytes, reqAAD)
	if err != nil {
		c.removePending(seq)
		return hosted.Reply{}, fmt.Errorf("%w: seal request: %v", ErrProtocol, err)
	}

	outerFrame := map[string]any{
		"v":          confidential.PooledProtocolVersion,
		"op":         confidential.OpRequest,
		"lease":      binding.Lease,
		"session_id": binding.SessionID,
		"seq":        seq,
		"ciphertext": base64.StdEncoding.EncodeToString(sealed),
	}
	if err := c.writeRequestFrame(seq, outerFrame); err != nil {
		return hosted.Reply{}, err
	}

	select {
	case <-pending.done:
	case <-reqCtx.Done():
		var shouldCancel, overflow bool
		c.mu.Lock()
		select {
		case <-pending.done:
		default:
			if _, ok := c.pending[seq]; ok {
				delete(c.pending, seq)
				c.cancelled[seq] = cancelledMeta{reqDigest: reqDigest, reqNonce: reqNonce}
				slotAcquired = false // Released by readerLoop once guest replies for seq.
				shouldCancel = true
				if len(c.cancelled) > maxCancelledTracked {
					overflow = true
					shouldCancel = false
				}
			}
		}
		c.mu.Unlock()
		if overflow {
			c.fence(protocolErr("too many abandoned in-flight requests"))
			return hosted.Reply{}, disconnectedErr(mapContextErr(reqCtx.Err(), "too many abandoned in-flight requests"))
		}
		if shouldCancel {
			c.sendCancelBestEffort(seq)
		}
		return hosted.Reply{}, mapContextErr(reqCtx.Err(), "request deadline exceeded or cancelled")
	}

	if pending.err != nil {
		return hosted.Reply{}, pending.err
	}
	if c.clock().UnixMilli() > expiresAtMS {
		return hosted.Reply{}, mapContextErr(context.DeadlineExceeded, "reply received after grant deadline")
	}
	if err := reqCtx.Err(); err != nil {
		return hosted.Reply{}, mapContextErr(err, "request expired before delivery authorization")
	}

	if err := check(reqCtx); err != nil {
		return hosted.Reply{}, err
	}

	c.mu.Lock()
	if c.state != stateReady {
		c.mu.Unlock()
		return hosted.Reply{}, disconnectedErr(stateErr("session retired before delivery"))
	}
	c.mu.Unlock()
	if err := reqCtx.Err(); err != nil {
		return hosted.Reply{}, mapContextErr(err, "request expired during delivery authorization")
	}
	if c.clock().UnixMilli() >= expiresAtMS {
		return hosted.Reply{}, mapContextErr(context.DeadlineExceeded, "request expired during delivery authorization")
	}
	return pending.reply, nil
}
