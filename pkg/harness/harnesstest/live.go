package harnesstest

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
)

func LiveQuestion(t testing.TB, driver harness.Harness, model, tool string) {
	t.Helper()
	if os.Getenv("RHIZOME_HARNESS_LIVE") != "1" {
		t.Skip("set RHIZOME_HARNESS_LIVE=1")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	session, err := driver.StartSession(ctx, harness.SessionOptions{
		Cwd: t.TempDir(), Model: model, Effort: "low", PermissionMode: harness.PermissionApprovalRequired,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer session.Stop()
	done := make(chan error, 1)
	go func() {
		done <- session.SendTurn(ctx, "Use the native "+tool+" tool now. Ask a single structured question with options Red and Blue. Enable Other if you can. Then reply with the answer you received. Use no other tool.")
	}()
	var reply strings.Builder
	answered := false
	for {
		select {
		case event, ok := <-session.Events():
			if !ok {
				t.Fatal("session closed before the turn completed")
			}
			switch event.Kind {
			case harness.EventApprovalRequested:
				_ = session.Respond(event.RequestID, harness.DecisionDeny)
			case harness.EventUserInputRequested:
				if event.Phase == harness.PhaseStarted && len(event.Questions) == 1 {
					err := session.RespondUserInput(event.RequestID, []harness.UserInputAnswer{
						{QuestionID: event.Questions[0].ID, Answers: []string{"Violet"}},
					})
					if err != nil {
						t.Fatal(err)
					}
					answered = true
				}
			case harness.EventAssistantTextDelta:
				reply.WriteString(event.Text)
			case harness.EventTurnCompleted:
				if err := <-done; err != nil {
					t.Fatal(err)
				}
				if !answered || !strings.Contains(reply.String()+" "+event.Text, "Violet") {
					t.Fatalf("expected the native question and returned answer, answered=%v, reply=%q", answered, reply.String()+" "+event.Text)
				}
				return
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
}

// AwaitEvent reads through the first event of the requested kind within one second.
func AwaitEvent(t *testing.T, events <-chan harness.Event, kind harness.EventKind) harness.Event {
	t.Helper()
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	for {
		select {
		case event := <-events:
			if event.Kind == kind {
				return event
			}
		case <-timer.C:
			t.Fatalf("timed out waiting for %s", kind)
		}
	}
}
