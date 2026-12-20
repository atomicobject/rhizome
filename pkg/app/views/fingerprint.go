package views

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"

	"github.com/atomicobject/rhizome/pkg/ontology/readmodel"
	"github.com/atomicobject/rhizome/pkg/ontology/viewconfig"
)

func fingerprintDefinition(def viewconfig.ViewDefinition) string {
	return fingerprint(def)
}

func fingerprintSource(def viewconfig.ViewDefinition, rows []TableRow) string {
	type rowIdentity struct {
		Ref       string `json:"ref"`
		UpdatedAt int64  `json:"updatedAt,omitempty"`
	}
	ids := make([]rowIdentity, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, rowIdentity{Ref: nodeRefKey(row.Ref), UpdatedAt: row.UpdatedAt})
	}
	return fingerprint(map[string]any{"source": def.SourceSpec, "rows": ids})
}

type jsonSafePredicate struct {
	FieldName string                  `json:"fieldName"`
	Op        readmodel.FieldOperator `json:"op"`
	Values    []jsonSafePredValue     `json:"values,omitempty"`
}

type jsonSafePredValue struct {
	ValueKind           string  `json:"valueKind,omitempty"`
	ValueText           string  `json:"valueText,omitempty"`
	ValueNorm           string  `json:"valueNorm,omitempty"`
	ValueBool           *bool   `json:"valueBool,omitempty"`
	ValueInt            *int64  `json:"valueInt,omitempty"`
	ValueReal           *string `json:"valueReal,omitempty"`
	ValueDate           *string `json:"valueDate,omitempty"`
	ValueDateTime       *string `json:"valueDateTime,omitempty"`
	TargetNodeID        string  `json:"targetNodeId,omitempty"`
	TargetNotePath      string  `json:"targetNotePath,omitempty"`
	TargetTypeName      string  `json:"targetTypeName,omitempty"`
	TargetSourceLocator string  `json:"targetSourceLocator,omitempty"`
}

func jsonSafePredicates(predicates []readmodel.FieldPredicate) []jsonSafePredicate {
	if len(predicates) == 0 {
		return nil
	}
	out := make([]jsonSafePredicate, len(predicates))
	for i, p := range predicates {
		vals := make([]jsonSafePredValue, len(p.Values))
		for j, v := range p.Values {
			var realStr *string
			if v.ValueReal != nil {
				s := strconv.FormatFloat(*v.ValueReal, 'g', -1, 64)
				realStr = &s
			}
			vals[j] = jsonSafePredValue{
				ValueKind:           v.ValueKind,
				ValueText:           v.ValueText,
				ValueNorm:           v.ValueNorm,
				ValueBool:           v.ValueBool,
				ValueInt:            v.ValueInt,
				ValueReal:           realStr,
				ValueDate:           v.ValueDate,
				ValueDateTime:       v.ValueDateTime,
				TargetNodeID:        v.TargetNodeID,
				TargetNotePath:      v.TargetNotePath,
				TargetTypeName:      v.TargetTypeName,
				TargetSourceLocator: v.TargetSourceLocator,
			}
		}
		out[i] = jsonSafePredicate{FieldName: p.FieldName, Op: p.Op, Values: vals}
	}
	return out
}

// fingerprintIndexedSource produces a stable source fingerprint shared by both
// page-first and general ontology-backed execution when no overlay is active,
// so pagination/fallback transitions do not churn source fingerprints.
// Predicate values use a JSON-safe encoding so non-finite floats (+Inf/-Inf/NaN)
// never cause json.Marshal to fail and collapse the hash.
func fingerprintIndexedSource(def viewconfig.ViewDefinition, predicates []readmodel.FieldPredicate, meta readmodel.ViewSnapshotMeta, total int) string {
	return fingerprint(map[string]any{
		"source":         def.SourceSpec,
		"predicates":     jsonSafePredicates(predicates),
		"writeGen":       meta.WriteGeneration,
		"notesHash":      meta.NotesHash,
		"ontologyLoaded": meta.OntologyLoaded,
		"total":          total,
	})
}

func fingerprintExecution(definition string, source string, state ExecutionState, variant string) string {
	return fingerprint(map[string]any{"definition": definition, "source": source, "state": state, "variant": variant})
}

func fingerprint(value any) string {
	encoded, _ := json.Marshal(value)
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])
}
