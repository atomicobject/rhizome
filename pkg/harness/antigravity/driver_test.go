package antigravity

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/harness/harnesstest"
	"github.com/atomicobject/rhizome/pkg/harness/internal/command"
	"github.com/atomicobject/rhizome/pkg/harness/internal/jsonstdio"
	"github.com/atomicobject/rhizome/pkg/vault/version"
	"github.com/stretchr/testify/require"
)

// Frames below follow transcripts captured from agy 1.5.14 (`agy acp`).
const (
	initialized = `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"agentInfo":{"name":"Antigravity ACP Server","version":"1.5.14"}}}`
	opened      = `{"jsonrpc":"2.0","id":2,"result":{"sessionId":"sess-1"}}`
)

type fakeRunner struct {
	results map[string]command.Result
	args    []string
}

func (f *fakeRunner) LookPath(string) (string, error) { return "/bin/agy", nil }

func (f *fakeRunner) Run(_ context.Context, spec command.Spec) (command.Result, error) {
	f.args = append(f.args, strings.Join(spec.Args, " "))
	return f.results[strings.Join(spec.Args, " ")], nil
}

func testDriver(script io.ReadWriteCloser, launched *[]string) *Driver {
	return &Driver{
		binary: "agy", runner: &fakeRunner{}, cancelTimeout: time.Second, shutdownTimeout: time.Second,
		start: func(_ context.Context, _ string, args []string, _ string, _ []string) (transport, error) {
			if launched != nil {
				*launched = args
			}
			return jsonstdio.New[rpcMessage]("antigravity", script, script, script), nil
		},
	}
}

type frame struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
}

func writes(t *testing.T, script *harnesstest.ScriptedIO) []frame {
	t.Helper()
	var frames []frame
	for _, line := range script.Writes() {
		var f frame
		require.NoError(t, json.Unmarshal([]byte(line), &f))
		frames = append(frames, f)
	}
	return frames
}

// requestCount counts the client's requests, which carry a method and an id.
func requestCount(script *harnesstest.ScriptedIO) int {
	n := 0
	for _, line := range script.Writes() {
		var f frame
		if json.Unmarshal([]byte(line), &f) == nil && f.Method != "" && len(f.ID) > 0 {
			n++
		}
	}
	return n
}

// reply answers the client's next requests in order, each after it is written.
func reply(script *harnesstest.ScriptedIO, lines ...string) {
	base := requestCount(script)
	go func() {
		for i, line := range lines {
			for requestCount(script) <= base+i {
				time.Sleep(time.Millisecond)
			}
			script.Push(line)
		}
	}()
}

// started returns a session that answered initialize and session/new.
func started(t *testing.T, options harness.SessionOptions) (*harnesstest.ScriptedIO, harness.Session) {
	t.Helper()
	script := harnesstest.NewScriptedIO()
	reply(script, initialized, opened)
	session, err := testDriver(script, nil).StartSession(context.Background(), options)
	require.NoError(t, err)
	return script, session
}

func awaitWrites(t *testing.T, script *harnesstest.ScriptedIO, n int) {
	t.Helper()
	require.Eventually(t, func() bool { return script.WriteCount() >= n }, time.Second, time.Millisecond)
}

func collect(events <-chan harness.Event, until harness.EventKind) []harness.Event {
	var got []harness.Event
	for event := range events {
		got = append(got, event)
		if event.Kind == until {
			break
		}
	}
	return got
}

func TestStartSessionSendsOptions(t *testing.T) {
	script := harnesstest.NewScriptedIO()
	reply(script, initialized, opened,
		`{"jsonrpc":"2.0","id":3,"result":{}}`, `{"jsonrpc":"2.0","id":4,"result":{}}`, `{"jsonrpc":"2.0","id":5,"result":{}}`)
	var launched []string
	session, err := testDriver(script, &launched).StartSession(context.Background(), harness.SessionOptions{
		Cwd: "/vault", Instructions: "Be brief.", PermissionMode: harness.PermissionAuto, Model: "gemini-4-neon", Effort: "high",
		MCPServers: []harness.MCPServer{{Name: "rhizome_page", Command: "/bin/rzm", Args: []string{"agent", "page-mcp"}, Env: []string{"TOKEN=x"}}},
	})
	require.NoError(t, err)
	require.Equal(t, "sess-1", session.ID())
	require.Equal(t, []string{"acp"}, launched)

	frames := writes(t, script)
	methods := make([]string, len(frames))
	for i, f := range frames {
		methods[i] = f.Method
	}
	require.Equal(t, []string{"initialize", "session/new", "session/set_mode", "session/set_config_option", "session/set_config_option"}, methods)
	var initialize initializeParams
	require.NoError(t, json.Unmarshal(frames[0].Params, &initialize))
	require.Equal(t, clientInfo{Name: "rhizome", Title: "Rhizome", Version: version.Version}, initialize.ClientInfo)
	require.NotEqual(t, "dev", initialize.ClientInfo.Version)
	require.JSONEq(t, `{"cwd":"/vault","mcpServers":[{"name":"rhizome_page","command":"/bin/rzm","args":["agent","page-mcp"],"env":[{"name":"TOKEN","value":"x"}]}],
		"_meta":{"antigravity":{"systemPrompt":{"append":"Be brief."}}}}`, string(frames[1].Params))
	require.JSONEq(t, `{"sessionId":"sess-1","modeId":"auto"}`, string(frames[2].Params))
	require.JSONEq(t, `{"sessionId":"sess-1","configId":"model","value":"gemini-4-neon"}`, string(frames[3].Params))
	require.JSONEq(t, `{"sessionId":"sess-1","configId":"thought_level","value":"high"}`, string(frames[4].Params))

	// Only a changed value is sent again.
	done := make(chan error, 1)
	go func() { done <- session.SetModel(context.Background(), "gemini-4-neon", "low") }()
	awaitWrites(t, script, 6)
	require.JSONEq(t, `{"sessionId":"sess-1","configId":"thought_level","value":"low"}`, string(writes(t, script)[5].Params))
	script.Push(`{"jsonrpc":"2.0","id":6,"result":{}}`)
	require.NoError(t, <-done)
	require.NoError(t, session.Stop())
}

func TestFullAccessLaunchesWithoutPermissionPrompts(t *testing.T) {
	script := harnesstest.NewScriptedIO()
	reply(script, initialized, opened)
	var launched []string
	session, err := testDriver(script, &launched).StartSession(context.Background(), harness.SessionOptions{Cwd: "/vault", PermissionMode: harness.PermissionFullAccess})
	require.NoError(t, err)
	require.Equal(t, []string{"acp", "--dangerously-skip-permissions"}, launched)
	require.Len(t, writes(t, script), 2)
	require.NoError(t, session.Stop())
}

func TestResumeFallsBackToNewSession(t *testing.T) {
	script := harnesstest.NewScriptedIO()
	reply(script, initialized,
		`{"jsonrpc":"2.0","id":2,"error":{"code":-32603,"message":"Failed to read session old; retry, or load it with session/load"}}`,
		`{"jsonrpc":"2.0","id":3,"result":{"sessionId":"sess-2"}}`)
	session, err := testDriver(script, nil).StartSession(context.Background(), harness.SessionOptions{Cwd: "/vault", Resume: "old"})
	require.NoError(t, err)
	require.Equal(t, "sess-2", session.ID())
	frames := writes(t, script)
	require.Equal(t, "session/resume", frames[1].Method)
	require.JSONEq(t, `{"sessionId":"old","cwd":"/vault","mcpServers":[]}`, string(frames[1].Params))
	require.Equal(t, "session/new", frames[2].Method)
	require.NoError(t, session.Stop())
}

func TestTurnStreamsEventsAndApprovals(t *testing.T) {
	script, session := started(t, harness.SessionOptions{Cwd: "/vault",
		MCPServers: []harness.MCPServer{{Name: "rhizome_page", Command: "rzm", AutoApproveTools: []string{"page_text"}}}})
	done := make(chan error, 1)
	go func() { done <- session.SendTurn(context.Background(), "list files") }()
	awaitWrites(t, script, 3)
	require.JSONEq(t, `{"sessionId":"sess-1","prompt":[{"type":"text","text":"list files"}]}`, string(writes(t, script)[2].Params))

	// A pre-approved MCP tool is allowed without asking.
	script.Push(`{"jsonrpc":"2.0","id":"1","method":"session/request_permission","params":{"sessionId":"sess-1","toolCall":{"toolCallId":"c0","name":"mcp_rhizome_page_page_text","kind":"other","title":"Run mcp_rhizome_page_page_text"},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"},{"optionId":"deny","name":"Deny","kind":"reject_once"}]}}`)
	awaitWrites(t, script, 4)
	require.JSONEq(t, `{"outcome":{"outcome":"selected","optionId":"allow"}}`, string(writes(t, script)[3].Result))

	script.Push(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"sess-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Listing."}}}}`)
	script.Push(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"sess-1","update":{"sessionUpdate":"tool_call","toolCallId":"c1","name":"run_command","status":"in_progress","kind":"execute","title":"ls","rawInput":{"CommandLine":"ls"}}}}`)
	script.Push(`{"jsonrpc":"2.0","id":"2","method":"session/request_permission","params":{"sessionId":"sess-1","toolCall":{"toolCallId":"c1","name":"run_command","status":"pending","kind":"execute","title":"ls","rawInput":{"CommandLine":"ls"}},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"},{"optionId":"deny","name":"Deny","kind":"reject_once"}]}}`)
	events := collect(session.Events(), harness.EventApprovalRequested)
	approval := events[len(events)-1]
	require.Equal(t, "2", approval.RequestID)
	require.Equal(t, "ls", approval.Command)
	require.False(t, approval.AllowForSession)
	require.NoError(t, session.Respond("2", harness.DecisionDeny))
	awaitWrites(t, script, 5)
	require.JSONEq(t, `{"outcome":{"outcome":"selected","optionId":"deny"}}`, string(writes(t, script)[4].Result))

	script.Push(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"sess-1","update":{"sessionUpdate":"tool_call_update","toolCallId":"c1","status":"completed","rawOutput":{"output":"a.txt\n","exit_code":0}}}}`)
	script.Push(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"sess-1","update":{"sessionUpdate":"usage_update","used":10,"size":100}}}`)
	script.Push(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"sess-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Done."}}}}`)
	script.Push(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn","usage":{"inputTokens":7,"outputTokens":2,"cachedReadTokens":3,"thoughtTokens":1,"totalTokens":13}}}`)
	require.NoError(t, <-done)
	events = append(events, collect(session.Events(), harness.EventTurnCompleted)...)

	type summary struct {
		kind              harness.EventKind
		item, text, phase string
	}
	var got []summary
	for _, event := range events {
		require.Equal(t, "turn-1", event.TurnID)
		got = append(got, summary{event.Kind, event.ItemID, event.Text, event.Phase})
	}
	require.Equal(t, []summary{
		{harness.EventTurnStarted, "", "", harness.PhaseStarted},
		{harness.EventAssistantTextDelta, "message-1", "Listing.", harness.PhaseUpdated},
		{harness.EventCommandExecution, "c1", "", harness.PhaseStarted},
		{harness.EventApprovalRequested, "c1", "", harness.PhaseStarted},
		{harness.EventCommandExecution, "c1", "a.txt\n", harness.PhaseCompleted},
		{harness.EventAssistantTextDelta, "message-2", "Done.", harness.PhaseUpdated},
		{harness.EventTokenUsage, "", "", ""},
		{harness.EventTurnCompleted, "", "", harness.PhaseCompleted},
	}, got)
	finished := events[4]
	require.Equal(t, "ls", finished.Command)
	require.JSONEq(t, `{"CommandLine":"ls"}`, string(finished.Input))
	require.Equal(t, 0, *finished.ExitCode)
	require.Equal(t, harness.TokenUsage{InputTokens: 7, CachedInputTokens: 3, OutputTokens: 2, ReasoningOutputTokens: 1, TotalTokens: 13}, events[6].Usage)
	require.NoError(t, session.Stop())
}

func TestInterruptCancelsTurnAndPendingApproval(t *testing.T) {
	script, session := started(t, harness.SessionOptions{Cwd: "/vault",
		MCPServers: []harness.MCPServer{{Name: "rhizome_page", Command: "rzm", AutoApproveTools: []string{"page_text"}}}})
	done := make(chan error, 1)
	go func() { done <- session.SendTurn(context.Background(), "work") }()
	awaitWrites(t, script, 3)
	script.Push(`{"jsonrpc":"2.0","id":"1","method":"session/request_permission","params":{"sessionId":"sess-1","toolCall":{"toolCallId":"c1","name":"write_file","kind":"edit","title":"File b.txt","locations":[{"path":"/vault/b.txt"}]},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"},{"optionId":"always","name":"Always","kind":"allow_always"}]}}`)
	approval := collect(session.Events(), harness.EventApprovalRequested)
	require.Equal(t, []string{"/vault/b.txt"}, approval[len(approval)-1].Paths)
	require.True(t, approval[len(approval)-1].AllowForSession)

	require.NoError(t, session.Interrupt(context.Background()))
	frames := writes(t, script)
	require.Equal(t, "session/cancel", frames[3].Method)
	require.JSONEq(t, `{"outcome":{"outcome":"cancelled"}}`, string(frames[4].Result))
	require.Error(t, session.Respond("1", harness.DecisionAllow))

	// A request that arrives while the turn is cancelling is cancelled too,
	// even for a pre-approved tool.
	script.Push(`{"jsonrpc":"2.0","id":"2","method":"session/request_permission","params":{"sessionId":"sess-1","toolCall":{"toolCallId":"c2","name":"mcp_rhizome_page_page_text","kind":"other"},"options":[{"optionId":"allow","name":"Allow","kind":"allow_once"}]}}`)
	awaitWrites(t, script, 6)
	require.JSONEq(t, `{"outcome":{"outcome":"cancelled"}}`, string(writes(t, script)[5].Result))

	script.Push(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"cancelled"}}`)
	require.NoError(t, <-done)
	events := collect(session.Events(), harness.EventTurnCompleted)
	for _, event := range events {
		require.NotEqual(t, "c2", event.ItemID, "a cancelled request shows no approval")
	}
	completed := events[len(events)-1]
	require.Equal(t, "interrupted", completed.Status)
	require.Equal(t, harness.PhaseDeclined, completed.Phase)
	require.NoError(t, session.Stop())
}

func TestSecondTurnRejected(t *testing.T) {
	script, session := started(t, harness.SessionOptions{Cwd: "/vault"})
	done := make(chan error, 1)
	go func() { done <- session.SendTurn(context.Background(), "one") }()
	awaitWrites(t, script, 3)
	require.ErrorIs(t, session.SendTurn(context.Background(), "two"), harness.ErrTurnStart)
	require.ErrorIs(t, session.SetModel(context.Background(), "gemini-4-carbon", ""), harness.ErrTurnStart)
	require.NoError(t, session.Stop())
	require.ErrorIs(t, <-done, harness.ErrTransportClosed)
}

// An agent that exits between turns closes the stream without a chat error;
// one that exits mid-turn reports it.
func TestEOFReportsErrorOnlyDuringTurn(t *testing.T) {
	for _, midTurn := range []bool{false, true} {
		script, session := started(t, harness.SessionOptions{Cwd: "/vault"})
		done := make(chan error, 1)
		go func() { done <- session.SendTurn(context.Background(), "go") }()
		awaitWrites(t, script, 3)
		if !midTurn {
			script.Push(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
			require.NoError(t, <-done)
		}
		require.NoError(t, script.Close())
		failures := 0
		for event := range session.Events() {
			if event.Kind == harness.EventError {
				failures++
			}
		}
		if midTurn {
			require.ErrorIs(t, <-done, harness.ErrTransportClosed)
			require.Equal(t, 1, failures)
		} else {
			require.Zero(t, failures)
		}
		require.NoError(t, session.Stop())
	}
}

// A model change that gets no reply fails in bounded time, blocks turns while
// it waits, and is sent again next time since agy may still apply it.
func TestSetModelWithoutReplyFailsAndRetries(t *testing.T) {
	script := harnesstest.NewScriptedIO()
	reply(script, initialized, opened)
	driver := testDriver(script, nil)
	driver.cancelTimeout = 50 * time.Millisecond
	session, err := driver.StartSession(context.Background(), harness.SessionOptions{Cwd: "/vault"})
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() { done <- session.SetModel(context.Background(), "gemini-4-carbon", "") }()
	awaitWrites(t, script, 3)
	require.ErrorIs(t, session.SendTurn(context.Background(), "now"), harness.ErrTurnStart)
	require.ErrorIs(t, <-done, harness.ErrTimeout)

	go func() { done <- session.SetModel(context.Background(), "gemini-4-carbon", "") }()
	awaitWrites(t, script, 4)
	require.JSONEq(t, `{"sessionId":"sess-1","configId":"model","value":"gemini-4-carbon"}`, string(writes(t, script)[3].Params))
	script.Push(`{"jsonrpc":"2.0","id":4,"result":{}}`)
	require.NoError(t, <-done)
	require.NoError(t, session.Stop())
}

// The final prompt response is handled before the exit that follows it.
func TestPromptResponseBeforeExitCompletesTurn(t *testing.T) {
	script, session := started(t, harness.SessionOptions{Cwd: "/vault"})
	done := make(chan error, 1)
	go func() { done <- session.SendTurn(context.Background(), "go") }()
	awaitWrites(t, script, 3)
	script.Push(`{"jsonrpc":"2.0","id":3,"result":{"stopReason":"end_turn"}}`)
	require.NoError(t, script.Close())
	var kinds []harness.EventKind
	for event := range session.Events() {
		kinds = append(kinds, event.Kind)
	}
	require.NoError(t, <-done)
	require.Equal(t, []harness.EventKind{harness.EventTurnStarted, harness.EventTurnCompleted}, kinds)
	require.NoError(t, session.Stop())
}

// A plain Allow never widens to a standing allow; allow-for-session does.
func TestAllowNeverSelectsStandingOption(t *testing.T) {
	script, session := started(t, harness.SessionOptions{Cwd: "/vault"})
	done := make(chan error, 1)
	go func() { done <- session.SendTurn(context.Background(), "work") }()
	awaitWrites(t, script, 3)
	for i, decision := range []harness.Decision{harness.DecisionAllow, harness.DecisionAllowForSession} {
		id := []string{"1", "2"}[i]
		script.Push(`{"jsonrpc":"2.0","id":"` + id + `","method":"session/request_permission","params":{"sessionId":"sess-1","toolCall":{"toolCallId":"c` + id + `","name":"write_file","kind":"edit"},"options":[{"optionId":"always","name":"Always","kind":"allow_always"},{"optionId":"deny","name":"Deny","kind":"reject_once"}]}}`)
		collect(session.Events(), harness.EventApprovalRequested)
		require.NoError(t, session.Respond(id, decision))
	}
	awaitWrites(t, script, 5)
	frames := writes(t, script)
	require.JSONEq(t, `{"outcome":{"outcome":"cancelled"}}`, string(frames[3].Result))
	require.JSONEq(t, `{"outcome":{"outcome":"selected","optionId":"always"}}`, string(frames[4].Result))
	require.NoError(t, session.Stop())
	require.Error(t, <-done)
}

func TestCommandOutputIsBounded(t *testing.T) {
	long := strings.Repeat("x", harness.MaxOutputBytes+100)
	call := toolCall{ToolCallID: "c1", Kind: "execute", Status: "completed", RawOutput: json.RawMessage(`{"output":"` + long + `","exit_code":0}`)}
	event := toolEvent(harness.Event{}, call, nil, false)
	require.Len(t, event.Text, harness.MaxOutputBytes)
	require.True(t, event.Truncated)
	require.LessOrEqual(t, len(event.Output), harness.MaxOutputBytes)
}

// The caller settles an error from SendTurn at once, which could be before it
// reads the announced start; an ordered completion cannot be.
func TestAPromptAgyRejectsEndsItsTurnWithAnEvent(t *testing.T) {
	for _, response := range []string{
		`{"jsonrpc":"2.0","id":3,"error":{"code":-32603,"message":"quota exceeded"}}`,
		`{"jsonrpc":"2.0","id":3,"result":"quota exceeded"}`,
	} {
		script, session := started(t, harness.SessionOptions{Cwd: "/vault"})
		reply(script, response)
		require.NoError(t, session.SendTurn(context.Background(), "work"))
		events := collect(session.Events(), harness.EventTurnCompleted)
		require.Equal(t, harness.EventTurnStarted, events[0].Kind)
		last := events[len(events)-1]
		require.Equal(t, events[0].TurnID, last.TurnID)
		require.Equal(t, harness.PhaseFailed, last.Phase)
		require.NotEmpty(t, last.Reason)
		require.NoError(t, session.Stop())
	}
}

// brokenPipe is a connection whose agy is gone before its reader sees EOF.
type brokenPipe struct {
	*harnesstest.ScriptedIO
	broken atomic.Bool
}

func (b *brokenPipe) Write(p []byte) (int, error) {
	if b.broken.Load() {
		return 0, syscall.EPIPE
	}
	return b.ScriptedIO.Write(p)
}

// The turn is announced before its prompt is written, so a refusal here would
// let the caller settle it before it reads the announcement.
func TestSendTurnReportsAPromptItCannotWriteAsAClosedTransport(t *testing.T) {
	pipe := &brokenPipe{ScriptedIO: harnesstest.NewScriptedIO()}
	reply(pipe.ScriptedIO, initialized, opened)
	session, err := testDriver(pipe, nil).StartSession(context.Background(), harness.SessionOptions{Cwd: "/vault"})
	require.NoError(t, err)
	defer func() { require.NoError(t, session.Stop()) }()
	pipe.broken.Store(true)
	err = session.SendTurn(context.Background(), "work")
	require.ErrorIs(t, err, harness.ErrTransportClosed)
	require.NotErrorIs(t, err, harness.ErrTurnStart)
}
