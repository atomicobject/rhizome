package agentchat

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atomicobject/rhizome/pkg/harness"
	vaultconfig "github.com/atomicobject/rhizome/pkg/vault/config"
	"github.com/stretchr/testify/require"
)

func newIdleChat(t *testing.T) steerChat {
	t.Helper()
	env := setTestSettings(t, Settings{Harness: harness.KindCodex})
	chat := steerChat{ctx: vaultconfig.WithEnv(context.Background(), env), fake: newFakeHarness(), vaultPath: t.TempDir()}
	var err error
	chat.service, err = NewService(chat.ctx, chat.vaultPath, map[harness.Kind]harness.Harness{harness.KindCodex: chat.fake})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, chat.service.Close()) })
	created, err := chat.service.CreateSession(chat.ctx, "Unnamed")
	require.NoError(t, err)
	chat.sessionID = created.Session.ID
	return chat
}

// newUnnamedChat opens a chat whose first turn, "work", the harness has but
// has not named yet.
func newUnnamedChat(t *testing.T) steerChat {
	t.Helper()
	chat := newIdleChat(t)
	_, err := chat.service.SendMessage(chat.ctx, chat.sessionID, "work")
	require.NoError(t, err)
	require.Equal(t, "work", receive(t, chat.fake.session.turns))
	return chat
}

func (c steerChat) settled(t *testing.T) {
	t.Helper()
	require.Eventually(t, func() bool { return !c.service.turnRunning(c.sessionID) }, 5*time.Second, time.Millisecond)
}

func TestRetryAfterADisconnectBeforeTheTurnIsNamedSaysItIsARetry(t *testing.T) {
	chat := newUnnamedChat(t)
	first := chat.fake.session
	chat.fake.session = newFakeSession()
	first.turnResults <- harness.Phase(harness.ErrTransportClosed, errors.New("codex exited"))
	chat.settled(t)

	_, err := chat.service.Retry(chat.ctx, chat.sessionID, "")
	require.NoError(t, err)
	require.Contains(t, receive(t, chat.fake.session.turns), "[Rhizome retry]")
}

func TestRetryAfterARestartBeforeTheTurnIsNamedSaysItIsARetry(t *testing.T) {
	chat := newUnnamedChat(t)
	store := chat.service.store.(*Store)
	require.NoError(t, store.Reconcile(chat.ctx))
	record, _, err := store.QueueRetry(chat.ctx, chat.sessionID, "")
	require.NoError(t, err)
	require.True(t, record.retry)
}

// Another window can read the chat after the error and before the turn ends.
func TestATurnThatDisconnectsAfterItsErrorStillReportsItsEnd(t *testing.T) {
	chat := newSteerChat(t, false)
	chat.fake.session.events <- harness.Event{Kind: harness.EventError, TurnID: "turn-1", Text: "codex exited"}
	var seen int64
	require.Eventually(t, func() bool {
		thread, err := chat.service.GetSession(chat.ctx, chat.sessionID)
		require.NoError(t, err)
		last := thread.Events[len(thread.Events)-1]
		seen = last.ID
		return last.Type == string(harness.EventError) && thread.Session.TurnRunning
	}, 5*time.Second, time.Millisecond)

	chat.fake.session.turnResults <- harness.Phase(harness.ErrTransportClosed, errors.New("codex exited"))
	chat.settled(t)
	later, err := chat.service.EventsAfter(chat.ctx, chat.sessionID, seen)
	require.NoError(t, err)
	require.Equal(t, []string{string(harness.EventTurnCompleted)}, eventTypes(later), "the error is not repeated")
	require.Equal(t, statusFailed, later[0].Result.Status)
	require.Contains(t, later[0].Result.TurnID, "turn-1")
}

func TestRetryRefusesAMessageWhoseAttachmentIsGone(t *testing.T) {
	chat := newUnnamedChat(t)
	file, err := chat.service.SaveAttachment("notes.pdf", strings.NewReader("contents"))
	require.NoError(t, err)
	chat.fake.session.turnResults <- errors.New("boom")
	chat.settled(t)
	_, err = chat.service.Submit(chat.ctx, chat.sessionID, SendMessageRequest{Content: "Read [1].", Citations: []Citation{{
		ID: "c1", Number: 1, Kind: "file", Label: "notes.pdf", CapturedAt: time.Now().UTC().Format(time.RFC3339),
		Source: CitationSource{Kind: "file", Title: "notes.pdf", Path: file.Path},
	}}})
	require.NoError(t, err)
	receive(t, chat.fake.session.turns)
	chat.fake.session.turnResults <- errors.New("boom")
	chat.settled(t)

	require.NoError(t, os.Remove(filepath.Join(chat.vaultPath, file.Path)))
	_, err = chat.service.Retry(chat.ctx, chat.sessionID, "")
	require.ErrorContains(t, err, "Attachment notes.pdf is no longer available. Attach it again.")
	require.False(t, chat.service.turnRunning(chat.sessionID))
}

// dispatchHeldStore holds a turn's dispatch write until the turn is canceled.
type dispatchHeldStore struct {
	chatStore
	writing chan struct{}
}

func (s dispatchHeldStore) MarkDispatched(ctx context.Context, _ string) error {
	close(s.writing)
	<-ctx.Done()
	return ctx.Err()
}

func TestStopDuringTheDispatchWriteSendsNothing(t *testing.T) {
	chat := newIdleChat(t)
	held := dispatchHeldStore{chatStore: chat.service.store, writing: make(chan struct{})}
	chat.service.store = held
	_, err := chat.service.SendMessage(chat.ctx, chat.sessionID, "stop me")
	require.NoError(t, err)
	receive(t, held.writing)
	require.NoError(t, chat.service.Interrupt(chat.ctx, chat.sessionID))
	chat.settled(t)
	require.Empty(t, chat.fake.session.interrupts, "the harness has no turn to interrupt")
	require.Empty(t, chat.fake.session.turns, "the message was not sent")
}
