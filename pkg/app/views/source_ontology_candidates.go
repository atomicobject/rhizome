package views

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/noderead"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"github.com/atomicobject/rhizome/pkg/ontology/viewconfig"
	"github.com/atomicobject/rhizome/pkg/paths"
)

func (r defaultSourceResolver) editCandidatesForType(ctx context.Context, scope *noderead.Scope, typeName string) []EditCandidate {
	if scope == nil || strings.TrimSpace(typeName) == "" {
		return nil
	}
	noteType := r.opts.Schema.Types[typeName]
	if noteType != nil && noteType.Role == ontoschema.TypeRoleNote && r.opts.ReadOverlay == nil {
		if viewStore, ok := r.opts.Store.(readmodel.ViewPlanStore); ok {
			if labelField, canFast := singleEditCandidateLabelField(noteType); canFast {
				rows, usable, err := viewStore.OntologyViewEditCandidates(ctx, typeName, labelField, 200)
				if err == nil && usable {
					sort.SliceStable(rows, func(i, j int) bool {
						ti := firstNonEmpty(rows[i].Title, paths.NoteTitle(rows[i].NotePath), rows[i].NotePath)
						tj := firstNonEmpty(rows[j].Title, paths.NoteTitle(rows[j].NotePath), rows[j].NotePath)
						if ti != tj {
							return ti < tj
						}
						ri := ontology.NodeRef{NotePath: rows[i].NotePath, Kind: ontology.NodeKindNote}
						rj := ontology.NodeRef{NotePath: rows[j].NotePath, Kind: ontology.NodeKindNote}
						return ri.String() < rj.String()
					})
					out := make([]EditCandidate, 0, len(rows))
					for _, row := range rows {
						if row.NotePath == "" {
							continue
						}
						title := firstNonEmpty(row.Title, paths.NoteTitle(row.NotePath), row.NotePath)
						label := firstNonEmpty(row.PropLabel, title, row.NotePath)
						ref := ontology.NodeRef{NotePath: row.NotePath, Kind: ontology.NodeKindNote}
						out = append(out, EditCandidate{Ref: ref, Value: editCandidateAuthoringValue(label, row.NotePath), Label: label, Path: row.NotePath})
					}
					return out
				}
			}
		}
	}
	result, err := scope.TypeInstances(ctx, noderead.TypeInstancesRequest{TypeName: typeName, Limit: 200})
	if err != nil {
		return nil
	}
	out := make([]EditCandidate, 0, len(result.Items))
	neededProps, nestedCatalog, needTitleRole, needHydrate := editCandidateHydratePlan(noteType, r.opts.ReadOverlay != nil)
	var recordsByPath map[string]noderead.NodeRecord
	if needHydrate {
		refs := make([]ontology.NodeRef, 0, len(result.Items))
		for _, item := range result.Items {
			if item.Ref.NotePath == "" {
				continue
			}
			refs = append(refs, item.Ref)
		}
		opts := noderead.HydrateOptions{Profile: noderead.HydrateSummary}
		if noteType != nil && noteType.Role == ontoschema.TypeRoleNote && r.opts.ReadOverlay == nil {
			opts.NoteFields = &noderead.NoteHydrateFields{
				NeedMetadata:   true,
				OnlyProperties: neededProps,
				CatalogFields:  nestedCatalog,
				NeedTitleRole:  needTitleRole,
			}
		}
		records, _ := scope.Hydrate(ctx, refs, opts)
		recordsByPath = make(map[string]noderead.NodeRecord, len(records))
		for _, record := range records {
			recordsByPath[record.Path] = record
		}
	}
	for _, item := range result.Items {
		if item.Ref.NotePath == "" {
			continue
		}
		label := editCandidateLabel(recordsByPath[item.Ref.NotePath], noteType, item.Title, item.NotePath)
		out = append(out, EditCandidate{Ref: item.Ref, Value: editCandidateAuthoringValue(label, item.NotePath), Label: label, Path: item.NotePath})
	}
	return out
}

func singleEditCandidateLabelField(noteType *ontoschema.NoteType) (string, bool) {
	if noteType == nil || noteType.Role != ontoschema.TypeRoleNote {
		return "", false
	}
	for _, f := range noteType.Fields {
		if f != nil && f.Display.Role == ontoschema.FieldDisplayRoleTitle {
			return "", false
		}
	}
	found := ""
	for _, preferred := range []string{"displayName", "display-name", "name", "title"} {
		field := noteType.ByName[preferred]
		if field == nil || field.SourceKind != ontoschema.FieldSourceFrontmatter {
			continue
		}
		src := firstNonEmpty(field.Source, field.Name)
		if field.List || field.SourcePath != "" || len(ontoschema.FieldSourceNames(field)) > 1 || src != strings.ToLower(src) || found != "" {
			return "", false
		}
		found = src
	}
	return found, true
}

func editCandidateHydratePlan(noteType *ontoschema.NoteType, hasOverlay bool) (props []string, catalog []string, titleRole bool, needHydrate bool) {
	if noteType == nil || noteType.Role != ontoschema.TypeRoleNote || hasOverlay {
		return nil, nil, false, true
	}
	for _, f := range noteType.Fields {
		if f != nil && f.Display.Role == ontoschema.FieldDisplayRoleTitle {
			titleRole = true
			needHydrate = true
		}
	}
	for _, preferred := range []string{"displayName", "display-name", "name", "title"} {
		field := noteType.ByName[preferred]
		if field == nil || field.SourceKind != ontoschema.FieldSourceFrontmatter {
			continue
		}
		needHydrate = true
		if field.SourcePath != "" {
			catalog = append(catalog, field.Name)
		} else {
			props = append(props, ontoschema.FieldSourceNames(field)...)
		}
	}
	return props, catalog, titleRole, needHydrate
}

func (r defaultSourceResolver) FieldCandidates(ctx context.Context, view viewconfig.ViewDefinition, req FieldCandidatesRequest) (FieldCandidatesResponse, error) {
	fieldName := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(req.Field), "frontmatter."), "inline.")
	if fieldName == "" {
		return FieldCandidatesResponse{}, fmt.Errorf("%w: missing field", ErrInvalidRequest)
	}
	var targetType string
	for _, typeName := range r.sourceTypeNames(view) {
		noteType := r.opts.Schema.Types[typeName]
		if noteType == nil {
			continue
		}
		field := noteType.ByName[fieldName]
		if field == nil || field.Kind != ontoschema.FieldKindLink || field.List || field.TypeName == "" || field.TypeName == "Note" {
			continue
		}
		if targetType == "" {
			targetType = field.TypeName
			continue
		}
		if targetType != field.TypeName {
			return FieldCandidatesResponse{Field: req.Field}, nil
		}
	}
	if targetType == "" {
		return FieldCandidatesResponse{Field: req.Field}, nil
	}
	scope := r.nodeReadScope()
	candidates := r.editCandidatesForType(ctx, scope, targetType)
	query := strings.ToLower(strings.TrimSpace(req.Query))
	if query != "" {
		filtered := candidates[:0]
		for _, candidate := range candidates {
			if strings.Contains(strings.ToLower(candidate.Label), query) || strings.Contains(strings.ToLower(candidate.Value), query) || strings.Contains(strings.ToLower(candidate.Path), query) {
				filtered = append(filtered, candidate)
			}
		}
		candidates = filtered
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 50
	}
	hasMore := len(candidates) > limit
	if hasMore {
		candidates = candidates[:limit]
	}
	return FieldCandidatesResponse{Field: req.Field, TargetType: targetType, Candidates: candidates, HasMore: hasMore}, nil
}

func editCandidateLabel(record noderead.NodeRecord, noteType *ontoschema.NoteType, fallbackTitle, notePath string) string {
	for _, preferred := range []string{"displayName", "display-name", "name", "title"} {
		if value := frontmatterStringForField(record, noteType, preferred); value != "" {
			return value
		}
	}
	return firstNonEmpty(record.Title, fallbackTitle, notePath)
}

func frontmatterStringForField(record noderead.NodeRecord, noteType *ontoschema.NoteType, fieldName string) string {
	if noteType == nil {
		return ""
	}
	field := noteType.ByName[fieldName]
	if field == nil || field.SourceKind != ontoschema.FieldSourceFrontmatter {
		return ""
	}
	if texts := record.NumberText[field.Name]; len(texts) > 0 {
		return texts[0]
	}
	if field.SourcePath != "" {
		if value, ok := nestedRecordValue(record, field); ok {
			return strings.TrimSpace(fmt.Sprint(value))
		}
		return ""
	}
	for _, source := range ontoschema.FieldSourceNames(field) {
		if value := strings.TrimSpace(fmt.Sprint(record.Frontmatter[source])); value != "" && value != "<nil>" {
			return value
		}
	}
	return ""
}

func editCandidateAuthoringValue(label, notePath string) string {
	target := strings.TrimSuffix(strings.TrimSpace(notePath), ".md")
	label = strings.TrimSpace(label)
	if target == "" {
		return label
	}
	if label == "" || strings.EqualFold(label, filepath.Base(target)) {
		return "[[" + target + "]]"
	}
	return "[[" + target + "|" + label + "]]"
}

func attachOntologyEditCandidates(ctx context.Context, r defaultSourceResolver, scope *noderead.Scope, capabilities []FieldCapability) {
	byTarget := map[string][]EditCandidate{}
	for i := range capabilities {
		edit := capabilities[i].Edit
		if edit == nil || edit.Kind != "node" || edit.TargetType == "" || len(edit.Candidates) > 0 {
			continue
		}
		candidates, ok := byTarget[edit.TargetType]
		if !ok {
			candidates = r.editCandidatesForType(ctx, scope, edit.TargetType)
			byTarget[edit.TargetType] = candidates
		}
		cloned := *edit
		cloned.Candidates = candidates
		capabilities[i].Edit = &cloned
	}
}

func tableRowFromCatalogNodeRow(row readmodel.NodeRow, usesCatalogPlan bool) TableRow {
	var ref ontology.NodeRef
	if row.NodeKind == string(ontology.NodeKindNote) {
		ref = ontology.NodeRef{NotePath: row.NotePath, Kind: ontology.NodeKindNote}
	} else {
		if err := json.Unmarshal([]byte(row.NodeRefJSON), &ref); err != nil {
			ref = ontology.NodeRef{
				NotePath: row.NotePath,
				Kind:     ontology.NodeKind(row.NodeKind),
				NodeID:   row.NodeID,
				TypeName: row.TypeName,
				Fragment: row.Fragment,
			}
		}
		if ref.Fragment == "" && row.Fragment != "" {
			ref.Fragment = row.Fragment
		}
		if ref.TypeName == "" {
			ref.TypeName = row.TypeName
		}
		if ref.Kind == "" {
			ref.Kind = ontology.NodeKind(row.NodeKind)
		}
		if ref.Structural == "" {
			ref.Structural = strings.TrimSpace(row.StructuralFingerprint)
		}
	}
	title := firstNonEmpty(row.DisplayLabel, row.Title, row.SourceLocator, row.NotePath)
	updatedAt := row.UpdatedAt
	if row.NodeKind == string(ontology.NodeKindNote) && !usesCatalogPlan {
		// Unfiltered, non-pushed note views enumerate through noteRootItem
		// (starting from notes.mtime, 0 when epoch-dated), while pushed plans
		// enumerate through catalogListItemsLocked (retaining row.UpdatedAt).
		updatedAt = 0
	}
	return TableRow{
		Ref:          ref,
		Path:         row.NotePath,
		Title:        title,
		ResolvedType: row.TypeName,
		UpdatedAt:    updatedAt,
		Fields: map[string]any{
			"title":        title,
			"path":         row.NotePath,
			"resolvedType": row.TypeName,
			"updatedAt":    updatedAt,
			"hasIssues":    false,
		},
	}
}
