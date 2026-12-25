package notemeta

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"

	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/paths"
	semdb "github.com/atomicobject/rhizome/pkg/store"
)

// ErrProjectionNotCurrent reports that persisted source identity exists but
// its provider-derived facts cannot safely be consumed by a runtime-aware
// reader. Callers must rebuild metadata rather than treating stale or fatal
// facts as current.
var ErrProjectionNotCurrent = errors.New("note projection is not current")

// Indexer owns the runtime needed to turn canonical authored source bytes into
// raw note metadata. The runtime is explicit so no package-global provider
// configuration can make cache, indexing, and downstream reads disagree.
type Indexer struct {
	formats noteformat.Runtime
	sources *sync.Map
}

// NewIndexer constructs an explicit provider-aware note metadata indexer.
func NewIndexer(formats noteformat.Runtime) (Indexer, error) {
	if len(formats.Registry().IDs()) == 0 {
		return Indexer{}, fmt.Errorf("note format runtime is required")
	}
	return Indexer{formats: formats}, nil
}

func (i Indexer) runtime() (noteformat.Runtime, error) {
	if len(i.formats.Registry().IDs()) == 0 {
		return noteformat.Runtime{}, fmt.Errorf("note format runtime is required")
	}
	return i.formats, nil
}

// Validate reports whether the indexer has an explicit note-format runtime.
// Application entry points use this before opening stores or acquiring locks
// so a missing composition dependency fails without mutating durable state.
func (i Indexer) Validate() error {
	_, err := i.runtime()
	return err
}

// FormatRuntime returns the explicit immutable note-format runtime configured
// for this indexer. It applies the same validation as every Indexer operation
// so application composition cannot accidentally construct a second runtime.
func (i Indexer) FormatRuntime() (noteformat.Runtime, error) {
	return i.runtime()
}

// projectionCurrentForRow verifies one persisted row against the selected
// provider at its canonical authored path. The store deliberately keeps stale
// and fatal source identity inspectable; provider-aware consumers use this
// gate before consuming its derived facts.
func (i Indexer) projectionCurrentForRow(row semdb.NoteMetadataRow) bool {
	return row.Projection.Status == semdb.NoteProjectionStatusCurrent &&
		row.Projection.SourceContentHash != "" &&
		row.Projection.SourceContentHash == row.ContentHash &&
		i.ProjectionDescriptorMatches(row.Path, row.FormatID, row.Projection.ProviderVersion, row.Projection.ProjectionVersion)
}

// ProjectionDescriptorMatches checks whether a persisted current projection's
// canonical path, format, and provider/projection versions match the active
// runtime provider.
func (i Indexer) ProjectionDescriptorMatches(rawPath, formatID, providerVersion, projectionVersion string) bool {
	runtime, err := i.runtime()
	if err != nil {
		return false
	}
	path, err := paths.CleanNotePath(rawPath)
	if err != nil || path.String() != rawPath {
		return false
	}
	provider, ok := runtime.ProviderForPath(paths.RelPath(path))
	if !ok {
		return false
	}
	descriptor := provider.Descriptor()
	return formatID == string(descriptor.ID) &&
		providerVersion == descriptor.ProviderVersion &&
		projectionVersion == descriptor.ProjectionVersion
}

// UsableNoteMetadataRowsByPaths returns provider-current durable rows without
// using the global metadata-ready bit as a read barrier. Stores that do not
// expose Rhizome's internal durable-row seam retain the existing globally
// gated behavior.
func (i Indexer) UsableNoteMetadataRowsByPaths(ctx context.Context, store Store, rawPaths []string) (map[string]MetadataRow, error) {
	if store == nil {
		return map[string]MetadataRow{}, nil
	}
	pathsList := dedupeStrings(rawPaths)
	sort.Strings(pathsList)
	rows, err := store.DurableNoteMetadataRowsByPaths(ctx, pathsList)
	if err != nil {
		return nil, err
	}
	for path, row := range rows {
		if !i.projectionCurrentForRow(row) {
			delete(rows, path)
		}
	}
	return rows, nil
}

// SettledFatalPaths returns the notes whose current source the active provider
// could not parse. Nothing more will be published for them until they change,
// so a reader must not wait for their facts. A note that changed since the
// failure is not settled: read returns the source on disk to check that.
func (i Indexer) SettledFatalPaths(ctx context.Context, store Store, rawPaths []string, read func(path string) (string, error)) (map[string]bool, error) {
	runtime, err := i.runtime()
	if err != nil {
		return nil, err
	}
	rows, err := store.DurableNoteMetadataRowsByPaths(ctx, dedupeStrings(rawPaths))
	if err != nil {
		return nil, err
	}
	fatal := map[string]bool{}
	for path, row := range rows {
		if !settledFatalProjection(runtime, row) {
			continue
		}
		if content, err := read(path); err == nil && contentHash(content) == row.ContentHash {
			fatal[path] = true
		}
	}
	return fatal, nil
}

// UsableNoteFactsByPaths returns one atomic durable fact snapshot after
// removing rows whose format-provider projection is no longer current. The
// store must provide the atomic snapshot capability; separate reads would mix
// committed generations during concurrent ownership reconciliation.
func (i Indexer) UsableNoteFactsByPaths(ctx context.Context, store Store, rawPaths []string) (semdb.DurableNoteFacts, error) {
	if store == nil {
		return semdb.DurableNoteFacts{MetadataRows: map[string]MetadataRow{}}, nil
	}
	facts, err := store.DurableNoteFactsByPaths(ctx, dedupeStrings(rawPaths))
	if err != nil {
		return semdb.DurableNoteFacts{}, err
	}
	for path, row := range facts.MetadataRows {
		if !i.projectionCurrentForRow(row) {
			delete(facts.MetadataRows, path)
		}
	}
	if len(facts.MetadataRows) == 0 {
		facts.PropertyValues = nil
		facts.Tags = nil
		return facts, nil
	}
	properties := facts.PropertyValues[:0]
	for _, row := range facts.PropertyValues {
		if _, ok := facts.MetadataRows[row.NotePath]; ok {
			properties = append(properties, row)
		}
	}
	facts.PropertyValues = properties
	tags := facts.Tags[:0]
	for _, row := range facts.Tags {
		if _, ok := facts.MetadataRows[row.NotePath]; ok {
			tags = append(tags, row)
		}
	}
	facts.Tags = tags
	return facts, nil
}

// UsableNoteMetadataCount reports provider-current durable rows admitted by
// the caller's current ownership policy. It is used only to distinguish a
// cold store from a warm exact-note read model during startup.
func (i Indexer) UsableNoteMetadataCount(ctx context.Context, store Store, admitted func(string) bool) (int64, error) {
	if store == nil {
		return 0, nil
	}
	pathsList, err := store.AllNoteMetadataPaths(ctx)
	if err != nil {
		return 0, err
	}
	rows, err := i.UsableNoteMetadataRowsByPaths(ctx, store, pathsList)
	if err != nil {
		return 0, err
	}
	var count int64
	for path := range rows {
		if admitted == nil || admitted(path) {
			count++
		}
	}
	return count, nil
}
