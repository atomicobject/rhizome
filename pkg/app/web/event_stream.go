package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"
)

// streamJSONEvents writes events until the client leaves or events closes.
// latest, which may be nil, carries values that give way to queued events.
func streamJSONEvents[T any](w http.ResponseWriter, r *http.Request, flusher http.Flusher, events, latest <-chan T, frame func(T) (id, name string)) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.WriteHeader(http.StatusOK)
	_, _ = fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()

	heartbeat := time.NewTicker(20 * time.Second)
	defer heartbeat.Stop()

	send := func(event T) {
		data, err := json.Marshal(event)
		if err != nil {
			return
		}
		id, name := frame(event)
		_, _ = fmt.Fprintf(w, "id: %s\n", id)
		if name != "" {
			_, _ = fmt.Fprintf(w, "event: %s\n", name)
		}
		_, _ = fmt.Fprintf(w, "data: %s\n\n", data)
		flusher.Flush()
	}

	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			_, _ = fmt.Fprintf(w, ": heartbeat %d\n\n", time.Now().Unix())
			flusher.Flush()
		case event, ok := <-events:
			if !ok {
				return
			}
			send(event)
		case event := <-latest:
			for queued := true; queued; {
				select {
				case first, ok := <-events:
					if !ok {
						return
					}
					send(first)
				default:
					queued = false
				}
			}
			send(event)
		}
	}
}
