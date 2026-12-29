package hostweb

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/tools/cloudproto/internal/hosted"
)

func (s *Server) handleEvents(w *sessionWriter, r *http.Request) {
	subject := w.session.subject
	select {
	case s.subscribers <- struct{}{}:
	default:
		s.writeError(w, reject(http.StatusServiceUnavailable, "too_many_subscribers", "TOO_MANY_SUBSCRIBERS", "Subscriber limit reached."))
		return
	}
	defer func() { <-s.subscribers }()

	initial, reqErr := s.callStatus(r.Context(), subject)
	if reqErr != nil {
		s.writeError(w, reqErr)
		return
	}

	initialEvent := "status"
	if lastGen, ok := parseNonNegativeInt(strings.TrimSpace(r.Header.Get("Last-Event-ID"))); ok && lastGen != initial.Generation {
		initialEvent = "revision"
	}

	h := w.Header()
	s.writeSecurityHeaders(h, false)
	h.Set("Content-Type", "text/event-stream; charset=utf-8")
	h.Set("Cache-Control", "no-store, no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	rc := http.NewResponseController(w)
	if err := writeSSEFrame(w, rc, initialEvent, initial, 500); err != nil {
		return
	}
	lastState := initial
	lastWrite := time.Now()

	ticker := time.NewTicker(s.pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-w.session.revoked:
			return
		case <-ticker.C:
			if r.Context().Err() != nil || !w.allowed() {
				return
			}
			dueHeartbeat := time.Since(lastWrite) >= s.heartbeatInterval
			if !dueHeartbeat && !s.backend.Changed(subject, lastState) {
				continue
			}
			current, reqErr := s.callStatus(r.Context(), subject)
			if reqErr != nil {
				return
			}
			if r.Context().Err() != nil || !w.allowed() {
				return
			}
			now := time.Now()
			if current != lastState {
				if err := writeSSEFrame(w, rc, "revision", current, 0); err != nil {
					return
				}
				lastState = current
				lastWrite = now
			} else if now.Sub(lastWrite) >= s.heartbeatInterval {
				if _, err := io.WriteString(w, ": heartbeat\n\n"); err != nil {
					return
				}
				if err := rc.Flush(); err != nil {
					return
				}
				lastWrite = now
			}
		}
	}
}

func writeSSEFrame(w io.Writer, rc *http.ResponseController, eventName string, st hosted.Status, retryMS int) error {
	payload, err := json.Marshal(st)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	if retryMS > 0 {
		fmt.Fprintf(&buf, "retry: %d\n", retryMS)
	}
	fmt.Fprintf(&buf, "event: %s\nid: %d\ndata: %s\n\n", eventName, st.Generation, payload)
	if _, err := w.Write(buf.Bytes()); err != nil {
		return err
	}
	return rc.Flush()
}
