package indexcore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"time"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/codeintel"
	"github.com/atomicobject/rhizome/pkg/paths"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/coderefs"
	"github.com/atomicobject/rhizome/pkg/vault/notediscovery"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

// syncNonAnchorCodeRefsNoop reconciles non-anchor code_ref_files and drains
// durable code_link_rescan debt on the hash-first noop fast path. Pure note
// vaults (coderefs disabled + empty tables) and unchanged code vaults with
// empty code_link_rescan perform zero file reads and zero writes.
func syncNonAnchorCodeRefsNoop(
	ctx context.Context,
	request Request,
	d Discovery,
	store *sqlite.Store,
	writer Writer,
) ([]anchors.DerivedWork, error) {
	codeRefCfg := codeRefConfigForRequest(request.CodeConfig)
	if codeRefCfg == nil {
		hasRows, err := store.HasCodeRefFiles(ctx)
		if err != nil {
			return nil, err
		}
		pendingRescans, err := store.PendingCodeLinkRescans(ctx)
		if err != nil {
			return nil, fmt.Errorf("load pending code_link_rescan: %w", err)
		}
		if !hasRows && len(pendingRescans) == 0 {
			return nil, nil
		}
		var work []anchors.DerivedWork
		if hasRows {
			work, err = writer.SubmitDerivedDirty(ctx, []anchors.DerivedScope{{Kind: anchors.DerivedGraph}})
			if err != nil {
				return nil, err
			}
		}
		if err := writer.SubmitMaintenance(ctx, func(ctx context.Context) error {
			if hasRows {
				if err := store.ClearAllCodeRefFiles(ctx); err != nil {
					return err
				}
			}
			if len(pendingRescans) > 0 {
				return store.ClearCodeLinkRescans(ctx, pendingRescans)
			}
			return nil
		}); err != nil {
			return nil, err
		}
		if err := writer.FlushAndWait(ctx); err != nil {
			return nil, err
		}
		if len(work) > 0 {
			if err := writer.SubmitActivateDerived(ctx, work); err != nil {
				return nil, err
			}
		}
		return work, nil
	}

	vp, err := paths.NewVaultPaths(request.VaultDefinition.BasePath())
	if err != nil {
		return nil, err
	}
	runtime, err := request.NoteMetadata.FormatRuntime()
	if err != nil {
		return nil, err
	}
	var (
		linker       *codeintel.DocLinker
		graphTickets []anchors.DerivedWork
	)
	getLinker := func() (*codeintel.DocLinker, error) {
		if linker != nil {
			return linker, nil
		}
		aliases, err := storePostCommitAliases(ctx, store, d.baseline)
		if err != nil {
			return nil, err
		}
		built, err := codeintel.NewDocLinkerFromNotePathsAndAliases(projectableNotePaths(d, runtime), aliases)
		if err != nil {
			return nil, err
		}
		if len(request.CodeConfig.CodeRefExcludes) > 0 {
			built = built.WithExcludes(request.CodeConfig.CodeRefExcludes)
		}
		linker = built
		return linker, nil
	}
	ensureGraphTicket := func() error {
		if len(graphTickets) > 0 {
			return nil
		}
		var err error
		graphTickets, err = writer.SubmitDerivedDirty(ctx, []anchors.DerivedScope{{Kind: anchors.DerivedGraph}})
		return err
	}

	scanned, retiredNonAnchor, wroteNonAnchor, err := syncNonAnchorCodeRefs(ctx, vp, request, d, store, writer, codeRefCfg, getLinker, ensureGraphTicket, false)
	if err != nil {
		return nil, err
	}
	if wroteNonAnchor {
		if err := writer.FlushAndWait(ctx); err != nil {
			return nil, err
		}
	}
	freshlyScanned := make(map[string]struct{}, len(scanned))
	for _, p := range scanned {
		freshlyScanned[p] = struct{}{}
	}
	wroteRescan, err := drainCodeLinkRescans(ctx, vp, d, store, writer, getLinker, ensureGraphTicket, freshlyScanned, nil, retiredNonAnchor, false)
	if err != nil {
		return nil, err
	}
	if wroteRescan {
		if err := writer.FlushAndWait(ctx); err != nil {
			return nil, err
		}
	}
	if !wroteNonAnchor && !wroteRescan {
		return nil, nil
	}
	if len(graphTickets) > 0 {
		if err := writer.SubmitActivateDerived(ctx, graphTickets); err != nil {
			return nil, err
		}
	}
	return graphTickets, nil
}

func syncNonAnchorCodeRefs(
	ctx context.Context,
	vp paths.VaultPaths,
	request Request,
	d Discovery,
	store *sqlite.Store,
	writer Writer,
	codeRefCfg *coderefs.Config,
	getLinker func() (*codeintel.DocLinker, error),
	ensureGraphTicket func() error,
	forceRescan bool,
) (scannedPaths []string, retiredPaths []string, wrote bool, err error) {
	noteOwned, anchorOwned := buildOwnedPathSets(d)
	matcher := obsidian.LoadVaultIgnoreMatcher(vp.Root(), request.VaultDefinition.Excludes)

	var (
		existing   map[string]sqlite.CodeRefFileRow
		candidates []string
	)
	if d.FullDiscovery {
		existing, err = store.LoadCodeRefFiles(ctx)
		if err != nil {
			return nil, nil, false, fmt.Errorf("load code_ref_files: %w", err)
		}
	} else {
		candidates = normalizedSortedAffectedPaths(d.affected)
		if len(candidates) == 0 {
			return nil, nil, false, nil
		}
		existing, err = store.CodeRefFilesByPaths(ctx, candidates)
		if err != nil {
			return nil, nil, false, fmt.Errorf("load scoped code_ref_files: %w", err)
		}
	}

	reader, err := openVaultCodeReader(vp.Root())
	if err != nil {
		return nil, nil, false, err
	}
	defer reader.Close()

	var (
		docLinkBatches []anchors.DocLinksBatch
		upserts        []sqlite.CodeRefFileRow
		deleteMetaOnly []string
		deleteFull     []string
		now            = time.Now().Unix()
	)

	inspectFile := func(relPath string) error {
		info, _, statErr := reader.stat(relPath)
		if statErr != nil {
			if isCodeFileMissingOrExcluded(statErr) {
				if _, existed := existing[relPath]; existed {
					deleteFull = append(deleteFull, relPath)
				}
				return nil
			}
			return fmt.Errorf("stat non-anchor code ref file %s: %w", relPath, statErr)
		}
		mtime := info.ModTime().UnixNano()
		size := info.Size()
		prev, hasPrev := existing[relPath]
		// Full discovery skips unchanged settled files with a racy-clean guard.
		// Scoped batches always read and SHA-256 hash explicitly dirty paths.
		if d.FullDiscovery && !forceRescan && hasPrev &&
			prev.Mtime == mtime && prev.Size == size &&
			prev.IndexerVersion == anchors.IndexerVersion &&
			prev.UpdatedAt > 0 && info.ModTime().Unix() < prev.UpdatedAt {
			return nil
		}
		content, readErr := reader.read(relPath)
		if readErr != nil {
			if isCodeFileMissingOrExcluded(readErr) {
				if hasPrev {
					deleteFull = append(deleteFull, relPath)
				}
				return nil
			}
			return fmt.Errorf("read non-anchor code ref file %s: %w", relPath, readErr)
		}
		sum := sha256.Sum256(content)
		contentHash := hex.EncodeToString(sum[:])
		if !forceRescan && hasPrev && prev.ContentHash == contentHash && prev.IndexerVersion == anchors.IndexerVersion {
			if prev.Mtime != mtime || prev.Size != size || (prev.UpdatedAt <= info.ModTime().Unix() && info.ModTime().Unix() < now) {
				upserts = append(upserts, sqlite.CodeRefFileRow{
					Path:           relPath,
					Mtime:          mtime,
					Size:           size,
					ContentHash:    contentHash,
					IndexerVersion: anchors.IndexerVersion,
					UpdatedAt:      now,
				})
			}
			return nil
		}
		linker, lErr := getLinker()
		if lErr != nil {
			return lErr
		}
		links, inputs := linker.LinksAndInputsForCode(relPath, content, anchors.FileContext{})
		docLinkBatches = append(docLinkBatches, anchors.DocLinksBatch{
			SrcPath:   relPath,
			Links:     links,
			InputKeys: inputs,
		})
		upserts = append(upserts, sqlite.CodeRefFileRow{
			Path:           relPath,
			Mtime:          mtime,
			Size:           size,
			ContentHash:    contentHash,
			IndexerVersion: anchors.IndexerVersion,
			UpdatedAt:      now,
		})
		scannedPaths = append(scannedPaths, relPath)
		return nil
	}

	if d.FullDiscovery {
		discovered, discErr := coderefs.DiscoverFiles(vp.Root(), codeRefCfg, matcher)
		if discErr != nil {
			return nil, nil, false, fmt.Errorf("discover non-anchor code ref files: %w", discErr)
		}
		liveNonAnchor := make(map[string]struct{}, len(discovered))
		for _, p := range discovered {
			if _, isNote := noteOwned[p]; isNote {
				continue
			}
			if _, isAnchor := anchorOwned[p]; isAnchor {
				continue
			}
			liveNonAnchor[p] = struct{}{}
			if err := inspectFile(p); err != nil {
				return nil, nil, false, err
			}
		}
		for p := range existing {
			if _, keep := liveNonAnchor[p]; keep {
				continue
			}
			if _, isNote := noteOwned[p]; isNote {
				deleteMetaOnly = append(deleteMetaOnly, p)
				continue
			}
			if _, isAnchor := anchorOwned[p]; isAnchor {
				deleteMetaOnly = append(deleteMetaOnly, p)
				continue
			}
			deleteFull = append(deleteFull, p)
		}
	} else {
		for _, p := range candidates {
			if _, isNote := noteOwned[p]; isNote {
				if _, existed := existing[p]; existed {
					deleteMetaOnly = append(deleteMetaOnly, p)
				}
				continue
			}
			if _, isAnchor := anchorOwned[p]; isAnchor {
				if _, existed := existing[p]; existed {
					deleteMetaOnly = append(deleteMetaOnly, p)
				}
				continue
			}
			if !coderefs.MatchesConfig(p, codeRefCfg, matcher) {
				if _, existed := existing[p]; existed {
					deleteFull = append(deleteFull, p)
				}
				continue
			}
			if err := inspectFile(p); err != nil {
				return nil, nil, false, err
			}
		}
	}

	sort.Strings(deleteMetaOnly)
	deleteFull = mergePaths(deleteFull)
	if len(docLinkBatches) == 0 && len(upserts) == 0 && len(deleteMetaOnly) == 0 && len(deleteFull) == 0 {
		return nil, nil, false, nil
	}
	if len(docLinkBatches) > 0 || len(deleteFull) > 0 {
		if err := ensureGraphTicket(); err != nil {
			return nil, nil, false, err
		}
	}
	if err := writer.SubmitMaintenance(ctx, func(ctx context.Context) error {
		if len(deleteMetaOnly) > 0 {
			if err := store.DeleteCodeRefFiles(ctx, deleteMetaOnly); err != nil {
				return err
			}
		}
		return store.SyncNonAnchorCodeRefBatch(ctx, upserts, docLinkBatches, deleteFull)
	}); err != nil {
		return nil, nil, false, fmt.Errorf("persist non-anchor code ref sync: %w", err)
	}
	return scannedPaths, deleteFull, true, nil
}

func normalizedSortedAffectedPaths(affected map[string]struct{}) []string {
	if len(affected) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(affected))
	out := make([]string, 0, len(affected))
	for raw := range affected {
		p := string(paths.NormalizeCode(raw))
		if p == "" {
			continue
		}
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func buildOwnedPathSets(d Discovery) (noteOwned, anchorOwned map[string]struct{}) {
	noteOwned = make(map[string]struct{})
	for _, p := range d.CompleteNotePaths() {
		noteOwned[p.String()] = struct{}{}
	}
	anchorOwned = make(map[string]struct{})
	for _, c := range d.Snapshot.Candidates() {
		if !c.Present {
			continue
		}
		if c.Owner == notediscovery.Note {
			noteOwned[c.Path.String()] = struct{}{}
		} else if c.Owner == notediscovery.Code {
			anchorOwned[string(paths.NormalizeCode(c.Path.String()))] = struct{}{}
		}
	}
	return noteOwned, anchorOwned
}

func nonAnchorRescanRow(reader *vaultCodeReader, srcPath string, content []byte, now int64) (sqlite.CodeRefFileRow, bool, error) {
	info, _, err := reader.stat(srcPath)
	if err != nil {
		if isCodeFileMissingOrExcluded(err) {
			return sqlite.CodeRefFileRow{}, false, nil
		}
		return sqlite.CodeRefFileRow{}, false, err
	}
	sum := sha256.Sum256(content)
	return sqlite.CodeRefFileRow{
		Path:           srcPath,
		Mtime:          info.ModTime().UnixNano(),
		Size:           info.Size(),
		ContentHash:    hex.EncodeToString(sum[:]),
		IndexerVersion: anchors.IndexerVersion,
		UpdatedAt:      now,
	}, true, nil
}
