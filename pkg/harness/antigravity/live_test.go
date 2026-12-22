package antigravity

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
)

// Opt-in live check against the installed, signed-in agy CLI. It runs a
// denied command, an interrupt, and a resume in a new process.
// Run: RHIZOME_HARNESS_LIVE=1 go test -tags fts5 ./pkg/harness/antigravity -run TestLive -v
func TestLiveAntigravity(t *testing.T) {
	if os.Getenv("RHIZOME_HARNESS_LIVE") == "" {
		t.Skip("set RHIZOME_HARNESS_LIVE=1")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	driver := New()
	status, err := driver.Status(ctx)
	if err != nil || !status.Installed || !status.LoggedIn {
		t.Fatalf("expected installed and signed in: %+v %v", status, err)
	}
	t.Logf("version %s, %d models", status.Version, len(status.Models))

	dir := t.TempDir()
	options := harness.SessionOptions{Cwd: dir, PermissionMode: harness.PermissionApprovalRequired, Model: "gemini-3.8-flash", Effort: "low",
		Instructions: "End every reply with the word PINEAPPLE."}
	session, err := driver.StartSession(ctx, options)
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	reply, _ := runTurn(ctx, t, session, "Say hello in three words.", nil)
	if !strings.Contains(reply, "PINEAPPLE") {
		t.Fatalf("instructions not applied: %q", reply)
	}
	if _, approvals := runTurn(ctx, t, session, "Run the shell command `ls`.", nil); approvals == 0 {
		t.Fatalf("expected a permission request for ls")
	}
	if err := session.SetModel(ctx, "gemini-4-neon", "low"); err != nil {
		t.Fatalf("set model: %v", err)
	}
	runTurn(ctx, t, session, "Count from 1 to 300, one number per line.", func() { _ = session.Interrupt(ctx) })
	id := session.ID()
	if err := session.Stop(); err != nil {
		t.Logf("stop: %v", err)
	}

	options.Resume = id
	resumed, err := driver.StartSession(ctx, options)
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	defer resumed.Stop()
	if resumed.ID() != id {
		t.Fatalf("resumed %q, want %q", resumed.ID(), id)
	}
	reply, _ = runTurn(ctx, t, resumed, "What shell command did I ask you to run first? Answer with the command only.", nil)
	if !strings.Contains(reply, "ls") {
		t.Fatalf("resume lost history: %q", reply)
	}
}

// runTurn denies every approval; onText, when set, runs once at the first text.
func runTurn(ctx context.Context, t *testing.T, session harness.Session, prompt string, onText func()) (string, int) {
	t.Helper()
	errs := make(chan error, 1)
	go func() { errs <- session.SendTurn(ctx, prompt) }()
	var reply strings.Builder
	approvals := 0
	for event := range session.Events() {
		t.Logf("event %s item=%s text=%q cmd=%q status=%s phase=%s", event.Kind, event.ItemID, event.Text, event.Command, event.Status, event.Phase)
		switch event.Kind {
		case harness.EventApprovalRequested:
			approvals++
			_ = session.Respond(event.RequestID, harness.DecisionDeny)
		case harness.EventAssistantTextDelta:
			reply.WriteString(event.Text)
			if onText != nil {
				onText()
				onText = nil
			}
		}
		if event.Kind == harness.EventTurnCompleted {
			break
		}
	}
	if err := <-errs; err != nil {
		t.Fatalf("turn: %v", err)
	}
	return reply.String(), approvals
}

// Opt-in live check that a steer reaches the running turn.
func TestLiveSteer(t *testing.T) {
	if os.Getenv("RHIZOME_HARNESS_LIVE") == "" {
		t.Skip("set RHIZOME_HARNESS_LIVE=1")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	session, err := New().StartSession(ctx, harness.SessionOptions{Cwd: t.TempDir(), PermissionMode: harness.PermissionFullAccess})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	defer session.Stop()
	errs := make(chan error, 1)
	go func() { errs <- session.SendTurn(ctx, "Run the shell command `sleep 4`, then say DONE.") }()
	steered, read, reply := false, false, ""
	for event := range session.Events() {
		t.Logf("event %s item=%s text=%q cmd=%q status=%s phase=%s", event.Kind, event.ItemID, event.Text, event.Command, event.Status, event.Phase)
		switch event.Kind {
		case harness.EventCommandExecution:
			if !steered {
				steered = true
				if err := session.(harness.Steerer).Steer(ctx, "steer-1", "Also say the word MANGO."); err != nil {
					t.Fatalf("steer: %v", err)
				}
			}
		case harness.EventSteer:
			read = event.ItemID == "steer-1"
		case harness.EventAssistantTextDelta:
			reply += event.Text
		}
		if event.Kind == harness.EventTurnCompleted {
			break
		}
	}
	if err := <-errs; err != nil || !read || !strings.Contains(reply, "MANGO") {
		t.Fatalf("read=%v reply=%q err=%v", read, reply, err)
	}
}
