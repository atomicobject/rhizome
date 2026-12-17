//go:build unix && cgo

package controller

import (
	"errors"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func TestPollDoesNotSlideUserPermission(t *testing.T) {
	c, f, _ := setup(t)
	openA(t, c)
	f.calls.Store(0)
	for range 59 {
		f.now = f.now.Add(time.Minute)
		if err := c.Maintain(t.Context()); err != nil {
			t.Fatal(err)
		}
		read(t, c, "alice", 1, revA)
	}
	if f.calls.Load() != 0 {
		t.Fatal("branch polling refreshed user permission")
	}
	f.now = f.now.Add(time.Minute)
	f.denied = true
	read(t, c, "alice", 1, "")
	if f.calls.Load() != 1 {
		t.Fatal("missing user check")
	}
}

func TestLinkRecoveryAndDeliveryCollision(t *testing.T) {
	c, f, _ := setup(t)
	openA(t, c)
	link := f.links["alice"]
	delete(f.links, "alice")
	read(t, c, "alice", 1, "")
	f.links["alice"] = link
	f.denied = true
	read(t, c, "alice", 1, "")
	d := hosted.Delivery{ID: "id", Kind: "member.removed", UserID: 1, Scope: hosted.InvalidateUsers}
	if err := c.Enqueue(t.Context(), d); err != nil {
		t.Fatal(err)
	}
	d.UserID = 2
	if err := c.Enqueue(t.Context(), d); !errors.Is(err, hosted.ErrDenied) {
		t.Fatal("accepted conflicting subject")
	}
}

func TestMissedBranchRemovalAndFailedRewrite(t *testing.T) {
	c, f, _ := setup(t)
	openA(t, c)
	read(t, c, "bob", 1, revA)
	f.tip = rewrite
	f.failFetch = true
	if c.Refresh(t.Context(), "alice") == nil {
		t.Fatal("failed fetch succeeded")
	}
	read(t, c, "bob", 1, "")
	f.tip = ""
	if c.Refresh(t.Context(), "alice") == nil || c.currentClaim() != nil {
		t.Fatal("missing branch retained reader")
	}
	f.failFetch = false
	f.tip = revB
	st, err := c.Status(t.Context(), "bob")
	if err != nil || st.Revision != revB || st.Generation != 2 {
		t.Fatal(st, err)
	}
}

func TestOfflinePublicationAndDormantQueue(t *testing.T) {
	c, f, _ := setup(t)
	openA(t, c)
	f.now = f.now.Add(16 * time.Minute)
	f.tip = revB
	if err := c.Maintain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if c.currentClaim() != nil || f.boots.Load() != 1 || f.builds.Load() != 2 {
		t.Fatal("offline update launched guest or skipped build")
	}
	f.now = f.now.Add(time.Hour)
	f.tip = rewrite
	if err := c.Enqueue(t.Context(), hosted.Delivery{ID: "late", Kind: "push", UserID: 0, Scope: hosted.SyncOnly}); err != nil {
		t.Fatal(err)
	}
	if err := c.Maintain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if f.boots.Load() != 1 || f.builds.Load() != 2 {
		t.Fatal("dormant vault did work")
	}
	st, err := c.Status(t.Context(), "alice")
	if err != nil || st.Revision != rewrite {
		t.Fatal(st, err)
	}
}

func TestFenceDuringPreparationAndDelivery(t *testing.T) {
	for _, phase := range []string{"build", "open", "reply"} {
		t.Run(phase, func(t *testing.T) {
			c, f, _ := setup(t)
			openA(t, c)
			invalidate := func() {
				if err := c.Enqueue(t.Context(), hosted.Delivery{ID: "fence", Kind: "installation.suspend", UserID: 0, Scope: hosted.InvalidateBinding}); err != nil {
					t.Fatal(err)
				}
			}
			if phase == "reply" {
				f.afterRequest = invalidate
				read(t, c, "alice", 1, "")
			} else {
				f.tip = revB
				if phase == "build" {
					f.onBuild = invalidate
				} else {
					f.onOpen = invalidate
				}
				if err := c.Refresh(t.Context(), "alice"); err == nil {
					t.Fatal("stale activation")
				}
			}
			if c.currentClaim() != nil || c.current.Generation != 1 {
				t.Fatal("revived stale lease")
			}
		})
	}
}

func TestPushArrivingDuringBuildIsRetained(t *testing.T) {
	c, f, _ := setup(t)
	f.onBuild = func() {
		f.onBuild = nil
		f.tip = revB
		if err := c.Enqueue(t.Context(), hosted.Delivery{ID: "next", Kind: "push", UserID: 0, Scope: hosted.SyncOnly}); err != nil {
			t.Fatal(err)
		}
	}
	openA(t, c)
	if err := c.Maintain(t.Context()); err != nil {
		t.Fatal(err)
	}
	read(t, c, "alice", 2, revB)
}
