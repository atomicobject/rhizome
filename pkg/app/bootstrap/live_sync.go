package bootstrap

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/atomicobject/rhizome/pkg/app/bootstrap/lane"
	"github.com/atomicobject/rhizome/pkg/fileio"
	vaultpaths "github.com/atomicobject/rhizome/pkg/paths"
	semdb "github.com/atomicobject/rhizome/pkg/store"
)

// ErrWatcherPending reports that the runtime cannot yet show that its read
// models reflect every note change completed before the call.
var ErrWatcherPending = errors.New("vault runtime has unapplied filesystem changes")

// errSourceRowsUnpublished reports that a batch dropped the metadata state and
// has not republished it, so the stored rows say nothing about the sources.
var errSourceRowsUnpublished = errors.New("note metadata rows are not published")

// SyncWatcher returns once every selected note change completed before the
// call is applied to the persisted metadata rows the read models are built
// from (SPEC-0115). It compares sources on disk with those rows, so a change
// whose filesystem event has not reached the watcher still counts, and it
// treats received watcher input the comparison cannot vouch for as waiting.
// Waiting work goes to one ownership batch that starts after the call;
// anything still waiting afterward, or an
// index rebuild in progress, returns ErrWatcherPending. Schema, configuration,
// and ontology currency are the caller's checks.
func (rt *LiveRuntime) SyncWatcher(ctx context.Context) error {
	w := rt.liveWatcher.Load()
	if w == nil || w.lane == nil {
		return ErrWatcherPending
	}
	// A rebuild can republish rows without any source change and holds the
	// lane for its whole run; the caller's own refresh is no slower.
	if status := w.lane.Status(); status.Busy && (status.JobKind == lane.KindBootCatchUp || status.JobKind == lane.KindExplicitIndex) {
		return ErrWatcherPending
	}
	changed, waiting, err := rt.sharedSourceChanges(ctx, w, rt.sourceChecks.Load())
	if errors.Is(err, errSourceRowsUnpublished) {
		// Usually a running batch has yet to republish its rows. The batch
		// after it also repairs a transition that was interrupted.
		if err := w.awaitOwnershipBatch(ctx); err != nil {
			return err
		}
		changed, waiting, err = rt.sharedSourceChanges(ctx, w, rt.sourceChecks.Load())
		if errors.Is(err, errSourceRowsUnpublished) {
			// This index has never published rows, so discover every note.
			w.retainInputs(nil, true, map[string]int64{"unspecified_resync": 1})
			waiting, err = true, nil
		}
	}
	if err != nil || (len(changed) == 0 && !waiting) {
		return err
	}
	w.prepareSync(changed)
	if err := w.awaitOwnershipBatch(ctx); err != nil {
		return err
	}
	changed, waiting, err = rt.sharedSourceChanges(ctx, w, rt.sourceChecks.Load())
	if errors.Is(err, errSourceRowsUnpublished) || (err == nil && (len(changed) > 0 || waiting)) {
		return ErrWatcherPending
	}
	return err
}

// awaitOwnershipBatch waits for one batch that starts after the call.
func (w *unifiedSemanticWatcher) awaitOwnershipBatch(ctx context.Context) error {
	handle := w.processOwnershipBatch()
	if handle == nil {
		return ErrWatcherPending
	}
	select {
	case <-handle.Done():
		return handle.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
}

// sharedSourceChanges lets concurrent callers share one clean check. begun is
// the number of checks started when the caller arrived, so a later check saw
// every change completed before the call.
func (rt *LiveRuntime) sharedSourceChanges(ctx context.Context, w *unifiedSemanticWatcher, begun uint64) (map[string]watchDirtyKind, bool, error) {
	rt.sourceCheckOnce.Do(func() { rt.sourceCheckSlot = make(chan struct{}, 1) })
	select {
	case rt.sourceCheckSlot <- struct{}{}:
		defer func() { <-rt.sourceCheckSlot }()
	case <-ctx.Done():
		return nil, false, ctx.Err()
	}
	// Both cases can be ready at once.
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	if rt.cleanSourceCheck > begun {
		return nil, false, nil
	}
	check := rt.sourceChecks.Add(1)
	changed, waiting, err := rt.sourceChanges(ctx, w)
	if err == nil && len(changed) == 0 && !waiting {
		rt.cleanSourceCheck = check
	}
	return changed, waiting, err
}

// sourceChanges reports selected notes created, removed, or rewritten since
// their persisted metadata rows were captured. A size or modification-second
// difference decides without reading. Otherwise the note's content hash is
// compared once per exact stat (nanosecond time and size), so a rewrite that
// keeps the size and second is caught whenever it happened, while unchanged
// notes cost only a stat after the first check. waiting reports work only a
// batch can settle: a pending resync or configuration, ignore, or schema
// change, and a stored note that discovery no longer returns while its file
// remains.
func (rt *LiveRuntime) sourceChanges(ctx context.Context, w *unifiedSemanticWatcher) (map[string]watchDirtyKind, bool, error) {
	store := rt.IntelStore()
	if store == nil {
		return nil, false, ErrWatcherPending
	}
	policy, err := rt.noteSelectionPolicy()
	if err != nil {
		return nil, false, err
	}
	vaultDef := rt.currentOwnershipVaultDefinition()
	discovered, err := rt.discovery.Files(vaultDef)
	if err != nil {
		return nil, false, err
	}
	stored, err := rt.sourceRows(ctx, store)
	if err != nil {
		return nil, false, err
	}
	abs := func(rel string) string { return filepath.Join(vaultDef.BasePath(), filepath.FromSlash(rel)) }
	changed := map[string]watchDirtyKind{}
	pending, resync := w.waitingInput()
	selected := make(map[string]struct{}, len(discovered))
	paths := make([]string, 0, len(discovered))
	for _, raw := range discovered {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		notePath, err := vaultpaths.CleanNotePath(raw)
		if err != nil {
			continue
		}
		rel := notePath.String()
		// Stored notes were admitted when indexed; only a new path needs the
		// ownership selector.
		if _, known := stored[rel]; !known && policy.admit != nil && !policy.admit(notePath) {
			continue
		}
		if _, seen := selected[rel]; !seen {
			selected[rel] = struct{}{}
			paths = append(paths, rel)
		}
	}
	kinds := make([]watchDirtyKind, len(paths))
	err = fileio.Each(len(paths), func(i int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		row, known := stored[paths[i]]
		kind, err := rt.sourceChange(w, paths[i], abs(paths[i]), row, known)
		kinds[i] = kind
		return err
	})
	if err != nil {
		return nil, false, err
	}
	for i, kind := range kinds {
		if kind != "" {
			changed[paths[i]] = kind
		}
	}
	// Bookkeeping follows the selected notes, so paths that were deleted,
	// renamed, or never notes do not accumulate in a long-lived runtime.
	w.pruneEvents(selected)
	rt.pruneSources(selected)
	waiting := false
	for rel := range stored {
		if _, ok := selected[rel]; ok {
			continue
		}
		if _, err := os.Stat(abs(rel)); errors.Is(err, fs.ErrNotExist) {
			changed[rel] = watchDirtyRemoved
		} else {
			waiting = true
		}
	}
	waiting = waiting || resync
	// Note events need no batch of their own: the comparison above already
	// rehashed each note once per new event, so a late duplicate costs one read.
	for _, rel := range pending {
		waiting = waiting || classifyInternalChange(rel).any()
	}
	return changed, waiting, nil
}

// sourceChange compares one selected note with its stored row. An empty kind
// means the row is current.
func (rt *LiveRuntime) sourceChange(w *unifiedSemanticWatcher, rel, abs string, row semdb.NoteMetadataRow, known bool) (watchDirtyKind, error) {
	info, err := os.Stat(abs)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if known {
			return watchDirtyRemoved, nil
		}
		return "", nil
	case err != nil:
		return "", err
	case !known:
		return watchDirtyCreated, nil
	case info.Size() != row.Size || info.ModTime().Unix() != row.Mtime:
		return watchDirtyModified, nil
	}
	// A new event for the note voids its remembered stat, so a rewrite that
	// kept its size and exact timestamp, such as a restore, is hashed once more.
	events := w.events(rel)
	if rt.sourceVerified(rel, info, row.ContentHash, events) {
		return "", nil
	}
	kind, err := contentChange(abs, row)
	if err == nil && kind == "" {
		rt.rememberSource(rel, info, row.ContentHash, events)
	}
	return kind, err
}

// storedSources is the metadata rows of one store at one write generation.
type storedSources struct {
	store      *semdb.Store
	generation int64
	rows       map[string]semdb.NoteMetadataRow
}

// sourceRows returns the stored rows by path. Every store write, from any
// process, moves the generation, which is read before the rows so a write in
// between only makes the next call load them again.
func (rt *LiveRuntime) sourceRows(ctx context.Context, store *semdb.Store) (map[string]semdb.NoteMetadataRow, error) {
	generation, err := store.WriteGeneration(ctx)
	if err != nil {
		return nil, err
	}
	if held := rt.storedSources.Load(); held != nil && held.store == store && held.generation == generation {
		return held.rows, nil
	}
	rows, published, err := store.PublishedNoteMetadataRows(ctx)
	if err != nil {
		return nil, err
	}
	if !published {
		return nil, errSourceRowsUnpublished
	}
	stored := make(map[string]semdb.NoteMetadataRow, len(rows))
	for _, row := range rows {
		stored[row.Path] = row
	}
	rt.storedSources.Store(&storedSources{store: store, generation: generation, rows: stored})
	return stored, nil
}

// sourceWitness is the exact stat at which a note's content matched its row.
type sourceWitness struct {
	size   int64
	mtime  time.Time
	hash   string
	events uint64
}

func (rt *LiveRuntime) sourceVerified(rel string, info fs.FileInfo, hash string, events uint64) bool {
	rt.sourcesMu.Lock()
	defer rt.sourcesMu.Unlock()
	seen, ok := rt.verifiedSources[rel]
	return ok && seen.hash == hash && seen.events == events && seen.size == info.Size() && seen.mtime.Equal(info.ModTime())
}

func (rt *LiveRuntime) pruneSources(keep map[string]struct{}) {
	rt.sourcesMu.Lock()
	defer rt.sourcesMu.Unlock()
	for rel := range rt.verifiedSources {
		if _, ok := keep[rel]; !ok {
			delete(rt.verifiedSources, rel)
		}
	}
}

func (rt *LiveRuntime) rememberSource(rel string, info fs.FileInfo, hash string, events uint64) {
	rt.sourcesMu.Lock()
	defer rt.sourcesMu.Unlock()
	if rt.verifiedSources == nil {
		rt.verifiedSources = map[string]sourceWitness{}
	}
	rt.verifiedSources[rel] = sourceWitness{size: info.Size(), mtime: info.ModTime(), hash: hash, events: events}
}

// contentChange compares a stored note's file with the hash its row recorded.
func contentChange(abs string, row semdb.NoteMetadataRow) (watchDirtyKind, error) {
	content, err := os.ReadFile(abs)
	if errors.Is(err, fs.ErrNotExist) {
		return watchDirtyRemoved, nil
	}
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(content)
	if hex.EncodeToString(sum[:]) != row.ContentHash {
		return watchDirtyModified, nil
	}
	return "", nil
}

// waitingInput lists paths the watcher received and whether a resync is pending.
func (w *unifiedSemanticWatcher) waitingInput() ([]string, bool) {
	w.pendingMu.Lock()
	defer w.pendingMu.Unlock()
	out := make([]string, 0, len(w.pendingByRel))
	for rel := range w.pendingByRel {
		out = append(out, rel)
	}
	return out, w.pendingResync || w.pendingStartupReconcile || len(w.pendingAtomicParentDirs) > 0
}

// prepareSync hands disk changes to the next batch as watcher input, preserving
// any newer events already received for the same paths.
func (w *unifiedSemanticWatcher) prepareSync(changed map[string]watchDirtyKind) {
	w.pendingMu.Lock()
	defer w.pendingMu.Unlock()
	if w.pendingByRel == nil {
		w.pendingByRel = make(map[string]watchDirtyKind, len(changed))
	}
	for rel, kind := range changed {
		if _, newer := w.pendingByRel[rel]; !newer {
			w.pendingByRel[rel] = kind
		}
	}
}
