package readerclient

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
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

type controlledWriteStream struct {
	inner io.ReadWriteCloser

	mu               sync.Mutex
	blockEnabled     bool
	allowBytes       int
	returnNilOnClose bool
	writeBlocked     chan struct{}
	releaseCh        chan struct{}

	closeOnce  sync.Once
	closeCh    chan struct{}
	closed     atomic.Bool
	closeCount atomic.Int32
}

func newControlledWriteStream(inner io.ReadWriteCloser) *controlledWriteStream {
	return &controlledWriteStream{
		inner:   inner,
		closeCh: make(chan struct{}),
	}
}

func (s *controlledWriteStream) armBlock(allowBytes int, returnNilOnClose bool) (writeBlocked <-chan struct{}, release func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.blockEnabled = true
	s.allowBytes = allowBytes
	s.returnNilOnClose = returnNilOnClose
	s.writeBlocked = make(chan struct{}, 1)
	s.releaseCh = make(chan struct{})
	var releaseOnce sync.Once
	relCh := s.releaseCh
	return s.writeBlocked, func() {
		releaseOnce.Do(func() {
			s.mu.Lock()
			s.blockEnabled = false
			s.mu.Unlock()
			close(relCh)
		})
	}
}

func (s *controlledWriteStream) Read(p []byte) (int, error) {
	return s.inner.Read(p)
}

func (s *controlledWriteStream) Write(p []byte) (int, error) {
	written := 0
	for len(p) > 0 {
		s.mu.Lock()
		blocked := s.blockEnabled
		allow := s.allowBytes
		hitCh := s.writeBlocked
		relCh := s.releaseCh
		retNil := s.returnNilOnClose
		if blocked && allow > 0 {
			take := min(allow, len(p))
			s.allowBytes -= take
			s.mu.Unlock()
			n, err := s.inner.Write(p[:take])
			written += n
			if err != nil {
				return written, err
			}
			p = p[n:]
			continue
		}
		s.mu.Unlock()

		if blocked {
			select {
			case hitCh <- struct{}{}:
			default:
			}
			select {
			case <-relCh:
				continue
			case <-s.closeCh:
				if retNil {
					return written + len(p), nil
				}
				return written, io.ErrClosedPipe
			}
		}

		n, err := s.inner.Write(p)
		written += n
		return written, err
	}
	return written, nil
}

func (s *controlledWriteStream) Close() error {
	s.closed.Store(true)
	s.closeCount.Add(1)
	s.closeOnce.Do(func() {
		close(s.closeCh)
	})
	return s.inner.Close()
}

func startRealGuestWithStream(
	t *testing.T,
	priv ed25519.PrivateKey,
	before func(context.Context, uint64, string, string),
	opts clientOptions,
) (*Client, *controlledWriteStream) {
	t.Helper()
	rec := newInProcessTestRecipient(t)
	pg, err := confidential.NewPooledGuest(confidential.PooledGuestConfig{
		Issuer:        priv.Public().(ed25519.PublicKey),
		OnBeforeExec:  before,
		Recipient:     rec,
		TmpDir:        t.TempDir(),
		VerifyScratch: func(string) error { return nil },
	})
	if err != nil {
		t.Fatalf("NewPooledGuest: %v", err)
	}
	clientConn, guestConn := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = pg.ServeStdio(ctx, guestConn, guestConn)
		_ = guestConn.Close()
	}()
	stream := newControlledWriteStream(clientConn)
	t.Cleanup(func() {
		cancel()
		_ = stream.Close()
		_ = guestConn.Close()
		<-done
		_ = pg.Close()
	})
	c, err := newClient(context.Background(), stream, priv, opts)
	if err != nil {
		t.Fatalf("newClient over real pooled guest: %v", err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c, stream
}

func waitErr(t *testing.T, ch <-chan error, label string) error {
	t.Helper()
	select {
	case err := <-ch:
		return err
	case <-time.After(2 * time.Second):
		t.Fatalf("%s did not return promptly", label)
		return nil
	}
}

func waitSignal(t *testing.T, ch <-chan struct{}, label string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatalf("%s did not occur promptly", label)
	}
}

// waitWriteIdle waits for an in-flight frame write to release the write lock.
// The guest can read a request before the client's write returns, and a cancel
// in that window fences the session instead of sending a cancel frame.
func waitWriteIdle(t *testing.T, c *Client, label string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := c.acquireWrite(ctx); err != nil {
		t.Fatalf("%s did not finish: %v", label, err)
	}
	c.releaseWrite()
}

func TestBlockedRequestWriteDeadlineLogoutAndAmbiguousWrite(t *testing.T) {
	pub, priv, key := testSignerAndKey(t)
	notes := map[string][]byte{"q_alpha": []byte("alpha")}
	ct := bytes.Repeat([]byte("sealed-"), 64)

	openClient := func(t *testing.T, opts clientOptions) (*Client, *controlledWriteStream) {
		t.Helper()
		conn, _ := startFakePooledGuest(t, fakeGuestConfig{issuerPub: pub, vaultKey: key, notes: notes})
		stream := newControlledWriteStream(conn)
		c, err := newClient(context.Background(), stream, priv, opts)
		if err != nil {
			t.Fatalf("newClient: %v", err)
		}
		if err := c.Open(context.Background(), makeAssignment("run-1", "alpha", "r1", "lease-1", 1, key, ct), noopAuthorize); err != nil {
			t.Fatalf("Open: %v", err)
		}
		if rep, err := c.Request(context.Background(), "u1", "search", "q_alpha", noopAuthorize); err != nil || len(rep.Handles) != 1 {
			t.Fatalf("baseline request: rep=%+v err=%v", rep, err)
		}
		return c, stream
	}

	t.Run("implicit_grant_ttl_on_blocked_write_retires_stream", func(t *testing.T) {
		c, stream := openClient(t, clientOptions{grantTTL: 50 * time.Millisecond})
		writeBlocked, _ := stream.armBlock(0, false)

		errCh := make(chan error, 1)
		go func() {
			_, err := c.Request(context.Background(), "u1", "search", "q_alpha", noopAuthorize)
			errCh <- err
		}()
		waitSignal(t, writeBlocked, "blocked grantTTL request write")

		err := waitErr(t, errCh, "blocked grantTTL request")
		if !errors.Is(err, hosted.ErrDisconnected) || !errors.Is(err, ErrGrantExpired) || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("blocked grantTTL write: got %v, want ErrDisconnected+ErrGrantExpired+DeadlineExceeded", err)
		}
		if c.Alive() || !stream.closed.Load() {
			t.Fatalf("grantTTL write timeout must retire stream: alive=%v closed=%v", c.Alive(), stream.closed.Load())
		}
		closeCh := make(chan error, 1)
		go func() { closeCh <- c.Close() }()
		_ = waitErr(t, closeCh, "Close after blocked grantTTL write")
	})

	t.Run("deadline_after_partial_write_retires_stream", func(t *testing.T) {
		c, stream := openClient(t, clientOptions{})
		writeBlocked, _ := stream.armBlock(6, false) // 4-byte header + 2 payload bytes, then stall.

		reqCtx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
		defer cancel()
		errCh := make(chan error, 1)
		go func() {
			_, err := c.Request(reqCtx, "u1", "search", "q_alpha", noopAuthorize)
			errCh <- err
		}()
		waitSignal(t, writeBlocked, "blocked partial request write")

		err := waitErr(t, errCh, "blocked request deadline")
		if !errors.Is(err, hosted.ErrDisconnected) || !errors.Is(err, ErrGrantExpired) || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("blocked partial write deadline: got %v, want ErrDisconnected+ErrGrantExpired+DeadlineExceeded", err)
		}
		if c.Alive() || !stream.closed.Load() {
			t.Fatalf("partial write timeout must retire stream: alive=%v closed=%v", c.Alive(), stream.closed.Load())
		}
		if _, err := c.Request(context.Background(), "u2", "search", "q_alpha", noopAuthorize); !errors.Is(err, hosted.ErrDisconnected) {
			t.Fatalf("follow-up request after retired write: got %v, want ErrDisconnected", err)
		}
		closeCh := make(chan error, 1)
		go func() { closeCh <- c.Close() }()
		_ = waitErr(t, closeCh, "Close after blocked partial write")
	})

	t.Run("logout_cancel_while_write_blocked_retires_stream", func(t *testing.T) {
		c, stream := openClient(t, clientOptions{})
		writeBlocked, _ := stream.armBlock(0, false)

		logoutCtx, logout := context.WithCancel(context.Background())
		errCh := make(chan error, 1)
		go func() {
			_, err := c.Request(logoutCtx, "u1", "search", "q_alpha", noopAuthorize)
			errCh <- err
		}()
		waitSignal(t, writeBlocked, "blocked request write")
		logout()

		err := waitErr(t, errCh, "blocked request logout")
		if !errors.Is(err, hosted.ErrDisconnected) || !errors.Is(err, ErrCancelled) || !errors.Is(err, context.Canceled) {
			t.Fatalf("blocked write logout: got %v, want ErrDisconnected+ErrCancelled+Canceled", err)
		}
		if c.Alive() || !stream.closed.Load() {
			t.Fatalf("cancelled blocked write must retire stream: alive=%v closed=%v", c.Alive(), stream.closed.Load())
		}
		closeCh := make(chan error, 1)
		go func() { closeCh <- c.Close() }()
		_ = waitErr(t, closeCh, "Close after logout on blocked write")
	})

	t.Run("ambiguous_write_completing_on_close_fails_closed", func(t *testing.T) {
		c, stream := openClient(t, clientOptions{})
		writeBlocked, _ := stream.armBlock(0, true)

		logoutCtx, logout := context.WithCancel(context.Background())
		errCh := make(chan error, 1)
		go func() {
			_, err := c.Request(logoutCtx, "u1", "search", "q_alpha", noopAuthorize)
			errCh <- err
		}()
		waitSignal(t, writeBlocked, "ambiguous blocked write")
		logout()

		err := waitErr(t, errCh, "ambiguous write logout")
		if !errors.Is(err, hosted.ErrDisconnected) || !errors.Is(err, ErrCancelled) || !errors.Is(err, context.Canceled) {
			t.Fatalf("ambiguous write logout: got %v, want ErrDisconnected+ErrCancelled+Canceled", err)
		}
		if c.Alive() || !stream.closed.Load() {
			t.Fatalf("ambiguous write must retire stream: alive=%v closed=%v", c.Alive(), stream.closed.Load())
		}
		closeCh := make(chan error, 1)
		go func() { closeCh <- c.Close() }()
		_ = waitErr(t, closeCh, "Close after ambiguous write")
	})
}

func TestBlockedCancelWriteFencesStreamAndWakesConcurrentPeers(t *testing.T) {
	pub, priv, key := testSignerAndKey(t)
	notes := map[string][]byte{"q_alpha": []byte("alpha"), "q_beta": []byte("beta")}
	ct := bytes.Repeat([]byte("sealed-"), 64)

	seq1Entered := make(chan struct{})
	seq2Entered := make(chan struct{})
	releaseGuest := make(chan struct{})
	defer close(releaseGuest)

	conn, _ := startFakePooledGuest(t, fakeGuestConfig{
		issuerPub: pub,
		vaultKey:  key,
		notes:     notes,
		beforeExec: func(seq uint64, _, _ string, _ <-chan struct{}) {
			switch seq {
			case 1:
				close(seq1Entered)
				<-releaseGuest
			case 2:
				close(seq2Entered)
				<-releaseGuest
			}
		},
	})
	stream := newControlledWriteStream(conn)
	c, err := newClient(context.Background(), stream, priv, clientOptions{
		cancelWriteTimeout: 120 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("newClient: %v", err)
	}
	if err := c.Open(context.Background(), makeAssignment("run-1", "alpha", "r1", "lease-1", 1, key, ct), noopAuthorize); err != nil {
		t.Fatalf("Open: %v", err)
	}

	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	peer1Err := make(chan error, 1)
	go func() {
		_, err := c.Request(ctx1, "u1", "search", "q_alpha", noopAuthorize)
		peer1Err <- err
	}()
	waitSignal(t, seq1Entered, "guest received seq 1")

	ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel2()
	peer2Err := make(chan error, 1)
	go func() {
		_, err := c.Request(ctx2, "u2", "search", "q_beta", noopAuthorize)
		peer2Err <- err
	}()
	waitSignal(t, seq2Entered, "guest received seq 2")
	waitWriteIdle(t, c, "seq 2 write")

	// Block mid-frame on the upcoming cancel write (accept 4-byte header, then stall).
	cancelBlocked, _ := stream.armBlock(4, false)
	cancel1()
	waitSignal(t, cancelBlocked, "cancel write blocked")

	// Start a third peer queued behind the blocked cancel on writeSem with a long deadline.
	ctx3, cancel3 := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel3()
	peer3Authorized := make(chan struct{})
	peer3Err := make(chan error, 1)
	go func() {
		_, err := c.Request(ctx3, "u3", "search", "q_alpha", func(context.Context) error {
			close(peer3Authorized)
			return nil
		})
		peer3Err <- err
	}()
	waitSignal(t, peer3Authorized, "peer3 passed pre-send auth before cancel timed out")

	err1 := waitErr(t, peer1Err, "peer1 blocked cancel")
	if !errors.Is(err1, hosted.ErrDisconnected) || !errors.Is(err1, ErrCancelled) || !errors.Is(err1, context.Canceled) {
		t.Fatalf("peer1 blocked cancel: got %v, want ErrDisconnected+ErrCancelled+Canceled", err1)
	}
	err2 := waitErr(t, peer2Err, "peer2 in-flight peer")
	if !errors.Is(err2, hosted.ErrDisconnected) {
		t.Fatalf("peer2 in-flight peer: got %v, want ErrDisconnected", err2)
	}
	err3 := waitErr(t, peer3Err, "peer3 queued behind blocked cancel")
	if !errors.Is(err3, hosted.ErrDisconnected) {
		t.Fatalf("peer3 queued behind blocked cancel: got %v, want ErrDisconnected", err3)
	}
	if c.Alive() || !stream.closed.Load() {
		t.Fatalf("blocked cancel write must retire stream: alive=%v closed=%v", c.Alive(), stream.closed.Load())
	}

	closeCh := make(chan error, 1)
	go func() { closeCh <- c.Close() }()
	_ = waitErr(t, closeCh, "Close after blocked cancel")
}

func TestBlockedWriteLockBoundsCancelPeerAndPreservesHealthySession(t *testing.T) {
	t.Run("stalled_writer_does_not_block_cancel_or_peer_past_deadlines", func(t *testing.T) {
		pub, priv, key := testSignerAndKey(t)
		notes := map[string][]byte{"q_alpha": []byte("alpha"), "q_beta": []byte("beta")}
		ct := bytes.Repeat([]byte("sealed-"), 64)

		seq1Entered := make(chan struct{})
		releaseGuest := make(chan struct{})
		defer close(releaseGuest)

		conn, _ := startFakePooledGuest(t, fakeGuestConfig{
			issuerPub: pub,
			vaultKey:  key,
			notes:     notes,
			beforeExec: func(seq uint64, _, _ string, _ <-chan struct{}) {
				if seq == 1 {
					close(seq1Entered)
					<-releaseGuest
				}
			},
		})
		stream := newControlledWriteStream(conn)
		var extraClosed atomic.Int32
		c, err := newClient(context.Background(), stream, priv, clientOptions{
			cancelWriteTimeout: 50 * time.Millisecond,
			extraClose: func() error {
				extraClosed.Add(1)
				return nil
			},
		})
		if err != nil {
			t.Fatalf("newClient: %v", err)
		}
		if err := c.Open(context.Background(), makeAssignment("run-1", "alpha", "r1", "lease-1", 1, key, ct), noopAuthorize); err != nil {
			t.Fatalf("Open: %v", err)
		}

		ctx1, cancel1 := context.WithCancel(context.Background())
		defer cancel1()
		peer1Err := make(chan error, 1)
		go func() {
			_, err := c.Request(ctx1, "u1", "search", "q_alpha", noopAuthorize)
			peer1Err <- err
		}()
		waitSignal(t, seq1Entered, "guest received seq 1")
		waitWriteIdle(t, c, "seq 1 write")

		// Peer 2 stalls holding writeSem with a long deadline.
		writeBlocked, _ := stream.armBlock(0, false)
		ctx2, cancel2 := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel2()
		peer2Err := make(chan error, 1)
		go func() {
			_, err := c.Request(ctx2, "u2", "search", "q_beta", noopAuthorize)
			peer2Err <- err
		}()
		waitSignal(t, writeBlocked, "peer2 blocked in write")

		// Peer 3 waits on writeSem with a short deadline and must return promptly.
		ctx3, cancel3 := context.WithTimeout(context.Background(), 40*time.Millisecond)
		defer cancel3()
		peer3Err := make(chan error, 1)
		go func() {
			_, err := c.Request(ctx3, "u3", "search", "q_alpha", noopAuthorize)
			peer3Err <- err
		}()
		err3 := waitErr(t, peer3Err, "peer3 waiting on writeSem")
		if !errors.Is(err3, ErrGrantExpired) || !errors.Is(err3, context.DeadlineExceeded) {
			t.Fatalf("peer3 write lock timeout: got %v, want ErrGrantExpired+DeadlineExceeded", err3)
		}

		// Peer 1 cancels (logout) while peer 2 still holds writeSem; cancel must bound its lock wait.
		cancel1()
		err1 := waitErr(t, peer1Err, "peer1 cancel waiting on writeSem")
		if !errors.Is(err1, ErrCancelled) || !errors.Is(err1, context.Canceled) {
			t.Fatalf("peer1 cancel lock timeout: got %v, want ErrCancelled+Canceled", err1)
		}

		// Closing the client must unblock peer 2 and run cleanup without deadlock.
		closeCh := make(chan error, 1)
		go func() { closeCh <- c.Close() }()
		_ = waitErr(t, closeCh, "Close while peer2 stalled")
		err2 := waitErr(t, peer2Err, "peer2 after Close")
		if !errors.Is(err2, hosted.ErrDisconnected) {
			t.Fatalf("peer2 after Close: got %v, want ErrDisconnected", err2)
		}
		if c.Alive() || extraClosed.Load() != 1 {
			t.Fatalf("cleanup state: alive=%v extraClosed=%d", c.Alive(), extraClosed.Load())
		}
	})

	t.Run("healthy_slow_writer_preserves_session_slots_and_replay_with_real_guest", func(t *testing.T) {
		_, priv, _ := testSignerAndKey(t)
		vaultKey, ct, probes := buildTestSnapshot(t, buildTestCLI(t), "alpha", "r1", 4)

		seq1Entered := make(chan struct{})
		releaseSeq1 := make(chan struct{})
		normalCancelStarted := make(chan struct{})
		normalCancelSeen := make(chan struct{})
		var normalCancelSeq atomic.Uint64

		c, stream := startRealGuestWithStream(t, priv, func(ctx context.Context, seq uint64, _, _ string) {
			if seq == 1 {
				close(seq1Entered)
				select {
				case <-releaseSeq1:
				case <-ctx.Done():
				}
				return
			}
			if seq == normalCancelSeq.Load() && seq != 0 {
				close(normalCancelStarted)
				<-ctx.Done()
				close(normalCancelSeen)
			}
		}, clientOptions{
			maxConcurrent:      3,
			cancelWriteTimeout: 40 * time.Millisecond,
		})
		if err := c.Open(context.Background(), makeAssignment("slow-run", "alpha", "r1", "lease-1", 1, vaultKey, ct), noopAuthorize); err != nil {
			t.Fatalf("Open real guest: %v", err)
		}

		// Slot 1: seq=1 enters guest and waits on releaseSeq1.
		ctx1, cancel1 := context.WithCancel(context.Background())
		defer cancel1()
		peer1Err := make(chan error, 1)
		go func() {
			_, err := c.Request(ctx1, "u1", "search", probes[0].query, noopAuthorize)
			peer1Err <- err
		}()
		waitSignal(t, seq1Entered, "real guest received seq 1")
		waitWriteIdle(t, c, "real guest seq 1 write")

		// Pause writes temporarily (healthy slow writer, not a dead transport).
		writePaused, releaseWrite := stream.armBlock(0, false)
		defer releaseWrite()

		// Slot 2: seq=2 acquires writeSem and pauses at Write.
		peer2Res := make(chan hosted.Reply, 1)
		peer2Err := make(chan error, 1)
		go func() {
			rep, err := c.Request(context.Background(), "u2", "search", probes[1].query, noopAuthorize)
			peer2Res <- rep
			peer2Err <- err
		}()
		waitSignal(t, writePaused, "peer2 paused at write")

		// Slot 3: seq=3 times out waiting on writeSem before touching the stream;
		// must NOT fence the session and must release slot 3.
		ctx3, cancel3 := context.WithTimeout(context.Background(), 40*time.Millisecond)
		defer cancel3()
		peer3Err := make(chan error, 1)
		go func() {
			_, err := c.Request(ctx3, "u3", "search", probes[2].query, noopAuthorize)
			peer3Err <- err
		}()
		err3 := waitErr(t, peer3Err, "peer3 lock timeout")
		if !errors.Is(err3, ErrGrantExpired) || errors.Is(err3, hosted.ErrDisconnected) {
			t.Fatalf("peer3 lock timeout: got %v, want ErrGrantExpired without ErrDisconnected", err3)
		}

		// Peer 1 cancels while peer 2 holds writeSem; best-effort cancel gives up on lock wait without fencing.
		cancel1()
		err1 := waitErr(t, peer1Err, "peer1 cancel lock timeout")
		if !errors.Is(err1, ErrCancelled) || errors.Is(err1, hosted.ErrDisconnected) {
			t.Fatalf("peer1 cancel lock timeout: got %v, want ErrCancelled without ErrDisconnected", err1)
		}
		if !c.Alive() {
			t.Fatal("lock-wait cancellations must not fence a healthy session")
		}

		// Resume healthy transport and release seq=1 on guest so its cancelled reply frees slot 1.
		releaseWrite()
		close(releaseSeq1)

		if err := waitErr(t, peer2Err, "peer2 after write resumed"); err != nil {
			t.Fatalf("peer2 failed after healthy write resumed: %v", err)
		}
		if rep := <-peer2Res; len(rep.Handles) != 1 {
			t.Fatalf("peer2 handles: %+v", rep)
		}

		// Wait until slot 1 has been freed by readerLoop processing seq=1's cancelled reply,
		// then verify all 3 concurrent slots work and replay window accepts post-gap seqs.
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if len(c.slots) == 0 {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if len(c.slots) != 0 {
			t.Fatalf("expected all slots released after cancelled reply, got %d held", len(c.slots))
		}

		var wg sync.WaitGroup
		concErr := make(chan error, 3)
		for i := range 3 {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				p := probes[idx%len(probes)]
				rep, err := c.Request(context.Background(), fmt.Sprintf("u_post_%d", idx), "search", p.query, noopAuthorize)
				if err != nil || len(rep.Handles) != 1 {
					concErr <- fmt.Errorf("post-recovery worker %d: rep=%+v err=%v", idx, rep, err)
				}
			}(i)
		}
		wg.Wait()
		close(concErr)
		for err := range concErr {
			t.Fatal(err)
		}

		// Verify normal cancellation still delivers encrypted cancel_seq monotonically and keeps session alive.
		c.mu.Lock()
		nextSeq := c.seq + 1
		c.mu.Unlock()
		normalCancelSeq.Store(nextSeq)

		ncCtx, ncCancel := context.WithCancel(context.Background())
		ncErr := make(chan error, 1)
		go func() {
			_, err := c.Request(ncCtx, "u_nc", "search", probes[0].query, noopAuthorize)
			ncErr <- err
		}()
		waitSignal(t, normalCancelStarted, "normal cancel request entered guest")
		waitWriteIdle(t, c, "normal cancel request write")
		ncCancel()
		if err := waitErr(t, ncErr, "normal cancel request"); !errors.Is(err, ErrCancelled) || errors.Is(err, hosted.ErrDisconnected) {
			t.Fatalf("normal cancel: got %v, want ErrCancelled without ErrDisconnected", err)
		}
		waitSignal(t, normalCancelSeen, "guest received normal cancel")
		if !c.Alive() {
			t.Fatal("normal cancel must preserve healthy session")
		}
		if rep, err := c.Request(context.Background(), "u_final", "search", probes[0].query, noopAuthorize); err != nil || len(rep.Handles) != 1 {
			t.Fatalf("final request after normal cancel: rep=%+v err=%v", rep, err)
		}
	})
}

func TestModelTurnBlockedWriteAndCancelRetireLease(t *testing.T) {
	_, priv, _ := testSignerAndKey(t)
	vaultKey, ct, _ := buildTestSnapshot(t, buildTestCLI(t), "alpha", "r1", 2)
	digest := sha256.Sum256([]byte("model-turn-transport-regression"))

	t.Run("blocked_request_write_logout_retires_model_key", func(t *testing.T) {
		c, stream := startRealGuestWithStream(t, priv, nil, clientOptions{})
		if err := c.Open(context.Background(), makeAssignment("mt-write", "alpha", "r1", "lease-1", 1, vaultKey, ct), noopAuthorize); err != nil {
			t.Fatalf("Open: %v", err)
		}
		pub := c.ModelPublicKey()
		if len(pub) != ed25519.PublicKeySize {
			t.Fatal("missing model public key")
		}
		if sig, err := c.SignModelTurn(context.Background(), "alice", digest, noopAuthorize); err != nil || len(sig) != ed25519.SignatureSize {
			t.Fatalf("baseline SignModelTurn: sig=%d err=%v", len(sig), err)
		}

		writeBlocked, _ := stream.armBlock(4, false)
		turnCtx, logout := context.WithCancel(context.Background())
		errCh := make(chan error, 1)
		go func() {
			sig, err := c.SignModelTurn(turnCtx, "alice", digest, noopAuthorize)
			if sig != nil {
				err = errors.New("unexpected signature on blocked write")
			}
			errCh <- err
		}()
		waitSignal(t, writeBlocked, "blocked model turn write")
		logout()

		err := waitErr(t, errCh, "blocked SignModelTurn logout")
		if !errors.Is(err, hosted.ErrDisconnected) || !errors.Is(err, ErrCancelled) || !errors.Is(err, context.Canceled) {
			t.Fatalf("blocked SignModelTurn logout: got %v, want ErrDisconnected+ErrCancelled+Canceled", err)
		}
		if c.Alive() || c.ModelPublicKey() != nil || !stream.closed.Load() {
			t.Fatalf("blocked SignModelTurn must retire lease: alive=%v key=%v closed=%v", c.Alive(), c.ModelPublicKey() != nil, stream.closed.Load())
		}
		closeCh := make(chan error, 1)
		go func() { closeCh <- c.Close() }()
		_ = waitErr(t, closeCh, "Close after blocked SignModelTurn")
	})

	t.Run("blocked_cancel_write_during_model_turn_retires_lease_and_wakes_peer", func(t *testing.T) {
		turnEntered := make(chan struct{})
		releaseTurn := make(chan struct{})
		defer close(releaseTurn)

		c, stream := startRealGuestWithStream(t, priv, func(ctx context.Context, seq uint64, _, _ string) {
			if seq == 1 {
				close(turnEntered)
				select {
				case <-releaseTurn:
				case <-ctx.Done():
				}
			}
		}, clientOptions{
			cancelWriteTimeout: 120 * time.Millisecond,
		})
		if err := c.Open(context.Background(), makeAssignment("mt-cancel", "alpha", "r1", "lease-2", 1, vaultKey, ct), noopAuthorize); err != nil {
			t.Fatalf("Open: %v", err)
		}

		turnCtx, logout := context.WithCancel(context.Background())
		defer logout()
		turnErr := make(chan error, 1)
		go func() {
			sig, err := c.SignModelTurn(turnCtx, "alice", digest, noopAuthorize)
			if sig != nil {
				err = errors.New("unexpected signature on cancelled model turn")
			}
			turnErr <- err
		}()
		waitSignal(t, turnEntered, "model turn entered guest")
		waitWriteIdle(t, c, "model turn write")

		cancelBlocked, _ := stream.armBlock(0, false)
		logout()
		waitSignal(t, cancelBlocked, "model turn cancel blocked")

		peerCtx, peerCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer peerCancel()
		peerAuthorized := make(chan struct{})
		peerErr := make(chan error, 1)
		go func() {
			_, err := c.Request(peerCtx, "bob", "search", "Synthetic", func(context.Context) error {
				close(peerAuthorized)
				return nil
			})
			peerErr <- err
		}()
		waitSignal(t, peerAuthorized, "peer passed pre-send auth behind blocked model turn cancel")

		err := waitErr(t, turnErr, "blocked cancel SignModelTurn")
		if !errors.Is(err, hosted.ErrDisconnected) || !errors.Is(err, ErrCancelled) || !errors.Is(err, context.Canceled) {
			t.Fatalf("blocked cancel SignModelTurn: got %v, want ErrDisconnected+ErrCancelled+Canceled", err)
		}
		if pErr := waitErr(t, peerErr, "peer behind blocked model turn cancel"); !errors.Is(pErr, hosted.ErrDisconnected) {
			t.Fatalf("peer behind blocked model turn cancel: got %v, want ErrDisconnected", pErr)
		}
		if c.Alive() || c.ModelPublicKey() != nil || !stream.closed.Load() {
			t.Fatalf("blocked model turn cancel must retire lease: alive=%v key=%v closed=%v", c.Alive(), c.ModelPublicKey() != nil, stream.closed.Load())
		}
		closeCh := make(chan error, 1)
		go func() { closeCh <- c.Close() }()
		_ = waitErr(t, closeCh, "Close after blocked model turn cancel")
	})
}

func TestCloseUnblocksBlockedCancelAndWaitingPeersImmediately(t *testing.T) {
	pub, priv, key := testSignerAndKey(t)
	notes := map[string][]byte{"q_alpha": []byte("alpha")}
	ct := bytes.Repeat([]byte("sealed-"), 64)

	seq1Entered := make(chan struct{})
	releaseGuest := make(chan struct{})
	defer close(releaseGuest)

	conn, _ := startFakePooledGuest(t, fakeGuestConfig{
		issuerPub: pub,
		vaultKey:  key,
		notes:     notes,
		beforeExec: func(seq uint64, _, _ string, _ <-chan struct{}) {
			if seq == 1 {
				close(seq1Entered)
				<-releaseGuest
			}
		},
	})
	stream := newControlledWriteStream(conn)
	var extraClosed atomic.Int32
	c, err := newClient(context.Background(), stream, priv, clientOptions{
		// Deliberately long cancel timeout to verify Close() unblocks immediately rather than waiting.
		cancelWriteTimeout: 5 * time.Second,
		extraClose: func() error {
			extraClosed.Add(1)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("newClient: %v", err)
	}
	if err := c.Open(context.Background(), makeAssignment("run-close", "alpha", "r1", "lease-1", 1, key, ct), noopAuthorize); err != nil {
		t.Fatalf("Open: %v", err)
	}

	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	peer1Err := make(chan error, 1)
	go func() {
		_, err := c.Request(ctx1, "u1", "search", "q_alpha", noopAuthorize)
		peer1Err <- err
	}()
	waitSignal(t, seq1Entered, "guest received seq 1")
	waitWriteIdle(t, c, "seq 1 write")

	cancelBlocked, _ := stream.armBlock(0, false)
	cancel1()
	waitSignal(t, cancelBlocked, "cancel blocked in write")

	peer2Authorized := make(chan struct{})
	peer2Err := make(chan error, 1)
	go func() {
		_, err := c.Request(context.Background(), "u2", "search", "q_alpha", func(context.Context) error {
			close(peer2Authorized)
			return nil
		})
		peer2Err <- err
	}()
	waitSignal(t, peer2Authorized, "peer2 queued behind blocked cancel before Close")

	closeCh := make(chan error, 1)
	go func() { closeCh <- c.Close() }()
	_ = waitErr(t, closeCh, "Close during blocked cancel")

	if err1 := waitErr(t, peer1Err, "peer1 after Close"); !errors.Is(err1, hosted.ErrDisconnected) || !errors.Is(err1, ErrCancelled) {
		t.Fatalf("peer1 after Close: got %v, want ErrDisconnected+ErrCancelled", err1)
	}
	if err2 := waitErr(t, peer2Err, "peer2 after Close"); !errors.Is(err2, hosted.ErrDisconnected) {
		t.Fatalf("peer2 after Close: got %v, want ErrDisconnected", err2)
	}
	if c.Alive() || !stream.closed.Load() || extraClosed.Load() != 1 {
		t.Fatalf("unexpected cleanup state: alive=%v closed=%v extraClosed=%d", c.Alive(), stream.closed.Load(), extraClosed.Load())
	}
}
