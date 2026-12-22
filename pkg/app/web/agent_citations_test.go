package web

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atomicobject/rhizome/internal/testkit"
	"github.com/atomicobject/rhizome/pkg/app/agentchat"
	"github.com/atomicobject/rhizome/pkg/app/agentchat/sessionmcp"
	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/harness/harnesstest"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/stretchr/testify/require"
)

// promptHarness gives each chat its own fake process and reports what each
// turn sent and each launch's bridge token file.
type promptHarness struct {
	*harnesstest.Harness
	prompts chan string
	tokens  chan string
}

type promptSession struct {
	*harnesstest.Session
	prompts chan string
}

func (s promptSession) SendTurn(_ context.Context, prompt string) error {
	s.prompts <- prompt
	return nil
}

func (h *promptHarness) StartSession(_ context.Context, options harness.SessionOptions) (harness.Session, error) {
	h.tokens <- strings.TrimPrefix(options.MCPServers[0].Env[1], sessionmcp.TokenFileEnv+"=")
	return promptSession{Session: harnesstest.NewSession(), prompts: h.prompts}, nil
}

const citedMessage = `{"content":"Is [2] still current?","clientSubmissionId":"send-1","citations":[
	{"id":"c1","number":1,"kind":"quote","label":"Decisions","text":"We confirmed Friday.","capturedAt":"2026-12-02T10:00:00.000Z",
	 "source":{"kind":"note","title":"Call notes","path":"meetings/pilot-review.md","route":"/notes?note=meetings/pilot-review.md"},"heading":"Decisions"},
	{"id":"c2","number":2,"kind":"element","label":"Pilot review date","text":"Pilot review date | Unconfirmed","capturedAt":"2026-12-02T10:01:00Z",
	 "source":{"kind":"view","title":"Pilot phase summary","viewId":"phase-summary","route":"/views/phase-summary"},"note":"Needs a name.",
	 "inspection":{"primary":{"notePath":"products/pilot/tensions.md","fragment":"^review","kind":"record"},"field":"resolution",
	  "values":{"Resolution":"Unconfirmed"},"lookups":[{"tool":"ontology_query","arguments":{"query":"{ notes { title } }"}}],"coverage":"complete"}},
	{"id":"c3","number":3,"kind":"element","label":"Broken link","text":"Missing destination","capturedAt":"2026-12-02T10:02:00Z",
	 "source":{"kind":"problems","title":"Problems"},
	 "inspection":{"subject":"diagnostic","primary":{"notePath":"products/pilot/tensions.md","kind":"note"},"provenance":"native"}}]}`

func TestChatCitationsThroughHTTP(t *testing.T) {
	ctx := vaultconfig.WithEnv(t.Context(), testkit.Env(t))
	vault := t.TempDir()
	fake := &promptHarness{
		Harness: &harnesstest.Harness{StatusResult: harness.Status{Installed: true, LoggedIn: true}},
		prompts: make(chan string, 8), tokens: make(chan string, 8),
	}
	var url string
	stop := func() {}
	start := func() {
		stop()
		service, err := agentchat.NewService(ctx, vault, map[harness.Kind]harness.Harness{harness.KindCodex: fake})
		require.NoError(t, err)
		server := &Server{agentService: service}
		mux := http.NewServeMux()
		mux.HandleFunc("/api/agent/attachments", server.handleAgentAttachments)
		mux.HandleFunc("/api/agent/sessions", server.handleAgentSessions)
		mux.HandleFunc("/api/agent/sessions/", server.handleAgentSessionByID)
		httpServer := httptest.NewServer(mux)
		require.NoError(t, server.SetPageRelayOrigin(httpServer.URL))
		url = httpServer.URL
		stop = func() { httpServer.Close(); require.NoError(t, service.Close()) }
	}
	t.Cleanup(func() { stop() })
	call := func(method, path, body, bearer string, status int) []byte {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, url+path, strings.NewReader(body))
		require.NoError(t, err)
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Equal(t, status, resp.StatusCode, string(data))
		return data
	}
	create := func(body string) string {
		var created agentchat.SessionResponse
		require.NoError(t, json.Unmarshal(call(http.MethodPost, "/api/agent/sessions", body, "", http.StatusOK), &created))
		return created.Session.ID
	}
	inspect := func(chat, id, token string, status int) agentchat.Citation {
		var response sessionmcp.Response
		require.NoError(t, json.Unmarshal(call(http.MethodPost, "/api/agent/sessions/"+chat+"/bridge",
			`{"tool":"inspect_element","arguments":{"attachmentId":"`+id+`"}}`, token, status), &response))
		var citation agentchat.Citation
		if status == http.StatusOK {
			require.NoError(t, json.Unmarshal([]byte(response.Text), &citation))
		} else {
			require.NotEmpty(t, response.Error)
		}
		return citation
	}
	start()

	// The first send of a new conversation creates its chat; a retry after a
	// lost response finds that chat and the message the first request stored.
	chat := create(`{"title":"Pilot","clientSubmissionId":"send-1"}`)
	require.Equal(t, chat, create(`{"title":"Pilot","clientSubmissionId":"send-1"}`))
	other := create(`{"title":"Other"}`)
	require.NotEqual(t, chat, other)
	call(http.MethodPost, "/api/agent/sessions", `{"clientSubmissionId":"send 1"}`, "", http.StatusBadRequest)
	call(http.MethodPost, "/api/agent/sessions", `{"clientSubmissionId":`, "", http.StatusBadRequest)
	messages := "/api/agent/sessions/" + chat + "/messages"
	call(http.MethodPost, messages, citedMessage, "", http.StatusAccepted)
	prompt := <-fake.prompts
	require.Contains(t, prompt, "[Rhizome citations]")
	require.Contains(t, prompt, `[1] {"source":"P1","kind":"quote","label":"Decisions","text":"We confirmed Friday."`)
	require.Contains(t, prompt, `"attachmentId":"c2"`)
	require.Contains(t, prompt, `"subject":"record","record":{"notePath":"products/pilot/tensions.md","fragment":"^review"}`)
	require.Contains(t, prompt, `"subject":"diagnostic","owningNote":{"notePath":"products/pilot/tensions.md"}`)
	require.True(t, strings.HasSuffix(prompt, "[/Rhizome citations]\n\nIs [2] still current?"))
	call(http.MethodPost, messages, citedMessage, "", http.StatusAccepted)
	call(http.MethodPost, messages, strings.Replace(citedMessage, "still current", "current", 1), "", http.StatusConflict)
	call(http.MethodPost, "/api/agent/sessions/"+chat+"/retry", `{"turnId":"`+strings.Repeat("x", 8<<10)+`"}`, "", http.StatusBadRequest)
	call(http.MethodPost, messages, strings.Replace(citedMessage, `"kind":"quote","label":"Decisions",`, `"kind":"quote","label":"Decisions","inspection":{},`, 1), "", http.StatusBadRequest)
	require.Empty(t, fake.prompts, "a replayed send starts no turn")

	var sent agentchat.SendMessageRequest
	require.NoError(t, json.Unmarshal([]byte(citedMessage), &sent))
	var stored agentchat.SessionResponse
	require.NoError(t, json.Unmarshal(call(http.MethodGet, "/api/agent/sessions/"+chat, "", "", http.StatusOK), &stored))
	require.Len(t, stored.Messages, 1)
	require.Equal(t, sent.Citations, stored.Messages[0].Citations)
	require.Equal(t, sent.ClientSubmissionID, stored.Messages[0].ClientSubmissionID)

	// inspect_element reads only citations this chat's own process holds.
	token, err := sessionmcp.ReadToken(<-fake.tokens)
	require.NoError(t, err)
	element := inspect(chat, "c2", token, http.StatusOK)
	legacy := sent.Citations[1]
	inspection := *legacy.Inspection
	inspection.Subject = "record"
	legacy.Inspection = &inspection
	require.Equal(t, legacy, element)
	require.JSONEq(t, `"Unconfirmed"`, string(element.Inspection.Values["Resolution"]))
	require.Equal(t, sent.Citations[2], inspect(chat, "c3", token, http.StatusOK))
	inspect(chat, "c1", token, http.StatusBadRequest)
	inspect(chat, "missing", token, http.StatusNotFound)
	call(http.MethodPost, "/api/agent/sessions/"+other+"/messages", `{"content":"hello"}`, "", http.StatusAccepted)
	<-fake.prompts
	otherToken, err := sessionmcp.ReadToken(<-fake.tokens)
	require.NoError(t, err)
	inspect(other, "c2", otherToken, http.StatusNotFound)
	inspect(chat, "c2", otherToken, http.StatusUnauthorized)

	// A retry that arrives after a restart still finds what was stored.
	start()
	require.Equal(t, chat, create(`{"title":"Pilot","clientSubmissionId":"send-1"}`))
	call(http.MethodPost, messages, citedMessage, "", http.StatusAccepted)
	require.Empty(t, fake.prompts)
	require.NoError(t, json.Unmarshal(call(http.MethodGet, "/api/agent/sessions/"+chat, "", "", http.StatusOK), &stored))
	require.Len(t, stored.Messages, 1)
	require.Equal(t, sent.Citations, stored.Messages[0].Citations)
	require.Equal(t, sent.ClientSubmissionID, stored.Messages[0].ClientSubmissionID)

	t.Run("file attachment", func(t *testing.T) {
		var uploaded agentchat.Attachment
		require.NoError(t, json.Unmarshal(call(http.MethodPost, "/api/agent/attachments?name=notes.pdf", "contents", "", http.StatusOK), &uploaded))
		file := filepath.Join(vault, uploaded.Path)
		endpoint := "/api/agent/sessions/" + create(`{"title":"Files"}`) + "/messages"
		body := `{"content":"Ingest [1].","clientSubmissionId":"send-file","citations":[
			{"id":"c1","number":1,"kind":"file","label":"notes.pdf","text":"","capturedAt":"2026-12-02T10:00:00Z",
			 "source":{"kind":"file","title":"notes.pdf","path":"` + uploaded.Path + `"}}]}`
		unavailable := func() {
			t.Helper()
			var failure ErrorResponse
			require.NoError(t, json.Unmarshal(call(http.MethodPost, endpoint, body, "", http.StatusBadRequest), &failure))
			require.Equal(t, "Attachment notes.pdf is no longer available. Attach it again.", failure.Error)
			require.Empty(t, fake.prompts)
		}
		require.NoError(t, os.Rename(file, file+".saved"))
		unavailable()
		require.NoError(t, os.Symlink("../../sessions.sqlite", file))
		unavailable()
		require.NoError(t, os.Remove(file))
		// A link that stays in the store is refused too.
		require.NoError(t, os.Symlink(filepath.Base(file)+".saved", file))
		unavailable()
		require.NoError(t, os.Remove(file))
		require.NoError(t, os.Rename(file+".saved", file))
		call(http.MethodPost, endpoint, body, "", http.StatusAccepted)
		require.Contains(t, <-fake.prompts, `"kind":"file","label":"notes.pdf","path":"`+uploaded.Path+`"`)
		require.NoError(t, os.Remove(file))
		call(http.MethodPost, endpoint, body, "", http.StatusAccepted)
		require.Empty(t, fake.prompts, "the retry acknowledges the original send")
	})
}
