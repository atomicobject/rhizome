package noderead

import (
	"context"
	gopath "path"
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

type noteLinkInputSourceStore interface {
	NoteLinkInputSources(context.Context, []string) ([]string, error)
}

func (s *Scope) addOverlayAliasLinkCandidates(ctx context.Context, overlayIndex *ReadOverlayIndex, targetSet, candidateSet map[string]struct{}) error {
	inputStore, ok := s.service.Store.(noteLinkInputSourceStore)
	if !ok || overlayIndex == nil || len(targetSet) == 0 {
		return nil
	}
	if len(overlayIndex.TouchedPaths) == 0 && len(overlayIndex.DeletedPaths) == 0 {
		return nil
	}
	// Keep lookup key normalization in sync with pkg/notemeta/link_inputs.go.
	keySet := map[string]struct{}{}
	addKeys := func(raw string) {
		norm := paths.LinkKey(strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/")))
		if norm == "" {
			return
		}
		base := gopath.Base(norm)
		keySet[base] = struct{}{}
		if ext := gopath.Ext(base); ext != "" {
			keySet[strings.TrimSuffix(base, ext)] = struct{}{}
		}
	}
	// When an overlay touches or deletes any note, look up input sources for all
	// requested targets' effective paths and aliases (committed + staged) so a
	// deleted competing note or removed alias redirects links to untouched targets.
	committedAliases, err := s.service.Store.CurrentNoteAliases(ctx)
	if canceled := readCancellation(ctx, err); canceled != nil {
		return canceled
	}
	if err != nil {
		return err
	}
	for targetPath := range targetSet {
		addKeys(targetPath)
		for _, alias := range committedAliases[targetPath] {
			addKeys(alias)
		}
	}
	for path, snapshot := range overlayIndex.SnapshotsByPath {
		if _, targeted := targetSet[path]; !targeted || snapshot == nil {
			continue
		}
		addKeys(path)
		for _, alias := range obsidian.AliasListFromFrontmatter(snapshot.Frontmatter) {
			addKeys(alias)
		}
	}
	for _, record := range overlayIndex.RecordsByRef {
		if record.Ref.Kind != ontology.NodeKindNote {
			continue
		}
		if _, targeted := targetSet[record.Ref.NotePath]; !targeted {
			continue
		}
		addKeys(record.Ref.NotePath)
		for _, alias := range obsidian.AliasListFromFrontmatter(record.Frontmatter) {
			addKeys(alias)
		}
	}
	if len(keySet) == 0 {
		return nil
	}
	keys := make([]string, 0, len(keySet))
	for key := range keySet {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	sources, err := inputStore.NoteLinkInputSources(ctx, keys)
	if canceled := readCancellation(ctx, err); canceled != nil {
		return canceled
	}
	if err != nil {
		return err
	}
	for _, src := range sources {
		if src != "" {
			candidateSet[src] = struct{}{}
		}
	}
	return nil
}
