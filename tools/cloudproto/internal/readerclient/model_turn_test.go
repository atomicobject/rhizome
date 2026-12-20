package readerclient

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerwire"
)

func TestModelTurnWithPooledGuest(t *testing.T) {
	t.Parallel()
	_, priv, _ := testSignerAndKey(t)
	key, ct, _ := buildTestSnapshot(t, buildTestCLI(t), "alpha", "r1", 2)
	assignment := func(lease string) hosted.Assignment {
		return makeAssignment("model-run", "alpha", "r1", lease, 1, key, ct)
	}
	digest := sha256.Sum256([]byte("synthetic signed grant including payload digest"))
	ctx := t.Context()

	t.Run("only the opened lease signs the exact authorized digest", func(t *testing.T) {
		c, relay := startRealGuest(t, priv, nil, nil, nil)
		if c.ModelPublicKey() != nil {
			t.Fatal("key available before open")
		}
		if err := c.Open(ctx, assignment("lease-1"), noopAuthorize); err != nil {
			t.Fatal(err)
		}
		pub := c.ModelPublicKey()
		if len(pub) != ed25519.PublicKeySize {
			t.Fatal("missing model key")
		}
		pub[0] ^= 1
		if bytes.Equal(pub, c.ModelPublicKey()) {
			t.Fatal("model key aliases client storage")
		}
		pub[0] ^= 1
		if _, err := c.Request(ctx, "alice", readerwire.ActionModelTurn, hex.EncodeToString(digest[:]), noopAuthorize); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("public request admitted model signing: %v", err)
		}
		if sig, err := c.SignModelTurn(ctx, "alice", digest, nil); !errors.Is(err, ErrInvalidInput) || sig != nil {
			t.Fatalf("missing authorization: %v", err)
		}
		denied := errors.New("revoked")
		for _, failAt := range []int{1, 2} {
			calls := 0
			sig, err := c.SignModelTurn(ctx, "alice", digest, func(context.Context) error {
				calls++
				if calls == failAt {
					return denied
				}
				return nil
			})
			if !errors.Is(err, denied) || sig != nil {
				t.Fatalf("authorization %d: %v", failAt, err)
			}
		}
		sig, err := c.SignModelTurn(ctx, "alice", digest, noopAuthorize)
		if err != nil {
			t.Fatal(err)
		}
		msg := append([]byte("rhizome-model-turn-v1\x00"), digest[:]...)
		if !ed25519.Verify(pub, msg, sig) {
			t.Fatal("invalid guest signature")
		}
		c2g, g2c := relay.snapshotCaptured()
		for _, frame := range append(c2g, g2c...) {
			for _, plain := range []string{readerwire.ActionModelTurn, hex.EncodeToString(digest[:]), base64.StdEncoding.EncodeToString(sig)} {
				if bytes.Contains(frame, []byte(plain)) {
					t.Fatal("model turn visible to relay")
				}
			}
		}
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
		if c.ModelPublicKey() != nil {
			t.Fatal("retired lease exposed key")
		}
		if sig, err := c.SignModelTurn(ctx, "alice", digest, noopAuthorize); !errors.Is(err, hosted.ErrDisconnected) || sig != nil {
			t.Fatalf("retired lease signed: %v", err)
		}
		next, _ := startRealGuest(t, priv, nil, nil, nil)
		if err := next.Open(ctx, assignment("lease-2"), noopAuthorize); err != nil {
			t.Fatal(err)
		}
		if ed25519.Verify(next.ModelPublicKey(), msg, sig) {
			t.Fatal("signature valid on a different lease")
		}
	})

	t.Run("key substitution rejected before wrapping", func(t *testing.T) {
		c, _ := startRealGuest(t, priv, nil, nil, func(frame []byte) ([][]byte, bool) {
			var m map[string]any
			if json.Unmarshal(frame, &m) == nil && m["op"] == "assign" {
				m["model_public_key"] = base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey))
				frame, _ = json.Marshal(m)
			}
			return [][]byte{frame}, true
		})
		a := assignment("lease-swapped")
		a.Wrap = func(context.Context, []byte, []byte) ([]byte, error) {
			t.Fatal("wrapped for substituted key")
			return nil, nil
		}
		if err := c.Open(ctx, a, noopAuthorize); !errors.Is(err, ErrAuthentication) || c.ModelPublicKey() != nil || c.Alive() {
			t.Fatalf("tampered key: %v", err)
		}
	})

	t.Run("altered encrypted signature fences the lease", func(t *testing.T) {
		c, _ := startRealGuest(t, priv, nil, nil, func(frame []byte) ([][]byte, bool) {
			var m map[string]any
			if json.Unmarshal(frame, &m) == nil && m["op"] == readerwire.OpRequest {
				ct, _ := base64.StdEncoding.DecodeString(m["ciphertext"].(string))
				ct[0] ^= 1
				m["ciphertext"] = base64.StdEncoding.EncodeToString(ct)
				frame, _ = json.Marshal(m)
			}
			return [][]byte{frame}, true
		})
		if err := c.Open(ctx, assignment("lease-tamper"), noopAuthorize); err != nil {
			t.Fatal(err)
		}
		sig, err := c.SignModelTurn(ctx, "alice", digest, noopAuthorize)
		if !errors.Is(err, ErrAuthentication) || sig != nil || c.ModelPublicKey() != nil || c.Alive() {
			t.Fatalf("tampered signature reply: %v", err)
		}
	})

	t.Run("cancel interrupts guest and keeps lease usable", func(t *testing.T) {
		started, stopped := make(chan struct{}), make(chan struct{})
		before := func(ctx context.Context, seq uint64, op, value string) {
			if seq == 1 {
				close(started)
				<-ctx.Done()
				close(stopped)
			}
		}
		c, _ := startRealGuest(t, priv, before, nil, nil)
		if err := c.Open(ctx, assignment("lease-cancel"), noopAuthorize); err != nil {
			t.Fatal(err)
		}
		turn, cancel := context.WithCancel(ctx)
		defer cancel()
		done := make(chan error, 1)
		go func() {
			sig, err := c.SignModelTurn(turn, "alice", digest, noopAuthorize)
			if sig != nil {
				err = errors.New("signature returned after cancellation")
			}
			done <- err
		}()
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			t.Fatal("guest never received turn")
		}
		waitWriteIdle(t, c, "model turn write")
		cancel()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("cancel: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("signing blocked")
		}
		select {
		case <-stopped:
		case <-time.After(3 * time.Second):
			t.Fatal("guest never received cancellation")
		}
		if _, err := c.SignModelTurn(ctx, "alice", digest, noopAuthorize); err != nil {
			t.Fatal(err)
		}
	})
}

func TestClientRejectsAuthenticatedReplyWithoutModelKeyProof(t *testing.T) {
	t.Parallel()
	pub, priv, key := testSignerAndKey(t)
	conn, _ := startFakePooledGuest(t, fakeGuestConfig{issuerPub: pub, vaultKey: key})
	alive := true
	c, err := newClient(t.Context(), conn, priv, clientOptions{aliveProbe: func() bool { return alive }})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.Open(t.Context(), makeAssignment("model-run", "alpha", "r1", "lease-1", 1, key, []byte("ct")), noopAuthorize); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte("synthetic signed grant"))
	alive = false
	if c.ModelPublicKey() != nil {
		t.Fatal("dead guest exposed key")
	}
	if sig, err := c.SignModelTurn(t.Context(), "alice", digest, noopAuthorize); sig != nil || !errors.Is(err, hosted.ErrDisconnected) {
		t.Fatalf("dead guest: %v", err)
	}
	alive = true
	sig, err := c.SignModelTurn(t.Context(), "alice", digest, noopAuthorize)
	if sig != nil || !errors.Is(err, ErrAuthentication) || c.Alive() {
		t.Fatalf("invalid guest signature: %v", err)
	}
}
