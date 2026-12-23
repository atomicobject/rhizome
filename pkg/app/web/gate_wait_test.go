package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestClosedGateHonorsWaitPreference(t *testing.T) {
	for _, tc := range []struct {
		prefer string
		want   time.Duration
	}{
		{"wait=1", time.Second},
		{"respond-async, Wait = 3", 3 * time.Second},
		{"", indexGateTimeout},
		{"wait=0", indexGateTimeout},
		{"wait=soon", indexGateTimeout},
		{"wait=99999999999", indexGateTimeout},
	} {
		t.Run(tc.prefer, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				rt := &Runtime{}
				rt.EnableIndexGate()
				handler := (&Server{runtime: rt}).requireIndexReady(func(http.ResponseWriter, *http.Request) {
					t.Error("the handler ran behind a closed gate")
				})
				req := httptest.NewRequest(http.MethodGet, "/api/v1/ontology/types", nil)
				req.Header.Set("Prefer", tc.prefer)
				res := httptest.NewRecorder()
				started := time.Now()
				handler(res, withWaitPreference(req))
				require.Equal(t, http.StatusServiceUnavailable, res.Code)
				require.Equal(t, tc.want, time.Since(started))
			})
		})
	}
}
