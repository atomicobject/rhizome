package indexing

import (
	"context"
	"sort"

	codeanchor "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/bootstrap/lane"
	"github.com/atomicobject/rhizome/pkg/app/noteownership"
	"github.com/atomicobject/rhizome/pkg/embeddings"
)

type unifiedDerivedScope struct {
	notesGlobal    bool
	ontologyGlobal bool
	codeGlobal     bool
	graphNeeded    bool
	notePaths      []string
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
				noteSet[w.Path] = struct{}{}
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
	for p := range codeSet {
		scope.codePaths = append(scope.codePaths, p)
	}
	sort.Strings(scope.notePaths)
	sort.Strings(scope.codePaths)
	return scope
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

func isAutomaticBootCatchUp(ctx context.Context) bool {
	kind, ok := lane.JobKindFromContext(ctx)
	return ok && kind == lane.KindBootCatchUp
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
