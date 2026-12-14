package codeanchor

import (
	"context"
	"os"
	"runtime"
	"sync"
	"sync/atomic"

	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/paths"
)

// GoPackageRelationshipState describes the persisted analysis state for a Go
// package so rebuilds can skip packages whose membership digest and analyzer
// version are already current and valid.
type GoPackageRelationshipState struct {
	PackageKey       string
	MembershipDigest string
	AnalyzerVersion  string
	Complete         bool
	Valid            bool
}

type goPackageRelationshipStore interface {
	GoPackageSnapshotsForPaths(ctx context.Context, sourcePaths []string) ([]GoPackageSnapshot, error)
	ReplaceGoPackageRelationships(ctx context.Context, replacements []GoPackageRelationshipReplacement) error
}

type goPackageRelationshipStateStore interface {
	GoPackageRelationshipStates(ctx context.Context, packageKeys []string) (map[string]GoPackageRelationshipState, error)
}

// RebuildGoPackageRelationshipsForPaths publishes exact relationships derived
// from complete persisted Go package snapshots containing the supplied paths.
func (s *Service) RebuildGoPackageRelationshipsForPaths(ctx context.Context, filePaths []string) error {
	return s.rebuildGoPackageRelationships(ctx, filePaths)
}

func (s *Service) rebuildGoPackageRelationships(ctx context.Context, sourcePaths []string) (returnErr error) {
	end := indexingperf.StartSpan(ctx, "rebuild_go_package_relationships")
	defer func() { end(returnErr) }()
	if ctx == nil {
		ctx = context.Background()
	}
	store, ok := s.store.(goPackageRelationshipStore)
	if !ok {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	snapshots, err := store.GoPackageSnapshotsForPaths(ctx, sourcePaths)
	if err != nil {
		return err
	}
	if len(snapshots) == 0 {
		return nil
	}

	var existingStates map[string]GoPackageRelationshipState
	if stateStore, ok := s.store.(goPackageRelationshipStateStore); ok {
		keys := make([]string, 0, len(snapshots))
		for _, snapshot := range snapshots {
			keys = append(keys, snapshot.Package.StorageKey())
		}
		states, err := stateStore.GoPackageRelationshipStates(ctx, keys)
		if err != nil {
			return err
		}
		existingStates = states
	}

	type goPackageReplacementResult struct {
		replacement GoPackageRelationshipReplacement
		include     bool
	}
	results := make([]goPackageReplacementResult, len(snapshots))
	workIndices := make([]int, 0, len(snapshots))
	for i, snapshot := range snapshots {
		if !goPackageSnapshotHasCurrentMember(snapshot) {
			results[i] = goPackageReplacementResult{
				replacement: GoPackageRelationshipReplacement{
					Package:          snapshot.Package,
					MembershipDigest: snapshot.MembershipDigest,
					AnalyzerVersion:  GoRelationshipAnalyzerVersion,
					Remove:           true,
				},
				include: true,
			}
			continue
		}
		if len(existingStates) > 0 {
			if state, ok := existingStates[snapshot.Package.StorageKey()]; ok &&
				state.Valid &&
				state.Complete &&
				state.MembershipDigest != "" &&
				state.MembershipDigest == snapshot.MembershipDigest &&
				state.AnalyzerVersion == GoRelationshipAnalyzerVersion {
				continue
			}
		}
		workIndices = append(workIndices, i)
	}

	if len(workIndices) > 0 {
		workerCount := min(len(workIndices), max(1, runtime.GOMAXPROCS(0)))
		workCtx, cancel := context.WithCancel(ctx)
		defer cancel()

		var (
			nextJob  atomic.Int64
			errMu    sync.Mutex
			firstErr error
			wg       sync.WaitGroup
		)
		recordErr := func(err error) {
			if err == nil {
				return
			}
			errMu.Lock()
			if firstErr == nil {
				firstErr = err
				cancel()
			}
			errMu.Unlock()
		}

		wg.Add(workerCount)
		for range workerCount {
			go func() {
				defer wg.Done()
				for {
					if workCtx.Err() != nil {
						return
					}
					pos := int(nextJob.Add(1) - 1)
					if pos >= len(workIndices) {
						return
					}
					idx := workIndices[pos]
					replacement, err := s.analyzeGoPackageSnapshot(workCtx, snapshots[idx])
					if err != nil {
						recordErr(err)
						return
					}
					results[idx] = goPackageReplacementResult{
						replacement: replacement,
						include:     true,
					}
				}
			}()
		}
		wg.Wait()
		if firstErr != nil {
			return firstErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}

	replacements := make([]GoPackageRelationshipReplacement, 0, len(snapshots))
	for _, res := range results {
		if res.include {
			replacements = append(replacements, res.replacement)
		}
	}
	if len(replacements) == 0 {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return store.ReplaceGoPackageRelationships(ctx, replacements)
}

func goPackageSnapshotHasCurrentMember(snapshot GoPackageSnapshot) bool {
	pkgKey := snapshot.Package.StorageKey()
	for _, member := range snapshot.Membership {
		if member.PackageKey == pkgKey {
			return true
		}
	}
	return false
}

func (s *Service) analyzeGoPackageSnapshot(ctx context.Context, snapshot GoPackageSnapshot) (GoPackageRelationshipReplacement, error) {
	readable := make([]GoPackageSource, 0, len(snapshot.Sources))
	for _, source := range snapshot.Sources {
		if err := ctx.Err(); err != nil {
			return GoPackageRelationshipReplacement{}, err
		}
		absPath, err := s.vault.AbsCode(paths.CodePath(source.Path))
		if err != nil {
			continue
		}
		if _, err := s.vault.RelCodeStrict(absPath.String()); err != nil {
			continue
		}
		content, err := os.ReadFile(absPath.String())
		if err != nil {
			continue
		}
		source.Content = content
		readable = append(readable, source)
	}
	snapshot.Sources = readable
	analysis, err := AnalyzeGoPackageRelationships(ctx, snapshot)
	if err != nil {
		return GoPackageRelationshipReplacement{}, err
	}
	return GoPackageRelationshipReplacement{
		Package:          analysis.Package,
		MembershipDigest: analysis.MembershipDigest,
		AnalyzerVersion:  analysis.AnalyzerVersion,
		Complete:         analysis.Complete,
		Diagnostics:      analysis.Diagnostics,
		Relationships:    analysis.Relationships,
	}, nil
}
