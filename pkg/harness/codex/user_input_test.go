package codex

import (
	"encoding/json"
	"testing"

	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/harness/harnesstest"
	"github.com/stretchr/testify/require"
)

func TestCapturedCodexQuestion(t *testing.T) {
	for _, name := range []string{"default", "decline"} {
		t.Run(name, func(t *testing.T) {
			frames := harnesstest.ReadCapture(t, "testdata/question-"+name+"-0.172.0.golden.jsonl")
			session, script, done := startCapturedCodexTurn(t, frames[0])
			for _, frame := range frames[:3] {
				script.Push(string(frame.Recv))
			}
			event := harnesstest.AwaitEvent(t, session.Events(), harness.EventUserInputRequested)
			require.Len(t, event.Questions, 2)
			first, second := event.Questions[0], event.Questions[1]
			require.Equal(t, "color", first.ID)
			require.True(t, first.AllowOther)
			require.False(t, second.MultiSelect)
			require.Error(t, session.Respond(event.RequestID, harness.DecisionAllow))
			require.Error(t, session.RespondUserInput(event.RequestID, []harness.UserInputAnswer{{QuestionID: "unknown", Answers: []string{"Red"}}}))
			if name == "decline" {
				require.NoError(t, session.Respond(event.RequestID, harness.DecisionDeny))
			} else {
				require.NoError(t, session.RespondUserInput(event.RequestID, []harness.UserInputAnswer{
					{QuestionID: first.ID, Answers: []string{first.Options[0].Label}},
					{QuestionID: second.ID, Answers: []string{second.Options[0].Label}},
				}))
			}
			var expected rpcMessage
			require.NoError(t, json.Unmarshal(frames[3].Send, &expected))
			require.JSONEq(t, string(expected.Result), string(responseWithID(t, script.Writes(), event.RequestID).Result))
			for _, frame := range frames[4:] {
				script.Push(string(frame.Recv))
			}
			require.NoError(t, <-done)
			require.Error(t, session.Respond(event.RequestID, harness.DecisionDeny))
		})
	}
}

func TestCodexQuestionCancellation(t *testing.T) {
	for _, cause := range []string{"vendor", "turn", "stop", "eof"} {
		t.Run(cause, func(t *testing.T) {
			frames := harnesstest.ReadCapture(t, "testdata/question-default-0.172.0.golden.jsonl")
			session, script, done := startCapturedCodexTurn(t, frames[0])
			for _, frame := range frames[:3] {
				script.Push(string(frame.Recv))
			}
			started := harnesstest.AwaitEvent(t, session.Events(), harness.EventUserInputRequested)
			switch cause {
			case "vendor":
				script.Push(string(frames[4].Recv))
			case "turn":
				script.Push(string(frames[len(frames)-1].Recv))
			case "stop":
				require.NoError(t, session.Stop())
				reply := responseWithID(t, script.Writes(), started.RequestID)
				require.JSONEq(t, `{"answers":{}}`, string(reply.Result))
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
