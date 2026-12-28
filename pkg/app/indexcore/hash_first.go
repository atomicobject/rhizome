package indexcore

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/codeintel"
	"github.com/atomicobject/rhizome/pkg/app/noteownership"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/ontology"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/notediscovery"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

type fullDiscoveryStamps struct {
	parserConfigChanged bool
	stampParserConfig   bool
	scopeConfigChanged  bool
	stampScopeConfig    bool
	codeVersionUpgrade  bool
	stampCodeVersions   bool
}

func inspectFullDiscoveryStamps(ctx context.Context, request Request, store *sqlite.Store, hasPersistedCode bool) (fullDiscoveryStamps, error) {
	var stamps fullDiscoveryStamps
	if request.ParserConfigHash != "" {
		stored, present, err := store.GetMetadata(ctx, sqlite.MetaKeyParserConfigHash)
		if err != nil {
			return stamps, fmt.Errorf("read parser configuration hash: %w", err)
		}
		stamps.parserConfigChanged = (!present && hasPersistedCode) || (present && stored != request.ParserConfigHash)
		stamps.stampParserConfig = !present || stored != request.ParserConfigHash
	}
	if request.ScopeConfigHash != "" {
		stored, present, err := store.GetScopeConfigHash(ctx)
		if err != nil {
			return stamps, fmt.Errorf("read scope configuration hash: %w", err)
		}
		stamps.scopeConfigChanged = present && stored != request.ScopeConfigHash
		stamps.stampScopeConfig = !present || stored != request.ScopeConfigHash
	}
	idxVer, idxPresent, err := store.IndexerVersion(ctx)
	if err != nil {
		return stamps, fmt.Errorf("read code indexer version: %w", err)
	}
	revVer, revPresent, err := store.ReverseIndexVersion(ctx)
	if err != nil {
		return stamps, fmt.Errorf("read reverse index version: %w", err)
	}
	bfReady, bfPresent, err := store.ReverseIndexBackfillComplete(ctx)
	if err != nil {
		return stamps, fmt.Errorf("read reverse index backfill state: %w", err)
	}
	idxMismatch := (!idxPresent && hasPersistedCode) || (idxPresent && idxVer != anchors.IndexerVersion)
	revMismatch := (!revPresent && hasPersistedCode) || (revPresent && revVer != anchors.ReverseIndexVersion)
	bfMismatch := (!bfPresent && hasPersistedCode) || (bfPresent && !bfReady)
	stamps.codeVersionUpgrade = idxMismatch || revMismatch || bfMismatch
	stamps.stampCodeVersions = !idxPresent || idxVer != anchors.IndexerVersion ||
		!revPresent || revVer != anchors.ReverseIndexVersion ||
		!bfPresent || !bfReady
	return stamps, nil
}

func checkOntologyCurrent(
	ctx context.Context,
	vaultDef obsidian.VaultDefinition,
	store *sqlite.Store,
	formats noteformat.Runtime,
	noteState sqlite.NoteMetadataState,
) (current bool, providerChanged bool, res *ontology.SyncResult, err error) {
	state, err := store.GetOntologySchemaState(ctx)
	if err != nil {
		return false, false, nil, err
	}
	schema, schemaErr := ontoschema.LoadSchema(vaultDef.BasePath())
	if schemaErr != nil {
		if errors.Is(schemaErr, ontoschema.ErrNoOntologyFiles) {
			if state.Ready || state.LoadedAt != 0 || strings.TrimSpace(state.SchemaHash) != "" {
				return false, false, nil, nil
			}
			return true, false, &ontology.SyncResult{}, nil
		}
		return false, false, nil, nil
	}
	providerHash := ontology.OntologyProviderHash(formats)
	if !state.Ready ||
		strings.TrimSpace(state.SchemaHash) == "" ||
		state.SchemaHash != schema.Hash ||
		state.MaterializationVersion != ontology.OntologyMaterializationVersion ||
		state.NotesHash != noteState.NotesHash {
		return false, ontologyProviderHashChanged(ctx, store, providerHash), nil, nil
	}
	proof, err := store.GetOntologyReadiness(ctx, providerHash)
	if err != nil {
		return false, false, nil, err
	}
	if !proof.Ready {
		return false, ontologyProviderHashChanged(ctx, store, providerHash), nil, nil
	}
	var issues []ontology.ValidationIssue
	if strings.TrimSpace(state.ErrorJSON) != "" {
		_ = json.Unmarshal([]byte(state.ErrorJSON), &issues)
	}
	return true, false, &ontology.SyncResult{
		Schema:    schema,
		NotesHash: noteState.NotesHash,
		Issues:    issues,
	}, nil
}

// Outdated reports whether a complete Publish would redo unchanged files,
// because the schema, the settings or the indexer differ from what the index
// was made with. It asks what Publish asks, and only reads. The receiver comes
// from a full Discover with the same request and store.
//
// A code file that did not parse is left out: every run reads it again, so it
// is not work that another run would finish.
func (d Discovery) Outdated(ctx context.Context, request Request, store *sqlite.Store) (bool, error) {
	stamps, err := inspectFullDiscoveryStamps(ctx, request, store, d.hasPersistedCode)
	if err != nil {
		return false, err
	}
	if stamps.parserConfigChanged || stamps.scopeConfigChanged || stamps.codeVersionUpgrade || !d.baseline.Eligible() || d.baseline.State().LoadedAt <= 0 {
		return true, nil
	}
	// An eligible baseline already proves every other note stamp current.
	for _, c := range d.Snapshot.PresentNoteCandidates() {
		if row, ok := d.baseline.Row(c.Path.String()); ok && row.IndexerVersion != anchors.NoteIndexerVersion {
			return true, nil
		}
	}
	codeStates, err := store.FileStates(ctx)
	if err != nil {
		return false, err
	}
	for _, c := range d.Snapshot.CodeCandidates() {
		if state, ok := codeStates[c.Path.String()]; ok && (state.IndexerVersion != anchors.IndexerVersion || state.CallEdgesStale) {
			return true, nil
		}
	}
	runtime, err := request.NoteMetadata.FormatRuntime()
	if err != nil {
		return false, err
	}
	current, _, _, err := checkOntologyCurrent(ctx, request.VaultDefinition, store, runtime, d.baseline.State())
	if err != nil || current {
		return false, err
	}
	_, schemaErr := ontoschema.LoadSchema(request.VaultDefinition.BasePath())
	if schemaErr == nil || errors.Is(schemaErr, ontoschema.ErrNoOntologyFiles) {
		return true, nil
	}
	// A broken schema is never current. Once a run has recorded its error,
	// another run changes nothing.
	state, err := store.GetOntologySchemaState(ctx)
	if err != nil {
		return false, err
	}
	issues := ontology.ValidationIssuesFromJSON(state.ErrorJSON)
	recorded := !state.Ready && len(issues) == 1 && issues[0].Message == schemaErr.Error()
	return !recorded, nil
}

func ontologyProviderHashChanged(ctx context.Context, store *sqlite.Store, providerHash string) bool {
	var stored string
	err := store.DB().QueryRowContext(ctx, `SELECT COALESCE(provider_hash, '') FROM ontology_readiness WHERE id = 1`).Scan(&stored)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false
		}
		return true
	}
	return stored != "" && stored != providerHash
}

type hashFirstScan struct {
	changedPaths      []string
	directSavedPaths  []string
	sourceTouches     []sqlite.NoteSourceTouch
	unchangedCode     int
	unchangedMarkdown int
}

// detectChangedPaths hashes every present candidate not already marked affected
// and compares content hashes, format/provider/projection metadata, and indexer
// versions against persisted rows. It always reads and SHA-256 hashes every
// note candidate (never skipping by mtime alone, preserving invariant B09).
func detectChangedPaths(
	ctx context.Context,
	snapshot noteownership.Snapshot,
	baseline notemeta.PublishedBaseline,
	formats noteformat.Runtime,
	store *sqlite.Store,
	alreadyAffected map[string]struct{},
) (hashFirstScan, error) {
	var toCheck []noteownership.Candidate
	needCodeStates := false
	for _, c := range snapshot.Candidates() {
		if !c.Present {
			continue
		}
		if c.Owner != notediscovery.Note && c.Owner != notediscovery.Code {
			continue
		}
		if _, ok := alreadyAffected[c.Path.String()]; ok {
			continue
		}
		toCheck = append(toCheck, c)
		if c.Owner == notediscovery.Code {
			needCodeStates = true
		}
	}
	if len(toCheck) == 0 {
		return hashFirstScan{}, nil
	}
	var codeStates map[string]sqlite.FileHashState
	if needCodeStates {
		var err error
		codeStates, err = store.FileStates(ctx)
		if err != nil {
			return hashFirstScan{}, fmt.Errorf("load persisted code file states: %w", err)
		}
	}

	type checkOutcome struct {
		path          string
		changed       bool
		directSaved   bool
		touch         *sqlite.NoteSourceTouch
		unchangedCode bool
		unchangedMD   bool
	}
	outcomes := make([]checkOutcome, len(toCheck))
	workerCount := codeintel.ClampIndexWorkers(runtime.GOMAXPROCS(0))
	if workerCount > len(toCheck) {
		workerCount = len(toCheck)
	}
	jobs := make(chan int, len(toCheck))
	for idx := range toCheck {
		jobs <- idx
	}
	close(jobs)

	var wg sync.WaitGroup
	for w := 0; w < workerCount; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for idx := range jobs {
				if ctx.Err() != nil {
					return
				}
				c := toCheck[idx]
				path := c.Path.String()
				if c.Owner == notediscovery.Note {
					changed, directSaved, touch := checkNoteCandidateChanged(c, baseline, formats)
					outcomes[idx] = checkOutcome{
						path:        path,
						changed:     changed,
						directSaved: directSaved,
						touch:       touch,
						unchangedMD: !changed && c.Provider == noteownership.MarkdownFormatID,
					}
					continue
				}
				changed := checkCodeCandidateChanged(c, codeStates)
				outcomes[idx] = checkOutcome{
					path:          path,
					changed:       changed,
					unchangedCode: !changed,
				}
			}
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return hashFirstScan{}, err
	}

	var scan hashFirstScan
	for _, out := range outcomes {
		if out.changed {
			scan.changedPaths = append(scan.changedPaths, out.path)
			if out.directSaved {
				scan.directSavedPaths = append(scan.directSavedPaths, out.path)
			}
			continue
		}
		if out.touch != nil {
			scan.sourceTouches = append(scan.sourceTouches, *out.touch)
		}
		if out.unchangedCode {
			scan.unchangedCode++
		}
		if out.unchangedMD {
			scan.unchangedMarkdown++
		}
	}
	sort.Strings(scan.changedPaths)
	sort.Strings(scan.directSavedPaths)
	sort.Slice(scan.sourceTouches, func(i, j int) bool {
		return scan.sourceTouches[i].Path < scan.sourceTouches[j].Path
	})
	return scan, nil
}

func noteProjectionStatusCurrent(formats noteformat.Runtime, formatID noteformat.FormatID, status sqlite.NoteProjectionStatus) bool {
	if formats.CanProject(formatID) {
		return status == sqlite.NoteProjectionStatusCurrent || status == sqlite.NoteProjectionStatusFatal
	}
	return status == sqlite.NoteProjectionStatusStale
}

func checkNoteCandidateChanged(
	c noteownership.Candidate,
	baseline notemeta.PublishedBaseline,
	formats noteformat.Runtime,
) (changed bool, directSaved bool, touch *sqlite.NoteSourceTouch) {
	path := c.Path.String()
	row, ok := baseline.Row(path)
	if !ok {
		return true, false, nil
	}
	provider, ok := formats.ProviderForPath(c.Path)
	if !ok {
		return true, false, nil
	}
	desc := provider.Descriptor()
	if !strings.EqualFold(row.FormatID, string(desc.ID)) ||
		row.Projection.ProviderVersion != desc.ProviderVersion ||
		row.Projection.ProjectionVersion != desc.ProjectionVersion ||
		!noteProjectionStatusCurrent(formats, desc.ID, row.Projection.Status) {
		return true, false, nil
	}
	// B09: Always read and SHA-256 hash every note candidate; never skip on mtime/size alone.
	before, err := os.Stat(c.AbsPath.String())
	if err != nil || !before.Mode().IsRegular() {
		return true, false, nil
	}
	data, err := os.ReadFile(c.AbsPath.String())
	if err != nil {
		return true, false, nil
	}
	after, err := os.Stat(c.AbsPath.String())
	if err != nil || !after.Mode().IsRegular() ||
		before.Size() != after.Size() ||
		!before.ModTime().Equal(after.ModTime()) ||
		int64(len(data)) != after.Size() {
		return true, false, nil
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])
	if row.ContentHash != hash || row.Projection.SourceContentHash != hash {
		return true, false, nil
	}
	// Direct saves (e.g. validation projection) write notes + ontology rows
	// without running structural ingestion, leaving notes.indexer_version cleared.
	if row.IndexerVersion != anchors.NoteIndexerVersion {
		return true, true, nil
	}
	mtime := after.ModTime().Unix()
	size := after.Size()
	if row.Mtime != mtime || row.Size != size {
		return false, false, &sqlite.NoteSourceTouch{Path: path, Mtime: mtime, Size: size}
	}
	return false, false, nil
}

func checkCodeCandidateChanged(c noteownership.Candidate, states map[string]sqlite.FileHashState) bool {
	state, ok := states[c.Path.String()]
	if !ok || state.Hash == "" || state.IndexerVersion != anchors.IndexerVersion || !state.ParseStatus.TrustedForIndexing() || state.CallEdgesStale {
		return true
	}
	data, err := os.ReadFile(c.AbsPath.String())
	if err != nil {
		return true
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]) != state.Hash
}

func mergeSourceTouches(delta *notemeta.MetadataDelta, baseline notemeta.PublishedBaseline, extra []sqlite.NoteSourceTouch) *notemeta.MetadataDelta {
	if len(extra) == 0 {
		return delta
	}
	if delta == nil {
		return &notemeta.MetadataDelta{
			State:         baseline.State(),
			SourceTouches: extra,
		}
	}
	covered := make(map[string]struct{}, len(delta.Notes)+len(delta.DeletedPaths)+len(delta.SourceTouches))
	for _, row := range delta.Notes {
		covered[row.Path] = struct{}{}
	}
	for _, p := range delta.DeletedPaths {
		covered[p] = struct{}{}
	}
	for _, touch := range delta.SourceTouches {
		covered[touch.Path] = struct{}{}
	}
	for _, touch := range extra {
		if _, ok := covered[touch.Path]; !ok {
			delta.SourceTouches = append(delta.SourceTouches, touch)
		}
	}
	return delta
}
