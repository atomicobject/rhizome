package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/paths"
	"github.com/atomicobject/rhizome/pkg/sourceownership"
	"slices"
	"strings"
	"time"
)

func cloneOntologyEditOps(in []OntologyEditOp) []OntologyEditOp {
	if len(in) == 0 {
		return nil
	}
	out := make([]OntologyEditOp, 0, len(in))
	for _, op := range in {
		cloned := op
		cloned.Values = append([]string(nil), op.Values...)
		cloned.OrderedFragments = append([]string(nil), op.OrderedFragments...)
		if op.FieldValue != nil {
			fieldValue := *op.FieldValue
			fieldValue.Items = append([]string(nil), op.FieldValue.Items...)
			cloned.FieldValue = &fieldValue
		}
		if op.Expected != nil {
			expected := *op.Expected
			if op.Expected.Field != nil {
				fieldValue := *op.Expected.Field
				fieldValue.Items = append([]string(nil), op.Expected.Field.Items...)
				expected.Field = &fieldValue
			}
			cloned.Expected = &expected
		}
		out = append(out, cloned)
	}
	return out
}

// The browser backup includes later queued clicks too. Only the individual
// stage requests can validate those offsets against the source they saw.
func stageRecoverySnapshot(backup *OntologyEditSessionSnapshot) *OntologyEditSessionSnapshot {
	if backup == nil {
		return nil
	}
	snapshot := *backup
	snapshot.Ops = slices.DeleteFunc(slices.Clone(backup.Ops), func(op OntologyEditOp) bool {
		ref, _ := ontologyNodeRefFromOp(op)
		return isPendingItemOp(ref, op)
	})
	return &snapshot
}

func validateOntologyEditSnapshotBases(snapshot *OntologyEditSessionSnapshot) error {
	if snapshot == nil {
		return nil
	}
	wanted := make(map[string]struct{})
	for _, op := range snapshot.Ops {
		ref, _ := ontologyNodeRefFromOp(op)
		if namesItemByOffset(ref) {
			return errStaleItem
		}
		raw := strings.TrimSpace(strings.SplitN(op.Path, "#", 2)[0])
		clean, err := paths.CleanNotePath(raw)
		if err != nil {
			return fmt.Errorf("invalid snapshot operation path %q: %w", raw, err)
		}
		wanted[clean.String()] = struct{}{}
	}
	seen := make(map[string]struct{}, len(snapshot.BaseDocuments))
	for _, base := range snapshot.BaseDocuments {
		clean, err := paths.CleanNotePath(base.NotePath)
		if err != nil {
			return fmt.Errorf("invalid snapshot base path %q: %w", base.NotePath, err)
		}
		if _, duplicate := seen[clean.String()]; duplicate {
			return fmt.Errorf("snapshot contains multiple bases for %s", clean.String())
		}
		verified, err := buildMarkdownDocumentSnapshotCompat(clean.String(), base.Content, time.Time{})
		if err != nil || verified.ContentFingerprint != base.Fingerprint {
			return fmt.Errorf("snapshot base fingerprint mismatch for %s", clean.String())
		}
		seen[clean.String()] = struct{}{}
	}
	for notePath := range wanted {
		if _, ok := seen[notePath]; !ok {
			return fmt.Errorf("snapshot is missing the verified base for %s", notePath)
		}
	}
	return nil
}

// admitOntologyEditOps applies source ownership to every operation's host before
// projection, source witnesses, or Markdown-only validation run, so an owned
// host is refused with its owner's reason whatever the request shape. Staging
// and commit recheck through the edit session as before.
func (s *Server) admitOntologyEditOps(ops []OntologyEditOp) error {
	hosts := make([]string, 0, len(ops))
	for _, op := range ops {
		hosts = append(hosts, strings.TrimSpace(strings.SplitN(op.Path, "#", 2)[0]))
	}
	return sourceownership.Check(s.vaultDef().BasePath(), hosts)
}

func (s *Server) canonicalizeOntologyEditOps(ctx context.Context, defs *ontologyDefinitions, ops []OntologyEditOp) ([]OntologyEditOp, error) {
	return s.canonicalizeOntologyEditOpsForSessionLocked(ctx, defs, nil, ops)
}

func isOntologyFieldEdit(op OntologyEditOp) bool {
	switch strings.TrimSpace(op.Kind) {
	case "setField", "setLinkField", "setRootMetadataList":
		return true
	}
	return false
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

// A non-nil session must stay locked through appending the canonical operations.
func (s *Server) canonicalizeOntologyEditOpsForSessionLocked(ctx context.Context, defs *ontologyDefinitions, session *ontologyEditSession, ops []OntologyEditOp) ([]OntologyEditOp, error) {
	// Docs: [[ontology-edit-replay-conflict-contract]]
	// requires web sessions to persist canonical node identity in addition to
	// the author-facing locator that came from the UI.
	if err := s.admitOntologyEditOps(ops); err != nil {
		return nil, err
	}
	out := cloneOntologyEditOps(ops)
	nodeScope := s.nodeReadScope(ctx, defs)
	var targets itemEditTargets
	for i := range out {
		ref, err := ontologyNodeRefFromOp(out[i])
		if err != nil {
			return nil, err
		}
		cleanPath, err := paths.CleanNotePath(ref.NotePath)
		if err != nil {
			return nil, err
		}
		ref.NotePath = cleanPath.String()
		out[i].Path = ref.NotePath
		if ref.Fragment != "" {
			out[i].Path += "#" + strings.TrimPrefix(ref.Fragment, "#")
		}
		op := &out[i]
		rowWitness := op.Expected != nil && op.Expected.RowRevision != ""
		if rowWitness && (ref.Kind == ontology.NodeKindNote || !isOntologyFieldEdit(*op) || ref.Structural == "") {
			return nil, errStaleItem
		}
		needsProjection := ref.Kind != ontology.NodeKindNote || strings.TrimSpace(ref.Fragment) != "" || strings.TrimSpace(out[i].Kind) == "setLinkField"
		if !needsProjection {
			continue
		}
		byOffset := needsItemTargetResolution(session, ref, *op)
		var projection *ontology.NodeProjection
		if rowWitness || byOffset {
			projection, err = targets.resolve(ctx, nodeScope, defs.schema, session, ref, *op)
			if err == nil && rowWitness {
				op.Path, op.NodeID = projection.Ref.String(), projection.Ref.NodeID
				// The disk row may still be displayed while a newer stage
				// refreshes. It cannot authorize replacing that staged value.
				if session != nil && op.Expected.RowRevision == projection.Snapshot.ContentFingerprint {
					if i := lastEditOfSameField(session.Ops, *op); i >= 0 && !sameOntologyFieldValue(session.Ops[i], *op) {
						return nil, errStaleItem
					}
				}
				op.Expected.RowRevision = ""
				if *op.Expected == (OntologyEditExpected{}) {
					op.Expected = nil
				}
			}
		} else if isOntologyFieldEdit(*op) && matchesAcceptedSessionOp(session, *op) {
			if strings.TrimSpace(op.Kind) == "setLinkField" {
				if projection, resolveErr := s.resolveNodeProjection(ctx, defs, nodeScope, ref); resolveErr == nil {
					if err := s.validateOntologyEditLinkTargets(ctx, defs, nodeScope, projection, *op); err != nil {
						return nil, err
					}
				}
			}
			continue
		} else {
			projection, err = s.resolveNodeProjection(ctx, defs, nodeScope, ref)
			if err == nil && isOntologyFieldEdit(*op) && needsPreviewTarget(session, ref) {
				resolved, resolveErr := targets.resolveUnversioned(ctx, session, defs.schema, projection, ref)
				if resolveErr != nil {
					return nil, resolveErr
				}
				if resolved.Ref.NodeID != projection.Ref.NodeID {
					op.Path = resolved.Ref.String()
				}
				projection = resolved
			}
		}
		if err == nil && strings.TrimSpace(op.Kind) == "setLinkField" {
			err = s.validateOntologyEditLinkTargets(ctx, defs, nodeScope, projection, *op)
		}
		if err == nil {
			op.NodeID, op.Structural = projection.Ref.NodeID, projection.Ref.Structural
			if byOffset && session != nil && isOntologyFieldEdit(*op) {
				retainStagedItemTarget(op, session.Ops)
			}
			continue
		}
		if rowWitness || byOffset || session == nil || !isOntologyFieldEdit(*op) {
			return nil, err
		}
		preview, lineage, previewScope, previewErr := s.projectOntologyEditOpFromSessionLocked(ctx, defs, session, *op)
		if previewErr != nil {
			return nil, err
		}
		if ref.Structural != "" && !matchesRenderedTarget(ref, preview.Ref) {
			return nil, errStaleItem
		}
		if strings.TrimSpace(op.Kind) == "setLinkField" {
			if validationErr := s.validateOntologyEditLinkTargets(ctx, defs, previewScope, preview, *op); validationErr != nil {
				return nil, validationErr
			}
		}
		baseRef, ok := matchingSessionBaseRef(lineage, ref, preview.Ref)
		if !ok {
			return nil, err
		}
		op.Path, op.NodeID, op.Structural = baseRef.String(), baseRef.NodeID, baseRef.Structural
	}
	for i := range out {
		ensureOntologyEditOpID(&out[i])
	}
	return out, nil
}

func (s *Server) validateOntologyEditLinkTargets(ctx context.Context, defs *ontologyDefinitions, scope *noderead.Scope, owner *ontology.NodeProjection, op OntologyEditOp) error {
	if owner == nil || owner.Type == nil {
		return fmt.Errorf("relation owner has no resolved ontology type")
	}
	field := owner.Type.ByName[strings.TrimSpace(op.Field)]
	if field == nil || field.Kind != ontoschema.FieldKindLink {
		return fmt.Errorf("field %s is not a relation on %s", op.Field, owner.Ref.String())
	}
	values, mode, err := ontologyEditFieldValues(op)
	if err != nil || mode == "unset" {
		return err
	}
	for _, value := range values {
		target := strings.TrimSpace(value)
		resolverInput := target
		if !strings.HasPrefix(resolverInput, "[[") || !strings.HasSuffix(resolverInput, "]]") {
			resolverInput = "[[" + resolverInput + "]]"
		}
		resolved, err := scope.Resolve(ctx, noderead.ResolveRequest{
			Targets:  []noderead.NodeTarget{{Input: resolverInput}},
			FromPath: owner.Ref.NotePath,
			Hydrate:  noderead.HydrateOptions{Profile: noderead.HydrateSummary},
		})
		if err != nil {
			return fmt.Errorf("resolve relation target %q: %w", value, err)
		}
		if len(resolved.Resolved) != 1 {
			return fmt.Errorf("relation target %q did not resolve uniquely", value)
		}
		canonical := resolved.Resolved[0]
		projection, err := s.resolveNodeProjection(ctx, defs, scope, canonical.Ref)
		if err != nil {
			return fmt.Errorf("resolve relation target %q: %w", value, err)
		}
		targetType := projection.Type
		if targetType == nil {
			targetType = defs.schema.Types[canonical.Record.TypeName]
		}
		actualType := canonical.Record.TypeName
		if targetType != nil {
			actualType = targetType.Name
		}
		if !ontoschema.TypeMatchesOrImplements(defs.schema, actualType, field.TypeName) {
			resolvedType := canonical.Record.TypeName
			if targetType != nil {
				resolvedType = targetType.Name
			}
			return fmt.Errorf("relation field %s requires %s, but %q resolves to %s", field.Name, field.TypeName, value, resolvedType)
		}
	}
	return nil
}

func ensureOntologyEditOpID(op *OntologyEditOp) {
	if op == nil || strings.TrimSpace(op.ID) != "" {
		return
	}
	identity := ontologyEditOperationTarget(*op)
	switch strings.TrimSpace(op.Kind) {
	case "setField", "setLinkField", "setNarrative", "setSource":
	default:
		encoded, _ := json.Marshal(op)
		identity = string(encoded)
	}
	sum := sha256.Sum256([]byte(identity))
	op.ID = "op-" + hex.EncodeToString(sum[:8])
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

func (s *Server) reduceOntologyEditOps(ctx context.Context, defs *ontologyDefinitions, ops []OntologyEditOp) ([]OntologyEditOp, error) {
	if len(ops) == 0 {
		return nil, nil
	}
	nodeScope := s.nodeReadScope(ctx, defs)
	out := make([]OntologyEditOp, 0, len(ops))
	replaceable := map[string]int{}
	for _, op := range ops {
		op = cloneOntologyEditOps([]OntologyEditOp{op})[0]
		key, ok := replaceableOntologyEditOpKey(op)
		if !ok {
			out = append(out, op)
			continue
		}
		if index, exists := replaceable[key]; exists {
			previous := out[index]
			if strings.TrimSpace(op.ID) != "" && ontologyEditOperationTarget(previous) != ontologyEditOperationTarget(op) {
				return nil, fmt.Errorf("operation id %q was reused for a different edit target", op.ID)
			}
			if previous.PreviousMarkdown != "" {
				op.PreviousMarkdown = previous.PreviousMarkdown
			}
			if previous.Expected != nil {
				op.Expected = previous.Expected
			}
			replaceOntologyEditOp(out, replaceable, index, op)
			continue
		}
		// A field edit replaces the whole value, so only the last one on a field counts.
		if index := lastEditOfSameField(out, op); index >= 0 {
			if expected, ok := expectedAfterReplacing(out[index], op); ok {
				op.Expected = expected
				out[index] = op
				replaceable[key] = index
				continue
			}
		}
		replaceable[key] = len(out)
		out = append(out, op)
	}
	pruned := out[:0]
	for _, op := range out {
		if slices.ContainsFunc(pruned, func(earlier OntologyEditOp) bool { return mayWriteSameField(earlier, op) }) {
			// The value on disk is not what this edit replaces.
			pruned = append(pruned, op)
			continue
		}
		if ok, err := s.ontologyEditOpMatchesCurrentValue(ctx, defs, nodeScope, op); err != nil {
			return nil, err
		} else if ok {
			continue
		}
		pruned = append(pruned, op)
	}
	if len(pruned) == 0 {
		return nil, nil
	}
	return cloneOntologyEditOps(pruned), nil
}

func ontologyEditOperationTarget(op OntologyEditOp) string {
	ref, _ := ontologyNodeRefFromOp(op)
	parts := []string{
		strings.TrimSpace(op.Kind), canonicalNodeRefKey(ref), strings.TrimSpace(op.Field),
		strings.TrimSpace(op.Collection),
	}
	if strings.TrimSpace(op.Kind) != "setNarrative" {
		parts = append(parts, fmt.Sprintf("%d:%d", op.RangeStart, op.RangeEnd))
	}
	return strings.Join(parts, "|")
}

func attachOntologyConflictOperationIDs(conflicts []ontology.ConflictReport, ops []OntologyEditOp) []ontology.ConflictReport {
	attached := append([]ontology.ConflictReport(nil), conflicts...)
	for index := range attached {
		if attached[index].OperationID != "" {
			continue
		}
		for _, op := range ops {
			if strings.TrimSpace(op.ID) == "" || modifiedOpNotePath(op) != attached[index].NotePath {
				continue
			}
			if attached[index].Field != "" && strings.TrimSpace(op.Field) != attached[index].Field {
				continue
			}
			if attached[index].NodeRef != "" {
				ref, err := ontologyNodeRefFromOp(op)
				if err != nil || ref.String() != attached[index].NodeRef {
					continue
				}
			}
			attached[index].OperationID = op.ID
			break
		}
	}
	return attached
}

func replaceableOntologyEditOpKey(op OntologyEditOp) (string, bool) {
	if id := strings.TrimSpace(op.ID); id != "" {
		return "id|" + id, true
	}
	if !isOntologyFieldEdit(op) {
		return "", false
	}
	kind := strings.TrimSpace(op.Kind)
	field := strings.TrimSpace(op.Field)
	if field == "" {
		return "", false
	}
	ref, err := ontologyNodeRefFromOp(op)
	if err != nil {
		return "", false
	}
	return strings.Join([]string{kind, canonicalNodeRefKey(ref), field}, "|"), true
}

func (s *Server) ontologyEditOpMatchesCurrentValue(ctx context.Context, defs *ontologyDefinitions, nodeScope *noderead.Scope, op OntologyEditOp) (bool, error) {
	if !isOntologyFieldEdit(op) {
		return false, nil
	}
	field := strings.TrimSpace(op.Field)
	if field == "" {
		return false, nil
	}
	ref, err := ontologyNodeRefFromOp(op)
	if err != nil {
		return false, nil
	}
	projection, err := s.resolveNodeProjection(ctx, defs, nodeScope, ref)
	if err != nil {
		return false, nil
	}
	binding, ok := projection.Fields[field]
	if !ok {
		if strings.EqualFold(field, "title") {
			return len(ontologyEditOpValues(op)) == 1 && oneLineOntologyEditTitleValue(ontologyEditOpValues(op)[0]) == projectedOntologyEditTitle(projection), nil
		}
		return false, nil
	}
	desiredKind := ontologyEditOpFieldValueKind(op)
	if desiredKind == "unset" {
		return !binding.Present, nil
	}
	currentValues := binding.Values
	if desiredKind == "scalar" && binding.Present && len(currentValues) == 0 {
		currentValues = []string{""}
	}
	return binding.Present && stringSlicesEqual(currentValues, ontologyEditOpValues(op)), nil
}

func ontologyEditOpFieldValueKind(op OntologyEditOp) string {
	if op.FieldValue != nil {
		switch strings.ToLower(strings.TrimSpace(op.FieldValue.Kind)) {
		case "unset", "scalar", "list":
			return strings.ToLower(strings.TrimSpace(op.FieldValue.Kind))
		}
	}
	if strings.TrimSpace(op.Kind) == "setLinkField" || strings.TrimSpace(op.Kind) == "setRootMetadataList" || op.Values != nil {
		return "list"
	}
	return "scalar"
}

func ontologyEditOpValues(op OntologyEditOp) []string {
	if op.FieldValue != nil {
		switch strings.ToLower(strings.TrimSpace(op.FieldValue.Kind)) {
		case "unset":
			return nil
		case "scalar":
			return []string{op.FieldValue.Scalar}
		case "list":
			return append([]string(nil), op.FieldValue.Items...)
		}
	}
	if strings.TrimSpace(op.Kind) == "setLinkField" || strings.TrimSpace(op.Kind) == "setRootMetadataList" || op.Values != nil {
		return append([]string(nil), op.Values...)
	}
	return []string{op.Value}
}

func stringSlicesEqual(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i] != right[i] {
			return false
		}
	}
	return true
}
