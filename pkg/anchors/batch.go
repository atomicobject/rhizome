package codeanchor

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/pkg/indexingperf"
	"github.com/atomicobject/rhizome/pkg/paths"
)

// CodeIndexWork captures parsed code + intel data for a single file.
//
// Work objects are designed to cross goroutine boundaries and be persisted by a
// single writer lane. Path, Summary.FilePath, intel rows, doc links, rationale,
// and reverse-index rows must all describe the same normalized vault-relative
// file; otherwise later search/file_context joins will silently miss each other.
type CodeIndexWork struct {
	Lang                  Lang
	Path                  string
	Summary               FileSummary
	IntelAnchors          []IntelAnchor
	IntelEdges            []IntelEdge
	IntelFTSRows          []IntelFTSRow
	SymbolRefs            []SymbolRefRow
	ImportRefs            []ImportRefRow
	ModuleDefs            []ModuleDefRow
	ExternalEvidence      ExternalEvidenceBatch
	ExternalEvidenceReady bool
	RefFootprint          DurableRefFootprint
	ScopeReady            ScopeReadyFootprint
	DocLinks              []DocLink
	DocLinkInputs         []string
	ReplaceDocLinks       bool // Certifies linker output, including an empty result.
	Rationale             []Rationale
	ReplaceIndex          bool
	HasRefSignals         bool
	DefDeltas             DefDeltas
}

// IntelCodeFileReplace batches intel data for a single code file.
type IntelCodeFileReplace struct {
	Path    string
	Anchors []IntelAnchor
	Edges   []IntelEdge
	FTSRows []IntelFTSRow
}

// BuildCodeIndexWork parses a code file and returns the data needed for batched writes.
// Returns (nil, nil) when the file hash is unchanged.
//
// The function intentionally builds durable rows without committing them. That
// lets callers overlap parsing, semantic preparation, and SQLite writes while
// preserving one writer lane. In batch mode it skips resolver-backed intel edges;
// reverse-index and call-edge rebuilds consume SymbolRefs/ImportRefs/ModuleDefs
// after the batch is durable, which avoids N per-file store lookups during ingest.
func (s *Service) BuildCodeIndexWork(ctx context.Context, lang Lang, path string, content []byte) (*CodeIndexWork, error) {
	ref, err := s.codePathRef(path)
	if err != nil {
		return nil, err
	}
	work, err := s.buildCodeIndexWork(ctx, lang, ref, content, true)
	if work != nil && s.tailIdx != nil {
		// Queued parsers share path hints before the writer receives this work.
		s.tailIdx.Add(work.Path)
	}
	return work, err
}

func (s *Service) buildCodeIndexWork(ctx context.Context, lang Lang, ref paths.CodePathRef, content []byte, collectDefDeltas bool) (*CodeIndexWork, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
	}

	relPath := ref.Rel.String()
	idx := s.indexers[lang]
	if idx == nil {
		return nil, fmt.Errorf("%w: %s", ErrUnsupportedLanguage, lang)
	}
	newHash := hashBytes(content)
	batchIndexing := isBatchIndexing(ctx)
	if !isForceReindex(ctx) {
		hashCheckStarted := time.Now()
		if prevHash, prevVersion, prevStatus, ok, _ := s.store.FileHash(ctx, relPath); ok && prevHash == newHash && prevVersion == IndexerVersion && prevStatus.TrustedForIndexing() {
			indexingperf.ObserveLatency(ctx, indexingperf.CodeindexHashcheck, time.Since(hashCheckStarted))
			return nil, nil
		}
		indexingperf.ObserveLatency(ctx, indexingperf.CodeindexHashcheck, time.Since(hashCheckStarted))
	}

	parseStarted := time.Now()
	summary, err := s.indexFileWithTimeout(ctx, idx, content, ref)
	indexingperf.ObserveLatency(ctx, indexingperf.CodeindexParse, time.Since(parseStarted))
	if err != nil {
		return nil, err
	}
	normalizeStarted := time.Now()
	normalizeSummaryPaths(&summary, relPath)
	if summary.Lang == "" {
		summary.Lang = lang
	}
	if summary.ParseStatus == "" {
		summary.ParseStatus = ParseOK
	}
	summary.Hash = newHash
	indexingperf.ObserveLatency(ctx, indexingperf.CodeindexNormalize, time.Since(normalizeStarted))

	// Parse failures/timeouts may still carry file metadata, but they are not
	// trusted enough to destructively replace existing symbol/scope rows.
	replaceSummary := summary.ParseStatus.TrustedForIndexing() || len(summary.Symbols) > 0 || len(summary.Supers) > 0 || len(summary.Annotations) > 0
	hasRefSignals := hasAnyCodeRefSignals(summary)
	intelPath := string(paths.NormalizeCode(relPath))
	intelStarted := time.Now()
	anchors, edges, ftsRows := extractIntelCodeFromSummary(intelPath, lang, summary)
	if !batchIndexing {
		// Non-batch/live indexing can afford resolver reads because it needs fresh
		// per-file context immediately. Full batch indexing defers these edges to
		// rebuild passes so worker throughput is not bounded by SQLite lookups.
		edges = append(edges, s.buildIntelCallEdges(ctx, lang, intelPath, summary, anchors)...)
		edges = append(edges, s.buildIntelImportEdges(ctx, lang, intelPath, summary, anchors)...)
		edges = append(edges, s.buildIntelTypeRefEdges(ctx, lang, intelPath, summary, anchors)...)
		edges = append(edges, s.buildIntelMemberRefEdges(ctx, lang, intelPath, summary, anchors)...)
	}

	rationaleStarted := time.Now()
	rationale := ExtractRationale(content, intelPath, lang, summary.Symbols)
	indexingperf.ObserveLatency(ctx, indexingperf.CodeindexRationale, time.Since(rationaleStarted))

	var docLinks []DocLink
	var docLinkInputs []string
	if s.linker != nil && !s.isCodeRefExcluded(relPath) {
		docLinksStarted := time.Now()
		if inputsLinker, ok := s.linker.(CodeDocLinkInputsLinker); ok {
			docLinks, docLinkInputs = inputsLinker.LinksAndInputsForCode(relPath, content, FileContext{})
		} else {
			docLinks = s.linker.LinksForCode(relPath, content, FileContext{})
		}
		indexingperf.ObserveLatency(ctx, indexingperf.CodeindexDoclinks, time.Since(docLinksStarted))
	}
	indexingperf.ObserveLatency(ctx, indexingperf.CodeindexIntel, time.Since(intelStarted))

	var symbolRefs []SymbolRefRow
	var importRefs []ImportRefRow
	var moduleDefs []ModuleDefRow
	refFootprint := DurableRefFootprint{Path: relPath}
	scopeReady := ScopeReadyFootprint{Path: relPath}
	if summary.ParseStatus.TrustedForIndexing() {
		// Rebuild paths consume these rows directly, so recovered parses need the
		// same reverse-index materialization as clean parses.
		refsStarted := time.Now()
		symbolRefs = BuildSymbolRefRows(relPath, summary)
		importRefs = BuildImportRefRows(relPath, summary, s.vault)
		moduleDefs = BuildModuleDefRows(relPath, summary, idx)
		refFootprint = BuildDurableRefFootprint(relPath, symbolRefs, importRefs)
		scopeReady = BuildScopeReadyFootprint(relPath, summary)
		indexingperf.ObserveLatency(ctx, indexingperf.CodeindexRefs, time.Since(refsStarted))
	}

	defDeltas := DefDeltas{}
	if replaceSummary && collectDefDeltas {
		deltasStarted := time.Now()
		// Def deltas are intentionally computed from normalized refs, not raw FQN
		// strings, so module/symbol rebuild fallback can stay language-neutral.
		oldSymbolRefs := SymbolRefsFromFQNs(s.symbolFQNsForPath(ctx, relPath), summary.Lang)
		newSymbolRefs := SymbolRefsFromSymbols(summary.Symbols)
		addedSyms, removedSyms := DiffSymbolRefs(oldSymbolRefs, newSymbolRefs)
		defDeltas.AddedSymbols = addedSyms
		defDeltas.RemovedSymbols = removedSyms

		if summary.ParseStatus.TrustedForIndexing() {
			oldModules := s.moduleDefsForPath(ctx, relPath)
			newModules := ModulesFromDefs(moduleDefs)
			addedMods, removedMods := DiffModules(oldModules, newModules)
			defDeltas.AddedModules = addedMods
			defDeltas.RemovedModules = removedMods
		}
		indexingperf.ObserveLatency(ctx, indexingperf.CodeindexDefdeltas, time.Since(deltasStarted))
	}

	return &CodeIndexWork{
		Lang:                  lang,
		Path:                  relPath,
		Summary:               summary,
		IntelAnchors:          anchors,
		IntelEdges:            edges,
		IntelFTSRows:          ftsRows,
		SymbolRefs:            symbolRefs,
		ImportRefs:            importRefs,
		ModuleDefs:            moduleDefs,
		ExternalEvidence:      summary.ExternalEvidence,
		ExternalEvidenceReady: summary.ExternalEvidenceReady,
		RefFootprint:          refFootprint,
		ScopeReady:            scopeReady,
		DocLinks:              docLinks,
		DocLinkInputs:         docLinkInputs,
		ReplaceDocLinks:       s.linker != nil,
		Rationale:             rationale,
		ReplaceIndex:          replaceSummary,
		HasRefSignals:         hasRefSignals,
		DefDeltas:             defDeltas,
	}, nil
}

func (s *Service) symbolFQNsForPath(ctx context.Context, relPath string) []string {
	if s == nil || s.store == nil || strings.TrimSpace(relPath) == "" {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	fqns, err := s.store.SymbolsByFile(ctx, relPath)
	if err != nil {
		return nil
	}
	return fqns
}

func (s *Service) moduleDefsForPath(ctx context.Context, relPath string) []string {
	if s == nil || s.store == nil || strings.TrimSpace(relPath) == "" {
		return nil
	}
	refStore, ok := s.store.(intelRefStore)
	if !ok {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	defsByPath, err := refStore.ModuleDefsByPaths(ctx, []string{relPath})
	if err != nil {
		return nil
	}
	return ModulesFromDefs(defsByPath[relPath])
}

// ApplyCodeIndexBatch persists prepared code for live calls and batch writer lanes.
//
// This is the write boundary for code ingest. Preserve the batch-store fast path
// as the owner of summary/meta/ref/intel/rationale durability; pre-writing those
// tables outside it reintroduces duplicate writes to the hottest SQLite tables.
func (s *Service) ApplyCodeIndexBatch(ctx context.Context, works []CodeIndexWork) error {
	if s == nil || s.store == nil || len(works) == 0 {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	applyStarted := time.Now()
	defer func() {
		indexingperf.ObserveLatency(ctx, indexingperf.CodepersistApply, time.Since(applyStarted))
	}()
	// Readers can cache old rows during publication, including partial failures.
	defer func() {
		for _, work := range works {
			s.invalidateFile(work.Path)
		}
	}()
	batchIndexing := isBatchIndexing(ctx)
	batchStore, hasBatchStore := s.store.(codeIndexPersistenceBatchStore)

	// Collect summaries and non-destructive parse metadata for publication.
	summaries := make([]FileSummary, 0, len(works))
	metas := make([]FileMeta, 0, len(works))
	stalePaths := make([]string, 0, len(works))
	for _, work := range works {
		if work.ReplaceIndex {
			summaries = append(summaries, work.Summary)
		} else {
			metas = append(metas, FileMeta{
				Path:        work.Path,
				Lang:        work.Summary.Lang,
				Hash:        work.Summary.Hash,
				ParseStatus: work.Summary.ParseStatus,
			})
		}
		if batchIndexing && hasAnyCodeRefSignals(work.Summary) {
			stalePaths = append(stalePaths, work.Path)
		}
	}
	if batchIndexing && len(stalePaths) > 0 {
		if marker, ok := s.store.(callEdgeStaleMarker); ok {
			_ = marker.MarkCallEdgesStale(ctx, stalePaths)
		}
	}

	// Process auxiliary data (tail index, doc links, intel).
	intelReps := make([]IntelCodeFileReplace, 0, len(works))
	var docLinkBatches []DocLinksBatch
	rationaleBatches := make([]RationaleBatch, 0, len(works))
	refStore, hasRefStore := s.store.(intelRefStore)
	symbolRefBatches := make(map[string][]SymbolRefRow)
	importRefBatches := make(map[string][]ImportRefRow)
	moduleDefBatches := make(map[string][]ModuleDefRow)
	externalEvidenceBatches := make(map[string]ExternalEvidenceBatch)
	for _, work := range works {
		if s.tailIdx != nil {
			s.tailIdx.Add(work.Path)
		}
		if work.ReplaceDocLinks {
			docLinkBatches = append(docLinkBatches, DocLinksBatch{
				SrcPath:   work.Path,
				Links:     work.DocLinks,
				InputKeys: work.DocLinkInputs,
			})
		}
		intelPath := string(paths.NormalizeCode(work.Path))
		rationaleBatches = append(rationaleBatches, RationaleBatch{
			Path:       intelPath,
			Rationales: append([]Rationale(nil), work.Rationale...),
		})

		// Parse failures may refresh metadata/rationale, but must not wipe existing
		// anchors, refs, or external evidence. Successful import-only files still
		// replace refs/evidence even when they have no intel anchor rows.
		if !work.ReplaceIndex {
			s.updateIntelCallEdgesOnly(ctx, work.Lang, work.Path, work.Summary)
			continue
		}
		// Successful empty/import-only parses are authoritative replacements too:
		// the empty row set clears stale ambient anchors, edges, and FTS rows while
		// external import evidence persists through its dedicated family.
		intelReps = append(intelReps, IntelCodeFileReplace{
			Path:    intelPath,
			Anchors: work.IntelAnchors,
			Edges:   work.IntelEdges,
			FTSRows: work.IntelFTSRows,
		})
		if work.Summary.ParseStatus.TrustedForIndexing() {
			if hasRefStore {
				symbolRefBatches[work.Path] = append([]SymbolRefRow(nil), work.SymbolRefs...)
				importRefBatches[work.Path] = append([]ImportRefRow(nil), work.ImportRefs...)
				moduleDefBatches[work.Path] = append([]ModuleDefRow(nil), work.ModuleDefs...)
			}
			if work.ExternalEvidenceReady {
				externalEvidenceBatches[work.Path] = cloneExternalEvidenceBatch(work.ExternalEvidence)
			}
		}
	}

	// Batch doc links into a single transaction.
	if len(docLinkBatches) > 0 {
		docLinksStarted := time.Now()
		if batch, ok := s.store.(docLinksBatchStore); ok {
			if err := batch.ReplaceDocLinksForPathsBatch(ctx, docLinkBatches); err != nil {
				return err
			}
		} else if withInputs, ok := s.store.(docLinksWithInputsStore); ok {
			for _, b := range docLinkBatches {
				if err := withInputs.ReplaceDocLinksWithInputsForPath(ctx, b.SrcPath, b.Links, b.InputKeys); err != nil {
					return err
				}
			}
		} else {
			for _, b := range docLinkBatches {
				if err := s.store.ReplaceDocLinksForPath(ctx, b.SrcPath, b.Links); err != nil {
					return err
				}
			}
		}
		indexingperf.ObserveLatency(ctx, indexingperf.CodepersistDoclinks, time.Since(docLinksStarted))
	}

	if hasBatchStore {
		sqliteBatchStarted := time.Now()
		if err := batchStore.ApplyCodePersistenceBatch(ctx, CodePersistenceBatch{
			Summaries:               summaries,
			Metas:                   metas,
			SymbolRefBatches:        symbolRefBatches,
			ImportRefBatches:        importRefBatches,
			ModuleDefBatches:        moduleDefBatches,
			ExternalEvidenceBatches: externalEvidenceBatches,
			IntelReps:               intelReps,
			RationaleBatches:        rationaleBatches,
		}); err != nil {
			return err
		}
		indexingperf.ObserveLatency(ctx, indexingperf.CodepersistSqliteBatch, time.Since(sqliteBatchStarted))
		return nil
	}

	if hasRefStore {
		refsStarted := time.Now()
		var refErr error
		if err := refStore.ReplaceIntelSymbolRefsForPathsBatch(ctx, symbolRefBatches); err != nil {
			refErr = errors.Join(refErr, fmt.Errorf("symbol refs: %w", err))
		}
		if err := refStore.ReplaceIntelImportRefsForPathsBatch(ctx, importRefBatches); err != nil {
			refErr = errors.Join(refErr, fmt.Errorf("import refs: %w", err))
		}
		if err := refStore.ReplaceIntelModuleDefsForPathsBatch(ctx, moduleDefBatches); err != nil {
			refErr = errors.Join(refErr, fmt.Errorf("module defs: %w", err))
		}
		indexingperf.ObserveLatency(ctx, indexingperf.CodepersistRefs, time.Since(refsStarted))
		if refErr != nil {
			return fmt.Errorf("reverse-index write failed: %w", refErr)
		}
	}
	if externalStore, ok := s.store.(externalEvidenceBatchStore); ok && len(externalEvidenceBatches) > 0 {
		started := time.Now()
		if err := externalStore.ReplaceExternalEvidenceForPathsBatch(ctx, externalEvidenceBatches); err != nil {
			return err
		}
		indexingperf.ObserveLatency(ctx, indexingperf.CodepersistExternalEvidence, time.Since(started))
	}

	if len(intelReps) > 0 {
		intelStarted := time.Now()
		if batch, ok := s.store.(intelCodeBatchStore); ok {
			if err := batch.ReplaceIntelCodeFilesBatch(ctx, intelReps); err != nil {
				return err
			}
		} else if intel, ok := s.store.(intelStore); ok {
			for _, rep := range intelReps {
				if err := intel.ReplaceIntelCodeFile(ctx, rep.Path, rep.Anchors, rep.Edges, rep.FTSRows); err != nil {
					return err
				}
			}
		}
		indexingperf.ObserveLatency(ctx, indexingperf.CodepersistIntel, time.Since(intelStarted))
	}

	// Persist rationale for files that were (re)indexed.
	if rStore, ok := s.store.(rationaleStore); ok {
		rationaleStarted := time.Now()
		for _, batch := range rationaleBatches {
			if err := rStore.ReplaceRationaleForPath(ctx, batch.Path, batch.Rationales); err != nil {
				return err
			}
		}
		indexingperf.ObserveLatency(ctx, indexingperf.CodepersistRationale, time.Since(rationaleStarted))
	}

	// Generic stores cannot roll back partial writes. Publish freshness only
	// after every supported artifact family succeeds so failures remain retryable.
	summaryStarted := time.Now()
	if batch, ok := s.store.(fileSummaryBatchStore); ok {
		if err := batch.ReplaceFileSummariesBatch(ctx, summaries); err != nil {
			return err
		}
	} else {
		for _, summary := range summaries {
			if err := s.store.ReplaceFileSummary(ctx, summary); err != nil {
				return err
			}
		}
	}
	for _, meta := range metas {
		if err := s.store.UpsertFileMeta(ctx, meta); err != nil {
			return err
		}
	}
	indexingperf.ObserveLatency(ctx, indexingperf.CodepersistSummaryMeta, time.Since(summaryStarted))

	return nil
}
