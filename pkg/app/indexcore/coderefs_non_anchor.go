package indexcore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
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

// syncNonAnchorCodeRefsNoop reconciles non-anchor code_ref_files on the
// hash-first noop fast path. Pure note vaults (code disabled + empty
// code_ref_files) and unchanged code vaults perform zero reads and zero writes.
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
		if err != nil || !hasRows {
			return nil, err
		}
		work, err := writer.SubmitDerivedDirty(ctx, []anchors.DerivedScope{{Kind: anchors.DerivedGraph}})
		if err != nil {
			return nil, err
		}
		if err := writer.SubmitMaintenance(ctx, func(ctx context.Context) error {
			return store.ClearAllCodeRefFiles(ctx)
		}); err != nil {
			return nil, err
		}
		if err := writer.FlushAndWait(ctx); err != nil {
			return nil, err
		}
		if err := writer.SubmitActivateDerived(ctx, work); err != nil {
			return nil, err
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
		linker, err = codeintel.NewDocLinkerFromNotePathsAndAliases(projectableNotePaths(d, runtime), aliases)
		return linker, err
	}
	ensureGraphTicket := func() error {
		if len(graphTickets) > 0 {
			return nil
		}
		var err error
		graphTickets, err = writer.SubmitDerivedDirty(ctx, []anchors.DerivedScope{{Kind: anchors.DerivedGraph}})
		return err
	}
	_, wrote, err := syncNonAnchorCodeRefs(ctx, vp, request, d, store, writer, codeRefCfg, getLinker, ensureGraphTicket, false)
	if err != nil {
		return nil, err
	}
	if !wrote {
		return nil, nil
	}
	if err := writer.FlushAndWait(ctx); err != nil {
		return nil, err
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
) (scannedPaths []string, wrote bool, err error) {
	existing, err := store.LoadCodeRefFiles(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("load code_ref_files: %w", err)
	}
	noteOwned, anchorOwned := buildOwnedPathSets(d)
	matcher := obsidian.LoadVaultIgnoreMatcher(vp.Root(), request.VaultDefinition.Excludes)

	var (
		docLinkBatches []anchors.DocLinksBatch
		upserts        []sqlite.CodeRefFileRow
		deleteMetaOnly []string
		deleteFull     []string
		now            = time.Now().Unix()
	)

	inspectFile := func(relPath string) error {
		absPath := filepath.Join(vp.Root(), filepath.FromSlash(relPath))
		info, statErr := os.Stat(absPath)
		if statErr != nil || !info.Mode().IsRegular() {
			if _, existed := existing[relPath]; existed {
				deleteFull = append(deleteFull, relPath)
			}
			return nil
		}
		mtime := info.ModTime().UnixNano()
		size := info.Size()
		prev, hasPrev := existing[relPath]
		if !forceRescan && hasPrev && prev.Mtime == mtime && prev.Size == size && prev.IndexerVersion == anchors.IndexerVersion {
			return nil
		}
		content, readErr := os.ReadFile(absPath)
		if readErr != nil {
			if hasPrev {
				deleteFull = append(deleteFull, relPath)
			}
			return nil
		}
		sum := sha256.Sum256(content)
		contentHash := hex.EncodeToString(sum[:])
		if !forceRescan && hasPrev && prev.ContentHash == contentHash && prev.IndexerVersion == anchors.IndexerVersion {
			upserts = append(upserts, sqlite.CodeRefFileRow{
				Path:           relPath,
				Mtime:          mtime,
				Size:           size,
				ContentHash:    contentHash,
				IndexerVersion: anchors.IndexerVersion,
				UpdatedAt:      now,
			})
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
			return nil, false, fmt.Errorf("discover non-anchor code ref files: %w", discErr)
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
				return nil, false, err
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
		dirty := sortedSet(d.affected)
		for _, raw := range dirty {
			p := string(paths.NormalizeCode(raw))
			if p == "" {
				continue
			}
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
				return nil, false, err
			}
		}
	}

	sort.Strings(deleteMetaOnly)
	sort.Strings(deleteFull)
	if len(docLinkBatches) == 0 && len(upserts) == 0 && len(deleteMetaOnly) == 0 && len(deleteFull) == 0 {
		return nil, false, nil
	}
	if len(docLinkBatches) > 0 || len(deleteFull) > 0 {
		if err := ensureGraphTicket(); err != nil {
			return nil, false, err
		}
	}
	if err := writer.SubmitMaintenance(ctx, func(ctx context.Context) error {
		if len(deleteMetaOnly) > 0 {
			if err := store.DeleteCodeRefFiles(ctx, deleteMetaOnly); err != nil {
				return err
			}
		}
		if len(deleteFull) > 0 {
			if err := store.DeleteCodeRefFilesWithLinks(ctx, deleteFull); err != nil {
				return err
			}
		}
		if len(docLinkBatches) > 0 {
			if err := store.ReplaceDocLinksForPathsBatch(ctx, docLinkBatches); err != nil {
				return err
			}
		}
		if len(upserts) > 0 {
			if err := store.UpsertCodeRefFilesBatch(ctx, upserts); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return nil, false, fmt.Errorf("persist non-anchor code ref sync: %w", err)
	}
	return scannedPaths, true, nil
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
