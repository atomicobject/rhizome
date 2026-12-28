package readerclient

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/confidential"
	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func testSignerAndKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey, [32]byte) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate ed25519 key: %v", err)
	}
	var vaultKey [32]byte
	_, _ = rand.Read(vaultKey[:])
	return pub, priv, vaultKey
}

func makeAssignment(run, vault, rev, lease string, gen int64, key [32]byte, ct []byte) hosted.Assignment {
	attest, wrap := TestEnvelopes(run, vault, key)
	return hosted.Assignment{
		Run:        run,
		Vault:      vault,
		Revision:   rev,
		Lease:      lease,
		Generation: gen,
		Ciphertext: ct,
		Attest:     attest,
		Wrap:       wrap,
	}
}

func TestBootHelloStateGuardsAndMetrics(t *testing.T) {
	t.Parallel()
	pub, priv, key := testSignerAndKey(t)
	notes := map[string][]byte{
		"q_alpha": []byte("# Alpha\n\nsecret alpha\n"),
		"q_beta":  []byte("# Beta\n\nsecret beta\n"),
		"q_empty": {},
	}
	conn, fake := startFakePooledGuest(t, fakeGuestConfig{
		issuerPub: pub,
		vaultKey:  key,
		notes:     notes,
	})

	bootCtx, cancelBoot := context.WithCancel(context.Background())
	// Seed the preboot timestamp so a fast hello is measurable even on
	// a system with coarse timer resolution.
	guest, err := newClient(bootCtx, conn, priv, clientOptions{prebootStart: time.Now().Add(-time.Second)})
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	defer guest.Close()

	cancelBoot()
	if !guest.Alive() {
		t.Fatal("cancelling boot ctx after New returned must not kill guest")
	}

	fp, ch := guest.Recipient()
	if fp != hex.EncodeToString(fake.pubHash[:]) || ch != hex.EncodeToString(fake.assignCh[:]) {
		t.Fatalf("recipient mismatch: got (%s, %s)", fp, ch)
	}

	if _, err := guest.Request(context.Background(), "u1", "search", "q_alpha", noopAuthorize); !errors.Is(err, ErrState) {
		t.Fatalf("request before Open: got %v, want ErrState", err)
	}

	openCtx, cancelOpen := context.WithCancel(context.Background())
	ct := bytes.Repeat([]byte("synthetic-sealed-v2-"), 200)
	if err := guest.Open(openCtx, makeAssignment("run-1", "alpha", "r1", "lease-1", 1, key, ct), noopAuthorize); err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	cancelOpen()
	if !guest.Alive() {
		t.Fatal("cancelling Open ctx after Open returned must not kill guest")
	}

	m := guest.Metrics()
	if m.Preboot < time.Second || m.Open != 1250*time.Microsecond || m.PeakRSSKiB != 4096 || m.ObjectBytes != 0 {
		t.Fatalf("unexpected metrics: %+v", m)
	}

	if err := guest.Open(context.Background(), makeAssignment("run-1", "alpha", "r1", "lease-1", 1, key, ct), noopAuthorize); !errors.Is(err, ErrState) {
		t.Fatalf("second Open: got %v, want ErrState", err)
	}
	if !guest.Alive() {
		t.Fatal("rejected duplicate Open must not fence already-ready session")
	}

	searchRep, err := guest.Request(context.Background(), "u1", "search", "q_alpha", noopAuthorize)
	if err != nil || len(searchRep.Handles) != 1 {
		t.Fatalf("search q_alpha: rep=%+v err=%v", searchRep, err)
	}
	readRep, err := guest.Request(context.Background(), "u1", "read", searchRep.Handles[0], noopAuthorize)
	if err != nil || !bytes.Equal(readRep.Body, notes["q_alpha"]) {
		t.Fatalf("read q_alpha: body=%q err=%v", readRep.Body, err)
	}

	emptySearch, err := guest.Request(context.Background(), "u1", "search", "q_empty", noopAuthorize)
	if err != nil || len(emptySearch.Handles) != 1 {
		t.Fatalf("search q_empty: rep=%+v err=%v", emptySearch, err)
	}
	emptyRead, err := guest.Request(context.Background(), "u1", "read", emptySearch.Handles[0], noopAuthorize)
	if err != nil || len(emptyRead.Body) != 0 {
		t.Fatalf("read empty note: body=%q err=%v", emptyRead.Body, err)
	}

	if err := guest.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if guest.Alive() {
		t.Fatal("guest must report not alive after Close")
	}
	if _, err := guest.Request(context.Background(), "u1", "search", "q_alpha", noopAuthorize); !errors.Is(err, hosted.ErrDisconnected) || !errors.Is(err, ErrState) {
		t.Fatalf("request after Close: got %v, want ErrDisconnected+ErrState", err)
	}
}

func TestAuthorizationCheckpointsAndRequestIsolation(t *testing.T) {
	t.Parallel()
	pub, priv, key := testSignerAndKey(t)
	notes := map[string][]byte{"q_alpha": []byte("alpha"), "q_beta": []byte("beta")}
	ct := bytes.Repeat([]byte("sealed-"), 64)

	for failOn := 1; failOn <= 6; failOn++ {
		t.Run(fmt.Sprintf("open_checkpoint_%d", failOn), func(t *testing.T) {
			conn, _ := startFakePooledGuest(t, fakeGuestConfig{issuerPub: pub, vaultKey: key, notes: notes})
			guest, err := New(context.Background(), conn, priv)
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			defer guest.Close()

			baseAttest, baseWrap := TestEnvelopes("run-1", "alpha", key)
			var wrapNilSeen bool
			assign := hosted.Assignment{
				Run: "run-1", Vault: "alpha", Revision: "r1", Lease: "lease-1", Generation: 1, Ciphertext: ct,
				Attest: baseAttest,
				Wrap: func(ctx context.Context, doc, chal []byte) ([]byte, error) {
					if chal == nil {
						wrapNilSeen = true
					}
					return baseWrap(ctx, doc, chal)
				},
			}
			calls := 0
			err = guest.Open(context.Background(), assign, func(context.Context) error {
				calls++
				if calls == failOn {
					return hosted.ErrDenied
				}
				return nil
			})
			if !errors.Is(err, hosted.ErrDenied) {
				t.Fatalf("checkpoint %d: got %v, want hosted.ErrDenied", failOn, err)
			}
			if guest.Alive() {
				t.Fatalf("failed Open at checkpoint %d must fence guest (one guest per claim)", failOn)
			}
			if failOn <= 4 && wrapNilSeen {
				t.Fatalf("checkpoint %d failed before vault key release, but Wrap(doc, nil) was called", failOn)
			}
			if err := guest.Open(context.Background(), makeAssignment("run-1", "alpha", "r1", "lease-2", 2, key, ct), noopAuthorize); !errors.Is(err, hosted.ErrDisconnected) {
				t.Fatalf("reusing fenced guest after failed Open: got %v, want ErrDisconnected", err)
			}
		})
	}

	conn, _ := startFakePooledGuest(t, fakeGuestConfig{issuerPub: pub, vaultKey: key, notes: notes})
	guest, err := New(context.Background(), conn, priv)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer guest.Close()
	if err := guest.Open(context.Background(), makeAssignment("run-1", "alpha", "r1", "lease-1", 1, key, ct), noopAuthorize); err != nil {
		t.Fatalf("Open: %v", err)
	}

	if _, err := guest.Request(context.Background(), "u_revoked", "search", "q_alpha", func(context.Context) error {
		return hosted.ErrDenied
	}); !errors.Is(err, hosted.ErrDenied) {
		t.Fatalf("pre-send denial: got %v, want hosted.ErrDenied", err)
	}

	reqCalls := 0
	if _, err := guest.Request(context.Background(), "u_mid", "search", "q_alpha", func(context.Context) error {
		reqCalls++
		if reqCalls == 2 {
			return hosted.ErrStale
		}
		return nil
	}); !errors.Is(err, hosted.ErrStale) || reqCalls != 2 {
		t.Fatalf("post-reply denial: calls=%d err=%v", reqCalls, err)
	}

	rep, err := guest.Request(context.Background(), "u_ok", "search", "q_alpha", noopAuthorize)
	if err != nil || len(rep.Handles) != 1 {
		t.Fatalf("sibling user after isolated denials: rep=%+v err=%v", rep, err)
	}
}

func TestPostAuthorizationDeadlineCancelAndRetirement(t *testing.T) {
	t.Parallel()
	pub, priv, key := testSignerAndKey(t)
	notes := map[string][]byte{"q_alpha": []byte("alpha"), "q_beta": []byte("beta")}
	ct := bytes.Repeat([]byte("sealed-"), 64)

	var clockMu sync.Mutex
	now := time.Now()
	clock := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}

	conn, _ := startFakePooledGuest(t, fakeGuestConfig{issuerPub: pub, vaultKey: key, notes: notes})
	guest, err := newClient(context.Background(), conn, priv, clientOptions{clock: clock})
	if err != nil {
		t.Fatalf("newClient: %v", err)
	}
	defer guest.Close()
	if err := guest.Open(context.Background(), makeAssignment("run-1", "alpha", "r1", "lease-1", 1, key, ct), noopAuthorize); err != nil {
		t.Fatalf("Open: %v", err)
	}

	step := 0
	_, err = guest.Request(context.Background(), "u1", "search", "q_alpha", func(context.Context) error {
		step++
		if step == 2 {
			clockMu.Lock()
			now = now.Add(10 * time.Minute)
			clockMu.Unlock()
		}
		return nil
	})
	if !errors.Is(err, ErrGrantExpired) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("post-auth expiry: got %v, want ErrGrantExpired+DeadlineExceeded", err)
	}

	cancelCtx, cancelFn := context.WithCancel(context.Background())
	step = 0
	_, err = guest.Request(cancelCtx, "u1", "search", "q_alpha", func(context.Context) error {
		step++
		if step == 2 {
			cancelFn()
		}
		return nil
	})
	if !errors.Is(err, ErrCancelled) || !errors.Is(err, context.Canceled) {
		t.Fatalf("post-auth cancel: got %v, want ErrCancelled+Canceled", err)
	}

	rep, err := guest.Request(context.Background(), "u2", "search", "q_beta", noopAuthorize)
	if err != nil || len(rep.Handles) != 1 {
		t.Fatalf("subsequent request after post-auth expiry/cancel: rep=%+v err=%v", rep, err)
	}

	connDup, _ := startFakePooledGuest(t, fakeGuestConfig{issuerPub: pub, vaultKey: key, notes: notes, duplicateReply: 1})
	guestDup, err := New(context.Background(), connDup, priv)
	if err != nil {
		t.Fatalf("New dup: %v", err)
	}
	defer guestDup.Close()
	if err := guestDup.Open(context.Background(), makeAssignment("run-1", "alpha", "r1", "lease-1", 1, key, ct), noopAuthorize); err != nil {
		t.Fatalf("Open dup: %v", err)
	}
	dupStep := 0
	_, err = guestDup.Request(context.Background(), "u1", "search", "q_alpha", func(context.Context) error {
		dupStep++
		if dupStep == 2 {
			deadline := time.Now().Add(2 * time.Second)
			for guestDup.Alive() && time.Now().Before(deadline) {
				time.Sleep(5 * time.Millisecond)
			}
		}
		return nil
	})
	if !errors.Is(err, hosted.ErrDisconnected) || !errors.Is(err, ErrState) {
		t.Fatalf("duplicate reply during post-auth: got %v, want ErrDisconnected+ErrState", err)
	}
	if guestDup.Alive() {
		t.Fatal("duplicate reply must fence session")
	}
}

func TestTamperedProofAndFingerprintSwapBlockVaultKey(t *testing.T) {
	t.Parallel()
	pub, priv, key := testSignerAndKey(t)
	notes := map[string][]byte{"q_alpha": []byte("alpha")}
	ct := bytes.Repeat([]byte("sealed-"), 64)

	conn, _ := startFakePooledGuest(t, fakeGuestConfig{issuerPub: pub, vaultKey: key, notes: notes, tamperProof: true})
	guest, err := New(context.Background(), conn, priv)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer guest.Close()

	baseAttest, baseWrap := TestEnvelopes("run-1", "alpha", key)
	var wrapCount int
	var wrapNil bool
	assign := hosted.Assignment{
		Run: "run-1", Vault: "alpha", Revision: "r1", Lease: "lease-1", Generation: 1, Ciphertext: ct,
		Attest: baseAttest,
		Wrap: func(ctx context.Context, doc, chal []byte) ([]byte, error) {
			wrapCount++
			if chal == nil {
				wrapNil = true
			}
			return baseWrap(ctx, doc, chal)
		},
	}
	if err := guest.Open(context.Background(), assign, noopAuthorize); !errors.Is(err, ErrAuthentication) {
		t.Fatalf("tampered proof: got %v, want ErrAuthentication", err)
	}
	if wrapCount != 1 || wrapNil {
		t.Fatalf("tampered proof must not release vault key: wrapCount=%d wrapNil=%v", wrapCount, wrapNil)
	}

	conn2, _ := startFakePooledGuest(t, fakeGuestConfig{issuerPub: pub, vaultKey: key, notes: notes, swapAttestPub: true})
	guest2, err := New(context.Background(), conn2, priv)
	if err != nil {
		t.Fatalf("New swap: %v", err)
	}
	defer guest2.Close()
	if err := guest2.Open(context.Background(), makeAssignment("run-1", "alpha", "r1", "lease-1", 1, key, ct), noopAuthorize); !errors.Is(err, ErrAuthentication) {
		t.Fatalf("swapped attest public key: got %v, want ErrAuthentication", err)
	}
}

func TestOutOfOrderMultiplexErrorIsolationAndCancelSlotHold(t *testing.T) {
	t.Parallel()
	pub, priv, key := testSignerAndKey(t)
	notes := map[string][]byte{"q_alpha": []byte("alpha"), "q_beta": []byte("beta")}
	ct := bytes.Repeat([]byte("sealed-"), 64)

	conn, _ := startFakePooledGuest(t, fakeGuestConfig{issuerPub: pub, vaultKey: key, notes: notes, reorderPair: [2]uint64{1, 2}})
	guest, err := New(context.Background(), conn, priv)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer guest.Close()
	if err := guest.Open(context.Background(), makeAssignment("run-1", "alpha", "r1", "lease-1", 1, key, ct), noopAuthorize); err != nil {
		t.Fatalf("Open: %v", err)
	}

	var wg sync.WaitGroup
	res := make([]hosted.Reply, 2)
	errs := make([]error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		res[0], errs[0] = guest.Request(context.Background(), "u1", "search", "q_alpha", noopAuthorize)
	}()
	time.Sleep(15 * time.Millisecond)
	go func() {
		defer wg.Done()
		res[1], errs[1] = guest.Request(context.Background(), "u2", "search", "q_beta", noopAuthorize)
	}()
	wg.Wait()
	if errs[0] != nil || errs[1] != nil || len(res[0].Handles) != 1 || len(res[1].Handles) != 1 || res[0].Handles[0] == res[1].Handles[0] {
		t.Fatalf("reordered replies failed: res=%+v errs=%v", res, errs)
	}

	if _, err := guest.Request(context.Background(), "u1", "read", "n_stale", noopAuthorize); !errors.Is(err, hosted.ErrRemoved) || !errors.Is(err, ErrStaleHandle) {
		t.Fatalf("stale handle: got %v, want ErrRemoved+ErrStaleHandle", err)
	}
	var gerr *GuestError
	if _, err := guest.Request(context.Background(), "u1", "search", "__invalid_query__", noopAuthorize); !errors.As(err, &gerr) || gerr.Code != "invalid_query" {
		t.Fatalf("invalid query: got %v, want GuestError(invalid_query)", err)
	}
	if _, err := guest.Request(context.Background(), "u1", "search", "__expired__", noopAuthorize); !errors.Is(err, ErrGrantExpired) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("guest grant_expired: got %v, want ErrGrantExpired+DeadlineExceeded", err)
	}
	if rep, err := guest.Request(context.Background(), "u1", "search", "q_alpha", noopAuthorize); err != nil || len(rep.Handles) != 1 {
		t.Fatalf("session broken after isolated inner errors: rep=%+v err=%v", rep, err)
	}

	blocked := make(chan struct{})
	cancelSeen := make(chan struct{})
	connHold, _ := startFakePooledGuest(t, fakeGuestConfig{
		issuerPub: pub, vaultKey: key, notes: notes,
		beforeExec: func(seq uint64, _, _ string, cancelCh <-chan struct{}) {
			if seq == 1 {
				select {
				case <-cancelCh:
					close(cancelSeen)
				case <-time.After(2 * time.Second):
				}
				select {
				case <-blocked:
				case <-time.After(2 * time.Second):
				}
			}
		},
	})
	guestHold, err := newClient(context.Background(), connHold, priv, clientOptions{
		maxConcurrent: 1,
		grantTTL:      100 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("newClient hold: %v", err)
	}
	defer guestHold.Close()
	if err := guestHold.Open(context.Background(), makeAssignment("run-1", "alpha", "r1", "lease-1", 1, key, ct), noopAuthorize); err != nil {
		t.Fatalf("Open hold: %v", err)
	}

	if _, err := guestHold.Request(context.Background(), "u1", "search", "q_alpha", noopAuthorize); !errors.Is(err, ErrGrantExpired) {
		t.Fatalf("implicit grantTTL timeout: got %v, want ErrGrantExpired", err)
	}
	select {
	case <-cancelSeen:
	case <-time.After(2 * time.Second):
		t.Fatal("guest never observed encrypted cancel frame")
	}
	qCtx, qCancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	_, err = guestHold.Request(qCtx, "u2", "search", "q_beta", noopAuthorize)
	qCancel()
	if !errors.Is(err, ErrGrantExpired) {
		t.Fatalf("queued request while cancelled slot held: got %v, want ErrGrantExpired", err)
	}
	close(blocked)

	guestHold.mu.Lock()
	guestHold.grantTTL = 3 * time.Second
	guestHold.mu.Unlock()
	if rep, err := guestHold.Request(context.Background(), "u2", "search", "q_beta", noopAuthorize); err != nil || len(rep.Handles) != 1 {
		t.Fatalf("request after cancelled reply freed slot: rep=%+v err=%v", rep, err)
	}
}

func TestTamperedCancelledAndActiveReplyAndWrongRevisionFenceSession(t *testing.T) {
	t.Parallel()
	pub, priv, key := testSignerAndKey(t)
	notes := map[string][]byte{"q_alpha": []byte("alpha")}
	ct := bytes.Repeat([]byte("sealed-"), 64)

	releaseTC := make(chan struct{})
	connTC, _ := startFakePooledGuest(t, fakeGuestConfig{
		issuerPub: pub, vaultKey: key, notes: notes, tamperReplySeq: 1,
		beforeExec: func(seq uint64, _, _ string, _ <-chan struct{}) {
			if seq == 1 {
				<-releaseTC
			}
		},
	})
	guestTC, err := New(context.Background(), connTC, priv)
	if err != nil {
		t.Fatalf("New tc: %v", err)
	}
	defer guestTC.Close()
	if err := guestTC.Open(context.Background(), makeAssignment("run-1", "alpha", "r1", "lease-1", 1, key, ct), noopAuthorize); err != nil {
		t.Fatalf("Open tc: %v", err)
	}
	tCtx, tCancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	_, err = guestTC.Request(tCtx, "u1", "search", "q_alpha", noopAuthorize)
	tCancel()
	if !errors.Is(err, ErrGrantExpired) {
		t.Fatalf("expected timeout before tamper release: %v", err)
	}
	close(releaseTC)
	deadline := time.Now().Add(2 * time.Second)
	for guestTC.Alive() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if guestTC.Alive() {
		t.Fatal("tampered reply for cancelled seq must still fence session")
	}

	connBad, _ := startFakePooledGuest(t, fakeGuestConfig{issuerPub: pub, vaultKey: key, notes: notes, tamperReplySeq: 1})
	guestBad, err := New(context.Background(), connBad, priv)
	if err != nil {
		t.Fatalf("New bad: %v", err)
	}
	defer guestBad.Close()
	if err := guestBad.Open(context.Background(), makeAssignment("run-1", "alpha", "r1", "lease-1", 1, key, ct), noopAuthorize); err != nil {
		t.Fatalf("Open bad: %v", err)
	}
	if _, err := guestBad.Request(context.Background(), "u1", "search", "q_alpha", noopAuthorize); !errors.Is(err, ErrStaleReply) || !errors.Is(err, hosted.ErrDisconnected) {
		t.Fatalf("tampered active reply: got %v, want ErrStaleReply+ErrDisconnected", err)
	}
	if guestBad.Alive() {
		t.Fatal("tampered active reply must mark guest not alive immediately")
	}

	connRev, _ := startFakePooledGuest(t, fakeGuestConfig{issuerPub: pub, vaultKey: key, notes: notes, wrongRevisionSeq: 1})
	guestRev, err := New(context.Background(), connRev, priv)
	if err != nil {
		t.Fatalf("New rev: %v", err)
	}
	defer guestRev.Close()
	if err := guestRev.Open(context.Background(), makeAssignment("run-1", "alpha", "r1", "lease-1", 1, key, ct), noopAuthorize); err != nil {
		t.Fatalf("Open rev: %v", err)
	}
	if _, err := guestRev.Request(context.Background(), "u1", "search", "q_alpha", noopAuthorize); !errors.Is(err, ErrStaleReply) || !errors.Is(err, hosted.ErrDisconnected) {
		t.Fatalf("wrong revision reply: got %v, want ErrStaleReply+ErrDisconnected", err)
	}
}

type partialStream struct {
	inner     io.ReadWriteCloser
	maxChunk  int
	blockOnW  atomic.Bool
	writeHit  chan struct{}
	closeCh   chan struct{}
	closeOnce sync.Once
}

func (p *partialStream) Read(b []byte) (int, error) {
	if p.maxChunk > 0 && len(b) > p.maxChunk {
		b = b[:p.maxChunk]
	}
	return p.inner.Read(b)
}

func (p *partialStream) Write(b []byte) (int, error) {
	if p.blockOnW.Load() {
		select {
		case p.writeHit <- struct{}{}:
		default:
		}
		<-p.closeCh
		return 0, io.ErrClosedPipe
	}
	if p.maxChunk > 0 && len(b) > p.maxChunk {
		b = b[:p.maxChunk]
	}
	return p.inner.Write(b)
}

func (p *partialStream) Close() error {
	p.closeOnce.Do(func() { close(p.closeCh) })
	return p.inner.Close()
}

func TestNoDeadlockOnEarlyOpenRejectPartialWritesAndClose(t *testing.T) {
	t.Parallel()
	pub, priv, key := testSignerAndKey(t)
	notes := map[string][]byte{"q_alpha": []byte("alpha")}

	largeCT := bytes.Repeat([]byte("A"), 2*1024*1024)
	connReject, _ := startFakePooledGuest(t, fakeGuestConfig{
		issuerPub: pub, vaultKey: key, notes: notes, rejectOpenEarly: true,
	})
	guestReject, err := New(context.Background(), connReject, priv)
	if err != nil {
		t.Fatalf("New reject: %v", err)
	}
	defer guestReject.Close()
	var gerr *GuestError
	if err := guestReject.Open(context.Background(), makeAssignment("run-1", "alpha", "r1", "lease-1", 1, key, largeCT), noopAuthorize); !errors.As(err, &gerr) || gerr.Code != "snapshot_error" {
		t.Fatalf("early open rejection: got %v, want GuestError(snapshot_error)", err)
	}

	conn, _ := startFakePooledGuest(t, fakeGuestConfig{issuerPub: pub, vaultKey: key, notes: notes})
	ps := &partialStream{
		inner:    conn,
		maxChunk: 7,
		writeHit: make(chan struct{}, 1),
		closeCh:  make(chan struct{}),
	}
	guest, err := New(context.Background(), ps, priv)
	if err != nil {
		t.Fatalf("New partial: %v", err)
	}
	ct := bytes.Repeat([]byte("partial-"), 32)
	if err := guest.Open(context.Background(), makeAssignment("run-1", "alpha", "r1", "lease-1", 1, key, ct), noopAuthorize); err != nil {
		t.Fatalf("Open partial: %v", err)
	}
	if rep, err := guest.Request(context.Background(), "u1", "search", "q_alpha", noopAuthorize); err != nil || len(rep.Handles) != 1 {
		t.Fatalf("partial search: rep=%+v err=%v", rep, err)
	}

	ps.blockOnW.Store(true)
	reqDone := make(chan error, 1)
	go func() {
		_, err := guest.Request(context.Background(), "u1", "search", "q_alpha", noopAuthorize)
		reqDone <- err
	}()
	select {
	case <-ps.writeHit:
	case <-time.After(2 * time.Second):
		t.Fatal("blocked write never started")
	}

	closeDone := make(chan error, 1)
	go func() {
		closeDone <- guest.Close()
	}()
	select {
	case <-closeDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Close deadlocked while a write was blocked")
	}
	select {
	case err := <-reqDone:
		if !errors.Is(err, hosted.ErrDisconnected) {
			t.Fatalf("blocked write after Close: got %v, want hosted.ErrDisconnected", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("blocked Request did not return after Close")
	}
}

func TestMalformedFramesAndBootContextCancellation(t *testing.T) {
	t.Parallel()
	_, priv, _ := testSignerAndKey(t)

	c1, s1 := net.Pipe()
	defer s1.Close()
	bootCtx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	if _, err := New(bootCtx, c1, priv); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("stalled hello with boot deadline: got %v, want DeadlineExceeded", err)
	}

	malformedPayloads := []struct {
		name string
		raw  []byte
	}{
		{"empty_frame", []byte{0, 0, 0, 0}},
		{"oversized_control_frame", func() []byte {
			var hdr [4]byte
			binary.BigEndian.PutUint32(hdr[:], uint32(MaxControlFrameBytes+1))
			return hdr[:]
		}()},
		{"non_object_json", mustEncodeFrame(t, []byte(`[1,2,3]`))},
		{"duplicate_keys", mustEncodeFrame(t, []byte(`{"v":2,"v":2,"op":"hello","ok":true}`))},
		{"trailing_json", mustEncodeFrame(t, []byte(`{"v":2,"op":"hello","ok":true}{}`))},
		{"wrong_version", mustEncodeFrame(t, []byte(`{"v":1,"op":"hello","ok":true,"fingerprint":"`+string(bytes.Repeat([]byte("a"), 64))+`","challenge":"`+string(bytes.Repeat([]byte("b"), 64))+`"}`))},
		{"uppercase_hex", mustEncodeFrame(t, []byte(`{"v":2,"op":"hello","ok":true,"fingerprint":"`+string(bytes.Repeat([]byte("A"), 64))+`","challenge":"`+string(bytes.Repeat([]byte("b"), 64))+`"}`))},
		{"non_bool_ok", mustEncodeFrame(t, []byte(`{"v":2,"op":"hello","ok":1,"fingerprint":"`+string(bytes.Repeat([]byte("a"), 64))+`","challenge":"`+string(bytes.Repeat([]byte("b"), 64))+`"}`))},
	}
	for _, tc := range malformedPayloads {
		t.Run(tc.name, func(t *testing.T) {
			clientEnd, serverEnd := net.Pipe()
			go func() {
				_, _ = serverEnd.Write(tc.raw)
				_ = serverEnd.Close()
			}()
			_, err := New(context.Background(), clientEnd, priv)
			_ = clientEnd.Close()
			if err == nil || !errors.Is(err, ErrProtocol) {
				t.Fatalf("malformed hello %s: got %v, want ErrProtocol", tc.name, err)
			}
		})
	}
}

func startRealGuest(
	t *testing.T,
	priv ed25519.PrivateKey,
	before func(context.Context, uint64, string, string),
	onC2G func([]byte, bool) ([][]byte, bool),
	onG2C func([]byte) ([][]byte, bool),
) (*Client, *maliciousRelayProxy) {
	t.Helper()
	return startConfiguredGuest(t, priv, confidential.PooledGuestConfig{OnBeforeExec: before}, onC2G, onG2C)
}

func startConfiguredGuest(
	t *testing.T,
	priv ed25519.PrivateKey,
	cfg confidential.PooledGuestConfig,
	onC2G func([]byte, bool) ([][]byte, bool),
	onG2C func([]byte) ([][]byte, bool),
) (*Client, *maliciousRelayProxy) {
	t.Helper()
	cfg.Issuer = priv.Public().(ed25519.PublicKey)
	cfg.Recipient = newInProcessTestRecipient(t)
	cfg.TmpDir = t.TempDir()
	cfg.VerifyScratch = func(string) error { return nil }
	pg, err := confidential.NewPooledGuest(cfg)
	if err != nil {
		t.Fatalf("NewPooledGuest: %v", err)
	}
	guestConn, relayConn := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = pg.ServeStdio(ctx, guestConn, guestConn)
		_ = guestConn.Close()
	}()
	proxy := startMaliciousRelayProxy(relayConn, onC2G, onG2C)
	t.Cleanup(func() {
		cancel()
		proxy.close()
		_ = guestConn.Close()
		<-done
		_ = pg.Close()
	})
	guest, err := New(context.Background(), proxy.clientStream, priv)
	if err != nil {
		t.Fatalf("New over real pooled guest: %v", err)
	}
	t.Cleanup(func() { _ = guest.Close() })
	return guest.(*Client), proxy
}

func TestInProcessRealConfidentialPooledGuestAndMaliciousRelay(t *testing.T) {
	t.Parallel()
	_, priv, _ := testSignerAndKey(t)
	cli := buildTestCLI(t)
	vaultKey, ctA1, probes := buildTestSnapshot(t, cli, "alpha", "r1", 8)

	guest, proxy := startRealGuest(t, priv, nil, nil, nil)
	if err := guest.Open(context.Background(), makeAssignment("inproc-run", "alpha", "r1", "lease-1", 1, vaultKey, ctA1), noopAuthorize); err != nil {
		t.Fatalf("Open real confidential.PooledGuest: %v", err)
	}

	c2g, _ := proxy.snapshotCaptured()
	foundRaw := false
	for _, f := range c2g {
		if bytes.Equal(f, ctA1) {
			foundRaw = true
			break
		}
	}
	if !foundRaw {
		t.Fatal("raw ciphertext frame was not streamed verbatim to pooled guest")
	}

	var wg sync.WaitGroup
	errCh := make(chan error, 8)
	for i := range 8 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			p := probes[idx%len(probes)]
			rep, err := guest.Request(context.Background(), fmt.Sprintf("u%d", idx), "search", p.query, noopAuthorize)
			if err != nil || len(rep.Handles) != 1 {
				errCh <- fmt.Errorf("worker %d search: rep=%+v err=%v", idx, rep, err)
				return
			}
			bodyRep, err := guest.Request(context.Background(), fmt.Sprintf("u%d", idx), "read", rep.Handles[0], noopAuthorize)
			if err != nil || !bytes.Equal(bodyRep.Body, p.body) {
				errCh <- fmt.Errorf("worker %d read mismatch: err=%v", idx, err)
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatal(err)
	}

	c2g, g2c := proxy.snapshotCaptured()
	canaries := [][]byte{[]byte(probes[0].query), []byte(`"u0"`), []byte("Synthetic Note 00000")}
	for _, frame := range append(c2g, g2c...) {
		if bytes.Equal(frame, ctA1) {
			continue
		}
		for _, canary := range canaries {
			if bytes.Contains(frame, canary) {
				t.Fatalf("plaintext canary %q leaked in wire frame", canary)
			}
		}
	}

	var reqFrame []byte
	for _, f := range c2g {
		if bytes.Equal(f, ctA1) {
			continue
		}
		if obj, err := parseStrictJSONObject(f); err == nil {
			if op, _ := obj.reqString("op"); op == "request" {
				reqFrame = f
				break
			}
		}
	}
	if reqFrame == nil {
		t.Fatal("expected captured encrypted request frame")
	}
	_ = proxy.injectToGuest(reqFrame)
	deadline := time.Now().Add(3 * time.Second)
	for guest.Alive() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if guest.Alive() {
		t.Fatal("replayed request frame must fence real pooled guest and client")
	}

	guestTB, _ := startRealGuest(t, priv, nil, func(frame []byte, isRaw bool) ([][]byte, bool) {
		if isRaw {
			mut := append([]byte(nil), frame...)
			mut[len(mut)/2] ^= 0xFF
			return [][]byte{mut}, true
		}
		return [][]byte{frame}, true
	}, nil)
	var gerr *GuestError
	if err := guestTB.Open(context.Background(), makeAssignment("inproc-tb", "alpha", "r1", "lease-2", 1, vaultKey, ctA1), noopAuthorize); !errors.As(err, &gerr) || gerr.Code != "snapshot_error" {
		t.Fatalf("tampered raw body: got %v, want GuestError(snapshot_error)", err)
	}

	guestCH, _ := startRealGuest(t, priv, nil, nil, func(frame []byte) ([][]byte, bool) {
		var m map[string]any
		if json.Unmarshal(frame, &m) == nil && m["op"] == "hello" {
			ch := m["challenge"].(string)
			if ch[0] == '0' {
				m["challenge"] = "1" + ch[1:]
			} else {
				m["challenge"] = "0" + ch[1:]
			}
			b, _ := json.Marshal(m)
			return [][]byte{b}, true
		}
		return [][]byte{frame}, true
	})
	if err := guestCH.Open(context.Background(), makeAssignment("inproc-ch", "alpha", "r1", "lease-3", 1, vaultKey, ctA1), noopAuthorize); !errors.Is(err, ErrAuthentication) {
		t.Fatalf("tampered hello challenge: got %v, want ErrAuthentication", err)
	}

	guestEOF, proxyEOF := startRealGuest(t, priv, nil, nil, nil)
	if err := guestEOF.Open(context.Background(), makeAssignment("inproc-eof", "alpha", "r1", "lease-4", 1, vaultKey, ctA1), noopAuthorize); err != nil {
		t.Fatalf("Open eof: %v", err)
	}
	proxyEOF.dropClientSide()
	deadline = time.Now().Add(2 * time.Second)
	for guestEOF.Alive() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if guestEOF.Alive() {
		t.Fatal("mid-session EOF must fence client")
	}
}

func mustEncodeFrame(t *testing.T, payload []byte) []byte {
	t.Helper()
	b, err := EncodeFrame(payload, MaxObjectBytes)
	if err != nil {
		t.Fatalf("EncodeFrame: %v", err)
	}
	return b
}

func TestInvalidInputsAndOpenContextCancellation(t *testing.T) {
	t.Parallel()
	pub, priv, key := testSignerAndKey(t)

	if _, err := New(context.Background(), nil, priv); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("New nil stream: got %v, want ErrInvalidInput", err)
	}
	c0, s0 := net.Pipe()
	defer c0.Close()
	defer s0.Close()
	if _, err := New(context.Background(), c0, ed25519.PrivateKey("short")); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("New short signer: got %v, want ErrInvalidInput", err)
	}

	if _, err := StartDocker(context.Background(), "", "img", priv); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("StartDocker empty artifactsDir: got %v, want ErrInvalidInput", err)
	}
	if _, err := StartDocker(context.Background(), t.TempDir(), "-badflag", priv); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("StartDocker flag-prefixed image: got %v, want ErrInvalidInput", err)
	}
	if _, err := StartDocker(context.Background(), t.TempDir(), "img", priv); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("StartDocker missing relay binary: got %v, want ErrInvalidInput", err)
	}
	if _, err := StartDocker(context.Background(), t.TempDir(), "img", ed25519.PrivateKey("short")); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("StartDocker short signer: got %v, want ErrInvalidInput", err)
	}

	clientConn, serverConn := net.Pipe()
	go func() {
		defer serverConn.Close()
		_ = writeJSONFrame(serverConn, map[string]any{
			"v":           2,
			"op":          "hello",
			"ok":          true,
			"fingerprint": string(bytes.Repeat([]byte("a"), 64)),
			"challenge":   string(bytes.Repeat([]byte("b"), 64)),
		})
		_, _ = readFrame(serverConn, MaxControlFrameBytes)
		time.Sleep(5 * time.Second)
	}()
	guestStall, err := New(context.Background(), clientConn, priv)
	if err != nil {
		t.Fatalf("New stall: %v", err)
	}
	defer guestStall.Close()

	badAssign := makeAssignment("bad/run", "alpha", "r1", "lease-1", 1, key, []byte("ct"))
	if err := guestStall.Open(context.Background(), badAssign, noopAuthorize); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("Open bad label: got %v, want ErrInvalidInput", err)
	}
	negGen := makeAssignment("run-1", "alpha", "r1", "lease-1", -1, key, []byte("ct"))
	if err := guestStall.Open(context.Background(), negGen, noopAuthorize); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("Open negative generation: got %v, want ErrInvalidInput", err)
	}
	emptyCT := makeAssignment("run-1", "alpha", "r1", "lease-1", 1, key, nil)
	if err := guestStall.Open(context.Background(), emptyCT, noopAuthorize); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("Open empty ciphertext: got %v, want ErrInvalidInput", err)
	}
	if !guestStall.Alive() {
		t.Fatal("input validation failures must not fence guest")
	}

	openCtx, openCancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer openCancel()
	if err := guestStall.Open(openCtx, makeAssignment("run-1", "alpha", "r1", "lease-1", 1, key, []byte("ct")), noopAuthorize); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("stalled Open deadline: got %v, want DeadlineExceeded", err)
	}
	if guestStall.Alive() {
		t.Fatal("timed-out Open must fence guest")
	}

	conn, _ := startFakePooledGuest(t, fakeGuestConfig{issuerPub: pub, vaultKey: key, notes: map[string][]byte{"q": []byte("b")}})
	guest, err := New(context.Background(), conn, priv)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer guest.Close()
	if err := guest.Open(context.Background(), makeAssignment("run-1", "alpha", "r1", "lease-1", 1, key, []byte("ct")), noopAuthorize); err != nil {
		t.Fatalf("Open: %v", err)
	}
	if _, err := guest.Request(context.Background(), "u1", "search", "q", nil); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("Request nil authorize: got %v, want ErrInvalidInput", err)
	}
	if _, err := guest.Request(context.Background(), "../bad", "search", "q", noopAuthorize); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("Request bad subject: got %v, want ErrInvalidInput", err)
	}
	if _, err := guest.Request(context.Background(), "u1", "delete", "q", noopAuthorize); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("Request bad op: got %v, want ErrInvalidInput", err)
	}
	if _, err := guest.Request(context.Background(), "u1", "search", "   ", noopAuthorize); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("Request blank query: got %v, want ErrInvalidInput", err)
	}
}
