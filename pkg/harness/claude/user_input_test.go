package claude

import (
	"encoding/json"
	"testing"

	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/harness/harnesstest"
	"github.com/stretchr/testify/require"
)

func TestCapturedClaudeQuestion(t *testing.T) {
	for _, name := range []string{"auto", "default", "acceptEdits", "bypassPermissions", "default-deny", "free-text"} {
		t.Run(name, func(t *testing.T) {
			frames := harnesstest.ReadCapture(t, "testdata/question-"+name+"-2.1.333.golden.jsonl")
			session, script, done := startCapturedClaudeTurn(t)
			script.Push(string(frames[0].Recv))
			event := harnesstest.AwaitEvent(t, session.Events(), harness.EventUserInputRequested)
			require.Len(t, event.Questions, 2)
			first, second := event.Questions[0], event.Questions[1]
			require.Equal(t, "Color", first.Header)
			require.False(t, first.MultiSelect)
			require.True(t, first.AllowOther)
			require.True(t, second.MultiSelect)
			require.NotEqual(t, first.ID, second.ID)
			require.Error(t, session.Respond(event.RequestID, harness.DecisionAllow))
			require.Error(t, session.RespondUserInput(event.RequestID, []harness.UserInputAnswer{{QuestionID: "unknown", Answers: []string{"Red"}}}))

			if name == "default-deny" {
				require.NoError(t, session.Respond(event.RequestID, harness.DecisionDeny))
			} else {
				color := "Red"
				if name == "free-text" {
					color = "Green, please"
				}
				require.NoError(t, session.RespondUserInput(event.RequestID, []harness.UserInputAnswer{
					{QuestionID: first.ID, Answers: []string{color}},
					{QuestionID: second.ID, Answers: []string{"Circle", "Square"}},
				}))
			}
			var expected message
			require.NoError(t, json.Unmarshal(frames[1].Send, &expected))
			got := controlResponseFor(t, script.Writes(), event.RequestID)
			require.JSONEq(t, string(expected.Response), string(got.Response))
			require.Error(t, session.Respond(event.RequestID, harness.DecisionDeny))
			script.Push(string(frames[2].Recv))
			require.NoError(t, <-done)
		})
	}
}

func TestClaudeQuestionCancellation(t *testing.T) {
	for _, cause := range []string{"vendor", "turn", "stop", "eof"} {
		t.Run(cause, func(t *testing.T) {
			frames := harnesstest.ReadCapture(t, "testdata/question-default-2.1.333.golden.jsonl")
			session, script, done := startCapturedClaudeTurn(t)
			script.Push(string(frames[0].Recv))
			started := harnesstest.AwaitEvent(t, session.Events(), harness.EventUserInputRequested)
			switch cause {
			case "vendor":
				cancel, err := json.Marshal(message{Type: "control_cancel_request", RequestID: started.RequestID})
				require.NoError(t, err)
				script.Push(string(cancel))
			case "turn":
				script.Push(string(frames[2].Recv))
			case "stop":
				require.NoError(t, session.Stop())
				reply := controlResponseFor(t, script.Writes(), started.RequestID)
				require.Contains(t, string(reply.Response), `"behavior":"deny"`)
			case "eof":
				require.NoError(t, script.Close())
				require.ErrorIs(t, <-done, harness.ErrTransportClosed)
			}
			cancelled := harnesstest.AwaitEvent(t, session.Events(), harness.EventUserInputRequested)
			require.Equal(t, harness.PhaseCancelled, cancelled.Phase)
			require.Equal(t, started.RequestID, cancelled.RequestID)
			require.Equal(t, started.TurnID, cancelled.TurnID)
			require.Empty(t, cancelled.Questions)
			require.Error(t, session.Respond(started.RequestID, harness.DecisionDeny))
		})
	}
}
