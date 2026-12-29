package ontology

import (
	"fmt"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/paths"
	"slices"
	"strings"
)

func editOpMatchesBase(state *documentState, op editOp) bool {
	switch typed := op.(type) {
	case setFieldOp:
		return setFieldOpMatchesBase(state, typed)
	case reorderCollectionOp:
		return reorderCollectionOpMatchesBase(state, typed)
	default:
		return false
	}
}

func setFieldOpMatchesBase(state *documentState, op setFieldOp) bool {
	if state == nil {
		return false
	}
	rootOnly, err := state.providerRootOnly()
	if err != nil {
		return false
	}
	if op.RawRootMetadata || (rootOnly && op.Ref.Kind == NodeKindNote && strings.TrimSpace(op.Ref.Fragment) == "" && strings.TrimSpace(op.Ref.NodeID) == "") {
		values, kind, err := fieldValueForReplay(state, op)
		if err != nil {
			return false
		}
		return equalEditFieldValue(kind, values, fieldValueKindForOp(op), op.Values)
	}
	_, projection, err := projectState(state, op.Ref)
	if err != nil || projection == nil {
		return false
	}
	if strings.EqualFold(op.Field, "title") {
		return len(op.Values) == 1 && oneLineTitleValue(op.Values[0]) == projectedNodeTitle(projection)
	}
	return ProjectedFieldMatchesValue(projection, op.Field, fieldValueKindForOp(op), op.Values)
}

func fieldChangedConflict(baseState, currentState *documentState, ops []editOp) *ConflictReport {
	if baseState == nil || currentState == nil || len(ops) == 0 {
		return nil
	}
	for _, rawOp := range ops {
		op, ok := rawOp.(setFieldOp)
		if !ok {
			continue
		}
		expected := append([]string(nil), op.ExpectedValues...)
		expectedKind := op.ExpectedValueKind
		if !op.ExpectedCaptured {
			var err error
			expected, expectedKind, err = fieldValueForReplay(baseState, op)
			if err != nil {
				continue
			}
		}
		if !op.ExpectedCaptured && equalEditFieldValue(expectedKind, expected, fieldValueKindForOp(op), op.Values) {
			continue
		}
		current, currentKind, err := fieldValueForReplay(currentState, op)
		if err != nil && op.ExpectedCaptured {
			// The caller stated what it saw, so never save over a value we cannot read.
			conflict := conflictFromError(op.Ref.NotePath, op, err)
			return &conflict
		}
		if err != nil || equalEditFieldValue(expectedKind, expected, currentKind, current) {
			continue
		}
		reportCurrent, reportKind := conflictCurrentFieldValue(currentState, op, current, currentKind)
		return &ConflictReport{
			Kind:             ConflictKindFieldChanged,
			NotePath:         op.Ref.NotePath,
			NodeRef:          op.Ref.String(),
			Field:            op.Field,
			ExpectedValue:    formatEditValues(expected),
			CurrentValue:     formatEditValues(reportCurrent),
			CurrentValues:    slices.Clone(reportCurrent),
			CurrentValueKind: reportKind,
			ProposedValue:    formatEditValues(op.Values),
			Message: fmt.Sprintf(
				"field %s changed: expected %q, current %q, proposed %q",
				op.Field,
				formatEditValues(expected),
				formatEditValues(reportCurrent),
				formatEditValues(op.Values),
			),
		}
	}
	return nil
}

// checkSharedBlockID refuses an edit when the note is no longer the one it was
// made for, and the node or one around it shares its block ID with another. The
// first node with an ID owns it, and copies are told apart by position, so other
// changes can make the same ref name another node. Earlier field and block ID
// edits of this session keep every node in its place, so those are allowed.
//
// ref is what op.Ref is called now, which differs once this session changed it.
func (s *documentState) checkSharedBlockID(op editOp, ref NodeRef) error {
	original, _ := op.conflictTarget()
	if s.baseSnapshot == nil || (!s.nodesMoved && s.content == s.baseContent) || ref.Kind == NodeKindNote || (ref.NodeID == "" && ref.Fragment == "" && ref.Structural == "") {
		return nil
	}
	current, err := s.documentSnapshot()
	if err != nil {
		return err
	}
	shared := map[string]bool{}
	for _, snapshot := range []*DocumentSnapshot{s.baseSnapshot, current} {
		for _, span := range snapshot.SourceSpans {
			if span.RepeatedBlockID != "" {
				shared[span.RepeatedBlockID] = true
			}
		}
	}
	if len(shared) == 0 {
		return nil
	}
	find := func(snapshot *DocumentSnapshot, ref NodeRef) (int, string) {
		nodeID := ref.NodeID // Kept when several nodes match the ref.
		if projection, err := projectSnapshot(snapshot, s.schema, ref, s.allowSelectorRecovery); err == nil {
			nodeID = projection.Ref.NodeID
		}
		target := slices.IndexFunc(snapshot.SourceSpans, func(span *MarkdownSourceSpan) bool { return span.ID == nodeID })
		if target < 0 {
			return target, ""
		}
		at := snapshot.SourceSpans[target].Range
		for _, span := range snapshot.SourceSpans {
			id := firstNonEmpty(span.BlockID, span.RepeatedBlockID)
			if shared[id] && span.Range.Start <= at.Start && at.End <= span.Range.End {
				return target, id
			}
		}
		return target, ""
	}
	before, sharedBefore := find(s.baseSnapshot, original)
	after, sharedAfter := find(current, ref)
	// A ref to a node that this session added is not in the base. Its own block ID names it.
	known := before >= 0 || strings.Contains(ref.NodeID+ref.Fragment, "^")
	if known && sharedBefore == "" && sharedAfter == "" {
		return nil
	}
	if s.nodesMoved || before != after || len(s.baseSnapshot.SourceSpans) != len(current.SourceSpans) {
		return fmt.Errorf("%w: the note has changed and repeats a block ID, so this edit could reach the wrong item or section", ErrEditSourceChanged)
	}
	return nil
}

func targetRef(op editOp) NodeRef {
	ref, _ := op.conflictTarget()
	return ref
}

func keepsNodesInPlace(op editOp) bool {
	switch op.(type) {
	case setFieldOp, ensureBlockIDOp, setBlockIDOp, removeBlockIDOp:
		return true
	}
	return false
}

func fieldValueForReplay(state *documentState, op setFieldOp) ([]string, string, error) {
	rootOnly, err := state.providerRootOnly()
	if err != nil {
		return nil, "", err
	}
	if op.RawRootMetadata || (rootOnly && op.Ref.Kind == NodeKindNote && strings.TrimSpace(op.Ref.Fragment) == "" && strings.TrimSpace(op.Ref.NodeID) == "") {
		return providerRootFieldValueForReplay(state, op)
	}
	_, projection, err := projectState(state, op.Ref)
	if err != nil {
		return nil, "", err
	}
	if strings.EqualFold(op.Field, "title") {
		return []string{projectedNodeTitle(projection)}, "scalar", nil
	}
	if projection == nil || projection.Type == nil {
		return nil, "", fmt.Errorf("%w: node type is required", errMissingNode)
	}
	values, kind, ok := ProjectedEditFieldValue(projection, op.Field)
	if !ok {
		return nil, "", fmt.Errorf("%w: field %s not found", errMissingField, op.Field)
	}
	field := projection.Type.ByName[op.Field]
	if op.ExpectedCaptured {
		values, kind = witnessValueInStatedForm(field, op.ExpectedValueKind, values, kind)
		return values, kind, nil
	}
	return values, kind, nil
}

// conflictCurrentFieldValue maps internal presence kinds ("null", "raw-list",
// "object") to a valid wire OntologyEditFieldValue kind ("list" or "scalar") so
// a caller resolving a conflict ("Keep mine") can echo the reported current
// value back.
func conflictCurrentFieldValue(state *documentState, op setFieldOp, values []string, kind string) ([]string, string) {
	switch kind {
	case "raw-list", "object":
		return values, "scalar"
	case "null":
	default:
		return values, kind
	}
	if op.IsLinks || op.RequireScalarList || op.RawRootMetadata {
		return nil, "list"
	}
	if state != nil {
		if _, projection, err := projectState(state, op.Ref); err == nil && projection != nil && projection.Type != nil {
			if field := projection.Type.ByName[op.Field]; field != nil && (field.List || field.Kind == ontoschema.FieldKindLink) {
				return nil, "list"
			}
		}
	}
	return []string{""}, "scalar"
}

func fieldValueKindForOp(op setFieldOp) string {
	if op.Unset {
		return "unset"
	}
	if op.IsLinks || op.RequireScalarList {
		return "list"
	}
	return "scalar"
}

func equalEditFieldValue(leftKind string, left []string, rightKind string, right []string) bool {
	return leftKind == rightKind && slices.Equal(left, right)
}

func formatEditValues(values []string) string {
	return strings.Join(values, ", ")
}

func reorderCollectionOpMatchesBase(state *documentState, op reorderCollectionOp) bool {
	if state == nil {
		return false
	}
	_, projection, err := projectState(state, op.ParentRef)
	if err != nil || projection == nil {
		return false
	}
	collection, ok := projection.Collections[op.Field]
	if !ok || validateCollectionPermutation(collection.Items, op.OrderedFragments) != nil {
		return false
	}
	for i, fragment := range op.OrderedFragments {
		if strings.TrimSpace(strings.TrimPrefix(fragment, "#")) != strings.TrimSpace(strings.TrimPrefix(collection.Items[i].Ref.Fragment, "#")) {
			return false
		}
	}
	return true
}

func projectedNodeTitle(projection *NodeProjection) string {
	if projection == nil || projection.Snapshot == nil {
		return ""
	}
	if projection.Ref.Kind == NodeKindNote {
		if title, ok := projection.Snapshot.Frontmatter["title"].(string); ok && strings.TrimSpace(title) != "" {
			return title
		}
		for _, section := range projection.Snapshot.Sections {
			if section != nil && section.Level == ontoschema.SectionLevelH1 && strings.TrimSpace(section.Title) != "" {
				return section.Title
			}
		}
		return paths.NoteTitle(projection.Ref.NotePath)
	}
	if span := projection.Snapshot.SourceSpansByID[projection.Ref.NodeID]; span != nil {
		return span.Title
	}
	if section := projection.Snapshot.SectionsByID[projection.Ref.NodeID]; section != nil {
		return section.Title
	}
	return ""
}

func planHasMaterialChange(plan CommitPlan) bool {
	for _, file := range plan.Files {
		if file.HasMaterialChange {
			return true
		}
	}
	return false
}

func materialNotePathSet(plan CommitPlan) map[string]bool {
	out := make(map[string]bool, len(plan.Files))
	for _, file := range plan.Files {
		if file.HasMaterialChange {
			out[file.NotePath] = true
		}
	}
	return out
}

// PlanHasRebased reports whether any file in the plan was rebased.
func PlanHasRebased(plan CommitPlan) bool {
	for _, file := range plan.Files {
		if file.Rebased {
			return true
		}
	}
	return false
}

type conflictListError struct {
	Conflicts []ConflictReport
}

func (e conflictListError) Error() string {
	if len(e.Conflicts) == 0 {
		return "edit conflict"
	}
	return e.Conflicts[0].Message
}

// AsConflictList unwraps a commit/preview conflict list error into a typed payload.
func AsConflictList(err error, target *conflictListError) bool {
	if err == nil || target == nil {
		return false
	}
	value, ok := err.(conflictListError)
	if !ok {
		return false
	}
	*target = value
	return true
}
