//go:build darwin && !fsnotify_fallback

package watchhub

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/fsnotify/fsevents"
)

type fseventsBackend struct {
	stream        *fsevents.EventStream
	drop          func(string) bool
	events        chan BackendEvent
	errors        chan error
	paths         map[string]struct{}
	pathsMu       sync.RWMutex
	streamMu      sync.Mutex
	streamUpdates chan *fsevents.EventStream // swap active stream without spawning new loops
	restartMu     sync.Mutex
	loopOnce      sync.Once
	ctx           context.Context
	cancel        context.CancelFunc
	closeOnce     sync.Once
	started       bool
	startedMu     sync.RWMutex
}

func newFSEventsBackend(eventBuffer int, drop func(string) bool) (Backend, error) {
	if eventBuffer <= 0 {
		eventBuffer = defaultBackendEventBuffer
	}
	return &fseventsBackend{
		drop:          drop,
		events:        make(chan BackendEvent, eventBuffer),
		errors:        make(chan error, 16),
		paths:         make(map[string]struct{}),
		streamUpdates: make(chan *fsevents.EventStream, 1),
	}, nil
}

func newBackend(eventBuffer int, drop func(string) bool) (Backend, error) {
	return newFSEventsBackend(eventBuffer, drop)
}

func (b *fseventsBackend) Start(ctx context.Context) error {
	b.ctx, b.cancel = context.WithCancel(ctx)
	b.startedMu.Lock()
	b.started = true
	b.startedMu.Unlock()
	b.loopOnce.Do(func() {
		go b.loop()
	})
	return b.startStream()
}

func (b *fseventsBackend) startStream() error {
	b.restartMu.Lock()
	defer b.restartMu.Unlock()

	b.pathsMu.RLock()
	paths := make([]string, 0, len(b.paths))
	for p := range b.paths {
		paths = append(paths, p)
	}
	b.pathsMu.RUnlock()

	if len(paths) == 0 {
		b.swapStream(nil)
		return nil
	}

	stream := &fsevents.EventStream{
		Paths:   paths,
		Flags:   fsevents.FileEvents | fsevents.WatchRoot | fsevents.UseExtendedData,
		Latency: 50 * time.Millisecond, // Slight coalescing to reduce noise
	}

	if err := stream.Start(); err != nil {
		return err
	}

	b.swapStream(stream)
	return nil
}

func (b *fseventsBackend) loop() {
	var events <-chan []fsevents.Event
	for {
		select {
		case <-b.ctx.Done():
			return
		case stream := <-b.streamUpdates:
			if stream == nil {
				events = nil
				continue
			}
			events = stream.Events
		case batch, ok := <-events:
			if !ok {
				events = nil
				continue
			}
			for i := 0; i < len(batch); i++ {
				ev := batch[i]
				if i+2 < len(batch) && isAtomicReplacement(ev, batch[i+1], batch[i+2]) {
					b.emit(BackendEvent{Path: ev.Path, Op: OpRemove, IsDirKnown: true})
					b.emit(BackendEvent{Path: batch[i+1].Path, Op: OpWrite, IsDirKnown: true})
					i += 2
					continue
				}
				b.emit(BackendEvent{
					Path:       ev.Path,
					Op:         opFromFSEvents(ev.Flags),
					IsDir:      ev.Flags&fsevents.ItemIsDir != 0,
					IsDirKnown: true,
					MustRescan: ev.Flags&fsevents.MustScanSubDirs != 0,
				})
			}
		}
	}
}

func (b *fseventsBackend) emit(event BackendEvent) {
	// The hub checks the affected tree before honoring a rescan.
	if shouldDropBackendPath(event.Path) || !event.MustRescan && b.drop(event.Path) {
		return
	}
	select {
	case b.events <- event:
	default:
		log.Printf("watchhub/fsevents: event buffer full, dropping: %s", event.Path)
		select {
		case b.errors <- ErrEventOverflow:
		default:
		}
	}
}

func isAtomicReplacement(source, first, second fsevents.Event) bool {
	const fileRename = fsevents.ItemIsFile | fsevents.ItemRenamed
	const createdAndWritten = fsevents.ItemCreated | fsevents.ItemModified
	const allowed = fileRename | createdAndWritten | fsevents.ItemXattrMod | fsevents.ItemInodeMetaMod | fsevents.ItemChangeOwner
	for _, event := range [...]fsevents.Event{source, first, second} {
		if event.Flags&fileRename != fileRename || event.Flags&^allowed != 0 || event.FileID == 0 {
			return false
		}
	}
	// An overwrite reports both the incoming inode and the one it displaced
	// at the same destination. Require the whole sequence in one callback.
	if source.Flags&createdAndWritten != createdAndWritten ||
		source.ID == 0 || first.ID != source.ID+1 || second.ID != first.ID+1 || second.ID == 0 ||
		first.Path != second.Path || first.FileID == second.FileID ||
		(source.FileID != first.FileID && source.FileID != second.FileID) ||
		filepath.Dir(source.Path) != filepath.Dir(first.Path) || paths.CaseKey(source.Path) == paths.CaseKey(first.Path) {
		return false
	}
	var st syscall.Stat_t
	if err := syscall.Lstat(source.Path, &st); !os.IsNotExist(err) {
		return false
	}
	return syscall.Lstat(first.Path, &st) == nil && st.Mode&syscall.S_IFMT == syscall.S_IFREG && st.Nlink == 1 && st.Ino == source.FileID
}

func (b *fseventsBackend) Close() error {
	b.closeOnce.Do(func() {
		if b.cancel != nil {
			b.cancel()
		}
		b.swapStream(nil)
	})
	return nil
}

func (b *fseventsBackend) AddPath(path string) error {
	// Resolve symlinks for FSEvents (it reports real paths)
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		if os.IsNotExist(err) {
			resolved = path
		} else {
			return err
		}
	}

	b.pathsMu.Lock()
	b.paths[resolved] = struct{}{}
	b.pathsMu.Unlock()

	// If already started, restart the stream to pick up new path
	b.startedMu.RLock()
	started := b.started
	b.startedMu.RUnlock()

	if started {
		if err := b.startStream(); err != nil {
			return err
		}
		return nil
	}
	return nil
}

func (b *fseventsBackend) RemovePath(path string) error {
	resolved, _ := filepath.EvalSymlinks(path)
	if resolved == "" {
		resolved = path
	}

	b.pathsMu.Lock()
	delete(b.paths, resolved)
	b.pathsMu.Unlock()

	// Restart stream if running
	b.startedMu.RLock()
	started := b.started
	b.startedMu.RUnlock()

	if started {
		return b.startStream()
	}
	return nil
}

func (b *fseventsBackend) Events() <-chan BackendEvent {
	return b.events
}

func (b *fseventsBackend) Errors() <-chan error {
	return b.errors
}

func (b *fseventsBackend) IsRecursive() bool {
	return true
}

func (b *fseventsBackend) WatchList() []string {
	b.pathsMu.RLock()
	defer b.pathsMu.RUnlock()
	paths := make([]string, 0, len(b.paths))
	for p := range b.paths {
		paths = append(paths, p)
	}
	return paths
}

func opFromFSEvents(flags fsevents.EventFlags) Op {
	var out Op
	if flags&fsevents.ItemCreated != 0 {
		out |= OpCreate
	}
	if flags&fsevents.ItemModified != 0 {
		out |= OpWrite
	}
	if flags&fsevents.ItemRemoved != 0 {
		out |= OpRemove
	}
	if flags&fsevents.ItemRenamed != 0 {
		out |= OpRename
	}
	if flags&fsevents.ItemInodeMetaMod != 0 ||
		flags&fsevents.ItemChangeOwner != 0 ||
		flags&fsevents.ItemXattrMod != 0 {
		out |= OpChmod
	}
	return out
}

func (b *fseventsBackend) swapStream(next *fsevents.EventStream) {
	b.streamMu.Lock()
	prev := b.stream
	b.stream = next
	b.streamMu.Unlock()

	if prev != nil && prev != next {
		prev.Stop()
	}

	b.publishStream(next)
}

func (b *fseventsBackend) publishStream(next *fsevents.EventStream) {
	select {
	case b.streamUpdates <- next:
		return
	default:
	}
	select {
	case <-b.streamUpdates:
	default:
	}
	b.streamUpdates <- next
}
