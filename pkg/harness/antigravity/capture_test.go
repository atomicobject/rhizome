package antigravity

import (
	"encoding/json"
	"testing"

	"github.com/atomicobject/rhizome/pkg/harness"
	"github.com/atomicobject/rhizome/pkg/harness/harnesstest"
	"github.com/stretchr/testify/require"
)

func TestCapturedACPQuestionAndSubagentUpdates(t *testing.T) {
	for name, tool := range map[string]string{"question": "ask_question", "subagent": "invoke_subagent"} {
		t.Run(name, func(t *testing.T) {
			matched := false
			for _, frame := range harnesstest.ReadCapture(t, "testdata/"+name+"-1.5.20.golden.jsonl") {
				var message rpcMessage
				require.NoError(t, json.Unmarshal(frame.Recv, &message))
				if message.Method != "session/update" {
					continue
				}
				require.Empty(t, message.ID)
				var update updateNotification
				require.NoError(t, json.Unmarshal(message.Params, &update))
				if update.Update.Name == tool {
					event := toolEvent(harness.Event{}, update.Update.toolCall, update.Update.Content, update.Update.SessionUpdate == "tool_call")
					require.Equal(t, harness.EventToolCall, event.Kind)
					require.NotEmpty(t, event.Input)
					matched = true
				}
			}
			require.True(t, matched)
		})
	}
}
