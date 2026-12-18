package readerclient

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
)

func (c *Client) Request(ctx context.Context, subject, operation, value string, check hosted.Authorize) (hosted.Reply, error) {
	if readerwire.ValidateOperationValue(operation, value) != nil {
		return hosted.Reply{}, fmt.Errorf("%w: invalid operation or value", ErrInvalidInput)
	}
	return c.request(ctx, subject, operation, value, check)
}

// ModelPublicKey returns a copy of the attested key only for a live, open lease.
func (c *Client) ModelPublicKey() ed25519.PublicKey {
	if c.aliveProbe != nil && !c.aliveProbe() {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state != stateReady {
		return nil
	}
	return append(ed25519.PublicKey(nil), c.modelKey...)
}

// ModelTurnGrantSigner is an optional interface implemented by remote
// TranscriptSigners to authorize ONLY ActionModelTurn grants (never plaintext
// read/search/browse requests) when cloudrouter has no local Issuer private key.
type ModelTurnGrantSigner interface {
	SignModelTurnGrant(ctx context.Context, p readerwire.GrantParamsV2) ([]byte, error)
}

// SignModelTurn is for the trusted issuer only. It must compute digest from
// the canonical signed grant, including the payload digest and this lease's key.
func (c *Client) SignModelTurn(ctx context.Context, subject string, digest [32]byte, authorize func(context.Context) error) ([]byte, error) {
	if !c.Alive() {
		return nil, disconnectedErr(stateErr("model signing lease retired"))
	}
	reply, err := c.request(ctx, subject, readerwire.ActionModelTurn, hex.EncodeToString(digest[:]), authorize)
	if err != nil {
		return nil, err
	}
	key := c.ModelPublicKey()
	if key == nil {
		return nil, disconnectedErr(stateErr("model signing lease retired"))
	}
	if !ed25519.Verify(key, readerwire.ModelTurnTranscript(digest), reply.Body) {
		err := authErr("invalid guest model signature")
		c.fence(err)
		return nil, disconnectedErr(err)
	}
	return reply.Body, nil
}

func (c *Client) request(ctx context.Context, subject, operation, value string, check hosted.Authorize) (hosted.Reply, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if check == nil {
		return hosted.Reply{}, fmt.Errorf("%w: authorize callback is required", ErrInvalidInput)
	}
	if readerwire.ValidateToken(subject) != nil {
		return hosted.Reply{}, fmt.Errorf("%w: invalid subject", ErrInvalidInput)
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
		reqDigest    = readerwire.RequestDigestV2(operation, value)
		binding      readerwire.SessionBinding
		c2gKey       [32]byte
		c2gIV        [12]byte
		sessionNonce [32]byte
		localSigner  [ed25519.PrivateKeySize]byte
		issuedAtMS   int64
		expiresAtMS  int64
		pending      *pendingRequest
	)
	defer readerwire.ZeroBytes(c2gKey[:])
	defer readerwire.ZeroBytes(c2gIV[:])
	defer readerwire.ZeroBytes(sessionNonce[:])
	defer readerwire.ZeroBytes(localSigner[:])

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
	if nowMS <= 0 || ttlMS <= 0 || ttlMS > readerwire.MaxGrantTTL.Milliseconds() {
		c.mu.Unlock()
		return hosted.Reply{}, mapContextErr(context.DeadlineExceeded, "invalid grant deadline window")
	}
	issuedAtMS = nowMS
	expiresAtMS = nowMS + ttlMS

	var remoteModelSigner ModelTurnGrantSigner
	if len(c.signer) != ed25519.PrivateKeySize {
		if operation == readerwire.ActionModelTurn {
			remoteModelSigner, _ = c.remoteSigner.(ModelTurnGrantSigner)
		}
		if remoteModelSigner == nil {
			c.mu.Unlock()
			return hosted.Reply{}, authErr("legacy requests require local issuer signer; use E2E")
		}
	}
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
	if len(c.signer) == ed25519.PrivateKeySize {
		copy(localSigner[:], c.signer)
	}

	pending = &pendingRequest{
		seq:       seq,
		operation: operation,
		reqDigest: reqDigest,
		reqNonce:  reqNonce,
		done:      make(chan struct{}),
	}
	c.pending[seq] = pending
	c.mu.Unlock()

	grantParams := readerwire.GrantParamsV2{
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
	}
	var grantSig []byte
	if remoteModelSigner != nil {
		var signErr error
		grantSig, signErr = remoteModelSigner.SignModelTurnGrant(reqCtx, grantParams)
		if signErr != nil || len(grantSig) != ed25519.SignatureSize {
			c.mu.Lock()
			delete(c.pending, seq)
			c.mu.Unlock()
			if signErr != nil {
				return hosted.Reply{}, signErr
			}
			return hosted.Reply{}, authErr("remote model-turn grant signature invalid")
		}
	} else {
		grantTranscript := readerwire.GrantTranscriptV2(grantParams)
		grantSig = ed25519.Sign(ed25519.PrivateKey(localSigner[:]), grantTranscript)
	}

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
	defer readerwire.ZeroBytes(innerBytes)

	aeadNonce := readerwire.DeriveDirectionalNonceV2(c2gIV, dirC2GReq, seq)
	reqAAD := readerwire.RequestAADV2(binding, seq)
	sealed, err := readerwire.SealAESGCM(c2gKey, aeadNonce, innerBytes, reqAAD)
	if err != nil {
		c.removePending(seq)
		return hosted.Reply{}, fmt.Errorf("%w: seal request: %v", ErrProtocol, err)
	}

	outerFrame := map[string]any{
		"v":          readerwire.PooledProtocolVersion,
		"op":         readerwire.OpRequest,
		"lease":      binding.Lease,
		"session_id": binding.SessionID,
		"seq":        seq,
		"ciphertext": base64.StdEncoding.EncodeToString(sealed),
	}
	if err := c.writeRequestFrame(reqCtx, seq, outerFrame); err != nil {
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
			if err := c.sendCancelBestEffort(seq); err != nil {
				return hosted.Reply{}, disconnectedErr(mapContextErr(reqCtx.Err(), "request cancelled and cancel write failed"))
			}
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
