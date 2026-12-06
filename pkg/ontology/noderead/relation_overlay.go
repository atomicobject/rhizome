package noderead

import (
	"context"
	"sort"
	"strings"
	"unicode"

	"github.com/atomicobject/rhizome/pkg/markdownsyntax"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	semdb "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

func (s *Scope) subtreeInboundRelations(ctx context.Context, selection RelationSelection, committed NeighborhoodResult) (NeighborhoodResult, error) {
	if s == nil || s.service == nil || s.service.NoteReader == nil {
		return committed, nil
	}
	cache, err := s.notePathCache(ctx)
	if err != nil {
		return NeighborhoodResult{}, err
	}
	if cache == nil {
		return committed, nil
	}
	sourcesByTarget := map[string][]ontology.NodeRef{}
	targetNoteSet := map[string]struct{}{}
	for _, source := range selection.Sources {
		keys := sectionTargetKeys(source)
		if len(keys) == 0 {
			continue
		}
		targetNoteSet[source.NotePath] = struct{}{}
		for _, key := range keys {
			sourcesByTarget[source.NotePath+"\x00"+key] = append(sourcesByTarget[source.NotePath+"\x00"+key], source)
		}
	}
	if len(sourcesByTarget) == 0 {
		return committed, nil
	}
	targetNotePaths := make([]string, 0, len(targetNoteSet))
	for path := range targetNoteSet {
		targetNotePaths = append(targetNotePaths, path)
	}
	sort.Strings(targetNotePaths)
	entries, err := s.relationNoteEntries(ctx, targetNotePaths)
	if err != nil {
		return NeighborhoodResult{}, err
	}
	targetsBySource := map[string]map[string]struct{}{}
	referrerPaths := make([]string, 0)
	for _, entry := range entries {
		matched := false
		for _, scanned := range ontology.ScanMarkdownBodyLinks(entry.Content, markdownsyntax.DefaultWikilinkOptions, markdownsyntax.DefaultMdLinkOptions) {
			targetPath, targetKey, ok := relationSectionTarget(cache, entry.Path, scanned.Detail)
			if !ok {
				continue
			}
			for _, source := range sourcesByTarget[targetPath+"\x00"+targetKey] {
				key := nodeRefResultKey(source)
				if targetsBySource[key] == nil {
					targetsBySource[key] = map[string]struct{}{}
				}
				targetsBySource[key][entry.Path] = struct{}{}
				matched = true
			}
		}
		if matched {
			referrerPaths = append(referrerPaths, entry.Path)
		}
	}
	types, err := s.TypesByPaths(ctx, referrerPaths)
	if err != nil {
		return NeighborhoodResult{}, err
	}
	edges := append([]NeighborhoodEdge(nil), committed.Edges...)
	for _, source := range selection.Sources {
		paths := make([]string, 0, len(targetsBySource[nodeRefResultKey(source)]))
		for path := range targetsBySource[nodeRefResultKey(source)] {
			paths = append(paths, path)
		}
		sort.Strings(paths)
		for _, path := range paths {
			typeName := types[path].TypeName
			if !relationTargetTypeAllowed(s.service.Schema, typeName, selection.TargetTypes, selection.TargetInterfaces) {
				continue
			}
			target := ontology.NodeRef{NotePath: path, Kind: ontology.NodeKindNote, TypeName: typeName}
			edges = append(edges, NeighborhoodEdge{
				Source: source,
				Target: target,
				Edge: semdb.OntologyEdgeRow{
					SrcPath: path, RelationName: selection.Name, DstPath: source.NotePath, DstNodeID: source.NodeID,
					DstType: source.TypeName, Provenance: "section_neighbor", Structural: true,
				},
				Direction: TraversalDirectionInbound, RelationName: selection.Name, Provenance: "section_neighbor",
				Structural: true, TargetType: typeName, Depth: 1,
			})
		}
	}
	sortNeighborhoodEdges(edges)
	return groupNeighborhoodEdges(selection.Sources, edges, 0, 0), nil
}

func (s *Scope) relationNoteEntries(ctx context.Context, targetNotePaths []string) ([]obsidian.NoteEntry, error) {
	var overlayIndex *ReadOverlayIndex
	if s.hasOverlay() {
		s.mu.Lock()
		var err error
		overlayIndex, err = s.overlayIndexLocked(ctx)
		s.mu.Unlock()
		if err != nil {
			return nil, err
		}
	}
	if s.service.Store != nil {
		currentPaths, err := s.service.Store.CurrentNoteMetadataPaths(ctx)
		if canceled := readCancellation(ctx, err); canceled != nil {
			return nil, canceled
		}
		if err != nil {
			return nil, err
		}
		if len(currentPaths) > 0 {
			edges, err := s.service.Store.GraphDocEdges(ctx, readmodel.GraphDocEdgeQuery{
				Paths:       targetNotePaths,
				IncludeCode: false,
			})
			if canceled := readCancellation(ctx, err); canceled != nil {
				return nil, canceled
			}
			if err != nil {
				return nil, err
			}
			targetSet := make(map[string]struct{}, len(targetNotePaths))
			for _, p := range targetNotePaths {
				targetSet[p] = struct{}{}
			}
			existingSet := make(map[string]struct{}, len(currentPaths))
			for _, p := range currentPaths {
				existingSet[p] = struct{}{}
			}
			candidateSet := make(map[string]struct{}, len(edges)+len(targetNotePaths))
			for _, edge := range edges {
				if _, ok := targetSet[edge.DstPath]; ok && edge.SrcPath != "" {
					candidateSet[edge.SrcPath] = struct{}{}
				}
			}
			for _, p := range targetNotePaths {
				if _, exists := existingSet[p]; exists {
					candidateSet[p] = struct{}{}
				}
			}
			if overlayIndex != nil {
				for path := range overlayIndex.TouchedPaths {
					candidateSet[path] = struct{}{}
				}
				if err := s.addOverlayAliasLinkCandidates(ctx, overlayIndex, targetSet, candidateSet); err != nil {
					return nil, err
				}
				for path := range overlayIndex.DeletedPaths {
					delete(candidateSet, path)
				}
			}
			candidates := make([]string, 0, len(candidateSet))
			for path := range candidateSet {
				candidates = append(candidates, path)
			}
			sort.Strings(candidates)
			return s.loadRelationEntriesForPaths(ctx, candidates)
		}
	}

	s.mu.Lock()
	if s.relationEntriesRead {
		entries, err := s.relationEntries, s.relationEntriesErr
		s.mu.Unlock()
		return entries, err
	}
	generation := s.cacheGeneration
	s.mu.Unlock()

	paths, err := s.service.NoteReader.GetNotesList(s.service.VaultDef)
	if canceled := readCancellation(ctx, err); canceled != nil {
		return nil, canceled
	}
	var entries []obsidian.NoteEntry
	if err == nil {
		if overlayIndex != nil {
			pathSet := make(map[string]struct{}, len(paths)+len(overlayIndex.TouchedPaths))
			for _, path := range paths {
				pathSet[path] = struct{}{}
			}
			for path := range overlayIndex.TouchedPaths {
				pathSet[path] = struct{}{}
			}
			for path := range overlayIndex.DeletedPaths {
				delete(pathSet, path)
			}
			paths = make([]string, 0, len(pathSet))
			for path := range pathSet {
				paths = append(paths, path)
			}
			sort.Strings(paths)
		}
		entries, err = s.loadRelationEntriesForPaths(ctx, paths)
	}
	s.mu.Lock()
	if s.cacheGeneration == generation {
		s.relationEntries = entries
		s.relationEntriesErr = err
		s.relationEntriesRead = true
	}
	s.mu.Unlock()
	return entries, err
}

func (s *Scope) loadRelationEntriesForPaths(ctx context.Context, paths []string) ([]obsidian.NoteEntry, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	s.mu.Lock()
	generation := s.cacheGeneration
	s.mu.Unlock()

	entries := make([]obsidian.NoteEntry, 0, len(paths))
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if s.opts.ReadOverlay != nil {
			if staged, ok := s.opts.ReadOverlay.StagedContent(path); ok {
				entries = append(entries, obsidian.NoteEntry{Path: path, Content: staged})
				continue
			}
		}
		s.mu.Lock()
		cached, hit := s.relationContentByPath[path]
		s.mu.Unlock()
		if hit {
			entries = append(entries, obsidian.NoteEntry{Path: path, Content: cached})
			continue
		}
		content, err := s.service.NoteReader.GetContents(s.service.VaultDef, path)
		if canceled := readCancellation(ctx, err); canceled != nil {
			return nil, canceled
		}
		if err != nil {
			return nil, err
		}
		s.mu.Lock()
		if s.cacheGeneration == generation {
			if s.relationContentByPath == nil {
				s.relationContentByPath = map[string]string{}
			}
			s.relationContentByPath[path] = content
		}
		s.mu.Unlock()
		entries = append(entries, obsidian.NoteEntry{Path: path, Content: content})
	}
	return entries, nil
}

func sectionTargetKeys(ref ontology.NodeRef) []string {
	seen := map[string]struct{}{}
	add := func(fragment string) {
		fragment = strings.TrimSpace(strings.TrimPrefix(fragment, "#"))
		if fragment == "" {
			return
		}
		if strings.HasPrefix(fragment, "^") {
			seen["block:"+strings.TrimPrefix(fragment, "^")] = struct{}{}
			return
		}
		seen["heading:"+relationSlug(fragment)] = struct{}{}
	}
	add(ref.Fragment)
	if idx := strings.Index(ref.NodeID, "#"); idx >= 0 && idx < len(ref.NodeID)-1 {
		add(ref.NodeID[idx+1:])
	}
	out := make([]string, 0, len(seen))
	for key := range seen {
		out = append(out, key)
	}
	return out
}

func relationSectionTarget(cache *obsidian.NotePathCache, fromPath string, target markdownsyntax.LinkDetail) (string, string, bool) {
	var resolved obsidian.ResolvedNoteTarget
	var ok bool
	if target.LinkType == "mdlink" {
		resolved.Path, ok = cache.ResolveMdLink(target.Target, fromPath)
		if idx := strings.Index(target.Target, "#"); idx >= 0 && idx < len(target.Target)-1 {
			resolved.Fragment = target.Target[idx+1:]
		}
	} else {
		resolved, ok = cache.ResolveNoteTarget(target.Target)
	}
	fragment := strings.TrimSpace(resolved.Fragment)
	if !ok || resolved.Path == "" || fragment == "" {
		return "", "", false
	}
	if strings.HasPrefix(fragment, "^") {
		return resolved.Path, "block:" + strings.TrimPrefix(fragment, "^"), true
	}
	return resolved.Path, "heading:" + relationSlug(fragment), true
}

func relationSlug(value string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(value)) {
		switch {
		case unicode.IsLetter(r), unicode.IsDigit(r):
			b.WriteRune(r)
			lastDash = false
		case !lastDash:
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func (s *Scope) overlaySubtreeOutboundRelations(ctx context.Context, selection RelationSelection, committed NeighborhoodResult) (NeighborhoodResult, error) {
	if s == nil || s.opts.ReadOverlay == nil || s.opts.ReadOverlay.Empty() {
		return committed, nil
	}
	s.mu.Lock()
	index, err := s.overlayIndexLocked(ctx)
	s.mu.Unlock()
	if err != nil || index == nil {
		return committed, err
	}
	touchedSources := map[string]ontology.NodeRef{}
	for _, source := range selection.Sources {
		if _, touched := index.TouchedPaths[source.NotePath]; touched {
			touchedSources[nodeRefResultKey(source)] = source
		}
	}
	if len(touchedSources) == 0 {
		return committed, nil
	}
	edges := make([]NeighborhoodEdge, 0, len(committed.Edges))
	for _, edge := range committed.Edges {
		if _, replace := touchedSources[nodeRefResultKey(edge.Source)]; !replace {
			edges = append(edges, edge)
		}
	}
	cache, err := s.notePathCache(ctx)
	if err != nil {
		return NeighborhoodResult{}, err
	}
	if cache == nil {
		return groupNeighborhoodEdges(selection.Sources, edges, 0, 0), nil
	}
	for _, source := range touchedSources {
		snapshot := index.SnapshotsByPath[source.NotePath]
		if snapshot == nil {
			continue
		}
		section := snapshot.SectionsByID[source.NodeID]
		content := ontology.SectionBody(section)
		if span := snapshot.SourceSpansByID[source.NodeID]; section == nil && span != nil {
			content = span.Content
		}
		links := ontology.ScanMarkdownBodyLinks(content, markdownsyntax.DefaultWikilinkOptions, markdownsyntax.DefaultMdLinkOptions)
		var candidates []string
		for _, link := range links {
			for _, target := range ontology.BodyLinkCandidates(cache, link.Detail.LinkType, link.Detail.Target, source.NotePath) {
				candidates = append(candidates, target.Path)
			}
		}
		types, err := s.TypesByPaths(ctx, candidates)
		if err != nil {
			return NeighborhoodResult{}, err
		}
		var paths []string
		seenPaths := map[string]bool{}
		for _, link := range links {
			targets := ontology.BodyLinkCandidates(cache, link.Detail.LinkType, link.Detail.Target, source.NotePath)
			path, ok := ontology.TypedBodyLinkTarget(s.service.Schema, targets, "", func(path string) string {
				typeName := types[path].TypeName
				if relationTargetTypeAllowed(s.service.Schema, typeName, selection.TargetTypes, selection.TargetInterfaces) {
					return typeName
				}
				return ""
			})
			if !ok || seenPaths[path] {
				continue
			}
			seenPaths[path] = true
			paths = append(paths, path)
		}
		for _, targetPath := range paths {
			typeName := types[targetPath].TypeName
			if !relationTargetTypeAllowed(s.service.Schema, typeName, selection.TargetTypes, selection.TargetInterfaces) {
				continue
			}
			target := ontology.NodeRef{NotePath: targetPath, Kind: ontology.NodeKindNote, TypeName: typeName}
			edges = append(edges, NeighborhoodEdge{
				Source: source,
				Target: target,
				Edge: semdb.OntologyEdgeRow{
					SrcPath: source.NotePath, SrcNodeID: source.NodeID, RelationName: selection.Name,
					DstPath: targetPath, DstType: typeName, Provenance: "section_neighbor", Structural: true,
				},
				Direction: TraversalDirectionOutbound, RelationName: selection.Name, Provenance: "section_neighbor",
				Structural: true, TargetType: typeName, Depth: 1,
			})
		}
	}
	sortNeighborhoodEdges(edges)
	return groupNeighborhoodEdges(selection.Sources, edges, 0, 0), nil
}

func relationTargetTypeAllowed(schema *ontoschema.Schema, actual string, concrete, interfaces []string) bool {
	if len(concrete) > 0 {
		allowed := false
		for _, candidate := range concrete {
			if actual == candidate {
				allowed = true
				break
			}
		}
		if !allowed {
			return false
		}
	}
	for _, iface := range interfaces {
		if ontoschema.TypeMatchesOrImplements(schema, actual, iface) {
			return true
		}
	}
	return len(interfaces) == 0
}
