package codeintel

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/noteformat/markdown"
	"github.com/atomicobject/rhizome/pkg/paths"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/stretchr/testify/require"
)

func TestIngestMarkdownCandidatesWithSources_UsesOnlySuppliedPreclassifiedMixedCaseMarkdown(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	includedPath := filepath.Join(root, "Decision.MD")
	require.NoError(t, os.WriteFile(includedPath, []byte("# Decision\n"), 0o644))
	// A walk would attempt this file and report a build error. Candidate intake
	// must never discover it because ownership already made that decision.
	require.NoError(t, os.WriteFile(filepath.Join(root, "outside.md"), []byte(`---
code-anchors:
  go:
    - symbol: Unqualified
---
# Outside
`), 0o644))

	store := openCandidateTestStore(t, root)
	svc := codeanchor.NewServiceWithOptions(store, nil, codeanchor.WithBasePath(root), codeanchor.WithoutWarmCache())

	result, err := IngestMarkdownCandidatesWithSources(context.Background(), svc, newCandidateTestWriter(t, svc), newCandidateTestIndexer(t), root, []FileCandidate{{
		AbsPath: includedPath,
		RelPath: "Decision.MD",
		ModTime: 1,
		Kind:    FileKindNote,
	}}, nil, nil)
	require.NoError(t, err)
	require.Equal(t, 1, result.Count)
	require.Empty(t, result.BuildErrors)
	require.Equal(t, []string{"Decision.MD"}, result.ChangedPaths)

	notePaths, err := store.NotePaths(context.Background())
	require.NoError(t, err)
	require.Equal(t, []string{"Decision.MD"}, notePaths)
}

func TestIngestMarkdownCandidatesWithSources_ForceReadProcessesUnchangedContent(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "note.md")
	require.NoError(t, os.WriteFile(path, []byte("# Note\n"), 0o644))

	store := openCandidateTestStore(t, root)
	svc := codeanchor.NewServiceWithOptions(store, nil, codeanchor.WithBasePath(root), codeanchor.WithoutWarmCache())
	candidate := FileCandidate{AbsPath: path, RelPath: "note.md", ModTime: 1, Kind: FileKindNote}

	first, err := IngestMarkdownCandidatesWithSources(context.Background(), svc, newCandidateTestWriter(t, svc), newCandidateTestIndexer(t), root, []FileCandidate{candidate}, nil, nil)
	require.NoError(t, err)
	require.Equal(t, 1, first.Count)

	unchanged, err := IngestMarkdownCandidatesWithSources(context.Background(), svc, newCandidateTestWriter(t, svc), newCandidateTestIndexer(t), root, []FileCandidate{candidate}, nil, nil)
	require.NoError(t, err)
	require.Zero(t, unchanged.Count)
	require.Equal(t, 1, unchanged.Unchanged)

	forced := candidate
	forced.ForceRead = true
	forcedResult, err := IngestMarkdownCandidatesWithSources(context.Background(), svc, newCandidateTestWriter(t, svc), newCandidateTestIndexer(t), root, []FileCandidate{forced}, nil, nil)
	require.NoError(t, err)
	require.Equal(t, 1, forcedResult.Count)
	require.Zero(t, forcedResult.Unchanged)
}

func TestIngestMarkdownCandidatesWithSources_UsesSealedSourceAndLeavesOthersOnPipeline(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	preloadedPath := filepath.Join(root, "preloaded.md")
	diskPath := filepath.Join(root, "disk.md")
	require.NoError(t, os.WriteFile(preloadedPath, []byte("# Filesystem Version\n"), 0o644))
	require.NoError(t, os.WriteFile(diskPath, []byte("# Disk Version\n"), 0o644))
	source, err := noteformat.NewAuthoredSource(paths.NotePath("preloaded.md"), markdown.New().Descriptor(), []byte("# Sealed Snapshot\n"), 17)
	require.NoError(t, err)
	// The source must remain usable after its filesystem counterpart changes
	// and then becomes unreadable at the candidate path.
	require.NoError(t, os.Rename(preloadedPath, preloadedPath+".moved"))

	store := openCandidateTestStore(t, root)
	svc := codeanchor.NewServiceWithOptions(store, nil, codeanchor.WithBasePath(root), codeanchor.WithoutWarmCache())
	candidates := []FileCandidate{
		{AbsPath: preloadedPath, RelPath: "preloaded.md", ModTime: 17, Kind: FileKindNote},
		{AbsPath: diskPath, RelPath: "disk.md", ModTime: 19, Kind: FileKindNote},
	}
	var discovered, completed atomic.Int64
	result, err := IngestMarkdownCandidatesWithSources(context.Background(), svc, newCandidateTestWriter(t, svc), newCandidateTestIndexer(t), root, candidates, map[paths.NotePath]noteformat.AuthoredSource{
		"preloaded.md": source,
	}, &ProgressCallbacks{
		OnDiscovered: func(FileCandidate) { discovered.Add(1) },
		OnCompleted:  func(FileCandidate) { completed.Add(1) },
	})
	require.NoError(t, err)
	require.Equal(t, 2, result.Count)
	require.Equal(t, int64(2), discovered.Load())
	require.Equal(t, int64(2), completed.Load())

	meta, err := store.IntelNoteIndexMeta(context.Background())
	require.NoError(t, err)
	require.Equal(t, source.ContentHash(), meta["preloaded.md"].ContentHash)
	require.Equal(t, HashContentBytes([]byte("# Disk Version\n")), meta["disk.md"].ContentHash)
}

func TestIngestMarkdownCandidatesWithSources_RejectsInvalidSourceBatchBeforeMutation(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "note.md")
	require.NoError(t, os.WriteFile(path, []byte("# Disk\n"), 0o644))
	staleSource, err := noteformat.NewAuthoredSource(paths.NotePath("note.md"), markdown.New().Descriptor(), []byte("# Stale\n"), 2)
	require.NoError(t, err)

	store := openCandidateTestStore(t, root)
	svc := codeanchor.NewServiceWithOptions(store, nil, codeanchor.WithBasePath(root), codeanchor.WithoutWarmCache())
	_, err = IngestMarkdownCandidatesWithSources(context.Background(), svc, newCandidateTestWriter(t, svc), newCandidateTestIndexer(t), root, []FileCandidate{{
		AbsPath: path,
		RelPath: "note.md",
		ModTime: 1,
		Kind:    FileKindNote,
	}}, map[paths.NotePath]noteformat.AuthoredSource{"note.md": staleSource}, nil)
	require.Error(t, err)
	notePaths, listErr := store.NotePaths(context.Background())
	require.NoError(t, listErr)
	require.Empty(t, notePaths)
}

func TestIngestMarkdownCandidatesWithSources_BuildErrorDoesNotRetireOwnership(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "bad.md")
	require.NoError(t, os.WriteFile(path, []byte(`---
code-anchors:
  go:
    - symbol: Unqualified
---
# Bad
`), 0o644))

	store := openCandidateTestStore(t, root)
	svc := codeanchor.NewServiceWithOptions(store, nil, codeanchor.WithBasePath(root), codeanchor.WithoutWarmCache())
	require.NoError(t, store.UpsertNote(context.Background(), codeanchor.Note{Path: "bad.md", Title: "Existing"}))

	result, err := IngestMarkdownCandidatesWithSources(context.Background(), svc, newCandidateTestWriter(t, svc), newCandidateTestIndexer(t), root, []FileCandidate{{
		AbsPath: path,
		RelPath: "bad.md",
		ModTime: 1,
		Kind:    FileKindNote,
	}}, nil, nil)
	require.NoError(t, err)
	require.Zero(t, result.Count)
	require.Zero(t, result.Deleted)
	require.Empty(t, result.DeletedPaths)
	require.Len(t, result.BuildErrors, 1)

	notePaths, listErr := store.NotePaths(context.Background())
	require.NoError(t, listErr)
	require.Equal(t, []string{"bad.md"}, notePaths)
}

func TestIngestMarkdownCandidatesWithSources_MissingCandidateFailsWithoutMutation(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	missingPath := filepath.Join(root, "missing.md")
	store := openCandidateTestStore(t, root)
	svc := codeanchor.NewServiceWithOptions(store, nil, codeanchor.WithBasePath(root), codeanchor.WithoutWarmCache())

	result, err := IngestMarkdownCandidatesWithSources(context.Background(), svc, newCandidateTestWriter(t, svc), newCandidateTestIndexer(t), root, []FileCandidate{{
		AbsPath: missingPath,
		RelPath: "missing.md",
		ModTime: 1,
		Kind:    FileKindNote,
	}}, nil, nil)
	require.Error(t, err)
	var readErr *MarkdownCandidateReadError
	require.True(t, errors.As(err, &readErr))
	require.Equal(t, "missing.md", readErr.Path)
	require.Zero(t, result.Count)
	require.Zero(t, result.Deleted)

	notePaths, listErr := store.NotePaths(context.Background())
	require.NoError(t, listErr)
	require.Empty(t, notePaths)
}

func TestIngestMarkdownCandidatesWithSources_RejectsWholeInvalidBatchBeforeMutation(t *testing.T) {
	root := t.TempDir()
	includedPath := filepath.Join(root, "Decision.MD")
	outsidePath := filepath.Join(root, "Outside.MD")
	require.NoError(t, os.WriteFile(includedPath, []byte("# Decision\n"), 0o644))
	require.NoError(t, os.WriteFile(outsidePath, []byte("# Outside\n"), 0o644))

	valid := FileCandidate{AbsPath: includedPath, RelPath: "Decision.MD", ModTime: 1, Kind: FileKindNote}
	tests := []struct {
		name    string
		invalid FileCandidate
	}{
		{name: "wrong kind", invalid: FileCandidate{AbsPath: outsidePath, RelPath: "Outside.MD", Kind: FileKindCode}},
		{name: "absolute relative path", invalid: FileCandidate{AbsPath: outsidePath, RelPath: outsidePath, Kind: FileKindNote}},
		{name: "parent relative path", invalid: FileCandidate{AbsPath: outsidePath, RelPath: "../Outside.MD", Kind: FileKindNote}},
		{name: "mismatched paths", invalid: FileCandidate{AbsPath: outsidePath, RelPath: "Decision.MD", Kind: FileKindNote}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := openCandidateTestStore(t, t.TempDir())
			svc := codeanchor.NewServiceWithOptions(store, nil, codeanchor.WithBasePath(root), codeanchor.WithoutWarmCache())

			_, err := IngestMarkdownCandidatesWithSources(context.Background(), svc, newCandidateTestWriter(t, svc), newCandidateTestIndexer(t), root, []FileCandidate{valid, tt.invalid}, nil, nil)
			require.Error(t, err)
			notePaths, listErr := store.NotePaths(context.Background())
			require.NoError(t, listErr)
			require.Empty(t, notePaths)
		})
	}
}

func TestIndexCandidates_UsesSuppliedLangWithoutDiscoveryOrExtensionChecks(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	includedPath := filepath.Join(root, "src", "main.not-code")
	require.NoError(t, os.MkdirAll(filepath.Dir(includedPath), 0o755))
	require.NoError(t, os.WriteFile(includedPath, []byte("package src\nfunc Main() {}\n"), 0o644))
	// This normal Go file proves the candidate path does not walk siblings.
	require.NoError(t, os.WriteFile(filepath.Join(root, "src", "outside.go"), []byte("package src\nfunc Outside() {}\n"), 0o644))

	store := openCandidateTestStore(t, root)
	svc := codeanchor.NewServiceWithOptions(
		store,
		[]codeanchor.LanguageIndexer{codeanchor.NewGoIndexer()},
		codeanchor.WithBasePath(root),
	)
	candidates := []FileCandidate{{
		AbsPath: includedPath,
		RelPath: "src/main.not-code",
		ModTime: 1,
		Kind:    FileKindCode,
		Lang:    codeanchor.LangGo,
	}}

	result, err := IndexCandidates(context.Background(), svc, newCandidateTestWriter(t, svc), root, candidates, nil)
	require.NoError(t, err)
	require.Equal(t, 1, result.Indexed)
	require.Equal(t, []string{"src/main.not-code"}, result.SeenPaths)
	require.Equal(t, []string{"src/main.not-code"}, result.IndexedPaths)

	mtimes, err := store.IntelCodeMtimes(context.Background())
	require.NoError(t, err)
	require.Contains(t, mtimes, "src/main.not-code")
	require.NotContains(t, mtimes, "src/outside.go")

	second, err := IndexCandidates(context.Background(), svc, newCandidateTestWriter(t, svc), root, candidates, nil)
	require.NoError(t, err)
	require.Zero(t, second.Indexed)
	require.Equal(t, 1, second.Unchanged)
}

func TestIndexCandidates_ForceReadProcessesUnchangedCode(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "src", "main.go")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte("package src\nfunc Main() {}\n"), 0o644))

	store := openCandidateTestStore(t, root)
	svc := codeanchor.NewServiceWithOptions(
		store,
		[]codeanchor.LanguageIndexer{codeanchor.NewGoIndexer()},
		codeanchor.WithBasePath(root),
	)
	candidate := FileCandidate{AbsPath: path, RelPath: "src/main.go", ModTime: 1, Kind: FileKindCode, Lang: codeanchor.LangGo}

	first, err := IndexCandidates(context.Background(), svc, newCandidateTestWriter(t, svc), root, []FileCandidate{candidate}, nil)
	require.NoError(t, err)
	require.Equal(t, 1, first.Indexed)

	unchanged, err := IndexCandidates(context.Background(), svc, newCandidateTestWriter(t, svc), root, []FileCandidate{candidate}, nil)
	require.NoError(t, err)
	require.Zero(t, unchanged.Indexed)
	require.Equal(t, 1, unchanged.Unchanged)

	forced := candidate
	forced.ForceRead = true
	forcedResult, err := IndexCandidates(context.Background(), svc, newCandidateTestWriter(t, svc), root, []FileCandidate{forced}, nil)
	require.NoError(t, err)
	require.Equal(t, 1, forcedResult.Indexed)
	require.Zero(t, forcedResult.Unchanged)
}

func TestIndexCandidates_MissingCandidateFailsWithoutMutation(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	missingPath := filepath.Join(root, "src", "missing.go")
	store := openCandidateTestStore(t, root)
	svc := codeanchor.NewServiceWithOptions(
		store,
		[]codeanchor.LanguageIndexer{codeanchor.NewGoIndexer()},
		codeanchor.WithBasePath(root),
	)

	result, err := IndexCandidates(context.Background(), svc, newCandidateTestWriter(t, svc), root, []FileCandidate{{
		AbsPath: missingPath,
		RelPath: "src/missing.go",
		ModTime: 1,
		Kind:    FileKindCode,
		Lang:    codeanchor.LangGo,
	}}, nil)
	require.Error(t, err)
	var readErr *CodeCandidateReadError
	require.True(t, errors.As(err, &readErr))
	require.Equal(t, "src/missing.go", readErr.Path)
	require.Zero(t, result.Indexed)

	mtimes, listErr := store.IntelCodeMtimes(context.Background())
	require.NoError(t, listErr)
	require.Empty(t, mtimes)
}

func TestIndexCandidates_BuildFailureFailsWithoutMutation(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	path := filepath.Join(root, "src", "main.go")
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte("package src\n"), 0o644))
	store := openCandidateTestStore(t, root)
	svc := codeanchor.NewServiceWithOptions(
		store,
		[]codeanchor.LanguageIndexer{failingLanguageIndexer{lang: codeanchor.LangGo, err: errors.New("parse failed")}},
		codeanchor.WithBasePath(root),
	)

	result, err := IndexCandidates(context.Background(), svc, newCandidateTestWriter(t, svc), root, []FileCandidate{{
		AbsPath: path,
		RelPath: "src/main.go",
		ModTime: 1,
		Kind:    FileKindCode,
		Lang:    codeanchor.LangGo,
	}}, nil)
	require.Error(t, err)
	var buildErr *CodeCandidateBuildError
	require.True(t, errors.As(err, &buildErr))
	require.Equal(t, "src/main.go", buildErr.Path)
	require.ErrorContains(t, buildErr, "parse failed")
	require.Zero(t, result.Indexed)

	mtimes, listErr := store.IntelCodeMtimes(context.Background())
	require.NoError(t, listErr)
	require.Empty(t, mtimes)
}

type failingLanguageIndexer struct {
	lang codeanchor.Lang
	err  error
}

func (f failingLanguageIndexer) IndexFile([]byte, paths.CodePathRef) (codeanchor.FileSummary, error) {
	return codeanchor.FileSummary{}, f.err
}

func (f failingLanguageIndexer) Lang() codeanchor.Lang {
	return f.lang
}

func TestIndexCandidates_RejectsWholeInvalidBatchBeforeMutation(t *testing.T) {
	root := t.TempDir()
	includedPath := filepath.Join(root, "src", "main.not-code")
	outsidePath := filepath.Join(root, "src", "outside.not-code")
	require.NoError(t, os.MkdirAll(filepath.Dir(includedPath), 0o755))
	require.NoError(t, os.WriteFile(includedPath, []byte("package src\nfunc Main() {}\n"), 0o644))
	require.NoError(t, os.WriteFile(outsidePath, []byte("package src\nfunc Outside() {}\n"), 0o644))

	valid := FileCandidate{AbsPath: includedPath, RelPath: "src/main.not-code", ModTime: 1, Kind: FileKindCode, Lang: codeanchor.LangGo}
	tests := []struct {
		name    string
		invalid FileCandidate
	}{
		{name: "wrong kind", invalid: FileCandidate{AbsPath: outsidePath, RelPath: "src/outside.not-code", Kind: FileKindNote, Lang: codeanchor.LangGo}},
		{name: "absolute relative path", invalid: FileCandidate{AbsPath: outsidePath, RelPath: outsidePath, Kind: FileKindCode, Lang: codeanchor.LangGo}},
		{name: "parent relative path", invalid: FileCandidate{AbsPath: outsidePath, RelPath: "../src/outside.not-code", Kind: FileKindCode, Lang: codeanchor.LangGo}},
		{name: "mismatched paths", invalid: FileCandidate{AbsPath: outsidePath, RelPath: "src/main.not-code", Kind: FileKindCode, Lang: codeanchor.LangGo}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := openCandidateTestStore(t, t.TempDir())
			svc := codeanchor.NewServiceWithOptions(
				store,
				[]codeanchor.LanguageIndexer{codeanchor.NewGoIndexer()},
				codeanchor.WithBasePath(root),
			)

			_, err := IndexCandidates(context.Background(), svc, newCandidateTestWriter(t, svc), root, []FileCandidate{valid, tt.invalid}, nil)
			require.Error(t, err)
			mtimes, listErr := store.IntelCodeMtimes(context.Background())
			require.NoError(t, listErr)
			require.Empty(t, mtimes)
		})
	}
}

func openCandidateTestStore(t testing.TB, root string) *semdb.Store {
	t.Helper()
	store, err := semdb.Open(filepath.Join(root, "db.sqlite"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestProcessMarkdownCandidatesWithSources_ParallelizesPreloadedSourcesAndCancelsOnError(t *testing.T) {
	t.Parallel()

	const count = 8
	candidates := make([]FileCandidate, 0, count)
	sources := make(map[paths.NotePath]noteformat.AuthoredSource, count)
	for i := 0; i < count; i++ {
		rel := fmt.Sprintf("note-%02d.md", i)
		candidates = append(candidates, FileCandidate{RelPath: rel, ModTime: 10, Kind: FileKindNote})
		src, err := noteformat.NewAuthoredSource(paths.NotePath(rel), markdown.New().Descriptor(), []byte(fmt.Sprintf("# Note %d\n", i)), 10)
		require.NoError(t, err)
		sources[paths.NotePath(rel)] = src
	}

	var active, maxActive, skipped, discovered, completed atomic.Int64
	entered := make(chan struct{}, count)
	release := make(chan struct{})

	errCh := make(chan error, 1)
	go func() {
		errCh <- processMarkdownCandidatesWithSourcesOrdered(
			context.Background(),
			candidates,
			sources,
			&ProgressCallbacks{
				OnDiscovered: func(FileCandidate) { discovered.Add(1) },
				OnCompleted:  func(FileCandidate) { completed.Add(1) },
			},
			func(c FileCandidate) bool { return c.RelPath != "note-00.md" },
			func(FileCandidate) { skipped.Add(1) },
			func(FilePayload) (struct{}, error) {
				cur := active.Add(1)
				for {
					prev := maxActive.Load()
					if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
						break
					}
				}
				entered <- struct{}{}
				<-release
				active.Add(-1)
				return struct{}{}, nil
			},
			func(FilePayload, struct{}) error { return nil },
		)
	}()

	for range 2 {
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for parallel sealed Markdown note workers")
		}
	}
	close(release)

	require.NoError(t, <-errCh)
	require.GreaterOrEqual(t, maxActive.Load(), int64(2))
	require.Equal(t, int64(1), skipped.Load())
	require.Equal(t, int64(count), discovered.Load())
	require.Equal(t, int64(count), completed.Load())

	wantErr := errors.New("boom")
	err := processMarkdownCandidatesWithSourcesOrdered(
		context.Background(),
		candidates,
		sources,
		nil,
		nil,
		nil,
		func(p FilePayload) (struct{}, error) {
			if p.Candidate.RelPath == "note-01.md" {
				return struct{}{}, wantErr
			}
			return struct{}{}, nil
		},
		func(FilePayload, struct{}) error { return nil },
	)
	require.ErrorIs(t, err, wantErr)
}

func TestProcessMarkdownCandidatesWithSourcesOrderedSubmitsInCanonicalOrder(t *testing.T) {
	t.Parallel()

	// Three notes where A and C share compatible selector X, while B has
	// conflicting selector Y. Force B to finish prepare before A (safe even with
	// GOMAXPROCS=1 where ClampIndexWorkers returns 2 workers) and verify commit
	// receives canonical A, B, C order so lexicographic-earliest-owner semantics
	// (matching claimAnchorLabelsTx) keep BOTH A and C while dropping B.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	relPaths := []string{"notes/A.md", "notes/B.md", "notes/C.md"}
	candidates := make([]FileCandidate, len(relPaths))
	sources := make(map[paths.NotePath]noteformat.AuthoredSource, len(relPaths))
	for i, rel := range relPaths {
		content := []byte("# " + rel + "\n")
		candidates[i] = FileCandidate{
			Kind:    FileKindNote,
			RelPath: rel,
			AbsPath: filepath.Join("/vault", filepath.FromSlash(rel)),
			ModTime: 100 + int64(i),
		}
		src, err := noteformat.NewAuthoredSource(
			paths.NotePath(rel),
			markdown.New().Descriptor(),
			content,
			100+int64(i),
		)
		require.NoError(t, err)
		sources[paths.NotePath(rel)] = src
	}

	bDone := make(chan struct{})
	var bFinishedBeforeA atomic.Bool
	var commitOrder []string
	var activeSelector string
	owners := map[string]bool{}
	selectorByPath := map[string]string{
		"notes/A.md": "X",
		"notes/B.md": "Y",
		"notes/C.md": "X",
	}

	err := processMarkdownCandidatesWithSourcesOrdered(
		ctx,
		candidates,
		sources,
		nil,
		nil,
		nil,
		func(p FilePayload) (string, error) {
			switch p.Candidate.RelPath {
			case "notes/B.md":
				close(bDone)
			case "notes/A.md":
				select {
				case <-bDone:
					bFinishedBeforeA.Store(true)
				case <-ctx.Done():
					return "", ctx.Err()
				}
			}
			return selectorByPath[p.Candidate.RelPath], nil
		},
		func(p FilePayload, selector string) error {
			commitOrder = append(commitOrder, p.Candidate.RelPath)
			// Mirror claimAnchorLabelsTx lexicographic-earliest-owner semantics:
			// a conflicting note displaces existing owners only if note.Path < earliest owner;
			// otherwise the incoming conflicting note is dropped.
			if activeSelector == "" || activeSelector == selector {
				activeSelector = selector
				owners[p.Candidate.RelPath] = true
				return nil
			}
			earliest := ""
			for owner := range owners {
				if earliest == "" || owner < earliest {
					earliest = owner
				}
			}
			if p.Candidate.RelPath < earliest {
				clear(owners)
				activeSelector = selector
				owners[p.Candidate.RelPath] = true
			}
			return nil
		},
	)
	require.NoError(t, err)
	require.True(t, bFinishedBeforeA.Load(), "B must finish prepare before A to exercise out-of-order buffering")
	require.Equal(t, []string{"notes/A.md", "notes/B.md", "notes/C.md"}, commitOrder)
	require.Equal(t, "X", activeSelector)
	require.True(t, owners["notes/A.md"], "canonical earliest owner A must survive")
	require.True(t, owners["notes/C.md"], "compatible owner C must survive alongside A")
	require.False(t, owners["notes/B.md"], "conflicting owner B must be dropped")
}
