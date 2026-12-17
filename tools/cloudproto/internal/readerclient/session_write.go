package readerclient

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"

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

func (c *Client) acquireWrite(ctx context.Context) error {
	select {
	case <-c.closedCh:
		return disconnectedErr(stateErr("pooled guest session is not ready"))
	default:
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case c.writeSem <- struct{}{}:
		return nil
	case <-c.closedCh:
		return disconnectedErr(stateErr("pooled guest session is not ready"))
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (c *Client) releaseWrite() {
	<-c.writeSem
}

func (c *Client) writeFrameBounded(ctx context.Context, payload []byte, label string) error {
	stopWatch := watchContext(ctx, func() {
		c.fence(mapContextErr(ctx.Err(), fmt.Sprintf("interrupted writing %s", label)))
	})
	writeErr := writeFrame(c.stream, payload)
	interrupted := stopWatch()
	if interrupted {
		return disconnectedErr(mapContextErr(ctx.Err(), fmt.Sprintf("interrupted writing %s", label)))
	}
	if writeErr != nil {
		werr := fmt.Errorf("%w: failed writing %s: %v", ErrProtocol, label, writeErr)
		c.fence(werr)
		return disconnectedErr(werr)
	}
	return nil
}

func (c *Client) writeJSONLocked(ctx context.Context, obj any) error {
	payload, err := encodeJSONFrame(obj)
	if err != nil {
		return err
	}
	if err := c.acquireWrite(ctx); err != nil {
		return err
	}
	defer c.releaseWrite()
	return writeFrame(c.stream, payload)
}

func (c *Client) writeRequestFrame(ctx context.Context, seq uint64, outerFrame map[string]any) error {
	payload, err := encodeJSONFrame(outerFrame)
	if err != nil {
		c.removePending(seq)
		return err
	}

	if err := c.acquireWrite(ctx); err != nil {
		c.removePending(seq)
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
		return mapContextErr(err, "request deadline exceeded or cancelled while waiting to write")
	}
	defer c.releaseWrite()

	c.mu.Lock()
	if c.state != stateReady {
		delete(c.pending, seq)
		err := c.notReadyErrLocked("pooled guest session is not ready")
		c.mu.Unlock()
		return err
	}
	if err := ctx.Err(); err != nil {
		delete(c.pending, seq)
		c.mu.Unlock()
		return mapContextErr(err, "request deadline exceeded or cancelled before write")
	}
	c.mu.Unlock()

	if err := c.writeFrameBounded(ctx, payload, "request frame"); err != nil {
		c.removePending(seq)
		return err
	}
	return nil
}

func (c *Client) removePending(seq uint64) {
	c.mu.Lock()
	delete(c.pending, seq)
	c.mu.Unlock()
}

func (c *Client) sendCancelBestEffort(targetSeq uint64) error {
	c.mu.Lock()
	if c.state != stateReady {
		err := c.notReadyErrLocked("pooled guest session is not ready")
		c.mu.Unlock()
		if errors.Is(err, hosted.ErrDisconnected) {
			return err
		}
		return nil
	}
	if c.cancelSeq >= maxValidSeq {
		c.mu.Unlock()
		return nil
	}
	timeout := c.cancelWriteTimeout
	c.mu.Unlock()

	cancelCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := c.acquireWrite(cancelCtx); err != nil {
		if errors.Is(err, hosted.ErrDisconnected) {
			return err
		}
		return nil
	}
	defer c.releaseWrite()

	var (
		cancelSeq uint64
		c2gKey    [32]byte
		c2gIV     [12]byte
		binding   readerwire.SessionBinding
	)
	c.mu.Lock()
	if c.state != stateReady {
		err := c.notReadyErrLocked("pooled guest session is not ready")
		c.mu.Unlock()
		if errors.Is(err, hosted.ErrDisconnected) {
			return err
		}
		return nil
	}
	if c.cancelSeq >= maxValidSeq {
		c.mu.Unlock()
		return nil
	}
	if _, stillCancelled := c.cancelled[targetSeq]; !stillCancelled {
		c.mu.Unlock()
		return nil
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
		return nil
	}
	defer readerwire.ZeroBytes(inner)

	nonce := readerwire.DeriveDirectionalNonceV2(c2gIV, dirC2GCancel, cancelSeq)
	aad := readerwire.CancelAADV2(binding, cancelSeq)
	sealed, err := readerwire.SealAESGCM(c2gKey, nonce, inner, aad)
	if err != nil {
		return nil
	}

	payload, err := encodeJSONFrame(map[string]any{
		"v":          readerwire.PooledProtocolVersion,
		"op":         readerwire.OpCancel,
		"lease":      binding.Lease,
		"session_id": binding.SessionID,
		"cancel_seq": cancelSeq,
		"ciphertext": base64.StdEncoding.EncodeToString(sealed),
	})
	if err != nil {
		return nil
	}

	c.mu.Lock()
	if c.state != stateReady {
		err := c.notReadyErrLocked("pooled guest session is not ready")
		c.mu.Unlock()
		if errors.Is(err, hosted.ErrDisconnected) {
			return err
		}
		return nil
	}
	c.mu.Unlock()

	return c.writeFrameBounded(cancelCtx, payload, "cancel frame")
}
