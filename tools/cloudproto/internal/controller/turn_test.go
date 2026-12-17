//go:build unix && cgo

package controller

import (
	"context"
	"crypto/ed25519"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

type signingClaim struct {
	hosted.Claim
	signer *signingReader
}

func (s *signingClaim) Guest() hosted.Guest { return s.signer }

type signingReader struct {
	hosted.Guest
	key   ed25519.PublicKey
	after func()
}

func (s *signingReader) ModelPublicKey() ed25519.PublicKey { return s.key }
func (s *signingReader) SignModelTurn(ctx context.Context, subject string, digest [32]byte, check func(context.Context) error) ([]byte, error) {
	if err := check(ctx); err != nil {
		return nil, err
	}
	if s.after != nil {
		s.after()
	}
	return []byte("signature"), nil
}

func TestTurnRequiresFreshAccessAndLiveSession(t *testing.T) {
	c, f, _ := setup(t)
	openA(t, c)
	ctx := t.Context()
	alive := true
	session := func(context.Context) error {
		if !alive {
			return hosted.ErrDenied
		}
		return nil
	}
	if _, err := c.Turn(ctx, "alice", 1, session); !errors.Is(err, hosted.ErrDenied) {
		t.Fatal("legacy guest accepted", err)
	}
	s := &signingReader{Guest: c.active.Guest(), key: make([]byte, 32)}
	s.key[2] = 1
	c.active = &signingClaim{Claim: c.active, signer: s}
	f.denied = true
	if _, err := c.Turn(ctx, "alice", 1, session); !errors.Is(err, hosted.ErrDenied) {
		t.Fatal("cached grant reused", err)
	}
	f.denied = false
	turn, err := c.Turn(ctx, "alice", 1, session)
	if err != nil {
		t.Fatal(err)
	}
	s.after = func() { alive = false }
	if sig, err := turn.Sign(ctx, [32]byte{1}); sig != nil || !errors.Is(err, hosted.ErrDenied) {
		t.Fatal("signed after logout", err)
	}
	alive = true
	if err := c.Enqueue(ctx, hosted.Delivery{ID: "member1", Kind: "removed", Scope: hosted.InvalidateUsers, UserID: 1}); err != nil {
		t.Fatal(err)
	}
	if err := turn.Check(ctx); !errors.Is(err, hosted.ErrDenied) {
		t.Fatal("access change ignored", err)
	}
	turn, err = c.Turn(ctx, "bob", 1, session)
	if err != nil {
		t.Fatal(err)
	}
	s.key[0]++
	if _, err := turn.Sign(ctx, [32]byte{2}); !errors.Is(err, hosted.ErrStale) {
		t.Fatal("recipient changed", err)
	}
}

func TestControllerExternalKey(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "private")
	key := [32]byte{5}
	j, _, err := openJournal(dir, "vault", &key)
	if err != nil {
		t.Fatal(err)
	}
	cipher := j.wrap.Seal(nil, nil, []byte("note"), nil)
	if err := j.close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "local-wrapping-key")); !os.IsNotExist(err) {
		t.Fatal("persisted wrapping key")
	}
	j, _, err = openJournal(dir, "vault", &key)
	if err != nil {
		t.Fatal(err)
	}
	defer j.close()
	plain, err := j.wrap.Open(nil, nil, cipher, nil)
	if err != nil || string(plain) != "note" || key[0] != 5 {
		t.Fatal("restart", err)
	}
}

func TestColdOpenSurvivesMaintenanceBeforeFinalPermissionCheck(t *testing.T) {
	c, _, _ := setup(t)
	if err := c.refresh(t.Context(), "alice", open); err != nil {
		t.Fatal(err)
	}
	active := c.currentClaim()
	if err := c.Maintain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if active == nil || !active.Healthy() || c.currentClaim() != active {
		t.Fatal("new reader retired before status could return")
	}
	openA(t, c)
}
