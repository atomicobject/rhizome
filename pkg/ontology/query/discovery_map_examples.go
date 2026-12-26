package query

import (
	"fmt"
	"slices"
	"strings"

	"github.com/vektah/gqlparser/v2/ast"
)

func (idx *schemaMapIndex) buildExample(name string, entry SchemaMapType) string {
	def := idx.exec.Schema.Types[name]
	if def == nil || (def.Kind != ast.Object && def.Kind != ast.Interface) {
		return ""
	}
	if entry.Root != nil {
		return idx.buildRootExample(entry.Root.Name, def, entry)
	}
	// For section/embedded types without their own root, synthesize an example
	// through the first parent type that exposes a typed root and contains it.
	for _, rel := range entry.Inbound {
		if rel.Kind != "contains" || rel.Source == "" || rel.ViaField == "" {
			continue
		}
		parentRoot := idx.rootsByType[rel.Source]
		parentDef := idx.exec.Schema.Types[rel.Source]
		if parentRoot == nil || parentDef == nil {
			continue
		}
		containsField := parentDef.Fields.ForName(rel.ViaField)
		if containsField == nil {
			continue
		}
		parentLeaves := idx.pickLeafSelections(parentDef, "", nil, 1)
		childLeaves := idx.pickLeafSelections(def, entry.KeyField, entry.Fields, 3)
		if len(childLeaves) == 0 {
			continue
		}
		nestedCall := rel.ViaField
		if containsField.Arguments.ForName("first") != nil {
			nestedCall = fmt.Sprintf("%s(first: %d)", rel.ViaField, schemaMapExampleFirst)
		}
		rootCall := idx.boundedRootCall(parentRoot.Name)
		selection := append(parentLeaves, fmt.Sprintf("%s { %s }", nestedCall, strings.Join(childLeaves, " ")))
		candidate := fmt.Sprintf("{ %s { %s } }", rootCall, strings.Join(selection, " "))
		if _, errs := Prepare(idx.exec, candidate); len(errs) == 0 {
			return candidate
		}
	}
	return ""
}

// Ask for two hits so a caller can distinguish a unique key from ambiguity.
// The canonical ref is a usable continuation even for co-located records.
func (idx *schemaMapIndex) keyLookup(entry SchemaMapType) string {
	if entry.Root == nil || !entry.Root.SupportsFilters || entry.KeyField == "" {
		return ""
	}
	for _, f := range entry.Fields {
		if f.Name != entry.KeyField || f.List || !slices.Contains(f.IndexedFilterOps, "eq") {
			continue
		}
		q := fmt.Sprintf(`query($key: String!) { %s(first: 2, filters: [{field: %q, op: eq, value: $key}]) { %s ref { ref notePath } } }`, entry.Root.Name, f.Name, f.Name)
		if _, errs := PrepareWithVariables(idx.exec, q, map[string]any{"key": "example"}); len(errs) == 0 {
			return q
		}
	}
	return ""
}

func (idx *schemaMapIndex) buildRootExample(rootName string, def *ast.Definition, entry SchemaMapType) string {
	rootCall := idx.boundedRootCall(rootName)
	// A filter shows its shape here, where a caller reads it before writing one.
	filterable := slices.IndexFunc(entry.Fields, func(f SchemaMapField) bool { return slices.Contains(f.IndexedFilterOps, "exists") })
	if call, bounded := strings.CutSuffix(rootCall, ")"); bounded && entry.Root.SupportsFilters && filterable >= 0 {
		rootCall = fmt.Sprintf("%s, filters: [{field: %q, op: exists}])", call, entry.Fields[filterable].Name)
	}
	leaves := idx.pickLeafSelections(def, entry.KeyField, entry.Fields, 3)
	if len(leaves) == 0 {
		return ""
	}
	if ref := def.Fields.ForName("ref"); ref != nil && ref.Type.Name() == "NodeRef" {
		leaves = append(leaves, "ref { ref notePath }")
	}
	leafOnly := fmt.Sprintf("{ %s { %s } }", rootCall, strings.Join(leaves, " "))

	var relationSelections []string
	if relSel := idx.pickRelationSelection(def, entry.Outbound); relSel != "" {
		relationSelections = append(relationSelections, relSel)
	}
	if relSel := idx.pickRelationSelection(def, entry.Inbound); relSel != "" && len(relationSelections) == 0 {
		relationSelections = append(relationSelections, relSel)
	}
	if len(relationSelections) > 0 {
		withRel := fmt.Sprintf("{ %s { %s %s } }", rootCall, strings.Join(leaves, " "), strings.Join(relationSelections, " "))
		if _, errs := Prepare(idx.exec, withRel); len(errs) == 0 {
			return withRel
		}
	}
	if _, errs := Prepare(idx.exec, leafOnly); len(errs) == 0 {
		return leafOnly
	}
	return ""
}

func (idx *schemaMapIndex) boundedRootCall(rootName string) string {
	if idx.exec.Schema.Query != nil {
		if f := idx.exec.Schema.Query.Fields.ForName(rootName); f != nil && f.Arguments.ForName("first") != nil {
			return fmt.Sprintf("%s(first: %d)", rootName, schemaMapExampleFirst)
		}
	}
	return rootName
}

func (idx *schemaMapIndex) pickLeafSelections(def *ast.Definition, keyField string, fields []SchemaMapField, limit int) []string {
	var out []string
	seen := map[string]bool{}
	add := func(fieldName string) {
		if fieldName == "" || seen[fieldName] || len(out) >= limit {
			return
		}
		f := def.Fields.ForName(fieldName)
		if f == nil || len(f.Arguments) > 0 || !isASTLeafType(idx.exec.Schema, f.Type.Name()) {
			return
		}
		seen[fieldName] = true
		out = append(out, fieldName)
	}
	add("title")
	if keyField != "" {
		add(keyField)
	}
	for _, f := range fields {
		if len(out) >= limit {
			break
		}
		add(f.Name)
	}
	if len(out) == 0 {
		for _, fallback := range []string{"id", "nodeId", "path"} {
			add(fallback)
		}
	}
	if len(out) == 0 {
		for _, f := range def.Fields {
			if strings.HasPrefix(f.Name, "__") {
				continue
			}
			add(f.Name)
			if len(out) > 0 {
				break
			}
		}
	}
	return out
}

func (idx *schemaMapIndex) pickRelationSelection(def *ast.Definition, rels []SchemaMapRelation) string {
	for _, preferredKinds := range [][]string{{"reverse", "link", "neighbors"}, {"contains"}} {
		for _, rel := range rels {
			if rel.Field == "" || !slices.Contains(preferredKinds, rel.Kind) {
				continue
			}
			astField := def.Fields.ForName(rel.Field)
			if astField == nil {
				continue
			}
			targetDef := idx.exec.Schema.Types[astField.Type.Name()]
			if targetDef == nil || (targetDef.Kind != ast.Object && targetDef.Kind != ast.Interface) {
				continue
			}
			targetKey := ""
			if nt := idx.schema.Types[targetDef.Name]; nt != nil {
				if pref := nt.PreferredIdentifierField(); pref != nil {
					targetKey = pref.Name
				} else {
					targetKey = nt.KeyField
				}
			}
			subLeaves := idx.pickLeafSelections(targetDef, targetKey, nil, 1)
			if len(subLeaves) == 0 {
				continue
			}
			call := rel.Field
			if astField.Arguments.ForName("first") != nil {
				call = fmt.Sprintf("%s(first: %d)", rel.Field, schemaMapExampleFirst)
			}
			return fmt.Sprintf("%s { %s }", call, strings.Join(subLeaves, " "))
		}
	}
	return ""
}
