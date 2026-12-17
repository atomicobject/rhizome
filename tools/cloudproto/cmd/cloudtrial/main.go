package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/controller"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ghsource/fixture"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hostweb"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/ingress"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/publisher"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/readerclient"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/warmpool"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: cloudtrial ARTIFACT_DIR LOCAL_TEST_TAG")
		os.Exit(2)
	}
	if err := run(ctx, os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, "trial failed:", err)
		os.Exit(1)
	}
}

type evidence struct {
	Result     string             `json:"result"`
	Mode       string             `json:"mode"`
	Generation int64              `json:"published_generation"`
	Updates    map[string]float64 `json:"push_to_view_ms"`
	First      map[string]int     `json:"github_calls_first_search_by_peer"`
	Warm       map[string]int     `json:"github_calls_during_read"`
	Expiry     int                `json:"outage_denied_at_expiry_seconds"`
	Cleared    bool               `json:"revoked_view_cleared"`
}

func run(parent context.Context, artifacts, image string) (err error) {
	ctx, cancel := context.WithTimeout(parent, 4*time.Minute)
	defer cancel()
	root, err := os.MkdirTemp("", "cloudtrial-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)
	git := origin{dir: filepath.Join(root, "source"), bare: filepath.Join(root, "origin.git"), ctx: ctx}
	rev, err := git.advance("initial")
	if err != nil {
		return err
	}
	binding := hosted.Binding{InstallationID: 11, OwnerID: 22, RepoID: 33, Branch: "main"}
	remote, err := fixture.New(binding, git.bare)
	if err != nil {
		return err
	}
	defer remote.Close()
	remote.AddUser("u1", 1001)
	remote.AddUser("u2", 1002)
	source := remote.Client()
	mirror := filepath.Join(root, "authorized.git")
	if err = source.Fetch(ctx, mirror, rev); err != nil {
		return fmt.Errorf("fetch: %w", err)
	}
	pub, err := publisher.New(filepath.Join(root, "publisher"), mirror, "main", artifacts, "alpha")
	if err != nil {
		return err
	}
	_, signer, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	cfg := warmpool.DefaultConfig()
	cfg.Boot = func(ctx context.Context, _ string, _ int) (hosted.Guest, error) {
		return readerclient.StartDocker(ctx, artifacts, image, signer)
	}
	pool, err := warmpool.New(cfg)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, pool.Close()) }()
	if _, err = pool.Maintain(ctx); err != nil {
		return err
	}
	// Only controller time is advanced. Cryptographic and network deadlines use real clocks.
	start := time.Now()
	var resume time.Time
	now := func() time.Time {
		if resume.IsZero() {
			return start
		}
		return start.Add(time.Since(resume))
	}
	c, err := controller.New(controller.Config{
		Vault: "alpha", Run: "rzm-" + random(6), Root: filepath.Join(root, "journal"), Mirror: mirror,
		Source: source, Publisher: pub, Pool: pool, Binding: binding, Now: now,
		Policy: func(_ context.Context, s, v, op string) error {
			if (s == "u1" || s == "u2") && v == "alpha" && (op == "read" || op == "search") {
				return nil
			}
			return hosted.ErrDenied
		},
		Envelopes: func(_ context.Context, a *hosted.Assignment, key [32]byte) error {
			a.Attest, a.Wrap = readerclient.TestEnvelopes(a.Run, a.Vault, key)
			return nil
		},
	})
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, c.Close()) }()
	st, err := c.Status(ctx, "u1")
	if err != nil {
		return fmt.Errorf("open: %w", err)
	}
	watcher := pub.WatcherPID()
	if watcher <= 0 || st.Revision != rev {
		return errors.New("watcher or initial publication unavailable")
	}
	result := evidence{Mode: "local-docker", Generation: st.Generation, Updates: make(map[string]float64)}
	source.ResetMetrics()
	hits, err := c.Search(ctx, "u2", st.Generation, "firstmarker")
	if err != nil || len(hits) != 1 {
		return fmt.Errorf("initial search returned %d hits (%v)", len(hits), err)
	}
	result.First = source.Calls()
	if len(result.First) == 0 {
		return errors.New("missing independent GitHub check")
	}
	read := func(subject string) error {
		data, e := c.Read(ctx, subject, st.Generation, hits[0])
		if e != nil {
			return e
		}
		if !bytes.Equal(data, []byte(first)) {
			return errors.New("initial note mismatch")
		}
		return nil
	}
	start = start.Add(time.Hour - time.Second)
	source.ResetMetrics()
	if err = read("u2"); err != nil {
		return err
	}
	result.Warm = source.Calls()
	if len(result.Warm) != 0 {
		return errors.New("cached read contacted GitHub")
	}
	start = start.Add(time.Second)
	remote.Outage(true)
	if !errors.Is(read("u2"), hosted.ErrDenied) || len(source.Calls()) == 0 {
		return errors.New("failed to revalidate at one hour")
	}
	result.Expiry = 3600
	remote.Outage(false)
	if err = read("u2"); err != nil {
		return err
	}
	resume = time.Now()
	if err = c.Refresh(ctx, "u1"); err != nil {
		return err
	}
	if err = c.Start(ctx); err != nil {
		return err
	}
	secret := make([]byte, 32)
	rand.Read(secret)
	hook, err := ingress.New(binding, secret, c.Enqueue)
	if err != nil {
		return err
	}
	token, peer := random(32), random(32)
	server, err := hostweb.Serve(c, map[string]string{token: "u1", peer: "u2"}, hook)
	if err != nil {
		return err
	}
	defer server.Close()
	browserCtx, stopBrowser := context.WithTimeout(ctx, 2*time.Minute)
	expect, wait, err := browser(browserCtx, server.URL, token, peer)
	if err != nil {
		stopBrowser()
		return err
	}
	defer func() {
		stopBrowser()
		if wait != nil {
			_ = wait()
		}
	}()
	if err = expect("opened"); err != nil {
		return err
	}
	remote.SetAccess("u2", false)
	if err = deliver(ctx, server.URL, secret, "member", map[string]any{"action": "removed", "member": map[string]int{"id": 1002}}); err != nil {
		return err
	}
	if !errors.Is(read("u2"), hosted.ErrDenied) {
		return errors.New("cached permission survived removal")
	}
	if err = read("u1"); err != nil {
		return err
	}
	if err = expect("peer-revoked"); err != nil {
		return err
	}
	result.Cleared = true
	for _, query := range []string{"area", "ignoredvendorcanary"} {
		ids, e := c.Search(ctx, "u1", st.Generation, query)
		if e != nil || (len(ids) > 0) != (query == "area") {
			return errors.New("unexpected projection membership")
		}
	}
	local := filepath.Join(pub.Tree(), "overview.md")
	for _, step := range []string{"edited", "renamed", "deleted"} {
		if step == "renamed" {
			if err = os.WriteFile(local, []byte(draft), 0600); err != nil {
				return err
			}
			if state, e := pub.Status(ctx); e != nil || state != "dirty" {
				return errors.New("missed local edit")
			}
		}
		next, e := git.advance(step)
		if e != nil {
			return e
		}
		began := time.Now()
		if err = deliver(ctx, server.URL, secret, "push", map[string]any{"ref": "refs/heads/main", "before": rev, "after": next, "forced": false, "deleted": false}); err != nil {
			return err
		}
		if err = expect(step); err != nil {
			return err
		}
		result.Updates[step] = float64(time.Since(began).Microseconds()) / 1000
		nextStatus, e := c.Status(ctx, "u1")
		if e != nil || nextStatus.Generation != result.Generation+1 || nextStatus.Revision != next || pub.WatcherPID() != watcher {
			return errors.New("incoherent update or watcher restart")
		}
		rev, result.Generation = next, nextStatus.Generation
		if err = verifyNotes(ctx, c, local, step, result.Generation); err != nil {
			return err
		}
	}
	if err = wait(); err != nil {
		return err
	}
	wait = nil
	remote.SetAccess("u2", true)
	if _, err = c.Status(ctx, "u2"); err != nil {
		return err
	}
	if err = c.Revoke("u2"); err != nil {
		return err
	}
	if _, e := c.Status(ctx, "u2"); !errors.Is(e, hosted.ErrDenied) {
		return errors.New("local revocation failed")
	}
	if _, err = c.Status(ctx, "u1"); err != nil {
		return err
	}
	result.Result = "verified"
	return json.NewEncoder(os.Stdout).Encode(result)
}

func verifyNotes(ctx context.Context, c *controller.Controller, local, step string, generation int64) error {
	want := draft
	if step == "edited" {
		want = second
	}
	actual, err := os.ReadFile(local)
	if err != nil || string(actual) != want {
		return errors.New("local checkout mismatch")
	}
	for _, query := range []string{"privatecanary", "firstmarker", "secondmarker"} {
		ids, e := c.Search(ctx, "u1", generation, query)
		if e != nil {
			return e
		}
		if query == "secondmarker" && step != "deleted" {
			if len(ids) != 1 {
				return errors.New("missing edited note")
			}
			body, e := c.Read(ctx, "u1", generation, ids[0])
			if e != nil || string(body) != second {
				return errors.New("edited note mismatch")
			}
		} else if len(ids) != 0 {
			return errors.New("unpublished or obsolete text exposed")
		}
	}
	return nil
}
