package readerclient

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
)

func (c *Client) signTranscript(transcript []byte) ([]byte, error) {
	var localSigner [ed25519.PrivateKeySize]byte
	c.mu.Lock()
	if len(c.signer) != ed25519.PrivateKeySize || c.state == stateFailed || c.state == stateClosed {
		c.mu.Unlock()
		return nil, disconnectedErr(stateErr("session closed before signing"))
	}
	copy(localSigner[:], c.signer)
	c.mu.Unlock()
	defer readerwire.ZeroBytes(localSigner[:])
	return ed25519.Sign(ed25519.PrivateKey(localSigner[:]), transcript), nil
}

func (c *Client) writeJSONLocked(obj any) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return writeJSONFrame(c.stream, obj)
}

func (c *Client) writeRequestFrame(seq uint64, outerFrame map[string]any) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	c.mu.Lock()
	if c.state != stateReady {
		delete(c.pending, seq)
		err := c.notReadyErrLocked("pooled guest session is not ready")
		c.mu.Unlock()
		return err
	}
	c.mu.Unlock()

	if err := writeJSONFrame(c.stream, outerFrame); err != nil {
		c.removePending(seq)
		werr := fmt.Errorf("%w: failed writing request frame: %v", ErrProtocol, err)
		c.fence(werr)
		return disconnectedErr(werr)
	}
	return nil
}

func (c *Client) removePending(seq uint64) {
	c.mu.Lock()
	delete(c.pending, seq)
	c.mu.Unlock()
}

func (c *Client) sendCancelBestEffort(targetSeq uint64) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	var (
		cancelSeq uint64
		c2gKey    [32]byte
		c2gIV     [12]byte
		binding   readerwire.SessionBinding
	)
	c.mu.Lock()
	if c.state != stateReady || c.cancelSeq >= maxValidSeq {
		c.mu.Unlock()
		return
	}
	c.cancelSeq++
	cancelSeq = c.cancelSeq
	c2gKey = c.keys.C2GKey
	c2gIV = c.keys.C2GIV
	binding = c.binding
	c.mu.Unlock()

	defer readerwire.ZeroBytes(c2gKey[:])
	defer readerwire.ZeroBytes(c2gIV[:])

	inner, err := marshalCompactJSON(map[string]any{"target_seq": targetSeq})
	if err != nil {
		return
	}
	nonce := readerwire.DeriveDirectionalNonceV2(c2gIV, dirC2GCancel, cancelSeq)
	aad := readerwire.CancelAADV2(binding, cancelSeq)
	sealed, err := readerwire.SealAESGCM(c2gKey, nonce, inner, aad)
	if err != nil {
		return
	}

	c.mu.Lock()
	ready := c.state == stateReady
	c.mu.Unlock()
	if !ready {
		return
	}

	err = writeJSONFrame(c.stream, map[string]any{
		"v":          readerwire.PooledProtocolVersion,
		"op":         readerwire.OpCancel,
		"lease":      binding.Lease,
		"session_id": binding.SessionID,
		"cancel_seq": cancelSeq,
		"ciphertext": base64.StdEncoding.EncodeToString(sealed),
	})
	if err != nil {
		c.fence(fmt.Errorf("%w: failed writing cancel frame: %v", ErrProtocol, err))
	}
}

func (c *Client) readerLoop(done chan struct{}) {
	defer close(done)
	for {
		resp, err := readJSONObject(c.stream, MaxReplyFrameBytes)
		if err != nil {
			c.mu.Lock()
			closing := c.closing || c.state == stateClosed
			c.mu.Unlock()
			if closing {
				return
			}
			c.fence(err)
			return
		}
		if err := c.handleReplyFrame(resp); err != nil {
			c.fence(err)
			return
		}
	}
}

func (c *Client) handleReplyFrame(resp jsonObject) error {
	if err := checkOuterV2(resp, readerwire.OpRequest); err != nil {
		return err
	}
	lease, err := resp.reqString("lease")
	if err != nil {
		return staleReplyErr("reply sequence or session metadata mismatch")
	}
	sessionID, err := resp.reqString("session_id")
	if err != nil {
		return staleReplyErr("reply sequence or session metadata mismatch")
	}
	seq, err := resp.reqUint64("seq")
	if err != nil || seq == 0 || seq > maxValidSeq {
		return staleReplyErr("reply sequence or session metadata mismatch")
	}

	var (
		pending   *pendingRequest
		cancelled cancelledMeta
		hasCancel bool
		g2cKey    [32]byte
		g2cIV     [12]byte
		binding   readerwire.SessionBinding
	)

	c.mu.Lock()
	if c.state != stateReady {
		c.mu.Unlock()
		return nil
	}
	if lease != c.binding.Lease || sessionID != c.binding.SessionID {
		c.mu.Unlock()
		return staleReplyErr("reply sequence or session metadata mismatch")
	}
	pending = c.pending[seq]
	if pending != nil {
		delete(c.pending, seq)
	} else {
		cancelled, hasCancel = c.cancelled[seq]
		if hasCancel {
			delete(c.cancelled, seq)
		}
	}
	if pending == nil && !hasCancel {
		c.mu.Unlock()
		return staleReplyErr("unexpected or duplicate reply sequence")
	}
	g2cKey = c.keys.G2CKey
	g2cIV = c.keys.G2CIV
	binding = c.binding
	c.mu.Unlock()

	defer readerwire.ZeroBytes(g2cKey[:])
	defer readerwire.ZeroBytes(g2cIV[:])

	failAndFence := func(cause error) error {
		c.fence(cause)
		if pending != nil {
			pending.err = disconnectedErr(cause)
			close(pending.done)
		}
		return cause
	}

	var reqDigest [32]byte
	var reqNonce [16]byte
	if pending != nil {
		reqDigest = pending.reqDigest
		reqNonce = pending.reqNonce
	} else {
		reqDigest = cancelled.reqDigest
		reqNonce = cancelled.reqNonce
	}

	respCT, err := resp.reqBase64("ciphertext", MaxReplyFrameBytes)
	if err != nil {
		return failAndFence(err)
	}
	respNonce := readerwire.DeriveDirectionalNonceV2(g2cIV, dirG2CReply, seq)
	respAAD := readerwire.ResponseAADV2(binding, seq, reqDigest, reqNonce)
	replyPlain, err := readerwire.OpenAESGCM(g2cKey, respNonce, respCT, respAAD)
	if err != nil {
		return failAndFence(staleReplyErr("reply failed authentication"))
	}
	defer readerwire.ZeroBytes(replyPlain)

	inner, err := parseStrictJSONObject(replyPlain)
	if err != nil {
		return failAndFence(authErr("malformed encrypted reply payload"))
	}

	if pending == nil {
		<-c.slots
		return nil
	}

	innerOK, err := inner.reqBool("ok")
	if err != nil {
		return failAndFence(authErr("missing boolean ok field in encrypted reply"))
	}
	if !innerOK {
		code, err := inner.reqString("code")
		if err != nil || code == "" {
			return failAndFence(authErr("guest returned malformed error code"))
		}
		pending.err = errorFromCode(code)
		close(pending.done)
		return nil
	}

	rev, err := inner.reqString("revision")
	if err != nil || rev != binding.Revision {
		return failAndFence(staleReplyErr("reply revision does not match session revision"))
	}
	qms, hasQMS, err := inner.optNonNegFloat("query_ms")
	if err != nil {
		return failAndFence(err)
	}
	if hasQMS {
		c.mu.Lock()
		c.lastQuery = time.Duration(math.Round(qms * float64(time.Millisecond)))
		c.mu.Unlock()
	}

	switch pending.operation {
	case readerwire.ActionModelTurn:
		sig, err := inner.reqBase64Exact("signature", ed25519.SignatureSize)
		if err != nil {
			return failAndFence(err)
		}
		pending.reply = hosted.Reply{Body: sig}
	case readerwire.ActionSearch:
		ids, err := inner.reqNonEmptyStrings("ids")
		if err != nil {
			return failAndFence(err)
		}
		pending.reply = hosted.Reply{Handles: ids}
	case readerwire.ActionRead:
		bodyStr, err := inner.reqString("body")
		if err != nil {
			return failAndFence(authErr("malformed read body in reply"))
		}
		if bodyStr == "" {
			pending.reply = hosted.Reply{Body: []byte{}}
		} else {
			body, err := readerwire.DecodeBase64Strict(bodyStr, MaxReadBodyBytes)
			if err != nil {
				return failAndFence(authErr("malformed base64 body field"))
			}
			pending.reply = hosted.Reply{Body: body}
		}
	}
	close(pending.done)
	return nil
}

func (c *Client) fence(err error) {
	c.mu.Lock()
	alreadyDone := c.state == stateFailed || c.state == stateClosed
	if !alreadyDone {
		c.state = stateFailed
		c.fenceErr = err
		c.zeroSecretsLocked()
		c.failPendingLocked(disconnectedErr(err))
		c.closeClosedChLocked()
	}
	c.mu.Unlock()

	if !alreadyDone {
		_ = c.closeStream()
	}
}

// Close terminates the client transport and wakes all waiting callers without
// waiting on writeMu, preventing deadlocks during blocked or partial writes.
func (c *Client) Close() error {
	c.mu.Lock()
	c.closing = true
	c.state = stateClosed
	c.zeroSecretsLocked()
	c.failPendingLocked(disconnectedErr(stateErr("pooled guest session closed")))
	readerDone := c.readerDone
	c.closeClosedChLocked()
	c.mu.Unlock()

	streamErr := c.closeStream()

	if readerDone != nil {
		<-readerDone
	}

	var extraErr error
	if c.extraClose != nil {
		c.extraCloseOnce.Do(func() {
			c.extraCloseErr = c.extraClose()
		})
		extraErr = c.extraCloseErr
	}
	return errors.Join(streamErr, extraErr)
}

func (c *Client) closeStream() error {
	c.closeStreamOnce.Do(func() {
		c.closeStreamErr = c.stream.Close()
	})
	return c.closeStreamErr
}

func (c *Client) closeClosedChLocked() {
	c.closedChOnce.Do(func() {
		close(c.closedCh)
	})
}

func (c *Client) zeroSecretsLocked() {
	c.keys.Zero()
	readerwire.ZeroBytes(c.sessionNonce[:])
	readerwire.ZeroBytes(c.signer)
}

func (c *Client) failPendingLocked(err error) {
	for seq, p := range c.pending {
		p.err = err
		close(p.done)
		delete(c.pending, seq)
	}
	clear(c.cancelled)
}

func (c *Client) notReadyErrLocked(msg string) error {
	if c.state == stateFailed || c.state == stateClosed {
		return disconnectedErr(stateErr(msg))
	}
	return stateErr(msg)
}

func (c *Client) preferContextErr(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	return err
}
