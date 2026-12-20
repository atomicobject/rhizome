package tasks

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCheckOutputRequiresOneCompleteJSONValue(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, output string
		ok           bool
	}{
		{"closing bracket", `{"needed":true}]`, false},
		{"closing brace and garbage", `{"needed":false}}garbage`, false},
		{"second value", `{"needed":false} {}`, false},
		{"valid object", `{"needed":false}`, true},
		{"trailing whitespace", "{\"needed\":false} \n\t", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result, err := parseCheckOutput([]byte(tc.output))
			if !tc.ok {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.False(t, result.Needed)
		})
	}

	// One real check per mode proves malformed output fails the run before
	// any agent work starts.
	shellAvailable(t)
	for _, mode := range []string{"scheduled", "draft"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			dir := newRepo(t, map[string]string{"check.yml": checkingTask})
			commitFile(t, dir, "check.sh", "printf '%s' '{\"needed\":false}}garbage'\n", "set check output")
			agent := &fakeAgent{}
			svc := newService(t, dir, agent, "auto")
			var outcome Outcome
			if mode == "scheduled" {
				summary, err := svc.RunDue(context.Background())
				require.NoError(t, err)
				require.Len(t, summary.Outcomes, 1)
				outcome = summary.Outcomes[0]
			} else {
				var err error
				outcome, err = svc.RunDraft(context.Background(), filepath.Join(dir, TasksDir, "check.yml"))
				require.NoError(t, err)
			}
			require.Equal(t, OutcomeFailed, outcome.Outcome)
			require.Zero(t, agent.calls(), "a failed check must not start agent work")
		})
	}
}
