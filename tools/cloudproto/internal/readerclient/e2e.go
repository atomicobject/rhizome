package readerclient

import (
	"context"
	"errors"
	"fmt"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
)

type e2eReqKey struct {
	sessionID string
	seq       uint64
}

type pendingE2EHandshake struct {
	done chan struct{}
	resp E2EHandshakeResponse
	err  error
}

type pendingE2ERequest struct {
	done chan struct{}
	resp E2ERelayResponse
	err  error
}

// E2EPublicKey returns a defensive copy of the VM's attested 65-byte P-256
// E2E identity public key while the lease is open and alive.
func (c *Client) E2EPublicKey() []byte {
	if c.aliveProbe != nil && !c.aliveProbe() {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state != stateReady || len(c.e2ePubKey) == 0 {
		return nil
	}
	return append([]byte(nil), c.e2ePubKey...)
}

// BundleDigest returns the VM's attested release bundle digest while the lease
// is open and alive.
func (c *Client) BundleDigest() string {
	if c.aliveProbe != nil && !c.aliveProbe() {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state != stateReady {
		return ""
	}
	return c.bundleDigest
}

// Binding returns the active lease SessionBinding while the lease is open and alive.
func (c *Client) Binding() readerwire.SessionBinding {
	if c.aliveProbe != nil && !c.aliveProbe() {
		return readerwire.SessionBinding{}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.state != stateReady {
		return readerwire.SessionBinding{}
	}
	return c.binding
}

// E2EHandshake relays an opaque browser-to-VM ECDH handshake frame to the
// confidential guest and returns the VM's signed handshake response.
// Authorization is checked both before dispatch and before returning the reply.
func (c *Client) E2EHandshake(ctx context.Context, req E2EHandshakeRequest, check hosted.Authorize) (E2EHandshakeResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if check == nil {
		return E2EHandshakeResponse{}, fmt.Errorf("%w: authorize callback is required", ErrInvalidInput)
	}
	if readerwire.ValidateToken(req.E2ESessionID) != nil {
		return E2EHandshakeResponse{}, fmt.Errorf("%w: invalid e2e_session_id", ErrInvalidInput)
	}
	if _, err := readerwire.DecodeBase64Exact(req.BrowserNonce, readerwire.E2ENonceSize); err != nil {
		return E2EHandshakeResponse{}, fmt.Errorf("%w: invalid browser_nonce", ErrInvalidInput)
	}
	rawPub, err := readerwire.DecodeBase64Exact(req.BrowserECDHPub, readerwire.E2EP256PublicKeySize)
	if err != nil {
		return E2EHandshakeResponse{}, fmt.Errorf("%w: invalid browser_ecdh_pub", ErrInvalidInput)
	}
	if _, err := readerwire.ParseP256ECDHPublicKeyRaw(rawPub); err != nil {
		return E2EHandshakeResponse{}, fmt.Errorf("%w: invalid browser_ecdh_pub point", ErrInvalidInput)
	}
	if err := ctx.Err(); err != nil {
		return E2EHandshakeResponse{}, mapContextErr(err, "e2e handshake cancelled before dispatch")
	}

	c.mu.Lock()
	if c.state != stateReady {
		err := c.notReadyErrLocked("pooled guest session is not ready")
		c.mu.Unlock()
		return E2EHandshakeResponse{}, err
	}
	c.mu.Unlock()

	if err := check(ctx); err != nil {
		return E2EHandshakeResponse{}, err
	}

	c.mu.Lock()
	if c.state != stateReady {
		err := c.notReadyErrLocked("pooled guest session is not ready")
		c.mu.Unlock()
		return E2EHandshakeResponse{}, err
	}
	if err := ctx.Err(); err != nil {
		c.mu.Unlock()
		return E2EHandshakeResponse{}, mapContextErr(err, "e2e handshake cancelled during authorization")
	}
	if _, dup := c.e2ePendingHandshakes[req.E2ESessionID]; dup {
		c.mu.Unlock()
		return E2EHandshakeResponse{}, fmt.Errorf("%w: duplicate in-flight e2e handshake", ErrInvalidInput)
	}
	if _, cancelled := c.e2eCancelledHandshakes[req.E2ESessionID]; cancelled {
		c.mu.Unlock()
		return E2EHandshakeResponse{}, fmt.Errorf("%w: duplicate in-flight e2e handshake", ErrInvalidInput)
	}
	binding := c.binding
	pending := &pendingE2EHandshake{done: make(chan struct{})}
	c.e2ePendingHandshakes[req.E2ESessionID] = pending
	c.mu.Unlock()

	payload, err := encodeJSONFrame(map[string]any{
		"v":                readerwire.PooledProtocolVersion,
		"op":               readerwire.OpE2EHandshake,
		"lease":            binding.Lease,
		"session_id":       binding.SessionID,
		"e2e_session_id":   req.E2ESessionID,
		"browser_nonce":    req.BrowserNonce,
		"browser_ecdh_pub": req.BrowserECDHPub,
	})
	if err != nil {
		c.removePendingE2EHandshake(req.E2ESessionID)
		return E2EHandshakeResponse{}, err
	}

	if err := c.writeE2EFrame(ctx, payload, "e2e handshake frame", func() {
		c.removePendingE2EHandshake(req.E2ESessionID)
	}); err != nil {
		return E2EHandshakeResponse{}, err
	}

	select {
	case <-pending.done:
	case <-ctx.Done():
		var overflow bool
		c.mu.Lock()
		select {
		case <-pending.done:
		default:
			if _, ok := c.e2ePendingHandshakes[req.E2ESessionID]; ok {
				delete(c.e2ePendingHandshakes, req.E2ESessionID)
				c.e2eCancelledHandshakes[req.E2ESessionID] = struct{}{}
				if len(c.e2eCancelledHandshakes) > maxCancelledTracked {
					overflow = true
				}
			}
		}
		c.mu.Unlock()
		if overflow {
			c.fence(protocolErr("too many abandoned in-flight e2e handshakes"))
			return E2EHandshakeResponse{}, disconnectedErr(mapContextErr(ctx.Err(), "too many abandoned in-flight e2e handshakes"))
		}
		return E2EHandshakeResponse{}, mapContextErr(ctx.Err(), "e2e handshake cancelled or timed out")
	}

	if pending.err != nil {
		return E2EHandshakeResponse{}, pending.err
	}
	if err := ctx.Err(); err != nil {
		return E2EHandshakeResponse{}, mapContextErr(err, "e2e handshake cancelled before delivery")
	}
	if err := check(ctx); err != nil {
		return E2EHandshakeResponse{}, err
	}
	c.mu.Lock()
	if c.state != stateReady || c.binding != binding {
		c.mu.Unlock()
		return E2EHandshakeResponse{}, disconnectedErr(stateErr("session retired during e2e handshake"))
	}
	c.mu.Unlock()
	return pending.resp, nil
}

// E2ERelay forwards an opaque browser ciphertext frame to the confidential VM
// and returns the VM's opaque ciphertext response without decrypting either
// direction. Authorization is checked both before dispatch and before delivery.
func (c *Client) E2ERelay(ctx context.Context, req E2ERelayRequest, check hosted.Authorize) (E2ERelayResponse, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if check == nil {
		return E2ERelayResponse{}, fmt.Errorf("%w: authorize callback is required", ErrInvalidInput)
	}
	if readerwire.ValidateToken(req.E2ESessionID) != nil {
		return E2ERelayResponse{}, fmt.Errorf("%w: invalid e2e_session_id", ErrInvalidInput)
	}
	if req.Seq == 0 || req.Seq > maxValidSeq {
		return E2ERelayResponse{}, fmt.Errorf("%w: invalid e2e sequence", ErrInvalidInput)
	}
	if _, err := readerwire.DecodeBase64Strict(req.Ciphertext, 64<<10); err != nil {
		return E2ERelayResponse{}, fmt.Errorf("%w: invalid e2e ciphertext", ErrInvalidInput)
	}
	if err := ctx.Err(); err != nil {
		return E2ERelayResponse{}, mapContextErr(err, "e2e relay cancelled before dispatch")
	}

	c.mu.Lock()
	if c.state != stateReady {
		err := c.notReadyErrLocked("pooled guest session is not ready")
		c.mu.Unlock()
		return E2ERelayResponse{}, err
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
		return E2ERelayResponse{}, disconnectedErr(stateErr("pooled guest session is not ready"))
	default:
	}
	select {
	case c.slots <- struct{}{}:
		slotAcquired = true
	case <-c.closedCh:
		return E2ERelayResponse{}, disconnectedErr(stateErr("pooled guest session is not ready"))
	case <-reqCtx.Done():
		return E2ERelayResponse{}, mapContextErr(reqCtx.Err(), "e2e relay deadline exceeded while queued")
	}

	if err := check(reqCtx); err != nil {
		return E2ERelayResponse{}, err
	}

	key := e2eReqKey{sessionID: req.E2ESessionID, seq: req.Seq}
	c.mu.Lock()
	if c.state != stateReady {
		err := c.notReadyErrLocked("pooled guest session is not ready")
		c.mu.Unlock()
		return E2ERelayResponse{}, err
	}
	if err := reqCtx.Err(); err != nil {
		c.mu.Unlock()
		return E2ERelayResponse{}, mapContextErr(err, "e2e relay expired during authorization")
	}
	if _, dup := c.e2ePendingRequests[key]; dup {
		c.mu.Unlock()
		return E2ERelayResponse{}, fmt.Errorf("%w: duplicate in-flight e2e request", ErrInvalidInput)
	}
	if _, cancelled := c.e2eCancelled[key]; cancelled {
		c.mu.Unlock()
		return E2ERelayResponse{}, fmt.Errorf("%w: duplicate in-flight e2e request", ErrInvalidInput)
	}
	binding := c.binding
	pending := &pendingE2ERequest{done: make(chan struct{})}
	c.e2ePendingRequests[key] = pending
	c.mu.Unlock()

	payload, err := encodeJSONFrame(map[string]any{
		"v":              readerwire.PooledProtocolVersion,
		"op":             readerwire.OpE2ERequest,
		"lease":          binding.Lease,
		"session_id":     binding.SessionID,
		"e2e_session_id": req.E2ESessionID,
		"seq":            req.Seq,
		"ciphertext":     req.Ciphertext,
	})
	if err != nil {
		c.removePendingE2ERequest(key)
		return E2ERelayResponse{}, err
	}

	if err := c.writeE2EFrame(reqCtx, payload, "e2e request frame", func() {
		c.removePendingE2ERequest(key)
	}); err != nil {
		return E2ERelayResponse{}, err
	}

	select {
	case <-pending.done:
	case <-reqCtx.Done():
		var overflow bool
		c.mu.Lock()
		select {
		case <-pending.done:
		default:
			if _, ok := c.e2ePendingRequests[key]; ok {
				delete(c.e2ePendingRequests, key)
				c.e2eCancelled[key] = struct{}{}
				slotAcquired = false // Released by readerLoop once guest replies.
				if len(c.e2eCancelled) > maxCancelledTracked {
					overflow = true
				}
			}
		}
		c.mu.Unlock()
		if overflow {
			c.fence(protocolErr("too many abandoned in-flight e2e requests"))
			return E2ERelayResponse{}, disconnectedErr(mapContextErr(reqCtx.Err(), "too many abandoned in-flight e2e requests"))
		}
		return E2ERelayResponse{}, mapContextErr(reqCtx.Err(), "e2e relay deadline exceeded or cancelled")
	}

	if pending.err != nil {
		return E2ERelayResponse{}, pending.err
	}
	if err := reqCtx.Err(); err != nil {
		return E2ERelayResponse{}, mapContextErr(err, "e2e relay expired before delivery authorization")
	}

	// Enforce authorization BEFORE delivery (withholding ciphertext & wrapped_key on revocation).
	resp, err := AuthorizeDeliveryGate(check).Release(reqCtx, pending.resp)
	if err != nil {
		return E2ERelayResponse{}, err
	}

	c.mu.Lock()
	if c.state != stateReady || c.binding != binding {
		c.mu.Unlock()
		return E2ERelayResponse{}, disconnectedErr(stateErr("session retired before e2e delivery"))
	}
	c.mu.Unlock()
	if err := reqCtx.Err(); err != nil {
		return E2ERelayResponse{}, mapContextErr(err, "e2e relay expired during delivery authorization")
	}
	return resp, nil
}

func (c *Client) writeE2EFrame(ctx context.Context, payload []byte, label string, onAbort func()) error {
	if err := c.acquireWrite(ctx); err != nil {
		onAbort()
		if errors.Is(err, hosted.ErrDisconnected) {
			return err
		}
		c.mu.Lock()
		if c.state != stateReady {
			notReady := c.notReadyErrLocked("pooled guest session is not ready")
			c.mu.Unlock()
			return notReady
		}
		c.mu.Unlock()
		return mapContextErr(err, "e2e frame cancelled while waiting to write")
	}
	defer c.releaseWrite()

	c.mu.Lock()
	if c.state != stateReady {
		c.mu.Unlock()
		onAbort()
		return disconnectedErr(stateErr("pooled guest session is not ready"))
	}
	if err := ctx.Err(); err != nil {
		c.mu.Unlock()
		onAbort()
		return mapContextErr(err, "e2e frame cancelled before write")
	}
	c.mu.Unlock()

	if err := c.writeFrameBounded(ctx, payload, label); err != nil {
		onAbort()
		return err
	}
	return nil
}

func (c *Client) removePendingE2EHandshake(sessionID string) {
	c.mu.Lock()
	delete(c.e2ePendingHandshakes, sessionID)
	c.mu.Unlock()
}

func (c *Client) removePendingE2ERequest(key e2eReqKey) {
	c.mu.Lock()
	delete(c.e2ePendingRequests, key)
	c.mu.Unlock()
}
