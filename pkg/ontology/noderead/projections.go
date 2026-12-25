package noderead

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	"github.com/atomicobject/rhizome/pkg/paths"
	semdb "github.com/atomicobject/rhizome/pkg/store"
)

// Projections returns projections in request order, including nil entries for
// misses. Host metadata, types, and assessments are loaded as one batch; source
// projections share the same per-ref cache as Projection. When multiple distinct
// non-overlay host paths require cold preparation, snapshots and prepared
// documents are built across a bounded worker pool with cacheGeneration fencing.
func (s *Scope) Projections(ctx context.Context, refs []ontology.NodeRef) ([]*ontology.NodeProjection, error) {
	if s == nil || s.service == nil {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	pathsList := make([]string, 0, len(refs))
	for _, ref := range refs {
		ref = NormalizeRef(ref)
		if !ref.IsZero() && !s.projectionKnown[RefIdentityKey(ref)] {
			pathsList = append(pathsList, ref.NotePath)
		}
	}
	if len(pathsList) > 0 {
		if err := s.ensurePathStateLocked(ctx, pathsList); err != nil {
			return nil, err
		}
	}
	localPrepared, err := s.prepareColdPathsParallelLocked(ctx, pathsList)
	if err != nil {
		return nil, err
	}
	projections := make([]*ontology.NodeProjection, len(refs))
	for i, ref := range refs {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if localPrepared != nil {
			normRef := NormalizeRef(ref)
			if prepared, ok := localPrepared[normRef.NotePath]; ok {
				if prepared != nil {
					projection, err := prepared.ProjectForRead(normRef)
					if err != nil {
						return nil, err
					}
					projections[i] = projectFallback(projection)
				}
				continue
			}
		}
		projection, err := s.projectionLocked(ctx, ref)
		if err != nil {
			return nil, err
		}
		projections[i] = projection
	}
	return projections, nil
}

func (s *Scope) prepareColdPathsParallelLocked(ctx context.Context, pathsList []string) (map[string]*ontology.PreparedDocument, error) {
	if s.service == nil || s.service.Store == nil || len(pathsList) < 2 {
		return nil, nil
	}
	type coldWork struct {
		path             string
		row              semdb.NoteMetadataRow
		existingRoot     *ontology.RootDocumentSnapshot
		existingSnapshot *ontology.DocumentSnapshot
	}
	work := make([]coldWork, 0, len(pathsList))
	seen := make(map[string]struct{}, len(pathsList))
	for _, path := range normalizeStrings(pathsList) {
		if _, dup := seen[path]; dup {
			continue
		}
		seen[path] = struct{}{}
		if s.overlayHasPath(path) {
			continue
		}
		if _, known := s.preparedByPath[path]; known {
			continue
		}
		row, ok := s.noteRowByPath[path]
		if !ok || row.Projection.Status != semdb.NoteProjectionStatusCurrent {
			continue
		}
		if _, hasErr := s.snapshotKnownErr[path]; hasErr {
			continue
		}
		work = append(work, coldWork{
			path:             path,
			row:              row,
			existingRoot:     s.rootSnapshotByPath[path],
			existingSnapshot: s.snapshotByPath[path],
		})
	}
	if len(work) < 2 {
		return nil, nil
	}

	type coldResult struct {
		root              *ontology.RootDocumentSnapshot
		snapshot          *ontology.DocumentSnapshot
		prepared          *ontology.PreparedDocument
		needRecordContext bool
		cachePrepared     bool
		snapshotErr       error
		err               error
	}

	generation := s.cacheGeneration
	noteFormats := s.service.NoteFormats
	vaultDef := s.service.VaultDef
	reader := s.service.NoteReader
	schema := s.service.Schema
	results := make([]coldResult, len(work))

	func() {
		s.mu.Unlock()
		defer s.mu.Lock()

		workCtx, cancel := context.WithCancel(ctx)
		defer cancel()

		workers := boundedParallelWorkers(len(work))
		var nextIdx atomic.Int64
		var wg sync.WaitGroup
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				for {
					if workCtx.Err() != nil {
						return
					}
					idx := int(nextIdx.Add(1) - 1)
					if idx >= len(work) {
						return
					}
					item := work[idx]
					format := noteformat.FormatID(item.row.FormatID)
					if _, registered := noteFormats.Provider(format); registered {
						root := item.existingRoot
						if root == nil {
							var err error
							root, err = buildProviderRootSnapshot(workCtx, noteFormats, vaultDef, reader, item.row)
							if err != nil {
								results[idx].err = err
								cancel()
								return
							}
						}
						if root == nil {
							continue
						}
						prepared, err := ontology.PrepareDocument(root, schema)
						if err != nil {
							results[idx].root = root
							results[idx].err = err
							cancel()
							return
						}
						needRecordContext := root.Projection.Facts.Structure != nil &&
							len(root.Projection.Facts.Structure.Values) > 0 &&
							root.ContentHash == item.row.ContentHash &&
							root.Projection.ProviderVersion == item.row.Projection.ProviderVersion &&
							root.Projection.ProjectionVersion == item.row.Projection.ProjectionVersion
						results[idx] = coldResult{
							root:              root,
							prepared:          prepared,
							needRecordContext: needRecordContext,
							cachePrepared:     true,
						}
						continue
					}
					if _, selected := noteFormats.ProviderForPath(paths.RelPath(item.path)); selected {
						results[idx] = coldResult{cachePrepared: true}
						continue
					}
					snapshot := item.existingSnapshot
					if snapshot == nil {
						var err error
						snapshot, _, err = s.markdownStructuralSnapshotCompat(workCtx, item.row)
						if err != nil {
							results[idx].snapshotErr = err
							results[idx].err = err
							cancel()
							return
						}
					}
					if snapshot == nil {
						results[idx] = coldResult{cachePrepared: false}
						continue
					}
					prepared, err := snapshot.Prepare(schema)
					if err != nil {
						results[idx].snapshot = snapshot
						results[idx].err = err
						cancel()
						return
					}
					results[idx] = coldResult{
						snapshot:      snapshot,
						prepared:      prepared,
						cachePrepared: true,
					}
				}
			}()
		}
		wg.Wait()
	}()

	var firstErr error
	for _, res := range results {
		firstErr = preferPrimaryErr(firstErr, res.err)
	}
	if canceled := readCancellation(ctx, firstErr); canceled != nil {
		return nil, canceled
	}
	if firstErr != nil {
		if s.cacheGeneration == generation {
			for i, res := range results {
				if res.snapshotErr != nil && readCancellation(ctx, res.snapshotErr) == nil {
					s.snapshotKnownErr[work[i].path] = res.snapshotErr
				}
			}
		}
		return nil, firstErr
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	recordContextPaths := make([]string, 0)
	for i, res := range results {
		if res.needRecordContext {
			recordContextPaths = append(recordContextPaths, work[i].path)
		}
	}
	if len(recordContextPaths) > 0 {
		rows, loadErr := s.service.Store.OntologyNodesByPaths(ctx, recordContextPaths)
		if canceled := readCancellation(ctx, loadErr); canceled != nil {
			return nil, canceled
		}
		if loadErr != nil {
			return nil, loadErr
		}
		byPath := make(map[string][]readmodel.NodeRow, len(recordContextPaths))
		for _, row := range rows {
			byPath[row.NotePath] = append(byPath[row.NotePath], row)
		}
		for i, res := range results {
			if !res.needRecordContext || res.prepared == nil {
				continue
			}
			if err := res.prepared.ApplyIndexedRecordContext(byPath[work[i].path]); err != nil {
				return nil, err
			}
		}
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if s.cacheGeneration != generation {
		local := make(map[string]*ontology.PreparedDocument, len(work))
		for i, res := range results {
			if res.cachePrepared {
				local[work[i].path] = res.prepared
			}
		}
		return local, nil
	}

	for i, res := range results {
		path := work[i].path
		if res.root != nil {
			s.rootSnapshotByPath[path] = res.root
		}
		if res.snapshot != nil {
			s.snapshotByPath[path] = res.snapshot
		}
		if res.cachePrepared {
			s.preparedByPath[path] = res.prepared
		}
	}
	return nil, nil
}

// preferPrimaryErr keeps the first worker error, except that a failure replaces
// the cancellation it caused in an earlier-indexed sibling.
func preferPrimaryErr(current, next error) error {
	if current == nil || (next != nil && errors.Is(current, context.Canceled) && !errors.Is(next, context.Canceled)) {
		return next
	}
	return current
}
