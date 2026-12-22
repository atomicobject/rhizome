package indexcore

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
	"sync"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/codeintel"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/paths"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
)

// mentionRefreshCandidates selects the notes ingested in this run. Recovery
// takes every note, because an interrupted run can leave a note current with
// mentions that were never resolved against the code it stopped before.
func mentionRefreshCandidates(notes []codeintel.FileCandidate, ingested []string, recovery bool) []codeintel.FileCandidate {
	if recovery {
		return notes
	}
	changed := make(map[string]struct{}, len(ingested))
	for _, path := range ingested {
		changed[path] = struct{}{}
	}
	return slices.DeleteFunc(slices.Clone(notes), func(note codeintel.FileCandidate) bool {
		_, ok := changed[note.RelPath]
		return !ok
	})
}

// refreshNoteMentions resolves note mentions again after code indexing. Notes
// ingest first, so a mention of code indexed in the same run has no anchor yet.
// A note that no longer reads is skipped; its own change event reindexes it.
func refreshNoteMentions(ctx context.Context, service *anchors.Service, store *sqlite.Store, writer Writer, notes []codeintel.FileCandidate, sources map[paths.NotePath]noteformat.AuthoredSource) error {
	if len(notes) == 0 {
		return nil
	}
	return indexingperf.RunPhase(ctx, "refresh_note_mentions", func(ctx context.Context) error {
		resolved := make([]anchors.IntelDocReplace, len(notes))
		failed := make([]error, len(notes))
		jobs := make(chan int)
		var workers sync.WaitGroup
		for range min(codeintel.ClampIndexWorkers(runtime.GOMAXPROCS(0)), len(notes)) {
			workers.Go(func() {
				for i := range jobs {
					var content []byte
					if source, ok := sources[paths.NotePath(notes[i].RelPath)]; ok {
						content = source.Bytes()
					} else if data, err := os.ReadFile(notes[i].AbsPath); err == nil {
						content = data
					} else {
						continue
					}
					resolved[i], failed[i] = service.NoteMentions(ctx, notes[i].RelPath, string(content))
				}
			})
		}
		for i := range notes {
			select {
			case jobs <- i:
				continue
			case <-ctx.Done():
			}
			break
		}
		close(jobs)
		workers.Wait()
		if err := cmp.Or(ctx.Err(), errors.Join(failed...)); err != nil {
			return fmt.Errorf("resolve note mentions: %w", err)
		}
		resolved = slices.DeleteFunc(resolved, func(note anchors.IntelDocReplace) bool { return note.Path == "" })
		if err := writer.SubmitMaintenance(ctx, func(ctx context.Context) error {
			return store.ReplaceIntelMentions(ctx, resolved)
		}); err != nil {
			return fmt.Errorf("refresh note mentions: %w", err)
		}
		return nil
	})
}
