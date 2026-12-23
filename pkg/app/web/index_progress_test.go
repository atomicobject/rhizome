package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	appruntime "github.com/atomicobject/rhizome/pkg/app/runtime"
	"github.com/atomicobject/rhizome/pkg/indexprogress"
	"github.com/stretchr/testify/require"
)

func TestProgressNeverDisplacesAnIndexChange(t *testing.T) {
	broker := newGlobalEventBroker()
	defer broker.Close()
	events, progress, unsubscribe := broker.subscribeWithProgress()
	defer unsubscribe()
	server := &Server{globalEvents: broker}

	for revision := range int64(1000) {
		server.NotifyGlobalEvent(appruntime.GlobalEventIndexProgress, indexprogress.Snapshot{Revision: revision})
	}
	for range cap(events) {
		broker.Publish(appruntime.GlobalEventIndexChanged, nil, "g", "")
	}
	require.Len(t, events, cap(events), "a subscriber that reads nothing keeps every change")
	require.Equal(t, int64(999), (<-progress).Data.(indexprogress.Snapshot).Revision, "and only the latest progress")
	require.Empty(t, progress)
}

// The stream writes a queued change before progress, whichever arrived first.
func TestEventStreamSendsChangesBeforeProgress(t *testing.T) {
	for range 20 {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			events, progress := make(chan GlobalEvent, 8), make(chan GlobalEvent, 1)
			progress <- GlobalEvent{Kind: "index.progress"}
			events <- GlobalEvent{Kind: "index.changed"}
			events <- GlobalEvent{Kind: "node.changed"}
			recorder := httptest.NewRecorder()
			go streamJSONEvents(recorder, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx), recorder, events, progress, func(event GlobalEvent) (string, string) {
				return "", event.Kind
			})
			synctest.Wait()
			body := recorder.Body.String()
			cancel()
			synctest.Wait()
			require.Less(t, strings.Index(body, "event: node.changed"), strings.Index(body, "event: index.progress"))
			require.Contains(t, body, "event: index.changed")
		})
	}
}

func TestStatusReportsIndexProgress(t *testing.T) {
	tracker := indexprogress.NewTracker(nil)
	rt := &Runtime{}
	server := &Server{runtime: rt}
	require.Nil(t, server.status(t.Context()).IndexProgress, "a runtime that does not index")

	rt.SetLiveIndexer(fakeLiveIndexer{progress: tracker})
	ctx, end := tracker.Begin(t.Context())
	indexprogress.Count(ctx, indexprogress.StepRecords, 10).Add(4)
	progress := server.status(t.Context()).IndexProgress
	require.Equal(t, "Updating records", progress.Label)
	require.Equal(t, int64(4), progress.Done)
	require.Equal(t, int64(10), progress.Total)
	require.WithinDuration(t, time.Now(), *progress.StartedAt, time.Minute)
	end(nil)
	require.Equal(t, indexprogress.StateIdle, server.status(t.Context()).IndexProgress.State)
}

func TestIndexRetry(t *testing.T) {
	var retries atomic.Int64
	for _, test := range []struct {
		name    string
		method  string
		indexer liveIndexer
		status  int
		retries int64
	}{
		{"accepted", http.MethodPost, fakeLiveIndexer{retries: &retries}, http.StatusAccepted, 1},
		{"not started", http.MethodPost, fakeLiveIndexer{}, http.StatusServiceUnavailable, 0},
		{"no indexer", http.MethodPost, nil, http.StatusServiceUnavailable, 0},
		{"read", http.MethodGet, fakeLiveIndexer{retries: &retries}, http.StatusMethodNotAllowed, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			retries.Store(0)
			rt := &Runtime{}
			rt.SetLiveIndexer(test.indexer)
			recorder := httptest.NewRecorder()
			(&Server{runtime: rt}).handleIndexRetry(recorder, httptest.NewRequest(test.method, "/api/v1/index/retry", nil))
			require.Equal(t, test.status, recorder.Code)
			require.Equal(t, test.retries, retries.Load())
		})
	}
}
