package indexcore

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	anchors "github.com/atomicobject/rhizome/pkg/anchors"
	"github.com/atomicobject/rhizome/pkg/app/noteownership"
	"github.com/atomicobject/rhizome/pkg/notemeta"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/paths"
	sqlite "github.com/atomicobject/rhizome/pkg/store"
	"github.com/atomicobject/rhizome/pkg/vault/notediscovery"
	"github.com/atomicobject/rhizome/pkg/vault/obsidian"
)

const maxInPlaceRefreshBatch = 64

func (d Discovery) inPlaceCandidates(request Request, plan noteownership.TransitionPlan) []string {
	if d.FullDiscovery || request.ForceOntology {
		return nil
	}
	// An editor save can also report its vanished temporary file. Discovery
	// includes it as a candidate only if it previously had an owner.
	candidates := d.Snapshot.Candidates()
	if len(candidates) == 0 || len(candidates) > maxInPlaceRefreshBatch {
		return nil
	}
	out := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		if candidate.Owner != notediscovery.Note || candidate.PreviousOwner != notediscovery.Note ||
			candidate.Provider != noteownership.MarkdownFormatID {
			return nil
		}
		if _, ok := plan.Source(paths.NotePath(candidate.Path)); !ok {
			return nil
		}
		out = append(out, candidate.Path.String())
	}
	sort.Strings(out)
	return out
}

// inPlaceRefresh replaces the rows of edited notes without retiring them, so
// links from unedited notes stay published. The zero value means the batch needs
// the ownership transition instead: a path, alias, provider or format changed, or
// a type changed along with a title, heading, block ID or link.
type inPlaceRefresh struct {
	paths       []string
	relinked    []string // other notes that gained or lost a link
	redisplayed []string // edited notes whose title, fragment targets or links changed
	metadata    *notemeta.MetadataDelta
	transitions []sqlite.OwnershipTransition
}

func prepareInPlaceNoteRefreshBatch(ctx context.Context, request Request, store *sqlite.Store, baseline notemeta.PublishedBaseline, preparation notemeta.PublishedMetadataPreparation, candidatePaths []string) (inPlaceRefresh, error) {
	var none inPlaceRefresh
	transitions, err := preparation.OwnershipTransitions(time.Now().Unix())
	if err != nil {
		return none, err
	}
	if len(transitions) != len(candidatePaths) {
		return none, nil
	}
	for i, t := range transitions {
		if t.Path != candidatePaths[i] || t.Note == nil || t.Note.Status != sqlite.NoteProjectionStatusCurrent {
			return none, nil
		}
	}
	rows, err := store.CurrentNoteMetadataRowsByPaths(ctx, candidatePaths)
	if err != nil {
		return none, err
	}
	for _, t := range transitions {
		prior, ok := rows[t.Path]
		if !ok || prior.Projection.Status != sqlite.NoteProjectionStatusCurrent || prior.ContentHash != prior.Projection.SourceContentHash ||
			prior.FormatID != t.Note.FormatID || prior.Projection.ProviderVersion != t.Note.ProviderVersion ||
			prior.Projection.ProjectionVersion != t.Note.ProjectionVersion {
			return none, nil
		}
	}
	delta, full, err := request.NoteMetadata.BuildPublishedInPlaceMetadataDeltaFromPreparation(ctx, request.VaultDefinition, store, baseline, preparation)
	if err != nil || full || delta == nil || len(delta.Notes) != len(candidatePaths) || len(delta.DeletedPaths) > 0 {
		return none, err
	}
	deltaPaths := make([]string, len(delta.Notes))
	for i, n := range delta.Notes {
		deltaPaths[i] = n.Path
	}
	sort.Strings(deltaPaths)
	if !slices.Equal(deltaPaths, candidatePaths) {
		return none, nil
	}
	relinked, linkers, err := relinkedNotes(ctx, store, candidatePaths, delta)
	if err != nil {
		return none, err
	}
	targets, err := store.CurrentNoteFragmentTargets(ctx, candidatePaths, "", "")
	if err != nil {
		return none, err
	}
	before, after := fragmentTargets(targets), fragmentTargets(delta.FragmentTargets)
	redisplayed := linkers
	for _, n := range delta.Notes {
		if n.Title != rows[n.Path].Title || !slices.Equal(before[n.Path], after[n.Path]) {
			redisplayed = append(redisplayed, n.Path)
		}
	}
	// A section link picks among its candidates by type, and the graph has no edge
	// for one it could not settle. The ownership transition also rebuilds the
	// neighbors' neighbors, which reaches those sections.
	if len(redisplayed) > 0 {
		retyped, err := ontology.NoteTypesChange(ctx, store, request.VaultDefinition.BasePath(), preparation.SourceFacts())
		if err != nil || retyped {
			return none, err
		}
	}
	for i := range transitions {
		transitions[i].RefreshInPlace = true
	}
	return inPlaceRefresh{paths: candidatePaths, relinked: relinked, redisplayed: redisplayed, metadata: delta, transitions: transitions}, nil
}

// relinkedNotes lists the notes outside candidatePaths that the delta adds or
// removes a link to, whose published backlinks change with it, and the edited
// notes that hold those links.
func relinkedNotes(ctx context.Context, store *sqlite.Store, candidatePaths []string, delta *notemeta.MetadataDelta) (relinked, linkers []string, err error) {
	prior, err := store.GraphDocNoteEdgesBySources(ctx, candidatePaths)
	if err != nil {
		return nil, nil, err
	}
	type link struct{ src, dst string }
	before, after := make(map[link]bool, len(prior)), make(map[link]bool, len(prior))
	for _, edge := range prior {
		before[link{edge.SrcPath, edge.DstPath}] = true
	}
	for _, edge := range delta.WikilinkEdges {
		if edge.Kind == sqlite.GraphDocEdgeKindWikilink {
			after[link{edge.SrcPath, edge.DstPath}] = true
		}
	}
	changed, sources := map[string]struct{}{}, map[string]struct{}{}
	for l := range before {
		if !after[l] {
			changed[l.dst], sources[l.src] = struct{}{}, struct{}{}
		}
	}
	for l := range after {
		if !before[l] {
			changed[l.dst], sources[l.src] = struct{}{}, struct{}{}
		}
	}
	for _, path := range candidatePaths {
		delete(changed, path)
	}
	return sortedSet(changed), sortedSet(sources), nil
}

func fragmentTargets(rows []sqlite.NoteFragmentTargetRow) map[string][]string {
	out := map[string][]string{}
	for _, row := range rows {
		out[row.NotePath] = append(out[row.NotePath], fmt.Sprintf("%s %d %q", row.Kind, row.Ordinal, row.Target))
	}
	for _, targets := range out {
		sort.Strings(targets)
	}
	return out
}

func (r inPlaceRefresh) syncOntology(ctx context.Context, request Request, d Discovery, store *sqlite.Store, queue ontology.DeltaWriteQueue, changed, deleted []string) (*ontology.SyncResult, error) {
	if len(r.paths) > 0 && slices.Equal(changed, r.paths) && len(deleted) == 0 {
		return ontology.SyncPublishedNoteEdits(ctx, request.NoteMetadata, request.VaultDefinition, &obsidian.Note{}, store, queue, r.paths, r.relinked)
	}
	return ontology.SyncPublishedPathsWithOptions(ctx, request.NoteMetadata, request.VaultDefinition, &obsidian.Note{}, store, queue, changed, deleted, ontology.SyncOptions{
		RetiredRoots: d.retiredOntologyRoots(),
		ForceRebind:  d.Recovery,
	})
}

// reportReferencingNotes adds the notes that link to or from a redisplayed
// note, by any link or typed relation. They can display its title and content,
// so open views of them must refresh, though their rows are unchanged.
func (r inPlaceRefresh) reportReferencingNotes(ctx context.Context, store *sqlite.Store, result *Result) error {
	if len(r.redisplayed) == 0 {
		return nil
	}
	links, err := store.GraphDocEdgesWithConfidenceForPaths(ctx, r.redisplayed)
	if err != nil {
		return err
	}
	relations, err := store.OntologyEdgesForPaths(ctx, r.redisplayed, false, "", 0)
	if err != nil {
		return err
	}
	referencing, err := store.OntologyNodeLinkDependencySources(ctx, r.redisplayed, nil)
	if err != nil {
		return err
	}
	for _, link := range links {
		if link.Kind == sqlite.GraphDocEdgeKindWikilink || link.Kind == sqlite.GraphDocEdgeKindMarkdownLink || strings.HasPrefix(link.Kind, "note_link:") {
			referencing = append(referencing, link.SrcPath, link.DstPath)
		}
	}
	for _, relation := range relations {
		referencing = append(referencing, relation.SrcPath, relation.DstPath)
	}
	result.Notes.ChangedPaths = mergePaths(result.Notes.ChangedPaths, referencing)
	return nil
}

// ontologyDeltaDirtyMarker wraps Writer as an ontology.DeltaWriteQueue so any
// ontology-reassessed dependents (or an unexpected ontology rebuild) have their
// DerivedOntology/DerivedGraph dirty tickets recorded write-ahead BEFORE
// SubmitOntologyDelta mutates ontology rows.
type ontologyDeltaDirtyMarker struct {
	store                *sqlite.Store
	writer               Writer
	request              Request
	known                map[string]struct{}
	tickets              map[anchors.DerivedScope]anchors.DerivedWork
	markedOntologyGlobal *bool
	extraChanged         []string
}

func newOntologyDeltaDirtyMarker(
	store *sqlite.Store,
	writer Writer,
	request Request,
	changedPaths, deletedPaths []string,
	tickets map[anchors.DerivedScope]anchors.DerivedWork,
	markedOntologyGlobal *bool,
) *ontologyDeltaDirtyMarker {
	known := make(map[string]struct{}, len(changedPaths)+len(deletedPaths))
	for _, p := range changedPaths {
		known[p] = struct{}{}
	}
	for _, p := range deletedPaths {
		known[p] = struct{}{}
	}
	return &ontologyDeltaDirtyMarker{
		store:                store,
		writer:               writer,
		request:              request,
		known:                known,
		tickets:              tickets,
		markedOntologyGlobal: markedOntologyGlobal,
	}
}

func isEmptySchemaResetDelta(delta sqlite.OntologyDelta) bool {
	return delta.SchemaState == nil &&
		len(delta.ReadModels) == 0 &&
		len(delta.Assessments) == 0 &&
		len(delta.NoteStates) == 0 &&
		len(delta.NoteTypes) == 0 &&
		len(delta.Edges) == 0 &&
		len(delta.TypePolicies) == 0 &&
		len(delta.ReplacePaths) == 0 &&
		len(delta.DeletePaths) == 0
}

func (m *ontologyDeltaDirtyMarker) SubmitOntologyDelta(ctx context.Context, delta sqlite.OntologyDelta) error {
	fullReplace := delta.FullRebuild
	if !fullReplace {
		for _, rm := range delta.ReadModels {
			if rm.FullReplace {
				fullReplace = true
				break
			}
		}
	}
	if fullReplace {
		promoteGlobal := true
		if isEmptySchemaResetDelta(delta) && m.store != nil {
			state, err := m.store.GetOntologySchemaState(ctx)
			if err != nil {
				return fmt.Errorf("read ontology schema state before reset: %w", err)
			}
			promoteGlobal = state.Ready || state.LoadedAt != 0 || strings.TrimSpace(state.SchemaHash) != ""
		}
		if promoteGlobal && !*m.markedOntologyGlobal {
			scopes := []anchors.DerivedScope{{Kind: anchors.DerivedOntology}}
			if _, ok := m.tickets[anchors.DerivedScope{Kind: anchors.DerivedGraph}]; !ok {
				scopes = append(scopes, anchors.DerivedScope{Kind: anchors.DerivedGraph})
			}
			work, err := m.writer.SubmitDerivedDirty(ctx, scopes)
			if err != nil {
				return fmt.Errorf("mark rebuilt ontology derived obligations: %w", err)
			}
			for _, w := range work {
				m.tickets[w.DerivedScope] = w
			}
			*m.markedOntologyGlobal = true
		}
		return m.writer.SubmitOntologyDelta(ctx, delta)
	}

	var extraChanged, extraDirty []string
	seenDirty := map[string]struct{}{}
	addDirty := func(p string) {
		if p == "" {
			return
		}
		if _, ok := m.known[p]; ok {
			return
		}
		if _, dup := seenDirty[p]; dup {
			return
		}
		seenDirty[p] = struct{}{}
		extraDirty = append(extraDirty, p)
	}
	for _, p := range delta.ReplacePaths {
		if p == "" {
			continue
		}
		if _, ok := m.known[p]; !ok {
			extraChanged = append(extraChanged, p)
			addDirty(p)
		}
	}
	for _, p := range delta.DeletePaths {
		addDirty(p)
	}
	for _, rm := range delta.ReadModels {
		for _, p := range rm.NotePaths {
			addDirty(p)
		}
	}
	if len(extraDirty) > 0 && !*m.markedOntologyGlobal {
		sort.Strings(extraDirty)
		scopes := make([]anchors.DerivedScope, 0, len(extraDirty)+1)
		if _, ok := m.tickets[anchors.DerivedScope{Kind: anchors.DerivedGraph}]; !ok {
			scopes = append(scopes, anchors.DerivedScope{Kind: anchors.DerivedGraph})
		}
		for _, p := range extraDirty {
			scopes = append(scopes, anchors.DerivedScope{Kind: anchors.DerivedOntology, Path: p})
		}
		work, err := m.writer.SubmitDerivedDirty(ctx, scopes)
		if err != nil {
			return fmt.Errorf("mark dependent ontology derived obligations: %w", err)
		}
		for _, w := range work {
			m.tickets[w.DerivedScope] = w
		}
	}
	if len(extraChanged) > 0 {
		m.extraChanged = mergePaths(m.extraChanged, extraChanged)
	}
	return m.writer.SubmitOntologyDelta(ctx, delta)
}

func (m *ontologyDeltaDirtyMarker) applyChangedPaths(result *Result) {
	if result == nil || m.request.ForceOntology || len(m.extraChanged) == 0 {
		return
	}
	result.Notes.ChangedPaths = mergePaths(result.Notes.ChangedPaths, m.extraChanged)
}
