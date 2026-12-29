package embedindex

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
)

func (s *NoteSyncer) loadNoteTitles(ctx context.Context, paths []string) map[string]string {
	if s.NoteReader == nil {
		return nil
	}
	started := time.Now()
	titles := make(map[string]string, len(paths))
	for _, path := range paths {
		if title, ok := s.NoteReader.Title(path); ok {
			titles[path] = title
		}
	}
	indexingperf.ObserveLatency(ctx, indexingperf.NoteplanLoadTitles, time.Since(started))
	return titles
}

// Plan prepares a note embedding sync and returns a plan for Embed.
func (s *NoteSyncer) Plan(ctx context.Context) (NotePlan, error) {
	if s.Index == nil || s.Provider == nil || s.Intel == nil {
		return NotePlan{}, errors.New("note syncer requires index, provider, and intel source")
	}
	s.applyProviderCaps(ctx)

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	if err := s.ensureReady(ctx); err != nil {
		return NotePlan{}, err
	}

	// SourceHighWater is the durable freshness marker. LastSync is diagnostic
	// wall-clock data and must not drive skip decisions.
	var sourceHighWaterUnix int64
	if meta, ok, _ := s.Index.Metadata(ctx); ok && !meta.SourceHighWater.IsZero() {
		sourceHighWaterUnix = meta.SourceHighWater.Unix()
	}

	sources, err := s.loadNotePlanSources(ctx, sourceHighWaterUnix)
	if err != nil {
		return NotePlan{}, err
	}
	byPath, metaByPath := sources.byPath, sources.metaByPath
	latestUpdated, changedPaths := sources.latestUpdated, sources.changedPaths
	paths, typedPaths := sources.paths, sources.typedPaths

	existing, err := s.Index.ListNotes(ctx)
	if err != nil {
		return NotePlan{}, err
	}

	// Fast-path only when the durable embedding set exactly matches the current
	// source keep set. Stale extras must reach zero-task cleanup so full recovery
	// can prune embeddings for sources that can no longer be rediscovered.
	if meta, ok, _ := s.Index.Metadata(ctx); ok && !meta.SourceHighWater.IsZero() && latestUpdated > 0 {
		sourceFresh := meta.SourceHighWater.Unix() >= latestUpdated
		noteSetMatch := sameNoteSet(existing, paths)
		if sourceFresh && len(typedPaths) == 0 && noteSetMatch {
			s.progressf("No changed notes to embed")
			_ = s.Index.UpdateLastSync(ctx, time.Now())
			return NotePlan{skipEmbed: true}, nil
		}
	}

	lazyIndex, supportsLazy := s.Index.(embeddings.LazyPruningNoteIndex)
	changeRatio := float64(len(changedPaths)) / float64(max(len(paths), 1))
	useLazyPruning := supportsLazy && changeRatio >= 0.3
	if useLazyPruning {
		if _, err := lazyIndex.IncrementSyncGeneration(ctx); err != nil {
			return NotePlan{}, fmt.Errorf("increment sync generation: %w", err)
		}
	}

	var byPathLookup noteIntelByPath
	if sources.usingMeta {
		byPathLookup, _ = s.Intel.(noteIntelByPath)
		if byPathLookup == nil {
			byPath, err = s.loadDocSectionsByPath(ctx, paths)
			if err != nil {
				return NotePlan{}, err
			}
		}
	}

	// For note metadata (title), prefer the NoteReader when available so
	// collection vaults stay consistent with agent/file-context output.
	noteTitles := s.loadNoteTitles(ctx, paths)

	ids := make([]embeddings.NoteID, 0, len(paths))
	for _, path := range paths {
		ids = append(ids, embeddings.NoteID(path))
	}

	loadStart := time.Now()
	var chunkHashesByID map[embeddings.NoteID]map[int]string
	if batcher, ok := s.Index.(noteChunkHashesBatch); ok {
		hashes, err := observeNoteMetric(ctx, indexingperf.NoteplanChunkHashesBatch, func() (map[embeddings.NoteID]map[int]string, error) {
			return batcher.ChunkHashesBatch(ctx, ids)
		})
		if err != nil {
			return NotePlan{}, err
		}
		chunkHashesByID = hashes
	}
	if s.OnProgress != nil {
		s.progressf("Loaded note embedding states in %s", time.Since(loadStart).Truncate(time.Millisecond))
	}

	var totalWork atomic.Int64
	var plannedNotes atomic.Int64
	errCh := make(chan error, 1)
	fail := func(err error) {
		select {
		case errCh <- err:
		default:
		}
		cancel()
	}

	submitNoteMeta, finishMeta := s.planMetadataWrites(ctx, fail)

	var tasks []noteTask
	var tasksMu sync.Mutex

	workerCount := max(1, min(s.planConcurrent(), len(paths)))

	buildProgressDone := make(chan struct{})
	if s.OnProgress != nil {
		go func() {
			ticker := time.NewTicker(10 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-buildProgressDone:
					return
				case <-ctx.Done():
					return
				case <-ticker.C:
					s.progressf("Planned %d/%d notes (%d items)", plannedNotes.Load(), len(paths), totalWork.Load())
				}
			}
		}()
	}

	pathCh := make(chan string, workerCount*2)
	var buildWG sync.WaitGroup
	for i := 0; i < workerCount; i++ {
		buildWG.Add(1)
		go func() {
			defer buildWG.Done()
			for path := range pathCh {
				var err error
				select {
				case <-ctx.Done():
					return
				default:
				}

				noteID := embeddings.NoteID(path)
				var info embeddings.NoteFileInfo
				var noteSections []codeanchor.IntelDocSection
				if byPathLookup != nil {
					info = buildNoteFileInfoFromMeta(noteID, path, metaByPath[path], noteTitles)
					if !changedPaths[path] {
						if useLazyPruning {
							// Keep unchanged notes in the new sync generation.
							_ = submitNoteMeta(info)
						}
						plannedNotes.Add(1)
						continue
					}
				} else {
					noteSections = byPath[path]
					sortNoteSections(noteSections)
					info = buildNoteFileInfo(noteID, path, noteSections, noteTitles)
				}
				if err := submitNoteMeta(info); err != nil {
					fail(fmt.Errorf("upsert meta %s: %w", path, err))
					return
				}

				sectionMaxBytes := s.sectionMaxBytes()
				var prevChunkHashes map[int]string
				if chunkHashesByID != nil {
					prevChunkHashes = chunkHashesByID[noteID]
				} else {
					prevChunkHashes, err = observeNoteMetric(ctx, indexingperf.NoteplanChunkHashLookup, func() (map[int]string, error) {
						return s.Index.ChunkHashes(ctx, noteID)
					})
					if err != nil {
						fail(fmt.Errorf("chunk hashes %s: %w", path, err))
						return
					}
				}

				if byPathLookup != nil {
					noteSections, err = observeNoteMetric(ctx, indexingperf.NoteplanLoadDocSectionsByPath, func() ([]codeanchor.IntelDocSection, error) {
						return byPathLookup.IntelDocSectionsByPath(ctx, path)
					})
					if err != nil {
						fail(fmt.Errorf("read intel doc sections %s: %w", path, err))
						return
					}
					sortNoteSections(noteSections)
				}

				task, needed, err := s.planNoteTask(ctx, info, noteSections, prevChunkHashes, sectionMaxBytes)
				if err != nil {
					fail(err)
					return
				}
				plannedNotes.Add(1)
				if !needed {
					continue
				}
				totalWork.Add(int64(len(task.payload.embedChunks)))
				tasksMu.Lock()
				tasks = append(tasks, task)
				tasksMu.Unlock()
			}
		}()
	}

	go func() {
		defer close(pathCh)
		for _, path := range paths {
			select {
			case <-ctx.Done():
				return
			case pathCh <- path:
			}
		}
	}()
	buildWG.Wait()
	close(buildProgressDone)

	finishMeta()
	if s.WriteQueue != nil {
		if err := observeNoteMetricErr(ctx, indexingperf.NoteplanMetaFlushWait, func() error {
			return s.WriteQueue.FlushAndWait(ctx)
		}); err != nil {
			return NotePlan{}, err
		}
	}
	select {
	case err := <-errCh:
		if err != nil {
			return NotePlan{}, err
		}
	default:
	}

	return NotePlan{
		tasks: tasks,
		state: notePlanState{
			ids:                ids,
			typedRawPrunePaths: typedPaths,
			useLazyPruning:     useLazyPruning,
			sourceHighWater:    time.Unix(latestUpdated, 0),
		},
		TotalWork: int(totalWork.Load()),
	}, nil
}

func (s *NoteSyncer) planNoteTask(ctx context.Context, info embeddings.NoteFileInfo, sections []codeanchor.IntelDocSection, prevChunkHashes map[int]string, sectionMaxBytes int) (noteTask, bool, error) {
	allChunks, err := observeNoteMetric(ctx, indexingperf.NoteplanBuildChunks, func() ([]embeddings.ChunkInput, error) {
		return buildSectionChunks(info.Title, sections, sectionMaxBytes), nil
	})
	if err != nil {
		return noteTask{}, false, err
	}
	allChunkIdx := make([]int, 0, len(allChunks))
	for _, chunk := range allChunks {
		allChunkIdx = append(allChunkIdx, chunk.Index)
	}
	reuseChunks, reuseVecs, embedChunks, embedTexts, err := s.planChunkUpdates(ctx, info.ID, allChunks, prevChunkHashes)
	if err != nil {
		return noteTask{}, false, err
	}
	needsChunkCleanup := hasChunkStragglers(prevChunkHashes, allChunkIdx)
	if len(reuseChunks) == 0 && len(embedChunks) == 0 && !needsChunkCleanup {
		return noteTask{}, false, nil
	}
	return noteTask{
		id: info.ID,
		payload: noteTaskPayload{
			info:        info,
			sections:    sections,
			allChunkIdx: allChunkIdx,
			reuseChunks: reuseChunks,
			reuseVecs:   reuseVecs,
			embedChunks: embedChunks,
			embedTexts:  embedTexts,
		},
	}, true, nil
}
