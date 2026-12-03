//go:build darwin && !fsnotify_fallback

package watchhub

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/fsnotify/fsevents"
	"github.com/stretchr/testify/require"
)

// FSEvents watches recursively, so a nested file arrives as one event on the
// root's stream. Feed the loop a batch directly: delivery timing belongs to
// fseventsd, which no test can bound under load.
func TestFSEventsBackend_TranslatesNestedFileEvent(t *testing.T) {
	backend, err := newFSEventsBackend(8, func(string) bool { return false })
	require.NoError(t, err)
	b := backend.(*fseventsBackend)
	b.ctx, b.cancel = context.WithCancel(t.Context())
	t.Cleanup(func() { _ = b.Close() })
	go b.loop()

	batches := make(chan []fsevents.Event, 1)
	b.publishStream(&fsevents.EventStream{Events: batches})
	target := filepath.Join(t.TempDir(), "a", "b", "note.md")
	batches <- []fsevents.Event{{Path: target, Flags: fsevents.ItemCreated | fsevents.ItemModified | fsevents.ItemIsFile}}

	select {
	case ev := <-b.Events():
		require.Equal(t, BackendEvent{Path: target, Op: OpCreate | OpWrite, IsDir: false, IsDirKnown: true}, ev)
	case <-time.After(5 * time.Second):
		t.Fatal("nested FSEvents file event was not translated")
	}
}

func TestFSEventsBackend_AtomicSaveAdmission(t *testing.T) {
	const (
		fileRename = fsevents.ItemIsFile | fsevents.ItemRenamed
		tempRename = fileRename | fsevents.ItemCreated | fsevents.ItemModified | fsevents.ItemXattrMod
	)
	for _, tc := range []struct {
		name   string
		change func([]fsevents.Event) []fsevents.Event
		mutate func(temp, note string) error
		scoped bool
	}{
		{name: "replacement", scoped: true},
		{name: "replacement with overwritten inode reported first", scoped: true, change: func(events []fsevents.Event) []fsevents.Event {
			events[1].FileID, events[2].FileID = events[2].FileID, events[1].FileID
			return events
		}},
		{name: "ordinary move", change: func(events []fsevents.Event) []fsevents.Event {
			events[0].Flags = fileRename
			return events[:2]
		}},
		{name: "move over an existing note", change: func(events []fsevents.Event) []fsevents.Event {
			events[0].Flags = fileRename
			return events
		}},
		{name: "missing source record", change: func(events []fsevents.Event) []fsevents.Event {
			return events[1:]
		}},
		{name: "missing overwritten file record", change: func(events []fsevents.Event) []fsevents.Event {
			return events[:2]
		}},
		{name: "missing source identity", change: func(events []fsevents.Event) []fsevents.Event {
			events[0].FileID = 0
			return events
		}},
		{name: "gap in event IDs", change: func(events []fsevents.Event) []fsevents.Event {
			events[2].ID++
			return events
		}},
		{name: "destination changed again", change: func(events []fsevents.Event) []fsevents.Event {
			for i := range events {
				events[i].FileID += 2
			}
			return events
		}},
		{name: "destination disappeared", mutate: func(_, note string) error { return os.Remove(note) }},
		{name: "source reappeared", mutate: func(temp, _ string) error { return os.WriteFile(temp, nil, 0o600) }},
		{name: "directory moves", change: func(events []fsevents.Event) []fsevents.Event {
			for i := range events {
				events[i].Flags = events[i].Flags&^fsevents.ItemIsFile | fsevents.ItemIsDir
			}
			return events
		}},
		{name: "lost events", change: func(events []fsevents.Event) []fsevents.Event {
			events[2].Flags |= fsevents.MustScanSubDirs | fsevents.KernelDropped
			return events
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			temp, note := filepath.Join(root, "note.md.tmp"), filepath.Join(root, "note.md")
			require.NoError(t, os.WriteFile(note, []byte("original"), 0o600))
			require.NoError(t, os.WriteFile(temp, []byte("replacement"), 0o600))
			var original, replacement syscall.Stat_t
			require.NoError(t, syscall.Lstat(note, &original))
			require.NoError(t, syscall.Lstat(temp, &replacement))
			require.NoError(t, os.Rename(temp, note))

			backend, err := newFSEventsBackend(8, func(string) bool { return false })
			require.NoError(t, err)
			b := backend.(*fseventsBackend)
			b.ctx, b.cancel = context.WithCancel(t.Context())
			t.Cleanup(func() { _ = b.Close() })
			go b.loop()
			batches := make(chan []fsevents.Event, 1)
			b.publishStream(&fsevents.EventStream{Events: batches})
			events := []fsevents.Event{
				{Path: temp, Flags: tempRename, ID: 101, FileID: replacement.Ino},
				{Path: note, Flags: fileRename, ID: 102, FileID: replacement.Ino},
				{Path: note, Flags: fileRename, ID: 103, FileID: original.Ino},
			}
			if tc.change != nil {
				events = tc.change(events)
			}
			if tc.mutate != nil {
				require.NoError(t, tc.mutate(temp, note))
			}
			marker := filepath.Join(root, "later.md")
			batches <- append(events, fsevents.Event{Path: marker, Flags: fsevents.ItemIsFile | fsevents.ItemModified})
			if tc.scoped {
				require.Equal(t, BackendEvent{Path: temp, Op: OpRemove, IsDirKnown: true}, receiveBackendEvent(t, b))
				require.Equal(t, BackendEvent{Path: note, Op: OpWrite, IsDirKnown: true}, receiveBackendEvent(t, b))
			} else {
				for _, ev := range events {
					require.Equal(t, BackendEvent{
						Path: ev.Path, Op: opFromFSEvents(ev.Flags), IsDir: ev.Flags&fsevents.ItemIsDir != 0,
						IsDirKnown: true, MustRescan: ev.Flags&fsevents.MustScanSubDirs != 0,
					}, receiveBackendEvent(t, b))
				}
			}
			require.Equal(t, BackendEvent{Path: marker, Op: OpWrite, IsDirKnown: true}, receiveBackendEvent(t, b))
		})
	}
}

func receiveBackendEvent(t *testing.T, backend Backend) BackendEvent {
	t.Helper()
	select {
	case event := <-backend.Events():
		return event
	case <-time.After(5 * time.Second):
		t.Fatal("FSEvents callback did not publish a file event")
		return BackendEvent{}
	}
}
