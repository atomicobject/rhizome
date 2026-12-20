//go:build cgo

package codeanchor_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"github.com/atomicobject/rhizome/pkg/testutil/sqlitefixture"
	"os"
	"path/filepath"
	"sync"
	"testing"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/indexingperf"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/stretchr/testify/require"
)

func TestRebuildAllCallEdgesPublishesPackageTypedRelationshipsFromCurrentVaultBytes(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/app\n\ngo 1.24\n"), 0o644))
	dispatchDir := filepath.Join(root, "dispatch")
	require.NoError(t, os.MkdirAll(dispatchDir, 0o755))
	files := map[string]string{
		"queue.go": `package dispatch
type Queue struct{}
func (*Queue) Drain() {}
`,
		"worker.go": `package dispatch
type Worker struct { Queue *Queue }
func (w *Worker) Sync() { w.Queue.Drain() }
`,
		"store.go": `package dispatch
type OperationStore interface { Save(string) error }
type MemoryOperationStore struct{}
func (*MemoryOperationStore) Save(string) error { return nil }
`,
	}
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()
	svc := codeanchor.NewServiceWithOptions(store, []codeanchor.LanguageIndexer{codeanchor.NewGoIndexer()}, codeanchor.WithBasePath(root), codeanchor.WithWriteAccess(), codeanchor.WithoutWarmCache())
	for name, content := range files {
		absPath := filepath.Join(dispatchDir, name)
		require.NoError(t, os.WriteFile(absPath, []byte(content), 0o644))
		require.NoError(t, svc.IndexCodeFile(ctx, codeanchor.LangGo, absPath, []byte(content)))
	}

	require.NoError(t, svc.RebuildAllCallEdges(ctx))
	calls, err := store.GoDerivedRelationshipsByTargets(ctx, codeanchor.GoRelationshipCalls, []string{"example.com/app/dispatch.Queue.Drain"})
	require.NoError(t, err)
	require.Contains(t, calls["example.com/app/dispatch.Queue.Drain"], codeanchor.GoDerivedRelationship{
		Kind: codeanchor.GoRelationshipCalls, SourcePath: "dispatch/worker.go",
		SourceFQN: "example.com/app/dispatch.Worker.Sync", TargetFQN: "example.com/app/dispatch.Queue.Drain",
	})
	implementers, err := store.GoDerivedRelationshipsByTargets(ctx, codeanchor.GoRelationshipImplements, []string{"example.com/app/dispatch.OperationStore"})
	require.NoError(t, err)
	require.Contains(t, implementers["example.com/app/dispatch.OperationStore"], codeanchor.GoDerivedRelationship{
		Kind: codeanchor.GoRelationshipImplements, SourcePath: "dispatch/store.go",
		SourceFQN: "example.com/app/dispatch.MemoryOperationStore", TargetFQN: "example.com/app/dispatch.OperationStore", PointerOnly: true,
	})
	drainIDs, err := store.IntelAnchorIDsByFQN(ctx, "example.com/app/dispatch.Queue.Drain", 2)
	require.NoError(t, err)
	require.Len(t, drainIDs, 1)
	callerAnchors, err := store.CallerAnchorsByCalleeIDs(ctx, drainIDs, 5)
	require.NoError(t, err)
	require.Equal(t, "example.com/app/dispatch.Worker.Sync", callerAnchors[drainIDs[0]][0].FQN)
	workerIDs, err := store.IntelAnchorIDsByFQN(ctx, "example.com/app/dispatch.Worker.Sync", 2)
	require.NoError(t, err)
	require.Len(t, workerIDs, 1)
	calleeAnchors, err := store.CallAnchorsByCallerIDs(ctx, workerIDs, 5, 2)
	require.NoError(t, err)
	require.Equal(t, "example.com/app/dispatch.Queue.Drain", calleeAnchors[workerIDs[0]][0].FQN)
	interfaceIDs, err := store.IntelAnchorIDsByFQN(ctx, "example.com/app/dispatch.OperationStore", 2)
	require.NoError(t, err)
	require.Len(t, interfaceIDs, 1)
	implementerAnchors, err := store.ImplementerAnchorsByTargetIDs(ctx, interfaceIDs, 5)
	require.NoError(t, err)
	require.Equal(t, "example.com/app/dispatch.MemoryOperationStore", implementerAnchors[interfaceIDs[0]][0].FQN)
}

func TestRebuildAllCallEdgesRejectsGoPackageSourceSymlinkOutsideVault(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	parent := t.TempDir()
	root := filepath.Join(parent, "vault")
	require.NoError(t, os.MkdirAll(filepath.Join(root, "dispatch"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/app\n\ngo 1.24\n"), 0o644))
	external := filepath.Join(parent, "outside.go")
	content := `package dispatch
type Store interface { Save() }
type Memory struct{}
func (*Memory) Save() {}
`
	require.NoError(t, os.WriteFile(external, []byte(content), 0o644))
	linked := filepath.Join(root, "dispatch", "outside.go")
	require.NoError(t, os.Symlink(external, linked))

	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()
	svc := codeanchor.NewServiceWithOptions(store, []codeanchor.LanguageIndexer{codeanchor.NewGoIndexer()}, codeanchor.WithBasePath(root), codeanchor.WithWriteAccess(), codeanchor.WithoutWarmCache())
	digest := sha256.Sum256([]byte(content))
	key := codeanchor.GoPackageKey{ImportPath: "example.com/app/dispatch", Directory: "dispatch", PackageName: "dispatch", BuildVariant: codeanchor.CurrentGoBuildVariant()}
	require.NoError(t, store.ApplyCodePersistenceBatch(ctx, codeanchor.CodePersistenceBatch{Summaries: []codeanchor.FileSummary{{
		FilePath: "dispatch/outside.go", Lang: codeanchor.LangGo, Hash: fmt.Sprintf("%x", digest), ParseStatus: codeanchor.ParseOK, GoPackage: &key,
	}}}))
	require.NoError(t, svc.RebuildAllCallEdges(ctx))

	visible, err := store.GoDerivedRelationshipsByTargets(ctx, codeanchor.GoRelationshipImplements, []string{"example.com/app/dispatch.Store"})
	require.NoError(t, err)
	require.Empty(t, visible["example.com/app/dispatch.Store"])
}

func TestRebuildGoPackageRelationshipsHandlesIncrementalMethodPackageAndFileRemoval(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/app\n\ngo 1.24\n"), 0o644))
	store, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	defer func() { _ = store.Close() }()
	svc := codeanchor.NewServiceWithOptions(store, []codeanchor.LanguageIndexer{codeanchor.NewGoIndexer()}, codeanchor.WithBasePath(root), codeanchor.WithWriteAccess(), codeanchor.WithoutWarmCache())

	dispatchDir := filepath.Join(root, "dispatch")
	require.NoError(t, os.MkdirAll(dispatchDir, 0o755))
	queuePath := filepath.Join(dispatchDir, "queue.go")
	workerPath := filepath.Join(dispatchDir, "worker.go")
	queue := "package dispatch\ntype Queue struct{}\nfunc (*Queue) Drain() {}\n"
	workerWithCall := "package dispatch\ntype Worker struct{ Queue *Queue }\nfunc (w *Worker) Sync(){ w.Queue.Drain() }\n"
	workerWithoutCall := "package dispatch\ntype Worker struct{ Queue *Queue }\nfunc (w *Worker) Sync(){}\n"
	for path, content := range map[string]string{queuePath: queue, workerPath: workerWithCall} {
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644))
		require.NoError(t, svc.IndexCodeFile(ctx, codeanchor.LangGo, path, []byte(content)))
	}
	require.NoError(t, svc.RebuildAllCallEdges(ctx))
	target := "example.com/app/dispatch.Queue.Drain"
	visible, err := store.GoDerivedRelationshipsByTargets(ctx, codeanchor.GoRelationshipCalls, []string{target})
	require.NoError(t, err)
	require.Len(t, visible[target], 1)
	require.NoError(t, os.WriteFile(workerPath, []byte(workerWithoutCall), 0o644))
	require.NoError(t, svc.IndexCodeFile(ctx, codeanchor.LangGo, workerPath, []byte(workerWithoutCall)))
	require.NoError(t, svc.RebuildCallEdgesForPaths(ctx, []string{workerPath}))
	visible, err = store.GoDerivedRelationshipsByTargets(ctx, codeanchor.GoRelationshipCalls, []string{target})
	require.NoError(t, err)
	require.Empty(t, visible[target], "removing only the method call must replace the prior package proof")

	soloDir := filepath.Join(root, "solo")
	require.NoError(t, os.MkdirAll(soloDir, 0o755))
	soloPath := filepath.Join(soloDir, "store.go")
	oldPackage := "package solo\ntype Store interface{ Save() }\ntype Memory struct{}\nfunc (*Memory) Save(){}\n"
	require.NoError(t, os.WriteFile(soloPath, []byte(oldPackage), 0o644))
	require.NoError(t, svc.IndexCodeFile(ctx, codeanchor.LangGo, soloPath, []byte(oldPackage)))
	require.NoError(t, svc.RebuildCallEdgesForPaths(ctx, []string{soloPath}))
	newPackage := "package renamed\ntype Store interface{ Save() }\ntype Memory struct{}\nfunc (*Memory) Save(){}\n"
	require.NoError(t, os.WriteFile(soloPath, []byte(newPackage), 0o644))
	require.NoError(t, svc.IndexCodeFile(ctx, codeanchor.LangGo, soloPath, []byte(newPackage)))
	require.NoError(t, svc.RebuildCallEdgesForPaths(ctx, []string{soloPath}))
	snapshots, err := store.GoPackageSnapshotsForPaths(ctx, []string{"solo/store.go"})
	require.NoError(t, err)
	require.Len(t, snapshots, 1, "the renamed package must atomically remove its old package state")
	require.Equal(t, "renamed", snapshots[0].Package.PackageName)

	require.NoError(t, store.DeleteFile(ctx, "solo/store.go"))
	require.NoError(t, svc.RebuildCallEdgesForPaths(ctx, []string{soloPath}))
	snapshots, err = store.GoPackageSnapshotsForPaths(ctx, []string{"solo/store.go"})
	require.NoError(t, err)
	require.Empty(t, snapshots, "deleting the last package file must remove its relationship state")
}

type recordingGoRelationshipStore struct {
	*sqlite.Store
	mu           sync.Mutex
	replaceCalls int
	replacements []codeanchor.GoPackageRelationshipReplacement
}

func (s *recordingGoRelationshipStore) ReplaceGoPackageRelationships(ctx context.Context, replacements []codeanchor.GoPackageRelationshipReplacement) error {
	s.mu.Lock()
	s.replaceCalls++
	s.replacements = append([]codeanchor.GoPackageRelationshipReplacement(nil), replacements...)
	s.mu.Unlock()
	return s.Store.ReplaceGoPackageRelationships(ctx, replacements)
}

type cachingGoRelationshipStore struct {
	*recordingGoRelationshipStore
	states map[string]codeanchor.GoPackageRelationshipState
}

func (s *cachingGoRelationshipStore) GoPackageRelationshipStates(_ context.Context, packageKeys []string) (map[string]codeanchor.GoPackageRelationshipState, error) {
	out := make(map[string]codeanchor.GoPackageRelationshipState, len(packageKeys))
	for _, key := range packageKeys {
		if st, ok := s.states[key]; ok {
			out[key] = st
		}
	}
	return out, nil
}

func TestRebuildGoPackageRelationships_ParallelEquivalenceOrderingAndSpan(t *testing.T) {
	t.Parallel()
	collector := indexingperf.New()
	ctx := indexingperf.WithCollector(context.Background(), collector)
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/app\n\ngo 1.24\n"), 0o644))

	baseStore, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	defer func() { _ = baseStore.Close() }()
	store := &recordingGoRelationshipStore{Store: baseStore}

	svc := codeanchor.NewServiceWithOptions(
		store,
		[]codeanchor.LanguageIndexer{codeanchor.NewGoIndexer()},
		codeanchor.WithBasePath(root),
		codeanchor.WithWriteAccess(),
		codeanchor.WithoutWarmCache(),
	)

	const pkgCount = 6
	for i := range pkgCount {
		dirName := fmt.Sprintf("pkg%d", i)
		dirPath := filepath.Join(root, dirName)
		require.NoError(t, os.MkdirAll(dirPath, 0o755))
		src := fmt.Sprintf(`package %s
type Runner interface { Run() }
type Impl struct{}
func (*Impl) Run() {}
func Start(r *Impl) { r.Run() }
`, dirName)
		filePath := filepath.Join(dirPath, "impl.go")
		require.NoError(t, os.WriteFile(filePath, []byte(src), 0o644))
		require.NoError(t, svc.IndexCodeFile(ctx, codeanchor.LangGo, filePath, []byte(src)))
	}

	expectedSnapshots, err := baseStore.GoPackageSnapshotsForPaths(ctx, nil)
	require.NoError(t, err)
	require.Len(t, expectedSnapshots, pkgCount)

	require.NoError(t, svc.RebuildGoPackageRelationshipsForPaths(ctx, nil))
	require.Equal(t, 1, store.replaceCalls, "parallel rebuild must call ReplaceGoPackageRelationships once")
	require.Len(t, store.replacements, pkgCount)
	for i, snap := range expectedSnapshots {
		require.Equal(t, snap.Package, store.replacements[i].Package, "replacement order must match deterministic snapshot order")
		require.Equal(t, snap.MembershipDigest, store.replacements[i].MembershipDigest)
		require.True(t, store.replacements[i].Complete)
	}

	for i := range pkgCount {
		targetCall := fmt.Sprintf("example.com/app/pkg%d.Impl.Run", i)
		calls, err := baseStore.GoDerivedRelationshipsByTargets(ctx, codeanchor.GoRelationshipCalls, []string{targetCall})
		require.NoError(t, err)
		require.Len(t, calls[targetCall], 1)

		targetIface := fmt.Sprintf("example.com/app/pkg%d.Runner", i)
		impls, err := baseStore.GoDerivedRelationshipsByTargets(ctx, codeanchor.GoRelationshipImplements, []string{targetIface})
		require.NoError(t, err)
		require.Len(t, impls[targetIface], 1)
	}

	summary := collector.RenderSummary()
	require.Contains(t, summary, "rebuild_go_package_relationships")
}

func TestRebuildGoPackageRelationships_SkipsUnchangedPackagesWhenStateStoreMatches(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/app\n\ngo 1.24\n"), 0o644))

	baseStore, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	defer func() { _ = baseStore.Close() }()
	recStore := &recordingGoRelationshipStore{Store: baseStore}
	cachedStore := &cachingGoRelationshipStore{
		recordingGoRelationshipStore: recStore,
		states:                       make(map[string]codeanchor.GoPackageRelationshipState),
	}

	svc := codeanchor.NewServiceWithOptions(
		cachedStore,
		[]codeanchor.LanguageIndexer{codeanchor.NewGoIndexer()},
		codeanchor.WithBasePath(root),
		codeanchor.WithWriteAccess(),
		codeanchor.WithoutWarmCache(),
	)

	pkgDirs := []string{"pkg_cached", "pkg_stale_digest", "pkg_invalid", "pkg_incomplete", "pkg_old_version"}
	for _, dirName := range pkgDirs {
		dirPath := filepath.Join(root, dirName)
		require.NoError(t, os.MkdirAll(dirPath, 0o755))
		src := fmt.Sprintf("package %s\ntype S struct{}\nfunc (*S) Run() {}\n", dirName)
		filePath := filepath.Join(dirPath, "s.go")
		require.NoError(t, os.WriteFile(filePath, []byte(src), 0o644))
		require.NoError(t, svc.IndexCodeFile(ctx, codeanchor.LangGo, filePath, []byte(src)))
	}

	snapshots, err := baseStore.GoPackageSnapshotsForPaths(ctx, nil)
	require.NoError(t, err)
	require.Len(t, snapshots, len(pkgDirs))

	var expectedRebuilt []string
	for _, snap := range snapshots {
		key := snap.Package.StorageKey()
		switch snap.Package.PackageName {
		case "pkg_cached":
			cachedStore.states[key] = codeanchor.GoPackageRelationshipState{
				PackageKey:       key,
				MembershipDigest: snap.MembershipDigest,
				AnalyzerVersion:  codeanchor.GoRelationshipAnalyzerVersion,
				Complete:         true,
				Valid:            true,
			}
		case "pkg_stale_digest":
			cachedStore.states[key] = codeanchor.GoPackageRelationshipState{
				PackageKey:       key,
				MembershipDigest: "stale-digest",
				AnalyzerVersion:  codeanchor.GoRelationshipAnalyzerVersion,
				Complete:         true,
				Valid:            true,
			}
			expectedRebuilt = append(expectedRebuilt, snap.Package.PackageName)
		case "pkg_invalid":
			cachedStore.states[key] = codeanchor.GoPackageRelationshipState{
				PackageKey:       key,
				MembershipDigest: snap.MembershipDigest,
				AnalyzerVersion:  codeanchor.GoRelationshipAnalyzerVersion,
				Complete:         true,
				Valid:            false,
			}
			expectedRebuilt = append(expectedRebuilt, snap.Package.PackageName)
		case "pkg_incomplete":
			cachedStore.states[key] = codeanchor.GoPackageRelationshipState{
				PackageKey:       key,
				MembershipDigest: snap.MembershipDigest,
				AnalyzerVersion:  codeanchor.GoRelationshipAnalyzerVersion,
				Complete:         false,
				Valid:            true,
			}
			expectedRebuilt = append(expectedRebuilt, snap.Package.PackageName)
		case "pkg_old_version":
			cachedStore.states[key] = codeanchor.GoPackageRelationshipState{
				PackageKey:       key,
				MembershipDigest: snap.MembershipDigest,
				AnalyzerVersion:  "v1",
				Complete:         true,
				Valid:            true,
			}
			expectedRebuilt = append(expectedRebuilt, snap.Package.PackageName)
		}
	}

	// Remove the cached package's file on disk to prove it is never re-read or analyzed.
	require.NoError(t, os.Remove(filepath.Join(root, "pkg_cached", "s.go")))

	require.NoError(t, svc.RebuildGoPackageRelationshipsForPaths(ctx, nil))
	require.Equal(t, 1, recStore.replaceCalls)
	gotRebuilt := make([]string, 0, len(recStore.replacements))
	for _, rep := range recStore.replacements {
		gotRebuilt = append(gotRebuilt, rep.Package.PackageName)
	}
	require.Equal(t, expectedRebuilt, gotRebuilt)
}

func TestRebuildGoPackageRelationships_HonorsContextCancellation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/app\n\ngo 1.24\n"), 0o644))

	baseStore, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	defer func() { _ = baseStore.Close() }()
	store := &recordingGoRelationshipStore{Store: baseStore}

	svc := codeanchor.NewServiceWithOptions(
		store,
		[]codeanchor.LanguageIndexer{codeanchor.NewGoIndexer()},
		codeanchor.WithBasePath(root),
		codeanchor.WithWriteAccess(),
		codeanchor.WithoutWarmCache(),
	)

	dirPath := filepath.Join(root, "dispatch")
	require.NoError(t, os.MkdirAll(dirPath, 0o755))
	filePath := filepath.Join(dirPath, "queue.go")
	src := "package dispatch\ntype Queue struct{}\nfunc (*Queue) Drain() {}\n"
	require.NoError(t, os.WriteFile(filePath, []byte(src), 0o644))
	require.NoError(t, svc.IndexCodeFile(ctx, codeanchor.LangGo, filePath, []byte(src)))

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	require.ErrorIs(t, svc.RebuildGoPackageRelationshipsForPaths(cancelled, nil), context.Canceled)
	require.Zero(t, store.replaceCalls)
}

func TestRebuildGoPackageRelationships_RecoversAfterTransientMissingSource(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/app\n\ngo 1.24\n"), 0o644))

	baseStore, err := sqlitefixture.Open(filepath.Join(root, ".rhizome", "db.sqlite"))
	require.NoError(t, err)
	defer func() { _ = baseStore.Close() }()

	svc := codeanchor.NewServiceWithOptions(
		baseStore,
		[]codeanchor.LanguageIndexer{codeanchor.NewGoIndexer()},
		codeanchor.WithBasePath(root),
		codeanchor.WithWriteAccess(),
		codeanchor.WithoutWarmCache(),
	)

	dirPath := filepath.Join(root, "recoverpkg")
	require.NoError(t, os.MkdirAll(dirPath, 0o755))
	filePath := filepath.Join(dirPath, "impl.go")
	src := `package recoverpkg
type Runner interface { Run() }
type Impl struct{}
func (*Impl) Run() {}
func Start(r *Impl) { r.Run() }
`
	require.NoError(t, os.WriteFile(filePath, []byte(src), 0o644))
	require.NoError(t, svc.IndexCodeFile(ctx, codeanchor.LangGo, filePath, []byte(src)))

	// Simulate transient unreadable/missing file on disk while persisted membership is unchanged.
	require.NoError(t, os.Remove(filePath))
	require.NoError(t, svc.RebuildGoPackageRelationshipsForPaths(ctx, nil))

	targetCall := "example.com/app/recoverpkg.Impl.Run"
	calls, err := baseStore.GoDerivedRelationshipsByTargets(ctx, codeanchor.GoRelationshipCalls, []string{targetCall})
	require.NoError(t, err)
	require.Empty(t, calls[targetCall], "incomplete rebuild with missing source records no call relationships")

	// File becomes readable again with unchanged persisted membership: rebuild must NOT skip it.
	require.NoError(t, os.WriteFile(filePath, []byte(src), 0o644))
	require.NoError(t, svc.RebuildGoPackageRelationshipsForPaths(ctx, nil))

	calls, err = baseStore.GoDerivedRelationshipsByTargets(ctx, codeanchor.GoRelationshipCalls, []string{targetCall})
	require.NoError(t, err)
	require.Len(t, calls[targetCall], 1, "restored source must re-analyze and publish relationships despite unchanged membership")
}
