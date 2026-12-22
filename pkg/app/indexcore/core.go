// Package indexcore publishes structural indexes for batch and live callers.
// Callers hold one indexing lease across Discover and Publish. Provider-backed
// derived work belongs to their executor and never runs inside this package.
package indexcore

import (
	"context"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/codeintel"
	"github.com/atomicobject/rhizome/pkg/app/indexwriter"
	"github.com/atomicobject/rhizome/pkg/app/noteownership"
	"github.com/atomicobject/rhizome/pkg/noteformat"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/paths"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/notediscovery"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

type Request struct {
	VaultDefinition obsidian.VaultDefinition
	CodeConfig      anchors.Config
	// Hashes certify the applied snapshot only after complete publication.
	ParserConfigHash string
	ScopeConfigHash  string
	NoteMetadata     notemeta.Indexer
	// Nil discovers the complete vault. A nonnil empty slice is a no-op.
	Paths          []paths.RelPath
	ForceMetadata  bool
	ForceOntology  bool
	ForceFullScope bool
	// DueDerivedWorkOnly enforces retry_at <= now when loading pre-existing
	// ready derived work (in addition to the unconditional ready=1 and no
	// unready-sibling guards). Automatic boot catch-up sets this so delayed
	// backoff tickets are not retried or acknowledged early.
	DueDerivedWorkOnly bool
}

type Writer interface {
	codeintel.WriteQueue
	SubmitOwnershipTransitions(context.Context, []sqlite.OwnershipTransition) (sqlite.OwnershipTransitionResult, error)
	SubmitNoteMetadataDelta(context.Context, sqlite.NoteMetadataDelta) error
	SubmitOntologyDelta(context.Context, sqlite.OntologyDelta) error
	SubmitOntologyNodeReadModel(context.Context, readmodel.NodeReadModel) error
	SubmitStructuralFinalize(context.Context, indexwriter.StructuralFinalize) error
	SubmitDerivedDirty(context.Context, []anchors.DerivedScope) ([]anchors.DerivedWork, error)
	SubmitActivateDerived(context.Context, []anchors.DerivedWork) error
	AcknowledgeOwnershipReconciliation(context.Context, int64) error
	FlushAndWait(context.Context) error
	SubmitMaintenance(context.Context, func(context.Context) error) error
}

type PublishOptions struct {
	// BeforeIngest lets a batch adapter attach bounded progress/streaming work
	// once the sealed destination set is known.
	BeforeIngest                 func(codeFiles, noteFiles int) *codeintel.ProgressCallbacks
	AfterPreparedOwnershipCommit func(context.Context) error
}

type Discovery struct {
	Snapshot          noteownership.Snapshot
	Reconciliation    *noteownership.ReconciliationTracker
	CodeRoots         []paths.AbsPath
	FullDiscovery     bool
	Recovery          bool
	scopedRecovery    bool
	interrupted       []string
	staleCallers      []string
	GraphRecovery     bool
	CodeRecovery      bool
	NotesRecovery     bool
	OntologyRecovery  bool
	input             noteownership.DiscoveryInput
	baseline          notemeta.PublishedBaseline
	baselineCaptured  bool
	affected          map[string]struct{}
	codeDocLinkRescan map[string]struct{}
	retiredRoots      map[string]sqlite.OntologyPublishedRoot
	persistedNotes    []paths.NotePath
	hasPersistedCode  bool
	noop              bool
}

type Result struct {
	Snapshot        noteownership.Snapshot
	Reconciliation  *noteownership.ReconciliationTracker
	Code            codeintel.IndexResult
	Notes           codeintel.NoteIngestResult
	CodeRetirements []string
	Ontology        *ontology.SyncResult
	FullDiscovery   bool
	// StructuralGeneration is the exact committed ownership generation. The
	// shared publisher acknowledges it after structural durability and activation.
	StructuralGeneration      int64
	DerivedWork               []anchors.DerivedWork
	ImpactedCodeContextPaths  []string
	CodeContextGlobalFallback bool
}

// MarkdownPaths includes persisted notes outside a scoped discovery.
func (d Discovery) MarkdownPaths() []paths.NotePath {
	var result []paths.NotePath
	for _, path := range d.CompleteNotePaths() {
		if provider, ok := d.input.Registry.ProviderForPath(paths.RelPath(path)); ok && provider.Descriptor().ID == noteownership.MarkdownFormatID {
			result = append(result, path)
		}
	}
	return result
}
func (d Discovery) CodeKeepPaths() []paths.CodePath { return d.Snapshot.CodeKeepPaths() }
func (d Discovery) CompleteNotePaths() []paths.NotePath {
	set := make(map[string]struct{})
	if !d.FullDiscovery {
		for _, p := range d.persistedNotes {
			set[p.String()] = struct{}{}
		}
	}
	for _, c := range d.Snapshot.Candidates() {
		if c.Present && c.Owner == notediscovery.Note {
			set[c.Path.String()] = struct{}{}
		} else {
			delete(set, c.Path.String())
		}
	}
	strings := sortedSet(set)
	result := make([]paths.NotePath, len(strings))
	for i, p := range strings {
		result[i] = paths.NotePath(p)
	}
	return result
}

func (d *Discovery) observe(result sqlite.OwnershipTransitionResult) (bool, error) {
	if err := d.Reconciliation.Observe(result); err != nil {
		return false, err
	}
	if len(result.RetiredOntologyRoots) > 0 {
		if d.retiredRoots == nil {
			d.retiredRoots = make(map[string]sqlite.OntologyPublishedRoot, len(result.RetiredOntologyRoots))
		}
		for _, root := range result.RetiredOntologyRoots {
			if _, exists := d.retiredRoots[root.NotePath]; !exists {
				d.retiredRoots[root.NotePath] = root
			}
		}
	}
	return d.mergeObservedPaths(result.TransitionedPaths, d.Reconciliation.AffectedSourcePaths()), nil
}

func (d Discovery) retiredOntologyRoots() []sqlite.OntologyPublishedRoot {
	if len(d.retiredRoots) == 0 {
		return nil
	}
	out := make([]sqlite.OntologyPublishedRoot, 0, len(d.retiredRoots))
	for _, root := range d.retiredRoots {
		out = append(out, root)
	}
	return out
}

func sealedSources(snapshot noteownership.Snapshot, plan noteownership.TransitionPlan) map[paths.NotePath]noteformat.AuthoredSource {
	sources := map[paths.NotePath]noteformat.AuthoredSource{}
	for _, c := range snapshot.PresentNoteCandidates() {
		p := paths.NotePath(c.Path)
		if source, ok := plan.Source(p); ok {
			sources[p] = source
		}
	}
	return sources
}

func (d Discovery) observationPaths(fullScope bool) map[string]struct{} {
	observed := map[string]struct{}{}
	for p := range d.affected {
		observed[p] = struct{}{}
	}
	if d.FullDiscovery && fullScope {
		for _, c := range d.Snapshot.PresentNoteCandidates() {
			observed[c.Path.String()] = struct{}{}
		}
	}
	return observed
}
