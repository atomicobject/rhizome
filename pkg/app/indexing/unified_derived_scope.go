package indexing

import (
	"context"
	"sort"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/noteownership"
	"github.com/atomicobject/rhizome/pkg/embeddings"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/ontology"
	semdb "github.com/atomicobject/rhizome/pkg/store"
)

type unifiedDerivedScope struct {
	notesGlobal    bool
	ontologyGlobal bool
	codeGlobal     bool
	graphNeeded    bool
	notePaths      []string
	ontologyPaths  []string
	codePaths      []string
}

func classifyUnifiedDerivedScope(work []codeanchor.DerivedWork, unreadyRecovery bool) unifiedDerivedScope {
	scope := unifiedDerivedScope{
		notesGlobal:    unreadyRecovery,
		ontologyGlobal: unreadyRecovery,
		codeGlobal:     unreadyRecovery,
		graphNeeded:    unreadyRecovery,
	}
	noteSet := map[string]struct{}{}
	ontologySet := map[string]struct{}{}
	codeSet := map[string]struct{}{}
	for _, w := range work {
		switch w.Kind {
		case codeanchor.DerivedGraph:
			scope.graphNeeded = true
		case codeanchor.DerivedNotes:
			if w.Path == "" {
				scope.notesGlobal = true
			} else {
				noteSet[w.Path] = struct{}{}
			}
		case codeanchor.DerivedOntology:
			if w.Path == "" {
				scope.ontologyGlobal = true
			} else {
				ontologySet[w.Path] = struct{}{}
			}
		case codeanchor.DerivedCode:
			if w.Path == "" {
				scope.codeGlobal = true
			} else {
				codeSet[w.Path] = struct{}{}
			}
		}
	}
	for p := range noteSet {
		scope.notePaths = append(scope.notePaths, p)
	}
	for p := range ontologySet {
		scope.ontologyPaths = append(scope.ontologyPaths, p)
	}
	for p := range codeSet {
		scope.codePaths = append(scope.codePaths, p)
	}
	sort.Strings(scope.notePaths)
	sort.Strings(scope.ontologyPaths)
	sort.Strings(scope.codePaths)
	return scope
}

func (s unifiedDerivedScope) streamNoteScope(ontologyMode bool) (global bool, recoveredPaths []string) {
	if ontologyMode {
		return s.ontologyGlobal, s.ontologyPaths
	}
	return s.notesGlobal, s.notePaths
}

func submitStreamingNoteWork(
	ctx context.Context,
	streaming *unifiedStreamingCoordinator,
	progress *integratedProgress,
	noteMetadata notemeta.Indexer,
	intelStore *semdb.Store,
	hasNoteSyncer bool,
	fullRebuild bool,
	changedPaths []string,
) error {
	if !hasNoteSyncer {
		return nil
	}
	if fullRebuild {
		allPaths, err := ontology.ProjectableMetadataPaths(ctx, noteMetadata, intelStore)
		if err != nil {
			return err
		}
		progress.SetStage("Embedding ontology bodies")
		// IMPORTANT: typed-note body evidence is the primary semantic surface in
		// ontology-ready vaults; see [[indexing-workflow#^spec-0036-us2-ac2]].
		return streaming.SubmitNoteFullRebuild(ctx, allPaths)
	}
	progress.SetStage("Embedding ontology bodies")
	return streaming.SubmitNotePaths(ctx, changedPaths)
}

func partitionRecoveredNotePaths(snapshot noteownership.Snapshot, changed, deleted, recovered []string) (submitChanged, submitDeleted []string) {
	changedSet := map[string]struct{}{}
	deletedSet := map[string]struct{}{}
	for _, p := range changed {
		changedSet[p] = struct{}{}
	}
	for _, p := range deleted {
		deletedSet[p] = struct{}{}
	}
	if len(recovered) > 0 {
		present := map[string]struct{}{}
		for _, c := range snapshot.PresentNoteCandidates() {
			present[c.Path.String()] = struct{}{}
		}
		for _, p := range recovered {
			if _, ok := present[p]; ok {
				changedSet[p] = struct{}{}
			} else {
				deletedSet[p] = struct{}{}
			}
		}
	}
	for p := range changedSet {
		submitChanged = append(submitChanged, p)
	}
	for p := range deletedSet {
		submitDeleted = append(submitDeleted, p)
	}
	sort.Strings(submitChanged)
	sort.Strings(submitDeleted)
	return submitChanged, submitDeleted
}

func mergeCodeRefreshPaths(groups ...[]string) []string {
	seen := map[string]struct{}{}
	for _, group := range groups {
		for _, p := range group {
			if p != "" {
				seen[p] = struct{}{}
			}
		}
	}
	if len(seen) == 0 {
		return nil
	}
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func codeContextRefreshPaths(snapshot noteownership.Snapshot, full bool, recovered []string) []string {
	keep := snapshot.CodeKeepPaths()
	if full {
		out := make([]string, 0, len(keep))
		for _, p := range keep {
			out = append(out, p.String())
		}
		return out
	}
	if len(recovered) == 0 {
		return nil
	}
	keepSet := make(map[string]struct{}, len(keep))
	for _, p := range keep {
		keepSet[p.String()] = struct{}{}
	}
	var out []string
	for _, p := range recovered {
		if _, ok := keepSet[p]; ok {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

func collectCompletedDerivedWork(work []codeanchor.DerivedWork, embCfg, codeEmbCfg embeddings.Config, semanticResources *unifiedSemanticResources) []codeanchor.DerivedWork {
	completed := make([]codeanchor.DerivedWork, 0, len(work))
	for _, w := range work {
		switch w.Kind {
		case codeanchor.DerivedGraph:
			completed = append(completed, w)
		case codeanchor.DerivedNotes, codeanchor.DerivedOntology:
			if !embCfg.Enabled || semanticResources.noteSyncer != nil {
				completed = append(completed, w)
			}
		case codeanchor.DerivedCode:
			if !codeEmbCfg.Enabled || semanticResources.codeSyncer != nil {
				completed = append(completed, w)
			}
		}
	}
	return completed
}
