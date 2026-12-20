package noderead

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/atomicobject/rhizome/pkg/ontology"
	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
)

const identifierCandidateBatchSize = 64

type preferredIdentifierType struct {
	typeName string
	field    *ontoschema.Field
}

// prefetchPreferredIdentifiers resolves a batch of non-explicit target
// identifiers in chunked FieldOpIn plans against the committed store, caching
// both misses and complete unsaturated hits with the exact per-type 2-match
// cap and ordering of preferredIdentifierCandidates. Saturated chunks or active
// edit-session overlays fall through untouched to per-value lookup.
func (s *Scope) prefetchPreferredIdentifiers(ctx context.Context, rawValues []string) error {
	if s == nil || s.service == nil || s.service.Schema == nil || s.service.Store == nil || len(rawValues) < 2 {
		return nil
	}
	if s.hasOverlay() {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	seen := make(map[string]struct{}, len(rawValues))
	missing := make([]string, 0, len(rawValues))
	for _, raw := range rawValues {
		norm := ontoschema.NormalizeIdentifierSemanticValue(raw)
		if norm == "" {
			continue
		}
		if _, cached := s.preferredIdentifiers[norm]; cached {
			continue
		}
		if _, dup := seen[norm]; dup {
			continue
		}
		seen[norm] = struct{}{}
		missing = append(missing, norm)
	}
	if len(missing) < 2 {
		return nil
	}
	typeNames := make([]string, 0, len(s.service.Schema.Types))
	for name := range s.service.Schema.Types {
		typeNames = append(typeNames, name)
	}
	sort.Strings(typeNames)
	preferredTypes := make([]preferredIdentifierType, 0, len(typeNames))
	for _, typeName := range typeNames {
		noteType := s.service.Schema.Types[typeName]
		if noteType == nil || (noteType.Role != ontoschema.TypeRoleNote && noteType.Role != ontoschema.TypeRoleEmbeddedNode) {
			continue
		}
		if preferred := noteType.PreferredIdentifierField(); preferred != nil {
			preferredTypes = append(preferredTypes, preferredIdentifierType{typeName: typeName, field: preferred})
		}
	}
	if len(preferredTypes) == 0 {
		for _, v := range missing {
			s.preferredIdentifiers[v] = nil
		}
		return nil
	}
	const chunkSize = 100
	for start := 0; start < len(missing); start += chunkSize {
		end := min(start+chunkSize, len(missing))
		chunk := missing[start:end]
		refsByValue := make(map[string][]ontology.NodeRef)
		seenRefByValue := make(map[string]map[string]bool)
		chunkSaturated := false
		rowLimit := min(len(chunk)*2+1, 256)
		for _, pt := range preferredTypes {
			operands := make([]readmodel.FieldValueRow, len(chunk))
			keysByOperandNorm := make(map[string][]string, len(chunk))
			for i, v := range chunk {
				op := ontology.FieldValueRow(pt.field, v)
				operands[i] = op
				if op.ValueNorm != "" {
					keysByOperandNorm[op.ValueNorm] = append(keysByOperandNorm[op.ValueNorm], v)
				}
			}
			rows, err := s.service.Store.OntologyNodesByTypePlan(ctx, readmodel.NodeQueryPlan{
				TypeNames:  []string{pt.typeName},
				Predicates: []readmodel.FieldPredicate{{FieldName: pt.field.Name, Op: readmodel.FieldOpIn, Values: operands}},
				Limit:      rowLimit,
			})
			if err != nil {
				return fmt.Errorf("prefetch preferred identifiers for %s: %w", pt.typeName, err)
			}
			if len(rows) == 0 {
				continue
			}
			if len(rows) >= rowLimit {
				chunkSaturated = true
				break
			}
			nodeIDs := make([]string, 0, len(rows))
			for _, row := range rows {
				if row.NodeID != "" {
					nodeIDs = append(nodeIDs, row.NodeID)
				}
			}
			if len(nodeIDs) < len(rows) {
				chunkSaturated = true
				break
			}
			fieldRows, err := s.service.Store.OntologyNodeFieldValuesByNodeIDs(ctx, nodeIDs, []string{pt.field.Name})
			if err != nil {
				return fmt.Errorf("prefetch preferred identifier values for %s: %w", pt.typeName, err)
			}
			valuesByNode := make(map[string][]string, len(rows))
			seenNodeVal := make(map[string]bool, len(fieldRows))
			for _, fv := range fieldRows {
				if !strings.EqualFold(fv.FieldName, pt.field.Name) {
					continue
				}
				if fv.SourcePresence == "null" || fv.ValueKind == "object" || fv.ValueKind == "array" {
					continue
				}
				keys := keysByOperandNorm[fv.ValueNorm]
				if len(keys) == 0 {
					continue
				}
				for _, key := range keys {
					pairKey := fv.NodeID + "\x00" + key
					if seenNodeVal[pairKey] {
						continue
					}
					seenNodeVal[pairKey] = true
					valuesByNode[fv.NodeID] = append(valuesByNode[fv.NodeID], key)
				}
			}
			// Preserve per-type row order and 2-match cap from preferredIdentifierCandidates.
			perTypeMatches := make(map[string]int, len(rows))
			for _, row := range rows {
				matchedVals := valuesByNode[row.NodeID]
				if len(matchedVals) == 0 {
					chunkSaturated = true
					break
				}
				ref := nodeRefFromCatalogRow(row)
				if ref.Kind == ontology.NodeKindNote {
					ref = ontology.NodeRef{NotePath: ref.NotePath, Kind: ontology.NodeKindNote, TypeName: ref.TypeName}
				}
				refKey := RefIdentityKey(ref)
				for _, v := range matchedVals {
					if perTypeMatches[v] >= 2 {
						continue
					}
					perTypeMatches[v]++
					seenRefs := seenRefByValue[v]
					if seenRefs == nil {
						seenRefs = make(map[string]bool, 2)
						seenRefByValue[v] = seenRefs
					}
					if !seenRefs[refKey] {
						seenRefs[refKey] = true
						refsByValue[v] = append(refsByValue[v], ref)
					}
				}
			}
			if chunkSaturated {
				break
			}
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if !chunkSaturated {
			for _, v := range chunk {
				refs := refsByValue[v]
				if len(refs) > 1 {
					sort.Slice(refs, func(i, j int) bool { return RefIdentityKey(refs[i]) < RefIdentityKey(refs[j]) })
				}
				s.preferredIdentifiers[v] = refs
			}
		}
	}
	return nil
}

// preferredIdentifierCandidates caches bounded field-equality lookups, including
// misses. Two matches per type suffice to prove ambiguity without reading the
// remaining instances or their note properties.
func (s *Scope) preferredIdentifierCandidates(ctx context.Context, value string) ([]ontology.NodeRef, error) {
	value = ontoschema.NormalizeIdentifierSemanticValue(value)
	if value == "" || s.service.Schema == nil || s.service.Store == nil {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if refs, ok := s.preferredIdentifiers[value]; ok {
		return append([]ontology.NodeRef(nil), refs...), nil
	}
	index, err := s.overlayIndexLocked(ctx)
	if err != nil {
		return nil, err
	}
	typeNames := make([]string, 0, len(s.service.Schema.Types))
	for name := range s.service.Schema.Types {
		typeNames = append(typeNames, name)
	}
	sort.Strings(typeNames)
	refs := make([]ontology.NodeRef, 0, 2)
	seen := map[string]bool{}
	add := func(ref ontology.NodeRef) {
		if ref.Kind == ontology.NodeKindNote {
			ref = ontology.NodeRef{NotePath: ref.NotePath, Kind: ontology.NodeKindNote, TypeName: ref.TypeName}
		}
		key := RefIdentityKey(ref)
		if !seen[key] {
			seen[key] = true
			refs = append(refs, ref)
		}
	}
	for _, typeName := range typeNames {
		noteType := s.service.Schema.Types[typeName]
		if noteType == nil || (noteType.Role != ontoschema.TypeRoleNote && noteType.Role != ontoschema.TypeRoleEmbeddedNode) {
			continue
		}
		preferred := noteType.PreferredIdentifierField()
		if preferred == nil {
			continue
		}
		predicate := readmodel.FieldPredicate{FieldName: preferred.Name, Op: readmodel.FieldOpEq, Values: []readmodel.FieldValueRow{ontology.FieldValueRow(preferred, value)}}
		matches := 0
		for offset := 0; matches < 2; offset += identifierCandidateBatchSize {
			rows, err := s.service.Store.OntologyNodesByTypePlan(ctx, readmodel.NodeQueryPlan{TypeNames: []string{typeName}, Predicates: []readmodel.FieldPredicate{predicate}, Limit: identifierCandidateBatchSize, Offset: offset})
			if err != nil {
				return nil, fmt.Errorf("resolve preferred identifier for %s: %w", typeName, err)
			}
			for _, row := range rows {
				if index != nil {
					if _, touched := index.TouchedPaths[row.NotePath]; touched {
						continue
					}
				}
				add(nodeRefFromCatalogRow(row))
				matches++
				if matches == 2 {
					break
				}
			}
			if len(rows) < identifierCandidateBatchSize {
				break
			}
		}
		if index != nil {
			for _, record := range index.RecordsByRef {
				if record.TypeName != typeName {
					continue
				}
				for _, candidate := range s.FieldValues(record, preferred.Name) {
					if ontoschema.NormalizeIdentifierSemanticValue(candidate) == value {
						add(record.Ref)
						break
					}
				}
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sort.Slice(refs, func(i, j int) bool { return RefIdentityKey(refs[i]) < RefIdentityKey(refs[j]) })
	s.preferredIdentifiers[value] = append([]ontology.NodeRef(nil), refs...)
	return append([]ontology.NodeRef(nil), refs...), nil
}

// A basename match keeps precedence unless the matching note itself claims the
// identifier. This exact-path probe also detects a third claimant beyond the
// two candidates sufficient to prove ambiguity.
func (s *Scope) noteClaimsPreferredIdentifier(ctx context.Context, path, value string) (bool, error) {
	value = ontoschema.NormalizeIdentifierSemanticValue(value)
	if value == "" || s.service.Schema == nil || s.service.Store == nil {
		return false, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := path + "\x00" + value
	if claim, ok := s.preferredIdentifierClaims[key]; ok {
		return claim, nil
	}
	index, err := s.overlayIndexLocked(ctx)
	if err != nil {
		return false, err
	}
	if index != nil {
		if _, touched := index.TouchedPaths[path]; touched {
			record := index.RecordsByRef[RefIdentityKey(ontology.NodeRef{NotePath: path, Kind: ontology.NodeKindNote})]
			claim := false
			if preferred := s.service.Schema.Types[record.TypeName].PreferredIdentifierField(); preferred != nil {
				for _, candidate := range s.FieldValues(record, preferred.Name) {
					claim = claim || ontoschema.NormalizeIdentifierSemanticValue(candidate) == value
				}
			}
			s.preferredIdentifierClaims[key] = claim
			return claim, nil
		}
	}
	types, err := s.typesByPathsLocked(ctx, []string{path})
	if err != nil {
		return false, err
	}
	noteType := s.service.Schema.Types[types[path].TypeName]
	preferred := noteType.PreferredIdentifierField()
	if preferred == nil {
		s.preferredIdentifierClaims[key] = false
		return false, nil
	}
	rows, err := s.service.Store.OntologyNodesByTypePlan(ctx, readmodel.NodeQueryPlan{
		TypeNames: []string{types[path].TypeName}, Limit: 1,
		Predicates: []readmodel.FieldPredicate{
			{FieldName: preferred.Name, Op: readmodel.FieldOpEq, Values: []readmodel.FieldValueRow{ontology.FieldValueRow(preferred, value)}},
			{FieldName: "notePath", Op: readmodel.FieldOpEq, Values: []readmodel.FieldValueRow{{ValueText: path, ValueNorm: path}}},
		},
	})
	if canceled := readCancellation(ctx, err); canceled != nil {
		return false, canceled
	}
	if err != nil {
		return false, err
	}
	claim := len(rows) > 0
	s.preferredIdentifierClaims[key] = claim
	return claim, nil
}
