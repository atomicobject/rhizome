package web

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
)

var (
	errStaleItem          = errors.New("This note changed. Please reload it and try again.")
	errPreviewUnavailable = errors.New("Save the staged text edits on this note before editing its embedded rows, or reload and try again.")
)

// A #struct: path accompanies browser clicks, but only the separate Structural
// field makes the resolver prefer a fingerprint over an offset.
func namesItemByOffset(ref ontology.NodeRef) bool {
	return ref.Structural == "" && !strings.Contains(ref.NodeID, "#^") &&
		(ontology.NamesListItem(ref.NodeID) || ontology.NamesListItem(ref.Fragment))
}

func isPendingItemOp(ref ontology.NodeRef, op OntologyEditOp) bool {
	return namesItemByOffset(ref) ||
		strings.TrimSpace(op.Kind) == "ensureBlockID" && ontology.NamesListItem(ref.NodeID) && strings.TrimSpace(op.ID) == ""
}

func needsItemTargetResolution(session *ontologyEditSession, ref ontology.NodeRef, op OntologyEditOp) bool {
	return namesItemByOffset(ref) ||
		strings.TrimSpace(op.Kind) == "ensureBlockID" && ontology.NamesListItem(ref.NodeID) && !hasAcceptedEnsureBlockID(session, op)
}

func hasAcceptedEnsureBlockID(session *ontologyEditSession, op OntologyEditOp) bool {
	if session == nil || strings.TrimSpace(op.ID) == "" || strings.TrimSpace(op.Structural) == "" {
		return false
	}
	for _, staged := range session.Ops {
		if strings.TrimSpace(staged.Kind) == "ensureBlockID" &&
			staged.ID == op.ID &&
			staged.Path == op.Path &&
			staged.NodeID == op.NodeID &&
			staged.Structural == op.Structural &&
			staged.BlockID == op.BlockID {
			return true
		}
	}
	return false
}

// The browser derives the operation ID from the rendered item. Undo must
// replace the same staged field even if its offset or displayed text changed.
func retainStagedItemTarget(op *OntologyEditOp, ops []OntologyEditOp) {
	for _, staged := range ops {
		if staged.Kind == op.Kind && staged.Field == op.Field && staged.Structural == op.Structural && modifiedOpNotePath(staged) == modifiedOpNotePath(*op) {
			op.ID, op.Path, op.NodeID = staged.ID, staged.Path, staged.NodeID
			return
		}
	}
}

// An offset is valid only in the rendered source. A request can refer to disk
// or to a verified preview that preserves item order. Never try the offset in both.
type itemEditTargets struct {
	preview   *ontology.CommitPlan
	conflicts []ontology.ConflictReport
	staged    map[string]*stagedItems
}

type stagedItems struct {
	baseFingerprint string
	shown           *ontology.DocumentSnapshot
	currentIDs      map[string]string
}

func (targets *itemEditTargets) resolve(ctx context.Context, scope *noderead.Scope, schema *ontoschema.Schema, session *ontologyEditSession, ref ontology.NodeRef, op OntologyEditOp) (*ontology.NodeProjection, error) {
	expected := op.Expected
	if expected == nil || expected.SourceHash == "" && expected.RowRevision == "" {
		return nil, errStaleItem
	}
	note, err := scope.Projection(ctx, ontology.NodeRef{NotePath: ref.NotePath, Kind: ontology.NodeKindNote})
	if err != nil {
		return nil, err
	}
	if note == nil || note.Snapshot == nil {
		return nil, errStaleItem
	}
	current := note.Snapshot
	shown := current
	var ids map[string]string
	revision := expected.RowRevision
	if revision == "" {
		revision = expected.SourceHash
	}
	if revision != current.ContentFingerprint {
		staged, err := targets.stagedItems(ctx, session, current, op)
		if err != nil {
			return nil, err
		}
		if staged.shown.ContentFingerprint != revision && expected.RowRevision != "" && expected.SourceHash == "" {
			return targets.resolveRowPreviewWitness(schema, session, current, staged, ref, op, revision)
		}
		shown, ids = staged.shown, staged.currentIDs
	}
	if shown.ContentFingerprint != revision || expected.SourceHash != "" && (revision != expected.SourceHash || shown.Content != expected.SourceContent) {
		return nil, errStaleItem
	}
	item, err := resolveRenderedItemInSnapshot(shown, schema, ref)
	if err != nil {
		return nil, err
	}
	if ids != nil {
		return projectPairedItem(current, schema, ids[item.Ref.NodeID])
	}
	return ontology.ProjectNodeFromSnapshot(current, schema, item.Ref)
}

func resolveRenderedItemInSnapshot(shown *ontology.DocumentSnapshot, schema *ontoschema.Schema, ref ontology.NodeRef) (*ontology.NodeProjection, error) {
	// Resolve the rendered position first. Identical preview rows can share
	// a fingerprint even though they map back to distinct durable items.
	locator := ref
	locator.Structural = ""
	item, err := ontology.ProjectNodeFromSnapshot(shown, schema, locator)
	if err != nil || ref.NodeID != "" && ref.NodeID != item.Ref.NodeID ||
		ref.Structural != "" && !matchesRenderedTarget(ref, item.Ref) {
		return nil, errStaleItem
	}
	if fingerprint, ok := strings.CutPrefix(ref.Fragment, "struct:"); ok && fingerprint != item.Ref.Structural {
		return nil, errStaleItem
	}
	return item, nil
}

func matchesRenderedTarget(ref, resolved ontology.NodeRef) bool {
	if ref.Structural != resolved.Structural {
		return false
	}
	if ref.NodeID != "" {
		return ref.NodeID == resolved.NodeID
	}
	return !ontology.NamesListItem(ref.Fragment) || ref.Fragment == resolved.Fragment
}

func needsPreviewTarget(session *ontologyEditSession, ref ontology.NodeRef) bool {
	if session == nil || ref.Kind == ontology.NodeKindNote || ref.Structural == "" || strings.Contains(ref.NodeID, "#^") || strings.HasPrefix(ref.Fragment, "^") {
		return false
	}
	return slices.ContainsFunc(session.Ops, func(op OntologyEditOp) bool {
		return modifiedOpNotePath(op) == ref.NotePath
	})
}

// Without a row revision, a fingerprint at a new offset can be a stale
// click on a sibling. Never resolve the same rendered address two ways.
func (targets *itemEditTargets) resolveUnversioned(ctx context.Context, session *ontologyEditSession, schema *ontoschema.Schema, disk *ontology.NodeProjection, ref ontology.NodeRef) (*ontology.NodeProjection, error) {
	if disk.Snapshot == nil {
		return nil, errStaleItem
	}
	onDisk := matchesRenderedTarget(ref, disk.Ref)
	staged, err := targets.stagedItems(ctx, session, disk.Snapshot, OntologyEditOp{})
	if err != nil {
		if errors.Is(err, errPreviewUnavailable) && onDisk {
			return disk, nil
		}
		return nil, err
	}
	locator := ref
	locator.Structural = ""
	shown, err := ontology.ProjectNodeFromSnapshot(staged.shown, schema, locator)
	if err != nil || !matchesRenderedTarget(ref, shown.Ref) {
		if onDisk {
			return disk, nil
		}
		return nil, errStaleItem
	}
	original := staged.currentIDs[shown.Ref.NodeID]
	if onDisk && original == disk.Ref.NodeID {
		return disk, nil
	}
	if onDisk || original == disk.Ref.NodeID {
		return nil, errStaleItem
	}
	// A rename can take a sibling's old title. Only an exact, unique
	// preview ref can identify the renamed item for an undo.
	unique, err := ontology.ProjectNodeFromSnapshot(staged.shown, schema, ref)
	if err != nil || unique.Ref.NodeID != shown.Ref.NodeID {
		return nil, errStaleItem
	}
	return projectPairedItem(disk.Snapshot, schema, original)
}

func projectPairedItem(current *ontology.DocumentSnapshot, schema *ontoschema.Schema, id string) (*ontology.NodeProjection, error) {
	if id == "" {
		return nil, errStaleItem
	}
	item, err := ontology.ProjectNodeFromSnapshot(current, schema, ontology.NodeRef{
		NotePath: current.NotePath, NodeID: id, Kind: ontology.NodeKindEmbedded,
	})
	if err != nil {
		return nil, err
	}
	// The durable identity must resolve uniquely, even when an offset was exact.
	return ontology.ProjectNodeFromSnapshot(current, schema, item.Ref)
}

func (targets *itemEditTargets) stagedItems(ctx context.Context, session *ontologyEditSession, current *ontology.DocumentSnapshot, incoming OntologyEditOp) (*stagedItems, error) {
	path := current.NotePath
	link := strings.TrimSpace(incoming.Kind) == "ensureBlockID"
	if items := targets.staged[path]; !link && items != nil {
		return items, nil
	}
	if session == nil || session.Editor == nil {
		return nil, errStaleItem
	}
	var priorSource bool
	addedIDs := make(map[string]bool)
	for _, op := range session.Ops {
		if modifiedOpNotePath(op) != path || isOntologyFieldEdit(op) {
			continue
		}
		if strings.TrimSpace(op.Kind) != "ensureBlockID" {
			return nil, errPreviewUnavailable
		}
		if id := strings.TrimPrefix(strings.TrimSpace(op.BlockID), "^"); id != "" {
			addedIDs[id] = true
		}
		if link && incoming.Expected != nil && op.Expected != nil && op.Expected.SourceHash == incoming.Expected.SourceHash {
			priorSource = true
		}
	}
	if targets.preview == nil {
		plan, conflicts, err := session.Editor.PreviewCurrent(ctx)
		if err != nil {
			return nil, err
		}
		targets.preview = &plan
		targets.conflicts = conflicts
		targets.staged = make(map[string]*stagedItems)
	}
	if slices.ContainsFunc(targets.conflicts, func(c ontology.ConflictReport) bool { return c.NotePath == path }) {
		return nil, errPreviewUnavailable
	}
	for _, file := range targets.preview.Files {
		if file.NotePath != path || file.CurrentFingerprint != current.ContentFingerprint {
			continue
		}
		content := file.UpdatedContentPreview
		// Two fixes can come from the same page before the first one refreshes it.
		if priorSource && file.BaseFingerprint == file.CurrentFingerprint {
			content = incoming.Expected.SourceContent
		}
		shown, err := buildMarkdownDocumentSnapshotCompat(path, content, time.Time{})
		if err != nil || len(shown.SourceSpans) != len(current.SourceSpans) {
			return nil, errStaleItem
		}
		// Field edits preserve source order. Check the whole parent relation
		// as we pair spans, since edits can also change Markdown structure.
		ids := make(map[string]string, len(shown.SourceSpans))
		for i, span := range shown.SourceSpans {
			base := current.SourceSpans[i]
			if span.Shape != base.Shape || ids[span.ParentID] != base.ParentID {
				return nil, errStaleItem
			}
			if span.BlockID != base.BlockID && (base.BlockID != "" || !addedIDs[span.BlockID]) {
				return nil, errStaleItem
			}
			ids[span.ID] = base.ID
		}
		items := &stagedItems{
			baseFingerprint: current.ContentFingerprint,
			shown:           shown,
			currentIDs:      ids,
		}
		if !link {
			targets.staged[path] = items
		}
		return items, nil
	}
	return nil, errStaleItem
}

// matchesAcceptedSessionOp recognizes an unchanged resend of an operation the
// session already accepted (e.g. Keep mine, discarding another note, or flush).
func matchesAcceptedSessionOp(session *ontologyEditSession, op OntologyEditOp) bool {
	if session == nil || strings.TrimSpace(op.ID) == "" || strings.TrimSpace(op.NodeID) == "" || strings.TrimSpace(op.Structural) == "" {
		return false
	}
	for _, staged := range session.Ops {
		if staged.ID == op.ID &&
			staged.Kind == op.Kind &&
			staged.Field == op.Field &&
			staged.Path == op.Path &&
			staged.NodeID == op.NodeID &&
			staged.Structural == op.Structural &&
			sameOntologyFieldValue(staged, op) {
			return true
		}
	}
	return false
}

func (s *Server) projectOntologyEditOpFromSessionLocked(ctx context.Context, defs *ontologyDefinitions, session *ontologyEditSession, op OntologyEditOp) (*ontology.NodeProjection, []ontology.PreviewRefLineage, *noderead.Scope, error) {
	if session == nil || defs == nil || defs.schema == nil {
		return nil, nil, nil, fmt.Errorf("edit session preview is unavailable")
	}
	ref, err := ontologyNodeRefFromOp(op)
	if err != nil {
		return nil, nil, nil, err
	}
	if session.Editor == nil {
		return nil, nil, nil, fmt.Errorf("edit session preview is unavailable")
	}
	plan, lineage, err := session.Editor.PreviewWithRefLineage(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	overlay := s.markdownReadOverlayFromCommitPlan(plan, OntologyEditSessionStatusDirty, false)
	if overlay == nil {
		return nil, nil, nil, fmt.Errorf("edit session preview does not include %s", ref.NotePath)
	}
	scope := s.nodeReadScopeWithOverlay(ctx, defs, overlay)
	projection, err := scope.Projection(ctx, ref)
	if err == nil && (projection == nil || projection.Ref.IsZero()) {
		err = fmt.Errorf("edit session preview did not resolve %s", ref.String())
	}
	return projection, lineage, scope, err
}

func matchingSessionBaseRef(lineage []ontology.PreviewRefLineage, requested, current ontology.NodeRef) (ontology.NodeRef, bool) {
	var match ontology.NodeRef
	for _, entry := range lineage {
		candidate := entry.Original
		preview := entry.Preview
		// A heading locator parses as a section even when its schema type
		// projects as embedded. Match the original and rendered kinds separately.
		if candidate.NotePath != current.NotePath || candidate.Kind != requested.Kind ||
			preview.NotePath != current.NotePath || preview.Kind != current.Kind || preview.NodeID != current.NodeID ||
			strings.TrimSpace(preview.Structural) == "" || preview.Structural != current.Structural {
			continue
		}
		if match.NotePath != "" && (match.NodeID != candidate.NodeID || match.Structural != candidate.Structural || match.Fragment != candidate.Fragment) {
			return ontology.NodeRef{}, false
		}
		match = candidate
	}
	return match, match.NotePath != ""
}
