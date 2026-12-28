package web

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
)

var errStaleItem = errors.New("This note changed. Please reload it and try again.")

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
	preview *ontology.CommitPlan
	staged  map[string]*stagedItems
}

type stagedItems struct {
	shown      *ontology.DocumentSnapshot
	currentIDs map[string]string
}

func (targets *itemEditTargets) resolve(ctx context.Context, scope *noderead.Scope, schema *ontoschema.Schema, session *ontologyEditSession, ref ontology.NodeRef, op OntologyEditOp) (*ontology.NodeProjection, error) {
	expected := op.Expected
	if expected == nil || expected.SourceHash == "" {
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
	if expected.SourceHash != current.ContentFingerprint {
		staged, err := targets.stagedItems(ctx, session, current, op)
		if err != nil {
			return nil, err
		}
		shown, ids = staged.shown, staged.currentIDs
	}
	if shown.ContentFingerprint != expected.SourceHash || shown.Content != expected.SourceContent {
		return nil, errStaleItem
	}
	item, err := ontology.ProjectNodeFromSnapshot(shown, schema, ref)
	if err != nil || ref.NodeID != "" && ref.NodeID != item.Ref.NodeID {
		return nil, errStaleItem
	}
	if fingerprint, ok := strings.CutPrefix(ref.Fragment, "struct:"); ok && fingerprint != item.Ref.Structural {
		return nil, errStaleItem
	}
	if ids != nil {
		item, err = ontology.ProjectNodeFromSnapshot(current, schema, ontology.NodeRef{
			NotePath: ref.NotePath, NodeID: ids[item.Ref.NodeID], Kind: ontology.NodeKindEmbedded,
		})
		if err != nil {
			return nil, err
		}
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
			return nil, errStaleItem
		}
		if id := strings.TrimPrefix(strings.TrimSpace(op.BlockID), "^"); id != "" {
			addedIDs[id] = true
		}
		if link && op.Expected != nil && op.Expected.SourceHash == incoming.Expected.SourceHash {
			priorSource = true
		}
	}
	if targets.preview == nil {
		plan, conflicts, err := session.Editor.PreviewCurrent(ctx)
		if err != nil {
			return nil, err
		}
		if len(conflicts) != 0 {
			return nil, errStaleItem
		}
		targets.preview = &plan
		targets.staged = make(map[string]*stagedItems)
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
		items := &stagedItems{shown: shown, currentIDs: ids}
		if !link {
			targets.staged[path] = items
		}
		return items, nil
	}
	return nil, errStaleItem
}
