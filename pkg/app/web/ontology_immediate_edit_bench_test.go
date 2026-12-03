package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/stretchr/testify/require"
)

func BenchmarkOntologyImmediateEditHTTP(b *testing.B) {
	fixture := buildOntologyBenchFixture(b, 3600)
	server := httptest.NewServer(fixture.server.Handler())
	b.Cleanup(server.Close)
	client := server.Client()
	for _, mode := range []string{"separate", "grouped", "immediate"} {
		click := 0
		b.Run(mode, func(b *testing.B) {
			requests := 0
			send := func(method, path string, body any, out any) {
				b.Helper()
				data, err := json.Marshal(body)
				require.NoError(b, err)
				request, err := http.NewRequest(method, server.URL+path, bytes.NewReader(data))
				require.NoError(b, err)
				request.Header.Set("Content-Type", "application/json")
				response, err := client.Do(request)
				require.NoError(b, err)
				defer response.Body.Close()
				payload, err := io.ReadAll(response.Body)
				require.NoError(b, err)
				require.Equal(b, http.StatusOK, response.StatusCode, string(payload))
				if out != nil {
					require.NoError(b, json.Unmarshal(payload, out))
				}
				requests++
			}
			commit := func(ops []OntologyEditOp) {
				var response OntologyEditSessionResponse
				if mode == "immediate" {
					send(http.MethodPost, "/api/v1/edits", map[string]any{"ops": ops}, &response)
				} else {
					send(http.MethodPost, "/api/v1/edit-sessions", OntologyEditSessionCreateRequest{Ops: ops}, &response)
					sessionPath := "/api/v1/edit-sessions/" + response.SessionID
					response = OntologyEditSessionResponse{}
					send(http.MethodPost, sessionPath+"/commit", OntologyEditSessionCommitRequest{}, &response)
					send(http.MethodDelete, sessionPath, nil, nil)
				}
				require.Equal(b, ontology.CommitOutcomeCommitted, response.Outcome)
				require.Empty(b, response.Warnings)
				require.Len(b, response.Workspaces, len(ops))
			}
			paths := []string{"decisions/n0001.md", "meetings/n0002.md", "meetings/n0003.md"}
			for i := 0; i < b.N; i++ {
				b.StopTimer()
				click++
				value := fmt.Sprintf("%s click %d", mode, click)
				ops := make([]OntologyEditOp, len(paths))
				for j, path := range paths {
					ops[j] = OntologyEditOp{Kind: "setField", Path: path, Field: "summary", Value: value}
				}
				b.StartTimer()
				if mode == "separate" {
					for j := range ops {
						commit(ops[j : j+1])
					}
				} else {
					commit(ops)
				}
				b.StopTimer()
				for _, path := range paths {
					data, err := os.ReadFile(filepath.Join(fixture.server.cfg.VaultPath, path))
					require.NoError(b, err)
					require.Contains(b, string(data), "summary: "+value+"\n")
				}
			}
			b.ReportMetric(float64(requests)/float64(b.N), "requests/click")
		})
	}
}
