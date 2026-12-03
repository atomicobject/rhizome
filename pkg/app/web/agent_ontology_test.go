package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/internal/testkit"
	ontologytest "github.com/atomicobject/rhizome/internal/testkit/ontology"
	"github.com/atomicobject/rhizome/pkg/app/agentchat"
	"github.com/atomicobject/rhizome/pkg/app/agentchat/sessionmcp"
	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/harness/harnesstest"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/stretchr/testify/require"
)

func TestChatOntologyQueryThroughHTTP(t *testing.T) {
	srv, fixture := newGraphQLReadCacheServer(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	ctx = vaultconfig.WithEnv(ctx, testkit.Env(t))
	fake := &promptHarness{
		Harness: &harnesstest.Harness{StatusResult: harness.Status{Installed: true, LoggedIn: true}},
		prompts: make(chan string, 1), tokens: make(chan string, 1),
	}
	require.NoError(t, srv.agentService.Close())
	service, err := agentchat.NewService(ctx, fixture.root, map[harness.Kind]harness.Harness{harness.KindCodex: fake})
	require.NoError(t, err)
	srv.agentService = service
	require.NoError(t, srv.SetPageRelayOrigin("http://127.0.0.1:1234"))

	post := func(path, body, token string, status int) []byte {
		t.Helper()
		req := newApplicationRequest(http.MethodPost, path, strings.NewReader(body)).WithContext(ctx)
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res := httptest.NewRecorder()
		srv.Handler().ServeHTTP(res, req)
		require.Equal(t, status, res.Code, res.Body.String())
		return res.Body.Bytes()
	}
	var created agentchat.SessionResponse
	require.NoError(t, json.Unmarshal(post("/api/agent/sessions", `{}`, "", http.StatusOK), &created))
	chat := "/api/agent/sessions/" + created.Session.ID
	const read = `{"query":"query Unused { node(ref: \"missing.md\") { title } } query Selected($ref: String!) { node(ref: $ref) { path title neighborhood(first: 10) { truncated } } }","operationName":"Selected","variables":{"ref":"specs/100-demo/plan.md"}}`
	post(chat+"/messages", `{"content":"Read the plan","citations":[{
		"id":"plan","number":1,"kind":"element","label":"Plan","text":"Former title",
		"source":{"kind":"view","title":"Plan table"},"capturedAt":"2026-12-02T10:00:00Z",
		"inspection":{"subject":"record","primary":{"notePath":"specs/100-demo/plan.md"},
		"lookups":[{"tool":"ontology_query","arguments":`+read+`}]}
	}]}`, "", http.StatusAccepted)
	var tokenFile string
	select {
	case tokenFile = <-fake.tokens:
	case <-ctx.Done():
		t.Fatal("the harness did not start")
	}
	token, err := sessionmcp.ReadToken(tokenFile)
	require.NoError(t, err)

	bridge := func(tool, arguments, token string, status int) sessionmcp.Response {
		t.Helper()
		body := post(chat+"/bridge", `{"tool":"`+tool+`","arguments":`+arguments+`}`, token, status)
		var response sessionmcp.Response
		require.NoError(t, json.Unmarshal(body, &response))
		return response
	}
	captured := bridge("inspect_element", `{"attachmentId":"plan"}`, token, http.StatusOK)
	var citation agentchat.Citation
	require.NoError(t, json.Unmarshal([]byte(captured.Text), &citation))
	require.Equal(t, "Former title", citation.Text)
	require.NotNil(t, citation.Inspection)
	require.Len(t, citation.Inspection.Lookups, 1)
	lookup := citation.Inspection.Lookups[0]
	arguments, err := json.Marshal(lookup.Arguments)
	require.NoError(t, err)
	for _, badToken := range []string{"", "wrong-token"} {
		require.NotEmpty(t, bridge(lookup.Tool, string(arguments), badToken, http.StatusUnauthorized).Error)
	}
	reply := bridge(lookup.Tool, string(arguments), token, http.StatusOK)
	require.Empty(t, reply.Error)
	var result struct {
		Data struct {
			Node struct {
				Path, Title  string
				Neighborhood *struct{ Truncated bool }
			}
		}
		Errors []json.RawMessage
	}
	require.NoError(t, json.Unmarshal([]byte(reply.Text), &result))
	require.Empty(t, result.Errors)
	require.Equal(t, "specs/100-demo/plan.md", result.Data.Node.Path)
	require.Equal(t, "Implementation Plan", result.Data.Node.Title)
	require.NotNil(t, result.Data.Node.Neighborhood)

	query := func(arguments string, status int) sessionmcp.Response {
		t.Helper()
		return bridge("ontology_query", arguments, token, status)
	}
	for _, args := range []string{
		`{"query":"mutation { node(ref: \"specs/100-demo/plan.md\") { title } }"}`,
		`{"query":"query { notes(find: \"plan\", first: 5001) { nodes { path } } }"}`,
	} {
		public := post("/api/v1/graphql", args, "", http.StatusOK)
		reply := query(args, http.StatusOK)
		var refused struct {
			Data   map[string]json.RawMessage
			Errors []json.RawMessage
		}
		require.NoError(t, json.Unmarshal([]byte(reply.Text), &refused))
		require.Empty(t, refused.Data)
		require.NotEmpty(t, refused.Errors)
		require.JSONEq(t, string(public), reply.Text)
	}
	for _, option := range []string{"editSession", "vault"} {
		require.Contains(t, query(`{"query":"{ __typename }","`+option+`":{}}`, http.StatusBadRequest).Error, option)
	}
	largeArgs := `{"query":"` + strings.Repeat(" ", 32<<10) + `{ __typename }"}`
	require.Contains(t, query(largeArgs, http.StatusBadRequest).Error, "arguments exceed")

	note := []byte("# Long fixture note\n\n" + strings.Repeat("fixture content\n", 5000))
	require.NoError(t, os.WriteFile(filepath.Join(fixture.root, "long.md"), note, 0o644))
	_, err = ontologytest.Publish(ctx, testkit.NoteMetadataIndexer(t), fixture.vaultDef, &obsidian.Note{}, fixture.intelStore)
	require.NoError(t, err)
	const long = `{"query":"{ note(path: \"long.md\") { content } }"}`
	refused := query(long, http.StatusBadRequest)
	require.Empty(t, refused.Text)
	require.Contains(t, refused.Error, "result exceeds")
}
