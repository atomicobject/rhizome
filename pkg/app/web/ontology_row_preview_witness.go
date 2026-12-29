package web

import (
	"context"
	"slices"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
)

const maxRowPreviewWitnessesPerNote = 8

type noteRowPreviewWitnesses struct {
	BaseFingerprint string
	BaseNodeID      string
	Entries         []rowPreviewWitnessEntry
}

type rowPreviewWitnessEntry struct {
	Revision         string
	Shown            *ontology.DocumentSnapshot
	CurrentIDs       map[string]string
	NoteOpsPrefixLen int
}

func (targets *itemEditTargets) resolveRowPreviewWitness(
	schema *ontoschema.Schema,
	session *ontologyEditSession,
	current *ontology.DocumentSnapshot,
	staged *stagedItems,
	ref ontology.NodeRef,
	op OntologyEditOp,
	revision string,
) (*ontology.NodeProjection, error) {
	if session == nil || current == nil || staged == nil || staged.shown == nil || !isOntologyFieldEdit(op) {
		return nil, errStaleItem
	}
	witness := session.RowPreviewWitnesses[ref.NotePath]
	if witness == nil || witness.BaseFingerprint != current.ContentFingerprint || witness.BaseNodeID == "" {
		return nil, errStaleItem
	}
	if !noteHasFieldOnlyOps(session.Ops, ref.NotePath) {
		return nil, errStaleItem
	}
	noteOps := noteOpsForPath(session.Ops, ref.NotePath)
	var entry *rowPreviewWitnessEntry
	for i := len(witness.Entries) - 1; i >= 0; i-- {
		if witness.Entries[i].Revision == revision {
			entry = &witness.Entries[i]
			break
		}
	}
	if entry == nil || entry.Shown == nil || entry.Shown.ContentFingerprint != revision || entry.NoteOpsPrefixLen > len(noteOps) {
		return nil, errStaleItem
	}
	laterOps := noteOps[entry.NoteOpsPrefixLen:]
	for _, later := range laterOps {
		if !isOntologyFieldEdit(later) || strings.TrimSpace(later.NodeID) != witness.BaseNodeID {
			return nil, errStaleItem
		}
	}
	beforeItem, err := resolveRenderedItemInSnapshot(entry.Shown, schema, ref)
	if err != nil {
		return nil, errStaleItem
	}
	baseID := entry.CurrentIDs[beforeItem.Ref.NodeID]
	if baseID == "" || baseID != witness.BaseNodeID {
		return nil, errStaleItem
	}
	baseProjection, err := projectPairedItem(current, schema, baseID)
	if err != nil {
		return nil, err
	}
	currItem, err := projectCurrentPreviewItem(staged, schema, baseID)
	if err != nil {
		return nil, errStaleItem
	}
	if beforeItem.Type == nil || currItem.Type == nil || beforeItem.Type.Name != currItem.Type.Name {
		return nil, errStaleItem
	}
	probe := op
	probe.Path, probe.NodeID, probe.Structural = baseProjection.Ref.String(), baseProjection.Ref.NodeID, baseProjection.Ref.Structural
	for _, later := range laterOps {
		if mayWriteSameField(later, probe) {
			return nil, errStaleItem
		}
	}
	fieldName := strings.TrimSpace(op.Field)
	if !projectedFieldUnchanged(beforeItem, currItem, fieldName) {
		return nil, errStaleItem
	}
	if op.Expected != nil && op.Expected.Field != nil {
		expectedValues, expectedKind, err := ontologyEditFieldValues(OntologyEditOp{FieldValue: op.Expected.Field})
		if err != nil ||
			!ontology.ProjectedFieldMatchesExpected(beforeItem, fieldName, expectedKind, expectedValues) ||
			!ontology.ProjectedFieldMatchesExpected(currItem, fieldName, expectedKind, expectedValues) {
			return nil, errStaleItem
		}
	}
	return baseProjection, nil
}

func projectCurrentPreviewItem(staged *stagedItems, schema *ontoschema.Schema, baseID string) (*ontology.NodeProjection, error) {
	if staged == nil || staged.shown == nil || baseID == "" {
		return nil, errStaleItem
	}
	var previewID string
	for shownID, pairedBaseID := range staged.currentIDs {
		if pairedBaseID != baseID {
			continue
		}
		if previewID != "" {
			return nil, errStaleItem
		}
		previewID = shownID
	}
	if previewID == "" {
		return nil, errStaleItem
	}
	return ontology.ProjectNodeFromSnapshot(staged.shown, schema, ontology.NodeRef{
		NotePath: staged.shown.NotePath,
		NodeID:   previewID,
		Kind:     ontology.NodeKindEmbedded,
	})
}

func projectedFieldUnchanged(before, after *ontology.NodeProjection, fieldName string) bool {
	if before == nil || after == nil {
		return false
	}
	fieldName = strings.TrimSpace(fieldName)
	if fieldName == "" {
		return false
	}
	if strings.EqualFold(fieldName, "title") {
		_, beforeHas := before.Fields[fieldName]
		_, afterHas := after.Fields[fieldName]
		if !beforeHas && !afterHas {
			return projectedOntologyEditTitle(before) == projectedOntologyEditTitle(after)
		}
	}
	beforeVals, beforeKind, beforeOK := ontology.ProjectedEditFieldValue(before, fieldName)
	afterVals, afterKind, afterOK := ontology.ProjectedEditFieldValue(after, fieldName)
	return beforeOK && afterOK && beforeKind == afterKind && slices.Equal(beforeVals, afterVals)
}

func noteOpsForPath(ops []OntologyEditOp, notePath string) []OntologyEditOp {
	var out []OntologyEditOp
	for _, op := range ops {
		if modifiedOpNotePath(op) == notePath {
			out = append(out, op)
		}
	}
	return out
}

func noteHasFieldOnlyOps(ops []OntologyEditOp, notePath string) bool {
	for _, op := range ops {
		if modifiedOpNotePath(op) == notePath && !isOntologyFieldEdit(op) {
			return false
		}
	}
	return true
}

func (session *ontologyEditSession) recordRowPreviewWitnessLocked(notePath, baseFingerprint, baseNodeID string, entry rowPreviewWitnessEntry) {
	if session.RowPreviewWitnesses == nil {
		session.RowPreviewWitnesses = make(map[string]*noteRowPreviewWitnesses)
	}
	existing := session.RowPreviewWitnesses[notePath]
	if existing == nil || existing.BaseFingerprint != baseFingerprint || existing.BaseNodeID != baseNodeID {
		session.RowPreviewWitnesses[notePath] = &noteRowPreviewWitnesses{
			BaseFingerprint: baseFingerprint,
			BaseNodeID:      baseNodeID,
			Entries:         []rowPreviewWitnessEntry{entry},
		}
		return
	}
	for i := range existing.Entries {
		if existing.Entries[i].Revision == entry.Revision {
			return
		}
	}
	existing.Entries = append(existing.Entries, entry)
	if len(existing.Entries) > maxRowPreviewWitnessesPerNote {
		existing.Entries = existing.Entries[len(existing.Entries)-maxRowPreviewWitnessesPerNote:]
	}
}

func (s *Server) updateRowPreviewWitnessesLocked(
	ctx context.Context,
	defs *ontologyDefinitions,
	session *ontologyEditSession,
	req OntologyEditSessionStageRequest,
	canonicalOps, effectiveOps []OntologyEditOp,
	targets *itemEditTargets,
) {
	if session == nil {
		return
	}
	if req.Replace {
		session.RowPreviewWitnesses = nil
		return
	}
	priorOps := session.Ops
	strictAppend := len(canonicalOps) > 0 &&
		len(effectiveOps) == len(priorOps)+len(canonicalOps) &&
		ontologyEditOpsHash(effectiveOps[:len(priorOps)]) == ontologyEditOpsHash(priorOps)
	touchedPaths := touchedPathsFromOps(canonicalOps)
	if !strictAppend {
		for _, notePath := range touchedPaths {
			delete(session.RowPreviewWitnesses, notePath)
		}
		return
	}

	type pathCandidate struct {
		baseNodeID string
		eligible   bool
	}
	byPath := make(map[string]*pathCandidate, len(touchedPaths))
	for i, canon := range canonicalOps {
		notePath := modifiedOpNotePath(canon)
		if notePath == "" {
			continue
		}
		cand := byPath[notePath]
		if cand == nil {
			cand = &pathCandidate{eligible: true}
			byPath[notePath] = cand
		}
		raw := req.Ops[i]
		ref, refErr := ontologyNodeRefFromOp(canon)
		if refErr != nil ||
			ref.Kind == ontology.NodeKindNote ||
			!isOntologyFieldEdit(canon) ||
			raw.Expected == nil ||
			raw.Expected.RowRevision == "" ||
			raw.Expected.SourceHash != "" ||
			strings.TrimSpace(canon.NodeID) == "" {
			cand.eligible = false
			continue
		}
		if cand.baseNodeID == "" {
			cand.baseNodeID = strings.TrimSpace(canon.NodeID)
		} else if cand.baseNodeID != strings.TrimSpace(canon.NodeID) {
			cand.eligible = false
		}
	}

	nodeScope := s.nodeReadScope(ctx, defs)
	for notePath, cand := range byPath {
		priorNoteOpsLen := len(noteOpsForPath(priorOps, notePath))
		if !cand.eligible || !noteHasFieldOnlyOps(effectiveOps, notePath) || priorNoteOpsLen == 0 {
			delete(session.RowPreviewWitnesses, notePath)
			continue
		}
		beforeStaged := targets.staged[notePath]
		if beforeStaged == nil {
			note, err := nodeScope.Projection(ctx, ontology.NodeRef{NotePath: notePath, Kind: ontology.NodeKindNote})
			if err != nil || note == nil || note.Snapshot == nil {
				delete(session.RowPreviewWitnesses, notePath)
				continue
			}
			beforeStaged, err = targets.stagedItems(ctx, session, note.Snapshot, OntologyEditOp{})
			if err != nil {
				delete(session.RowPreviewWitnesses, notePath)
				continue
			}
		}
		if beforeStaged == nil || beforeStaged.shown == nil || beforeStaged.baseFingerprint == "" ||
			beforeStaged.shown.ContentFingerprint == beforeStaged.baseFingerprint {
			delete(session.RowPreviewWitnesses, notePath)
			continue
		}
		session.recordRowPreviewWitnessLocked(notePath, beforeStaged.baseFingerprint, cand.baseNodeID, rowPreviewWitnessEntry{
			Revision:         beforeStaged.shown.ContentFingerprint,
			Shown:            beforeStaged.shown,
			CurrentIDs:       beforeStaged.currentIDs,
			NoteOpsPrefixLen: priorNoteOpsLen,
		})
	}
}
