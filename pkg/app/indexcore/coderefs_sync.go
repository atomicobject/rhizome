package indexcore

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/codeintel"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/paths"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/coderefs"
)

func codeRefConfigForRequest(cfg anchors.Config) *coderefs.Config {
	if !cfg.Enabled {
		return nil
	}
	return coderefs.NewConfig(true, cfg.CodeRefIncludes, cfg.CodeRefExcludes)
}

func projectableNotePaths(d Discovery, runtime noteformat.Runtime) []paths.NotePath {
	complete := d.CompleteNotePaths()
	result := make([]paths.NotePath, 0, len(complete))
	for _, notePath := range complete {
		provider, ok := runtime.ProviderForPath(paths.RelPath(notePath))
		if !ok || !runtime.CanProject(provider.Descriptor().ID) {
			continue
		}
		result = append(result, notePath)
	}
	return result
}

func postDeltaNoteAliases(ctx context.Context, store *sqlite.Store, baseline notemeta.PublishedBaseline, metadata *notemeta.MetadataDelta) (map[string][]string, error) {
	var base map[string][]string
	if baseline.Eligible() {
		base = baseline.Aliases()
	} else {
		var err error
		base, err = store.CurrentNoteAliases(ctx)
		if err != nil {
			return nil, fmt.Errorf("load stored note aliases: %w", err)
		}
	}
	if metadata == nil || (len(metadata.Notes) == 0 && len(metadata.DeletedPaths) == 0) {
		return base, nil
	}
	out := make(map[string][]string, len(base)+len(metadata.Notes))
	for notePath, vals := range base {
		out[notePath] = append([]string(nil), vals...)
	}
	for _, p := range metadata.DeletedPaths {
		delete(out, p)
	}
	for _, row := range metadata.Notes {
		delete(out, row.Path)
	}
	for _, pv := range metadata.PropertyValues {
		if pv.Source != sqlite.NotePropertySourceFrontmatter || pv.PropertyName != "aliases" {
			continue
		}
		if val := strings.TrimSpace(pv.ValueText); val != "" {
			out[pv.NotePath] = append(out[pv.NotePath], val)
		}
	}
	return out, nil
}

func buildBatchCodeService(
	ctx context.Context,
	vp paths.VaultPaths,
	request Request,
	d Discovery,
	runtime noteformat.Runtime,
	store *sqlite.Store,
	service *anchors.Service,
	metadata *notemeta.MetadataDelta,
) (*anchors.Service, error) {
	aliases, err := postDeltaNoteAliases(ctx, store, d.baseline, metadata)
	if err != nil {
		return nil, err
	}
	linker, err := codeintel.NewDocLinkerFromNotePathsAndAliases(projectableNotePaths(d, runtime), aliases)
	if err != nil {
		return nil, fmt.Errorf("build code-to-note linker: %w", err)
	}
	codeService, _ := codeintel.NewCodeAnchorService(codeintel.CodeAnchorServiceConfig{
		VaultPath:       vp.Root(),
		CodeCfg:         request.CodeConfig,
		Store:           store,
		Linker:          linker,
		TailIndex:       service.TailIndex(),
		IncludeIndexers: true,
	})
	return codeService, nil
}

type codeRefSyncInput struct {
	vp             paths.VaultPaths
	request        Request
	discovery      Discovery
	runtime        noteformat.Runtime
	store          *sqlite.Store
	writer         Writer
	metadata       *notemeta.MetadataDelta
	freshCodePaths []string
	retiredCode    []string
	deletedNotes   []string
	tickets        map[anchors.DerivedScope]anchors.DerivedWork
	forceRescan    bool
}

func syncCodeNoteRefsAfterMetadata(ctx context.Context, in codeRefSyncInput) error {
	var (
		postAliases       map[string][]string
		postAliasesLoaded bool
		linker            *codeintel.DocLinker
		submittedWrite    bool
	)
	loadAliases := func() (map[string][]string, error) {
		if postAliasesLoaded {
			return postAliases, nil
		}
		var err error
		postAliases, err = storePostCommitAliases(ctx, in.store, in.discovery.baseline)
		if err != nil {
			return nil, err
		}
		postAliasesLoaded = true
		return postAliases, nil
	}
	getLinker := func() (*codeintel.DocLinker, error) {
		if linker != nil {
			return linker, nil
		}
		aliases, err := loadAliases()
		if err != nil {
			return nil, err
		}
		linker, err = codeintel.NewDocLinkerFromNotePathsAndAliases(projectableNotePaths(in.discovery, in.runtime), aliases)
		if err != nil {
			return nil, fmt.Errorf("build post-commit code-to-note linker: %w", err)
		}
		return linker, nil
	}
	ensureGraphTicket := func() error {
		scope := anchors.DerivedScope{Kind: anchors.DerivedGraph}
		if _, exists := in.tickets[scope]; exists {
			return nil
		}
		work, err := in.writer.SubmitDerivedDirty(ctx, []anchors.DerivedScope{scope})
		if err != nil {
			return err
		}
		for _, w := range work {
			in.tickets[w.DerivedScope] = w
		}
		return nil
	}

	codeRefCfg := codeRefConfigForRequest(in.request.CodeConfig)
	freshlyScanned := make(map[string]struct{}, len(in.freshCodePaths))
	for _, p := range in.freshCodePaths {
		freshlyScanned[string(paths.NormalizeCode(p))] = struct{}{}
	}

	// 1. Non-anchor code.scan parity (code_ref_files).
	if codeRefCfg == nil {
		hasRows, err := in.store.HasCodeRefFiles(ctx)
		if err != nil {
			return fmt.Errorf("check code_ref_files: %w", err)
		}
		if hasRows {
			if err := ensureGraphTicket(); err != nil {
				return err
			}
			if err := in.writer.SubmitMaintenance(ctx, func(ctx context.Context) error {
				return in.store.ClearAllCodeRefFiles(ctx)
			}); err != nil {
				return fmt.Errorf("clear code_ref_files: %w", err)
			}
			submittedWrite = true
		}
	} else {
		scanned, wrote, err := syncNonAnchorCodeRefs(ctx, in.vp, in.request, in.discovery, in.store, in.writer, codeRefCfg, getLinker, ensureGraphTicket, in.forceRescan)
		if err != nil {
			return err
		}
		for _, p := range scanned {
			freshlyScanned[p] = struct{}{}
		}
		submittedWrite = submittedWrite || wrote
	}

	// 2. G2 note create / delete / alias re-resolution via code_link_inputs.
	var affectedKeys []string
	var fullRebuild bool
	metadataHasNoteChanges := in.metadata != nil && (len(in.metadata.Notes) > 0 || len(in.metadata.DeletedPaths) > 0 || len(in.metadata.AffectedLinkKeys) > 0 || in.metadata.FullLinkRebuild)
	if metadataHasNoteChanges || len(in.deletedNotes) > 0 || !in.discovery.baseline.Eligible() || in.discovery.Recovery {
		aliases, err := loadAliases()
		if err != nil {
			return err
		}
		postPaths := noteStrings(in.discovery.CompleteNotePaths())
		affectedKeys, fullRebuild = in.discovery.baseline.LinkTopologyChanges(postPaths, aliases)
		if in.discovery.Recovery {
			fullRebuild = true
		}
		if in.metadata != nil {
			if len(in.metadata.AffectedLinkKeys) > 0 {
				affectedKeys = mergePaths(affectedKeys, in.metadata.AffectedLinkKeys)
			}
			if in.metadata.FullLinkRebuild && !in.discovery.baseline.Eligible() {
				fullRebuild = true
			}
		}
	}

	if codeRefCfg != nil && (fullRebuild || len(affectedKeys) > 0 || len(in.discovery.codeDocLinkRescan) > 0) {
		var candidates []string
		var err error
		if fullRebuild {
			candidates, err = in.store.AllCodeLinkInputSources(ctx)
		} else if len(affectedKeys) > 0 {
			candidates, err = in.store.CodeLinkInputSources(ctx, affectedKeys)
		}
		if err != nil {
			return fmt.Errorf("query code_link_inputs sources: %w", err)
		}
		if len(in.discovery.codeDocLinkRescan) > 0 {
			candidates = mergePaths(candidates, sortedSet(in.discovery.codeDocLinkRescan))
		}
		excluded := buildExcludedCodeRescanSet(in.discovery, freshlyScanned, in.retiredCode)
		toRescan := make([]string, 0, len(candidates))
		for _, srcPath := range candidates {
			norm := string(paths.NormalizeCode(srcPath))
			if norm == "" {
				continue
			}
			if _, skip := excluded[norm]; skip {
				continue
			}
			toRescan = append(toRescan, norm)
		}
		if len(toRescan) > 0 {
			postLinker, err := getLinker()
			if err != nil {
				return err
			}
			batches := make([]anchors.DocLinksBatch, 0, len(toRescan))
			for _, srcPath := range toRescan {
				content, err := os.ReadFile(filepath.Join(in.vp.Root(), filepath.FromSlash(srcPath)))
				if err != nil {
					continue
				}
				links, inputs := postLinker.LinksAndInputsForCode(srcPath, content, anchors.FileContext{})
				batches = append(batches, anchors.DocLinksBatch{
					SrcPath:   srcPath,
					Links:     links,
					InputKeys: inputs,
				})
			}
			if len(batches) > 0 {
				if err := ensureGraphTicket(); err != nil {
					return err
				}
				if err := in.writer.SubmitMaintenance(ctx, func(ctx context.Context) error {
					return in.store.ReplaceDocLinksForPathsBatch(ctx, batches)
				}); err != nil {
					return fmt.Errorf("re-resolve code-to-note links: %w", err)
				}
				submittedWrite = true
			}
		}
	}

	// 3. Defensive cleanup of deleted note targets (covers legacy rows without code_link_inputs).
	if len(in.deletedNotes) > 0 {
		if err := ensureGraphTicket(); err != nil {
			return err
		}
		deleted := append([]string(nil), in.deletedNotes...)
		if err := in.writer.SubmitMaintenance(ctx, func(ctx context.Context) error {
			return in.store.DeleteCodeDocLinksByNotePaths(ctx, deleted)
		}); err != nil {
			return fmt.Errorf("delete stale code-to-note links for deleted notes: %w", err)
		}
		submittedWrite = true
	}

	if submittedWrite {
		if err := in.writer.FlushAndWait(ctx); err != nil {
			return err
		}
	}
	return nil
}

func buildExcludedCodeRescanSet(d Discovery, freshlyScanned map[string]struct{}, retiredCode []string) map[string]struct{} {
	excluded := make(map[string]struct{}, len(freshlyScanned)+len(retiredCode)+len(d.CompleteNotePaths()))
	for p := range freshlyScanned {
		excluded[p] = struct{}{}
	}
	for _, p := range retiredCode {
		excluded[string(paths.NormalizeCode(p))] = struct{}{}
	}
	for _, p := range d.CompleteNotePaths() {
		excluded[p.String()] = struct{}{}
	}
	return excluded
}

func storePostCommitAliases(ctx context.Context, store *sqlite.Store, baseline notemeta.PublishedBaseline) (map[string][]string, error) {
	aliases, err := store.CurrentNoteAliases(ctx)
	if err != nil {
		return nil, fmt.Errorf("load post-commit note aliases: %w", err)
	}
	if len(aliases) == 0 && baseline.Eligible() {
		state, stateErr := store.GetNoteMetadataState(ctx)
		if stateErr == nil && (!state.Ready || state.LoadedAt == 0) {
			return baseline.Aliases(), nil
		}
	}
	return aliases, nil
}

// mergeObservedPaths adds directly transitioned paths and affected note sources
// to d.affected while routing affected code sources (whose only retired evidence
// is doc_links) to d.codeDocLinkRescan so they refresh doc_links without a full
// symbol reparse.
func (d *Discovery) mergeObservedPaths(transitioned, affectedSources []string) bool {
	expanded := false
	for _, p := range transitioned {
		if _, ok := d.affected[p]; !ok {
			d.affected[p] = struct{}{}
			expanded = true
		}
	}
	if len(affectedSources) == 0 {
		return expanded
	}
	noteSet := make(map[string]struct{}, len(d.persistedNotes))
	for _, p := range d.persistedNotes {
		noteSet[p.String()] = struct{}{}
	}
	for _, p := range d.CompleteNotePaths() {
		noteSet[p.String()] = struct{}{}
	}
	for _, p := range affectedSources {
		if _, ok := d.affected[p]; ok {
			continue
		}
		if _, isNote := noteSet[p]; isNote {
			d.affected[p] = struct{}{}
			expanded = true
			continue
		}
		if d.codeDocLinkRescan == nil {
			d.codeDocLinkRescan = map[string]struct{}{}
		}
		d.codeDocLinkRescan[p] = struct{}{}
	}
	return expanded
}
