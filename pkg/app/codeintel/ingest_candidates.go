package codeintel

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"sync"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/paths"
)

// MarkdownCandidateReadError reports a filesystem read failure from explicit
// ownership-routed Markdown intake. Callers must not acknowledge ownership
// reconciliation after this error because the candidate's prior derived state
// may still be stale.
type MarkdownCandidateReadError struct {
	Path string
	Err  error
}

func (e *MarkdownCandidateReadError) Error() string {
	if e == nil {
		return "Markdown candidate read error"
	}
	return fmt.Sprintf("read Markdown candidate %q: %v", e.Path, e.Err)
}

func (e *MarkdownCandidateReadError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func validateMarkdownCandidates(root string, candidates []FileCandidate) error {
	vaultPaths, err := paths.NewVaultPaths(root)
	if err != nil || vaultPaths.Root() == "" {
		return fmt.Errorf("Markdown candidate vault root is required")
	}
	for _, candidate := range candidates {
		if candidate.Kind != FileKindNote {
			return fmt.Errorf("Markdown candidate %q has kind %q, want %q", candidate.RelPath, candidate.Kind, FileKindNote)
		}
		if !filepath.IsAbs(candidate.AbsPath) {
			return fmt.Errorf("Markdown candidate %q has non-absolute path %q", candidate.RelPath, candidate.AbsPath)
		}
		rel, err := paths.CleanNotePath(candidate.RelPath)
		if err != nil || rel.String() != candidate.RelPath {
			return fmt.Errorf("Markdown candidate has invalid vault-relative path %q", candidate.RelPath)
		}
		actual, err := vaultPaths.RelNotePathStrict(candidate.AbsPath)
		if err != nil || actual != rel {
			return fmt.Errorf("Markdown candidate absolute path %q does not match relative path %q", candidate.AbsPath, candidate.RelPath)
		}
	}
	return nil
}

// sealMarkdownCandidateSources validates immutable authored-source snapshots
// against the already selected Markdown candidate batch and returns a private
// map copy. It intentionally retains AuthoredSource values, never raw bytes.
func sealMarkdownCandidateSources(root string, candidates []FileCandidate, sources map[paths.NotePath]noteformat.AuthoredSource) (map[paths.NotePath]noteformat.AuthoredSource, error) {
	if err := validateMarkdownCandidates(root, candidates); err != nil {
		return nil, err
	}
	if len(sources) == 0 {
		return nil, nil
	}

	candidatesByPath := make(map[paths.NotePath]FileCandidate, len(candidates))
	for _, candidate := range candidates {
		candidatesByPath[paths.NotePath(candidate.RelPath)] = candidate
	}
	sealed := make(map[paths.NotePath]noteformat.AuthoredSource, len(sources))
	for path, source := range sources {
		canonical, err := paths.CleanNotePath(path.String())
		if err != nil || canonical != path {
			return nil, fmt.Errorf("Markdown source map has invalid path %q", path)
		}
		candidate, ok := candidatesByPath[canonical]
		if !ok {
			return nil, fmt.Errorf("Markdown source %q has no candidate", canonical)
		}
		if source.Path() != canonical {
			return nil, fmt.Errorf("Markdown source path %q does not match map key %q", source.Path(), canonical)
		}
		if source.Format() != noteformat.FormatID("markdown") {
			return nil, fmt.Errorf("Markdown source %q has format %q", canonical, source.Format())
		}
		if source.Mtime() != candidate.ModTime {
			return nil, fmt.Errorf("Markdown source %q mtime %d does not match candidate mtime %d", canonical, source.Mtime(), candidate.ModTime)
		}
		content := source.Bytes()
		if source.Size() != int64(len(content)) || source.ContentHash() != HashContentBytes(content) {
			return nil, fmt.Errorf("Markdown source %q has invalid sealed content facts", canonical)
		}
		sealed[canonical] = source
	}
	return sealed, nil
}

// IngestMarkdownCandidatesWithSources indexes preclassified Markdown
// candidates, reusing any matching sealed authored-source snapshot instead of
// reading that candidate from disk. Candidates without a supplied source stay
// on ProcessCandidates. Source and candidate batches are fully
// validated before index state is queried or work begins.
// Ownership orchestration owns discovery, classification and stale-path cleanup.
func IngestMarkdownCandidatesWithSources(ctx context.Context, service *codeanchor.Service, writeQueue WriteQueue, noteMetadata notemeta.Indexer, root string, candidates []FileCandidate, sources map[paths.NotePath]noteformat.AuthoredSource, progress *ProgressCallbacks) (NoteIngestResult, error) {
	if writeQueue == nil {
		return NoteIngestResult{}, fmt.Errorf("note index writer is required")
	}
	if err := noteMetadata.Validate(); err != nil {
		return NoteIngestResult{}, err
	}
	sealedSources, err := sealMarkdownCandidateSources(root, candidates, sources)
	if err != nil {
		return NoteIngestResult{}, err
	}
	return ingestMarkdownCandidateRun(ctx, service, writeQueue, noteMetadata, func(ctx context.Context, shouldRead func(FileCandidate) bool, onSkip func(FileCandidate), process func(FilePayload) error) error {
		return processMarkdownCandidatesWithSources(ctx, candidates, sealedSources, progress, shouldRead, onSkip, process)
	})
}

func processMarkdownCandidatesWithSources(
	ctx context.Context,
	candidates []FileCandidate,
	sources map[paths.NotePath]noteformat.AuthoredSource,
	progress *ProgressCallbacks,
	shouldRead func(FileCandidate) bool,
	onSkip func(FileCandidate),
	process func(FilePayload) error,
) error {
	if ctx == nil {
		ctx = context.Background()
	}
	type preloadedCandidate struct {
		candidate FileCandidate
		source    noteformat.AuthoredSource
	}
	preloaded := make([]preloadedCandidate, 0, len(sources))
	fromFilesystem := make([]FileCandidate, 0, len(candidates))
	for _, candidate := range candidates {
		source, ok := sources[paths.NotePath(candidate.RelPath)]
		if !ok {
			fromFilesystem = append(fromFilesystem, candidate)
			continue
		}
		preloaded = append(preloaded, preloadedCandidate{candidate: candidate, source: source})
	}
	if len(preloaded) > 0 && process != nil {
		workerCount := ClampIndexWorkers(runtime.GOMAXPROCS(0))
		if workerCount > len(preloaded) {
			workerCount = len(preloaded)
		}
		if workerCount < 1 {
			workerCount = 1
		}
		queueCapacity := workerCount * 4
		runCtx, cancel := context.WithCancel(ctx)
		defer cancel()

		payloadCh := make(chan FilePayload, queueCapacity)
		errCh := make(chan error, 1)
		var workers sync.WaitGroup
		for range workerCount {
			workers.Add(1)
			go func() {
				defer workers.Done()
				for payload := range payloadCh {
					select {
					case <-runCtx.Done():
						return
					default:
					}
					if err := process(payload); err != nil {
						select {
						case errCh <- err:
						default:
						}
						cancel()
						return
					}
					indexingperf.AddCount(runCtx, indexingperf.FsCompleted, 1)
					reportCandidateCompleted(progress, payload.Candidate)
				}
			}()
		}

		var enqueueErr error
	enqueue:
		for _, item := range preloaded {
			select {
			case <-runCtx.Done():
				enqueueErr = runCtx.Err()
				break enqueue
			default:
			}
			indexingperf.AddCount(runCtx, indexingperf.FsDiscovered, 1)
			if progress != nil && progress.OnDiscovered != nil {
				progress.OnDiscovered(item.candidate)
			}
			if shouldRead != nil && !shouldRead(item.candidate) {
				if onSkip != nil {
					onSkip(item.candidate)
				}
				indexingperf.AddCount(runCtx, indexingperf.FsCompleted, 1)
				reportCandidateCompleted(progress, item.candidate)
				continue
			}
			payload := FilePayload{Candidate: item.candidate, Content: item.source.Bytes()}
			select {
			case <-runCtx.Done():
				enqueueErr = runCtx.Err()
				break enqueue
			case payloadCh <- payload:
			}
		}
		close(payloadCh)
		workers.Wait()

		select {
		case err := <-errCh:
			return err
		default:
		}
		if enqueueErr != nil {
			return enqueueErr
		}
		if err := runCtx.Err(); err != nil {
			return err
		}
	}
	if len(fromFilesystem) == 0 {
		return nil
	}
	return ProcessCandidates(ctx, fromFilesystem, CandidateProcessOptions{
		WorkerCount: ClampIndexWorkers(runtime.GOMAXPROCS(0)),
		Progress:    progress,
		OnReadError: func(_ context.Context, candidate FileCandidate, err error) error {
			return &MarkdownCandidateReadError{Path: candidate.RelPath, Err: err}
		},
	}, shouldRead, onSkip, process)
}
