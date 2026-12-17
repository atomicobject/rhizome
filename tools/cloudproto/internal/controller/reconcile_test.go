//go:build unix && cgo

package controller

import (
	"errors"
	"strings"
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

func TestRecipientRaceAndInterruptedRelease(t *testing.T) {
	c, _, cfg := setup(t)
	v := c.current
	winners := make(chan int, 2)
	for i := range 2 {
		go func() {
			finger := strings.Repeat(string(rune('a'+i)), 64)
			err := c.j.register(t.Context(), v, "pending", finger, strings.Repeat(string(rune('c'+i)), 64), revA)
			if err != nil {
				winners <- -1
				return
			}
			winners <- i
		}()
	}
	a, b := <-winners, <-winners
	if (a < 0) == (b < 0) {
		t.Fatal("expected one durable registration", a, b)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	wrong := cfg
	wrong.Binding.RepoID++
	if other, e := New(wrong); e == nil {
		_ = other.Close()
		t.Fatal("reassigned journal to another repository")
	}
	next, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	i := max(a, b)
	fingerprint := strings.Repeat(string(rune('a'+i)), 64)
	challenge := strings.Repeat(string(rune('c'+i)), 64)
	for _, pair := range [][2]string{{fingerprint, strings.Repeat("0", 64)}, {strings.Repeat("1", 64), challenge}} {
		if err = next.j.register(t.Context(), next.current, "replay", pair[0], pair[1], revA); err == nil {
			t.Fatal("accepted spent boot material")
		}
	}
	if _, err = next.j.commit(v, artifact{revision: revA}, "pending", 1); err == nil {
		t.Fatal("old owner could publish after restart")
	}
	openA(t, next)
}

func TestHandoffBetweenGrantAndDelivery(t *testing.T) {
	c, f, _ := setup(t)
	openA(t, c)
	f.afterRequest = func() {
		f.afterRequest = nil
		f.tip = revB
		if err := c.Refresh(t.Context(), "bob"); err != nil {
			t.Fatal(err)
		}
	}
	read(t, c, "alice", 1, "")
	read(t, c, "alice", 2, revB)
}

func TestMissedInvalidationAndFailedValidation(t *testing.T) {
	c, f, _ := setup(t)
	openA(t, c)
	f.denied = true
	f.now = f.now.Add(time.Hour - time.Second)
	read(t, c, "alice", 1, revA)
	f.afterRequest = func() { f.now = f.now.Add(time.Second) }
	read(t, c, "alice", 1, "")
	f.afterRequest = nil
	f.now = f.now.Add(-time.Minute)
	read(t, c, "alice", 1, "")
	read(t, c, "bob", 1, revA)
}
