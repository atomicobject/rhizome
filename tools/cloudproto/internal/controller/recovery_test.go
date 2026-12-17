//go:build unix && cgo

package controller

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func TestRelinkFencesOldTicketAndRequiresFreshProof(t *testing.T) {
	c, f, _ := setup(t)
	openA(t, c)
	old, err := c.ticket("alice")
	if err != nil {
		t.Fatal(err)
	}
	f.links["alice"] = hosted.Link{UserID: 3, Fingerprint: [32]byte{7}}
	f.denied = true
	f.calls.Store(0)
	read(t, c, "alice", 1, "")
	if f.calls.Load() != 1 {
		t.Fatal("replacement GitHub identity never checked")
	}
	f.denied = false
	read(t, c, "alice", 1, revA)
	if f.calls.Load() != 2 {
		t.Fatal("new account used a stale permission")
	}
	c.mu.Lock()
	err = c.validLocked(old)
	c.mu.Unlock()
	if !errors.Is(err, hosted.ErrDenied) {
		t.Fatal("old ticket survived relink", err)
	}
	if err := c.Enqueue(t.Context(), hosted.Delivery{ID: "new", Kind: "member.removed", Scope: hosted.InvalidateUsers, UserID: 3}); err != nil {
		t.Fatal(err)
	}
	f.denied = true
	read(t, c, "alice", 1, "")
}

func TestSnapshotRetention(t *testing.T) {
	c, f, cfg := setup(t)
	openA(t, c)
	first := c.current.digest
	unrelated := strings.Repeat("e", 64)
	check := func(c *Controller, revision string) {
		t.Helper()
		entries, err := os.ReadDir(cfg.Root)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.Type().IsRegular() && digestPattern.MatchString(e.Name()) && e.Name() != c.current.digest && e.Name() != unrelated {
				t.Errorf("unreferenced snapshot %s", e.Name())
			}
		}
		data, err := c.j.readObject(c.current.digest)
		if err != nil || string(data) != revision {
			t.Fatal("lost committed snapshot", err)
		}
	}
	f.tip = revB
	c.envelopes = func(context.Context, *hosted.Assignment, [32]byte) error { return hosted.ErrDenied }
	for range 3 {
		if err := c.Refresh(t.Context(), "alice"); !errors.Is(err, hosted.ErrDenied) {
			t.Fatal("expected wrapping failure", err)
		}
		check(c, revA)
	}
	c.envelopes = cfg.Envelopes
	if err := c.Refresh(t.Context(), "alice"); err != nil {
		t.Fatal(err)
	}
	if c.current.digest == first {
		t.Fatal("publication did not advance")
	}
	check(c, revB)
	// An interrupted process can leave a staged object without a publication.
	if _, err := c.j.stage(hosted.Snapshot{Revision: revA, Ciphertext: []byte("interrupted")}); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	// Simulate a crash during the write, before the complete object is linked.
	partial := filepath.Join(cfg.Root, ".pending-snapshot")
	if err := os.WriteFile(partial, []byte("incomplete"), 0600); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(cfg.Root, unrelated)
	if err := os.WriteFile(other, []byte("unrelated"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(cfg.Root, strings.Repeat("f", 64))
	if err := os.Symlink(other, link); err != nil {
		t.Fatal(err)
	}
	reopened, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	check(reopened, revB)
	if _, err := os.Lstat(partial); !os.IsNotExist(err) {
		t.Fatal("partial object retained", err)
	}
	if _, err := os.Stat(link); err != nil {
		t.Fatal("removed unrelated path", err)
	}
}

func TestRelinkSurvivesMaintenanceDuringNewProof(t *testing.T) {
	c, f, _ := setup(t)
	openA(t, c)
	active := c.currentClaim()
	f.links["alice"] = hosted.Link{UserID: 3, Fingerprint: [32]byte{9}}
	f.calls.Store(0)
	f.onCheck = func() {
		f.onCheck = nil
		if err := c.Maintain(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	openA(t, c)
	if c.currentClaim() != active || f.calls.Load() != 1 {
		t.Fatal("expected one new permission proof on the original reader")
	}
}
