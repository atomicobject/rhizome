package noderead

import (
	"context"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	"github.com/atomicobject/rhizome/pkg/paths"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
	"path/filepath"
	"sort"
	"strings"
)

func (s *Scope) canonicalCandidateRefs(ctx context.Context, candidates []obsidian.ResolvedNoteTarget) ([]ontology.NodeRef, error) {
	paths := make([]string, 0, len(candidates))
	locators := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		paths = append(paths, candidate.Path)
		if candidate.Fragment != "" {
			locators = append(locators, candidate.Path+"#"+candidate.Fragment)
		}
	}

	typeRows := map[string]semdb.OntologyNoteTypeRow{}
	catalogRows := map[string]readmodel.NodeRow{}
	if s != nil && s.service != nil && s.service.Store != nil {
		var err error
		typeRows, err = s.service.Store.OntologyTypesByPaths(ctx, paths)
		if err != nil {
			return nil, err
		}
		if len(locators) > 0 {
			catalogRows, err = s.service.Store.OntologyNodesBySourceLocators(ctx, locators)
			if err != nil {
				return nil, err
			}
		}
	}

	refs := make([]ontology.NodeRef, 0, len(candidates))
	for _, candidate := range candidates {
		locator := candidate.Path
		if candidate.Fragment != "" {
			locator += "#" + candidate.Fragment
		}
		if row, ok := catalogRows[locator]; ok {
			refs = append(refs, nodeRefFromCatalogRow(row))
			continue
		}
		ref := ontology.NodeRef{
			NotePath: candidate.Path,
			Kind:     ontology.NodeKindNote,
			TypeName: strings.TrimSpace(typeRows[candidate.Path].TypeName),
		}
		if candidate.Fragment != "" {
			ref.Kind = ontology.NodeKindEmbedded
			ref.Fragment = candidate.Fragment
		}
		refs = append(refs, ref)
	}
	return refs, nil
}

// explicitResolveTarget parses a reference that names its host path. Authored
// links never do: they resolve against the note inventory.
func explicitResolveTarget(input string, target string) (parsedResolveTarget, bool) {
	if isLikelyMarkdownLink(input) || isWikilink(input) {
		return parsedResolveTarget{}, false
	}
	isCode := strings.HasPrefix(strings.TrimSpace(input), "code:")
	if isCode {
		target = strings.TrimPrefix(strings.TrimSpace(target), "code:")
	}
	notePath, fragment := splitLocatorTarget(target)
	nodeID := ""
	if index := strings.Index(target, "#node:"); !isCode && index > 0 {
		notePath = filepath.ToSlash(filepath.Clean(strings.TrimSpace(target[:index])))
		nodeID = strings.TrimSpace(target[index+len("#node:"):])
		fragment = "node:" + nodeID
	}
	if notePath == "" || strings.Contains(notePath, "://") {
		return parsedResolveTarget{}, false
	}
	if !(isCode || nodeID != "" || strings.Contains(notePath, "/") || filepath.IsAbs(notePath)) {
		return parsedResolveTarget{}, false
	}
	ref := ontology.NodeRef{NotePath: notePath, Kind: ontology.NodeKindNote}
	if isCode {
		ref.Kind = "CODE_FILE"
	}
	sourceLocator := notePath
	if fragment != "" {
		sourceLocator = notePath + "#" + fragment
		ref = ontology.NodeRef{NotePath: notePath, Fragment: fragment, Kind: ontology.NodeKindEmbedded}
		if nodeID != "" {
			ref.Fragment = ""
			ref.NodeID = nodeID
			ref.Kind = ontology.NodeKindSection
			sourceLocator = ontology.NodeSourceLocator(ref)
		} else if structural := strings.TrimPrefix(fragment, "struct:"); structural != fragment {
			ref.Fragment = ""
			ref.Structural = strings.TrimSpace(structural)
			ref.Kind = ontology.NodeKindSection
		}
	}
	return parsedResolveTarget{
		Input:         input,
		SourceLocator: sourceLocator,
		NotePath:      notePath,
		Fragment:      fragment,
		Ref:           ref,
	}, true
}

func (c *SharedNotePathCache) get(ctx context.Context, build func(context.Context) (*obsidian.NotePathCache, error)) (*obsidian.NotePathCache, error) {
	if c == nil {
		return build(ctx)
	}
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		c.mu.Lock()
		if c.cache != nil {
			cache := c.cache
			c.mu.Unlock()
			return cache, nil
		}
		if wait := c.inflight; wait != nil {
			c.mu.Unlock()
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		wait := make(chan struct{})
		c.inflight = wait
		c.mu.Unlock()

		cache, err := func() (*obsidian.NotePathCache, error) {
			published := false
			defer func() {
				if !published {
					c.mu.Lock()
					c.inflight = nil
					close(wait)
					c.mu.Unlock()
				}
			}()
			built, buildErr := build(ctx)
			c.mu.Lock()
			if buildErr == nil && ctx.Err() == nil && built != nil {
				c.cache = built
			}
			c.inflight = nil
			close(wait)
			published = true
			c.mu.Unlock()
			return built, buildErr
		}()
		if err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return cache, nil
	}
}

func (c *SharedNotePathCache) loaded() *obsidian.NotePathCache {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cache
}

func (s *Scope) notePathCache(ctx context.Context) (*obsidian.NotePathCache, error) {
	if s == nil || s.service == nil || (s.service.NoteReader == nil && s.service.Store == nil) {
		return nil, nil
	}
	s.mu.Lock()
	if s.notePathCacheLoaded {
		cache := s.cachedNotePathCache
		s.mu.Unlock()
		return cache, nil
	}
	generation := s.cacheGeneration
	shared := s.opts.SharedNotePathCache
	index, err := s.overlayIndexLocked(ctx)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	var cache *obsidian.NotePathCache
	if index == nil && shared != nil {
		cache, err = shared.get(ctx, func(ctx context.Context) (*obsidian.NotePathCache, error) {
			return s.buildNotePathCache(ctx, nil)
		})
	} else {
		cache, err = s.buildNotePathCache(ctx, index)
	}
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.cacheGeneration == generation {
		s.cachedNotePathCache = cache
		s.notePathCacheLoaded = true
	}
	s.mu.Unlock()
	return cache, nil
}

func (s *Scope) notePathCacheLocked(ctx context.Context) (*obsidian.NotePathCache, error) {
	if s == nil || s.service == nil || (s.service.NoteReader == nil && s.service.Store == nil) {
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s.notePathCacheLoaded {
		return s.cachedNotePathCache, nil
	}
	index, err := s.overlayIndexLocked(ctx)
	if err != nil {
		return nil, err
	}
	var cache *obsidian.NotePathCache
	if index == nil && s.opts.SharedNotePathCache != nil {
		cache, err = s.opts.SharedNotePathCache.get(ctx, func(ctx context.Context) (*obsidian.NotePathCache, error) {
			return s.buildNotePathCache(ctx, nil)
		})
	} else {
		cache, err = s.buildNotePathCache(ctx, index)
	}
	if err != nil {
		return nil, err
	}
	s.cachedNotePathCache, s.notePathCacheLoaded = cache, true
	return cache, nil
}

func (s *Scope) buildNotePathCache(ctx context.Context, index *ReadOverlayIndex) (*obsidian.NotePathCache, error) {
	var notes []string
	var err error
	if s.service.Store != nil {
		notes, err = s.service.Store.CurrentNoteMetadataPaths(ctx)
		if canceled := readCancellation(ctx, err); canceled != nil {
			return nil, canceled
		}
		if err != nil {
			return nil, err
		}
	}
	if len(notes) == 0 && s.service.NoteReader != nil {
		notes, err = s.service.NoteReader.GetNotesList(s.service.VaultDef)
		if canceled := readCancellation(ctx, err); canceled != nil {
			return nil, canceled
		}
		if err != nil {
			return nil, err
		}
	}
	var aliases map[string][]string
	if provider := s.service.Store; provider != nil {
		rows, err := provider.CurrentNoteAliases(ctx)
		if canceled := readCancellation(ctx, err); canceled != nil {
			return nil, canceled
		}
		if err != nil {
			return nil, err
		}
		aliases = rows
	}
	if index != nil {
		notes, aliases = index.mergeNotePaths(notes, aliases)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return obsidian.BuildNotePathCacheWithAliases(notes, aliases), nil
}

// mergeNotePaths applies the overlay's staged notes, aliases and deletions to
// committed ones.
func (index *ReadOverlayIndex) mergeNotePaths(notes []string, aliases map[string][]string) ([]string, map[string][]string) {
	paths := make(map[string]bool, len(notes)+len(index.TouchedPaths))
	for _, path := range notes {
		paths[path] = true
	}
	stagedAliases := make(map[string][]string, len(aliases)+len(index.TouchedPaths))
	for path, values := range aliases {
		stagedAliases[path] = values
	}
	for path, snapshot := range index.SnapshotsByPath {
		if snapshot != nil {
			paths[path] = true
			stagedAliases[path] = obsidian.AliasListFromFrontmatter(snapshot.Frontmatter)
		}
	}
	for _, record := range index.RecordsByRef {
		if record.Ref.Kind == ontology.NodeKindNote {
			paths[record.Ref.NotePath] = true
			stagedAliases[record.Ref.NotePath] = obsidian.AliasListFromFrontmatter(record.Frontmatter)
		}
	}
	for path := range index.DeletedPaths {
		delete(paths, path)
		delete(stagedAliases, path)
	}
	notes = make([]string, 0, len(paths))
	for path := range paths {
		notes = append(notes, path)
	}
	sort.Strings(notes)
	return notes, stagedAliases
}

// scopedNotePathCache returns a cache that resolves inputs exactly as
// notePathCache does while reading only the notes that could claim them. It
// answers no other input, so it is never memoized.
func (s *Scope) scopedNotePathCache(ctx context.Context, inputs []string) (*obsidian.NotePathCache, error) {
	if s == nil || s.service == nil || s.service.Store == nil {
		return s.notePathCache(ctx)
	}
	s.mu.Lock()
	loaded := s.cachedNotePathCache
	shared := s.opts.SharedNotePathCache
	index, err := s.overlayIndexLocked(ctx)
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if loaded == nil && index == nil {
		loaded = shared.loaded()
	}
	if loaded != nil {
		return loaded, nil
	}
	notes, aliases, ready, err := s.service.Store.StoredNoteLinkCandidates(ctx, inputs, inputs)
	if canceled := readCancellation(ctx, err); canceled != nil {
		return nil, canceled
	}
	if err != nil {
		return nil, err
	}
	if !ready {
		return s.notePathCache(ctx)
	}
	if index != nil {
		notes, aliases = index.mergeNotePaths(notes, aliases)
	}
	return obsidian.BuildNotePathCacheWithAliases(notes, aliases), nil
}

// StoredNotePaths returns indexed spellings in input order. Exact indexed
// paths win; alternatives must name the same filesystem entry and be indexed.
// Membership reads are batched for both committed and preview state.
func (s *Scope) StoredNotePaths(ctx context.Context, notePaths []string) ([]string, error) {
	out := append([]string(nil), notePaths...)
	if s == nil || s.service == nil || len(out) == 0 {
		return out, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	indexed, err := s.indexedNotePathsLocked(ctx, notePaths)
	if err != nil {
		return nil, err
	}
	if !s.vaultPathsLoaded {
		vaultPaths, err := paths.NewVaultPaths(s.service.VaultDef.BasePath())
		if err != nil {
			return nil, err
		}
		s.vaultPaths, s.vaultPathsLoaded = vaultPaths, true
	}
	alternatives := make(map[int]string)
	candidates := make([]string, 0, len(notePaths))
	for i, notePath := range notePaths {
		if indexed[notePath] {
			continue
		}
		spelling, ok := s.vaultPaths.ExistingSpelling(paths.RelPath(notePath))
		if ok && spelling.String() != notePath {
			alternatives[i] = spelling.String()
			candidates = append(candidates, spelling.String())
		}
	}
	indexed, err = s.indexedNotePathsLocked(ctx, candidates)
	if err != nil {
		return nil, err
	}
	for i, spelling := range alternatives {
		if indexed[spelling] {
			out[i] = spelling
		}
	}
	return out, nil
}

func (s *Scope) indexedNotePathsLocked(ctx context.Context, notePaths []string) (map[string]bool, error) {
	indexed := make(map[string]bool, len(notePaths))
	if len(notePaths) == 0 {
		return indexed, nil
	}
	if s.hasOverlay() {
		records, err := s.recordsForPathsWithFields(ctx, notePaths, HydrateSummary, nil)
		for _, record := range records {
			indexed[record.Path] = true
		}
		return indexed, err
	}
	if s.service.Store == nil {
		return indexed, nil
	}
	if err := s.loadPathMetadataLocked(ctx, notePaths); err != nil {
		return nil, err
	}
	for _, notePath := range notePaths {
		_, indexed[notePath] = s.noteRowByPath[notePath]
	}
	return indexed, nil
}

func (s *Scope) canonicalizeExplicitTargets(ctx context.Context, targets []parsedResolveTarget, positions []int) error {
	hosts := make([]string, 0, len(positions))
	selected := make([]int, 0, len(positions))
	for _, i := range positions {
		target := targets[i]
		if target.Ref.NotePath == "" || strings.HasPrefix(string(target.Ref.Kind), "CODE") || strings.HasPrefix(strings.TrimSpace(target.Input), "code:") {
			continue
		}
		hosts = append(hosts, target.Ref.NotePath)
		selected = append(selected, i)
	}
	stored, err := s.StoredNotePaths(ctx, hosts)
	if err != nil {
		return err
	}
	for i, position := range selected {
		target := &targets[position]
		authored := target.Ref.NotePath
		if target.NotePath == authored {
			target.NotePath = stored[i]
		}
		if strings.HasPrefix(target.SourceLocator, authored) {
			target.SourceLocator = stored[i] + target.SourceLocator[len(authored):]
		}
		target.Ref.NotePath = stored[i]
	}
	return nil
}
