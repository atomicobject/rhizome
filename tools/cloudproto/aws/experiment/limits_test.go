package experiment

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/trials"
)

func newLoopbackTLSBudget(t *testing.T, handler http.Handler, cfg trials.LimitsConfig) (*Budget, *httptest.Server) {
	t.Helper()
	srv := httptest.NewTLSServer(handler)
	t.Cleanup(srv.Close)

	b := NewBudget(time.Now())
	b.limits = trials.NewLimits(cfg)
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	b.client.Transport = &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, network, srv.Listener.Addr().String())
		},
	}
	return b, srv
}

func TestBudgetChunkedHTTPResponseAccountingAndBounds(t *testing.T) {
	chunked := func(chunks ...string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			flusher, ok := w.(http.Flusher)
			if !ok {
				t.Error("expected http.Flusher")
				return
			}
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusOK)
			flusher.Flush()
			for _, c := range chunks {
				if _, err := io.WriteString(w, c); err != nil {
					return
				}
				flusher.Flush()
			}
		}
	}

	t.Run("chunked_within_budget_and_exact_limit", func(t *testing.T) {
		b, _ := newLoopbackTLSBudget(t, chunked("hello ", "chunked", "!"), trials.LimitsConfig{MaxBytes: 14})
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://s3.us-east-1.amazonaws.com/test", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := b.Do(req)
		if err != nil {
			t.Fatalf("chunked response rejected: %v", err)
		}
		defer resp.Body.Close()
		if resp.ContentLength != -1 {
			t.Fatalf("expected unknown ContentLength -1 for chunked response, got %d", resp.ContentLength)
		}
		got, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read chunked body: %v", err)
		}
		if string(got) != "hello chunked!" {
			t.Fatalf("body = %q, want %q", string(got), "hello chunked!")
		}
		if u := b.Usage(); u.Attempts != 1 || u.Bytes != 14 {
			t.Fatalf("usage = %+v, want attempts=1 bytes=14", u)
		}
	})

	t.Run("chunked_exceeds_budget_by_one_byte_at_eof", func(t *testing.T) {
		b, _ := newLoopbackTLSBudget(t, chunked("12345", "67890", "X"), trials.LimitsConfig{MaxBytes: 10})
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://sts.us-east-1.amazonaws.com/", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := b.Do(req)
		if err != nil {
			t.Fatalf("unexpected Do error: %v", err)
		}
		defer resp.Body.Close()
		if resp.ContentLength != -1 {
			t.Fatalf("expected ContentLength -1, got %d", resp.ContentLength)
		}
		_, err = io.ReadAll(resp.Body)
		if !errors.Is(err, trials.ErrBudgetExceeded) {
			t.Fatalf("expected ErrBudgetExceeded on over-limit chunked body, got %v", err)
		}
		if u := b.Usage(); u.Bytes <= 10 {
			t.Fatalf("expected accounted bytes > 10 after limit breach, got %+v", u)
		}
	})

	t.Run("cleanup_allows_chunked_after_exhaustion", func(t *testing.T) {
		b, _ := newLoopbackTLSBudget(t, chunked("cleanup-", "response-body"), trials.LimitsConfig{MaxBytes: 4})
		if err := b.limits.Check(trials.BudgetCheck{Size: 5}); !errors.Is(err, trials.ErrBudgetExceeded) {
			t.Fatalf("expected budget exhaustion, got %v", err)
		}
		b.beginCleanup()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://cloudformation.us-east-1.amazonaws.com/", nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := b.Do(req)
		if err != nil {
			t.Fatalf("cleanup chunked Do failed: %v", err)
		}
		defer resp.Body.Close()
		got, err := io.ReadAll(resp.Body)
		if err != nil || string(got) != "cleanup-response-body" {
			t.Fatalf("cleanup chunked read failed: body=%q err=%v", string(got), err)
		}
	})
}

type trackingReadCloser struct {
	data       []byte
	offset     int
	eofWithBuf bool
	readBytes  atomic.Int64
	closes     atomic.Int32
}

func (r *trackingReadCloser) Read(p []byte) (int, error) {
	if r.offset >= len(r.data) {
		return 0, io.EOF
	}
	n := copy(p, r.data[r.offset:])
	r.offset += n
	r.readBytes.Add(int64(n))
	if r.eofWithBuf && r.offset >= len(r.data) {
		return n, io.EOF
	}
	return n, nil
}

func (r *trackingReadCloser) Close() error {
	r.closes.Add(1)
	return nil
}

func TestBudgetUnknownLengthEOFAndConcurrencyHardBound(t *testing.T) {
	t.Run("single_read_n_plus_eof_over_budget_rejected", func(t *testing.T) {
		b := NewBudget(time.Now())
		b.limits = trials.NewLimits(trials.LimitsConfig{MaxBytes: 10})
		body := &trackingReadCloser{data: bytes.Repeat([]byte("a"), 11), eofWithBuf: true}
		b.client.Transport = mockTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, ContentLength: -1, Body: body}, nil
		})
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://s3.us-east-1.amazonaws.com/k", nil)
		resp, err := b.Do(req)
		if err != nil {
			t.Fatalf("Do failed: %v", err)
		}
		_, err = io.ReadAll(resp.Body)
		if !errors.Is(err, trials.ErrBudgetExceeded) {
			t.Fatalf("expected ErrBudgetExceeded on (n, io.EOF), got %v", err)
		}
		if err := resp.Body.Close(); err != nil {
			t.Fatalf("Close failed: %v", err)
		}
		if body.closes.Load() != 1 {
			t.Fatalf("underlying Close count = %d, want 1", body.closes.Load())
		}
	})

	t.Run("huge_chunked_stream_capped_at_remaining_plus_one", func(t *testing.T) {
		b := NewBudget(time.Now())
		b.limits = trials.NewLimits(trials.LimitsConfig{MaxBytes: 16})
		body := &trackingReadCloser{data: bytes.Repeat([]byte("z"), 64*1024)}
		b.client.Transport = mockTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, ContentLength: -1, Body: body}, nil
		})
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://s3.us-east-1.amazonaws.com/huge", nil)
		resp, err := b.Do(req)
		if err != nil {
			t.Fatalf("Do failed: %v", err)
		}
		defer resp.Body.Close()
		buf := make([]byte, 32*1024)
		n, err := resp.Body.Read(buf)
		if n != 0 || !errors.Is(err, trials.ErrBudgetExceeded) {
			t.Fatalf("Read = (%d, %v), want (0, ErrBudgetExceeded)", n, err)
		}
		if got := body.readBytes.Load(); got != 17 {
			t.Fatalf("underlying bytes read = %d, want 17 (maxBytes+1)", got)
		}
	})

	t.Run("concurrent_chunked_readers_enforce_hard_bound", func(t *testing.T) {
		const maxBytes = 64
		const workers = 16
		const perWorkerPayload = 16

		b := NewBudget(time.Now())
		b.limits = trials.NewLimits(trials.LimitsConfig{MaxBytes: maxBytes, MaxRequests: 100})
		b.client.Transport = mockTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode:    200,
				ContentLength: -1,
				Body:          &trackingReadCloser{data: bytes.Repeat([]byte("c"), perWorkerPayload), eofWithBuf: true},
			}, nil
		})

		start := make(chan struct{})
		var delivered atomic.Int64
		var succeeded atomic.Int32
		var exceeded atomic.Int32
		var unexpected atomic.Int32
		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				<-start
				req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://s3.us-east-1.amazonaws.com/concurrent", nil)
				if err != nil {
					unexpected.Add(1)
					return
				}
				resp, err := b.Do(req)
				if err != nil {
					if errors.Is(err, trials.ErrBudgetExceeded) {
						exceeded.Add(1)
					} else {
						unexpected.Add(1)
					}
					return
				}
				defer resp.Body.Close()
				data, err := io.ReadAll(resp.Body)
				if err != nil {
					if errors.Is(err, trials.ErrBudgetExceeded) {
						exceeded.Add(1)
					} else {
						unexpected.Add(1)
					}
					return
				}
				delivered.Add(int64(len(data)))
				succeeded.Add(1)
			}()
		}
		close(start)
		wg.Wait()

		if unexpected.Load() != 0 {
			t.Fatalf("unexpected non-budget errors: %d", unexpected.Load())
		}
		if delivered.Load() > maxBytes {
			t.Fatalf("delivered %d bytes > hard limit %d", delivered.Load(), maxBytes)
		}
		if succeeded.Load() == 0 || exceeded.Load() == 0 {
			t.Fatalf("expected mix of succeeded and exceeded under contention, got succeeded=%d exceeded=%d", succeeded.Load(), exceeded.Load())
		}
	})

	t.Run("known_length_and_head_accounting_preserved", func(t *testing.T) {
		b := NewBudget(time.Now())
		b.limits = trials.NewLimits(trials.LimitsConfig{MaxBytes: 10})
		closed := false
		b.client.Transport = mockTransport(func(r *http.Request) (*http.Response, error) {
			switch r.Method {
			case http.MethodHead:
				return &http.Response{StatusCode: 200, ContentLength: 1000, Body: http.NoBody}, nil
			case http.MethodGet:
				if r.URL.Path == "/too-big" {
					return &http.Response{
						StatusCode:    200,
						ContentLength: 8,
						Body:          &trackingReadCloser{data: bytes.Repeat([]byte("x"), 8)},
					}, nil
				}
				return &http.Response{StatusCode: 200, ContentLength: 4, Body: io.NopCloser(strings.NewReader("1234"))}, nil
			default:
				t.Fatalf("unexpected method %s", r.Method)
				return nil, nil
			}
		})

		headReq, _ := http.NewRequestWithContext(t.Context(), http.MethodHead, "https://s3.us-east-1.amazonaws.com/obj", nil)
		headResp, err := b.Do(headReq)
		if err != nil {
			t.Fatalf("HEAD failed: %v", err)
		}
		_ = headResp.Body.Close()
		if b.Usage().Bytes != 0 {
			t.Fatalf("HEAD charged %d bytes, want 0", b.Usage().Bytes)
		}

		knownReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://s3.us-east-1.amazonaws.com/ok", nil)
		knownResp, err := b.Do(knownReq)
		if err != nil {
			t.Fatalf("known GET failed: %v", err)
		}
		// Close without reading: known ContentLength must still be accounted immediately.
		_ = knownResp.Body.Close()
		if b.Usage().Bytes != 4 {
			t.Fatalf("known unread GET charged %d bytes, want 4", b.Usage().Bytes)
		}

		overBody := &trackingReadCloser{data: bytes.Repeat([]byte("x"), 8)}
		b.client.Transport = mockTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, ContentLength: 8, Body: overBody}, nil
		})
		overReq, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://s3.us-east-1.amazonaws.com/too-big", nil)
		if resp, err := b.Do(overReq); !errors.Is(err, trials.ErrBudgetExceeded) || resp != nil {
			t.Fatalf("expected immediate ErrBudgetExceeded for over-budget known response, got resp=%v err=%v", resp, err)
		}
		closed = overBody.closes.Load() == 1
		if !closed {
			t.Fatalf("over-budget known response body was not closed (closes=%d)", overBody.closes.Load())
		}
	})
}
