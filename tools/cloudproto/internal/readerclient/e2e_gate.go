package readerclient

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"fmt"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
)

// E2EHandshakeRequest is the opaque browser-initiated ECDH handshake payload
// relayed through the untrusted router to the confidential VM.
type E2EHandshakeRequest struct {
	E2ESessionID   string `json:"e2e_session_id"`
	BrowserNonce   string `json:"browser_nonce"`
	BrowserECDHPub string `json:"browser_ecdh_pub"`
}

// E2EHandshakeResponse is the VM's signed ECDH handshake response returned
// opaquely to the browser for verification against its expected release manifest.
type E2EHandshakeResponse struct {
	Lease        string `json:"lease"`
	SessionID    string `json:"session_id"`
	E2ESessionID string `json:"e2e_session_id"`
	VMNonce      string `json:"vm_nonce"`
	VMECDHPub    string `json:"vm_ecdh_pub"`
	VMSignPub    string `json:"vm_sign_pub"`
	BundleDigest string `json:"bundle_digest"`
	Signature    string `json:"signature"`
}

// E2ERelayRequest is an opaque browser-to-VM ciphertext frame relayed through
// the router without the router ever seeing or holding decryption keys.
type E2ERelayRequest struct {
	E2ESessionID string `json:"e2e_session_id"`
	Seq          uint64 `json:"seq"`
	Ciphertext   string `json:"ciphertext"`
}

// E2ERelayResponse is an opaque VM-to-browser ciphertext frame returned through
// the router. In sealed-envelope mode, WrappedKey carries the per-response DEK
// wrapped first to the browser (under G2BKey) and then to DeliveryGate's P-256
// ECDH public key so only DeliveryGate can strip the outer gate layer after
// live authorization succeeds.
type E2ERelayResponse struct {
	Lease        string `json:"lease"`
	SessionID    string `json:"session_id"`
	E2ESessionID string `json:"e2e_session_id"`
	Seq          uint64 `json:"seq"`
	Ciphertext   string `json:"ciphertext"`
	WrappedKey   string `json:"wrapped_key,omitempty"`
}

// DeliveryGate orders final response release against an authoritative
// revocation check, withholding WrappedKey and Ciphertext if access was revoked.
type DeliveryGate interface {
	Release(ctx context.Context, resp E2ERelayResponse) (E2ERelayResponse, error)
}

type authorizeDeliveryGate struct {
	check hosted.Authorize
}

// AuthorizeDeliveryGate wraps a hosted.Authorize callback as a DeliveryGate.
func AuthorizeDeliveryGate(check hosted.Authorize) DeliveryGate {
	return authorizeDeliveryGate{check: check}
}

func (g authorizeDeliveryGate) Release(ctx context.Context, resp E2ERelayResponse) (E2ERelayResponse, error) {
	if g.check == nil {
		return E2ERelayResponse{}, fmt.Errorf("%w: authorize callback is required", ErrInvalidInput)
	}
	if err := g.check(ctx); err != nil {
		return E2ERelayResponse{}, err
	}
	return resp, nil
}

// AtomicGateAuthorize executes releaseFn while holding the authoritative
// authorization/revocation lock (for example, controlplane.DeliveryGate.Deliver).
// If live authorization fails (viewer revoked, permit expired/replayed, or
// assignment moved), releaseFn must NOT be invoked and an error must be
// returned so revocation cannot interleave between checking access and
// unwrapping the response decryption key.
type AtomicGateAuthorize func(ctx context.Context, releaseFn func() error) error

type unwrappingDeliveryGate struct {
	gate       AtomicGateAuthorize
	gatePriv   *ecdh.PrivateKey
	respKeyAAD []byte
}

// DeliveryGateUnwrap constructs a DeliveryGate that checks live authorization
// and strips the outer DeliveryGate ECDH+AES-256-GCM layer from resp.WrappedKey
// atomically inside gate's critical section, recovering the browser-wrapped DEK
// only while authorization holds. On any denial or unwrap error, WrappedKey and
// Ciphertext are cleared and an empty E2ERelayResponse is returned.
func DeliveryGateUnwrap(gatePriv *ecdh.PrivateKey, respKeyAAD []byte, gate AtomicGateAuthorize) DeliveryGate {
	return unwrappingDeliveryGate{
		gate:       gate,
		gatePriv:   gatePriv,
		respKeyAAD: append([]byte(nil), respKeyAAD...),
	}
}

func (g unwrappingDeliveryGate) Release(ctx context.Context, resp E2ERelayResponse) (E2ERelayResponse, error) {
	if g.gate == nil {
		return E2ERelayResponse{}, fmt.Errorf("%w: atomic gate authorize callback is required", ErrInvalidInput)
	}
	if g.gatePriv == nil || g.gatePriv.Curve() != ecdh.P256() {
		return E2ERelayResponse{}, fmt.Errorf("%w: P-256 delivery gate private key is required", ErrInvalidInput)
	}
	if resp.WrappedKey == "" {
		return E2ERelayResponse{}, fmt.Errorf("%w: sealed response missing wrapped_key", ErrInvalidInput)
	}
	gateWrapped, err := readerwire.DecodeBase64Strict(resp.WrappedKey, 1024)
	if err != nil {
		resp.WrappedKey = ""
		resp.Ciphertext = ""
		return E2ERelayResponse{}, authErr("malformed base64 gate wrapped_key")
	}
	var unwrapped string
	if err := g.gate(ctx, func() error {
		browserWrapped, unwrapErr := readerwire.OpenForDeliveryGate(g.gatePriv, g.respKeyAAD, gateWrapped)
		if unwrapErr != nil {
			return authErr("delivery gate unwrap failed")
		}
		defer readerwire.ZeroBytes(browserWrapped)
		unwrapped = base64.StdEncoding.EncodeToString(browserWrapped)
		return nil
	}); err != nil {
		resp.WrappedKey = ""
		resp.Ciphertext = ""
		return E2ERelayResponse{}, err
	}
	if unwrapped == "" {
		resp.WrappedKey = ""
		resp.Ciphertext = ""
		return E2ERelayResponse{}, authErr("delivery gate did not release wrapped key")
	}
	resp.WrappedKey = unwrapped
	return resp, nil
}

func (c *Client) handleE2EHandshakeReply(resp jsonObject) error {
	okVal, err := resp.reqBool("ok")
	if err != nil {
		return authErr("missing boolean ok field in e2e handshake response")
	}
	lease, err := resp.reqString("lease")
	if err != nil {
		return staleReplyErr("e2e handshake reply missing lease")
	}
	sessionID, err := resp.reqString("session_id")
	if err != nil {
		return staleReplyErr("e2e handshake reply missing session_id")
	}
	e2eSessionID, err := resp.reqString("e2e_session_id")
	if err != nil {
		return staleReplyErr("e2e handshake reply missing e2e_session_id")
	}

	var (
		pending   *pendingE2EHandshake
		hasCancel bool
	)
	c.mu.Lock()
	if c.state != stateReady {
		c.mu.Unlock()
		return nil
	}
	if lease != c.binding.Lease || sessionID != c.binding.SessionID {
		c.mu.Unlock()
		return staleReplyErr("e2e handshake reply session metadata mismatch")
	}
	pending = c.e2ePendingHandshakes[e2eSessionID]
	if pending != nil {
		delete(c.e2ePendingHandshakes, e2eSessionID)
	} else {
		_, hasCancel = c.e2eCancelledHandshakes[e2eSessionID]
		if hasCancel {
			delete(c.e2eCancelledHandshakes, e2eSessionID)
		}
	}
	c.mu.Unlock()

	if pending == nil {
		if hasCancel {
			return nil
		}
		return staleReplyErr("unexpected e2e handshake reply")
	}

	if !okVal {
		code, err := resp.reqString("code")
		if err != nil || code == "" {
			cause := authErr("guest returned malformed e2e handshake error code")
			pending.err = disconnectedErr(cause)
			close(pending.done)
			return cause
		}
		pending.err = errorFromCode(code)
		close(pending.done)
		return nil
	}

	vmNonce, err := resp.reqString("vm_nonce")
	if err != nil {
		pending.err = disconnectedErr(err)
		close(pending.done)
		return err
	}
	if _, err := readerwire.DecodeBase64Exact(vmNonce, readerwire.E2ENonceSize); err != nil {
		cause := authErr("malformed vm_nonce in e2e handshake reply")
		pending.err = disconnectedErr(cause)
		close(pending.done)
		return cause
	}
	vmECDHPub, err := resp.reqString("vm_ecdh_pub")
	if err != nil {
		pending.err = disconnectedErr(err)
		close(pending.done)
		return err
	}
	if _, err := readerwire.DecodeBase64Exact(vmECDHPub, readerwire.E2EP256PublicKeySize); err != nil {
		cause := authErr("malformed vm_ecdh_pub in e2e handshake reply")
		pending.err = disconnectedErr(cause)
		close(pending.done)
		return cause
	}
	vmSignPub, err := resp.reqString("vm_sign_pub")
	if err != nil {
		pending.err = disconnectedErr(err)
		close(pending.done)
		return err
	}
	if _, err := readerwire.DecodeBase64Exact(vmSignPub, readerwire.E2EP256PublicKeySize); err != nil {
		cause := authErr("malformed vm_sign_pub in e2e handshake reply")
		pending.err = disconnectedErr(cause)
		close(pending.done)
		return cause
	}
	bundleDigest, err := resp.reqString("bundle_digest")
	if err != nil || readerwire.ValidateToken(bundleDigest) != nil {
		cause := authErr("malformed bundle_digest in e2e handshake reply")
		pending.err = disconnectedErr(cause)
		close(pending.done)
		return cause
	}
	sig, err := resp.reqString("signature")
	if err != nil {
		pending.err = disconnectedErr(err)
		close(pending.done)
		return err
	}
	if _, err := readerwire.DecodeBase64Exact(sig, readerwire.E2EP256SignatureSize); err != nil {
		cause := authErr("malformed signature in e2e handshake reply")
		pending.err = disconnectedErr(cause)
		close(pending.done)
		return cause
	}

	pending.resp = E2EHandshakeResponse{
		Lease:        lease,
		SessionID:    sessionID,
		E2ESessionID: e2eSessionID,
		VMNonce:      vmNonce,
		VMECDHPub:    vmECDHPub,
		VMSignPub:    vmSignPub,
		BundleDigest: bundleDigest,
		Signature:    sig,
	}
	close(pending.done)
	return nil
}

func (c *Client) handleE2ERequestReply(resp jsonObject) error {
	okVal, err := resp.reqBool("ok")
	if err != nil {
		return authErr("missing boolean ok field in e2e request response")
	}
	lease, err := resp.reqString("lease")
	if err != nil {
		return staleReplyErr("e2e reply missing lease")
	}
	sessionID, err := resp.reqString("session_id")
	if err != nil {
		return staleReplyErr("e2e reply missing session_id")
	}
	e2eSessionID, err := resp.reqString("e2e_session_id")
	if err != nil {
		return staleReplyErr("e2e reply missing e2e_session_id")
	}
	seq, err := resp.reqUint64("seq")
	if err != nil || seq == 0 || seq > maxValidSeq {
		return staleReplyErr("e2e reply invalid seq")
	}

	key := e2eReqKey{sessionID: e2eSessionID, seq: seq}
	var (
		pending   *pendingE2ERequest
		hasCancel bool
	)
	c.mu.Lock()
	if c.state != stateReady {
		c.mu.Unlock()
		return nil
	}
	if lease != c.binding.Lease || sessionID != c.binding.SessionID {
		c.mu.Unlock()
		return staleReplyErr("e2e reply session metadata mismatch")
	}
	pending = c.e2ePendingRequests[key]
	if pending != nil {
		delete(c.e2ePendingRequests, key)
	} else {
		_, hasCancel = c.e2eCancelled[key]
		if hasCancel {
			delete(c.e2eCancelled, key)
		}
	}
	c.mu.Unlock()

	if pending == nil && !hasCancel {
		return staleReplyErr("unexpected or duplicate e2e reply")
	}
	if pending == nil {
		<-c.slots
		return nil
	}

	if !okVal {
		code, err := resp.reqString("code")
		if err != nil || code == "" {
			cause := authErr("guest returned malformed e2e error code")
			pending.err = disconnectedErr(cause)
			close(pending.done)
			return cause
		}
		pending.err = errorFromCode(code)
		close(pending.done)
		return nil
	}

	ct, err := resp.reqString("ciphertext")
	if err != nil {
		pending.err = disconnectedErr(err)
		close(pending.done)
		return err
	}
	if _, err := readerwire.DecodeBase64Strict(ct, MaxReplyFrameBytes); err != nil {
		cause := authErr("malformed base64 ciphertext in e2e reply")
		pending.err = disconnectedErr(cause)
		close(pending.done)
		return cause
	}
	var wrappedKey string
	if _, hasWK := resp["wrapped_key"]; hasWK {
		wrappedKey, err = resp.reqString("wrapped_key")
		if err != nil {
			pending.err = disconnectedErr(err)
			close(pending.done)
			return err
		}
		if _, err := readerwire.DecodeBase64Strict(wrappedKey, 1024); err != nil {
			cause := authErr("malformed base64 wrapped_key in e2e reply")
			pending.err = disconnectedErr(cause)
			close(pending.done)
			return cause
		}
	}

	pending.resp = E2ERelayResponse{
		Lease:        lease,
		SessionID:    sessionID,
		E2ESessionID: e2eSessionID,
		Seq:          seq,
		Ciphertext:   ct,
		WrappedKey:   wrappedKey,
	}
	close(pending.done)
	return nil
}
