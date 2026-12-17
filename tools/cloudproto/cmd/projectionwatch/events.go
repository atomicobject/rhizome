package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/pkg/paths"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/assetroots"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"github.com/atomicobject/rhizome/pkg/vault/watchhub"
)

type sourceWitness struct {
	size   int64
	mtime  time.Time
	hash   string
	events uint64
}

type internalChangeEffect struct {
	reloadSelection bool
	refreshOntology bool
}

func (e internalChangeEffect) any() bool {
	return e.reloadSelection || e.refreshOntology
}

func (w *projectionWatcher) sourceChanges(ctx context.Context) (map[string]struct{}, bool, bool, error) {
	cfg := w.cfg.Load()
	vaultDef := cfg.vaultDef
	discovered, err := obsidian.DiscoverFiles(vaultDef)
	if err != nil {
		return nil, false, false, err
	}
	state, err := w.store.GetNoteMetadataState(ctx)
	if err != nil {
		return nil, false, false, err
	}
	_, pendingReconcile, err := w.store.PendingOwnershipReconciliation(ctx)
	if err != nil {
		return nil, false, false, err
	}
	unreadyDerived, err := w.store.HasUnreadyDerivedWork(ctx)
	if err != nil {
		return nil, false, false, err
	}
	rows, err := w.store.CurrentNoteMetadataRows(ctx)
	if err != nil {
		return nil, false, false, err
	}
	stored := make(map[string]semdb.NoteMetadataRow, len(rows))
	for _, row := range rows {
		stored[row.Path] = row
	}
	abs := func(rel string) string { return filepath.Join(vaultDef.BasePath(), filepath.FromSlash(rel)) }
	changed := map[string]struct{}{}
	pending, resync := w.waitingInput()
	unseen := make(map[string]struct{}, len(rows))
	selected := make(map[string]struct{}, len(discovered))
	for rel := range stored {
		unseen[rel] = struct{}{}
	}
	links := paths.NewSymlinkCache()
	for _, raw := range discovered {
		if err := ctx.Err(); err != nil {
			return nil, false, false, err
		}
		notePath, err := paths.CleanNotePath(raw)
		if err != nil {
			continue
		}
		rel := notePath.String()
		row, known := stored[rel]
		if !known && !cfg.admitNote(notePath, w.formats, links) {
			continue
		}
		delete(unseen, rel)
		selected[rel] = struct{}{}
		info, err := os.Stat(abs(rel))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			if known {
				changed[rel] = struct{}{}
			}
		case err != nil:
			return nil, false, false, err
		case !known || info.Size() != row.Size || info.ModTime().Unix() != row.Mtime:
			changed[rel] = struct{}{}
		case w.sourceVerified(rel, info, row.ContentHash, w.events(rel)):
		default:
			differs, err := contentDiffers(abs(rel), row.ContentHash)
			if err != nil {
				return nil, false, false, err
			}
			if differs {
				changed[rel] = struct{}{}
			} else {
				w.rememberSource(rel, info, row.ContentHash, w.events(rel))
			}
		}
	}
	w.pruneEvents(selected)
	w.pruneSources(selected)
	needsFullSync := !state.Ready || state.LoadedAt <= 0
	waiting := needsFullSync || pendingReconcile || unreadyDerived || resync
	for rel := range unseen {
		if _, err := os.Stat(abs(rel)); errors.Is(err, fs.ErrNotExist) {
			changed[rel] = struct{}{}
		} else {
			needsFullSync = true
			waiting = true
		}
	}
	for _, rel := range pending {
		waiting = waiting || classifyInternalChange(rel).any()
	}
	return changed, needsFullSync, waiting, nil
}

func (w *projectionWatcher) retainHubEvents(_ context.Context, events []watchhub.WatchEvent) {
	cfg := w.cfg.Load()
	dirty := make(map[string]struct{}, len(events))
	resync := false
	for _, event := range events {
		rel := filepath.ToSlash(strings.TrimSpace(event.RelPath))
		if rel == "" || event.Ignored || w.shouldDropVaultRelPath(cfg, rel) {
			continue
		}
		effect := classifyInternalChange(rel)
		if !effect.any() && watchhub.HasHiddenSegment(rel) && !hiddenPathExplicitlyIncluded(cfg.noteIncludes, rel, event.IsDir) {
			// On macOS kqueue fallback, atomic saves (notes/.tmp -> notes/a.md)
			// emit only OpRename on the hidden temp path.
			if !event.IsDir && event.Op.Has(watchhub.OpRename) && strings.HasPrefix(path.Base(rel), ".") {
				resync = true
			}
			continue
		}
		if event.IsDir {
			if event.Op.Has(watchhub.OpCreate) || event.Op.Has(watchhub.OpRemove) || event.Op.Has(watchhub.OpRename) {
				resync = true
				if effect.refreshOntology {
					dirty[rel] = struct{}{}
				}
			}
			continue
		}
		if event.Op.Has(watchhub.OpRename) {
			resync = true
		}
		dirty[rel] = struct{}{}
	}
	if len(dirty) == 0 && !resync {
		return
	}
	w.retainWatchBatch(dirty, resync)
}

func (w *projectionWatcher) retainWatchBatch(dirty map[string]struct{}, resync bool) {
	w.pendingMu.Lock()
	if len(dirty) > 0 || resync {
		w.inputVersion.Add(1)
	}
	if len(dirty) > 0 {
		if w.pendingByRel == nil {
			w.pendingByRel = make(map[string]struct{}, len(dirty))
		}
		if w.eventCount == nil {
			w.eventCount = make(map[string]uint64, len(dirty))
		}
		for rel := range dirty {
			w.pendingByRel[rel] = struct{}{}
			w.eventCount[rel]++
		}
	}
	w.pendingResync = w.pendingResync || resync
	w.pendingMu.Unlock()

	select {
	case w.ownershipWake <- struct{}{}:
	default:
	}
}

func (w *projectionWatcher) prepareSync(changed map[string]struct{}, resync bool) {
	w.pendingMu.Lock()
	defer w.pendingMu.Unlock()
	if len(changed) > 0 {
		if w.pendingByRel == nil {
			w.pendingByRel = make(map[string]struct{}, len(changed))
		}
		for rel := range changed {
			w.pendingByRel[rel] = struct{}{}
		}
	}
	if resync {
		w.pendingResync = true
	}
}

func (w *projectionWatcher) waitingInput() ([]string, bool) {
	w.pendingMu.Lock()
	defer w.pendingMu.Unlock()
	out := make([]string, 0, len(w.pendingByRel))
	for rel := range w.pendingByRel {
		out = append(out, rel)
	}
	return out, w.pendingResync || w.pendingStartupReconcile
}

func (w *projectionWatcher) takePendingWatchBatch() (map[string]struct{}, bool, bool) {
	w.pendingMu.Lock()
	defer w.pendingMu.Unlock()
	dirty, resync, startup := w.pendingByRel, w.pendingResync, w.pendingStartupReconcile
	w.pendingByRel = nil
	w.pendingResync = false
	w.pendingStartupReconcile = false
	return dirty, resync, startup
}

func (w *projectionWatcher) restoreWatchBatch(dirty map[string]struct{}, resync, startup bool) {
	w.pendingMu.Lock()
	defer w.pendingMu.Unlock()
	if len(dirty) > 0 {
		if w.pendingByRel == nil {
			w.pendingByRel = make(map[string]struct{}, len(dirty))
		}
		for rel := range dirty {
			w.pendingByRel[rel] = struct{}{}
		}
	}
	w.pendingResync = w.pendingResync || resync
	w.pendingStartupReconcile = w.pendingStartupReconcile || startup
}

func (w *projectionWatcher) events(rel string) uint64 {
	w.pendingMu.Lock()
	defer w.pendingMu.Unlock()
	return w.eventCount[rel]
}

func (w *projectionWatcher) pruneEvents(keep map[string]struct{}) {
	w.pendingMu.Lock()
	defer w.pendingMu.Unlock()
	for rel := range w.eventCount {
		if _, ok := keep[rel]; !ok {
			delete(w.eventCount, rel)
		}
	}
}

func (w *projectionWatcher) sourceVerified(rel string, info fs.FileInfo, hash string, events uint64) bool {
	w.sourcesMu.Lock()
	defer w.sourcesMu.Unlock()
	seen, ok := w.verifiedSources[rel]
	return ok && seen.hash == hash && seen.events == events && seen.size == info.Size() && seen.mtime.Equal(info.ModTime())
}

func (w *projectionWatcher) rememberSource(rel string, info fs.FileInfo, hash string, events uint64) {
	w.sourcesMu.Lock()
	defer w.sourcesMu.Unlock()
	if w.verifiedSources == nil {
		w.verifiedSources = map[string]sourceWitness{}
	}
	w.verifiedSources[rel] = sourceWitness{size: info.Size(), mtime: info.ModTime(), hash: hash, events: events}
}

func (w *projectionWatcher) pruneSources(keep map[string]struct{}) {
	w.sourcesMu.Lock()
	defer w.sourcesMu.Unlock()
	for rel := range w.verifiedSources {
		if _, ok := keep[rel]; !ok {
			delete(w.verifiedSources, rel)
		}
	}
}

func contentDiffers(abs, wantHash string) (bool, error) {
	content, err := os.ReadFile(abs)
	if errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:]) != wantHash, nil
}

func hashFile(abs string) string {
	data, err := os.ReadFile(abs)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func classifyInternalChange(rel string) internalChangeEffect {
	rel = filepath.ToSlash(strings.TrimSpace(rel))
	switch {
	case rel == ".rhizome/config.yml", rel == ".rhizome/ignore", rel == ".obsidianignore":
		return internalChangeEffect{reloadSelection: true, refreshOntology: true}
	case assetroots.IsAssetRootOrAncestor(rel, assetroots.Ontology):
		return internalChangeEffect{refreshOntology: true}
	case assetroots.IsAssetPath(rel, assetroots.Ontology) && filepath.Ext(rel) == ".graphql":
		return internalChangeEffect{refreshOntology: true}
	default:
		return internalChangeEffect{}
	}
}
